package node

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/lorydb/csi/pkg/apis/storage/v1alpha1"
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
	if err := r.Status().Update(ctx, vol); err != nil {
		return ctrl.Result{}, err
	}

	return ctrl.Result{}, nil
}

func (r *VolumeReconciler) handleDelete(ctx context.Context, vol *v1alpha1.LocalVolume) (ctrl.Result, error) {
	if vol.Status.Path != "" {
		if err := os.RemoveAll(vol.Status.Path); err != nil {
			return ctrl.Result{}, err
		}
	}
	return ctrl.Result{}, nil
}
