package wgconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestDefaultGlobalConfig 测试默认全局配置
func TestDefaultGlobalConfig(t *testing.T) {
	cfg := DefaultGlobalConfig()

	// 验证默认值
	if cfg.Log.Level != "info" {
		t.Errorf("Log.Level = %v, want info", cfg.Log.Level)
	}
	if !cfg.Service.StopInterfacesOnExit {
		t.Error("Service.StopInterfacesOnExit should be true by default")
	}
	if !cfg.Log.Flush {
		t.Error("Log.Flush should be true by default")
	}
	if cfg.Log.WgBinFlush {
		t.Error("Log.WgBinFlush should be false by default")
	}
	if cfg.StartOnBoot.Interval != 60 {
		t.Errorf("StartOnBoot.Interval = %v, want 60", cfg.StartOnBoot.Interval)
	}

	if !cfg.DDNS.Enabled {
		t.Error("DDNS.Enabled should be true by default")
	}

	if cfg.DDNS.Interval != 60*time.Second {
		t.Errorf("DDNS.Interval = %v, want 60s", cfg.DDNS.Interval)
	}

	if cfg.DDNS.HandshakeMax != 150*time.Second {
		t.Errorf("DDNS.HandshakeMax = %v, want 150s", cfg.DDNS.HandshakeMax)
	}

	if cfg.WireGuard.MTU != 1420 {
		t.Errorf("WireGuard.MTU = %v, want 1420", cfg.WireGuard.MTU)
	}

	if !cfg.WireGuard.RandomPort {
		t.Error("WireGuard.RandomPort should be true by default")
	}

	if !cfg.EnhancedDNS.DoH.Enabled {
		t.Error("EnhancedDNS.DoH.Enabled should be true by default")
	}
}

