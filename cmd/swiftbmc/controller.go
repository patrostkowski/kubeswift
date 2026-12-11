package main

import (
	"errors"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/kubeswift-io/kubeswift/internal/scheme"
	"github.com/kubeswift-io/kubeswift/internal/swiftbmc/controller"
	"github.com/kubeswift-io/kubeswift/internal/version"
)

const (
	defaultAgentClusterRole = controller.DefaultAgentClusterRole
	leaderElectionID        = "kubeswift-swiftbmc-controller"
	healthzName             = "healthz"
	readyzName              = "readyz"
)

type controllerFlags struct {
	agentImage       string
	agentClusterRole string
	leaderElect      bool
	leaderElectionNS string
	metricsAddr      string
	probeAddr        string
}

func runController(f controllerFlags) error {
	if f.agentImage == "" {
		return errors.New("--agent-image (or $" + envAgentImage + ") is required")
	}
	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme:                  scheme.Scheme,
		Metrics:                 metricsserver.Options{BindAddress: f.metricsAddr},
		HealthProbeBindAddress:  f.probeAddr,
		LeaderElection:          f.leaderElect,
		LeaderElectionID:        leaderElectionID,
		LeaderElectionNamespace: f.leaderElectionNS,
	})
	if err != nil {
		return err
	}
	if err := (&controller.Reconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		AgentImage:       f.agentImage,
		AgentClusterRole: f.agentClusterRole,
	}).SetupWithManager(mgr); err != nil {
		return err
	}
	if err := mgr.AddHealthzCheck(healthzName, healthz.Ping); err != nil {
		return err
	}
	if err := mgr.AddReadyzCheck(readyzName, healthz.Ping); err != nil {
		return err
	}
	ctrl.Log.WithName("swiftbmc").Info("starting controller", "version", version.Version, "agentImage", f.agentImage)
	return mgr.Start(ctrl.SetupSignalHandler())
}
