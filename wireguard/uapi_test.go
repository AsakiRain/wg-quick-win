package wireguard

import (
	"errors"
	"net"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

type mockBackend struct {
	cfgName string
	cfg     *wgtypes.Config
	dev     *wgtypes.Device
	err     error
	closed  bool
}

func (m *mockBackend) ConfigureDevice(name string, cfg wgtypes.Config) error {
	if m.err != nil {
		return m.err
	}
	m.cfgName = name
	m.cfg = &cfg
	return nil
}

func (m *mockBackend) Device(name string) (*wgtypes.Device, error) {
	if m.err != nil {
		return nil, m.err
	}
	if m.dev != nil {
		return m.dev, nil
	}
	return &wgtypes.Device{Name: name}, nil
}

func (m *mockBackend) Close() error {
	m.closed = true
	return nil
}

func TestUAPISetConfig(t *testing.T) {
	backend := &mockBackend{}
	cli, err := NewUAPIClientWithBackend("wg0", backend)
	if err != nil {
		t.Fatalf("new client failed: %v", err)
	}

	port := 51820
	cfg := &wgtypes.Config{ListenPort: &port}
	if err := cli.SetConfig(cfg); err != nil {
		t.Fatalf("set config failed: %v", err)
	}

	if backend.cfgName != "wg0" {
		t.Fatalf("unexpected configure name: %s", backend.cfgName)
	}
	if backend.cfg == nil || backend.cfg.ListenPort == nil || *backend.cfg.ListenPort != 51820 {
		t.Fatal("configure payload not captured correctly")
	}
}

func TestUAPIGetDeviceAndConfig(t *testing.T) {
	priv, _ := wgtypes.GeneratePrivateKey()
	pub, _ := wgtypes.GeneratePrivateKey()
	psk, _ := wgtypes.GenerateKey()
	keepalive := 25 * time.Second
	_, ipnet, _ := net.ParseCIDR("10.0.0.2/32")
	endpoint := &net.UDPAddr{IP: net.ParseIP("1.2.3.4"), Port: 51820}

	backend := &mockBackend{dev: &wgtypes.Device{
		Name:         "wg0",
		PrivateKey:   priv,
		ListenPort:   51820,
		FirewallMark: 123,
		Peers: []wgtypes.Peer{{
			PublicKey:                   pub.PublicKey(),
			PresharedKey:                psk,
			Endpoint:                    endpoint,
			PersistentKeepaliveInterval: keepalive,
			AllowedIPs:                  []net.IPNet{*ipnet},
		}},
	}}

	cli, err := NewUAPIClientWithBackend("wg0", backend)
	if err != nil {
		t.Fatalf("new client failed: %v", err)
	}

	dev, err := cli.GetDevice()
	if err != nil {
		t.Fatalf("get device failed: %v", err)
	}
	if dev.Name != "wg0" {
		t.Fatalf("unexpected device name: %s", dev.Name)
	}

	cfg, err := cli.GetConfig()
	if err != nil {
		t.Fatalf("get config failed: %v", err)
	}
	if cfg.ListenPort == nil || *cfg.ListenPort != 51820 {
		t.Fatal("listen port not converted")
	}
	if len(cfg.Peers) != 1 {
		t.Fatalf("unexpected peer count: %d", len(cfg.Peers))
	}
}

func TestUAPIValidationAndErrors(t *testing.T) {
	if _, err := NewUAPIClientWithBackend("", &mockBackend{}); err == nil {
		t.Fatal("empty iface should fail")
	}
	if _, err := NewUAPIClientWithBackend("wg0", nil); err == nil {
		t.Fatal("nil backend should fail")
	}

	backend := &mockBackend{err: errors.New("boom")}
	cli, err := NewUAPIClientWithBackend("wg0", backend)
	if err != nil {
		t.Fatalf("new client failed: %v", err)
	}

	if err := cli.SetConfig(&wgtypes.Config{}); err == nil {
		t.Fatal("set config should fail")
	}
	if _, err := cli.GetDevice(); err == nil {
		t.Fatal("get device should fail")
	}
	if err := cli.SetConfig(nil); err == nil {
		t.Fatal("nil config should fail")
	}
}

func TestUAPIClose(t *testing.T) {
	backend := &mockBackend{}
	cli, err := NewUAPIClientWithBackend("wg0", backend)
	if err != nil {
		t.Fatalf("new client failed: %v", err)
	}
	if err := cli.Close(); err != nil {
		t.Fatalf("close failed: %v", err)
	}
	if !backend.closed {
		t.Fatal("backend should be closed")
	}
}
