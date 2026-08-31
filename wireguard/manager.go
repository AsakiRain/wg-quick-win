package wireguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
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
	routes   []string
}

type networkConfigurator interface {
	SetIPAddress(iface, ip, mask string) error
	SetMTU(iface string, mtu int) error
	AddRoute(dest, iface string, metric int) error
	DeleteRoute(dest, iface string) error
	SetDNS(iface string, dns []net.IP) error
}

type netshConfigurator struct{}

func (netshConfigurator) SetIPAddress(iface, ip, mask string) error {
	return SetIPAddress(iface, ip, mask)
}

func (netshConfigurator) SetMTU(iface string, mtu int) error {
	return SetMTU(iface, mtu)
}

func (netshConfigurator) AddRoute(dest, iface string, metric int) error {
	return AddRoute(dest, iface, metric)
}

func (netshConfigurator) DeleteRoute(dest, iface string) error {
	return DeleteRoute(dest, iface)
}

func (netshConfigurator) SetDNS(iface string, dns []net.IP) error {
	return SetDNS(iface, dns)
}

// WgBinManager 管理多个 WireGuard 用户态实例。
type WgBinManager struct {
	mu          sync.RWMutex
	profileMu   sync.Mutex
	instances   map[string]*WgBinInstance
	official    map[string]string
	officialCfg map[string]string
	hooks       map[string]ifaceHooks
	profiles    map[string]*networkProfileIdentity
	officialBin string
	configDir   string
	logDir      string
	logFlush    bool
	wintunPath  string
	discoverWG  bool
	newInstance func(name, bin string) *WgBinInstance
	newUAPI     func(iface string) (*UAPIClient, error)
	netcfg      networkConfigurator
	wgTool      string
	runCmd      func(name string, args ...string) ([]byte, error)
	profilesAPI networkProfileTracker
}

// SetLogDir sets the directory used for per-interface WgBin stdout/stderr logs.
func (m *WgBinManager) SetLogDir(dir string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.logDir = dir
}

// SetLogFlush controls whether per-interface WgBin logs are flushed after each write.
func (m *WgBinManager) SetLogFlush(flush bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.logFlush = flush
}

// SetWGTool sets the wg.exe path used for status and setconf operations.
func (m *WgBinManager) SetWGTool(tool string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if strings.TrimSpace(tool) == "" {
		tool = "wg.exe"
	}
	m.wgTool = tool
}

// SetWintunPath sets an optional wintun.dll path or directory for wireguard-mix.
func (m *WgBinManager) SetWintunPath(path string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.wintunPath = path
}

// SetDiscoverExisting controls whether wg.exe-listed interfaces are included in status/control.
func (m *WgBinManager) SetDiscoverExisting(discover bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.discoverWG = discover
}

// NewWgBinManager 创建管理器。
func NewWgBinManager(officialBin, configDir string) *WgBinManager {
	mgr := &WgBinManager{
		instances:   make(map[string]*WgBinInstance),
		official:    make(map[string]string),
		officialCfg: make(map[string]string),
		hooks:       make(map[string]ifaceHooks),
		profiles:    make(map[string]*networkProfileIdentity),
		officialBin: officialBin,
		configDir:   configDir,
		newInstance: NewWgBinInstance,
		newUAPI:     NewUAPIClient,
		netcfg:      netshConfigurator{},
		wgTool:      "wg.exe",
		runCmd: func(name string, args ...string) ([]byte, error) {
			return exec.Command(name, args...).CombinedOutput()
		},
	}
	if configDir != "" {
		mgr.profilesAPI = newNetworkProfileTracker(filepath.Join(runtimeBaseDir(configDir), "runtime", "userspace-profiles"))
	}
	return mgr
}

// StartInterface 启动指定接口。
func (m *WgBinManager) StartInterface(cfg *wgconfig.InterfaceConfig) error {
	return m.StartInterfaceWithProgress(cfg, nil)
}

// PreflightInterface checks backend dependencies without starting the interface.
func (m *WgBinManager) PreflightInterface(cfg *wgconfig.InterfaceConfig) error {
	if err := validateInterfaceConfigForStart(cfg); err != nil {
		return err
	}
	if cfg.WgBin == "" {
		_, err := m.resolveOfficialBin()
		return err
	}
	inst := NewWgBinInstance(cfg.Name, cfg.WgBin)
	inst.Wintun = m.wintunPath
	inst.RequireWintun = true
	return inst.CheckLaunch()
}

