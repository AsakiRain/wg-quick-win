package daemon

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/wg-quick-win/wg-quick-win/internal/buildinfo"
	"github.com/wg-quick-win/wg-quick-win/ipc"
	"github.com/wg-quick-win/wg-quick-win/wgconfig"
	"github.com/wg-quick-win/wg-quick-win/wireguard"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

type fakeInterfaceManager struct {
	started      []string
	configs      []*wgconfig.InterfaceConfig
	stopped      []string
	statuses     map[string]*wireguard.Status
	updates      []endpointUpdate
	preflightErr error
	preflighted  []string
}

func (m *fakeInterfaceManager) StartInterface(cfg *wgconfig.InterfaceConfig) error {
	m.started = append(m.started, cfg.Name)
	m.configs = append(m.configs, cfg)
	if m.statuses == nil {
		m.statuses = map[string]*wireguard.Status{}
	}
	m.statuses[cfg.Name] = &wireguard.Status{Name: cfg.Name, Running: true, WgBin: cfg.WgBin}
	return nil
}

func (m *fakeInterfaceManager) PreflightInterface(cfg *wgconfig.InterfaceConfig) error {
	m.preflighted = append(m.preflighted, cfg.Name)
	return m.preflightErr
}

func (m *fakeInterfaceManager) StopInterface(name string) error {
	m.stopped = append(m.stopped, name)
	if m.statuses != nil {
		delete(m.statuses, name)
	}
	return nil
}

func (m *fakeInterfaceManager) GetStatus(name string) (*wireguard.Status, error) {
	if st, ok := m.statuses[name]; ok {
		return st, nil
	}
	return nil, errNotFound(name)
}

func (m *fakeInterfaceManager) ListInterfaces() []string {
	out := make([]string, 0, len(m.statuses))
	for name := range m.statuses {
		out = append(out, name)
	}
	return out
}

func (m *fakeInterfaceManager) UpdatePeerEndpoint(iface string, peer wgtypes.Key, endpoint *net.UDPAddr) error {
	m.updates = append(m.updates, endpointUpdate{iface: iface, peer: peer, endpoint: endpoint})
	return nil
}

type errNotFound string

func (e errNotFound) Error() string {
	return "not found: " + string(e)
}

func TestIPCHandlerUpDownStatus(t *testing.T) {
	dir := t.TempDir()
	mustWriteIface(t, filepath.Join(dir, "wg0.conf"))

	cfg := wgconfig.DefaultGlobalConfig()
	cfg.StartOnBoot.ConfigDir = dir
	manager := &fakeInterfaceManager{statuses: map[string]*wireguard.Status{}}
	handler := &IPCHandler{cfg: cfg, manager: manager}

	if _, err := handler.Handle(context.Background(), &ipc.Request{Type: ipc.RequestUp, Interface: "wg0"}); err != nil {
		t.Fatalf("up failed: %v", err)
	}
	if len(manager.started) != 1 || manager.started[0] != "wg0" {
		t.Fatalf("unexpected starts: %#v", manager.started)
	}

	data, err := handler.Handle(context.Background(), &ipc.Request{Type: ipc.RequestStatus, Interface: "wg0"})
	if err != nil {
		t.Fatalf("status failed: %v", err)
	}
	status, ok := data.(*wireguard.Status)
	if !ok || status.Name != "wg0" || !status.Running {
		t.Fatalf("unexpected status: %#v", data)
	}

	if _, err := handler.Handle(context.Background(), &ipc.Request{Type: ipc.RequestDown, Interface: "wg0"}); err != nil {
		t.Fatalf("down failed: %v", err)
	}
	if len(manager.stopped) != 1 || manager.stopped[0] != "wg0" {
		t.Fatalf("unexpected stops: %#v", manager.stopped)
	}
}

func TestIPCHandlerManualIntentLifecycle(t *testing.T) {
	dir := t.TempDir()
	mustWriteIface(t, filepath.Join(dir, "wg0.conf"))

	cfg := wgconfig.DefaultGlobalConfig()
	cfg.StartOnBoot.ConfigDir = dir
	manager := &fakeInterfaceManager{statuses: map[string]*wireguard.Status{
		"wg0": {Name: "wg0", Running: true},
	}}
	intents := NewAutoStartIntents()
	handler := &IPCHandler{cfg: cfg, manager: manager, intents: intents}

	if _, err := handler.Handle(context.Background(), &ipc.Request{Type: ipc.RequestDown, Interface: "wg0"}); err != nil {
		t.Fatalf("down failed: %v", err)
	}
	if !intents.IsSuppressed("wg0") {
		t.Fatal("successful down should suppress automatic start")
	}

	if _, err := handler.Handle(context.Background(), &ipc.Request{Type: ipc.RequestUp, Interface: "wg0"}); err != nil {
		t.Fatalf("up failed: %v", err)
	}
	if intents.IsSuppressed("wg0") {
		t.Fatal("explicit up should restore automatic start")
	}

	intents.Suppress("wg0")
	if _, err := handler.Handle(context.Background(), &ipc.Request{Type: ipc.RequestSync, Interface: "wg0"}); err != nil {
		t.Fatalf("sync failed: %v", err)
	}
	if intents.IsSuppressed("wg0") {
		t.Fatal("explicit sync should restore automatic start")
	}
}

