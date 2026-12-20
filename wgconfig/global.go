package wgconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/BurntSushi/toml"
)

// GlobalConfig 全局配置
type GlobalConfig struct {
	// Service 服务生命周期配置
	Service ServiceConfig `toml:"service"`

	// Log 日志配置
	Log LogConfig `toml:"log"`

	// StartOnBoot 开机自动启动配置
	StartOnBoot AutoStartConfig `toml:"start_on_boot"`

	// DDNS DDNS 配置
	DDNS DDNSConfig `toml:"ddns"`

	// EnhancedDNS 增强 DNS 配置
	EnhancedDNS DNSConfig `toml:"enhanced_dns"`

	// WireGuard WireGuard 默认配置
	WireGuard WireGuardConfig `toml:"wireguard"`
}

// ServiceConfig 服务生命周期配置
type ServiceConfig struct {
	// StopInterfacesOnExit 服务退出时是否关闭已启动接口
	StopInterfacesOnExit bool `toml:"stop_interfaces_on_exit"`
}

// LogConfig 日志配置
type LogConfig struct {
	// Level 日志级别
	Level string `toml:"level"`

	// File 日志文件路径
	File string `toml:"file"`

	// Flush 是否在关键服务日志写入后立即刷新到磁盘
	Flush bool `toml:"flush"`

	// WgBinFlush 是否在 WgBin 子进程日志写入后立即刷新到磁盘
	WgBinFlush bool `toml:"wgbin_flush"`

	// ConsoleLevel 控制台日志级别（可选）
	ConsoleLevel string `toml:"console_level"`

	// FileLevel 文件日志级别（可选）
	FileLevel string `toml:"file_level"`
}

// AutoStartConfig 开机自动启动配置
type AutoStartConfig struct {
	// Enabled 启用开机自动启动
	Enabled bool `toml:"enabled"`

	// Interval 健康检查间隔（秒）
	Interval int `toml:"interval_s"`

	// SkipIfaces 跳过自动启动的接口
	SkipIfaces []string `toml:"skip_ifaces"`

	// OnlyIfaces 仅自动启动的接口（优先级高于 SkipIfaces）
	OnlyIfaces []string `toml:"only_ifaces"`

	// ConfigDir 配置文件目录
	ConfigDir string `toml:"config_dir"`
}

// rawDDNSConfig 原始 DDNS 配置（用于 TOML 解析）
type rawDDNSConfig struct {
	Enabled      bool     `toml:"enabled"`
	Interval     int      `toml:"interval_s"`
	HandshakeMax int      `toml:"handshake_max_s"`
	SkipIfaces   []string `toml:"skip_ifaces"`
	OnlyIfaces   []string `toml:"only_ifaces"`
}

// DDNSConfig DDNS 配置
type DDNSConfig struct {
	// Enabled 启用 DDNS 功能
	Enabled bool

	// Interval 检查间隔（秒）
	Interval time.Duration

	// HandshakeMax 握手超时阈值（秒）
	HandshakeMax time.Duration

	// SkipIfaces 跳过 DDNS 的接口
	SkipIfaces []string

	// OnlyIfaces 仅启用 DDNS 的接口（优先级高于 SkipIfaces）
	OnlyIfaces []string
}

// configFile 统一以整数秒读写 DDNS，避免把 time.Duration 存成纳秒或字符串。
type configFile struct {
	Service     *ServiceConfig   `toml:"service"`
	Log         *LogConfig       `toml:"log"`
	StartOnBoot *AutoStartConfig `toml:"start_on_boot"`
	DDNS        rawDDNSConfig    `toml:"ddns"`
	EnhancedDNS *DNSConfig       `toml:"enhanced_dns"`
	WireGuard   *WireGuardConfig `toml:"wireguard"`
}

func (c *GlobalConfig) fileConfig() configFile {
	return configFile{
		Service:     &c.Service,
		Log:         &c.Log,
		StartOnBoot: &c.StartOnBoot,
		EnhancedDNS: &c.EnhancedDNS,
		WireGuard:   &c.WireGuard,
		DDNS: rawDDNSConfig{
			Enabled:      c.DDNS.Enabled,
			Interval:     int(c.DDNS.Interval / time.Second),
			HandshakeMax: int(c.DDNS.HandshakeMax / time.Second),
			SkipIfaces:   c.DDNS.SkipIfaces,
			OnlyIfaces:   c.DDNS.OnlyIfaces,
		},
	}
}

