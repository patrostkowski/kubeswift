package redfish

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/go-logr/logr"
	"github.com/stmcginnis/gofish"
	"github.com/stmcginnis/gofish/schemas"
)

const (
	testGuest    = "fake-0"
	testUser     = "admin"
	testPassword = "s3cret"
	testMAC      = "52:54:00:00:10:01"
	testIP       = "172.22.0.150"
)

type fakeBackend struct {
	mu       sync.Mutex
	system   System
	resets   []schemas.ResetType
	override []BootOverride
}

func (f *fakeBackend) System(context.Context) (*System, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sys := f.system
	return &sys, nil
}

func (f *fakeBackend) Reset(_ context.Context, t schemas.ResetType) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resets = append(f.resets, t)
	return nil
}

func (f *fakeBackend) SetBootOverride(_ context.Context, o BootOverride) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.override = append(f.override, o)
	f.system.BootOverride = o
	return nil
}

func newTestService(t *testing.T) (*fakeBackend, *httptest.Server) {
	t.Helper()
	backend := &fakeBackend{system: System{
		ID:           testGuest,
		UUID:         "0d5f6a5e-1b7e-4c42-9d64-1f0e2c3b4a59",
		PowerState:   schemas.OffPowerState,
		BootOverride: BootOverride{Target: schemas.NoneBootSource, Enabled: schemas.DisabledBootSourceOverrideEnabled},
		Interfaces:   []Interface{{ID: "provisioning", MAC: testMAC, IPv4: testIP}},
	}}
	srv := &Server{
		Backend:      backend,
		Authenticate: func(u, p string) bool { return u == testUser && p == testPassword },
		Log:          logr.Discard(),
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return backend, ts
}

// connect opens a gofish client the way Beskar7 does (Basic auth, no session).
func connect(t *testing.T, ts *httptest.Server, password string) *gofish.APIClient {
	t.Helper()
	c, err := gofish.ConnectContext(context.Background(), gofish.ClientConfig{
		Endpoint:   ts.URL,
		Username:   testUser,
		Password:   password,
		BasicAuth:  true,
		HTTPClient: ts.Client(),
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(c.Logout)
	return c
}

func firstSystem(t *testing.T, c *gofish.APIClient) *schemas.ComputerSystem {
	t.Helper()
	systems, err := c.Service.Systems()
	if err != nil {
		t.Fatalf("Systems: %v", err)
	}
	if len(systems) != 1 {
		t.Fatalf("systems = %d, want 1", len(systems))
	}
	return systems[0]
}

// Beskar7's GetSystemInfo and GetPowerState.
func TestGofish_SystemInfoAndPower(t *testing.T) {
	_, ts := newTestService(t)
	sys := firstSystem(t, connect(t, ts, testPassword))

	if sys.ID != testGuest || sys.Manufacturer != systemManufacturer || sys.Model != systemModel {
		t.Errorf("system = %s/%s/%s, want %s/%s/%s", sys.ID, sys.Manufacturer, sys.Model, testGuest, systemManufacturer, systemModel)
	}
	if sys.SerialNumber == "" || sys.Status.State != schemas.EnabledState || sys.Status.Health != schemas.OKHealth {
		t.Errorf("serial=%q status=%+v, want a serial and Enabled/OK", sys.SerialNumber, sys.Status)
	}
	if sys.PowerState != schemas.OffPowerState {
		t.Errorf("PowerState = %s, want Off", sys.PowerState)
	}
}

// Beskar7's SetPowerState, ForcePowerOff and Reset.
func TestGofish_Reset(t *testing.T) {
	backend, ts := newTestService(t)
	sys := firstSystem(t, connect(t, ts, testPassword))

	for _, rt := range []schemas.ResetType{
		schemas.OnResetType, schemas.GracefulShutdownResetType, schemas.ForceOffResetType, schemas.ForceRestartResetType,
	} {
		if _, err := sys.Reset(rt); err != nil {
			t.Fatalf("Reset(%s): %v", rt, err)
		}
	}
	want := []schemas.ResetType{schemas.OnResetType, schemas.GracefulShutdownResetType, schemas.ForceOffResetType, schemas.ForceRestartResetType}
	if len(backend.resets) != len(want) {
		t.Fatalf("resets = %v, want %v", backend.resets, want)
	}
	for i := range want {
		if backend.resets[i] != want[i] {
			t.Errorf("reset %d = %s, want %s", i, backend.resets[i], want[i])
		}
	}

	if _, err := sys.Reset(schemas.NmiResetType); err == nil {
		t.Error("Nmi must be refused")
	}
}

// Beskar7's SetBootSourcePXE and ClearBootSourceOverride.
func TestGofish_BootOverride(t *testing.T) {
	backend, ts := newTestService(t)
	sys := firstSystem(t, connect(t, ts, testPassword))

	if err := sys.SetBoot(&schemas.Boot{
		BootSourceOverrideTarget:  schemas.PxeBootSource,
		BootSourceOverrideEnabled: schemas.OnceBootSourceOverrideEnabled,
	}); err != nil {
		t.Fatalf("SetBoot Pxe Once: %v", err)
	}
	if err := sys.SetBoot(&schemas.Boot{
		BootSourceOverrideEnabled: schemas.DisabledBootSourceOverrideEnabled,
		BootSourceOverrideTarget:  schemas.NoneBootSource,
	}); err != nil {
		t.Fatalf("SetBoot clear: %v", err)
	}
	want := []BootOverride{
		{Target: schemas.PxeBootSource, Enabled: schemas.OnceBootSourceOverrideEnabled},
		{Target: schemas.NoneBootSource, Enabled: schemas.DisabledBootSourceOverrideEnabled},
	}
	if len(backend.override) != 2 || backend.override[0] != want[0] || backend.override[1] != want[1] {
		t.Errorf("overrides = %+v, want %+v", backend.override, want)
	}

	if err := sys.SetBoot(&schemas.Boot{BootSourceOverrideTarget: "Cd"}); err == nil {
		t.Error("an unsupported target must be refused")
	}
}

// Beskar7's GetNetworkAddresses.
func TestGofish_EthernetInterfaces(t *testing.T) {
	_, ts := newTestService(t)
	nics, err := firstSystem(t, connect(t, ts, testPassword)).EthernetInterfaces()
	if err != nil {
		t.Fatalf("EthernetInterfaces: %v", err)
	}
	if len(nics) != 1 || nics[0].MACAddress != testMAC {
		t.Fatalf("nics = %+v, want one with MAC %s", nics, testMAC)
	}
	if len(nics[0].IPv4Addresses) != 1 || nics[0].IPv4Addresses[0].Address != testIP {
		t.Errorf("IPv4 = %+v, want %s", nics[0].IPv4Addresses, testIP)
	}
}

func TestAuth(t *testing.T) {
	_, ts := newTestService(t)
	if _, err := connect(t, ts, "wrong").Service.Systems(); err == nil {
		t.Error("a wrong password must not list systems")
	}

	resp, err := http.Get(ts.URL + pathSystems)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || !strings.HasPrefix(resp.Header.Get(headerAuthenticate), "Basic") {
		t.Errorf("unauthenticated = %d %q, want 401 with a Basic challenge", resp.StatusCode, resp.Header.Get(headerAuthenticate))
	}
}

func TestUnknownSystemIsNotFound(t *testing.T) {
	_, ts := newTestService(t)
	req, _ := http.NewRequest(http.MethodGet, ts.URL+pathSystems+"/other", nil)
	req.SetBasicAuth(testUser, testPassword)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want 404", resp.StatusCode)
	}
}

func TestMergeBootOverride(t *testing.T) {
	off := BootOverride{Target: schemas.NoneBootSource, Enabled: schemas.DisabledBootSourceOverrideEnabled}
	cases := []struct {
		name    string
		patch   schemas.Boot
		want    BootOverride
		wantErr bool
	}{
		{name: "target alone is once", patch: schemas.Boot{BootSourceOverrideTarget: schemas.PxeBootSource},
			want: BootOverride{Target: schemas.PxeBootSource, Enabled: schemas.OnceBootSourceOverrideEnabled}},
		{name: "continuous", patch: schemas.Boot{BootSourceOverrideTarget: schemas.PxeBootSource, BootSourceOverrideEnabled: schemas.ContinuousBootSourceOverrideEnabled},
			want: BootOverride{Target: schemas.PxeBootSource, Enabled: schemas.ContinuousBootSourceOverrideEnabled}},
		{name: "disabled clears", patch: schemas.Boot{BootSourceOverrideTarget: schemas.PxeBootSource, BootSourceOverrideEnabled: schemas.DisabledBootSourceOverrideEnabled},
			want: off},
		{name: "uefi mode accepted", patch: schemas.Boot{BootSourceOverrideTarget: schemas.HddBootSource, BootSourceOverrideMode: schemas.UEFIBootSourceOverrideMode},
			want: BootOverride{Target: schemas.HddBootSource, Enabled: schemas.OnceBootSourceOverrideEnabled}},
		{name: "legacy mode refused", patch: schemas.Boot{BootSourceOverrideMode: schemas.LegacyBootSourceOverrideMode}, wantErr: true},
		{name: "unknown enabled refused", patch: schemas.Boot{BootSourceOverrideEnabled: "Sometimes"}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, msg := mergeBootOverride(off, &tc.patch)
			if (msg != "") != tc.wantErr {
				t.Fatalf("msg = %q, wantErr %v", msg, tc.wantErr)
			}
			if !tc.wantErr && got != tc.want {
				t.Errorf("override = %+v, want %+v", got, tc.want)
			}
		})
	}
}
