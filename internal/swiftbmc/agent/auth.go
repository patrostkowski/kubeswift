package agent

import (
	"crypto/subtle"
	"os"
	"path/filepath"
	"strings"

	"github.com/kubeswift-io/kubeswift/internal/swiftbmc/redfish"
)

// Keys of the auth Secret, mounted as files.
const (
	authKeyUsername = "username"
	authKeyPassword = "password"
)

// FileAuthenticator checks Basic auth against the auth Secret mounted at dir.
// The files are read on each request, so a rotated Secret applies without a
// restart.
func FileAuthenticator(dir string) redfish.Authenticator {
	return func(username, password string) bool {
		wantUser, err := readSecretFile(dir, authKeyUsername)
		if err != nil || wantUser == "" {
			return false
		}
		wantPass, err := readSecretFile(dir, authKeyPassword)
		if err != nil || wantPass == "" {
			return false
		}
		userOK := subtle.ConstantTimeCompare([]byte(username), []byte(wantUser))
		passOK := subtle.ConstantTimeCompare([]byte(password), []byte(wantPass))
		return userOK&passOK == 1
	}
}

func readSecretFile(dir, key string) (string, error) {
	b, err := os.ReadFile(filepath.Join(dir, key))
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(b), "\r\n"), nil
}
