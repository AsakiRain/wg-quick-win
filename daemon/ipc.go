package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strings"

	"github.com/AsakiRain/logger-go"
	"github.com/wg-quick-win/wg-quick-win/internal/buildinfo"
	"github.com/wg-quick-win/wg-quick-win/ipc"
	"github.com/wg-quick-win/wg-quick-win/resolver"
	"github.com/wg-quick-win/wg-quick-win/wgconfig"
	"github.com/wg-quick-win/wg-quick-win/wireguard"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

type interfaceManager interface {
	StartInterface(cfg *wgconfig.InterfaceConfig) error
	StopInterface(name string) error
	GetStatus(name string) (*wireguard.Status, error)
	ListInterfaces() []string
	UpdatePeerEndpoint(iface string, peer wgtypes.Key, endpoint *net.UDPAddr) error
}

type progressInterfaceManager interface {
	StartInterfaceWithProgress(cfg *wgconfig.InterfaceConfig, progress func(format string, args ...any)) error
}

type preflightInterfaceManager interface {
	PreflightInterface(cfg *wgconfig.InterfaceConfig) error
}

// IPCHandler routes IPC requests to daemon runtime dependencies.
type IPCHandler struct {
	cfg      *wgconfig.GlobalConfig
	resolver resolver.Resolver
	manager  interfaceManager
	locks    interfaceOperationLocker
	intents  *AutoStartIntents
	logger   *logger.Logger
	logFlush bool
}

// NewIPCHandler creates a runtime-backed IPC handler.
func NewIPCHandler(rt *Runtime) (*IPCHandler, error) {
	if rt == nil {
		return nil, errors.New("runtime is nil")
	}
	if rt.Config == nil {
		return nil, errors.New("runtime config is nil")
	}
	if rt.WgManager == nil {
		return nil, errors.New("wireguard manager is nil")
	}
	if rt.AutoStartIntents == nil {
		rt.AutoStartIntents = NewAutoStartIntents()
	}
	return &IPCHandler{cfg: rt.Config, resolver: rt.Resolver, manager: rt.WgManager, locks: rt.InterfaceLocks, intents: rt.AutoStartIntents, logger: rt.Logger, logFlush: rt.LogFlush}, nil
}

// Handle dispatches one IPC request.
func (h *IPCHandler) Handle(ctx context.Context, req *ipc.Request) (any, error) {
	if h == nil {
		return nil, errors.New("ipc handler is nil")
	}
	if req == nil {
		return nil, errors.New("request is nil")
	}
	h.progress(ctx, "ipc %s", describeIPCRequest(req))

	switch req.Type {
	case ipc.RequestUp:
		return h.handleUp(ctx, req.Interface)
	case ipc.RequestDown:
		return nil, h.handleDown(ctx, req.Interface)
	case ipc.RequestStatus:
		return h.handleStatus(req.Interface)
	case ipc.RequestSync:
		return h.handleSync(ctx, req.Interface)
	case ipc.RequestDDNSForceUpdate:
		return h.handleDDNSForceUpdate(ctx, req.Interface)
	case ipc.RequestList:
		return h.handleList()
	case ipc.RequestWG:
		return h.handleWG(ctx, req.Options)
	case ipc.RequestVersion:
		return buildinfo.Current(), nil
	default:
		return nil, fmt.Errorf("unsupported request type: %d", req.Type)
	}
}

type listItem struct {
	Name              string `json:"name"`
	Running           bool   `json:"running"`
	HasDomainEndpoint bool   `json:"has_domain_endpoint"`
	WgBin             string `json:"wgbin,omitempty"`
}

type wgOptions struct {
	Args []string `json:"args"`
}

func (h *IPCHandler) handleList() (any, error) {
	configs, err := wgconfig.ScanInterfaceConfigs(h.cfg.StartOnBoot.ConfigDir)
	if err != nil {
		return nil, err
	}
	items := make([]listItem, 0, len(configs))
	for name, cfg := range configs {
		status, err := h.manager.GetStatus(name)
		running := err == nil && status != nil && status.Running
		items = append(items, listItem{
			Name:              name,
			Running:           running,
			HasDomainEndpoint: cfg.HasDomainEndpoint(),
			WgBin:             cfg.WgBin,
		})
	}
	return map[string]any{"interfaces": items}, nil
}

