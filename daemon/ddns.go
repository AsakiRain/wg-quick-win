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
	"github.com/wg-quick-win/wg-quick-win/wireguard"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

const defaultDDNSInterval = 60 * time.Second

// EndpointUpdater 抽象 WireGuard endpoint 更新能力，便于测试和后续 IPC 复用。
type EndpointUpdater interface {
	UpdatePeerEndpoint(iface string, peer wgtypes.Key, endpoint *net.UDPAddr) error
}

type endpointStatusProvider interface {
	GetStatus(name string) (*wireguard.Status, error)
}

type currentEndpointProvider interface {
	GetPeerEndpoint(iface string, peer wgtypes.Key) (*net.UDPAddr, error)
}

// DDNSMonitor 监控域名 endpoint，并在解析结果变化时更新 WireGuard 配置。
type DDNSMonitor struct {
	mu         sync.RWMutex
	config     *wgconfig.DDNSConfig
	resolver   resolver.Resolver
	updater    EndpointUpdater
	interfaces map[string]*InterfaceMonitor
	reporter   DDNSReporter
	locker     interfaceOperationLocker

	cancel context.CancelFunc
	done   chan struct{}
	runCtx context.Context
	tasks  map[string]*ddnsInterfaceTask
}

// DDNSReporter receives every background DDNS check result.
type DDNSReporter func(results []DDNSCheckResult, err error)

// InterfaceMonitor 保存单个接口的 DDNS 监控状态。
type InterfaceMonitor struct {
	Name         string
	Config       *wgconfig.InterfaceConfig
	Endpoints    map[wgtypes.Key]DomainEndpoint
	LastKnownIPs map[wgtypes.Key]net.IP
}

type ddnsInterfaceTask struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// SetReporter sets an optional callback used by the daemon to log background checks.
func (m *DDNSMonitor) SetReporter(reporter DDNSReporter) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.reporter = reporter
	m.mu.Unlock()
}

func (m *DDNSMonitor) SetInterfaceLocker(locker interfaceOperationLocker) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.locker = locker
	m.mu.Unlock()
}

// DomainEndpoint 表示一个仍以域名配置的 peer endpoint。
type DomainEndpoint struct {
	PublicKey wgtypes.Key
	Host      string
	Port      int
}

type DDNSCheckResult struct {
	Interface  string
	Peer       wgtypes.Key
	Host       string
	Port       int
	PreviousIP net.IP
	ResolvedIP net.IP
	Updated    bool
	Skipped    string
	Error      string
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
		tasks:      make(map[string]*ddnsInterfaceTask),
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
	m.startInterfaceTaskLocked(cfg.Name)
	return nil
}

// RemoveInterface 从监控列表移除接口。
func (m *DDNSMonitor) RemoveInterface(name string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	delete(m.interfaces, name)
	task := m.tasks[name]
	delete(m.tasks, name)
	m.mu.Unlock()
	stopDDNSTask(task)
}

// SetInterfaces replaces the monitored interface set using DDNS filtering rules.
func (m *DDNSMonitor) SetInterfaces(configs map[string]*wgconfig.InterfaceConfig) error {
	if m == nil {
		return errors.New("ddns monitor is nil")
	}

	next := make(map[string]*InterfaceMonitor)
	for name, cfg := range configs {
		if cfg == nil {
			continue
		}
		cfg.Name = name
		if !m.config.ShouldCheckDDNS(name) {
			continue
		}
		endpoints := domainEndpoints(cfg)
		if len(endpoints) == 0 {
			continue
		}
		next[name] = &InterfaceMonitor{
			Name:         name,
			Config:       cfg,
			Endpoints:    endpoints,
			LastKnownIPs: make(map[wgtypes.Key]net.IP),
		}
	}

	m.mu.Lock()
	for name, im := range next {
		if existing, ok := m.interfaces[name]; ok {
			for peer, ip := range existing.LastKnownIPs {
				if _, stillMonitored := im.Endpoints[peer]; stillMonitored {
					im.LastKnownIPs[peer] = append(net.IP(nil), ip...)
				}
			}
		}
	}
	var stopped []*ddnsInterfaceTask
	for name, task := range m.tasks {
		if _, ok := next[name]; !ok {
			stopped = append(stopped, task)
			delete(m.tasks, name)
		}
	}
	m.interfaces = next
	for name := range next {
		m.startInterfaceTaskLocked(name)
	}
	m.mu.Unlock()
	for _, task := range stopped {
		stopDDNSTask(task)
	}
	return nil
}

// CheckOnce 执行一次 DDNS 检查。
func (m *DDNSMonitor) CheckOnce(ctx context.Context) error {
	if m == nil {
		return errors.New("ddns monitor is nil")
	}

	_, err := m.CheckOnceWithResults(ctx)
	return err
}

func (m *DDNSMonitor) CheckOnceWithResults(ctx context.Context) ([]DDNSCheckResult, error) {
	if m == nil {
		return nil, errors.New("ddns monitor is nil")
	}

	monitors := m.snapshot()
	var errs []error
	var results []DDNSCheckResult
	for _, im := range monitors {
		items, err := m.checkInterface(ctx, im)
		results = append(results, items...)
		if err != nil {
			errs = append(errs, err)
		}
	}
	return results, errors.Join(errs...)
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
	if ctx == nil {
		ctx = context.Background()
	}
	interval := m.config.Interval
	if interval <= 0 {
		interval = defaultDDNSInterval
	}

	m.mu.Lock()
	if m.runCtx != nil {
		m.mu.Unlock()
		return errors.New("ddns monitor already running")
	}
	m.runCtx = ctx
	for name := range m.interfaces {
		m.startInterfaceTaskLocked(name)
	}
	m.mu.Unlock()

	<-ctx.Done()

	m.mu.Lock()
	tasks := make([]*ddnsInterfaceTask, 0, len(m.tasks))
	for name, task := range m.tasks {
		tasks = append(tasks, task)
		delete(m.tasks, name)
	}
	m.runCtx = nil
	m.mu.Unlock()
	for _, task := range tasks {
		stopDDNSTask(task)
	}
	return ctx.Err()
}

