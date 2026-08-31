package wireguard

import (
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
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

type fakeNetConfig struct {
	addresses  []string
	mtus       []int
	dns        [][]net.IP
	routes     []string
	deleted    []string
	addressErr error
}

type fakeNetworkProfileTracker struct {
	mu         sync.Mutex
	identity   *networkProfileIdentity
	captured   []string
	cleaned    []string
	cleanupErr error
}

func (f *fakeNetworkProfileTracker) Capture(name string, _ time.Duration) (*networkProfileIdentity, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.captured = append(f.captured, name)
	if f.identity == nil {
		f.identity = &networkProfileIdentity{InterfaceName: name, AdapterGUID: testAdapterGUID, ProfileGUID: testProfileGUID}
	}
	return f.identity, nil
}

func (f *fakeNetworkProfileTracker) LoadCurrent(string) (*networkProfileIdentity, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.identity == nil {
		return nil, os.ErrNotExist
	}
	return f.identity, nil
}

func (f *fakeNetworkProfileTracker) Cleanup(identity *networkProfileIdentity, _ time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cleaned = append(f.cleaned, identity.ProfileGUID)
	return f.cleanupErr
}

func (f *fakeNetworkProfileTracker) snapshot() (captured, cleaned []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.captured...), append([]string(nil), f.cleaned...)
}

type commandCall struct {
	name string
	args []string
}

func intPtr(v int) *int {
	return &v
}

func fakeWintunPath(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "wintun.dll")
	if err := os.WriteFile(path, []byte("fake"), 0644); err != nil {
		t.Fatalf("write fake wintun failed: %v", err)
	}
	return path
}

func TestGetStatusAdoptsDiscoveredConfiguredUserspaceProfile(t *testing.T) {
	dir := t.TempDir()
	privateKey, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	wgBin := filepath.Join(dir, "custom-userspace.exe")
	wgTool := filepath.Join(dir, "wg.exe")
	if err := os.WriteFile(wgTool, []byte("fake"), 0755); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(dir, "wg-external.conf")
	config := "[Interface]\nPrivateKey = " + privateKey.String() + "\nWgBin = " + wgBin + "\n"
	if err := os.WriteFile(configPath, []byte(config), 0644); err != nil {
		t.Fatal(err)
	}

	profiles := &fakeNetworkProfileTracker{}
	mgr := NewWgBinManager("official.exe", dir)
	mgr.SetDiscoverExisting(true)
	mgr.profilesAPI = profiles
	mgr.wgTool = wgTool
	mgr.runCmd = func(name string, args ...string) ([]byte, error) {
		if name == wgTool && strings.Join(args, " ") == "show interfaces" {
			return []byte("wg-external\n"), nil
		}
		return nil, nil
	}

	status, err := mgr.GetStatus("wg-external")
	if err != nil {
		t.Fatalf("get status failed: %v", err)
	}
	if !status.Running || status.WgBin != wgBin {
		t.Fatalf("unexpected status: %#v", status)
	}
	captured, _ := profiles.snapshot()
	if len(captured) != 1 || captured[0] != "wg-external" {
		t.Fatalf("discovered userspace profile was not adopted: %#v", captured)
	}
}

func TestDeferredNetworkProfileCleanupDoesNotBlockInterfaceLifecycle(t *testing.T) {
	identity := &networkProfileIdentity{InterfaceName: "wg0", AdapterGUID: testAdapterGUID, ProfileGUID: testProfileGUID}
	profiles := &fakeNetworkProfileTracker{
		identity:   identity,
		cleanupErr: fmt.Errorf("%w: adapter still exists", errNetworkProfileCleanupDeferred),
	}
	mgr := NewWgBinManager("", "")
	mgr.profilesAPI = profiles
	mgr.profiles["wg0"] = identity
	if err := mgr.cleanupNetworkProfile("wg0"); err != nil {
		t.Fatalf("deferred cleanup should not block lifecycle: %v", err)
	}
	if profile := mgr.profileFor("wg0"); profile != nil {
		t.Fatalf("deferred identity should be released for a replacement adapter: %#v", profile)
	}
}

func (f *fakeNetConfig) SetIPAddress(iface, ip, mask string) error {
	f.addresses = append(f.addresses, iface+" "+ip+" "+mask)
	return f.addressErr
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
	profiles := &fakeNetworkProfileTracker{}
	mgr.profilesAPI = profiles
	mgr.SetWintunPath(fakeWintunPath(t))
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
	captured, cleaned := profiles.snapshot()
	if len(captured) != 1 || captured[0] != "sleep" {
		t.Fatalf("network profile was not captured: %#v", captured)
	}
	if len(cleaned) == 0 || cleaned[0] != testProfileGUID {
		t.Fatalf("network profile was not cleaned: %#v", cleaned)
	}
}