// DNSConfig 增强 DNS 配置
type DNSConfig struct {
	// DefaultResolver 默认解析器类型
	DefaultResolver string `toml:"default_resolver"`

	// SOCKS5 SOCKS5 代理配置
	SOCKS5 SOCKS5Config `toml:"socks5"`

	// HTTP HTTP 代理配置
	HTTP HTTPConfig `toml:"http"`

	// DoT DoT 配置
	DoT DoTConfig `toml:"dot"`

	// DoH DoH 配置
	DoH DoHConfig `toml:"doh"`

	// Cache DNS 缓存配置
	Cache CacheConfig `toml:"cache"`
}

// SOCKS5Config SOCKS5 代理配置
type SOCKS5Config struct {
	// Enabled 启用
	Enabled bool `toml:"enabled"`

	// Address 代理地址
	Address string `toml:"address"`

	// Username 用户名（可选）
	Username string `toml:"username"`

	// Password 密码（可选）
	Password string `toml:"password"`

	// Timeout 超时时间（秒）
	Timeout int `toml:"timeout_s"`
}

// HTTPConfig HTTP 代理配置
type HTTPConfig struct {
	// Enabled 启用
	Enabled bool `toml:"enabled"`

	// Address 代理地址
	Address string `toml:"address"`

	// Username 用户名（可选）
	Username string `toml:"username"`

	// Password 密码（可选）
	Password string `toml:"password"`

	// Timeout 超时时间（秒）
	Timeout int `toml:"timeout_s"`
}

// DoTConfig DoT 配置
type DoTConfig struct {
	// Enabled 启用
	Enabled bool `toml:"enabled"`

	// Servers DoT 服务器列表
	Servers []string `toml:"servers"`

	// InsecureSkipVerify 跳过证书验证
	InsecureSkipVerify bool `toml:"insecure_skip_verify"`

	// ServerName 服务器名称（用于 SNI）
	ServerName string `toml:"server_name"`

	// Timeout 超时时间（秒）
	Timeout int `toml:"timeout_s"`
}

// DoHConfig DoH 配置
type DoHConfig struct {
	// Enabled 启用
	Enabled bool `toml:"enabled"`

	// Endpoints DoH 端点列表
	Endpoints []string `toml:"endpoints"`

	// Timeout 超时时间（秒）
	Timeout int `toml:"timeout_s"`

	// UserAgent User-Agent
	UserAgent string `toml:"user_agent"`
}

// CacheConfig DNS 缓存配置
type CacheConfig struct {
	CacheNegative bool `toml:"cache_negative"`
	// Enabled 启用缓存
	Enabled bool `toml:"enabled"`

	// MaxEntries 最大缓存条目数
	MaxEntries int `toml:"max_entries"`

	TTL         int `toml:"ttl_s"`
	NegativeTTL int `toml:"negative_ttl_s"`
}

// WireGuardConfig WireGuard 默认配置
type WireGuardConfig struct {
	// MTU 默认 MTU
	MTU int `toml:"MTU"`

	// RandomPort 健康检查时随机端口
	RandomPort bool `toml:"random_port"`

	// DefaultBin 默认 WgBin 路径
	DefaultBin string `toml:"default_bin"`

	// OfficialBin 官方 WireGuard for Windows wireguard.exe 路径
	OfficialBin string `toml:"official_bin"`

	// WGTool wg.exe 路径
	WGTool string `toml:"wg_tool"`

	// Wintun wintun.dll 文件或目录路径
	Wintun string `toml:"wintun"`
}

// DefaultGlobalConfig 返回默认全局配置
func DefaultGlobalConfig() *GlobalConfig {
	return &GlobalConfig{
		Service: ServiceConfig{
			StopInterfacesOnExit: true,
		},
		Log: LogConfig{
			Level:      "info",
			Flush:      true,
			WgBinFlush: false,
		},
		StartOnBoot: AutoStartConfig{
			Enabled:   false,
			Interval:  60,
			ConfigDir: getDefaultConfigDir(),
		},
		DDNS: DDNSConfig{
			Enabled:      true,
			Interval:     60 * time.Second,
			HandshakeMax: 150 * time.Second,
		},
		EnhancedDNS: DNSConfig{
			DefaultResolver: "system",
			SOCKS5: SOCKS5Config{
				Enabled: false,
				Timeout: 10,
			},
			HTTP: HTTPConfig{
				Enabled: false,
				Timeout: 10,
			},
			DoT: DoTConfig{
				Enabled: false,
				Timeout: 10,
			},
			DoH: DoHConfig{
				Enabled:   true,
				Timeout:   10,
				UserAgent: "wg-quick-win/1.0",
				Endpoints: []string{
					"https://dns.google/dns-query",
					"https://cloudflare-dns.com/dns-query",
				},
			},
			Cache: CacheConfig{
				Enabled:     true,
				MaxEntries:  1000,
				TTL:         300,
				NegativeTTL: 60,
			},
		},
		WireGuard: WireGuardConfig{
			MTU:        1420,
			RandomPort: true,
		},
	}
}

