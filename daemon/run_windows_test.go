//go:build windows

package daemon

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRunServiceFromConfigUsesDaemon(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	writeTestConfig(t, configPath)

	oldRunWindowsService := runWindowsService
	defer func() { runWindowsService = oldRunWindowsService }()

	called := false
	runWindowsService = func(r Runner) error {
		called = true
		if _, ok := r.(*Daemon); !ok {
			t.Fatalf("service entry should run Daemon so start_on_boot is executed, got %T", r)
		}
		return nil
	}

	if err := RunServiceFromConfigWithOptions(configPath, RuntimeOptions{}); err != nil {
		t.Fatalf("RunServiceFromConfigWithOptions failed: %v", err)
	}
	if !called {
		t.Fatal("Windows service runner should be called")
	}
}

func writeTestConfig(t *testing.T, path string) {
	t.Helper()
	content := `[service]
stop_interfaces_on_exit = true

[log]
level = "error"
file = ""
flush = true

[start_on_boot]
enabled = false

[ddns]
enabled = false

[enhanced_dns]
default_resolver = "system"

[wireguard]
official_bin = ""
wg_tool = ""
wintun = ""
`
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatalf("write config failed: %v", err)
	}
}
