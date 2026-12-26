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

	// lastLog keeps the last emitted message per key so a persistently failing
	// device does not print the same line every tick.
	lastLog map[string]string
}

func (d *DiscoveryLoop) logState(key, msg string) {
	if d.lastLog == nil {
		d.lastLog = map[string]string{}
	}
	prev, had := d.lastLog[key]
	if msg == "" {
		if had {
			delete(d.lastLog, key)
			fmt.Printf("Recovered: %s\n", key)
		}
		return
	}
	if had && prev == msg {
		return
	}
	d.lastLog[key] = msg
	fmt.Printf("%s\n", msg)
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
		d.logState("_discover", fmt.Sprintf("Discovery failed: %v", err))
		return
	}
	d.logState("_discover", "")

	pools := []v1alpha1.PoolStatus{}
	for _, dev := range devices {
		mountPath, err := discovery.EnsureDiskMounted(dev)
		if err != nil {
			d.logState("dev:"+dev.Name, fmt.Sprintf("Failed to mount %s: %v", dev.Path, err))
			continue
		}
		d.logState("dev:"+dev.Name, "")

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
		// 合并而非整体覆盖：kind 等环境下真盘扫描常全部失败（Resource busy），
		// 覆盖会把手工登记的池（verify-ssd0）清空，导致 LocalVolume 的 poolName
		// 解析落空、限流静默失效——2026-11-17 启用 status 子资源后首踩。
		// 语义：按 Name upsert 本次发现的盘；已存在但本次没发现的池原样保留
		// （磁盘拔除的清理由更高层负责，宁留勿清）。
		merged := make([]v1alpha1.PoolStatus, 0, len(existing.Status.Pools))
		discovered := map[string]bool{}
		for _, p := range pools {
			discovered[p.Name] = true
		}
		for _, p := range existing.Status.Pools {
			if !discovered[p.Name] {
				merged = append(merged, p)
			}
		}
		merged = append(merged, pools...)
		existing.Status.Pools = merged
		d.Status().Update(ctx, existing)
	}
}