func (h *IPCHandler) handleWG(ctx context.Context, raw json.RawMessage) (any, error) {
	var opts wgOptions
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &opts); err != nil {
			return nil, err
		}
	}
	tool := "wg.exe"
	if h.cfg != nil && h.cfg.WireGuard.WGTool != "" {
		tool = h.cfg.WireGuard.WGTool
	}
	h.progress(ctx, "wg: 调用 wg.exe tool=%s args=%s", tool, emptyPlaceholder(strings.Join(opts.Args, " ")))
	out, err := wireguard.RunWGTool(tool, opts.Args)
	if err != nil {
		h.progress(ctx, "wg: 调用失败 args=%s error=%v", emptyPlaceholder(strings.Join(opts.Args, " ")), err)
		return map[string]string{"output": out}, err
	}
	h.progress(ctx, "wg: 调用完成 args=%s", emptyPlaceholder(strings.Join(opts.Args, " ")))
	return map[string]string{"output": out}, nil
}

func (h *IPCHandler) handleUp(ctx context.Context, iface string) (any, error) {
	return h.withInterfaceLockResult(iface, func() (any, error) {
		return h.handleUpLocked(ctx, iface)
	})
}

func (h *IPCHandler) handleUpLocked(ctx context.Context, iface string) (any, error) {
	// An explicit up supersedes a previous manual down, even when this attempt
	// later fails and the monitor has to retry it.
	h.intents.Allow(iface)
	h.progress(ctx, "up: 读取接口配置 interface=%s", iface)
	cfg, err := h.loadInterface(iface)
	if err != nil {
		h.progress(ctx, "up: 读取接口配置失败 interface=%s error=%v", iface, err)
		return nil, err
	}
	wgbin := cfg.WgBin
	if wgbin == "" && h.cfg != nil {
		wgbin = h.cfg.WireGuard.OfficialBin
	}
	h.progress(ctx, "up: 检查启动依赖 interface=%s wgbin=%s", cfg.Name, emptyPlaceholder(wgbin))
	if err := h.preflightInterface(cfg); err != nil {
		h.progress(ctx, "up: 启动依赖检查失败 interface=%s error=%v", cfg.Name, err)
		return nil, err
	}
	h.progress(ctx, "up: 解析 peer endpoint interface=%s", cfg.Name)
	startCfg, err := resolveInterfaceEndpointsWithReporter(ctx, cfg, h.resolver, func(format string, args ...any) {
		h.progress(ctx, "up: "+format, args...)
	})
	if err != nil {
		h.progress(ctx, "up: 解析 endpoint 失败 interface=%s error=%v", cfg.Name, err)
		return nil, err
	}
	h.progress(ctx, "up: 交给 WireGuard 管理器 interface=%s wgbin=%s", cfg.Name, emptyPlaceholder(wgbin))
	if err := h.startInterface(ctx, "up", startCfg); err != nil {
		h.progress(ctx, "up: 启动失败 interface=%s error=%v", cfg.Name, err)
		return nil, err
	}
	h.progress(ctx, "up: 接口已启动 interface=%s", cfg.Name)
	return h.statusFor(cfg.Name)
}

func (h *IPCHandler) handleDown(ctx context.Context, iface string) error {
	if iface == "" {
		return errors.New("interface is required")
	}
	return h.withInterfaceLock(iface, func() error {
		h.progress(ctx, "down: 停止接口 interface=%s", iface)
		if err := h.manager.StopInterface(iface); err != nil {
			h.progress(ctx, "down: 停止失败 interface=%s error=%v", iface, err)
			return err
		}
		h.intents.Suppress(iface)
		h.progress(ctx, "down: 接口已停止 interface=%s", iface)
		return nil
	})
}

func (h *IPCHandler) handleStatus(iface string) (any, error) {
	if iface != "" {
		return h.statusFor(iface)
	}

	names := h.manager.ListInterfaces()
	statuses := make([]wireguard.Status, 0, len(names))
	for _, name := range names {
		status, err := h.manager.GetStatus(name)
		if err != nil {
			return nil, err
		}
		statuses = append(statuses, *status)
	}
	return map[string]any{"interfaces": statuses}, nil
}

func (h *IPCHandler) handleSync(ctx context.Context, iface string) (any, error) {
	return h.withInterfaceLockResult(iface, func() (any, error) {
		return h.handleSyncLocked(ctx, iface)
	})
}

