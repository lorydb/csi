package node

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/lorydb/csi/pkg/apis/storage/v1alpha1"
	"github.com/lorydb/csi/pkg/cgroup"
	corev1 "k8s.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type VolumeReconciler struct {
	client.Client
	NodeID string
}

func (r *VolumeReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&v1alpha1.LocalVolume{}).
		Complete(r)
}

func (r *VolumeReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	vol := &v1alpha1.LocalVolume{}
	if err := r.Get(ctx, req.NamespacedName, vol); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	if vol.Spec.NodeName != r.NodeID {
		return ctrl.Result{}, nil
	}

	if !vol.ObjectMeta.DeletionTimestamp.IsZero() {
		return r.handleDelete(ctx, vol)
	}

	return r.handleReconcile(ctx, vol)
}

func (r *VolumeReconciler) handleReconcile(ctx context.Context, vol *v1alpha1.LocalVolume) (ctrl.Result, error) {
	if vol.Status.State == "Ready" {
		// Ready 卷仍有三件后续事：池目录的存续保障（崩溃恢复——目录可能
		// 在 agent 重启间隙被清而状态未变，NodePublish 有同款兜底，这里是
		// 事件驱动路径的补齐）、扩容后的 Status.CapacityBytes 回填，
		// 以及 Spec.IOLimits 变化后的活体再应用（io_limits_set 的生效链路）。
		if vol.Status.Path != "" {
			if err := os.MkdirAll(vol.Status.Path, 0755); err != nil {
				return ctrl.Result{RequeueAfter: 10 * time.Second}, err
			}
		}
		changed := false
		if vol.Status.CapacityBytes != vol.Spec.CapacityBytes {
			vol.Status.CapacityBytes = vol.Spec.CapacityBytes
			changed = true
		}
		applied, err := r.applyIOLimitsIfRequested(ctx, vol)
		if err != nil {
			// 失败要重试：限额是用户显式诉求，静默放过等于"限流失效"复发。
			return ctrl.Result{RequeueAfter: 10 * time.Second}, err
		}
		if applied != vol.Status.IOLimitsApplied {
			vol.Status.IOLimitsApplied = applied
			changed = true
		}
		if changed {
			if err := r.Status().Update(ctx, vol); err != nil {
				return ctrl.Result{}, err
			}
		}
		return ctrl.Result{}, nil
	}

	// 1. Find Pool
	pool := &v1alpha1.LocalPool{}
	if err := r.Get(ctx, client.ObjectKey{Name: r.NodeID, Namespace: vol.Namespace}, pool); err != nil {
		return ctrl.Result{RequeueAfter: 5 * time.Second}, err
	}

	var selectedPool *v1alpha1.PoolStatus
	for _, p := range pool.Status.Pools {
		if p.Name == vol.Spec.PoolName {
			selectedPool = &p
			break
		}
	}

	if selectedPool == nil {
		return ctrl.Result{}, fmt.Errorf("pool %s not found on node %s", vol.Spec.PoolName, r.NodeID)
	}

	// 2. Create Directory
	targetDir := filepath.Join(selectedPool.Path, vol.Name)
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		vol.Status.State = "Failed"
		vol.Status.Message = err.Error()
		r.Status().Update(ctx, vol)
		return ctrl.Result{}, err
	}

	// 3. Update Status
	vol.Status.State = "Ready"
	vol.Status.Path = targetDir
	vol.Status.CapacityBytes = vol.Spec.CapacityBytes
	if err := r.Status().Update(ctx, vol); err != nil {
		return ctrl.Result{}, err
	}

	return ctrl.Result{}, nil
}

