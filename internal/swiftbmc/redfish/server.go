package redfish

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-logr/logr"
)

// Server serves the Redfish API of one guest.
type Server struct {
	Backend      Backend
	Authenticate Authenticator
	Log          logr.Logger
}

// Handler returns the Redfish HTTP handler. The service root is public, as
// Redfish requires; everything else needs Basic auth.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+pathRedfish, s.handleVersions)
	mux.HandleFunc("GET "+pathServiceRoot, s.handleServiceRoot)
	mux.HandleFunc("GET "+pathServiceRoot+"/{$}", s.handleServiceRoot)

	mux.Handle("GET "+pathSystems, s.auth(s.handleSystems))
	mux.Handle("GET "+pathSystems+"/{id}", s.auth(s.handleSystem))
	mux.Handle("PATCH "+pathSystems+"/{id}", s.auth(s.handlePatchSystem))
	mux.Handle("POST "+pathSystems+"/{id}/"+segmentResetAction, s.auth(s.handleReset))
	mux.Handle("GET "+pathSystems+"/{id}/"+segmentEthernet, s.auth(s.handleEthernetInterfaces))
	mux.Handle("GET "+pathSystems+"/{id}/"+segmentEthernet+"/{nic}", s.auth(s.handleEthernetInterface))
	mux.Handle("GET "+pathManagers, s.auth(s.handleManagers))
	mux.Handle("GET "+pathManagers+"/{id}", s.auth(s.handleManager))
	return mux
}

func (s *Server) auth(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || s.Authenticate == nil || !s.Authenticate(user, pass) {
			w.Header().Set(headerAuthenticate, authenticateRealm)
			writeError(w, http.StatusUnauthorized, errorCodeNoAuth, "valid Basic auth credentials are required")
			return
		}
		next(w, r)
	})
}

func (s *Server) handleVersions(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"v1": pathServiceRoot + "/"})
}

func (s *Server) handleServiceRoot(w http.ResponseWriter, r *http.Request) {
	root := serviceRoot{
		ODataType:      typeServiceRoot,
		ODataID:        pathServiceRoot,
		ID:             serviceRootID,
		Name:           serviceName,
		RedfishVersion: redfishVersion,
		Systems:        odataLink{ID: pathSystems},
		Managers:       odataLink{ID: pathManagers},
	}
	if sys, err := s.Backend.System(r.Context()); err == nil {
		root.UUID = sys.UUID
	}
	writeJSON(w, http.StatusOK, root)
}

// system returns the guest when id names it, writing the error response
// otherwise.
func (s *Server) system(w http.ResponseWriter, r *http.Request) (*System, bool) {
	sys, err := s.Backend.System(r.Context())
	if err != nil {
		s.Log.Error(err, "reading the guest")
		writeError(w, http.StatusInternalServerError, errorCodeGeneral, err.Error())
		return nil, false
	}
	if r.PathValue("id") != sys.ID {
		writeError(w, http.StatusNotFound, errorCodeNotFound, "no such system: "+r.PathValue("id"))
		return nil, false
	}
	return sys, true
}

// decodeBody reads a JSON request body into v, writing the error response on failure.
func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	body := http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	if err := json.NewDecoder(body).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, errorCodeGeneral, "malformed JSON body: "+err.Error())
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set(headerContentType, contentTypeJSON)
	w.Header().Set(headerODataVersion, odataVersion)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, redfishError{Error: redfishErrorBody{Code: code, Message: message}})
}

// writeBackendError maps a Backend action error to a response.
func (s *Server) writeBackendError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrUnsupportedReset) {
		writeError(w, http.StatusBadRequest, errorCodeUnsupported, err.Error())
		return
	}
	s.Log.Error(err, "acting on the guest")
	writeError(w, http.StatusInternalServerError, errorCodeGeneral, err.Error())
}
