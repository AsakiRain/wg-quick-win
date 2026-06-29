package wireguard

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wg-quick-win/wg-quick-win/wgconfig"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

type fakeNetConfig struct {
	addresses []string
	mtus      []int
	dns       [][]net.IP
	routes    []string
	deleted   []string
}

func (f *fakeNetConfig) SetIPAddress(iface, ip, mask string) error {
	f.addresses = append(f.addresses, iface+" "+ip+" "+mask)
	return nil
}

func (f *fakeNetConfig) SetMTU(iface string, mtu int) error {
	f.mtus = append(f.mtus, mtu)
	return nil
}

func (f *fakeNetConfig) AddRoute(dest, iface string, metric int) error {
	f.routes = append(f.routes, iface+" "+dest)
	return nil
}

func (f *fakeNetConfig) DeleteRoute(dest, iface string) error {
	f.deleted = append(f.deleted, iface+" "+dest)
	return nil
}

func (f *fakeNetConfig) SetDNS(iface string, dns []net.IP) error {
	f.dns = append(f.dns, append([]net.IP(nil), dns...))
	return nil
}

func TestWgBinManagerStartStop(t *testing.T) {
	mgr := NewWgBinManager(os.Args[0], "")
	mgr.newInstance = func(name, bin string) *WgBinInstance {
		inst := NewWgBinInstance(name, bin)
		inst.BinArgs = []string{"-test.run=TestWgBinHelperProcess", "--"}
		inst.Env = []string{"WG_HELPER_PROCESS=1"}
		return inst
	}
	mgr.newUAPI = func(iface string) (*UAPIClient, error) {
		return NewUAPIClientWithBackend(iface, &mockBackend{})
	}
	mgr.netcfg = nil

	cfg := &wgconfig.InterfaceConfig{
		Name:  "sleep",
		WgBin: os.Args[0],
	}

	if err := mgr.StartInterface(cfg); err != nil {
		t.Fatalf("start interface failed: %v", err)
	}

	lst := mgr.ListInterfaces()
	if len(lst) != 1 || lst[0] != "sleep" {
		t.Fatalf("unexpected list: %#v", lst)
	}

	st, err := mgr.GetStatus("sleep")
	if err != nil {
		t.Fatalf("get status failed: %v", err)
	}
	if !st.Running {
		t.Fatal("status should be running")
	}

	if err := mgr.StopInterface("sleep"); err != nil {
		t.Fatalf("stop interface failed: %v", err)
	}

	if len(mgr.ListInterfaces()) != 0 {
		t.Fatal("manager should be empty after stop")
	}
}

func TestWgBinManagerValidation(t *testing.T) {
	mgr := NewWgBinManager("", "")

	if err := mgr.StartInterface(nil); err == nil {
		t.Fatal("nil config should fail")
	}

	cfg := &wgconfig.InterfaceConfig{Name: "wg0"}
	if err := mgr.StartInterface(cfg); err == nil {
		t.Fatal("missing wgbin should fail")
	}
}

func TestWgBinManagerAppliesLogOptions(t *testing.T) {
	logDir := t.TempDir()
	mgr := NewWgBinManager(os.Args[0], "")
	mgr.SetLogDir(logDir)
	mgr.SetLogFlush(true)

	var captured *WgBinInstance
	mgr.newInstance = func(name, bin string) *WgBinInstance {
		inst := NewWgBinInstance(name, bin)
		inst.BinArgs = []string{"-test.run=TestWgBinHelperProcess", "--"}
		inst.Env = []string{"WG_HELPER_PROCESS=1"}
		captured = inst
		return inst
	}
	mgr.newUAPI = func(iface string) (*UAPIClient, error) {
		return NewUAPIClientWithBackend(iface, &mockBackend{})
	}
	mgr.netcfg = nil

	cfg := &wgconfig.InterfaceConfig{Name: "sleep", WgBin: os.Args[0]}
	if err := mgr.StartInterface(cfg); err != nil {
		t.Fatalf("start interface failed: %v", err)
	}
	defer mgr.StopAll()

	if captured == nil {
		t.Fatal("expected captured instance")
	}
	if captured.LogFile != filepath.Join(logDir, "sleep.log") {
		t.Fatalf("unexpected log file: %s", captured.LogFile)
	}
	if !captured.LogFlush {
		t.Fatal("expected log flush to be enabled")
	}
}

