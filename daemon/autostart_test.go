package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/wg-quick-win/wg-quick-win/wgconfig"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

type fakeStarter struct {
	calls map[string]int
	fail  map[string]int
}

func (f *fakeStarter) StartInterface(cfg *wgconfig.InterfaceConfig) error {
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	f.calls[cfg.Name]++
	if f.fail != nil && f.fail[cfg.Name] > 0 {
		f.fail[cfg.Name]--
		return errors.New("fail once")
	}
	return nil
}

func TestStartOnBootBasic(t *testing.T) {
	dir := t.TempDir()
	mustWriteIface(t, filepath.Join(dir, "wg0.conf"))
	mustWriteIface(t, filepath.Join(dir, "wg1.conf"))

	cfg := wgconfig.DefaultGlobalConfig()
	cfg.StartOnBoot.Enabled = true
	cfg.StartOnBoot.ConfigDir = dir
	cfg.StartOnBoot.OnlyIfaces = []string{"wg0"}

	st := &fakeStarter{}
	if err := StartOnBoot(cfg, st); err != nil {
		t.Fatalf("StartOnBoot failed: %v", err)
	}

	if st.calls["wg0"] == 0 {
		t.Fatal("wg0 should be started")
	}
	if st.calls["wg1"] != 0 {
		t.Fatal("wg1 should not be started")
	}
}

func TestStartOnBootRetry(t *testing.T) {
	dir := t.TempDir()
	mustWriteIface(t, filepath.Join(dir, "wg0.conf"))

	cfg := wgconfig.DefaultGlobalConfig()
	cfg.StartOnBoot.Enabled = true
	cfg.StartOnBoot.ConfigDir = dir

	st := &fakeStarter{fail: map[string]int{"wg0": 2}}
	if err := StartOnBoot(cfg, st); err != nil {
		t.Fatalf("StartOnBoot failed: %v", err)
	}

	if st.calls["wg0"] != 3 {
		t.Fatalf("wg0 should retry 3 times, got %d", st.calls["wg0"])
	}
}

func TestStartOnBootValidation(t *testing.T) {
	if err := StartOnBoot(nil, &fakeStarter{}); err == nil {
		t.Fatal("nil cfg should fail")
	}
	if err := StartOnBoot(wgconfig.DefaultGlobalConfig(), nil); err == nil {
		t.Fatal("nil starter should fail")
	}
}

func mustWriteIface(t *testing.T, path string) {
	t.Helper()
	pk, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatalf("gen key failed: %v", err)
	}
	content := "[Interface]\nPrivateKey = " + pk.String() + "\nAddress = 10.0.0.1/24\n"
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("write iface failed: %v", err)
	}
}
