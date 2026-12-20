package daemon

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/AsakiRain/logger-go"
	"github.com/wg-quick-win/wg-quick-win/ipc"
	"github.com/wg-quick-win/wg-quick-win/resolver"
	"github.com/wg-quick-win/wg-quick-win/wgconfig"
	"github.com/wg-quick-win/wg-quick-win/wireguard"
)

// Runtime 持有服务运行期依赖。
type Runtime struct {
	Config           *wgconfig.GlobalConfig
	Logger           *logger.Logger
	LogFlush         bool
	WgManager        *wireguard.WgBinManager
	InterfaceLocks   *InterfaceLocks
	AutoStartIntents *AutoStartIntents
	Resolver         resolver.Resolver
	ConfigPath       string
	NewIPCListener   func() (net.Listener, error)
}

// RuntimeOptions 控制运行时初始化中不应来自普通配置文件的选项。
type RuntimeOptions struct {
	AllowInteractiveIPC bool
}

// InitFromConfigPath 加载配置并初始化运行时依赖。
func InitFromConfigPath(configPath string) (*Runtime, error) {
	return InitFromConfigPathWithOptions(configPath, RuntimeOptions{})
}

// InitFromConfigPathWithOptions 加载配置并初始化运行时依赖。
func InitFromConfigPathWithOptions(configPath string, opts RuntimeOptions) (*Runtime, error) {
	cfg, err := wgconfig.ParseGlobalConfig(configPath)
	if err != nil {
		return nil, fmt.Errorf("parse global config failed: %w", err)
	}
	return InitWithConfigWithOptions(configPath, cfg, opts)
}

// InitWithConfig 使用给定配置初始化运行时依赖（便于测试）。
func InitWithConfig(configPath string, cfg *wgconfig.GlobalConfig) (*Runtime, error) {
	return InitWithConfigWithOptions(configPath, cfg, RuntimeOptions{})
}

