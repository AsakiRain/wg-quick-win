package daemon

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/wg-quick-win/wg-quick-win/wgconfig"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

type fakeStarter struct {
	calls   map[string]int
	fail    map[string]int
	configs []*wgconfig.InterfaceConfig
}

func (f *fakeStarter) StartInterface(cfg *wgconfig.InterfaceConfig) error {
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	f.calls[cfg.Name]++
	if f.fail != nil && f.fail[cfg.Name] > 0 {
		f.fail[cfg.Name]--
		return errors.New("fail once")
	}
	f.configs = append(f.configs, cfg)
	return nil
}

func TestStartOnBootBasic(t *testing.T) {
	dir := t.TempDir()
	mustWriteIface(t, filepath.Join(dir, "wg0.conf"))
	mustWriteIface(t, filepath.Join(dir, "wg1.conf"))

	cfg := wgconfig.DefaultGlobalConfig()
	cfg.StartOnBoot.Enabled = true
	cfg.StartOnBoot.ConfigDir = dir
	cfg.StartOnBoot.OnlyIfaces = []string{"wg0"}

	st := &fakeStarter{}
	if err := StartOnBoot(cfg, st); err != nil {
		t.Fatalf("StartOnBoot failed: %v", err)
	}

	if st.calls["wg0"] == 0 {
		t.Fatal("wg0 should be started")
	}
	if st.calls["wg1"] != 0 {
		t.Fatal("wg1 should not be started")
	}
}

func TestStartOnBootRetry(t *testing.T) {
	dir := t.TempDir()
	mustWriteIface(t, filepath.Join(dir, "wg0.conf"))

	cfg := wgconfig.DefaultGlobalConfig()
	cfg.StartOnBoot.Enabled = true
	cfg.StartOnBoot.ConfigDir = dir

	st := &fakeStarter{fail: map[string]int{"wg0": 2}}
	if err := StartOnBoot(cfg, st); err != nil {
		t.Fatalf("StartOnBoot failed: %v", err)
	}

	if st.calls["wg0"] != 3 {
		t.Fatalf("wg0 should retry 3 times, got %d", st.calls["wg0"])
	}
}

func TestStartOnBootValidation(t *testing.T) {
	if err := StartOnBoot(nil, &fakeStarter{}); err == nil {
		t.Fatal("nil cfg should fail")
	}
	if err := StartOnBoot(wgconfig.DefaultGlobalConfig(), nil); err == nil {
		t.Fatal("nil starter should fail")
	}
}

func TestResolvingStarterResolvesDomainEndpoint(t *testing.T) {
	peer := testPeerKey(t)
	st := &fakeStarter{}
	starter := newResolvingStarter(
		&fakeResolver{ips: map[string][]net.IP{"peer.example.com": {net.ParseIP("203.0.113.10")}}},
		st,
	)

	if err := starter.StartInterface(testDDNSInterface("wg0", peer, "peer.example.com", 51820)); err != nil {
		t.Fatalf("start failed: %v", err)
	}
	if len(st.configs) != 1 {
		t.Fatalf("expected one config, got %d", len(st.configs))
	}
	endpoint := st.configs[0].Peers[0].Endpoint
	if endpoint == nil || !endpoint.IP.Equal(net.ParseIP("203.0.113.10")) || endpoint.Zone != "" {
		t.Fatalf("domain endpoint should be resolved, got %#v", endpoint)
	}
}

func mustWriteIface(t *testing.T, path string) {
	t.Helper()
	pk, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatalf("gen key failed: %v", err)
	}
	content := "[Interface]\nPrivateKey = " + pk.String() + "\nAddress = 10.0.0.1/24\n"
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("write iface failed: %v", err)
	}
}
