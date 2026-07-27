package daemon

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/wg-quick-win/wg-quick-win/wgconfig"
	"github.com/wg-quick-win/wg-quick-win/wireguard"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

type fakeResolver struct {
	mu      sync.Mutex
	ips     map[string][]net.IP
	err     error
	queries []string
}

func (r *fakeResolver) Resolve(ctx context.Context, host string) ([]net.IP, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.queries = append(r.queries, host)
	if r.err != nil {
		return nil, r.err
	}
	return r.ips[host], nil
}

func (r *fakeResolver) Name() string {
	return "fake"
}

type endpointUpdate struct {
	iface    string
	peer     wgtypes.Key
	endpoint *net.UDPAddr
}

type fakeEndpointUpdater struct {
	mu      sync.Mutex
	updates []endpointUpdate
	err     error
}

func (u *fakeEndpointUpdater) UpdatePeerEndpoint(iface string, peer wgtypes.Key, endpoint *net.UDPAddr) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.err != nil {
		return u.err
	}
	u.updates = append(u.updates, endpointUpdate{
		iface:    iface,
		peer:     peer,
		endpoint: endpoint,
	})
	return nil
}

func (u *fakeEndpointUpdater) updateCount() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.updates)
}

type fakeStatusEndpointUpdater struct {
	fakeEndpointUpdater
	statuses  map[string]*wireguard.Status
	endpoints map[wgtypes.Key]*net.UDPAddr
}

func (u *fakeStatusEndpointUpdater) GetStatus(name string) (*wireguard.Status, error) {
	if status, ok := u.statuses[name]; ok {
		return status, nil
	}
	return nil, errors.New("not running")
}

func (u *fakeStatusEndpointUpdater) GetPeerEndpoint(iface string, peer wgtypes.Key) (*net.UDPAddr, error) {
	if endpoint, ok := u.endpoints[peer]; ok {
		return endpoint, nil
	}
	return nil, errors.New("peer not found")
}

func TestDDNSMonitorCheckOnceUpdatesChangedEndpoint(t *testing.T) {
	peer := testPeerKey(t)
	res := &fakeResolver{ips: map[string][]net.IP{
		"peer.example.com": {net.ParseIP("203.0.113.10")},
	}}
	updater := &fakeEndpointUpdater{}
	monitor := newTestDDNSMonitor(t, res, updater)

	if err := monitor.AddInterface(testDDNSInterface("wg0", peer, "peer.example.com", 51820)); err != nil {
		t.Fatalf("add interface failed: %v", err)
	}

	if err := monitor.CheckOnce(context.Background()); err != nil {
		t.Fatalf("check once failed: %v", err)
	}
	if len(updater.updates) != 1 {
		t.Fatalf("expected one update, got %d", len(updater.updates))
	}
	assertUpdate(t, updater.updates[0], "wg0", peer, "203.0.113.10", 51820)

	if err := monitor.CheckOnce(context.Background()); err != nil {
		t.Fatalf("second check failed: %v", err)
	}
	if len(updater.updates) != 1 {
		t.Fatalf("unchanged IP should not update again, got %d updates", len(updater.updates))
	}

	res.ips["peer.example.com"] = []net.IP{net.ParseIP("203.0.113.11")}
	if err := monitor.CheckOnce(context.Background()); err != nil {
		t.Fatalf("third check failed: %v", err)
	}
	if len(updater.updates) != 2 {
		t.Fatalf("changed IP should update, got %d updates", len(updater.updates))
	}
	assertUpdate(t, updater.updates[1], "wg0", peer, "203.0.113.11", 51820)
}

func TestDDNSMonitorCheckOnceWithResults(t *testing.T) {
	peer := testPeerKey(t)
	res := &fakeResolver{ips: map[string][]net.IP{
		"peer.example.com": {net.ParseIP("203.0.113.10")},
	}}
	updater := &fakeEndpointUpdater{}
	monitor := newTestDDNSMonitor(t, res, updater)

	if err := monitor.AddInterface(testDDNSInterface("wg0", peer, "peer.example.com", 51820)); err != nil {
		t.Fatalf("add interface failed: %v", err)
	}

	results, err := monitor.CheckOnceWithResults(context.Background())
	if err != nil {
		t.Fatalf("check once failed: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected one result, got %d", len(results))
	}
	if results[0].Interface != "wg0" || results[0].Host != "peer.example.com" || !results[0].ResolvedIP.Equal(net.ParseIP("203.0.113.10")) || !results[0].Updated {
		t.Fatalf("unexpected result: %#v", results[0])
	}

	results, err = monitor.CheckOnceWithResults(context.Background())
	if err != nil {
		t.Fatalf("second check failed: %v", err)
	}
	if len(results) != 1 || results[0].Updated {
		t.Fatalf("second result should be unchanged: %#v", results)
	}
}

