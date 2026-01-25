package csi

import (
	"context"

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
			Name:      name,
			Namespace: "lorydb-system",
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

func (d *Driver) DeleteVolume(ctx context.Context, req *csi.DeleteVolumeRequest) (*csi.DeleteVolumeResponse, error) {
	volID := req.GetVolumeId()
	cli, err := d.getClient()
	if err != nil {
		return nil, err
	}

	vol := &v1alpha1.LocalVolume{
		ObjectMeta: metav1.ObjectMeta{
			Name:      volID,
			Namespace: "lorydb-system",
		},
	}
	cli.Delete(ctx, vol)

	return &csi.DeleteVolumeResponse{}, nil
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
		},
	}, nil
}

func (d *Driver) ControllerExpandVolume(ctx context.Context, req *csi.ControllerExpandVolumeRequest) (*csi.ControllerExpandVolumeResponse, error) {
	return &csi.ControllerExpandVolumeResponse{}, nil
}
