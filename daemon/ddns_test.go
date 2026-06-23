package daemon

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/wg-quick-win/wg-quick-win/wgconfig"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

type fakeResolver struct {
	ips map[string][]net.IP
	err error
}

func (r *fakeResolver) Resolve(ctx context.Context, host string) ([]net.IP, error) {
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
	updates []endpointUpdate
	err     error
}

func (u *fakeEndpointUpdater) UpdatePeerEndpoint(iface string, peer wgtypes.Key, endpoint *net.UDPAddr) error {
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

func newTestDDNSMonitor(t *testing.T, res *fakeResolver, updater *fakeEndpointUpdater) *DDNSMonitor {
	t.Helper()
	cfg := &wgconfig.DDNSConfig{Enabled: true, Interval: time.Minute}
	monitor, err := NewDDNSMonitor(cfg, res, updater)
	if err != nil {
		t.Fatalf("new monitor failed: %v", err)
	}
	return monitor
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
