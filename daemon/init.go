package daemon

import (
	"fmt"
	"net"

	"github.com/AsakiRain/logger-go"
	"github.com/wg-quick-win/wg-quick-win/ipc"
	"github.com/wg-quick-win/wg-quick-win/resolver"
	"github.com/wg-quick-win/wg-quick-win/wgconfig"
	"github.com/wg-quick-win/wg-quick-win/wireguard"
)

// Runtime 持有服务运行期依赖。
type Runtime struct {
	Config         *wgconfig.GlobalConfig
	Logger         *logger.Logger
	WgManager      *wireguard.WgBinManager
	Resolver       resolver.Resolver
	ConfigPath     string
	NewIPCListener func() (net.Listener, error)
}

// InitFromConfigPath 加载配置并初始化运行时依赖。
func InitFromConfigPath(configPath string) (*Runtime, error) {
	cfg, err := wgconfig.ParseGlobalConfig(configPath)
	if err != nil {
		return nil, fmt.Errorf("parse global config failed: %w", err)
	}
	return InitWithConfig(configPath, cfg)
}

// InitWithConfig 使用给定配置初始化运行时依赖（便于测试）。
func InitWithConfig(configPath string, cfg *wgconfig.GlobalConfig) (*Runtime, error) {
	if cfg == nil {
		return nil, fmt.Errorf("config is nil")
	}

	logCfg := logger.Config{
		ConsoleLevel: cfg.Log.ConsoleLevel,
		FileLevel:    cfg.Log.FileLevel,
		LogFile:      cfg.Log.File,
		DefaultTag:   "wg-quick-win",
	}

	if logCfg.ConsoleLevel == "" {
		if cfg.Log.Level != "" {
			logCfg.ConsoleLevel = cfg.Log.Level
		} else {
			logCfg.ConsoleLevel = "INFO"
		}
	}
	if logCfg.FileLevel == "" {
		if cfg.Log.Level != "" {
			logCfg.FileLevel = cfg.Log.Level
		} else {
			logCfg.FileLevel = "INFO"
		}
	}

	lg := logger.New(logCfg)

	resCfg := resolver.ResolverConfig{
		DefaultResolver: cfg.EnhancedDNS.DefaultResolver,
		System:          resolver.SystemConfig{},
		SOCKS5: resolver.SOCKS5Config{
			Enabled: cfg.EnhancedDNS.SOCKS5.Enabled,
			Address: cfg.EnhancedDNS.SOCKS5.Address,
		},
		HTTP: resolver.HTTPConfig{
			Enabled: cfg.EnhancedDNS.HTTP.Enabled,
			Address: cfg.EnhancedDNS.HTTP.Address,
		},
		DoT: resolver.DoTConfig{
			Enabled: cfg.EnhancedDNS.DoT.Enabled,
			Servers: cfg.EnhancedDNS.DoT.Servers,
		},
		DoH: resolver.DoHConfig{
			Enabled:   cfg.EnhancedDNS.DoH.Enabled,
			Endpoints: cfg.EnhancedDNS.DoH.Endpoints,
		},
		Cache: resolver.CacheConfig{
			Enabled: cfg.EnhancedDNS.Cache.Enabled,
			Size:    cfg.EnhancedDNS.Cache.MaxEntries,
		},
	}

	res, err := resolver.NewResolver(resCfg)
	if err != nil {
		_ = lg.Close()
		return nil, fmt.Errorf("init resolver failed: %w", err)
	}

	mgr := wireguard.NewWgBinManager(cfg.WireGuard.DefaultBin, cfg.StartOnBoot.ConfigDir)

	return &Runtime{
		Config:     cfg,
		Logger:     lg,
		WgManager:  mgr,
		Resolver:   res,
		ConfigPath: configPath,
		NewIPCListener: func() (net.Listener, error) {
			return ipc.ListenNamedPipe("")
		},
	}, nil
}

// Close 释放运行时资源。
func (r *Runtime) Close() error {
	if r == nil {
		return nil
	}
	if r.WgManager != nil {
		r.WgManager.StopAll()
	}
	if r.Logger != nil {
		return r.Logger.Close()
	}
	return nil
}