func TestIPCHandlerUpResolvesDomainEndpointBeforeStart(t *testing.T) {
	dir := t.TempDir()
	mustWriteDomainIface(t, filepath.Join(dir, "wg0.conf"), "peer.example.com")

	cfg := wgconfig.DefaultGlobalConfig()
	cfg.StartOnBoot.ConfigDir = dir
	manager := &fakeInterfaceManager{statuses: map[string]*wireguard.Status{}}
	handler := &IPCHandler{
		cfg:      cfg,
		resolver: &fakeResolver{ips: map[string][]net.IP{"peer.example.com": {net.ParseIP("203.0.113.10")}}},
		manager:  manager,
	}

	if _, err := handler.Handle(context.Background(), &ipc.Request{Type: ipc.RequestUp, Interface: "wg0"}); err != nil {
		t.Fatalf("up failed: %v", err)
	}
	if len(manager.configs) != 1 {
		t.Fatalf("expected one started config, got %d", len(manager.configs))
	}
	endpoint := manager.configs[0].Peers[0].Endpoint
	if endpoint == nil || !endpoint.IP.Equal(net.ParseIP("203.0.113.10")) || endpoint.Zone != "" {
		t.Fatalf("domain endpoint should be resolved before start, got %#v", endpoint)
	}
}

func TestIPCHandlerUpPreflightBeforeResolvingEndpoint(t *testing.T) {
	dir := t.TempDir()
	mustWriteDomainIface(t, filepath.Join(dir, "wg0.conf"), "peer.example.com")

	cfg := wgconfig.DefaultGlobalConfig()
	cfg.StartOnBoot.ConfigDir = dir
	res := &fakeResolver{ips: map[string][]net.IP{"peer.example.com": {net.ParseIP("203.0.113.10")}}}
	manager := &fakeInterfaceManager{statuses: map[string]*wireguard.Status{}, preflightErr: errors.New("缺少 wintun")}
	handler := &IPCHandler{
		cfg:      cfg,
		resolver: res,
		manager:  manager,
	}

	if _, err := handler.Handle(context.Background(), &ipc.Request{Type: ipc.RequestUp, Interface: "wg0"}); err == nil {
		t.Fatal("up should fail on preflight")
	}
	if len(manager.preflighted) != 1 || manager.preflighted[0] != "wg0" {
		t.Fatalf("preflight should run once before start, got %#v", manager.preflighted)
	}
	if len(res.queries) != 0 {
		t.Fatalf("endpoint should not resolve after preflight failure, got %#v", res.queries)
	}
	if len(manager.started) != 0 {
		t.Fatalf("interface should not start after preflight failure, got %#v", manager.started)
	}
}

func TestIPCHandlerSyncRestartsRunningInterface(t *testing.T) {
	dir := t.TempDir()
	mustWriteIface(t, filepath.Join(dir, "wg0.conf"))

	cfg := wgconfig.DefaultGlobalConfig()
	cfg.StartOnBoot.ConfigDir = dir
	manager := &fakeInterfaceManager{statuses: map[string]*wireguard.Status{
		"wg0": {Name: "wg0", Running: true},
	}}
	handler := &IPCHandler{cfg: cfg, manager: manager}

	if _, err := handler.Handle(context.Background(), &ipc.Request{Type: ipc.RequestSync, Interface: "wg0"}); err != nil {
		t.Fatalf("sync failed: %v", err)
	}
	if len(manager.stopped) != 1 || manager.stopped[0] != "wg0" {
		t.Fatalf("sync should stop existing interface, got %#v", manager.stopped)
	}
	if len(manager.started) != 1 || manager.started[0] != "wg0" {
		t.Fatalf("sync should start interface, got %#v", manager.started)
	}
}