func TestDDNSMonitorCheckOnceWithResultsReportsResolveError(t *testing.T) {
	peer := testPeerKey(t)
	monitor := newTestDDNSMonitor(t, &fakeResolver{err: errors.New("dns down")}, &fakeEndpointUpdater{})
	if err := monitor.AddInterface(testDDNSInterface("wg0", peer, "peer.example.com", 51820)); err != nil {
		t.Fatalf("add interface failed: %v", err)
	}

	results, err := monitor.CheckOnceWithResults(context.Background())
	if err == nil {
		t.Fatal("expected resolve error")
	}
	if len(results) != 1 || results[0].Error == "" {
		t.Fatalf("expected error result, got %#v", results)
	}
}

func TestDDNSMonitorSkipsStoppedInterface(t *testing.T) {
	peer := testPeerKey(t)
	res := &fakeResolver{ips: map[string][]net.IP{
		"peer.example.com": {net.ParseIP("203.0.113.10")},
	}}
	updater := &fakeStatusEndpointUpdater{statuses: map[string]*wireguard.Status{}}
	monitor := newTestDDNSMonitor(t, res, updater)
	if err := monitor.AddInterface(testDDNSInterface("wg0", peer, "peer.example.com", 51820)); err != nil {
		t.Fatalf("add interface failed: %v", err)
	}

	results, err := monitor.CheckOnceWithResults(context.Background())
	if err != nil {
		t.Fatalf("stopped interface should be skipped, got %v", err)
	}
	if len(results) != 1 || results[0].Skipped != "interface not running" {
		t.Fatalf("expected skipped result, got %#v", results)
	}
	if len(updater.updates) != 0 {
		t.Fatalf("stopped interface should not update, got %d", len(updater.updates))
	}
}

func TestDDNSMonitorSkipsUnchangedRuntimeEndpoint(t *testing.T) {
	peer := testPeerKey(t)
	res := &fakeResolver{ips: map[string][]net.IP{
		"peer.example.com": {net.ParseIP("203.0.113.10")},
	}}
	updater := &fakeStatusEndpointUpdater{
		statuses: map[string]*wireguard.Status{"wg0": {Name: "wg0", Running: true}},
		endpoints: map[wgtypes.Key]*net.UDPAddr{
			peer: {IP: net.ParseIP("203.0.113.10"), Port: 51820},
		},
	}
	monitor := newTestDDNSMonitor(t, res, updater)
	if err := monitor.AddInterface(testDDNSInterface("wg0", peer, "peer.example.com", 51820)); err != nil {
		t.Fatalf("add interface failed: %v", err)
	}

	results, err := monitor.CheckOnceWithResults(context.Background())
	if err != nil {
		t.Fatalf("check failed: %v", err)
	}
	if len(results) != 1 || results[0].Updated {
		t.Fatalf("unchanged runtime endpoint should not update, got %#v", results)
	}
	if !results[0].PreviousIP.Equal(net.ParseIP("203.0.113.10")) {
		t.Fatalf("previous IP should come from runtime endpoint, got %#v", results[0].PreviousIP)
	}
	if len(updater.updates) != 0 {
		t.Fatalf("unchanged runtime endpoint should not call update, got %d", len(updater.updates))
	}
}

func TestDDNSMonitorAddInterfaceFiltering(t *testing.T) {
	peer := testPeerKey(t)
	res := &fakeResolver{ips: map[string][]net.IP{
		"peer.example.com": {net.ParseIP("203.0.113.10")},
	}}
	updater := &fakeEndpointUpdater{}
	cfg := &wgconfig.DDNSConfig{
		Enabled:    true,
		OnlyIfaces: []string{"wg-allowed"},
		Interval:   time.Minute,
	}
	monitor, err := NewDDNSMonitor(cfg, res, updater)
	if err != nil {
		t.Fatalf("new monitor failed: %v", err)
	}

	if err := monitor.AddInterface(testDDNSInterface("wg-skipped", peer, "peer.example.com", 51820)); err != nil {
		t.Fatalf("add skipped interface failed: %v", err)
	}
	if err := monitor.CheckOnce(context.Background()); err != nil {
		t.Fatalf("check skipped interface failed: %v", err)
	}
	if len(updater.updates) != 0 {
		t.Fatalf("filtered interface should not update, got %d updates", len(updater.updates))
	}
}

