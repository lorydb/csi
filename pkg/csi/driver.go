package csi

import (
	"context"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"

	"github.com/container-storage-interface/spec/lib/go/csi"
	"github.com/lorydb/csi/pkg/apis/storage/v1alpha1"
	"github.com/lorydb/csi/pkg/cgroup"
	"google.golang.org/grpc"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	DriverName = "com.lorydb.csi.local"
	Version    = "1.0.0"
)

type Driver struct {
	nodeID    string
	endpoint  string
	k8sConfig *rest.Config

	// Implements
	csi.UnimplementedIdentityServer
	csi.UnimplementedControllerServer
	csi.UnimplementedNodeServer
}

func NewDriver(nodeID, endpoint string, k8sConfig *rest.Config) *Driver {
	return &Driver{
		nodeID:    nodeID,
		endpoint:  endpoint,
		k8sConfig: k8sConfig,
	}
}

func (d *Driver) Run() error {
	scheme, addr, err := parseEndpoint(d.endpoint)
	if err != nil {
		return err
	}

	if scheme == "unix" {
		// 清理残留 socket：Pod 被杀（如 --wait=false 删除、节点断电）时
		// unix socket 文件留在 hostPath 上，重启即 "address already in use"。
		// kubelet 本身也有此问题（cleanupOrphanedPod），标准 CSI 驱动的通行
		// 做法就是 bind 前无条件 unlink——socket 是进程私有产物，不存在
		// "误删别人 socket" 的窗口（本目录仅本 driver 使用）。
		if err := os.Remove(addr); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove stale socket %s: %w", addr, err)
		}
	}

	listener, err := net.Listen(scheme, addr)
	if err != nil {
		return err
	}

	server := grpc.NewServer()
	csi.RegisterIdentityServer(server, d)
	csi.RegisterControllerServer(server, d)
	csi.RegisterNodeServer(server, d)

	fmt.Printf("Listening for connections on address: %#v\n", listener.Addr())
	return server.Serve(listener)
}

func parseEndpoint(endpoint string) (string, string, error) {
	if strings.HasPrefix(endpoint, "unix://") {
		return "unix", strings.TrimPrefix(endpoint, "unix://"), nil
	}
	if strings.HasPrefix(endpoint, "tcp://") {
		return "tcp", strings.TrimPrefix(endpoint, "tcp://"), nil
	}
	return "", "", fmt.Errorf("invalid endpoint: %s", endpoint)
}

// Identity Server Implementation

func (d *Driver) GetPluginInfo(ctx context.Context, req *csi.GetPluginInfoRequest) (*csi.GetPluginInfoResponse, error) {
	return &csi.GetPluginInfoResponse{
		Name:          DriverName,
		VendorVersion: Version,
	}, nil
}

func (d *Driver) GetPluginCapabilities(ctx context.Context, req *csi.GetPluginCapabilitiesRequest) (*csi.GetPluginCapabilitiesResponse, error) {
	return &csi.GetPluginCapabilitiesResponse{
		Capabilities: []*csi.PluginCapability{
			{
				Type: &csi.PluginCapability_Service_{
					Service: &csi.PluginCapability_Service{
						Type: csi.PluginCapability_Service_CONTROLLER_SERVICE,
					},
				},
			},
			{
				Type: &csi.PluginCapability_Service_{
					Service: &csi.PluginCapability_Service{
						Type: csi.PluginCapability_Service_VOLUME_ACCESSIBILITY_CONSTRAINTS,
					},
				},
			},
		},
	}, nil
}

func (d *Driver) Probe(ctx context.Context, req *csi.ProbeRequest) (*csi.ProbeResponse, error) {
	return &csi.ProbeResponse{}, nil
}

// Helpers

func (d *Driver) getClient() (client.Client, error) {
	s := runtime.NewScheme()
	if err := scheme.AddToScheme(s); err != nil {
		return nil, err
	}
	if err := v1alpha1.AddToScheme(s); err != nil {
		return nil, err
	}
	return client.New(d.k8sConfig, client.Options{Scheme: s})
}

func extractPodUID(targetPath string) string {
	parts := strings.Split(targetPath, "/")
	for i, part := range parts {
		if part == "pods" && i+1 < len(parts) {
			return parts[i+1]
		}
	}
	return ""
}

func parseIOLimits(ctx map[string]string) cgroup.IOLimits {
	l := cgroup.IOLimits{}
	if v, ok := ctx["io.max.rbps"]; ok {
		l.ReadBPS, _ = parseSize(v)
	}
	if v, ok := ctx["io.max.wbps"]; ok {
		l.WriteBPS, _ = parseSize(v)
	}
	if v, ok := ctx["io.max.riops"]; ok {
		l.ReadIOPS, _ = parseUint(v)
	}
	if v, ok := ctx["io.max.wiops"]; ok {
		l.WriteIOPS, _ = parseUint(v)
	}
	return l
}

func parseSize(s string) (uint64, error) {
	if s == "" {
		return 0, nil
	}
	// Simplified: handle M, G suffixes
	s = strings.ToUpper(s)
	unit := uint64(1)
	if strings.HasSuffix(s, "M") {
		unit = 1024 * 1024
		s = strings.TrimSuffix(s, "M")
	} else if strings.HasSuffix(s, "G") {
		unit = 1024 * 1024 * 1024
		s = strings.TrimSuffix(s, "G")
	}
	val, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, err
	}
	return val * unit, nil
}

func parseUint(s string) (uint64, error) {
	if s == "" {
		return 0, nil
	}
	return strconv.ParseUint(s, 10, 64)
}