func TestIPCHandlerDDNSForceUpdate(t *testing.T) {
	dir := t.TempDir()
	mustWriteDomainIface(t, filepath.Join(dir, "wg0.conf"), "peer.example.com")

	cfg := wgconfig.DefaultGlobalConfig()
	cfg.StartOnBoot.ConfigDir = dir
	cfg.DDNS.Enabled = true
	manager := &fakeInterfaceManager{statuses: map[string]*wireguard.Status{
		"wg0": {Name: "wg0", Running: true},
	}}
	handler := &IPCHandler{
		cfg:      cfg,
		resolver: &fakeResolver{ips: map[string][]net.IP{"peer.example.com": {net.ParseIP("203.0.113.10")}}},
		manager:  manager,
	}

	out, err := handler.Handle(context.Background(), &ipc.Request{Type: ipc.RequestDDNSForceUpdate, Interface: "wg0"})
	if err != nil {
		t.Fatalf("ddns force update failed: %v", err)
	}
	if len(manager.updates) != 1 {
		t.Fatalf("expected one endpoint update, got %d", len(manager.updates))
	}
	if manager.updates[0].iface != "wg0" || !manager.updates[0].endpoint.IP.Equal(net.ParseIP("203.0.113.10")) {
		t.Fatalf("unexpected update: %#v", manager.updates[0])
	}
	resp, ok := out.(map[string]string)
	if !ok || !strings.Contains(resp["output"], "endpoint=peer.example.com:51820") || !strings.Contains(resp["output"], "previous_ip=-") || !strings.Contains(resp["output"], "resolved_ip=203.0.113.10") || !strings.Contains(resp["output"], "status=updated") {
		t.Fatalf("unexpected output: %#v", out)
	}
}

func TestIPCHandlerDDNSForceUpdateSkipsStoppedInterface(t *testing.T) {
	dir := t.TempDir()
	mustWriteDomainIface(t, filepath.Join(dir, "wg0.conf"), "peer.example.com")

	cfg := wgconfig.DefaultGlobalConfig()
	cfg.StartOnBoot.ConfigDir = dir
	cfg.DDNS.Enabled = true
	manager := &fakeInterfaceManager{statuses: map[string]*wireguard.Status{}}
	handler := &IPCHandler{
		cfg:      cfg,
		resolver: &fakeResolver{ips: map[string][]net.IP{"peer.example.com": {net.ParseIP("203.0.113.10")}}},
		manager:  manager,
	}

	out, err := handler.Handle(context.Background(), &ipc.Request{Type: ipc.RequestDDNSForceUpdate, Interface: "wg0"})
	if err != nil {
		t.Fatalf("ddns force update should return report: %v", err)
	}
	if len(manager.updates) != 0 {
		t.Fatalf("stopped interface should not be updated, got %d updates", len(manager.updates))
	}
	resp, ok := out.(map[string]string)
	if !ok || !strings.Contains(resp["output"], "endpoint=peer.example.com:51820") || !strings.Contains(resp["output"], "previous_ip=-") || !strings.Contains(resp["output"], "resolved_ip=-") || !strings.Contains(resp["output"], "status=skipped: interface not running") {
		t.Fatalf("unexpected output: %#v", out)
	}
}

func TestNewIPCHandlerValidation(t *testing.T) {
	if _, err := NewIPCHandler(nil); err == nil {
		t.Fatal("nil runtime should fail")
	}
	if _, err := NewIPCHandler(&Runtime{}); err == nil {
		t.Fatal("missing config should fail")
	}
	if _, err := NewIPCHandler(&Runtime{Config: wgconfig.DefaultGlobalConfig()}); err == nil {
		t.Fatal("missing manager should fail")
	}
}

func TestIPCHandlerVersion(t *testing.T) {
	handler := &IPCHandler{cfg: wgconfig.DefaultGlobalConfig(), manager: &fakeInterfaceManager{}}
	out, err := handler.Handle(context.Background(), &ipc.Request{Type: ipc.RequestVersion})
	if err != nil {
		t.Fatalf("version failed: %v", err)
	}
	data, ok := out.(buildinfo.Info)
	if !ok {
		t.Fatalf("unexpected version response: %#v", out)
	}
	if data.Version == "" || data.GoOS == "" || data.GoArch == "" {
		t.Fatalf("version response missing fields: %#v", data)
	}
}

func TestIPCServerComponentStartStop(t *testing.T) {
	listener := newBlockingListener()
	component := newIPCServerComponent(
		func() (net.Listener, error) { return listener, nil },
		&IPCHandler{cfg: wgconfig.DefaultGlobalConfig(), manager: &fakeInterfaceManager{}},
	)

	if err := component.Start(context.Background()); err != nil {
		t.Fatalf("start failed: %v", err)
	}
	if err := component.Stop(context.Background()); err != nil {
		t.Fatalf("stop failed: %v", err)
	}
}

type blockingListener struct {
	closed chan struct{}
	once   sync.Once
}

func newBlockingListener() *blockingListener {
	return &blockingListener{closed: make(chan struct{})}
}

func (l *blockingListener) Accept() (net.Conn, error) {
	<-l.closed
	return nil, net.ErrClosed
}

func (l *blockingListener) Close() error {
	l.once.Do(func() {
		close(l.closed)
	})
	return nil
}

func (l *blockingListener) Addr() net.Addr {
	return fakeAddr("ipc-test")
}

type fakeAddr string

func (a fakeAddr) Network() string { return "fake" }
func (a fakeAddr) String() string  { return string(a) }