// StartInterfaceWithProgress starts an interface and reports major startup steps.
func (m *WgBinManager) StartInterfaceWithProgress(cfg *wgconfig.InterfaceConfig, progress func(format string, args ...any)) error {
	if err := validateInterfaceConfigForStart(cfg); err != nil {
		return err
	}
	if cfg.WgBin == "" {
		bin, err := m.resolveOfficialBin()
		if err != nil {
			return err
		}
		reportProgress(progress, "准备官方 NT 接口 interface=%s official_bin=%s", cfg.Name, bin)
		return m.startOfficialTunnelWithProgress(cfg, bin, progress)
	}
	reportProgress(progress, "准备 userspace 接口 interface=%s wgbin=%s", cfg.Name, cfg.WgBin)
	return m.startUserspaceInterfaceWithProgress(cfg, cfg.WgBin, progress)
}

func validateInterfaceConfigForStart(cfg *wgconfig.InterfaceConfig) error {
	if cfg == nil {
		return errors.New("interface config is nil")
	}
	if cfg.Name == "" {
		return errors.New("interface name is required")
	}
	return nil
}

func (m *WgBinManager) resolveOfficialBin() (string, error) {
	if m.officialBin != "" {
		return resolveExecutable(m.officialBin)
	}
	bin, err := findDefaultWireGuardBin()
	if err != nil {
		return "", fmt.Errorf("未配置 official_bin，且未能自动找到官方 WireGuard: %w", err)
	}
	return bin, nil
}

func (m *WgBinManager) startUserspaceInterfaceWithProgress(cfg *wgconfig.InterfaceConfig, bin string, progress func(format string, args ...any)) error {
	m.mu.Lock()
	if _, exists := m.instances[cfg.Name]; exists {
		m.mu.Unlock()
		return fmt.Errorf("interface %s already running", cfg.Name)
	}
	inst := m.newInstance(cfg.Name, bin)
	if m.logDir != "" {
		inst.LogFile = filepath.Join(m.logDir, cfg.Name+".log")
	}
	inst.Wintun = m.wintunPath
	inst.RequireWintun = true
	inst.LogFlush = m.logFlush
	m.instances[cfg.Name] = inst
	m.hooks[cfg.Name] = ifaceHooks{preDown: append([]string{}, cfg.PreDown...), postDown: append([]string{}, cfg.PostDown...)}
	m.mu.Unlock()

	if err := ExecuteHook(cfg.PreUp, cfg.Name); err != nil {
		m.cleanupInstance(cfg.Name)
		return err
	}

	if err := inst.CheckLaunch(); err != nil {
		m.cleanupInstance(cfg.Name)
		return err
	}

	reportProgress(progress, "启动 WgBin 进程 interface=%s", cfg.Name)
	if err := inst.Start(context.Background()); err != nil {
		m.cleanupInstance(cfg.Name)
		return err
	}
	reportProgress(progress, "WgBin 进程已启动 interface=%s", cfg.Name)
	m.captureNetworkProfile(cfg.Name, progress)

	reportProgress(progress, "写入 WireGuard 配置 interface=%s", cfg.Name)
	if err := m.applyWireGuardConfigWithProgress(cfg, 5*time.Second, progress); err != nil {
		return m.abortUserspaceStart(cfg.Name, inst, err, progress)
	}
	reportProgress(progress, "WireGuard 配置已写入 interface=%s", cfg.Name)

	reportProgress(progress, "配置 Windows 网络 interface=%s", cfg.Name)
	routes, err := m.configureNetwork(cfg)
	if err != nil {
		return m.abortUserspaceStart(cfg.Name, inst, err, progress)
	}
	m.mu.Lock()
	if h, ok := m.hooks[cfg.Name]; ok {
		h.routes = routes
		m.hooks[cfg.Name] = h
	}
	m.mu.Unlock()
	reportProgress(progress, "Windows 网络已配置 interface=%s routes=%d", cfg.Name, len(routes))
	m.captureNetworkProfile(cfg.Name, progress)

	if err := ExecuteHook(cfg.PostUp, cfg.Name); err != nil {
		return m.abortUserspaceStart(cfg.Name, inst, err, progress)
	}

	// 进程自然退出时自动从管理器移除
	go func(name string, i *WgBinInstance) {
		_ = i.Wait()
		m.mu.Lock()
		owned := false
		if cur, ok := m.instances[name]; ok && cur == i {
			owned = true
			delete(m.instances, name)
			delete(m.hooks, name)
		}
		m.mu.Unlock()
		if owned {
			_ = m.cleanupNetworkProfile(name)
		}
	}(cfg.Name, inst)

	return nil
}

