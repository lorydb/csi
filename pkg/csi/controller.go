package csi

import (
	"context"
	"time"

	"github.com/container-storage-interface/spec/lib/go/csi"
	"github.com/lorydb/csi/pkg/apis/storage/v1alpha1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func (d *Driver) CreateVolume(ctx context.Context, req *csi.CreateVolumeRequest) (*csi.CreateVolumeResponse, error) {
	name := req.GetName()
	if len(name) == 0 {
		return nil, status.Error(codes.InvalidArgument, "Name missing")
	}

	nodeName := ""
	if req.GetAccessibilityRequirements() != nil {
		for _, top := range req.GetAccessibilityRequirements().GetPreferred() {
			if v, ok := top.GetSegments()["kubernetes.io/hostname"]; ok {
				nodeName = v
				break
			}
		}
	}

	if nodeName == "" {
		return nil, status.Error(codes.InvalidArgument, "Node affinity not provided")
	}

	// Determine Pool Name
	poolName := ""
	if v, ok := req.GetParameters()["poolName"]; ok {
		poolName = v
	}

	cli, err := d.getClient()
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to get k8s client: %v", err)
	}

	// If poolName not provided, we need to pick one from LocalPool status of that node
	if poolName == "" {
		pool := &v1alpha1.LocalPool{}
		if err := cli.Get(ctx, client.ObjectKey{Name: nodeName, Namespace: "lorydb-system"}, pool); err != nil {
			return nil, status.Errorf(codes.Internal, "failed to get LocalPool for node %s: %v", nodeName, err)
		}
		diskType := req.GetParameters()["diskType"]
		for _, p := range pool.Status.Pools {
			if diskType == "" || p.Type == diskType {
				poolName = p.Name
				break
			}
		}
	}

	if poolName == "" {
		return nil, status.Error(codes.Internal, "no suitable storage pool found")
	}

	vol := &v1alpha1.LocalVolume{
		ObjectMeta: metav1.ObjectMeta{
			Name:       name,
			Namespace:  "lorydb-system",
			Finalizers: []string{localVolumeFinalizer},
		},
		Spec: v1alpha1.LocalVolumeSpec{
			PoolName:      poolName,
			CapacityBytes: req.GetCapacityRange().GetRequiredBytes(),
			NodeName:      nodeName,
		},
	}

	if err := cli.Create(ctx, vol); err != nil {
		if client.IgnoreAlreadyExists(err) != nil {
			return nil, status.Errorf(codes.Internal, "failed to create LocalVolume CR: %v", err)
		}
	}

	return &csi.CreateVolumeResponse{
		Volume: &csi.Volume{
			VolumeId:      name,
			CapacityBytes: req.GetCapacityRange().GetRequiredBytes(),
			VolumeContext: map[string]string{
				"poolName":     poolName,
				"nodeName":     nodeName,
				"io.max.rbps":  req.GetParameters()["io.max.rbps"],
				"io.max.wbps":  req.GetParameters()["io.max.wbps"],
				"io.max.riops": req.GetParameters()["io.max.riops"],
				"io.max.wiops": req.GetParameters()["io.max.wiops"],
			},
			AccessibleTopology: []*csi.Topology{
				{
					Segments: map[string]string{
						"kubernetes.io/hostname": nodeName,
					},
				},
			},
		},
	}, nil
}

// localVolumeFinalizer 保证 LocalVolume 只有在节点侧目录确实清理完
// （node reconciler 移除 finalizer）后才从 API 消失。没有它时 controller
// 删掉 CR、node 来不及清目录，PV 重建会复用同一目录路径残留旧数据。
const localVolumeFinalizer = "storage.lorydb.io/node-cleanup"

func (d *Driver) DeleteVolume(ctx context.Context, req *csi.DeleteVolumeRequest) (*csi.DeleteVolumeResponse, error) {
	volID := req.GetVolumeId()
	cli, err := d.getClient()
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to get k8s client: %v", err)
	}

	vol := &v1alpha1.LocalVolume{}
	if err := cli.Get(ctx, client.ObjectKey{Name: volID, Namespace: "lorydb-system"}, vol); err != nil {
		if client.IgnoreNotFound(err) != nil {
			return nil, status.Errorf(codes.Internal, "failed to get LocalVolume %s: %v", volID, err)
		}
		return &csi.DeleteVolumeResponse{}, nil
	}
	// 老对象（finalizer 引入前创建）补挂 finalizer，确保 node 侧清过目录。
	hasFinalizer := false
	for _, f := range vol.Finalizers {
		if f == localVolumeFinalizer {
			hasFinalizer = true
			break
		}
	}
	if !hasFinalizer {
		vol.Finalizers = append(vol.Finalizers, localVolumeFinalizer)
		if err := cli.Update(ctx, vol); err != nil && client.IgnoreNotFound(err) != nil {
			return nil, status.Errorf(codes.Internal, "failed to add finalizer to LocalVolume %s: %v", volID, err)
		}
	}
	if err := cli.Delete(ctx, vol); err != nil && client.IgnoreNotFound(err) != nil {
		return nil, status.Errorf(codes.Internal, "failed to delete LocalVolume %s: %v", volID, err)
	}
	// 等对象真正消失（node 已清目录并摘 finalizer）。
	check := &v1alpha1.LocalVolume{}
	for i := 0; i < 60; i++ {
		err := cli.Get(ctx, client.ObjectKey{Name: volID, Namespace: "lorydb-system"}, check)
		if client.IgnoreNotFound(err) != nil {
			return nil, status.Errorf(codes.Internal, "failed to verify deletion of LocalVolume %s: %v", volID, err)
		}
		if err != nil {
			return &csi.DeleteVolumeResponse{}, nil
		}
		time.Sleep(time.Second)
	}
	return nil, status.Errorf(codes.Internal, "timed out waiting for LocalVolume %s cleanup", volID)
}

