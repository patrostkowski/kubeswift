package main

import (
	"errors"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/dynamic"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	swiftv1alpha1 "github.com/kubeswift-io/kubeswift/api/swift/v1alpha1"
	"github.com/kubeswift-io/kubeswift/internal/actions"
	"github.com/kubeswift-io/kubeswift/internal/scheme"
	"github.com/kubeswift-io/kubeswift/internal/swiftbmc/agent"
	"github.com/kubeswift-io/kubeswift/internal/swiftbmc/redfish"
	"github.com/kubeswift-io/kubeswift/internal/version"
)

const metadataNameField = "metadata.name"

type agentFlags struct {
	namespace string
	guest     string
	authDir   string
	listen    string
}

func runAgent(f agentFlags) error {
	if f.namespace == "" || f.guest == "" {
		return errors.New("--namespace and --guest are required in agent mode")
	}
	cfg := ctrl.GetConfigOrDie()
	// The cache holds only this guest and its launcher pods.
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme:  scheme.Scheme,
		Metrics: metricsserver.Options{BindAddress: "0"},
		Cache: cache.Options{
			DefaultNamespaces: map[string]cache.Config{f.namespace: {}},
			ByObject: map[client.Object]cache.ByObject{
				&swiftv1alpha1.SwiftGuest{}: {Field: fields.OneTermEqualSelector(metadataNameField, f.guest)},
				&corev1.Pod{}:               {Label: labels.SelectorFromSet(labels.Set{actions.GuestLabel: f.guest})},
			},
		},
	})
	if err != nil {
		return err
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return err
	}
	backend := &agent.Backend{Reader: mgr.GetClient(), Dyn: dyn, Namespace: f.namespace, GuestName: f.guest}
	if err := (&agent.OnceReconciler{Backend: backend}).SetupWithManager(mgr); err != nil {
		return err
	}
	log := ctrl.Log.WithName("swiftbmc-agent")
	server := &redfish.Server{Backend: backend, Authenticate: agent.FileAuthenticator(f.authDir), Log: log.WithName("redfish")}
	if err := mgr.Add(&agent.HTTPServer{Addr: f.listen, Handler: server.Handler(), Cache: mgr.GetCache(), Log: log}); err != nil {
		return err
	}
	log.Info("starting agent", "version", version.Version, "guest", f.namespace+"/"+f.guest)
	return mgr.Start(ctrl.SetupSignalHandler())
}
