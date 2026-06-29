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

// IPCHandler routes IPC requests to daemon runtime dependencies.
type IPCHandler struct {
	cfg      *wgconfig.GlobalConfig
	resolver resolver.Resolver
	manager  interfaceManager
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
	return &IPCHandler{cfg: rt.Config, resolver: rt.Resolver, manager: rt.WgManager, logger: rt.Logger, logFlush: rt.LogFlush}, nil
}

// Handle dispatches one IPC request.
func (h *IPCHandler) Handle(ctx context.Context, req *ipc.Request) (any, error) {
	if h == nil {
		return nil, errors.New("ipc handler is nil")
	}
	if req == nil {
		return nil, errors.New("request is nil")
	}
	h.logf("ipc request type=%d iface=%s", req.Type, req.Interface)

	switch req.Type {
	case ipc.RequestUp:
		return h.handleUp(ctx, req.Interface)
	case ipc.RequestDown:
		return nil, h.handleDown(req.Interface)
	case ipc.RequestStatus:
		return h.handleStatus(req.Interface)
	case ipc.RequestSync:
		return h.handleSync(ctx, req.Interface)
	case ipc.RequestDDNSForceUpdate:
		return h.handleDDNSForceUpdate(ctx, req.Interface)
	case ipc.RequestList:
		return h.handleList()
	case ipc.RequestWG:
		return h.handleWG(req.Options)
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

func (h *IPCHandler) handleWG(raw json.RawMessage) (any, error) {
	var opts wgOptions
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &opts); err != nil {
			return nil, err
		}
	}
	out, err := wireguard.RunWGTool("wg.exe", opts.Args)
	if err != nil {
		return map[string]string{"output": out}, err
	}
	return map[string]string{"output": out}, nil
}

func (h *IPCHandler) handleUp(ctx context.Context, iface string) (any, error) {
	cfg, err := h.loadInterface(iface)
	if err != nil {
		return nil, err
	}
	startCfg, err := resolveInterfaceEndpoints(ctx, cfg, h.resolver)
	if err != nil {
		return nil, err
	}
	if err := h.manager.StartInterface(startCfg); err != nil {
		return nil, err
	}
	h.logf("interface up: %s", cfg.Name)
	return h.statusFor(cfg.Name)
}

func (h *IPCHandler) handleDown(iface string) error {
	if iface == "" {
		return errors.New("interface is required")
	}
	if err := h.manager.StopInterface(iface); err != nil {
		return err
	}
	h.logf("interface down: %s", iface)
	return nil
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
	cfg, err := h.loadInterface(iface)
	if err != nil {
		return nil, err
	}

	if _, err := h.manager.GetStatus(cfg.Name); err == nil {
		if err := h.manager.StopInterface(cfg.Name); err != nil {
			return nil, err
		}
	}
	startCfg, err := resolveInterfaceEndpoints(ctx, cfg, h.resolver)
	if err != nil {
		return nil, err
	}
	if err := h.manager.StartInterface(startCfg); err != nil {
		return nil, err
	}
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

	if iface != "" {
		cfg, err := h.loadInterface(iface)
		if err != nil {
			return nil, err
		}
		if err := monitor.AddInterface(cfg); err != nil {
			return nil, err
		}
		results, err := monitor.CheckOnceWithResults(ctx)
		return map[string]string{"output": formatDDNSResults(results)}, ignoreResultErrors(results, err)
	}

	ifaces, err := wgconfig.ScanInterfaceConfigs(h.cfg.StartOnBoot.ConfigDir)
	if err != nil {
		return nil, err
	}
	for name, cfg := range ifaces {
		cfg.Name = name
		if err := monitor.AddInterface(cfg); err != nil {
			return nil, err
		}
	}
	results, err := monitor.CheckOnceWithResults(ctx)
	return map[string]string{"output": formatDDNSResults(results)}, ignoreResultErrors(results, err)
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
		fmt.Fprintf(&b, "%s  endpoint=%s  resolved_ip=%s  status=%s\n", result.Interface, endpoint, ip, status)
	}
	return b.String()
}

func (h *IPCHandler) logf(format string, args ...any) {
	if h != nil && h.logger != nil {
		h.logger.Infof(format, args...)
		syncLogger(h.logger, h.logFlush)
	}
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