// applyIOLimitsIfRequested 把 Spec.IOLimits 应用到本节点上当前挂载该卷的
// 全部 Pod 的 cgroup（io.max），返回回填到 Status.IOLimitsApplied 的摘要。
// 未请求限额时返回 "not requested"（幂等，重复 reconcile 不重写 status）。
//
// 生效链路：MCP io_limits_set → patch LocalVolume.Spec.IOLimits → 本 reconciler
// （每个节点 agent 都 watch 同一 CR，按 NodeName 过滤）→ 活体写 io.max。
// 不需要 Pod 重启——这是相对 NodePublish 挂载时应用路径的关键改进。
func (r *VolumeReconciler) applyIOLimitsIfRequested(ctx context.Context, vol *v1alpha1.LocalVolume) (string, error) {
	if vol.Spec.IOLimits == nil {
		return "not requested", nil
	}

	pool := &v1alpha1.LocalPool{}
	if err := r.Get(ctx, client.ObjectKey{Name: r.NodeID, Namespace: vol.Namespace}, pool); err != nil {
		return vol.Status.IOLimitsApplied, fmt.Errorf("get LocalPool %s: %w", r.NodeID, err)
	}
	var majorMinor string
	for _, p := range pool.Status.Pools {
		if p.Name == vol.Spec.PoolName {
			majorMinor = p.MajorMinor
			// 手搓池 MajorMinor 为空：从池目录 st_dev 推导（承载文件系统的设备）
			mm, err := cgroup.ResolveMajorMinor(majorMinor, p.Path)
			if err != nil {
				return vol.Status.IOLimitsApplied, fmt.Errorf("resolve major:minor for pool %s path %s: %w", p.Name, p.Path, err)
			}
			majorMinor = mm
			break
		}
	}
	if majorMinor == "" {
		return vol.Status.IOLimitsApplied, fmt.Errorf("pool %s not found on node %s", vol.Spec.PoolName, r.NodeID)
	}

	limits := cgroup.IOLimits{
		ReadBPS:   vol.Spec.IOLimits.ReadBPS,
		WriteBPS:  vol.Spec.IOLimits.WriteBPS,
		ReadIOPS:  vol.Spec.IOLimits.ReadIOPS,
		WriteIOPS: vol.Spec.IOLimits.WriteIOPS,
	}

	// 找本节点上使用该卷的全部 Pod。命名事实：LocalVolume 名 = PV 名 =
	// pvc-<pvc-uid>（csi-provisioner 的 volumeName），**不是** PVC 名。
	// 所以先列全部 PVC 建 volumeName→(ns,claimName) 映射，再扫 Pod 的
	// volumeSource.persistentVolumeClaim 反查。全量 List + 内存过滤，
	// 本集群规模足够，且比给 manager 加 field index 的接线少。
	pvcList := &corev1.PersistentVolumeClaimList{}
	if err := r.List(ctx, pvcList); err != nil {
		return vol.Status.IOLimitsApplied, fmt.Errorf("list PVCs: %w", err)
	}
	claimByVolume := map[string]string{} // volumeName -> "ns/claimName"
	for i := range pvcList.Items {
		pvc := &pvcList.Items[i]
		if pvc.Spec.VolumeName != "" {
			claimByVolume[pvc.Spec.VolumeName] = pvc.Namespace + "/" + pvc.Name
		}
	}

	pods := &corev1.PodList{}
	if err := r.List(ctx, pods); err != nil {
		return vol.Status.IOLimitsApplied, fmt.Errorf("list pods: %w", err)
	}

	applied := 0
	var firstErr error
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.Spec.NodeName != r.NodeID {
			continue
		}
		using := false
		for _, pv := range pod.Spec.Volumes {
			if pv.PersistentVolumeClaim == nil {
				continue
			}
			// 该 PVC 若已绑定且 PV 就是本卷，则 Pod 在用。
			if claim, ok := claimByVolume[vol.Name]; ok &&
				claim == pod.Namespace+"/"+pv.PersistentVolumeClaim.ClaimName {
				using = true
				break
			}
		}
		if !using {
			continue
		}
		uid := string(pod.UID)
		if uid == "" {
			continue
		}
		if err := cgroup.ApplyIOLimits(uid, majorMinor, limits); err != nil {
			fmt.Printf("ERROR: apply io limits volume=%s pod=%s/%s uid=%s: %v\n",
				vol.Name, pod.Namespace, pod.Name, uid, err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		applied++
	}

	if applied == 0 && firstErr != nil {
		return vol.Status.IOLimitsApplied, fmt.Errorf("applied to 0 pods: %w", firstErr)
	}
	return fmt.Sprintf("%d pods applied device=%s rbps=%d wbps=%d riops=%d wiops=%d",
		applied, majorMinor, limits.ReadBPS, limits.WriteBPS, limits.ReadIOPS, limits.WriteIOPS), nil
}

// localVolumeFinalizer 与 controller 侧同名常量；node 清算目录后摘除，
// 让 DeleteVolume 的"等真正删除"有意义。
const localVolumeFinalizer = "storage.lorydb.io/node-cleanup"

func (r *VolumeReconciler) handleDelete(ctx context.Context, vol *v1alpha1.LocalVolume) (ctrl.Result, error) {
	if vol.Status.Path != "" {
		if err := os.RemoveAll(vol.Status.Path); err != nil {
			return ctrl.Result{}, err
		}
	}
	has := false
	out := vol.Finalizers[:0]
	for _, f := range vol.Finalizers {
		if f == localVolumeFinalizer {
			has = true
			continue
		}
		out = append(out, f)
	}
	if has {
		vol.Finalizers = out
		if err := r.Update(ctx, vol); err != nil {
			return ctrl.Result{}, client.IgnoreNotFound(err)
		}
	}
	return ctrl.Result{}, nil
}