// TestParseGlobalConfig 测试全局配置解析
func TestParseGlobalConfig(t *testing.T) {
	tmpDir := t.TempDir()
	configFile := filepath.Join(tmpDir, "config.toml")

	configContent := `
[log]
level = "debug"
file = "C:\\ProgramData\\wg-quick-win\\logs\\service.log"
flush = false
wgbin_flush = true
console_level = "info"
file_level = "debug"

[service]
stop_interfaces_on_exit = false

[start_on_boot]
enabled = true
interval_s = 30
skip_ifaces = ["wg-test"]
only_ifaces = ["wg-home", "wg-work"]
config_dir = "C:\\ProgramData\\wg-quick-win\\interfaces"

[ddns]
enabled = true
interval_s = 120
handshake_max_s = 200
skip_ifaces = ["wg-static"]
only_ifaces = ["wg-dynamic"]

[enhanced_dns]
default_resolver = "doh"

[enhanced_dns.doh]
enabled = true
endpoints = ["https://dns.google/dns-query"]
timeout_s = 15

[wireguard]
MTU = 1500
random_port = false
default_bin = "C:\\Program Files\\WireGuard\\wireguard.exe"
official_bin = "C:\\Program Files\\WireGuard\\wireguard.exe"
wg_tool = "C:\\Program Files\\WireGuard\\wg.exe"
wintun = "C:\\Program Files\\WireGuard\\wintun.dll"
`

	if err := os.WriteFile(configFile, []byte(configContent), 0644); err != nil {
		t.Fatalf("Failed to write config file: %v", err)
	}

	cfg, err := ParseGlobalConfig(configFile)
	if err != nil {
		t.Fatalf("Failed to parse config: %v", err)
	}

	// 验证日志配置
	if cfg.Log.Level != "debug" {
		t.Errorf("Log.Level = %v, want debug", cfg.Log.Level)
	}
	if cfg.Log.File != "C:\\ProgramData\\wg-quick-win\\logs\\service.log" {
		t.Errorf("Log.File = %v", cfg.Log.File)
	}
	if cfg.Log.Flush {
		t.Error("Log.Flush should be false")
	}
	if !cfg.Log.WgBinFlush {
		t.Error("Log.WgBinFlush should be true")
	}
	if cfg.Service.StopInterfacesOnExit {
		t.Error("Service.StopInterfacesOnExit should be false")
	}

	// 验证开机启动配置
	if !cfg.StartOnBoot.Enabled {
		t.Error("StartOnBoot.Enabled should be true")
	}
	if cfg.StartOnBoot.Interval != 30 {
		t.Errorf("StartOnBoot.Interval = %v, want 30", cfg.StartOnBoot.Interval)
	}
	if len(cfg.StartOnBoot.SkipIfaces) != 1 || cfg.StartOnBoot.SkipIfaces[0] != "wg-test" {
		t.Errorf("StartOnBoot.SkipIfaces = %v, want [wg-test]", cfg.StartOnBoot.SkipIfaces)
	}
	if len(cfg.StartOnBoot.OnlyIfaces) != 2 {
		t.Errorf("StartOnBoot.OnlyIfaces = %v, want [wg-home, wg-work]", cfg.StartOnBoot.OnlyIfaces)
	}

	// 验证 DDNS 配置
	if cfg.DDNS.Interval != 120*time.Second {
		t.Errorf("DDNS.Interval = %v, want 120s", cfg.DDNS.Interval)
	}
	if cfg.DDNS.HandshakeMax != 200*time.Second {
		t.Errorf("DDNS.HandshakeMax = %v, want 200s", cfg.DDNS.HandshakeMax)
	}

	// 验证 WireGuard 配置
	if cfg.WireGuard.MTU != 1500 {
		t.Errorf("WireGuard.MTU = %v, want 1500", cfg.WireGuard.MTU)
	}
	if cfg.WireGuard.RandomPort {
		t.Error("WireGuard.RandomPort should be false")
	}
	if cfg.WireGuard.DefaultBin != "C:\\Program Files\\WireGuard\\wireguard.exe" {
		t.Errorf("WireGuard.DefaultBin = %v", cfg.WireGuard.DefaultBin)
	}
	if cfg.WireGuard.OfficialBin != "C:\\Program Files\\WireGuard\\wireguard.exe" {
		t.Errorf("WireGuard.OfficialBin = %v", cfg.WireGuard.OfficialBin)
	}
	if cfg.WireGuard.WGTool != "C:\\Program Files\\WireGuard\\wg.exe" {
		t.Errorf("WireGuard.WGTool = %v", cfg.WireGuard.WGTool)
	}
	if cfg.WireGuard.Wintun != "C:\\Program Files\\WireGuard\\wintun.dll" {
		t.Errorf("WireGuard.Wintun = %v", cfg.WireGuard.Wintun)
	}
}

// TestParseGlobalConfigNotExist 测试配置文件不存在的情况
func TestParseGlobalConfigNotExist(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.toml")
	cfg, err := ParseGlobalConfig(configPath)
	if err != nil {
		t.Fatalf("Expected no error for non-existent file, got: %v", err)
	}

	// 应该返回默认配置
	if cfg == nil {
		t.Fatal("Config should not be nil")
	}
	if cfg.Log.Level != "info" {
		t.Errorf("Default Log.Level = %v, want info", cfg.Log.Level)
	}
	if !cfg.Log.Flush {
		t.Error("Default Log.Flush should be true")
	}
	if cfg.StartOnBoot.ConfigDir != filepath.Join(filepath.Dir(configPath), "interfaces") {
		t.Fatalf("default config dir should follow config path, got %s", cfg.StartOnBoot.ConfigDir)
	}
}

func TestParseGlobalConfigDefaultConfigDirFollowsConfigFile(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(configPath, []byte("[log]\nlevel = \"info\"\n"), 0644); err != nil {
		t.Fatalf("write config failed: %v", err)
	}

	cfg, err := ParseGlobalConfig(configPath)
	if err != nil {
		t.Fatalf("parse config failed: %v", err)
	}
	if cfg.StartOnBoot.ConfigDir != filepath.Join(dir, "interfaces") {
		t.Fatalf("default config dir should follow config path, got %s", cfg.StartOnBoot.ConfigDir)
	}
}