func TestDDNSMonitorUpdateFailureDoesNotAdvanceLastKnownIP(t *testing.T) {
	peer := testPeerKey(t)
	res := &fakeResolver{ips: map[string][]net.IP{
		"peer.example.com": {net.ParseIP("203.0.113.10")},
	}}
	updater := &fakeEndpointUpdater{err: errors.New("boom")}
	monitor := newTestDDNSMonitor(t, res, updater)

	if err := monitor.AddInterface(testDDNSInterface("wg0", peer, "peer.example.com", 51820)); err != nil {
		t.Fatalf("add interface failed: %v", err)
	}

	if err := monitor.CheckOnce(context.Background()); err == nil {
		t.Fatal("update failure should be reported")
	}

	updater.err = nil
	if err := monitor.CheckOnce(context.Background()); err != nil {
		t.Fatalf("retry after update failure should work: %v", err)
	}
	if len(updater.updates) != 1 {
		t.Fatalf("expected retry update, got %d", len(updater.updates))
	}
	assertUpdate(t, updater.updates[0], "wg0", peer, "203.0.113.10", 51820)
}

func TestDDNSMonitorIgnoresStaticEndpoints(t *testing.T) {
	peer := testPeerKey(t)
	res := &fakeResolver{ips: map[string][]net.IP{}}
	updater := &fakeEndpointUpdater{}
	monitor := newTestDDNSMonitor(t, res, updater)

	cfg := &wgconfig.InterfaceConfig{
		Name: "wg0",
		Peers: []wgconfig.PeerConfig{{
			PublicKey: peer,
			Endpoint:  &net.UDPAddr{IP: net.ParseIP("203.0.113.10"), Port: 51820},
		}},
	}
	if err := monitor.AddInterface(cfg); err != nil {
		t.Fatalf("add interface failed: %v", err)
	}
	if err := monitor.CheckOnce(context.Background()); err != nil {
		t.Fatalf("check static interface failed: %v", err)
	}
	if len(updater.updates) != 0 {
		t.Fatalf("static endpoint should not update, got %d updates", len(updater.updates))
	}
}

func TestDDNSMonitorSetInterfacesReconcilesConfigSet(t *testing.T) {
	peer := testPeerKey(t)
	res := &fakeResolver{ips: map[string][]net.IP{
		"peer.example.com": {net.ParseIP("203.0.113.10")},
	}}
	updater := &fakeEndpointUpdater{}
	monitor := newTestDDNSMonitor(t, res, updater)

	if err := monitor.SetInterfaces(map[string]*wgconfig.InterfaceConfig{
		"wg0": testDDNSInterface("wg0", peer, "peer.example.com", 51820),
	}); err != nil {
		t.Fatalf("set interfaces failed: %v", err)
	}
	if err := monitor.CheckOnce(context.Background()); err != nil {
		t.Fatalf("check failed: %v", err)
	}
	if len(updater.updates) != 1 {
		t.Fatalf("expected initial update, got %d", len(updater.updates))
	}

	if err := monitor.SetInterfaces(map[string]*wgconfig.InterfaceConfig{
		"wg0": testDDNSInterface("wg0", peer, "peer.example.com", 51820),
	}); err != nil {
		t.Fatalf("set interfaces failed: %v", err)
	}
	if err := monitor.CheckOnce(context.Background()); err != nil {
		t.Fatalf("check failed: %v", err)
	}
	if len(updater.updates) != 1 {
		t.Fatalf("last known IP should be preserved, got %d updates", len(updater.updates))
	}

	if err := monitor.SetInterfaces(map[string]*wgconfig.InterfaceConfig{}); err != nil {
		t.Fatalf("clear interfaces failed: %v", err)
	}
	res.ips["peer.example.com"] = []net.IP{net.ParseIP("203.0.113.11")}
	if err := monitor.CheckOnce(context.Background()); err != nil {
		t.Fatalf("check after clear failed: %v", err)
	}
	if len(updater.updates) != 1 {
		t.Fatalf("removed interface should not update, got %d updates", len(updater.updates))
	}
}

