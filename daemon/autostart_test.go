package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wg-quick-win/wg-quick-win/wgconfig"
	"github.com/wg-quick-win/wg-quick-win/wireguard"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

type fakeStarter struct {
	mu      sync.Mutex
	calls   map[string]int
	fail    map[string]int
	configs []*wgconfig.InterfaceConfig
	status  map[string]*wireguard.Status
}

func (f *fakeStarter) StartInterface(cfg *wgconfig.InterfaceConfig) error {
	f.mu.Lock()
	defer f.mu.Unlock()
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

func (f *fakeStarter) GetStatus(name string) (*wireguard.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.status == nil {
		return nil, fmt.Errorf("interface %s not found", name)
	}
	status, ok := f.status[name]
	if !ok {
		return nil, fmt.Errorf("interface %s not found", name)
	}
	return status, nil
}

func (f *fakeStarter) callCount(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[name]
}

type fakePreflightStarter struct {
	err error
}

func (f *fakePreflightStarter) PreflightInterface(cfg *wgconfig.InterfaceConfig) error {
	return f.err
}

func (f *fakePreflightStarter) StartInterface(cfg *wgconfig.InterfaceConfig) error {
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

func TestStartOnBootReportsFailures(t *testing.T) {
	dir := t.TempDir()
	mustWriteIface(t, filepath.Join(dir, "wg0.conf"))

	cfg := wgconfig.DefaultGlobalConfig()
	cfg.StartOnBoot.Enabled = true
	cfg.StartOnBoot.ConfigDir = dir

	var logs []string
	st := &fakeStarter{fail: map[string]int{"wg0": 3}}
	err := StartOnBootWithReporter(cfg, st, func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	})
	if err != nil {
		t.Fatalf("StartOnBoot should ignore single interface failures: %v", err)
	}
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "开机启动接口失败 interface=wg0") {
		t.Fatalf("failure should be reported, got logs:\n%s", joined)
	}
}

func TestStartOnBootSkipsRunningInterface(t *testing.T) {
	dir := t.TempDir()
	mustWriteIface(t, filepath.Join(dir, "wg0.conf"))

	cfg := wgconfig.DefaultGlobalConfig()
	cfg.StartOnBoot.Enabled = true
	cfg.StartOnBoot.ConfigDir = dir

	st := &fakeStarter{status: map[string]*wireguard.Status{
		"wg0": {Name: "wg0", Running: true},
	}}
	if err := StartOnBoot(cfg, st); err != nil {
		t.Fatalf("StartOnBoot failed: %v", err)
	}
	if got := st.callCount("wg0"); got != 0 {
		t.Fatalf("running interface should not be started again, got %d calls", got)
	}
}

func TestStartOnBootMonitorRetriesAcrossTicks(t *testing.T) {
	dir := t.TempDir()
	mustWriteIface(t, filepath.Join(dir, "wg0.conf"))

	cfg := wgconfig.DefaultGlobalConfig()
	cfg.StartOnBoot.Enabled = true
	cfg.StartOnBoot.ConfigDir = dir

	st := &fakeStarter{fail: map[string]int{"wg0": 3}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- startOnBootMonitorWithInterval(ctx, cfg, st, nil, 10*time.Millisecond)
	}()

	deadline := time.After(time.Second)
	for {
		if st.callCount("wg0") >= 4 {
			cancel()
			break
		}
		select {
		case <-deadline:
			t.Fatalf("monitor should retry on later ticks, got %d calls", st.callCount("wg0"))
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("monitor returned error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("monitor did not stop")
	}
}

func TestStartOnBootHonorsManualDownUntilExplicitAllow(t *testing.T) {
	dir := t.TempDir()
	mustWriteIface(t, filepath.Join(dir, "wg0.conf"))

	cfg := wgconfig.DefaultGlobalConfig()
	cfg.StartOnBoot.Enabled = true
	cfg.StartOnBoot.ConfigDir = dir

	intents := NewAutoStartIntents()
	intents.Suppress("wg0")
	st := &fakeStarter{}
	starter := newAutoStartIntentStarter(st, NewInterfaceLocks(), intents)

	if err := StartOnBoot(cfg, starter); err != nil {
		t.Fatalf("StartOnBoot failed: %v", err)
	}
	if got := st.callCount("wg0"); got != 0 {
		t.Fatalf("manually stopped interface should remain stopped, got %d starts", got)
	}

	intents.Allow("wg0")
	if err := StartOnBoot(cfg, starter); err != nil {
		t.Fatalf("StartOnBoot after allow failed: %v", err)
	}
	if got := st.callCount("wg0"); got != 1 {
		t.Fatalf("explicit allow should restore automatic start, got %d starts", got)
	}
}

func TestStartOnBootWarnsWhenOnlyIfacesEmpty(t *testing.T) {
	dir := t.TempDir()
	mustWriteIface(t, filepath.Join(dir, "wg0.conf"))

	cfg := wgconfig.DefaultGlobalConfig()
	cfg.StartOnBoot.Enabled = true
	cfg.StartOnBoot.ConfigDir = dir

	var logs []string
	if err := StartOnBootWithReporter(cfg, &fakeStarter{}, func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}); err != nil {
		t.Fatalf("StartOnBoot failed: %v", err)
	}
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "only_ifaces 为空") {
		t.Fatalf("empty only_ifaces warning should be reported, got logs:\n%s", joined)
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

func TestResolvingStarterReportsResolvedEndpoint(t *testing.T) {
	peer := testPeerKey(t)
	st := &fakeStarter{}
	starter := newResolvingStarter(
		&fakeResolver{ips: map[string][]net.IP{"peer.example.com": {net.ParseIP("203.0.113.10")}}},
		st,
	)

	var logs []string
	progress := starter.(progressInterfaceStarter)
	if err := progress.StartInterfaceWithProgress(testDDNSInterface("wg0", peer, "peer.example.com", 51820), func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}); err != nil {
		t.Fatalf("start failed: %v", err)
	}

	joined := strings.Join(logs, "\n")
	for _, want := range []string{"endpoint 解析开始", "peer.example.com:51820", "resolved_ips=203.0.113.10", "selected=203.0.113.10:51820"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("resolve progress should contain %q, got logs:\n%s", want, joined)
		}
	}
}

func TestResolvingStarterPreflightsBeforeDNS(t *testing.T) {
	preflightErr := errors.New("missing dependency")
	res := &fakeResolver{ips: map[string][]net.IP{"peer.example.com": {net.ParseIP("203.0.113.10")}}}
	starter := newResolvingStarter(res, &fakePreflightStarter{err: preflightErr})

	err := starter.StartInterface(testDDNSInterface("wg0", testPeerKey(t), "peer.example.com", 51820))
	if !errors.Is(err, preflightErr) {
		t.Fatalf("expected preflight error, got %v", err)
	}
	if len(res.queries) != 0 {
		t.Fatalf("DNS should not run after preflight failure, got %v", res.queries)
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
