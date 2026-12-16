package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/go-logr/logr"
	"github.com/go-logr/logr/funcr"
	"github.com/lorydb/csi/pkg/apis/storage/v1alpha1"
	"github.com/lorydb/csi/pkg/csi"
	"github.com/lorydb/csi/pkg/node"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
)

var (
	scheme = runtime.NewScheme()
)

func init() {
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
}

func main() {
	var endpoint string
	var nodeID string
	flag.StringVar(&endpoint, "endpoint", "unix:///csi/csi.sock", "CSI Endpoint")
	flag.StringVar(&nodeID, "node-id", "", "Node ID")
	flag.Parse()

	if nodeID == "" {
		nodeID = os.Getenv("NODE_NAME")
	}
	if nodeID == "" {
		fmt.Println("Node ID missing")
		os.Exit(1)
	}

	fmt.Printf("Starting CSI Node Agent. NodeID: %s\n", nodeID)

	// controller-runtime 的 reconcile 错误只走它自己的 logger；不设的话错误
	// 全部静默（"log.SetLogger never called" 只是栈打印，不是日志输出）。
	// 写到 stderr，带时间戳，够定位即可。
	ctrl.SetLogger(newStdLogger())

	cfg := ctrl.GetConfigOrDie()

	// 1. Setup Manager
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme: scheme,
	})
	if err != nil {
		fmt.Printf("unable to start manager: %v\n", err)
		os.Exit(1)
	}

	// 2. Setup Reconciler
	if err = (&node.VolumeReconciler{
		Client: mgr.GetClient(),
		NodeID: nodeID,
	}).SetupWithManager(mgr); err != nil {
		fmt.Printf("unable to create controller: %v\n", err)
		os.Exit(1)
	}

	// 3. Start Discovery Loop
	// We pass a context that is cancelled when manager stops?
	// Or just use background and let it die with process.
	// Note: Client needs manager to be started?
	// Yes, mgr.GetClient() reads from cache which needs cache to be started.
	// So DiscoveryLoop should wait for manager to be ready?
	// Actually, `mgr.Start` blocks.
	// So we should run DiscoveryLoop as a Runnable added to Manager?
	// Yes, mgr.Add(...)

	err = mgr.Add(&runnableDiscovery{
		loop: &node.DiscoveryLoop{
			Client: mgr.GetClient(),
			NodeID: nodeID,
		},
	})
	if err != nil {
		fmt.Printf("unable to add discovery loop: %v\n", err)
		os.Exit(1)
	}

	// 4. Start CSI Driver
	// Run in goroutine
	drv := csi.NewDriver(nodeID, endpoint, cfg)
	go func() {
		if err := drv.Run(); err != nil {
			fmt.Printf("CSI Driver failed: %v\n", err)
			os.Exit(1)
		}
	}()

	// 5. Start Manager
	fmt.Println("Starting manager")
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		fmt.Printf("problem running manager: %v\n", err)
		os.Exit(1)
	}
}

// Wrapper to make DiscoveryLoop a Runnable
type runnableDiscovery struct {
	loop *node.DiscoveryLoop
}

func (r *runnableDiscovery) Start(ctx context.Context) error {
	r.loop.Start(ctx)
	return nil
}

// newStdLogger 返回一个最小 stderr logger（controller-runtime 的 logr 接口）。
// 不复用 discovery/reconcile 里的 fmt.Printf 风格，只为接住 reconcile 错误。
func newStdLogger() logr.Logger {
	return funcr.New(func(prefix, args string) {
		fmt.Fprintf(os.Stderr, "[reconcile] %s %s\n", time.Now().Format("15:04:05"), args)
	}, funcr.Options{})
}
