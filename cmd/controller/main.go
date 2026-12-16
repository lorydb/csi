package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/lorydb/csi/pkg/apis/storage/v1alpha1"
	"github.com/lorydb/csi/pkg/csi"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func main() {
	var endpoint string
	var nodeID string
	var expanderInterval string
	flag.StringVar(&endpoint, "endpoint", "unix:///var/lib/csi/sockets/pluginproxy/csi.sock", "CSI Endpoint")
	flag.StringVar(&nodeID, "node-id", "", "Node ID")
	flag.StringVar(&expanderInterval, "expander-interval", "15s", "PVC 扩容执行器轮询间隔（0 禁用）")
	flag.Parse()

	if nodeID == "" {
		nodeID = os.Getenv("NODE_NAME")
	}

	fmt.Printf("Starting CSI Controller. NodeID: %s, Endpoint: %s\n", nodeID, endpoint)

	cfg := ctrl.GetConfigOrDie()
	drv := csi.NewDriver(nodeID, endpoint, cfg)

	// 自研扩容执行器（替代不可达的 csi-resizer sidecar）。
	interval, err := time.ParseDuration(expanderInterval)
	if err == nil && interval > 0 {
		scheme := runtime.NewScheme()
		if err := corev1.AddToScheme(scheme); err != nil {
			fmt.Printf("expander: add corev1 scheme: %v\n", err)
			os.Exit(1)
		}
		if err := v1alpha1.AddToScheme(scheme); err != nil {
			fmt.Printf("expander: add v1alpha1 scheme: %v\n", err)
			os.Exit(1)
		}
		cli, err := client.New(cfg, client.Options{Scheme: scheme})
		if err != nil {
			fmt.Printf("expander: create client: %v\n", err)
			os.Exit(1)
		}
		exp := csi.NewExpander(cli, drv)
		go exp.Run(context.Background(), interval)
		fmt.Printf("Expander started, interval=%s\n", interval)
	}

	if err := drv.Run(); err != nil {
		fmt.Printf("Error running driver: %v\n", err)
		os.Exit(1)
	}
}