func TestWgBinManagerDuplicateStart(t *testing.T) {
	mgr := NewWgBinManager(os.Args[0], "")
	mgr.newInstance = func(name, bin string) *WgBinInstance {
		inst := NewWgBinInstance(name, bin)
		inst.BinArgs = []string{"-test.run=TestWgBinHelperProcess", "--"}
		inst.Env = []string{"WG_HELPER_PROCESS=1"}
		return inst
	}
	mgr.newUAPI = func(iface string) (*UAPIClient, error) {
		return NewUAPIClientWithBackend(iface, &mockBackend{})
	}
	mgr.netcfg = nil
	cfg := &wgconfig.InterfaceConfig{Name: "sleep", WgBin: os.Args[0]}

	if err := mgr.StartInterface(cfg); err != nil {
		t.Fatalf("first start failed: %v", err)
	}
	defer mgr.StopAll()

	if err := mgr.StartInterface(cfg); err == nil {
		t.Fatal("second start should fail")
	}
}

func TestWgBinManagerAutoCleanupOnExit(t *testing.T) {
	mgr := NewWgBinManager(os.Args[0], "")
	mgr.newInstance = func(name, bin string) *WgBinInstance {
		inst := NewWgBinInstance(name, bin)
		inst.BinArgs = []string{"-test.run=TestWgBinHelperProcess", "--"}
		inst.Env = []string{"WG_HELPER_PROCESS=1"}
		return inst
	}
	mgr.newUAPI = func(iface string) (*UAPIClient, error) {
		return NewUAPIClientWithBackend(iface, &mockBackend{})
	}
	mgr.netcfg = nil
	cfg := &wgconfig.InterfaceConfig{Name: "exit3", WgBin: os.Args[0]}

	if err := mgr.StartInterface(cfg); err != nil {
		t.Fatalf("start failed: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		if len(mgr.ListInterfaces()) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("instance should be auto-cleaned after process exit")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestWgBinManagerConfiguresNetwork(t *testing.T) {
	netcfg := &fakeNetConfig{}
	mgr := NewWgBinManager(os.Args[0], "")
	mgr.netcfg = netcfg
	mgr.newInstance = func(name, bin string) *WgBinInstance {
		inst := NewWgBinInstance(name, bin)
		inst.BinArgs = []string{"-test.run=TestWgBinHelperProcess", "--"}
		inst.Env = []string{"WG_HELPER_PROCESS=1"}
		return inst
	}
	mgr.newUAPI = func(iface string) (*UAPIClient, error) {
		return NewUAPIClientWithBackend(iface, &mockBackend{})
	}

	_, addr, _ := net.ParseCIDR("10.0.0.2/24")
	addr.IP = net.ParseIP("10.0.0.2")
	_, allowed, _ := net.ParseCIDR("10.0.1.0/24")
	key, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatalf("generate key failed: %v", err)
	}
	cfg := &wgconfig.InterfaceConfig{
		Name:    "wg0",
		WgBin:   os.Args[0],
		Address: []net.IPNet{*addr},
		MTU:     1380,
		DNS:     []net.IP{net.ParseIP("1.1.1.1"), net.ParseIP("8.8.8.8")},
		Peers: []wgconfig.PeerConfig{{
			PublicKey:  key.PublicKey(),
			AllowedIPs: []net.IPNet{*allowed},
		}},
	}

	if err := mgr.StartInterface(cfg); err != nil {
		t.Fatalf("start interface failed: %v", err)
	}
	defer mgr.StopAll()

	if len(netcfg.addresses) != 1 || netcfg.addresses[0] != "wg0 10.0.0.2 255.255.255.0" {
		t.Fatalf("unexpected addresses: %#v", netcfg.addresses)
	}
	if len(netcfg.mtus) != 1 || netcfg.mtus[0] != 1380 {
		t.Fatalf("unexpected MTUs: %#v", netcfg.mtus)
	}
	if len(netcfg.dns) != 1 || len(netcfg.dns[0]) != 2 {
		t.Fatalf("unexpected DNS: %#v", netcfg.dns)
	}
	if len(netcfg.routes) != 1 || netcfg.routes[0] != "wg0 10.0.1.0/24" {
		t.Fatalf("unexpected routes: %#v", netcfg.routes)
	}

	if err := mgr.StopInterface("wg0"); err != nil {
		t.Fatalf("stop interface failed: %v", err)
	}
	if len(netcfg.deleted) != 1 || netcfg.deleted[0] != "wg0 10.0.1.0/24" {
		t.Fatalf("unexpected deleted routes: %#v", netcfg.deleted)
	}
}

func TestWgBinManagerSkipsRoutesWhenTableOff(t *testing.T) {
	netcfg := &fakeNetConfig{}
	mgr := NewWgBinManager(os.Args[0], "")
	mgr.netcfg = netcfg
	mgr.newInstance = func(name, bin string) *WgBinInstance {
		inst := NewWgBinInstance(name, bin)
		inst.BinArgs = []string{"-test.run=TestWgBinHelperProcess", "--"}
		inst.Env = []string{"WG_HELPER_PROCESS=1"}
		return inst
	}
	mgr.newUAPI = func(iface string) (*UAPIClient, error) {
		return NewUAPIClientWithBackend(iface, &mockBackend{})
	}

	_, allowed, _ := net.ParseCIDR("0.0.0.0/0")
	key, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatalf("generate key failed: %v", err)
	}
	tableOff := 0
	cfg := &wgconfig.InterfaceConfig{
		Name:  "wg0",
		WgBin: os.Args[0],
		Table: &tableOff,
		Peers: []wgconfig.PeerConfig{{
			PublicKey:  key.PublicKey(),
			AllowedIPs: []net.IPNet{*allowed},
		}},
	}

	if err := mgr.StartInterface(cfg); err != nil {
		t.Fatalf("start interface failed: %v", err)
	}
	defer mgr.StopAll()

	if len(netcfg.routes) != 0 {
		t.Fatalf("routes should be skipped: %#v", netcfg.routes)
	}
}

