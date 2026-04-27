package wireguard

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/wg-quick-win/wg-quick-win/wgconfig"
)

// Status 表示接口实例状态。
type Status struct {
	Name    string
	Running bool
	WgBin   string
}

// WgBinManager 管理多个 WireGuard 用户态实例。
type WgBinManager struct {
	mu          sync.RWMutex
	instances   map[string]*WgBinInstance
	defaultBin  string
	configDir   string
	newInstance func(name, bin string) *WgBinInstance
}

// NewWgBinManager 创建管理器。
func NewWgBinManager(defaultBin, configDir string) *WgBinManager {
	return &WgBinManager{
		instances:   make(map[string]*WgBinInstance),
		defaultBin:  defaultBin,
		configDir:   configDir,
		newInstance: NewWgBinInstance,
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
	m.mu.Unlock()

	if err := inst.Start(context.Background()); err != nil {
		m.mu.Lock()
		delete(m.instances, cfg.Name)
		m.mu.Unlock()
		return err
	}

	// 进程自然退出时自动从管理器移除
	go func(name string, i *WgBinInstance) {
		_ = i.Wait()
		m.mu.Lock()
		if cur, ok := m.instances[name]; ok && cur == i {
			delete(m.instances, name)
		}
		m.mu.Unlock()
	}(cfg.Name, inst)

	return nil
}

// StopInterface 停止指定接口。
func (m *WgBinManager) StopInterface(name string) error {
	m.mu.RLock()
	inst, ok := m.instances[name]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("interface %s not found", name)
	}

	if err := inst.Stop(5 * time.Second); err != nil {
		return err
	}

	m.mu.Lock()
	delete(m.instances, name)
	m.mu.Unlock()
	return nil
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
