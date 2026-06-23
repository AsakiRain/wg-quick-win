package wireguard

import (
	"net"
	"os"
	"testing"
	"time"

	"github.com/wg-quick-win/wg-quick-win/wgconfig"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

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
