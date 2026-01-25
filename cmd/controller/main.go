package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/lorydb/csi/pkg/csi"
	ctrl "sigs.k8s.io/controller-runtime"
)

func main() {
	var endpoint string
	var nodeID string
	flag.StringVar(&endpoint, "endpoint", "unix:///var/lib/csi/sockets/pluginproxy/csi.sock", "CSI Endpoint")
	flag.StringVar(&nodeID, "node-id", "", "Node ID")
	flag.Parse()

	if nodeID == "" {
		nodeID = os.Getenv("NODE_NAME")
	}

	fmt.Printf("Starting CSI Controller. NodeID: %s, Endpoint: %s\n", nodeID, endpoint)

	cfg := ctrl.GetConfigOrDie()
	drv := csi.NewDriver(nodeID, endpoint, cfg)

	if err := drv.Run(); err != nil {
		fmt.Printf("Error running driver: %v\n", err)
		os.Exit(1)
	}
}
