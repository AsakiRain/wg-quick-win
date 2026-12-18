package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/wg-quick-win/wg-quick-win/resolver"
	"github.com/wg-quick-win/wg-quick-win/wgconfig"
	"github.com/wg-quick-win/wg-quick-win/wireguard"
)

const defaultAutoStartMonitorInterval = 60 * time.Second

// InterfaceStarter 抽象接口启动器，便于测试。
type InterfaceStarter interface {
	StartInterface(cfg *wgconfig.InterfaceConfig) error
}

type progressInterfaceStarter interface {
	StartInterfaceWithProgress(cfg *wgconfig.InterfaceConfig, progress func(format string, args ...any)) error
}

type preflightInterfaceStarter interface {
	PreflightInterface(cfg *wgconfig.InterfaceConfig) error
}

type interfaceStatusChecker interface {
	GetStatus(name string) (*wireguard.Status, error)
}

type AutoStartReporter func(format string, args ...any)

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
	if preflight, ok := s.starter.(preflightInterfaceStarter); ok {
		if err := preflight.PreflightInterface(cfg); err != nil {
			return err
		}
	}
	resolved, err := resolveInterfaceEndpoints(context.Background(), cfg, s.resolver)
	if err != nil {
		return err
	}
	return s.starter.StartInterface(resolved)
}

func (s *resolvingStarter) StartInterfaceWithProgress(cfg *wgconfig.InterfaceConfig, progress func(format string, args ...any)) error {
	if preflight, ok := s.starter.(preflightInterfaceStarter); ok {
		if err := preflight.PreflightInterface(cfg); err != nil {
			return err
		}
	}
	resolved, err := resolveInterfaceEndpointsWithReporter(context.Background(), cfg, s.resolver, progress)
	if err != nil {
		return err
	}
	if starter, ok := s.starter.(progressInterfaceStarter); ok {
		return starter.StartInterfaceWithProgress(resolved, progress)
	}
	return s.starter.StartInterface(resolved)
}

func (s *resolvingStarter) GetStatus(name string) (*wireguard.Status, error) {
	checker, ok := s.starter.(interfaceStatusChecker)
	if !ok {
		return nil, fmt.Errorf("interface status checker is unavailable")
	}
	return checker.GetStatus(name)
}

// StartOnBoot 扫描配置目录并按规则启动接口。
func StartOnBoot(cfg *wgconfig.GlobalConfig, starter InterfaceStarter) error {
	return StartOnBootWithReporter(cfg, starter, nil)
}

func StartOnBootWithReporter(cfg *wgconfig.GlobalConfig, starter InterfaceStarter, reporter AutoStartReporter) error {
	if cfg == nil {
		return fmt.Errorf("global config is nil")
	}
	if starter == nil {
		return fmt.Errorf("starter is nil")
	}
	if !cfg.StartOnBoot.Enabled {
		reportAutoStart(reporter, "开机启动未启用")
		return nil
	}

	reportAutoStart(reporter, "开机启动开始 config_dir=%s only_ifaces=%q skip_ifaces=%q", cfg.StartOnBoot.ConfigDir, cfg.StartOnBoot.OnlyIfaces, cfg.StartOnBoot.SkipIfaces)
	if len(cfg.StartOnBoot.OnlyIfaces) == 0 {
		reportAutoStart(reporter, "开机启动警告：only_ifaces 为空，将启动配置目录下所有未被 skip_ifaces 排除的接口")
	}
	return reconcileStartOnBoot(cfg, starter, reporter, autoStartReconcileOptions{
		logScan:       true,
		logSkip:       true,
		failureSuffix: "",
	})
}

func StartOnBootMonitor(ctx context.Context, cfg *wgconfig.GlobalConfig, starter InterfaceStarter, reporter AutoStartReporter) error {
	return startOnBootMonitorWithInterval(ctx, cfg, starter, reporter, startOnBootInterval(cfg))
}

