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

	// 崩溃恢复：状态 Ready 但池目录缺失（如 agent 重建卷目录前重启、hostPath 被
	// 清理）。bind 源不存在时 mount 直接失败且报错含糊，这里幂等补齐。
	if err := os.MkdirAll(vol.Status.Path, 0755); err != nil {
		return nil, status.Errorf(codes.Internal, "ensure volume dir %s: %v", vol.Status.Path, err)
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
	var poolPath string
	for _, p := range pool.Status.Pools {
		if p.Name == vol.Spec.PoolName {
			poolPath = p.Path
			majorMinor = p.MajorMinor
			break
		}
	}
	// 手搓池 MajorMinor 为空时从池目录 st_dev 推导（同 node reconciler 的兜底）
	if majorMinor == "" && poolPath != "" {
		if mm, err := cgroup.ResolveMajorMinor("", poolPath); err == nil {
			majorMinor = mm
		}
	}

	if majorMinor != "" {
		limits := parseIOLimits(req.GetVolumeContext())
		podUID := extractPodUID(targetPath)
		if podUID != "" {
			if err := cgroup.ApplyIOLimits(podUID, majorMinor, limits); err != nil {
				// 2026-11-17：不再静默。原来只 fmt.Printf 一行 Warning，
				// "CSI 限流失效"案的直接病因——错误永远不可见。
				// 不阻断发布（缺 cgroup v2 的环境不应卡住 Pod），但错误带全
				// 上下文进日志，且上层可用 io_limits_set 走 LocalVolume 路径
				// 获得带确认的应用结果。
				fmt.Printf("ERROR: NodePublishVolume volume=%s pod=%s device=%s apply io limits failed: %v\n", volumeID, podUID, majorMinor, err)
			} else {
				fmt.Printf("NodePublishVolume volume=%s pod=%s io limits applied: %+v\n", volumeID, podUID, limits)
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
		// 本地卷必须报告拓扑：external-provisioner v3.5 在 CSINode 拓扑为空时
		// 直接报 "no topology key found on CSINode" 拒绝供应（2026-11-17 B 集群
		// 首次动态供应即踩中）。报告 hostname 段后 provisioner 会把它写进 PV 的
		// nodeAffinity，调度语义与 WaitForFirstConsumer 配合正好。
		AccessibleTopology: &csi.Topology{
			Segments: map[string]string{
				"kubernetes.io/hostname": d.nodeID,
			},
		},
	}, nil
}

func (d *Driver) NodeExpandVolume(ctx context.Context, req *csi.NodeExpandVolumeRequest) (*csi.NodeExpandVolumeResponse, error) {
	return &csi.NodeExpandVolumeResponse{}, nil
}
