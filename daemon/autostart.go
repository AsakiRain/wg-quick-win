package daemon

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/wg-quick-win/wg-quick-win/resolver"
	"github.com/wg-quick-win/wg-quick-win/wgconfig"
)

// InterfaceStarter 抽象接口启动器，便于测试。
type InterfaceStarter interface {
	StartInterface(cfg *wgconfig.InterfaceConfig) error
}

type resolvingStarter struct {
	resolver resolver.Resolver
	starter  InterfaceStarter
}

func newResolvingStarter(res resolver.Resolver, starter InterfaceStarter) InterfaceStarter {
	if res == nil {
		return starter
	}
	return &resolvingStarter{resolver: res, starter: starter}
}

func (s *resolvingStarter) StartInterface(cfg *wgconfig.InterfaceConfig) error {
	resolved, err := resolveInterfaceEndpoints(context.Background(), cfg, s.resolver)
	if err != nil {
		return err
	}
	return s.starter.StartInterface(resolved)
}

// StartOnBoot 扫描配置目录并按规则启动接口。
func StartOnBoot(cfg *wgconfig.GlobalConfig, starter InterfaceStarter) error {
	if cfg == nil {
		return fmt.Errorf("global config is nil")
	}
	if starter == nil {
		return fmt.Errorf("starter is nil")
	}
	if !cfg.StartOnBoot.Enabled {
		return nil
	}

	ifaces, err := wgconfig.ScanInterfaceConfigs(cfg.StartOnBoot.ConfigDir)
	if err != nil {
		return err
	}

	for name, icfg := range ifaces {
		if !cfg.StartOnBoot.ShouldStartOnBoot(name) {
			continue
		}
		icfg.Name = name

		if err := startWithRetry(starter, icfg, 3, 200*time.Millisecond); err != nil {
			// 单接口失败不影响其他接口
			continue
		}
	}

	return nil
}

func startWithRetry(starter InterfaceStarter, cfg *wgconfig.InterfaceConfig, maxRetry int, interval time.Duration) error {
	if maxRetry <= 0 {
		maxRetry = 1
	}
	var lastErr error
	for i := 0; i < maxRetry; i++ {
		if err := starter.StartInterface(cfg); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if i < maxRetry-1 {
			time.Sleep(interval)
		}
	}
	return lastErr
}

func resolveInterfaceEndpoints(ctx context.Context, cfg *wgconfig.InterfaceConfig, res resolver.Resolver) (*wgconfig.InterfaceConfig, error) {
	if cfg == nil {
		return nil, fmt.Errorf("interface config is nil")
	}
	if res == nil || !cfg.HasDomainEndpoint() {
		return cfg, nil
	}

	out := cloneInterfaceConfig(cfg)
	for idx := range out.Peers {
		peer := &out.Peers[idx]
		if peer.Endpoint == nil || peer.Endpoint.Zone == "" || !peer.Endpoint.IP.Equal(net.IPv4zero) {
			continue
		}
		ips, err := res.Resolve(ctx, peer.Endpoint.Zone)
		if err != nil {
			return nil, fmt.Errorf("%s resolve %s failed: %w", out.Name, peer.Endpoint.Zone, err)
		}
		ip := firstUsableIP(ips)
		if ip == nil {
			return nil, fmt.Errorf("%s resolve %s returned no usable IP", out.Name, peer.Endpoint.Zone)
		}
		peer.Endpoint = &net.UDPAddr{IP: ip, Port: peer.Endpoint.Port}
	}
	return out, nil
}

func cloneInterfaceConfig(cfg *wgconfig.InterfaceConfig) *wgconfig.InterfaceConfig {
	if cfg == nil {
		return nil
	}
	out := *cfg
	out.Address = append([]net.IPNet(nil), cfg.Address...)
	out.DNS = append([]net.IP(nil), cfg.DNS...)
	out.PreUp = append([]string(nil), cfg.PreUp...)
	out.PostUp = append([]string(nil), cfg.PostUp...)
	out.PreDown = append([]string(nil), cfg.PreDown...)
	out.PostDown = append([]string(nil), cfg.PostDown...)
	if cfg.Table != nil {
		table := *cfg.Table
		out.Table = &table
	}
	out.Peers = make([]wgconfig.PeerConfig, len(cfg.Peers))
	for idx, peer := range cfg.Peers {
		out.Peers[idx] = peer
		if peer.PresharedKey != nil {
			key := *peer.PresharedKey
			out.Peers[idx].PresharedKey = &key
		}
		if peer.Endpoint != nil {
			endpoint := *peer.Endpoint
			out.Peers[idx].Endpoint = &endpoint
		}
		out.Peers[idx].AllowedIPs = append([]net.IPNet(nil), peer.AllowedIPs...)
	}
	return &out
}