func startOnBootMonitorWithInterval(ctx context.Context, cfg *wgconfig.GlobalConfig, starter InterfaceStarter, reporter AutoStartReporter, interval time.Duration) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if cfg == nil {
		return fmt.Errorf("global config is nil")
	}
	if starter == nil {
		return fmt.Errorf("starter is nil")
	}
	if !cfg.StartOnBoot.Enabled {
		reportAutoStart(reporter, "开机启动监控未启用")
		return nil
	}
	if interval <= 0 {
		interval = defaultAutoStartMonitorInterval
	}

	reportAutoStart(reporter, "开机启动监控开始 config_dir=%s interval=%s only_ifaces=%q skip_ifaces=%q", cfg.StartOnBoot.ConfigDir, interval, cfg.StartOnBoot.OnlyIfaces, cfg.StartOnBoot.SkipIfaces)
	if len(cfg.StartOnBoot.OnlyIfaces) == 0 {
		reportAutoStart(reporter, "开机启动警告：only_ifaces 为空，将监控配置目录下所有未被 skip_ifaces 排除的接口")
	}

	if err := reconcileStartOnBoot(cfg, starter, reporter, autoStartReconcileOptions{
		logScan:       true,
		logSkip:       false,
		failureSuffix: "，下次检查将继续重试",
	}); err != nil {
		reportAutoStart(reporter, "开机启动检查失败 error=%v", err)
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			reportAutoStart(reporter, "开机启动监控停止")
			return nil
		case <-ticker.C:
			if err := reconcileStartOnBoot(cfg, starter, reporter, autoStartReconcileOptions{
				logScan:       false,
				logSkip:       false,
				failureSuffix: "，下次检查将继续重试",
			}); err != nil {
				reportAutoStart(reporter, "开机启动检查失败 error=%v", err)
			}
		}
	}
}

type autoStartReconcileOptions struct {
	logScan       bool
	logSkip       bool
	failureSuffix string
}

func reconcileStartOnBoot(cfg *wgconfig.GlobalConfig, starter InterfaceStarter, reporter AutoStartReporter, opts autoStartReconcileOptions) error {
	ifaces, err := wgconfig.ScanInterfaceConfigs(cfg.StartOnBoot.ConfigDir)
	if err != nil {
		return err
	}
	if opts.logScan {
		reportAutoStart(reporter, "开机启动扫描完成 interfaces=%d", len(ifaces))
	}

	for name, icfg := range ifaces {
		if !cfg.StartOnBoot.ShouldStartOnBoot(name) {
			if opts.logSkip {
				reportAutoStart(reporter, "开机启动跳过 interface=%s", name)
			}
			continue
		}
		icfg.Name = name

		running, statusErr := interfaceAlreadyRunning(starter, name)
		if statusErr != nil {
			reportAutoStart(reporter, "开机启动检查：接口状态不可用，将尝试启动 interface=%s error=%v", name, statusErr)
		} else if running {
			if opts.logSkip {
				reportAutoStart(reporter, "开机启动跳过，接口已运行 interface=%s", name)
			}
			continue
		}

		reportAutoStart(reporter, "开机启动接口 interface=%s", name)
		if err := startWithRetry(starter, icfg, 3, 200*time.Millisecond, reporter); err != nil {
			if errors.Is(err, errAutoStartSuppressed) {
				reportAutoStart(reporter, "开机启动跳过，接口已被手动停止 interface=%s", name)
				continue
			}
			// 单接口失败不影响其他接口
			reportAutoStart(reporter, "开机启动接口失败 interface=%s error=%v%s", name, err, opts.failureSuffix)
			continue
		}
		reportAutoStart(reporter, "开机启动接口成功 interface=%s", name)
	}

	return nil
}

func interfaceAlreadyRunning(starter InterfaceStarter, name string) (bool, error) {
	checker, ok := starter.(interfaceStatusChecker)
	if !ok {
		return false, nil
	}
	status, err := checker.GetStatus(name)
	if err != nil {
		return false, err
	}
	return status != nil && status.Running, nil
}

func startOnBootInterval(cfg *wgconfig.GlobalConfig) time.Duration {
	if cfg == nil || cfg.StartOnBoot.Interval <= 0 {
		return defaultAutoStartMonitorInterval
	}
	return time.Duration(cfg.StartOnBoot.Interval) * time.Second
}

