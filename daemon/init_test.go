package daemon

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wg-quick-win/wg-quick-win/wgconfig"
)

func TestDNSCacheTTLSeconds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	data := "[enhanced_dns.cache]\nenabled=true\nttl_s=60\nnegative_ttl_s=20\n"
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := wgconfig.ParseGlobalConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	got := dnsCacheConfig(cfg.EnhancedDNS.Cache)
	if !got.Enabled || got.TTL != time.Minute || got.NegativeTTL != 20*time.Second {
		t.Fatalf("unexpected cache config: %+v", got)
	}
}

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
	content := "[log]\nlevel=\"info\"\n[start_on_boot]\nenabled=false\n[ddns]\nenabled=true\ninterval_s=60\nhandshake_max_s=150\n[enhanced_dns]\ndefault_resolver=\"system\"\n[wireguard]\nofficial_bin=\"wg.exe\"\n"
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

func TestWgBinLogDir(t *testing.T) {
	if got := wgBinLogDir(`C:\ProgramData\wg-quick-win\logs\service.log`); got != `C:\ProgramData\wg-quick-win\logs` {
		t.Fatalf("unexpected log dir: %s", got)
	}

	oldProgramData := os.Getenv("PROGRAMDATA")
	t.Cleanup(func() {
		_ = os.Setenv("PROGRAMDATA", oldProgramData)
	})
	_ = os.Setenv("PROGRAMDATA", `C:\Data`)

	if got := wgBinLogDir(""); got != `C:\Data\wg-quick-win\logs` {
		t.Fatalf("unexpected default log dir: %s", got)
	}
}

func TestServiceLogFileDefaultFollowsConfig(t *testing.T) {
	got := serviceLogFile(filepath.Join(`C:\opt\bin\wg-quick-win`, "config.toml"), "")
	want := filepath.Join(`C:\opt\bin\wg-quick-win`, "logs", "service.log")
	if got != want {
		t.Fatalf("unexpected default service log file: %s", got)
	}
	if got := serviceLogFile("config.toml", "custom.log"); got != "custom.log" {
		t.Fatalf("explicit log file should win: %s", got)
	}
}

func defaultTestGlobalConfig() *wgconfig.GlobalConfig {
	cfg := wgconfig.DefaultGlobalConfig()
	cfg.Log.Level = "info"
	cfg.EnhancedDNS.DefaultResolver = "system"
	cfg.WireGuard.OfficialBin = "wg.exe"
	return cfg
}
