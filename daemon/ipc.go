package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"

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
	return &IPCHandler{cfg: rt.Config, resolver: rt.Resolver, manager: rt.WgManager}, nil
}

// Handle dispatches one IPC request.
func (h *IPCHandler) Handle(ctx context.Context, req *ipc.Request) (any, error) {
	if h == nil {
		return nil, errors.New("ipc handler is nil")
	}
	if req == nil {
		return nil, errors.New("request is nil")
	}

	switch req.Type {
	case ipc.RequestUp:
		return h.handleUp(req.Interface)
	case ipc.RequestDown:
		return nil, h.handleDown(req.Interface)
	case ipc.RequestStatus:
		return h.handleStatus(req.Interface)
	case ipc.RequestSync:
		return h.handleSync(req.Interface)
	case ipc.RequestDDNSForceUpdate:
		return nil, h.handleDDNSForceUpdate(ctx, req.Interface)
	default:
		return nil, fmt.Errorf("unsupported request type: %d", req.Type)
	}
}

func (h *IPCHandler) handleUp(iface string) (any, error) {
	cfg, err := h.loadInterface(iface)
	if err != nil {
		return nil, err
	}
	if err := h.manager.StartInterface(cfg); err != nil {
		return nil, err
	}
	return h.statusFor(cfg.Name)
}

func (h *IPCHandler) handleDown(iface string) error {
	if iface == "" {
		return errors.New("interface is required")
	}
	return h.manager.StopInterface(iface)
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

func (h *IPCHandler) handleSync(iface string) (any, error) {
	cfg, err := h.loadInterface(iface)
	if err != nil {
		return nil, err
	}

	if _, err := h.manager.GetStatus(cfg.Name); err == nil {
		if err := h.manager.StopInterface(cfg.Name); err != nil {
			return nil, err
		}
	}
	if err := h.manager.StartInterface(cfg); err != nil {
		return nil, err
	}
	return h.statusFor(cfg.Name)
}

func (h *IPCHandler) handleDDNSForceUpdate(ctx context.Context, iface string) error {
	if h.resolver == nil {
		return errors.New("resolver is nil")
	}

	monitor, err := NewDDNSMonitor(&h.cfg.DDNS, h.resolver, h.manager)
	if err != nil {
		return err
	}

	if iface != "" {
		cfg, err := h.loadInterface(iface)
		if err != nil {
			return err
		}
		if err := monitor.AddInterface(cfg); err != nil {
			return err
		}
		return monitor.CheckOnce(ctx)
	}

	ifaces, err := wgconfig.ScanInterfaceConfigs(h.cfg.StartOnBoot.ConfigDir)
	if err != nil {
		return err
	}
	for name, cfg := range ifaces {
		cfg.Name = name
		if err := monitor.AddInterface(cfg); err != nil {
			return err
		}
	}
	return monitor.CheckOnce(ctx)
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
