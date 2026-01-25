package csi

import (
	"context"
	"fmt"
	"os"
	"os/exec"

	"github.com/container-storage-interface/spec/lib/go/csi"
	"github.com/lorydb/csi/pkg/apis/storage/v1alpha1"
	"github.com/lorydb/csi/pkg/cgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func (d *Driver) NodeStageVolume(ctx context.Context, req *csi.NodeStageVolumeRequest) (*csi.NodeStageVolumeResponse, error) {
	return &csi.NodeStageVolumeResponse{}, nil
}

func (d *Driver) NodePublishVolume(ctx context.Context, req *csi.NodePublishVolumeRequest) (*csi.NodePublishVolumeResponse, error) {
	volumeID := req.GetVolumeId()
	targetPath := req.GetTargetPath()

	if len(volumeID) == 0 {
		return nil, status.Error(codes.InvalidArgument, "Volume ID missing")
	}
	if len(targetPath) == 0 {
		return nil, status.Error(codes.InvalidArgument, "Target path missing")
	}

	// 1. Get LocalVolume CRD to find the directory path
	cli, err := d.getClient()
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to get k8s client: %v", err)
	}

	vol := &v1alpha1.LocalVolume{}
	if err := cli.Get(ctx, client.ObjectKey{Name: volumeID, Namespace: "lorydb-system"}, vol); err != nil {
		return nil, status.Errorf(codes.Internal, "failed to get LocalVolume %s: %v", volumeID, err)
	}

	if vol.Status.State != "Ready" || vol.Status.Path == "" {
		return nil, status.Errorf(codes.Unavailable, "LocalVolume %s is not ready", volumeID)
	}

	// 2. Bind Mount the directory
	if err := os.MkdirAll(targetPath, 0750); err != nil {
		return nil, status.Errorf(codes.Internal, "create target path failed: %v", err)
	}

	// mount --bind vol.Status.Path targetPath
	cmd := exec.Command("mount", "--bind", vol.Status.Path, targetPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, status.Errorf(codes.Internal, "bind mount failed: %v, output: %s", err, string(out))
	}

	// 3. Apply IO Limits
	// Find the underlying device's major:minor
	pool := &v1alpha1.LocalPool{}
	if err := cli.Get(ctx, client.ObjectKey{Name: d.nodeID, Namespace: "lorydb-system"}, pool); err != nil {
		return nil, status.Errorf(codes.Internal, "failed to get LocalPool: %v", err)
	}

	var majorMinor string
	for _, p := range pool.Status.Pools {
		if p.Name == vol.Spec.PoolName {
			majorMinor = p.MajorMinor
			break
		}
	}

	if majorMinor != "" {
		limits := parseIOLimits(req.GetVolumeContext())
		podUID := extractPodUID(targetPath)
		if podUID != "" {
			if err := cgroup.ApplyIOLimits(podUID, majorMinor, limits); err != nil {
				fmt.Printf("Warning: failed to apply IO limits: %v\n", err)
			}
		}
	}

	return &csi.NodePublishVolumeResponse{}, nil
}

func (d *Driver) NodeUnpublishVolume(ctx context.Context, req *csi.NodeUnpublishVolumeRequest) (*csi.NodeUnpublishVolumeResponse, error) {
	targetPath := req.GetTargetPath()
	if len(targetPath) == 0 {
		return nil, status.Error(codes.InvalidArgument, "Target path missing")
	}

	exec.Command("umount", targetPath).Run()
	return &csi.NodeUnpublishVolumeResponse{}, nil
}

func (d *Driver) NodeGetCapabilities(ctx context.Context, req *csi.NodeGetCapabilitiesRequest) (*csi.NodeGetCapabilitiesResponse, error) {
	return &csi.NodeGetCapabilitiesResponse{
		Capabilities: []*csi.NodeServiceCapability{
			{
				Type: &csi.NodeServiceCapability_Rpc{
					Rpc: &csi.NodeServiceCapability_RPC{
						Type: csi.NodeServiceCapability_RPC_STAGE_UNSTAGE_VOLUME,
					},
				},
			},
		},
	}, nil
}

func (d *Driver) NodeGetInfo(ctx context.Context, req *csi.NodeGetInfoRequest) (*csi.NodeGetInfoResponse, error) {
	return &csi.NodeGetInfoResponse{
		NodeId: d.nodeID,
	}, nil
}

func (d *Driver) NodeExpandVolume(ctx context.Context, req *csi.NodeExpandVolumeRequest) (*csi.NodeExpandVolumeResponse, error) {
	return &csi.NodeExpandVolumeResponse{}, nil
}
