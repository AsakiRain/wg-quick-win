package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/wg-quick-win/wg-quick-win/wgconfig"
)

func TestInitWithConfig(t *testing.T) {
	gcfg := defaultTestGlobalConfig()
	rt, err := InitWithConfig("test.conf", gcfg)
	if err != nil {
		t.Fatalf("InitWithConfig failed: %v", err)
	}
	defer rt.Close()

	if rt.Config == nil || rt.Logger == nil || rt.WgManager == nil || rt.Resolver == nil {
		t.Fatal("runtime dependencies should all be initialized")
	}
}

func TestInitFromConfigPath(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "wg-quick-win.conf")
	content := "[log]\nlevel=\"info\"\n[start_on_boot]\nenabled=false\n[ddns]\nenabled=true\ninterval=60\nhandshake_max=150\n[enhanced_dns]\ndefault_resolver=\"system\"\n[wireguard]\ndefault_bin=\"wg.exe\"\n"
	if err := os.WriteFile(cfgPath, []byte(content), 0644); err != nil {
		t.Fatalf("write config failed: %v", err)
	}

	rt, err := InitFromConfigPath(cfgPath)
	if err != nil {
		t.Fatalf("InitFromConfigPath failed: %v", err)
	}
	defer rt.Close()

	if rt.ConfigPath != cfgPath {
		t.Fatalf("unexpected config path: %s", rt.ConfigPath)
	}
}

func TestRuntimeCloseNil(t *testing.T) {
	var rt *Runtime
	if err := rt.Close(); err != nil {
		t.Fatalf("nil runtime close should not fail: %v", err)
	}
}

func defaultTestGlobalConfig() *wgconfig.GlobalConfig {
	cfg := wgconfig.DefaultGlobalConfig()
	cfg.Log.Level = "info"
	cfg.EnhancedDNS.DefaultResolver = "system"
	cfg.WireGuard.DefaultBin = "wg.exe"
	return cfg
}