func (m *WgBinManager) abortUserspaceStart(name string, inst *WgBinInstance, cause error, progress func(format string, args ...any)) error {
	// Retry capture before stopping in case NLM had not published the profile
	// immediately after the process started.
	m.captureNetworkProfile(name, progress)
	stopErr := inst.Stop(2 * time.Second)
	profileErr := m.cleanupNetworkProfile(name)
	m.cleanupInstance(name)
	if profileErr != nil {
		profileErr = fmt.Errorf("启动回滚时清理 Windows Network Profile 失败: %w", profileErr)
	}
	return errors.Join(cause, stopErr, profileErr)
}

func (m *WgBinManager) startOfficialTunnelWithProgress(cfg *wgconfig.InterfaceConfig, bin string, progress func(format string, args ...any)) error {
	m.mu.Lock()
	if _, exists := m.instances[cfg.Name]; exists {
		m.mu.Unlock()
		return fmt.Errorf("interface %s already running", cfg.Name)
	}
	if _, exists := m.official[cfg.Name]; exists {
		m.mu.Unlock()
		return fmt.Errorf("interface %s already running", cfg.Name)
	}
	m.official[cfg.Name] = bin
	m.hooks[cfg.Name] = ifaceHooks{preDown: append([]string{}, cfg.PreDown...), postDown: append([]string{}, cfg.PostDown...)}
	m.mu.Unlock()

	if err := ExecuteHook(cfg.PreUp, cfg.Name); err != nil {
		m.cleanupInstance(cfg.Name)
		return err
	}

	path := m.officialTunnelConfigPath(cfg.Name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		m.cleanupInstance(cfg.Name)
		return err
	}
	if err := os.WriteFile(path, []byte(formatOfficialTunnelConfig(cfg)), 0600); err != nil {
		m.cleanupInstance(cfg.Name)
		return err
	}
	m.mu.Lock()
	m.officialCfg[cfg.Name] = path
	m.mu.Unlock()

	reportProgress(progress, "安装官方 tunnel service interface=%s config=%s", cfg.Name, path)
	out, err := m.runCommand(bin, "/installtunnelservice", path)
	if err != nil {
		m.cleanupInstance(cfg.Name)
		return formatCommandError("wireguard.exe /installtunnelservice 失败", err, out)
	}
	reportProgress(progress, "官方 tunnel service 已安装 interface=%s", cfg.Name)
	if err := m.waitOfficialTunnelRunning(cfg.Name, 10*time.Second); err != nil {
		_ = m.stopOfficialTunnel(cfg.Name, bin)
		m.cleanupInstance(cfg.Name)
		return err
	}
	reportProgress(progress, "官方 tunnel service 已运行 interface=%s", cfg.Name)

	reportProgress(progress, "写入 WireGuard 配置 interface=%s", cfg.Name)
	if err := m.applyWireGuardConfigWithProgress(cfg, 5*time.Second, progress); err != nil {
		_ = m.stopOfficialTunnel(cfg.Name, bin)
		m.cleanupInstance(cfg.Name)
		return err
	}
	reportProgress(progress, "WireGuard 配置已写入 interface=%s", cfg.Name)

	reportProgress(progress, "配置 Windows 网络 interface=%s", cfg.Name)
	routes, err := m.configureNetwork(cfg)
	if err != nil {
		_ = m.stopOfficialTunnel(cfg.Name, bin)
		m.cleanupInstance(cfg.Name)
		return err
	}
	m.mu.Lock()
	if h, ok := m.hooks[cfg.Name]; ok {
		h.routes = routes
		m.hooks[cfg.Name] = h
	}
	m.mu.Unlock()
	reportProgress(progress, "Windows 网络已配置 interface=%s routes=%d", cfg.Name, len(routes))

	if err := ExecuteHook(cfg.PostUp, cfg.Name); err != nil {
		_ = m.stopOfficialTunnel(cfg.Name, bin)
		m.cleanupInstance(cfg.Name)
		return err
	}
	return nil
}

func (m *WgBinManager) applyWireGuardConfig(cfg *wgconfig.InterfaceConfig, timeout time.Duration) error {
	return m.applyWireGuardConfigWithProgress(cfg, timeout, nil)
}

func (m *WgBinManager) applyWireGuardConfigWithProgress(cfg *wgconfig.InterfaceConfig, timeout time.Duration, progress func(format string, args ...any)) error {
	if cfg.HasDomainEndpoint() {
		return fmt.Errorf("接口 %s 启动前必须先解析域名 endpoint", cfg.Name)
	}

	reportProgress(progress, "尝试通过 UAPI 配置 interface=%s", cfg.Name)
	uapi, err := m.connectUAPI(cfg.Name, timeout)
	if err == nil {
		defer uapi.Close()
		if err := setConfigWithRetry(uapi, interfaceToWGConfig(cfg), timeout); err == nil {
			reportProgress(progress, "已通过 UAPI 配置 interface=%s", cfg.Name)
			return nil
		} else {
			reportProgress(progress, "UAPI 配置失败 interface=%s error=%v", cfg.Name, err)
		}
	} else {
		reportProgress(progress, "UAPI 不可用 interface=%s error=%v", cfg.Name, err)
	}
	reportProgress(progress, "回退到 wg.exe setconf interface=%s", cfg.Name)
	return m.setConfWithWGToolRetry(cfg, timeout)
}