func startWithRetry(starter InterfaceStarter, cfg *wgconfig.InterfaceConfig, maxRetry int, interval time.Duration, reporter AutoStartReporter) error {
	if maxRetry <= 0 {
		maxRetry = 1
	}
	var lastErr error
	for i := 0; i < maxRetry; i++ {
		if err := startInterface(starter, cfg, reporter); err == nil {
			return nil
		} else {
			lastErr = err
			if errors.Is(err, errAutoStartSuppressed) {
				return err
			}
			reportAutoStart(reporter, "开机启动接口尝试失败 interface=%s attempt=%d/%d error=%v", cfg.Name, i+1, maxRetry, err)
		}
		if i < maxRetry-1 {
			time.Sleep(interval)
		}
	}
	return lastErr
}

func startInterface(starter InterfaceStarter, cfg *wgconfig.InterfaceConfig, reporter AutoStartReporter) error {
	if progressStarter, ok := starter.(progressInterfaceStarter); ok {
		return progressStarter.StartInterfaceWithProgress(cfg, func(format string, args ...any) {
			reportAutoStart(reporter, format, args...)
		})
	}
	return starter.StartInterface(cfg)
}

func reportAutoStart(reporter AutoStartReporter, format string, args ...any) {
	if reporter != nil {
		reporter(format, args...)
	}
}

func resolveInterfaceEndpoints(ctx context.Context, cfg *wgconfig.InterfaceConfig, res resolver.Resolver) (*wgconfig.InterfaceConfig, error) {
	return resolveInterfaceEndpointsWithReporter(ctx, cfg, res, nil)
}

func resolveInterfaceEndpointsWithReporter(ctx context.Context, cfg *wgconfig.InterfaceConfig, res resolver.Resolver, reporter AutoStartReporter) (*wgconfig.InterfaceConfig, error) {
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
		host := peer.Endpoint.Zone
		port := peer.Endpoint.Port
		reportResolveEndpoint(reporter, "endpoint 解析开始 interface=%s peer=%s endpoint=%s", out.Name, shortKey(peer.PublicKey.String()), net.JoinHostPort(host, fmt.Sprintf("%d", port)))
		ips, err := res.Resolve(ctx, host)
		if err != nil {
			reportResolveEndpoint(reporter, "endpoint 解析失败 interface=%s peer=%s endpoint=%s error=%v", out.Name, shortKey(peer.PublicKey.String()), net.JoinHostPort(host, fmt.Sprintf("%d", port)), err)
			return nil, fmt.Errorf("%s resolve %s failed: %w", out.Name, host, err)
		}
		ip := firstUsableIP(ips)
		if ip == nil {
			reportResolveEndpoint(reporter, "endpoint 解析失败 interface=%s peer=%s endpoint=%s resolved_ips=%s error=no usable IP", out.Name, shortKey(peer.PublicKey.String()), net.JoinHostPort(host, fmt.Sprintf("%d", port)), formatIPs(ips))
			return nil, fmt.Errorf("%s resolve %s returned no usable IP", out.Name, host)
		}
		peer.Endpoint = &net.UDPAddr{IP: ip, Port: port}
		reportResolveEndpoint(reporter, "endpoint 解析完成 interface=%s peer=%s endpoint=%s resolved_ips=%s selected=%s", out.Name, shortKey(peer.PublicKey.String()), net.JoinHostPort(host, fmt.Sprintf("%d", port)), formatIPs(ips), formatEndpointAddr(peer.Endpoint))
	}
	return out, nil
}

func reportResolveEndpoint(reporter AutoStartReporter, format string, args ...any) {
	if reporter != nil {
		reporter(format, args...)
	}
}

func formatIPs(ips []net.IP) string {
	if len(ips) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(ips))
	for _, ip := range ips {
		if ip == nil {
			continue
		}
		parts = append(parts, ip.String())
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, ",")
}

func formatEndpointAddr(endpoint *net.UDPAddr) string {
	if endpoint == nil {
		return "-"
	}
	return net.JoinHostPort(endpoint.IP.String(), fmt.Sprintf("%d", endpoint.Port))
}

func shortKey(key string) string {
	if len(key) <= 12 {
		return key
	}
	return key[:6] + "..." + key[len(key)-6:]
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
