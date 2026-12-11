package agent

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-logr/logr"
	"sigs.k8s.io/controller-runtime/pkg/cache"
)

const (
	readHeaderTimeout = 10 * time.Second
	shutdownTimeout   = 5 * time.Second
)

// HTTPServer serves the Redfish handler once the cache has synced, so the
// first request already reads the guest. A manager Runnable on every replica.
type HTTPServer struct {
	Addr    string
	Handler http.Handler
	Cache   cache.Cache
	Log     logr.Logger
}

// NeedLeaderElection keeps the server running without leader election.
func (s *HTTPServer) NeedLeaderElection() bool { return false }

// Start serves until ctx ends.
func (s *HTTPServer) Start(ctx context.Context) error {
	if !s.Cache.WaitForCacheSync(ctx) {
		return errors.New("cache did not sync")
	}
	srv := &http.Server{Addr: s.Addr, Handler: s.Handler, ReadHeaderTimeout: readHeaderTimeout}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	s.Log.Info("serving Redfish", "addr", s.Addr)

	select {
	case err := <-errc:
		return fmt.Errorf("redfish server: %w", err)
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}