func reportProgress(progress func(format string, args ...any), format string, args ...any) {
	if progress != nil {
		progress(format, args...)
	}
}

func (m *WgBinManager) setConfWithWGToolRetry(cfg *wgconfig.InterfaceConfig, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		err := m.setConfWithWGTool(cfg)
		if err == nil {
			return nil
		}
		lastErr = err
		if time.Now().After(deadline) {
			return lastErr
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (m *WgBinManager) setConfWithWGTool(cfg *wgconfig.InterfaceConfig) error {
	tool, err := resolveWGTool(m.wgTool)
	if err != nil {
		return fmt.Errorf("找不到 wg 工具 %q: %w", m.wgTool, err)
	}

	dir, err := os.MkdirTemp("", "wg-quick-win-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	path := filepath.Join(dir, cfg.Name+".conf")
	if err := os.WriteFile(path, []byte(formatWGSetConf(cfg)), 0600); err != nil {
		return err
	}

	out, err := m.runCommand(tool, "setconf", cfg.Name, path)
	if err != nil {
		return formatCommandError("wg setconf 失败", err, out)
	}
	return nil
}

func (m *WgBinManager) runCommand(name string, args ...string) ([]byte, error) {
	if m.runCmd != nil {
		return m.runCmd(name, args...)
	}
	return exec.Command(name, args...).CombinedOutput()
}

func (m *WgBinManager) officialTunnelConfigPath(name string) string {
	return filepath.Join(runtimeBaseDir(m.configDir), "runtime", "official", name+".conf")
}

func runtimeBaseDir(configDir string) string {
	base := filepath.Dir(configDir)
	if configDir == "" || base == "." {
		base = filepath.Join(os.Getenv("ProgramData"), "wg-quick-win")
		if strings.TrimSpace(os.Getenv("ProgramData")) == "" {
			base = os.TempDir()
		}
	}
	return base
}

func resolveWGTool(tool string) (string, error) {
	if filepath.IsAbs(tool) || strings.ContainsAny(tool, `\/`) {
		return resolveExecutable(tool)
	}
	if found, err := exec.LookPath(tool); err == nil {
		return found, nil
	}
	candidates := []string{
		filepath.Join(os.Getenv("ProgramFiles"), "WireGuard", tool),
		filepath.Join(os.Getenv("ProgramFiles(x86)"), "WireGuard", tool),
	}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("%s not found", tool)
}

func findDefaultWireGuardBin() (string, error) {
	return findExecutableInSearchPath("wireguard.exe", []string{
		filepath.Join(os.Getenv("ProgramFiles"), "WireGuard"),
		filepath.Join(os.Getenv("ProgramFiles(x86)"), "WireGuard"),
	})
}

func findExecutableInSearchPath(name string, first []string) (string, error) {
	var dirs []string
	dirs = append(dirs, first...)
	dirs = append(dirs, filepath.SplitList(os.Getenv("PATH"))...)
	seen := map[string]bool{}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		clean := filepath.Clean(dir)
		key := strings.ToLower(clean)
		if seen[key] {
			continue
		}
		seen[key] = true
		candidate := filepath.Join(clean, name)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("%s not found in PATH or standard WireGuard install directories", name)
}

// RunWGTool runs wg.exe with the provided raw arguments and returns combined output.
func RunWGTool(tool string, args []string) (string, error) {
	if tool == "" {
		tool = "wg.exe"
	}
	resolved, err := resolveWGTool(tool)
	if err != nil {
		return "", err
	}
	cmd := exec.Command(resolved, args...)
	out, err := cmd.CombinedOutput()
	text := string(out)
	if err != nil {
		msg := strings.TrimSpace(text)
		if msg != "" {
			return text, fmt.Errorf("wg %v 执行失败: %w: %s", args, err, msg)
		}
		return text, fmt.Errorf("wg %v 执行失败: %w", args, err)
	}
	return text, nil
}

func listWGToolInterfaces(tool string) ([]string, error) {
	out, err := RunWGTool(tool, []string{"show", "interfaces"})
	if err != nil {
		return nil, err
	}
	return strings.Fields(out), nil
}

func (m *WgBinManager) listWGToolInterfaces() ([]string, error) {
	tool, err := resolveWGTool(m.wgTool)
	if err != nil {
		return nil, err
	}
	out, err := m.runCommand(tool, "show", "interfaces")
	if err != nil {
		return nil, formatCommandError("wg show interfaces 失败", err, out)
	}
	return strings.Fields(string(out)), nil
}

func formatWGSetConf(cfg *wgconfig.InterfaceConfig) string {
	var b strings.Builder
	b.WriteString("[Interface]\n")
	b.WriteString("PrivateKey = ")
	b.WriteString(cfg.PrivateKey.String())
	b.WriteString("\n\n")
	if cfg.ListenPort != nil {
		b.WriteString("ListenPort = ")
		b.WriteString(fmt.Sprintf("%d", *cfg.ListenPort))
		b.WriteString("\n")
	}
	if cfg.FwMark != nil {
		b.WriteString("FwMark = ")
		b.WriteString(fmt.Sprintf("%d", *cfg.FwMark))
		b.WriteString("\n")
	}
	if cfg.ListenPort != nil || cfg.FwMark != nil {
		b.WriteString("\n")
	}
	for _, p := range cfg.Peers {
		b.WriteString("[Peer]\n")
		b.WriteString("PublicKey = ")
		b.WriteString(p.PublicKey.String())
		b.WriteString("\n")
		if p.PresharedKey != nil {
			b.WriteString("PresharedKey = ")
			b.WriteString(p.PresharedKey.String())
			b.WriteString("\n")
		}
		if p.Endpoint != nil {
			b.WriteString("Endpoint = ")
			b.WriteString(formatEndpoint(p.Endpoint))
			b.WriteString("\n")
		}
		if len(p.AllowedIPs) > 0 {
			b.WriteString("AllowedIPs = ")
			for i, allowed := range p.AllowedIPs {
				if i > 0 {
					b.WriteString(", ")
				}
				b.WriteString(allowed.String())
			}
			b.WriteString("\n")
		}
		if p.Keepalive > 0 {
			b.WriteString("PersistentKeepalive = ")
			b.WriteString(fmt.Sprintf("%d", int(p.Keepalive.Seconds())))
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	return b.String()
}

func formatOfficialTunnelConfig(cfg *wgconfig.InterfaceConfig) string {
	var b strings.Builder
	b.WriteString("[Interface]\n")
	b.WriteString("PrivateKey = ")
	b.WriteString(cfg.PrivateKey.String())
	b.WriteString("\n")
	return b.String()
}

func formatEndpoint(endpoint *net.UDPAddr) string {
	if endpoint == nil {
		return ""
	}
	if endpoint.Zone != "" && endpoint.IP.Equal(net.IPv4zero) {
		return net.JoinHostPort(endpoint.Zone, fmt.Sprintf("%d", endpoint.Port))
	}
	return endpoint.String()
}

func setConfigWithRetry(uapi *UAPIClient, cfg *wgtypes.Config, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		err := uapi.SetConfig(cfg)
		if err == nil {
			return nil
		}
		lastErr = err
		if time.Now().After(deadline) {
			return lastErr
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (m *WgBinManager) connectUAPI(iface string, timeout time.Duration) (*UAPIClient, error) {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		uapi, err := m.newUAPI(iface)
		if err == nil {
			return uapi, nil
		}
		lastErr = err
		if time.Now().After(deadline) {
			return nil, lastErr
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (m *WgBinManager) configureNetwork(cfg *wgconfig.InterfaceConfig) ([]string, error) {
	if m.netcfg == nil || cfg == nil {
		return nil, nil
	}

	for _, addr := range cfg.Address {
		ip := addr.IP
		if ip4 := ip.To4(); ip4 != nil {
			mask := net.IP(addr.Mask).String()
			if err := m.netcfg.SetIPAddress(cfg.Name, ip4.String(), mask); err != nil {
				return nil, err
			}
		}
	}

	if cfg.MTU > 0 {
		if err := m.netcfg.SetMTU(cfg.Name, cfg.MTU); err != nil {
			return nil, err
		}
	}

	if len(cfg.DNS) > 0 {
		var dns4 []net.IP
		for _, ip := range cfg.DNS {
			if ip4 := ip.To4(); ip4 != nil {
				dns4 = append(dns4, ip4)
			}
		}
		if len(dns4) > 0 {
			if err := m.netcfg.SetDNS(cfg.Name, dns4); err != nil {
				return nil, err
			}
		}
	}

	if cfg.Table != nil && *cfg.Table == 0 {
		return nil, nil
	}
	var routes []string
	for _, peer := range cfg.Peers {
		for _, allowed := range peer.AllowedIPs {
			if allowed.IP.To4() == nil {
				continue
			}
			dest := allowed.String()
			if err := m.netcfg.AddRoute(dest, cfg.Name, 0); err != nil {
				return nil, err
			}
			routes = append(routes, dest)
		}
	}
	return routes, nil
}

// StopInterface 停止指定接口。
func (m *WgBinManager) StopInterface(name string) error {
	m.mu.RLock()
	inst, ok := m.instances[name]
	officialBin, official := m.official[name]
	h := m.hooks[name]
	m.mu.RUnlock()
	if official {
		if err := ExecuteHook(h.preDown, name); err != nil {
			return err
		}
		for _, route := range h.routes {
			if m.netcfg != nil {
				_ = m.netcfg.DeleteRoute(route, name)
			}
		}
		if err := m.stopOfficialTunnel(name, officialBin); err != nil {
			return err
		}
		if err := ExecuteHook(h.postDown, name); err != nil {
			return err
		}
		m.cleanupInstance(name)
		return nil
	}
	if !ok {
		return m.stopDiscoveredInterface(name)
	}
	if m.profileFor(name) == nil {
		m.loadCurrentNetworkProfile(name)
	}

	if err := ExecuteHook(h.preDown, name); err != nil {
		return err
	}
	for _, route := range h.routes {
		if m.netcfg != nil {
			_ = m.netcfg.DeleteRoute(route, name)
		}
	}
	if err := inst.Stop(5 * time.Second); err != nil {
		return err
	}
	profileErr := m.cleanupNetworkProfile(name)
	hookErr := ExecuteHook(h.postDown, name)
	m.cleanupInstance(name)
	if profileErr != nil {
		profileErr = fmt.Errorf("接口已停止，但清理 Windows Network Profile 失败: %w", profileErr)
	}
	return errors.Join(profileErr, hookErr)
}

func (m *WgBinManager) stopDiscoveredInterface(name string) error {
	if !m.shouldDiscoverExisting() || !m.wgToolInterfaceExists(name) {
		return fmt.Errorf("interface %s not found", name)
	}
	m.loadCurrentNetworkProfile(name)

	h := ifaceHooks{}
	if m.configDir != "" {
		if cfg, err := wgconfig.ParseInterfaceConfig(filepath.Join(m.configDir, name+".conf")); err == nil {
			cfg.Name = name
			h.preDown = append([]string(nil), cfg.PreDown...)
			h.postDown = append([]string(nil), cfg.PostDown...)
			for _, peer := range cfg.Peers {
				for _, allowed := range peer.AllowedIPs {
					if allowed.IP.To4() != nil {
						h.routes = append(h.routes, allowed.String())
					}
				}
			}
			if cfg.Table != nil && *cfg.Table == 0 {
				h.routes = nil
			}
		}
	}

	if err := ExecuteHook(h.preDown, name); err != nil {
		return err
	}
	for _, route := range h.routes {
		if m.netcfg != nil {
			_ = m.netcfg.DeleteRoute(route, name)
		}
	}
	if bin := m.officialBinForConfiguredInterface(name); bin != "" {
		if err := m.stopOfficialTunnel(name, bin); err != nil {
			return err
		}
	} else if err := stopInterfaceProcessByName(name); err != nil {
		return err
	}
	profileErr := m.cleanupNetworkProfile(name)
	hookErr := ExecuteHook(h.postDown, name)
	if profileErr != nil {
		profileErr = fmt.Errorf("接口已停止，但清理 Windows Network Profile 失败: %w", profileErr)
	}
	return errors.Join(profileErr, hookErr)
}

func (m *WgBinManager) stopOfficialTunnel(name, bin string) error {
	resolvedBin, err := resolveExecutable(bin)
	if err != nil {
		return err
	}
	out, err := m.runCommand(resolvedBin, "/uninstalltunnelservice", name)
	if err != nil {
		return formatCommandError("wireguard.exe /uninstalltunnelservice 失败", err, out)
	}
	m.mu.RLock()
	path := m.officialCfg[name]
	m.mu.RUnlock()
	if path != "" {
		_ = os.Remove(path)
	}
	return nil
}

func (m *WgBinManager) officialBinForConfiguredInterface(name string) string {
	if m.configDir != "" {
		cfg, err := wgconfig.ParseInterfaceConfig(filepath.Join(m.configDir, name+".conf"))
		if err == nil && cfg.WgBin != "" {
			return ""
		}
	}
	if bin, err := m.resolveOfficialBin(); err == nil {
		return bin
	}
	return ""
}

func (m *WgBinManager) wgToolInterfaceExists(name string) bool {
	ifaces, err := m.listWGToolInterfaces()
	if err != nil {
		return false
	}
	for _, iface := range ifaces {
		if iface == name {
			return true
		}
	}
	return false
}

func (m *WgBinManager) waitOfficialTunnelRunning(name string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var lastState string
	for {
		if m.officialTunnelRunning(name) {
			return nil
		}
		if state, err := m.officialTunnelServiceState(name); err == nil && state != "" {
			lastState = state
		}
		if time.Now().After(deadline) {
			if lastState != "" {
				return fmt.Errorf("官方 WireGuard tunnel %s 在超时前没有进入运行状态；service state=%s", name, lastState)
			}
			return fmt.Errorf("官方 WireGuard tunnel %s 在超时前没有进入运行状态", name)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (m *WgBinManager) officialTunnelRunning(name string) bool {
	if m.wgToolInterfaceExists(name) {
		return true
	}
	state, err := m.officialTunnelServiceState(name)
	return err == nil && state == "RUNNING"
}

func (m *WgBinManager) officialTunnelServiceState(name string) (string, error) {
	if runtime.GOOS != "windows" {
		return "", nil
	}
	out, err := m.runCommand("sc.exe", "query", officialTunnelServiceName(name))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "STATE") {
			fields := strings.Fields(line)
			if len(fields) > 0 {
				return strings.ToUpper(fields[len(fields)-1]), nil
			}
		}
	}
	return "", nil
}

func officialTunnelServiceName(name string) string {
	return "WireGuardTunnel$" + name
}

func stopInterfaceProcessByName(name string) error {
	if runtime.GOOS != "windows" {
		return fmt.Errorf("stopping discovered interface %s is only supported on Windows", name)
	}
	script := `$iface=$env:WG_QUICK_WIN_IFACE;` +
		`$procs=Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -and $_.CommandLine.Contains($iface) -and ($_.Name -ieq 'wireguard-mix.exe' -or $_.Name -ieq 'wireguard.exe') };` +
		`if (-not $procs) { exit 2 };` +
		`$procs | ForEach-Object { Stop-Process -Id $_.ProcessId -Force }`
	cmd := exec.Command("powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", script)
	cmd.Env = append(os.Environ(), "WG_QUICK_WIN_IFACE="+name)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("停止已发现接口 %s 失败: %w: %s", name, err, msg)
		}
		return fmt.Errorf("停止已发现接口 %s 失败: %w", name, err)
	}
	return nil
}

func (m *WgBinManager) cleanupInstance(name string) {
	m.mu.Lock()
	delete(m.instances, name)
	delete(m.official, name)
	delete(m.officialCfg, name)
	delete(m.hooks, name)
	delete(m.profiles, name)
	m.mu.Unlock()
}

func (m *WgBinManager) captureNetworkProfile(name string, progress func(format string, args ...any)) {
	if m.profilesAPI == nil {
		return
	}
	if m.profileFor(name) != nil {
		return
	}
	identity, err := m.profilesAPI.Capture(name, 5*time.Second)
	if identity != nil {
		m.mu.Lock()
		m.profiles[name] = identity
		m.mu.Unlock()
	}
	if err != nil {
		reportProgress(progress, "未能记录 Windows Network Profile interface=%s error=%v", name, err)
		return
	}
	reportProgress(progress, "已记录 Windows Network Profile interface=%s adapter_guid=%s profile_guid=%s", name, identity.AdapterGUID, identity.ProfileGUID)
}

// ReconcileNetworkProfiles removes marked userspace profiles whose adapters no longer exist.
func (m *WgBinManager) ReconcileNetworkProfiles() (NetworkProfileReconcileResult, error) {
	if m == nil || m.profilesAPI == nil {
		return NetworkProfileReconcileResult{}, nil
	}
	reconciler, ok := m.profilesAPI.(networkProfileReconciler)
	if !ok {
		return NetworkProfileReconcileResult{}, nil
	}
	m.profileMu.Lock()
	defer m.profileMu.Unlock()
	return reconciler.Reconcile(500 * time.Millisecond)
}

func (m *WgBinManager) loadCurrentNetworkProfile(name string) {
	if m.profilesAPI == nil {
		return
	}
	identity, err := m.profilesAPI.LoadCurrent(name)
	if err != nil {
		return
	}
	m.mu.Lock()
	m.profiles[name] = identity
	m.mu.Unlock()
}

func (m *WgBinManager) profileFor(name string) *networkProfileIdentity {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.profiles[name]
}

func (m *WgBinManager) cleanupNetworkProfile(name string) error {
	if m.profilesAPI == nil {
		return nil
	}
	m.profileMu.Lock()
	defer m.profileMu.Unlock()
	identity := m.profileFor(name)
	if identity == nil {
		loaded, err := m.profilesAPI.LoadCurrent(name)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		identity = loaded
	}
	if err := m.profilesAPI.Cleanup(identity, 5*time.Second); err != nil {
		if errors.Is(err, errNetworkProfileCleanupDeferred) {
			m.forgetNetworkProfile(name, identity)
			return nil
		}
		return err
	}
	m.forgetNetworkProfile(name, identity)
	return nil
}

func (m *WgBinManager) forgetNetworkProfile(name string, identity *networkProfileIdentity) {
	m.mu.Lock()
	if current := m.profiles[name]; current == identity || (current != nil && strings.EqualFold(current.AdapterGUID, identity.AdapterGUID)) {
		delete(m.profiles, name)
	}
	m.mu.Unlock()
}

// GetStatus 获取接口状态。
func (m *WgBinManager) GetStatus(name string) (*Status, error) {
	m.mu.RLock()
	inst, ok := m.instances[name]
	m.mu.RUnlock()
	if ok {
		return &Status{
			Name:    name,
			Running: inst.IsRunning(),
			WgBin:   inst.BinPath,
		}, nil
	}
	m.mu.RLock()
	officialBin, official := m.official[name]
	m.mu.RUnlock()
	if official {
		return &Status{Name: name, Running: m.officialTunnelRunning(name), WgBin: officialBin}, nil
	}

	if m.shouldDiscoverExisting() {
		ifaces, err := m.listWGToolInterfaces()
		if err == nil {
			for _, iface := range ifaces {
				if iface == name {
					wgBin := m.officialBin
					if cfg, cfgErr := wgconfig.ParseInterfaceConfig(filepath.Join(m.configDir, name+".conf")); cfgErr == nil && strings.TrimSpace(cfg.WgBin) != "" {
						wgBin = cfg.WgBin
						m.captureNetworkProfile(name, nil)
					}
					return &Status{Name: name, Running: true, WgBin: wgBin}, nil
				}
			}
		}
	}
	return nil, fmt.Errorf("interface %s not found", name)
}

// UpdatePeerEndpoint 更新运行中接口的单个 Peer endpoint。
func (m *WgBinManager) UpdatePeerEndpoint(iface string, peer wgtypes.Key, endpoint *net.UDPAddr) error {
	if iface == "" {
		return errors.New("interface name is required")
	}
	if endpoint == nil {
		return errors.New("endpoint is required")
	}

	if !m.interfaceKnown(iface) {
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

// GetPeerEndpoint returns the current runtime endpoint for a peer.
func (m *WgBinManager) GetPeerEndpoint(iface string, peer wgtypes.Key) (*net.UDPAddr, error) {
	if iface == "" {
		return nil, errors.New("interface name is required")
	}

	if !m.interfaceKnown(iface) {
		return nil, fmt.Errorf("interface %s not found", iface)
	}

	uapi, err := m.newUAPI(iface)
	if err != nil {
		return nil, err
	}
	defer uapi.Close()

	dev, err := uapi.GetDevice()
	if err != nil {
		return nil, err
	}
	for _, p := range dev.Peers {
		if p.PublicKey == peer {
			if p.Endpoint == nil {
				return nil, fmt.Errorf("peer %s has no endpoint", peer.String())
			}
			endpoint := *p.Endpoint
			return &endpoint, nil
		}
	}
	return nil, fmt.Errorf("peer %s not found on interface %s", peer.String(), iface)
}

func (m *WgBinManager) interfaceKnown(iface string) bool {
	m.mu.RLock()
	_, ok := m.instances[iface]
	_, official := m.official[iface]
	m.mu.RUnlock()
	if ok || official {
		return true
	}
	if !m.shouldDiscoverExisting() {
		return false
	}
	return m.wgToolInterfaceExists(iface)
}

// ListInterfaces 列出当前实例名。
func (m *WgBinManager) ListInterfaces() []string {
	m.mu.RLock()
	outSet := make(map[string]bool, len(m.instances))
	for name := range m.instances {
		outSet[name] = true
	}
	for name := range m.official {
		outSet[name] = true
	}
	m.mu.RUnlock()

	if m.shouldDiscoverExisting() {
		ifaces, err := m.listWGToolInterfaces()
		if err == nil {
			for _, name := range ifaces {
				outSet[name] = true
			}
		}
	}

	out := make([]string, 0, len(outSet))
	for name := range outSet {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func formatCommandError(prefix string, err error, out []byte) error {
	msg := strings.TrimSpace(string(out))
	if msg != "" {
		return fmt.Errorf("%s: %w: %s", prefix, err, msg)
	}
	return fmt.Errorf("%s: %w", prefix, err)
}

func (m *WgBinManager) shouldDiscoverExisting() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.discoverWG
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
	if cfg.ListenPort != nil {
		out.ListenPort = cfg.ListenPort
	}
	if cfg.FwMark != nil {
		out.FirewallMark = cfg.FwMark
	}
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
