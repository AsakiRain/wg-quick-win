package daemon

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/wg-quick-win/wg-quick-win/wgconfig"
)

type fakeInterfaceSetUpdater struct {
	configs map[string]*wgconfig.InterfaceConfig
}

func (u *fakeInterfaceSetUpdater) SetInterfaces(configs map[string]*wgconfig.InterfaceConfig) error {
	u.configs = configs
	return nil
}

func TestInterfaceWatcherSync(t *testing.T) {
	dir := t.TempDir()
	mustWriteIface(t, filepath.Join(dir, "wg0.conf"))

	updater := &fakeInterfaceSetUpdater{}
	watcher, err := NewInterfaceWatcher(dir, time.Hour, updater)
	if err != nil {
		t.Fatalf("new watcher failed: %v", err)
	}

	if err := watcher.Sync(); err != nil {
		t.Fatalf("sync failed: %v", err)
	}
	if len(updater.configs) != 1 || updater.configs["wg0"] == nil {
		t.Fatalf("unexpected configs: %#v", updater.configs)
	}
}

func TestInterfaceWatcherValidation(t *testing.T) {
	if _, err := NewInterfaceWatcher("", time.Second, &fakeInterfaceSetUpdater{}); err == nil {
		t.Fatal("empty config dir should fail")
	}
	if _, err := NewInterfaceWatcher("x", time.Second, nil); err == nil {
		t.Fatal("nil updater should fail")
	}
}
