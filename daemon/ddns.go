package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/wg-quick-win/wg-quick-win/resolver"
	"github.com/wg-quick-win/wg-quick-win/wgconfig"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

const defaultDDNSInterval = 60 * time.Second

// EndpointUpdater 抽象 WireGuard endpoint 更新能力，便于测试和后续 IPC 复用。
type EndpointUpdater interface {
	UpdatePeerEndpoint(iface string, peer wgtypes.Key, endpoint *net.UDPAddr) error
}

// DDNSMonitor 监控域名 endpoint，并在解析结果变化时更新 WireGuard 配置。
type DDNSMonitor struct {
	mu         sync.RWMutex
	config     *wgconfig.DDNSConfig
	resolver   resolver.Resolver
	updater    EndpointUpdater
	interfaces map[string]*InterfaceMonitor

	cancel context.CancelFunc
	done   chan struct{}
}

// InterfaceMonitor 保存单个接口的 DDNS 监控状态。
type InterfaceMonitor struct {
	Name         string
	Config       *wgconfig.InterfaceConfig
	Endpoints    map[wgtypes.Key]DomainEndpoint
	LastKnownIPs map[wgtypes.Key]net.IP
}

// DomainEndpoint 表示一个仍以域名配置的 peer endpoint。
type DomainEndpoint struct {
	PublicKey wgtypes.Key
	Host      string
	Port      int
}

// NewDDNSMonitor 创建 DDNS 监控器。
func NewDDNSMonitor(cfg *wgconfig.DDNSConfig, res resolver.Resolver, updater EndpointUpdater) (*DDNSMonitor, error) {
	if cfg == nil {
		return nil, errors.New("ddns config is required")
	}
	if res == nil {
		return nil, errors.New("resolver is required")
	}
	if updater == nil {
		return nil, errors.New("endpoint updater is required")
	}

	return &DDNSMonitor{
		config:     cfg,
		resolver:   res,
		updater:    updater,
		interfaces: make(map[string]*InterfaceMonitor),
		done:       make(chan struct{}),
	}, nil
}

// AddInterface 添加一个接口到 DDNS 监控列表。无域名 endpoint 或被配置过滤时会被忽略。
func (m *DDNSMonitor) AddInterface(cfg *wgconfig.InterfaceConfig) error {
	if m == nil {
		return errors.New("ddns monitor is nil")
	}
	if cfg == nil {
		return errors.New("interface config is required")
	}
	if cfg.Name == "" {
		return errors.New("interface name is required")
	}
	if !m.config.ShouldCheckDDNS(cfg.Name) {
		return nil
	}

	endpoints := domainEndpoints(cfg)
	if len(endpoints) == 0 {
		return nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.interfaces[cfg.Name] = &InterfaceMonitor{
		Name:         cfg.Name,
		Config:       cfg,
		Endpoints:    endpoints,
		LastKnownIPs: make(map[wgtypes.Key]net.IP),
	}
	return nil
}

// RemoveInterface 从监控列表移除接口。
func (m *DDNSMonitor) RemoveInterface(name string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	delete(m.interfaces, name)
	m.mu.Unlock()
}

// CheckOnce 执行一次 DDNS 检查。
func (m *DDNSMonitor) CheckOnce(ctx context.Context) error {
	if m == nil {
		return errors.New("ddns monitor is nil")
	}

	monitors := m.snapshot()
	var errs []error
	for _, im := range monitors {
		if err := m.checkInterface(ctx, im); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Start 启动后台监控循环。
func (m *DDNSMonitor) Start(ctx context.Context) error {
	if m == nil {
		return errors.New("ddns monitor is nil")
	}

	m.mu.Lock()
	if m.cancel != nil {
		m.mu.Unlock()
		return errors.New("ddns monitor already running")
	}
	runCtx, cancel := context.WithCancel(ctx)
	m.cancel = cancel
	m.done = make(chan struct{})
	m.mu.Unlock()

	go func() {
		defer close(m.done)
		_ = m.Run(runCtx)
	}()
	return nil
}

// Stop 停止后台监控循环。
func (m *DDNSMonitor) Stop(ctx context.Context) error {
	if m == nil {
		return nil
	}

	m.mu.Lock()
	cancel := m.cancel
	done := m.done
	m.cancel = nil
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Run 阻塞运行 DDNS 检查循环，直到 ctx 取消。
func (m *DDNSMonitor) Run(ctx context.Context) error {
	interval := m.config.Interval
	if interval <= 0 {
		interval = defaultDDNSInterval
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			_ = m.CheckOnce(ctx)
		}
	}
}

func (m *DDNSMonitor) snapshot() []*InterfaceMonitor {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]*InterfaceMonitor, 0, len(m.interfaces))
	for _, im := range m.interfaces {
		cp := &InterfaceMonitor{
			Name:         im.Name,
			Config:       im.Config,
			Endpoints:    make(map[wgtypes.Key]DomainEndpoint, len(im.Endpoints)),
			LastKnownIPs: make(map[wgtypes.Key]net.IP, len(im.LastKnownIPs)),
		}
		for key, ep := range im.Endpoints {
			cp.Endpoints[key] = ep
		}
		for key, ip := range im.LastKnownIPs {
			cp.LastKnownIPs[key] = append(net.IP(nil), ip...)
		}
		out = append(out, cp)
	}
	return out
}

func (m *DDNSMonitor) checkInterface(ctx context.Context, im *InterfaceMonitor) error {
	var errs []error
	for peer, endpoint := range im.Endpoints {
		ips, err := m.resolver.Resolve(ctx, endpoint.Host)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s resolve %s failed: %w", im.Name, endpoint.Host, err))
			continue
		}

		ip := firstUsableIP(ips)
		if ip == nil {
			errs = append(errs, fmt.Errorf("%s resolve %s returned no usable IP", im.Name, endpoint.Host))
			continue
		}

		if last := im.LastKnownIPs[peer]; last != nil && last.Equal(ip) {
			continue
		}

		nextEndpoint := &net.UDPAddr{IP: ip, Port: endpoint.Port}
		if err := m.updater.UpdatePeerEndpoint(im.Name, peer, nextEndpoint); err != nil {
			errs = append(errs, fmt.Errorf("%s update %s failed: %w", im.Name, endpoint.Host, err))
			continue
		}
		m.setLastKnownIP(im.Name, peer, ip)
	}
	return errors.Join(errs...)
}

func (m *DDNSMonitor) setLastKnownIP(iface string, peer wgtypes.Key, ip net.IP) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if im, ok := m.interfaces[iface]; ok {
		im.LastKnownIPs[peer] = append(net.IP(nil), ip...)
	}
}

func domainEndpoints(cfg *wgconfig.InterfaceConfig) map[wgtypes.Key]DomainEndpoint {
	out := make(map[wgtypes.Key]DomainEndpoint)
	for _, peer := range cfg.Peers {
		if peer.Endpoint == nil {
			continue
		}
		if peer.Endpoint.Zone == "" {
			continue
		}
		if !peer.Endpoint.IP.Equal(net.IPv4zero) {
			continue
		}
		out[peer.PublicKey] = DomainEndpoint{
			PublicKey: peer.PublicKey,
			Host:      peer.Endpoint.Zone,
			Port:      peer.Endpoint.Port,
		}
	}
	return out
}

func firstUsableIP(ips []net.IP) net.IP {
	for _, ip := range ips {
		if ip == nil {
			continue
		}
		if v4 := ip.To4(); v4 != nil {
			return append(net.IP(nil), v4...)
		}
		return append(net.IP(nil), ip...)
	}
	return nil
}