func (h *IPCHandler) handleSyncLocked(ctx context.Context, iface string) (any, error) {
	// sync is also an explicit request to run this interface.
	h.intents.Allow(iface)
	h.progress(ctx, "sync: 读取接口配置 interface=%s", iface)
	cfg, err := h.loadInterface(iface)
	if err != nil {
		h.progress(ctx, "sync: 读取接口配置失败 interface=%s error=%v", iface, err)
		return nil, err
	}

	h.progress(ctx, "sync: 检查启动依赖 interface=%s", cfg.Name)
	if err := h.preflightInterface(cfg); err != nil {
		h.progress(ctx, "sync: 启动依赖检查失败 interface=%s error=%v", cfg.Name, err)
		return nil, err
	}

	if _, err := h.manager.GetStatus(cfg.Name); err == nil {
		h.progress(ctx, "sync: 停止现有接口 interface=%s", cfg.Name)
		if err := h.manager.StopInterface(cfg.Name); err != nil {
			h.progress(ctx, "sync: 停止失败 interface=%s error=%v", cfg.Name, err)
			return nil, err
		}
	}
	h.progress(ctx, "sync: 解析 peer endpoint interface=%s", cfg.Name)
	startCfg, err := resolveInterfaceEndpointsWithReporter(ctx, cfg, h.resolver, func(format string, args ...any) {
		h.progress(ctx, "sync: "+format, args...)
	})
	if err != nil {
		h.progress(ctx, "sync: 解析 endpoint 失败 interface=%s error=%v", cfg.Name, err)
		return nil, err
	}
	h.progress(ctx, "sync: 交给 WireGuard 管理器 interface=%s", cfg.Name)
	if err := h.startInterface(ctx, "sync", startCfg); err != nil {
		h.progress(ctx, "sync: 启动失败 interface=%s error=%v", cfg.Name, err)
		return nil, err
	}
	h.progress(ctx, "sync: 接口已重载 interface=%s", cfg.Name)
	return h.statusFor(cfg.Name)
}

func (h *IPCHandler) handleDDNSForceUpdate(ctx context.Context, iface string) (any, error) {
	if h.resolver == nil {
		return nil, errors.New("resolver is nil")
	}

	monitor, err := NewDDNSMonitor(&h.cfg.DDNS, h.resolver, h.manager)
	if err != nil {
		return nil, err
	}
	monitor.SetInterfaceLocker(h.locks)

	if iface != "" {
		h.progress(ctx, "ddns-update: 检查接口 interface=%s", iface)
		cfg, err := h.loadInterface(iface)
		if err != nil {
			h.progress(ctx, "ddns-update: 读取接口配置失败 interface=%s error=%v", iface, err)
			return nil, err
		}
		if err := monitor.AddInterface(cfg); err != nil {
			return nil, err
		}
		results, err := monitor.CheckOnceWithResults(ctx)
		h.progress(ctx, "ddns-update: 检查完成 interface=%s results=%d", iface, len(results))
		return map[string]string{"output": formatDDNSResults(results)}, ignoreResultErrors(results, err)
	}

	h.progress(ctx, "ddns-update: 检查所有已配置接口")
	ifaces, err := wgconfig.ScanInterfaceConfigs(h.cfg.StartOnBoot.ConfigDir)
	if err != nil {
		h.progress(ctx, "ddns-update: 扫描接口配置失败 error=%v", err)
		return nil, err
	}
	for name, cfg := range ifaces {
		cfg.Name = name
		if err := monitor.AddInterface(cfg); err != nil {
			return nil, err
		}
	}
	results, err := monitor.CheckOnceWithResults(ctx)
	h.progress(ctx, "ddns-update: 全部检查完成 results=%d", len(results))
	return map[string]string{"output": formatDDNSResults(results)}, ignoreResultErrors(results, err)
}

func (h *IPCHandler) withInterfaceLock(name string, fn func() error) error {
	if h == nil || h.locks == nil || name == "" {
		return fn()
	}
	return h.locks.WithInterfaceLock(name, fn)
}

func (h *IPCHandler) withInterfaceLockResult(name string, fn func() (any, error)) (any, error) {
	var out any
	err := h.withInterfaceLock(name, func() error {
		var innerErr error
		out, innerErr = fn()
		return innerErr
	})
	return out, err
}