func TestFormatWGSetConfDomainEndpoint(t *testing.T) {
	privateKey, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatalf("generate private key failed: %v", err)
	}
	peerKey, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatalf("generate peer key failed: %v", err)
	}
	_, allowed, _ := net.ParseCIDR("100.64.0.0/10")
	cfg := &wgconfig.InterfaceConfig{
		PrivateKey: privateKey,
		Peers: []wgconfig.PeerConfig{{
			PublicKey:  peerKey.PublicKey(),
			Endpoint:   &net.UDPAddr{IP: net.IPv4zero, Port: 51820, Zone: "peer.example.com"},
			AllowedIPs: []net.IPNet{*allowed},
		}},
	}

	out := formatWGSetConf(cfg)
	if !strings.Contains(out, "Endpoint = peer.example.com:51820") {
		t.Fatalf("domain endpoint not preserved:\n%s", out)
	}
	if strings.Contains(out, "0.0.0.0") {
		t.Fatalf("placeholder IP leaked into setconf:\n%s", out)
	}
}

func TestApplyWireGuardConfigRejectsUnresolvedDomainEndpoint(t *testing.T) {
	mgr := NewWgBinManager(os.Args[0], "")
	backend := &mockBackend{}
	mgr.newUAPI = func(iface string) (*UAPIClient, error) {
		return NewUAPIClientWithBackend(iface, backend)
	}
	mgr.wgTool = filepath.Join(t.TempDir(), "missing-wg.exe")

	privateKey, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatalf("generate private key failed: %v", err)
	}
	peerKey, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatalf("generate peer key failed: %v", err)
	}
	_, allowed, _ := net.ParseCIDR("100.64.0.0/10")
	cfg := &wgconfig.InterfaceConfig{
		Name:       "wg0",
		PrivateKey: privateKey,
		Peers: []wgconfig.PeerConfig{{
			PublicKey:  peerKey.PublicKey(),
			Endpoint:   &net.UDPAddr{IP: net.IPv4zero, Port: 51820, Zone: "peer.example.com"},
			AllowedIPs: []net.IPNet{*allowed},
		}},
	}

	err = mgr.applyWireGuardConfig(cfg, time.Second)
	if err == nil {
		t.Fatal("unresolved domain endpoint should fail")
	}
	if backend.cfg != nil {
		t.Fatal("unresolved domain endpoint should not be configured through direct UAPI")
	}
}