// InitWithConfigWithOptions 使用给定配置和安全选项初始化运行时依赖。
func InitWithConfigWithOptions(configPath string, cfg *wgconfig.GlobalConfig, opts RuntimeOptions) (*Runtime, error) {
	if cfg == nil {
		return nil, fmt.Errorf("config is nil")
	}

	logCfg := logger.Config{
		ConsoleLevel: cfg.Log.ConsoleLevel,
		FileLevel:    cfg.Log.FileLevel,
		LogFile:      serviceLogFile(configPath, cfg.Log.File),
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
	lg.Infof("initializing runtime config=%s interactive_ipc=%v", configPath, opts.AllowInteractiveIPC)
	syncLogger(lg, cfg.Log.Flush)

	resCfg := resolver.ResolverConfig{
		DefaultResolver: cfg.EnhancedDNS.DefaultResolver,
		System:          resolver.SystemConfig{},
		SOCKS5: resolver.SOCKS5Config{
			Enabled:  cfg.EnhancedDNS.SOCKS5.Enabled,
			Address:  cfg.EnhancedDNS.SOCKS5.Address,
			Username: cfg.EnhancedDNS.SOCKS5.Username,
			Password: cfg.EnhancedDNS.SOCKS5.Password,
			Timeout:  secondsDuration(cfg.EnhancedDNS.SOCKS5.Timeout),
		},
		HTTP: resolver.HTTPConfig{
			Enabled:  cfg.EnhancedDNS.HTTP.Enabled,
			Address:  cfg.EnhancedDNS.HTTP.Address,
			Username: cfg.EnhancedDNS.HTTP.Username,
			Password: cfg.EnhancedDNS.HTTP.Password,
			Timeout:  secondsDuration(cfg.EnhancedDNS.HTTP.Timeout),
		},
		DoT: resolver.DoTConfig{
			Enabled:    cfg.EnhancedDNS.DoT.Enabled,
			Servers:    cfg.EnhancedDNS.DoT.Servers,
			Timeout:    secondsDuration(cfg.EnhancedDNS.DoT.Timeout),
			Insecure:   cfg.EnhancedDNS.DoT.InsecureSkipVerify,
			ServerName: cfg.EnhancedDNS.DoT.ServerName,
		},
		DoH: resolver.DoHConfig{
			Enabled:   cfg.EnhancedDNS.DoH.Enabled,
			Endpoints: cfg.EnhancedDNS.DoH.Endpoints,
			Timeout:   secondsDuration(cfg.EnhancedDNS.DoH.Timeout),
			UserAgent: cfg.EnhancedDNS.DoH.UserAgent,
		},
		Cache: dnsCacheConfig(cfg.EnhancedDNS.Cache),
	}

	res, err := resolver.NewResolver(resCfg)
	if err != nil {
		_ = lg.Close()
		return nil, fmt.Errorf("init resolver failed: %w", err)
	}

	if cfg.WireGuard.DefaultBin != "" {
		lg.Warnf("[wireguard].default_bin 已废弃并会被忽略；官方 NT 后端请使用 official_bin，userspace 后端请在接口配置里写 WgBin")
	}

	mgr := wireguard.NewWgBinManager(cfg.WireGuard.OfficialBin, cfg.StartOnBoot.ConfigDir)
	mgr.SetWGTool(cfg.WireGuard.WGTool)
	mgr.SetWintunPath(cfg.WireGuard.Wintun)
	mgr.SetLogDir(wgBinLogDir(logCfg.LogFile))
	mgr.SetLogFlush(cfg.Log.WgBinFlush)
	mgr.SetDiscoverExisting(true)
	profileResult, profileErr := mgr.ReconcileNetworkProfiles()
	if profileErr != nil {
		lg.Warnf("userspace Network Profile 启动清理未完全成功: %v", profileErr)
	}
	if profileResult.Marked > 0 || profileResult.Deleted > 0 || profileResult.Invalid > 0 {
		lg.Infof("userspace Network Profile 启动清理完成 marked=%d active=%d deleted=%d invalid=%d", profileResult.Marked, profileResult.Active, profileResult.Deleted, profileResult.Invalid)
	}
	lg.Infof("runtime initialized config_dir=%s official_bin=%s wg_tool=%s wintun=%s", cfg.StartOnBoot.ConfigDir, cfg.WireGuard.OfficialBin, cfg.WireGuard.WGTool, cfg.WireGuard.Wintun)
	syncLogger(lg, cfg.Log.Flush)

	return &Runtime{
		Config:           cfg,
		Logger:           lg,
		LogFlush:         cfg.Log.Flush,
		WgManager:        mgr,
		InterfaceLocks:   NewInterfaceLocks(),
		AutoStartIntents: NewAutoStartIntents(),
		Resolver:         res,
		ConfigPath:       configPath,
		NewIPCListener: func() (net.Listener, error) {
			return ipc.ListenNamedPipeWithOptions("", opts.AllowInteractiveIPC)
		},
	}, nil
}

func dnsCacheConfig(cfg wgconfig.CacheConfig) resolver.CacheConfig {
	return resolver.CacheConfig{
		Enabled:       cfg.Enabled,
		Size:          cfg.MaxEntries,
		CacheNegative: cfg.CacheNegative,
		TTL:           secondsDuration(cfg.TTL),
		NegativeTTL:   secondsDuration(cfg.NegativeTTL),
	}
}

func secondsDuration(seconds int) time.Duration {
	if seconds <= 0 {
		return 0
	}
	return time.Duration(seconds) * time.Second
}

func wgBinLogDir(logFile string) string {
	if logFile != "" {
		return filepath.Dir(logFile)
	}
	programData := os.Getenv("PROGRAMDATA")
	if programData == "" {
		programData = `C:\ProgramData`
	}
	return filepath.Join(programData, "wg-quick-win", "logs")
}

func serviceLogFile(configPath, logFile string) string {
	if logFile != "" {
		return logFile
	}
	if configPath == "" {
		return filepath.Join("logs", "service.log")
	}
	return filepath.Join(filepath.Dir(configPath), "logs", "service.log")
}

func syncLogger(lg *logger.Logger, flush bool) {
	if flush && lg != nil {
		_ = lg.Sync()
	}
}

// Close 释放运行时资源。
func (r *Runtime) Close() error {
	if r == nil {
		return nil
	}
	if r.WgManager != nil {
		if r.Config == nil || r.Config.Service.StopInterfacesOnExit {
			r.WgManager.StopAll()
		}
	}
	if r.Logger != nil {
		return r.Logger.Close()
	}
	return nil
}