func ignoreResultErrors(results []DDNSCheckResult, err error) error {
	if len(results) > 0 {
		return nil
	}
	return err
}

func formatDDNSResults(results []DDNSCheckResult) string {
	if len(results) == 0 {
		return "No domain endpoints found.\n"
	}

	var b strings.Builder
	for _, result := range results {
		endpoint := net.JoinHostPort(result.Host, fmt.Sprintf("%d", result.Port))
		ip := "-"
		if result.ResolvedIP != nil {
			ip = result.ResolvedIP.String()
		}
		previousIP := "-"
		if result.PreviousIP != nil {
			previousIP = result.PreviousIP.String()
		}
		status := "unchanged"
		if result.Updated {
			status = "updated"
		}
		if result.Skipped != "" {
			status = "skipped: " + result.Skipped
		}
		if result.Error != "" {
			status = "error: " + result.Error
		}
		fmt.Fprintf(&b, "%s  endpoint=%s  previous_ip=%s  resolved_ip=%s  status=%s\n", result.Interface, endpoint, previousIP, ip, status)
	}
	return b.String()
}

func (h *IPCHandler) logf(format string, args ...any) {
	if h != nil && h.logger != nil {
		h.logger.Infof(format, args...)
		syncLogger(h.logger, h.logFlush)
	}
}

func (h *IPCHandler) progress(ctx context.Context, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	h.logf("%s", msg)
	ipc.EmitLog(ctx, "info", msg)
}

func (h *IPCHandler) startInterface(ctx context.Context, op string, cfg *wgconfig.InterfaceConfig) error {
	if starter, ok := h.manager.(progressInterfaceManager); ok {
		return starter.StartInterfaceWithProgress(cfg, func(format string, args ...any) {
			msg := fmt.Sprintf(format, args...)
			h.progress(ctx, "%s: %s", op, msg)
		})
	}
	return h.manager.StartInterface(cfg)
}

func (h *IPCHandler) preflightInterface(cfg *wgconfig.InterfaceConfig) error {
	if preflight, ok := h.manager.(preflightInterfaceManager); ok {
		return preflight.PreflightInterface(cfg)
	}
	return nil
}

func describeIPCRequest(req *ipc.Request) string {
	if req == nil {
		return "unknown"
	}
	switch req.Type {
	case ipc.RequestUp:
		return fmt.Sprintf("up interface=%s", emptyPlaceholder(req.Interface))
	case ipc.RequestDown:
		return fmt.Sprintf("down interface=%s", emptyPlaceholder(req.Interface))
	case ipc.RequestStatus:
		if req.Interface == "" {
			return "status all"
		}
		return fmt.Sprintf("status interface=%s", req.Interface)
	case ipc.RequestSync:
		return fmt.Sprintf("sync interface=%s", emptyPlaceholder(req.Interface))
	case ipc.RequestDDNSForceUpdate:
		if req.Interface == "" {
			return "ddns-update all"
		}
		return fmt.Sprintf("ddns-update interface=%s", req.Interface)
	case ipc.RequestList:
		return "list configured-interfaces"
	case ipc.RequestWG:
		var opts wgOptions
		if len(req.Options) > 0 && json.Unmarshal(req.Options, &opts) == nil {
			return fmt.Sprintf("wg args=%s", emptyPlaceholder(strings.Join(opts.Args, " ")))
		}
		return "wg args=<invalid>"
	case ipc.RequestVersion:
		return "version"
	default:
		return fmt.Sprintf("unknown type=%d interface=%s options_bytes=%d", req.Type, emptyPlaceholder(req.Interface), len(req.Options))
	}
}

func emptyPlaceholder(value string) string {
	if value == "" {
		return "<none>"
	}
	return value
}

func (h *IPCHandler) loadInterface(iface string) (*wgconfig.InterfaceConfig, error) {
	if iface == "" {
		return nil, errors.New("interface is required")
	}
	cfgPath := filepath.Join(h.cfg.StartOnBoot.ConfigDir, iface+".conf")
	cfg, err := wgconfig.ParseInterfaceConfig(cfgPath)
	if err != nil {
		return nil, err
	}
	cfg.Name = iface
	return cfg, nil
}

func (h *IPCHandler) statusFor(iface string) (any, error) {
	status, err := h.manager.GetStatus(iface)
	if err != nil {
		return nil, err
	}
	return status, nil
}