func TestDDNSMonitorRunsPerInterfaceTasks(t *testing.T) {
	peer0 := testPeerKey(t)
	peer1 := testPeerKey(t)
	res := &fakeResolver{ips: map[string][]net.IP{
		"peer0.example.com": {net.ParseIP("203.0.113.10")},
		"peer1.example.com": {net.ParseIP("203.0.113.11")},
	}}
	updater := &fakeEndpointUpdater{}
	cfg := &wgconfig.DDNSConfig{Enabled: true, Interval: 10 * time.Millisecond}
	monitor, err := NewDDNSMonitor(cfg, res, updater)
	if err != nil {
		t.Fatalf("new monitor failed: %v", err)
	}
	if err := monitor.SetInterfaces(map[string]*wgconfig.InterfaceConfig{
		"wg0": testDDNSInterface("wg0", peer0, "peer0.example.com", 51820),
		"wg1": testDDNSInterface("wg1", peer1, "peer1.example.com", 51820),
	}); err != nil {
		t.Fatalf("set interfaces failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := monitor.Start(ctx); err != nil {
		t.Fatalf("start monitor failed: %v", err)
	}
	waitFor(t, time.Second, func() bool { return updater.updateCount() >= 2 })
	if err := monitor.Stop(context.Background()); err != nil {
		t.Fatalf("stop monitor failed: %v", err)
	}
}

func TestDDNSMonitorUsesInterfaceLock(t *testing.T) {
	peer := testPeerKey(t)
	res := &fakeResolver{ips: map[string][]net.IP{
		"peer.example.com": {net.ParseIP("203.0.113.10")},
	}}
	updater := &fakeEndpointUpdater{}
	monitor := newTestDDNSMonitor(t, res, updater)
	locks := NewInterfaceLocks()
	monitor.SetInterfaceLocker(locks)
	if err := monitor.AddInterface(testDDNSInterface("wg0", peer, "peer.example.com", 51820)); err != nil {
		t.Fatalf("add interface failed: %v", err)
	}

	release := make(chan struct{})
	locked := make(chan struct{})
	go func() {
		_ = locks.WithInterfaceLock("wg0", func() error {
			close(locked)
			<-release
			return nil
		})
	}()
	<-locked

	done := make(chan struct{})
	go func() {
		_, _ = monitor.CheckOnceWithResults(context.Background())
		close(done)
	}()

	select {
	case <-done:
		t.Fatal("DDNS should wait for the interface lock")
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("DDNS did not continue after interface lock was released")
	}
}

func newTestDDNSMonitor(t *testing.T, res *fakeResolver, updater EndpointUpdater) *DDNSMonitor {
	t.Helper()
	cfg := &wgconfig.DDNSConfig{Enabled: true, Interval: time.Minute}
	monitor, err := NewDDNSMonitor(cfg, res, updater)
	if err != nil {
		t.Fatalf("new monitor failed: %v", err)
	}
	return monitor
}

func waitFor(t *testing.T, timeout time.Duration, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ready() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition was not met before timeout")
}

func testDDNSInterface(name string, peer wgtypes.Key, host string, port int) *wgconfig.InterfaceConfig {
	return &wgconfig.InterfaceConfig{
		Name: name,
		Peers: []wgconfig.PeerConfig{{
			PublicKey: peer,
			Endpoint: &net.UDPAddr{
				IP:   net.IPv4zero,
				Port: port,
				Zone: host,
			},
		}},
	}
}

func testPeerKey(t *testing.T) wgtypes.Key {
	t.Helper()
	priv, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatalf("generate key failed: %v", err)
	}
	return priv.PublicKey()
}

func assertUpdate(t *testing.T, got endpointUpdate, iface string, peer wgtypes.Key, ip string, port int) {
	t.Helper()
	if got.iface != iface {
		t.Fatalf("unexpected interface: %s", got.iface)
	}
	if got.peer != peer {
		t.Fatal("peer mismatch")
	}
	if got.endpoint == nil || !got.endpoint.IP.Equal(net.ParseIP(ip)) || got.endpoint.Port != port {
		t.Fatalf("endpoint mismatch: %#v", got.endpoint)
	}
}