func TestWgBinManagerUpdatePeerEndpoint(t *testing.T) {
	backend := &mockBackend{}
	mgr := NewWgBinManager(os.Args[0], "")
	mgr.instances["wg0"] = NewWgBinInstance("wg0", os.Args[0])
	mgr.newUAPI = func(iface string) (*UAPIClient, error) {
		return NewUAPIClientWithBackend(iface, backend)
	}

	priv, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatalf("generate key failed: %v", err)
	}
	peer := priv.PublicKey()
	endpoint := &net.UDPAddr{IP: net.ParseIP("203.0.113.10"), Port: 51820}

	if err := mgr.UpdatePeerEndpoint("wg0", peer, endpoint); err != nil {
		t.Fatalf("update endpoint failed: %v", err)
	}

	if backend.cfgName != "wg0" {
		t.Fatalf("unexpected interface: %s", backend.cfgName)
	}
	if backend.cfg == nil || len(backend.cfg.Peers) != 1 {
		t.Fatalf("expected one peer update, got %#v", backend.cfg)
	}
	got := backend.cfg.Peers[0]
	if got.PublicKey != peer {
		t.Fatal("peer key mismatch")
	}
	if !got.UpdateOnly {
		t.Fatal("peer update should be incremental")
	}
	if got.Endpoint == nil || !got.Endpoint.IP.Equal(endpoint.IP) || got.Endpoint.Port != endpoint.Port {
		t.Fatalf("endpoint mismatch: %#v", got.Endpoint)
	}
}

func TestWgBinManagerGetPeerEndpoint(t *testing.T) {
	priv, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatalf("generate key failed: %v", err)
	}
	peer := priv.PublicKey()
	endpoint := &net.UDPAddr{IP: net.ParseIP("203.0.113.10"), Port: 51820}
	backend := &mockBackend{dev: &wgtypes.Device{
		Name: "wg0",
		Peers: []wgtypes.Peer{{
			PublicKey: peer,
			Endpoint:  endpoint,
		}},
	}}

	mgr := NewWgBinManager(os.Args[0], "")
	mgr.instances["wg0"] = NewWgBinInstance("wg0", os.Args[0])
	mgr.newUAPI = func(iface string) (*UAPIClient, error) {
		return NewUAPIClientWithBackend(iface, backend)
	}

	got, err := mgr.GetPeerEndpoint("wg0", peer)
	if err != nil {
		t.Fatalf("get peer endpoint failed: %v", err)
	}
	if got == nil || !got.IP.Equal(endpoint.IP) || got.Port != endpoint.Port {
		t.Fatalf("endpoint mismatch: %#v", got)
	}
}

func TestWgBinManagerGetPeerEndpointValidation(t *testing.T) {
	mgr := NewWgBinManager("", "")
	priv, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatalf("generate key failed: %v", err)
	}
	if _, err := mgr.GetPeerEndpoint("wg0", priv.PublicKey()); err == nil {
		t.Fatal("unknown interface should fail")
	}
}

func TestWgBinManagerUpdatePeerEndpointValidation(t *testing.T) {
	mgr := NewWgBinManager("", "")
	priv, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatalf("generate key failed: %v", err)
	}

	if err := mgr.UpdatePeerEndpoint("", priv.PublicKey(), &net.UDPAddr{}); err == nil {
		t.Fatal("empty interface should fail")
	}
	if err := mgr.UpdatePeerEndpoint("wg0", priv.PublicKey(), nil); err == nil {
		t.Fatal("nil endpoint should fail")
	}
	if err := mgr.UpdatePeerEndpoint("wg0", priv.PublicKey(), &net.UDPAddr{}); err == nil {
		t.Fatal("unknown interface should fail")
	}
}