func TestWgBinManagerValidation(t *testing.T) {
	mgr := NewWgBinManager("", "")

	if err := mgr.StartInterface(nil); err == nil {
		t.Fatal("nil config should fail")
	}

	mgr = NewWgBinManager(filepath.Join(t.TempDir(), "missing-wireguard.exe"), "")
	cfg := &wgconfig.InterfaceConfig{Name: "wg0"}
	if err := mgr.StartInterface(cfg); err == nil {
		t.Fatal("missing official backend should fail")
	}
}

func TestWgBinManagerAppliesLogOptions(t *testing.T) {
	logDir := t.TempDir()
	mgr := NewWgBinManager(os.Args[0], "")
	mgr.SetWintunPath(fakeWintunPath(t))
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
	mgr.SetWintunPath(fakeWintunPath(t))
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
	profiles := &fakeNetworkProfileTracker{}
	mgr.profilesAPI = profiles
	mgr.SetWintunPath(fakeWintunPath(t))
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
		_, cleaned := profiles.snapshot()
		if len(mgr.ListInterfaces()) == 0 && len(cleaned) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("instance should be auto-cleaned after process exit")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestWgBinManagerCleansProfileWhenStartupFails(t *testing.T) {
	profiles := &fakeNetworkProfileTracker{}
	mgr := NewWgBinManager(os.Args[0], "")
	mgr.profilesAPI = profiles
	mgr.SetWintunPath(fakeWintunPath(t))
	mgr.newInstance = func(name, bin string) *WgBinInstance {
		inst := NewWgBinInstance(name, bin)
		inst.BinArgs = []string{"-test.run=TestWgBinHelperProcess", "--"}
		inst.Env = []string{"WG_HELPER_PROCESS=1"}
		return inst
	}
	mgr.newUAPI = func(iface string) (*UAPIClient, error) {
		return NewUAPIClientWithBackend(iface, &mockBackend{})
	}
	mgr.netcfg = &fakeNetConfig{addressErr: errors.New("set address failed")}

	_, address, _ := net.ParseCIDR("10.0.0.2/24")
	address.IP = net.ParseIP("10.0.0.2")
	err := mgr.StartInterface(&wgconfig.InterfaceConfig{
		Name:    "sleep",
		WgBin:   os.Args[0],
		Address: []net.IPNet{*address},
	})
	if err == nil || !strings.Contains(err.Error(), "set address failed") {
		t.Fatalf("expected network setup failure, got %v", err)
	}
	if len(mgr.ListInterfaces()) != 0 {
		t.Fatalf("failed interface remained managed: %#v", mgr.ListInterfaces())
	}
	captured, cleaned := profiles.snapshot()
	if len(captured) != 1 || captured[0] != "sleep" {
		t.Fatalf("network profile was not captured before configuration: %#v", captured)
	}
	if len(cleaned) != 1 || cleaned[0] != testProfileGUID {
		t.Fatalf("network profile was not cleaned during rollback: %#v", cleaned)
	}
}

func TestWgBinManagerConfiguresNetwork(t *testing.T) {
	netcfg := &fakeNetConfig{}
	mgr := NewWgBinManager(os.Args[0], "")
	mgr.SetWintunPath(fakeWintunPath(t))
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
	mgr.SetWintunPath(fakeWintunPath(t))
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

func TestWgBinManagerStartsOfficialWireGuardTunnelService(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "wireguard.exe")
	if err := os.WriteFile(bin, []byte("fake"), 0755); err != nil {
		t.Fatalf("write fake wireguard.exe failed: %v", err)
	}
	wgTool := filepath.Join(dir, "wg.exe")
	if err := os.WriteFile(wgTool, []byte("fake"), 0755); err != nil {
		t.Fatalf("write fake wg.exe failed: %v", err)
	}

	var calls []commandCall
	var tunnelConfig string
	var setconfConfig string
	mgr := NewWgBinManager(bin, "")
	mgr.configDir = filepath.Join(dir, "interfaces")
	mgr.wgTool = wgTool
	netcfg := &fakeNetConfig{}
	mgr.netcfg = netcfg
	mgr.runCmd = func(name string, args ...string) ([]byte, error) {
		calls = append(calls, commandCall{name: name, args: append([]string(nil), args...)})
		if name == wgTool && strings.Join(args, " ") == "show interfaces" {
			return []byte("wg0\n"), nil
		}
		if name == wgTool && len(args) == 3 && args[0] == "setconf" {
			data, err := os.ReadFile(args[2])
			if err != nil {
				t.Fatalf("read setconf config failed: %v", err)
			}
			setconfConfig = string(data)
		}
		if len(args) == 2 && args[0] == "/installtunnelservice" {
			data, err := os.ReadFile(args[1])
			if err != nil {
				t.Fatalf("read generated tunnel config failed: %v", err)
			}
			tunnelConfig = string(data)
		}
		return nil, nil
	}

	privateKey, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatalf("generate private key failed: %v", err)
	}
	peerKey, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatalf("generate peer key failed: %v", err)
	}
	_, addr, _ := net.ParseCIDR("10.0.0.2/24")
	addr.IP = net.ParseIP("10.0.0.2")
	_, allowed, _ := net.ParseCIDR("0.0.0.0/0")
	cfg := &wgconfig.InterfaceConfig{
		Name:       "wg0",
		PrivateKey: privateKey,
		Address:    []net.IPNet{*addr},
		DNS:        []net.IP{net.ParseIP("1.1.1.1")},
		MTU:        1400,
		ListenPort: intPtr(51830),
		FwMark:     intPtr(0x42),
		Peers: []wgconfig.PeerConfig{{
			PublicKey:  peerKey.PublicKey(),
			Endpoint:   &net.UDPAddr{IP: net.ParseIP("203.0.113.10"), Port: 51820},
			AllowedIPs: []net.IPNet{*allowed},
		}},
	}

	if err := mgr.StartInterface(cfg); err != nil {
		t.Fatalf("start official tunnel failed: %v", err)
	}
	var installCall *commandCall
	for i := range calls {
		if calls[i].name == bin && len(calls[i].args) == 2 && calls[i].args[0] == "/installtunnelservice" {
			installCall = &calls[i]
			break
		}
	}
	if installCall == nil {
		t.Fatalf("unexpected install call: %#v", calls)
	}
	if !strings.Contains(installCall.args[1], filepath.Join("runtime", "official", "wg0.conf")) {
		t.Fatalf("official tunnel config should be persistent, got %q", installCall.args[1])
	}
	if _, err := os.Stat(installCall.args[1]); err != nil {
		t.Fatalf("official tunnel config should remain after start: %v", err)
	}
	if !strings.Contains(tunnelConfig, "[Interface]") || !strings.Contains(tunnelConfig, "PrivateKey = ") {
		t.Fatalf("official tunnel config should contain only minimal interface config:\n%s", tunnelConfig)
	}
	for _, forbidden := range []string{"Address =", "DNS =", "MTU =", "ListenPort =", "FwMark =", "[Peer]", "Endpoint =", "AllowedIPs =", "PersistentKeepalive", "WgBin", "PreUp", "PostUp", "PreDown", "PostDown"} {
		if strings.Contains(tunnelConfig, forbidden) {
			t.Fatalf("official tunnel config should not contain %q:\n%s", forbidden, tunnelConfig)
		}
	}
	for _, want := range []string{
		"[Interface]",
		"ListenPort = 51830",
		"FwMark = 66",
		"[Peer]",
		"Endpoint = 203.0.113.10:51820",
		"AllowedIPs = 0.0.0.0/0",
	} {
		if !strings.Contains(setconfConfig, want) {
			t.Fatalf("setconf config missing %q:\n%s", want, setconfConfig)
		}
	}
	if len(netcfg.addresses) == 0 || len(netcfg.dns) == 0 || len(netcfg.routes) == 0 {
		t.Fatalf("official backend should configure Windows network, netcfg=%#v", netcfg)
	}

	if err := mgr.StopInterface("wg0"); err != nil {
		t.Fatalf("stop official tunnel failed: %v", err)
	}
	var uninstallSeen bool
	for _, call := range calls {
		if call.name == bin && strings.Join(call.args, " ") == "/uninstalltunnelservice wg0" {
			uninstallSeen = true
			break
		}
	}
	if !uninstallSeen {
		t.Fatalf("unexpected uninstall call: %#v", calls)
	}
	if len(netcfg.deleted) == 0 {
		t.Fatalf("official backend should delete configured routes on stop")
	}
	if _, err := os.Stat(installCall.args[1]); !os.IsNotExist(err) {
		t.Fatalf("official tunnel config should be removed after stop, stat err=%v", err)
	}
}