// TestSaveGlobalConfig 测试保存全局配置
func TestSaveGlobalConfig(t *testing.T) {
	tmpDir := t.TempDir()
	configFile := filepath.Join(tmpDir, "config.toml")

	cfg := DefaultGlobalConfig()
	cfg.Log.Level = "warn"
	cfg.DDNS.Interval = 93 * time.Second
	cfg.DDNS.HandshakeMax = 211 * time.Second
	cfg.DDNS.OnlyIfaces = []string{"wg1"}
	cfg.EnhancedDNS.Cache.TTL = 45
	cfg.EnhancedDNS.Cache.NegativeTTL = 13

	err := SaveGlobalConfig(configFile, cfg)
	if err != nil {
		t.Fatalf("Failed to save config: %v", err)
	}

	// 验证文件存在
	if _, err := os.Stat(configFile); os.IsNotExist(err) {
		t.Fatal("Config file should exist")
	}

	// 重新读取并验证
	cfg2, err := ParseGlobalConfig(configFile)
	if err != nil {
		t.Fatalf("Failed to parse saved config: %v", err)
	}

	if cfg2.Log.Level != "warn" {
		t.Errorf("Saved Log.Level = %v, want warn", cfg2.Log.Level)
	}
	if cfg2.DDNS.Interval != cfg.DDNS.Interval || cfg2.DDNS.HandshakeMax != cfg.DDNS.HandshakeMax ||
		len(cfg2.DDNS.OnlyIfaces) != 1 || cfg2.DDNS.OnlyIfaces[0] != "wg1" || cfg2.EnhancedDNS.Cache != cfg.EnhancedDNS.Cache {
		t.Fatalf("round trip changed DDNS or cache settings: %+v %+v", cfg2.DDNS, cfg2.EnhancedDNS.Cache)
	}
	data, err := os.ReadFile(configFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"interval_s = 93", "handshake_max_s = 211", "timeout_s = 10", "ttl_s = 45", "negative_ttl_s = 13"} {
		if !strings.Contains(string(data), key) {
			t.Errorf("missing %s", key)
		}
	}
}

func TestOldTimeKeysAreIgnored(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	data := `[start_on_boot]
interval=11
[ddns]
interval=12
handshake_max=13
[enhanced_dns.doh]
timeout=16
[enhanced_dns.cache]
default_ttl=18
min_ttl=50
max_ttl=100
negative_ttl=14
`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := ParseGlobalConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	want := DefaultGlobalConfig()
	if cfg.StartOnBoot.Interval != want.StartOnBoot.Interval || cfg.DDNS.Interval != want.DDNS.Interval ||
		cfg.DDNS.HandshakeMax != want.DDNS.HandshakeMax || cfg.EnhancedDNS.DoH.Timeout != want.EnhancedDNS.DoH.Timeout ||
		cfg.EnhancedDNS.Cache != want.EnhancedDNS.Cache {
		t.Fatal("legacy time keys changed defaults")
	}
}

// TestShouldStartOnBoot 测试开机启动判断逻辑
func TestShouldStartOnBoot(t *testing.T) {
	cfg := &AutoStartConfig{
		Enabled:    true,
		SkipIfaces: []string{"wg-skip"},
		OnlyIfaces: []string{},
	}

	// 测试 skip_ifaces 逻辑
	if !cfg.ShouldStartOnBoot("wg-normal") {
		t.Error("wg-normal should start")
	}
	if cfg.ShouldStartOnBoot("wg-skip") {
		t.Error("wg-skip should not start")
	}

	// 测试 only_ifaces 逻辑（优先级更高）
	cfg.OnlyIfaces = []string{"wg-only"}
	if !cfg.ShouldStartOnBoot("wg-only") {
		t.Error("wg-only should start")
	}
	if cfg.ShouldStartOnBoot("wg-normal") {
		t.Error("wg-normal should not start when only_ifaces is set")
	}
	if cfg.ShouldStartOnBoot("wg-skip") {
		t.Error("wg-skip should not start when only_ifaces is set")
	}

	// 测试 disabled 逻辑
	cfg.Enabled = false
	if cfg.ShouldStartOnBoot("wg-only") {
		t.Error("Should not start when disabled")
	}
}