func (m *DDNSMonitor) report(results []DDNSCheckResult, err error) {
	m.mu.RLock()
	reporter := m.reporter
	m.mu.RUnlock()
	if reporter != nil {
		reporter(results, err)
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

func (m *DDNSMonitor) checkInterface(ctx context.Context, im *InterfaceMonitor) ([]DDNSCheckResult, error) {
	m.mu.RLock()
	locker := m.locker
	m.mu.RUnlock()
	if locker == nil {
		return m.checkInterfaceUnlocked(ctx, im)
	}
	var results []DDNSCheckResult
	err := locker.WithInterfaceLock(im.Name, func() error {
		var innerErr error
		results, innerErr = m.checkInterfaceUnlocked(ctx, im)
		return innerErr
	})
	return results, err
}

func (m *DDNSMonitor) checkInterfaceUnlocked(ctx context.Context, im *InterfaceMonitor) ([]DDNSCheckResult, error) {
	var errs []error
	var results []DDNSCheckResult
	running := true
	if provider, ok := m.updater.(endpointStatusProvider); ok {
		status, err := provider.GetStatus(im.Name)
		running = err == nil && status != nil && status.Running
	}
	for peer, endpoint := range im.Endpoints {
		result := DDNSCheckResult{
			Interface: im.Name,
			Peer:      peer,
			Host:      endpoint.Host,
			Port:      endpoint.Port,
		}
		if !running {
			result.Skipped = "interface not running"
			results = append(results, result)
			continue
		}
		ips, err := m.resolver.Resolve(ctx, endpoint.Host)
		if err != nil {
			result.Error = err.Error()
			results = append(results, result)
			errs = append(errs, fmt.Errorf("%s resolve %s failed: %w", im.Name, endpoint.Host, err))
			continue
		}

		ip := firstUsableIP(ips)
		if ip == nil {
			result.Error = "no usable IP"
			results = append(results, result)
			errs = append(errs, fmt.Errorf("%s resolve %s returned no usable IP", im.Name, endpoint.Host))
			continue
		}
		result.ResolvedIP = ip

		last := im.LastKnownIPs[peer]
		if provider, ok := m.updater.(currentEndpointProvider); ok {
			current, err := provider.GetPeerEndpoint(im.Name, peer)
			if err == nil && current != nil && current.IP != nil {
				result.PreviousIP = append(net.IP(nil), current.IP...)
			}
			if err == nil && sameEndpoint(current, ip, endpoint.Port) {
				m.setLastKnownIP(im.Name, peer, ip)
				results = append(results, result)
				continue
			}
		}
		if result.PreviousIP == nil && last != nil {
			result.PreviousIP = append(net.IP(nil), last...)
		}

		if last != nil && last.Equal(ip) {
			results = append(results, result)
			continue
		}

		nextEndpoint := &net.UDPAddr{IP: ip, Port: endpoint.Port}
		if err := m.updater.UpdatePeerEndpoint(im.Name, peer, nextEndpoint); err != nil {
			result.Error = err.Error()
			results = append(results, result)
			errs = append(errs, fmt.Errorf("%s update %s failed: %w", im.Name, endpoint.Host, err))
			continue
		}
		result.Updated = true
		results = append(results, result)
		m.setLastKnownIP(im.Name, peer, ip)
	}
	return results, errors.Join(errs...)
}

func (m *DDNSMonitor) startInterfaceTaskLocked(name string) {
	if m.runCtx == nil {
		return
	}
	if _, ok := m.tasks[name]; ok {
		return
	}
	taskCtx, cancel := context.WithCancel(m.runCtx)
	task := &ddnsInterfaceTask{cancel: cancel, done: make(chan struct{})}
	m.tasks[name] = task
	interval := m.config.Interval
	if interval <= 0 {
		interval = defaultDDNSInterval
	}
	go m.runInterfaceDDNSTask(taskCtx, name, interval, task.done)
}

func (m *DDNSMonitor) runInterfaceDDNSTask(ctx context.Context, name string, interval time.Duration, done chan<- struct{}) {
	defer close(done)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			im := m.snapshotInterface(name)
			if im == nil {
				return
			}
			results, err := m.checkInterface(ctx, im)
			m.report(results, err)
		}
	}
}

func (m *DDNSMonitor) snapshotInterface(name string) *InterfaceMonitor {
	m.mu.RLock()
	defer m.mu.RUnlock()
	im := m.interfaces[name]
	if im == nil {
		return nil
	}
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
	return cp
}

func stopDDNSTask(task *ddnsInterfaceTask) {
	if task == nil {
		return
	}
	if task.cancel != nil {
		task.cancel()
	}
	if task.done != nil {
		<-task.done
	}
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

func sameEndpoint(current *net.UDPAddr, ip net.IP, port int) bool {
	if current == nil || ip == nil {
		return false
	}
	return current.Port == port && current.IP.Equal(ip)
}
