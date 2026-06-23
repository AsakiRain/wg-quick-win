package wireguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"sync"
	"time"

	"github.com/wg-quick-win/wg-quick-win/wgconfig"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

// Status 表示接口实例状态。
type Status struct {
	Name    string
	Running bool
	WgBin   string
}

type ifaceHooks struct {
	preDown  []string
	postDown []string
}

// WgBinManager 管理多个 WireGuard 用户态实例。
type WgBinManager struct {
	mu          sync.RWMutex
	instances   map[string]*WgBinInstance
	hooks       map[string]ifaceHooks
	defaultBin  string
	configDir   string
	newInstance func(name, bin string) *WgBinInstance
	newUAPI     func(iface string) (*UAPIClient, error)
}

// NewWgBinManager 创建管理器。
func NewWgBinManager(defaultBin, configDir string) *WgBinManager {
	return &WgBinManager{
		instances:   make(map[string]*WgBinInstance),
		hooks:       make(map[string]ifaceHooks),
		defaultBin:  defaultBin,
		configDir:   configDir,
		newInstance: NewWgBinInstance,
		newUAPI:     NewUAPIClient,
	}
}

// StartInterface 启动指定接口。
func (m *WgBinManager) StartInterface(cfg *wgconfig.InterfaceConfig) error {
	if cfg == nil {
		return errors.New("interface config is nil")
	}
	if cfg.Name == "" {
		return errors.New("interface name is required")
	}

	bin := cfg.WgBin
	if bin == "" {
		bin = m.defaultBin
	}
	if bin == "" {
		return fmt.Errorf("no wgbin configured for interface %s", cfg.Name)
	}

	m.mu.Lock()
	if _, exists := m.instances[cfg.Name]; exists {
		m.mu.Unlock()
		return fmt.Errorf("interface %s already running", cfg.Name)
	}
	inst := m.newInstance(cfg.Name, bin)
	m.instances[cfg.Name] = inst
	m.hooks[cfg.Name] = ifaceHooks{preDown: append([]string{}, cfg.PreDown...), postDown: append([]string{}, cfg.PostDown...)}
	m.mu.Unlock()

	if err := ExecuteHook(cfg.PreUp, cfg.Name); err != nil {
		m.cleanupInstance(cfg.Name)
		return err
	}

	if err := inst.Start(context.Background()); err != nil {
		m.cleanupInstance(cfg.Name)
		return err
	}

	uapi, err := m.newUAPI(cfg.Name)
	if err != nil {
		_ = inst.Stop(2 * time.Second)
		m.cleanupInstance(cfg.Name)
		return err
	}
	defer uapi.Close()

	if err := uapi.SetConfig(interfaceToWGConfig(cfg)); err != nil {
		_ = inst.Stop(2 * time.Second)
		m.cleanupInstance(cfg.Name)
		return err
	}

	if err := ExecuteHook(cfg.PostUp, cfg.Name); err != nil {
		_ = inst.Stop(2 * time.Second)
		m.cleanupInstance(cfg.Name)
		return err
	}

	// 进程自然退出时自动从管理器移除
	go func(name string, i *WgBinInstance) {
		_ = i.Wait()
		m.mu.Lock()
		if cur, ok := m.instances[name]; ok && cur == i {
			delete(m.instances, name)
			delete(m.hooks, name)
		}
		m.mu.Unlock()
	}(cfg.Name, inst)

	return nil
}

// StopInterface 停止指定接口。
func (m *WgBinManager) StopInterface(name string) error {
	m.mu.RLock()
	inst, ok := m.instances[name]
	h := m.hooks[name]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("interface %s not found", name)
	}

	if err := ExecuteHook(h.preDown, name); err != nil {
		return err
	}
	if err := inst.Stop(5 * time.Second); err != nil {
		return err
	}
	if err := ExecuteHook(h.postDown, name); err != nil {
		return err
	}

	m.cleanupInstance(name)
	return nil
}

func (m *WgBinManager) cleanupInstance(name string) {
	m.mu.Lock()
	delete(m.instances, name)
	delete(m.hooks, name)
	m.mu.Unlock()
}

// GetStatus 获取接口状态。
func (m *WgBinManager) GetStatus(name string) (*Status, error) {
	m.mu.RLock()
	inst, ok := m.instances[name]
	m.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("interface %s not found", name)
	}

	return &Status{
		Name:    name,
		Running: inst.IsRunning(),
		WgBin:   inst.BinPath,
	}, nil
}

// UpdatePeerEndpoint 更新运行中接口的单个 Peer endpoint。
func (m *WgBinManager) UpdatePeerEndpoint(iface string, peer wgtypes.Key, endpoint *net.UDPAddr) error {
	if iface == "" {
		return errors.New("interface name is required")
	}
	if endpoint == nil {
		return errors.New("endpoint is required")
	}

	m.mu.RLock()
	_, ok := m.instances[iface]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("interface %s not found", iface)
	}

	uapi, err := m.newUAPI(iface)
	if err != nil {
		return err
	}
	defer uapi.Close()

	return uapi.SetConfig(&wgtypes.Config{
		Peers: []wgtypes.PeerConfig{{
			PublicKey:  peer,
			UpdateOnly: true,
			Endpoint:   endpoint,
		}},
	})
}

// ListInterfaces 列出当前实例名。
func (m *WgBinManager) ListInterfaces() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, 0, len(m.instances))
	for name := range m.instances {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// StopAll 停止全部实例。
func (m *WgBinManager) StopAll() {
	names := m.ListInterfaces()
	for _, name := range names {
		_ = m.StopInterface(name)
	}
}

func interfaceToWGConfig(cfg *wgconfig.InterfaceConfig) *wgtypes.Config {
	out := &wgtypes.Config{ReplacePeers: true}
	if cfg == nil {
		return out
	}

	out.PrivateKey = &cfg.PrivateKey
	for _, p := range cfg.Peers {
		pc := wgtypes.PeerConfig{
			PublicKey:         p.PublicKey,
			ReplaceAllowedIPs: true,
			AllowedIPs:        append([]net.IPNet(nil), p.AllowedIPs...),
		}
		if p.PresharedKey != nil {
			pc.PresharedKey = p.PresharedKey
		}
		if p.Endpoint != nil {
			pc.Endpoint = p.Endpoint
		}
		if p.Keepalive > 0 {
			keepalive := p.Keepalive
			pc.PersistentKeepaliveInterval = &keepalive
		}
		out.Peers = append(out.Peers, pc)
	}
	return out
}