func (d *Driver) ValidateVolumeCapabilities(ctx context.Context, req *csi.ValidateVolumeCapabilitiesRequest) (*csi.ValidateVolumeCapabilitiesResponse, error) {
	return &csi.ValidateVolumeCapabilitiesResponse{
		Confirmed: &csi.ValidateVolumeCapabilitiesResponse_Confirmed{
			VolumeCapabilities: req.GetVolumeCapabilities(),
		},
	}, nil
}

func (d *Driver) ControllerGetCapabilities(ctx context.Context, req *csi.ControllerGetCapabilitiesRequest) (*csi.ControllerGetCapabilitiesResponse, error) {
	return &csi.ControllerGetCapabilitiesResponse{
		Capabilities: []*csi.ControllerServiceCapability{
			{
				Type: &csi.ControllerServiceCapability_Rpc{
					Rpc: &csi.ControllerServiceCapability_RPC{
						Type: csi.ControllerServiceCapability_RPC_CREATE_DELETE_VOLUME,
					},
				},
			},
			{
				Type: &csi.ControllerServiceCapability_Rpc{
					Rpc: &csi.ControllerServiceCapability_RPC{
						Type: csi.ControllerServiceCapability_RPC_EXPAND_VOLUME,
					},
				},
			},
		},
	}, nil
}

// ControllerExpandVolume 目录型卷的扩容 = 记账扩容。
//
// 诚实声明（2026-11-17 实现）：本 CSI 的卷是宿主机目录（bind mount），
// 扩容只更新 LocalVolume.Spec.CapacityBytes（供给/记账口径），**不做**
// fs 级 resize（没有独立文件系统）也**不强制**目录用量上限（宿主机
// ext4 无项目配额）。NodeExpansionRequired=false：Pod 侧无需任何操作。
// 真正的容量强制依赖 §5 的配额能力（xfs project quota），ext4 kind
// 节点不可用，如实不装。
func (d *Driver) ControllerExpandVolume(ctx context.Context, req *csi.ControllerExpandVolumeRequest) (*csi.ControllerExpandVolumeResponse, error) {
	volID := req.GetVolumeId()
	if volID == "" {
		return nil, status.Error(codes.InvalidArgument, "Volume ID missing")
	}
	newSize := req.GetCapacityRange().GetRequiredBytes()
	if newSize <= 0 {
		return nil, status.Error(codes.InvalidArgument, "CapacityRange.RequiredBytes must be > 0")
	}

	cli, err := d.getClient()
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to get k8s client: %v", err)
	}

	vol := &v1alpha1.LocalVolume{}
	if err := cli.Get(ctx, client.ObjectKey{Name: volID, Namespace: "lorydb-system"}, vol); err != nil {
		return nil, status.Errorf(codes.NotFound, "LocalVolume %s: %v", volID, err)
	}

	cur := vol.Spec.CapacityBytes
	if newSize < cur {
		return nil, status.Errorf(codes.InvalidArgument, "cannot shrink volume %s: current=%d requested=%d (目录型卷不支持缩容)", volID, cur, newSize)
	}
	if newSize == cur {
		// 幂等：重复扩容同尺寸直接成功。
		return &csi.ControllerExpandVolumeResponse{CapacityBytes: cur, NodeExpansionRequired: false}, nil
	}

	patch := client.MergeFrom(vol.DeepCopy())
	vol.Spec.CapacityBytes = newSize
	if err := cli.Patch(ctx, vol, patch); err != nil {
		return nil, status.Errorf(codes.Internal, "patch LocalVolume %s capacity: %v", volID, err)
	}

	return &csi.ControllerExpandVolumeResponse{
		CapacityBytes:         newSize,
		NodeExpansionRequired: false,
	}, nil
}