func TestWgBinManagerAutoFindsOfficialWireGuard(t *testing.T) {
	dir := t.TempDir()
	programFiles := filepath.Join(dir, "ProgramFiles")
	wireGuardDir := filepath.Join(programFiles, "WireGuard")
	if err := os.MkdirAll(wireGuardDir, 0755); err != nil {
		t.Fatalf("create WireGuard dir failed: %v", err)
	}
	bin := filepath.Join(wireGuardDir, "wireguard.exe")
	if err := os.WriteFile(bin, []byte("fake"), 0755); err != nil {
		t.Fatalf("write fake wireguard.exe failed: %v", err)
	}
	wgTool := filepath.Join(wireGuardDir, "wg.exe")
	if err := os.WriteFile(wgTool, []byte("fake"), 0755); err != nil {
		t.Fatalf("write fake wg.exe failed: %v", err)
	}
	t.Setenv("ProgramFiles", programFiles)
	t.Setenv("ProgramFiles(x86)", filepath.Join(dir, "ProgramFilesX86"))
	t.Setenv("PATH", "")

	var installSeen bool
	mgr := NewWgBinManager("", filepath.Join(dir, "interfaces"))
	mgr.wgTool = wgTool
	mgr.runCmd = func(name string, args ...string) ([]byte, error) {
		if name == wgTool && strings.Join(args, " ") == "show interfaces" {
			return []byte("wg-auto\n"), nil
		}
		if name == bin && len(args) == 2 && args[0] == "/installtunnelservice" {
			installSeen = true
		}
		return nil, nil
	}

	privateKey, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatalf("generate private key failed: %v", err)
	}
	cfg := &wgconfig.InterfaceConfig{Name: "wg-auto", PrivateKey: privateKey}
	if err := mgr.StartInterface(cfg); err != nil {
		t.Fatalf("start with auto official backend failed: %v", err)
	}
	if !installSeen {
		t.Fatalf("official tunnel install was not called")
	}
}