// ParseGlobalConfig 解析全局配置文件
func ParseGlobalConfig(path string) (*GlobalConfig, error) {
	cfg := DefaultGlobalConfig()
	cfg.StartOnBoot.ConfigDir = defaultConfigDirForConfig(path)

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			// 配置文件不存在，返回默认配置
			return cfg, nil
		}
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	file := cfg.fileConfig()
	if err := toml.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("failed to parse config file: %w", err)
	}
	cfg.DDNS = DDNSConfig{
		Enabled:      file.DDNS.Enabled,
		Interval:     time.Duration(file.DDNS.Interval) * time.Second,
		HandshakeMax: time.Duration(file.DDNS.HandshakeMax) * time.Second,
		OnlyIfaces:   file.DDNS.OnlyIfaces,
		SkipIfaces:   file.DDNS.SkipIfaces,
	}

	// 后处理：设置默认值
	if cfg.StartOnBoot.ConfigDir == "" {
		cfg.StartOnBoot.ConfigDir = defaultConfigDirForConfig(path)
	}
	return cfg, nil
}

// SaveGlobalConfig 保存全局配置到文件
func SaveGlobalConfig(path string, cfg *GlobalConfig) error {
	// 确保目录存在
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}

	file, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("failed to create config file: %w", err)
	}
	defer file.Close()

	encoder := toml.NewEncoder(file)
	return encoder.Encode(cfg.fileConfig())
}

// getDefaultConfigDir 获取默认配置目录
func getDefaultConfigDir() string {
	// Windows: C:\ProgramData\wg-quick-win\interfaces
	// 或者使用 %PROGRAMDATA% 环境变量
	programData := os.Getenv("PROGRAMDATA")
	if programData == "" {
		programData = `C:\ProgramData`
	}
	return filepath.Join(programData, "wg-quick-win", "interfaces")
}

func defaultConfigDirForConfig(path string) string {
	if path == "" {
		return "interfaces"
	}
	return filepath.Join(filepath.Dir(path), "interfaces")
}

// ShouldStartOnBoot 检查接口是否应该在开机时启动
func (c *AutoStartConfig) ShouldStartOnBoot(iface string) bool {
	if !c.Enabled {
		return false
	}

	// 如果 only_ifaces 非空，仅启动列表中指定的接口
	if len(c.OnlyIfaces) > 0 {
		for _, i := range c.OnlyIfaces {
			if i == iface {
				return true
			}
		}
		return false
	}

	// 否则，启动所有接口（skip_ifaces 除外）
	for _, i := range c.SkipIfaces {
		if i == iface {
			return false
		}
	}
	return true
}

// ShouldCheckDDNS 检查接口是否应该进行 DDNS 检查
func (c *DDNSConfig) ShouldCheckDDNS(iface string) bool {
	if !c.Enabled {
		return false
	}

	// 如果 only_ifaces 非空，仅监控列表中指定的接口
	if len(c.OnlyIfaces) > 0 {
		for _, i := range c.OnlyIfaces {
			if i == iface {
				return true
			}
		}
		return false
	}

	// 否则，监控所有接口（skip_ifaces 除外）
	for _, i := range c.SkipIfaces {
		if i == iface {
			return false
		}
	}
	return true
}

// ScanInterfaceConfigs 扫描配置目录中的所有接口配置
func ScanInterfaceConfigs(dir string) (map[string]*InterfaceConfig, error) {
	configs := make(map[string]*InterfaceConfig)

	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return configs, nil
		}
		return nil, fmt.Errorf("failed to read config directory: %w", err)
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		name := entry.Name()
		if filepath.Ext(name) != ".conf" {
			continue
		}

		// 从文件名推导接口名（去掉 .conf 后缀）
		ifaceName := name[:len(name)-5]

		path := filepath.Join(dir, name)
		cfg, err := ParseInterfaceConfig(path)
		if err != nil {
			// 记录错误但继续处理其他配置
			continue
		}

		cfg.Name = ifaceName
		configs[ifaceName] = cfg
	}

	return configs, nil
}
