package csi

import (
	"context"
	"fmt"
	"time"

	"github.com/container-storage-interface/spec/lib/go/csi"
	"github.com/lorydb/csi/pkg/apis/storage/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Expander 是自研的 PVC 扩容执行器，替代 external-resizer sidecar。
//
// 为什么自研（2026-11-17）：registry.k8s.io 在本环境不可达（i/o timeout），
// csi-resizer 镜像拿不到；而 ControllerExpandVolume 的逻辑就在本二进制里，
// 一个轮询循环 + 三处 patch 即可复刻 sidecar 的最小职责：
//
//	Watch PVC request > PV capacity → ControllerExpandVolume →
//	patch PV spec.capacity + PVC status.capacity
//
// 轮询而非 watch 是刻意的：扩容是低频运维操作，30s 延迟无害，
// 换来 List 一次性语义（不用处理 PVC/PV 双 watch 的关联重建）。
// 诚实边界：只处理本 CSI（com.lorydb.csi.local）供应的 PV；
// PVC 扩容到比 LocalVolume 当前容量小（缩容）时留給
// ControllerExpandVolume 的 shrink 校验拒绝，这里预检直接跳过并留事件。
type Expander struct {
	client client.Client
	driver *Driver
}

func NewExpander(c client.Client, d *Driver) *Expander {
	return &Expander{client: c, driver: d}
}

func (e *Expander) Run(ctx context.Context, interval time.Duration) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := e.reconcileOnce(ctx); err != nil {
				fmt.Printf("expander: reconcile error: %v\n", err)
			}
		}
	}
}

func (e *Expander) reconcileOnce(ctx context.Context) error {
	pvList := &corev1.PersistentVolumeList{}
	if err := e.client.List(ctx, pvList); err != nil {
		return fmt.Errorf("list PVs: %w", err)
	}

	for i := range pvList.Items {
		pv := &pvList.Items[i]
		if pv.Spec.CSI == nil || pv.Spec.CSI.Driver != "com.lorydb.csi.local" {
			continue
		}
		if pv.Status.Phase != corev1.VolumeBound {
			continue
		}
		if pv.Spec.ClaimRef == nil {
			continue
		}

		pvc := &corev1.PersistentVolumeClaim{}
		pvcKey := client.ObjectKey{Namespace: pv.Spec.ClaimRef.Namespace, Name: pv.Spec.ClaimRef.Name}
		if err := e.client.Get(ctx, pvcKey, pvc); err != nil {
			continue // PVC 已删/在删，跳过
		}

		req, ok := pvc.Spec.Resources.Requests[corev1.ResourceStorage]
		if !ok {
			continue
		}
		cur := pv.Spec.Capacity[corev1.ResourceStorage]

		if req.Cmp(cur) <= 0 {
			continue // 无扩容诉求（含已同步完成的）
		}

		volID := pv.Spec.CSI.VolumeHandle
		newSize := req.Value()

		// 预检 LocalVolume：缩容直接拒绝并留注解（spec 校验的镜像，避免空转 RPC）
		lv := &v1alpha1.LocalVolume{}
		if err := e.client.Get(ctx, client.ObjectKey{Name: volID, Namespace: "lorydb-system"}, lv); err != nil {
			fmt.Printf("expander: PVC %s/%s -> LocalVolume %s get failed: %v\n", pvcKey.Namespace, pvcKey.Name, volID, err)
			continue
		}
		if newSize < lv.Spec.CapacityBytes {
			fmt.Printf("expander: PVC %s/%s: volume expansion refused: shrink not supported (目录型卷不支持缩容): %d < %d\n",
				pvcKey.Namespace, pvcKey.Name, newSize, lv.Spec.CapacityBytes)
			continue
		}

		resp, err := e.driver.ControllerExpandVolume(ctx, &csi.ControllerExpandVolumeRequest{
			VolumeId:      volID,
			CapacityRange: &csi.CapacityRange{RequiredBytes: newSize},
		})
		if err != nil {
			fmt.Printf("expander: expand %s to %d failed: %v\n", volID, newSize, err)
			continue
		}

		// 同步 PV spec.capacity（external-resizer 的另一半职责）
		patchPV := client.MergeFrom(pv.DeepCopy())
		pv.Spec.Capacity[corev1.ResourceStorage] = resource.NewQuantity(resp.CapacityBytes, resource.BinarySI).DeepCopy()
		if err := e.client.Patch(ctx, pv, patchPV); err != nil {
			fmt.Printf("expander: patch PV %s capacity failed: %v\n", pv.Name, err)
			continue
		}

		// 同步 PVC status.capacity（让 kubectl get pvc 看到新值）
		patchPVC := client.MergeFrom(pvc.DeepCopy())
		if pvc.Status.Capacity == nil {
			pvc.Status.Capacity = corev1.ResourceList{}
		}
		pvc.Status.Capacity[corev1.ResourceStorage] = resource.NewQuantity(resp.CapacityBytes, resource.BinarySI).DeepCopy()
		if err := e.client.Status().Patch(ctx, pvc, patchPVC); err != nil {
			fmt.Printf("expander: patch PVC %s/%s status failed: %v\n", pvcKey.Namespace, pvcKey.Name, err)
			continue
		}
		fmt.Printf("expander: expanded %s (PVC %s/%s) %s -> %s\n",
			volID, pvcKey.Namespace, pvcKey.Name, cur.String(), resource.NewQuantity(resp.CapacityBytes, resource.BinarySI).String())
	}
	return nil
}