func TestWgBinManagerTreatsExplicitWgBinAsUserspace(t *testing.T) {
	dir := t.TempDir()
	explicitBin := filepath.Join(dir, "wireguard.exe")
	if err := os.WriteFile(explicitBin, []byte("fake"), 0755); err != nil {
		t.Fatalf("write fake explicit bin failed: %v", err)
	}

	mgr := NewWgBinManager(explicitBin, "")
	mgr.SetWintunPath(fakeWintunPath(t))
	mgr.netcfg = &fakeNetConfig{}
	var passedBin string
	mgr.newInstance = func(name, bin string) *WgBinInstance {
		passedBin = bin
		inst := NewWgBinInstance(name, os.Args[0])
		inst.BinArgs = []string{"-test.run=TestWgBinHelperProcess", "--"}
		inst.Env = []string{"WG_HELPER_PROCESS=1"}
		return inst
	}
	mgr.newUAPI = func(iface string) (*UAPIClient, error) {
		return NewUAPIClientWithBackend(iface, &mockBackend{})
	}
	mgr.runCmd = func(name string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "/installtunnelservice" {
			t.Fatalf("explicit WgBin must not use official tunnel service")
		}
		return nil, nil
	}

	privateKey, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatalf("generate private key failed: %v", err)
	}
	cfg := &wgconfig.InterfaceConfig{Name: "wg-userspace", PrivateKey: privateKey, WgBin: explicitBin}
	if err := mgr.StartInterface(cfg); err != nil {
		t.Fatalf("start explicit userspace backend failed: %v", err)
	}
	defer mgr.StopAll()
	if passedBin != explicitBin {
		t.Fatalf("userspace backend should receive explicit WgBin, got %q", passedBin)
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

func TestInterfaceToWGConfigIncludesInterfaceOptions(t *testing.T) {
	privateKey, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatalf("generate private key failed: %v", err)
	}
	cfg := &wgconfig.InterfaceConfig{
		PrivateKey: privateKey,
		ListenPort: intPtr(51830),
		FwMark:     intPtr(0x42),
	}

	out := interfaceToWGConfig(cfg)
	if out.ListenPort == nil || *out.ListenPort != 51830 {
		t.Fatalf("ListenPort = %v, want 51830", out.ListenPort)
	}
	if out.FirewallMark == nil || *out.FirewallMark != 0x42 {
		t.Fatalf("FirewallMark = %v, want 0x42", out.FirewallMark)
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
