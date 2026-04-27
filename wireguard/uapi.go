package wireguard

import (
	"errors"
	"fmt"
	"net"

	"golang.zx2c4.com/wireguard/wgctrl"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

// deviceBackend 抽象 WireGuard 控制后端，便于测试。
type deviceBackend interface {
	ConfigureDevice(name string, cfg wgtypes.Config) error
	Device(name string) (*wgtypes.Device, error)
	Close() error
}

// UAPIClient 负责配置和查询接口设备状态。
type UAPIClient struct {
	iface   string
	backend deviceBackend
}

// NewUAPIClient 创建真实后端客户端。
func NewUAPIClient(iface string) (*UAPIClient, error) {
	if iface == "" {
		return nil, errors.New("interface name is required")
	}
	client, err := wgctrl.New()
	if err != nil {
		return nil, fmt.Errorf("create wgctrl client failed: %w", err)
	}
	return &UAPIClient{iface: iface, backend: client}, nil
}

// NewUAPIClientWithBackend 创建测试/自定义后端客户端。
func NewUAPIClientWithBackend(iface string, backend deviceBackend) (*UAPIClient, error) {
	if iface == "" {
		return nil, errors.New("interface name is required")
	}
	if backend == nil {
		return nil, errors.New("backend is required")
	}
	return &UAPIClient{iface: iface, backend: backend}, nil
}

// SetConfig 下发配置到指定接口。
func (c *UAPIClient) SetConfig(cfg *wgtypes.Config) error {
	if c == nil || c.backend == nil {
		return errors.New("uapi client is not initialized")
	}
	if cfg == nil {
		return errors.New("config is required")
	}
	if err := c.backend.ConfigureDevice(c.iface, *cfg); err != nil {
		return fmt.Errorf("configure device failed: %w", err)
	}
	return nil
}

// GetDevice 获取设备完整状态。
func (c *UAPIClient) GetDevice() (*wgtypes.Device, error) {
	if c == nil || c.backend == nil {
		return nil, errors.New("uapi client is not initialized")
	}
	dev, err := c.backend.Device(c.iface)
	if err != nil {
		return nil, fmt.Errorf("get device failed: %w", err)
	}
	return dev, nil
}

// GetConfig 从设备状态构建一个可用于再次下发的配置快照。
func (c *UAPIClient) GetConfig() (*wgtypes.Config, error) {
	dev, err := c.GetDevice()
	if err != nil {
		return nil, err
	}
	return deviceToConfig(dev), nil
}

func deviceToConfig(dev *wgtypes.Device) *wgtypes.Config {
	if dev == nil {
		return &wgtypes.Config{}
	}

	cfg := &wgtypes.Config{
		PrivateKey:   &dev.PrivateKey,
		ListenPort:   &dev.ListenPort,
		FirewallMark: &dev.FirewallMark,
		Peers:        make([]wgtypes.PeerConfig, 0, len(dev.Peers)),
	}

	for _, p := range dev.Peers {
		peer := wgtypes.PeerConfig{
			PublicKey:                   p.PublicKey,
			PresharedKey:                &p.PresharedKey,
			Endpoint:                    p.Endpoint,
			PersistentKeepaliveInterval: &p.PersistentKeepaliveInterval,
			AllowedIPs:                  append([]net.IPNet(nil), p.AllowedIPs...),
		}
		cfg.Peers = append(cfg.Peers, peer)
	}

	return cfg
}

// Close 释放底层资源。
func (c *UAPIClient) Close() error {
	if c == nil || c.backend == nil {
		return nil
	}
	return c.backend.Close()
}
