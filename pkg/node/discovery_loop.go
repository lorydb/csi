package node

import (
	"context"
	"fmt"
	"time"

	"github.com/lorydb/csi/pkg/apis/storage/v1alpha1"
	"github.com/lorydb/csi/pkg/discovery"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type DiscoveryLoop struct {
	client.Client
	NodeID string
}

func (d *DiscoveryLoop) Start(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()

	d.runDiscovery(ctx)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			d.runDiscovery(ctx)
		}
	}
}

func (d *DiscoveryLoop) runDiscovery(ctx context.Context) {
	devices, err := discovery.DiscoverDevices()
	if err != nil {
		fmt.Printf("Discovery failed: %v\n", err)
		return
	}

	pools := []v1alpha1.PoolStatus{}
	for _, dev := range devices {
		mountPath, err := discovery.EnsureDiskMounted(dev)
		if err != nil {
			fmt.Printf("Failed to mount %s: %v\n", dev.Path, err)
			continue
		}

		pools = append(pools, v1alpha1.PoolStatus{
			Name:       dev.Name,
			Path:       mountPath,
			DevicePath: dev.Path,
			MajorMinor: dev.MajorMinor,
			Type:       string(dev.Type),
			TotalSize:  fmt.Sprintf("%d", dev.Size),
			// FreeSize: ... (could use statfs)
		})
	}

	poolCR := &v1alpha1.LocalPool{
		ObjectMeta: metav1.ObjectMeta{
			Name:      d.NodeID,
			Namespace: "lorydb-system",
		},
		Spec: v1alpha1.LocalPoolSpec{
			NodeName: d.NodeID,
		},
		Status: v1alpha1.LocalPoolStatus{
			Pools: pools,
		},
	}

	existing := &v1alpha1.LocalPool{}
	err = d.Get(ctx, client.ObjectKey{Name: d.NodeID, Namespace: "lorydb-system"}, existing)
	if err != nil {
		if client.IgnoreNotFound(err) == nil {
			d.Create(ctx, poolCR)
		}
	} else {
		existing.Status = poolCR.Status
		d.Status().Update(ctx, existing)
	}
}