// TestShouldCheckDDNS 测试 DDNS 检查判断逻辑
func TestShouldCheckDDNS(t *testing.T) {
	cfg := &DDNSConfig{
		Enabled:    true,
		SkipIfaces: []string{"wg-skip"},
		OnlyIfaces: []string{},
	}

	// 测试 skip_ifaces 逻辑
	if !cfg.ShouldCheckDDNS("wg-normal") {
		t.Error("wg-normal should check DDNS")
	}
	if cfg.ShouldCheckDDNS("wg-skip") {
		t.Error("wg-skip should not check DDNS")
	}

	// 测试 only_ifaces 逻辑（优先级更高）
	cfg.OnlyIfaces = []string{"wg-only"}
	if !cfg.ShouldCheckDDNS("wg-only") {
		t.Error("wg-only should check DDNS")
	}
	if cfg.ShouldCheckDDNS("wg-normal") {
		t.Error("wg-normal should not check DDNS when only_ifaces is set")
	}

	// 测试 disabled 逻辑
	cfg.Enabled = false
	if cfg.ShouldCheckDDNS("wg-only") {
		t.Error("Should not check DDNS when disabled")
	}
}

// TestScanInterfaceConfigs 测试扫描配置目录
func TestScanInterfaceConfigs(t *testing.T) {
	tmpDir := t.TempDir()

	// 生成有效的测试密钥
	privateKey := generateTestKey(t)
	peerKey := generateTestKey(t)

	config1 := `[Interface]
PrivateKey = ` + privateKey.String() + `
Address = 10.0.0.1/24

[Peer]
PublicKey = ` + peerKey.String() + `
AllowedIPs = 0.0.0.0/0
`

	config2 := `[Interface]
PrivateKey = ` + privateKey.String() + `
Address = 10.0.1.1/24

[Peer]
PublicKey = ` + peerKey.String() + `
AllowedIPs = 0.0.0.0/0
`

	// 写入配置文件
	if err := os.WriteFile(filepath.Join(tmpDir, "wg0.conf"), []byte(config1), 0644); err != nil {
		t.Fatalf("Failed to write wg0.conf: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "wg1.conf"), []byte(config2), 0644); err != nil {
		t.Fatalf("Failed to write wg1.conf: %v", err)
	}
	// 写入一个非配置文件（应该被忽略）
	if err := os.WriteFile(filepath.Join(tmpDir, "readme.txt"), []byte("not a config"), 0644); err != nil {
		t.Fatalf("Failed to write readme.txt: %v", err)
	}

	configs, err := ScanInterfaceConfigs(tmpDir)
	if err != nil {
		t.Fatalf("Failed to scan configs: %v", err)
	}

	if len(configs) != 2 {
		t.Errorf("Scanned configs count = %v, want 2", len(configs))
	}

	if _, ok := configs["wg0"]; !ok {
		t.Error("wg0 config should be found")
	}
	if _, ok := configs["wg1"]; !ok {
		t.Error("wg1 config should be found")
	}
}

// TestScanInterfaceConfigsEmpty 测试空目录扫描
func TestScanInterfaceConfigsEmpty(t *testing.T) {
	tmpDir := t.TempDir()

	configs, err := ScanInterfaceConfigs(tmpDir)
	if err != nil {
		t.Fatalf("Failed to scan empty directory: %v", err)
	}

	if len(configs) != 0 {
		t.Errorf("Empty directory should return 0 configs, got %v", len(configs))
	}
}
