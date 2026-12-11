// Command swiftbmc runs Redfish BMCs for SwiftGuests. In controller mode it
// reconciles SwiftGuestBMCs, giving each guest an agent Deployment and Service.
// In agent mode it is that agent: a Redfish service for one guest, turning
// power and boot calls into SwiftGuest actions (internal/actions).
package main

import (
	"flag"
	"fmt"
	"os"

	"k8s.io/klog/v2"
	"k8s.io/klog/v2/klogr"
	crlog "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/kubeswift-io/kubeswift/internal/version"
)

const (
	modeController = "controller"
	modeAgent      = "agent"
	envAgentImage  = "SWIFTBMC_AGENT_IMAGE"
	envPodNS       = "POD_NAMESPACE"
)

func main() {
	mode := flag.String("mode", modeController, "controller (reconcile SwiftGuestBMCs) or agent (serve Redfish for one guest)")
	showVersion := flag.Bool("version", false, "print the version and exit")

	ctrlFlags := controllerFlags{}
	flag.StringVar(&ctrlFlags.agentImage, "agent-image", os.Getenv(envAgentImage), "image the agent Deployments run (default $"+envAgentImage+")")
	flag.StringVar(&ctrlFlags.agentClusterRole, "agent-cluster-role", defaultAgentClusterRole, "ClusterRole bound to each agent's ServiceAccount")
	flag.BoolVar(&ctrlFlags.leaderElect, "leader-elect", false, "enable leader election (controller mode)")
	flag.StringVar(&ctrlFlags.leaderElectionNS, "leader-election-namespace", os.Getenv(envPodNS), "leader election namespace (default $"+envPodNS+")")
	flag.StringVar(&ctrlFlags.metricsAddr, "metrics-bind-address", "0", "metrics address; 0 disables")
	flag.StringVar(&ctrlFlags.probeAddr, "health-probe-bind-address", ":8081", "health probe address (controller mode)")

	agentFlags := agentFlags{}
	flag.StringVar(&agentFlags.namespace, "namespace", "", "namespace of the guest (agent mode)")
	flag.StringVar(&agentFlags.guest, "guest", "", "SwiftGuest name (agent mode)")
	flag.StringVar(&agentFlags.authDir, "auth-dir", "/etc/swiftbmc/auth", "directory with the auth Secret's username and password files (agent mode)")
	flag.StringVar(&agentFlags.listen, "listen", ":8000", "Redfish listen address (agent mode)")

	klog.InitFlags(nil)
	flag.Parse()
	crlog.SetLogger(klogr.New())

	if *showVersion {
		fmt.Printf("swiftbmc %s (git %s)\n", version.Version, version.GitCommit)
		return
	}

	var err error
	switch *mode {
	case modeController:
		err = runController(ctrlFlags)
	case modeAgent:
		err = runAgent(agentFlags)
	default:
		err = fmt.Errorf("--mode must be %s or %s, got %q", modeController, modeAgent, *mode)
	}
	if err != nil {
		klog.ErrorS(err, "swiftbmc failed", "mode", *mode)
		os.Exit(1)
	}
}
