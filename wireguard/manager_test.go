package wireguard

import (
	"os"
	"testing"
	"time"

	"github.com/wg-quick-win/wg-quick-win/wgconfig"
)

func TestWgBinManagerStartStop(t *testing.T) {
	mgr := NewWgBinManager(os.Args[0], "")
	mgr.newInstance = func(name, bin string) *WgBinInstance {
		inst := NewWgBinInstance(name, bin)
		inst.BinArgs = []string{"-test.run=TestWgBinHelperProcess", "--"}
		inst.Env = []string{"WG_HELPER_PROCESS=1"}
		return inst
	}
	mgr.newUAPI = func(iface string) (*UAPIClient, error) {
		return NewUAPIClientWithBackend(iface, &mockBackend{})
	}

	cfg := &wgconfig.InterfaceConfig{
		Name:  "sleep",
		WgBin: os.Args[0],
	}

	if err := mgr.StartInterface(cfg); err != nil {
		t.Fatalf("start interface failed: %v", err)
	}

	lst := mgr.ListInterfaces()
	if len(lst) != 1 || lst[0] != "sleep" {
		t.Fatalf("unexpected list: %#v", lst)
	}

	st, err := mgr.GetStatus("sleep")
	if err != nil {
		t.Fatalf("get status failed: %v", err)
	}
	if !st.Running {
		t.Fatal("status should be running")
	}

	if err := mgr.StopInterface("sleep"); err != nil {
		t.Fatalf("stop interface failed: %v", err)
	}

	if len(mgr.ListInterfaces()) != 0 {
		t.Fatal("manager should be empty after stop")
	}
}

func TestWgBinManagerValidation(t *testing.T) {
	mgr := NewWgBinManager("", "")

	if err := mgr.StartInterface(nil); err == nil {
		t.Fatal("nil config should fail")
	}

	cfg := &wgconfig.InterfaceConfig{Name: "wg0"}
	if err := mgr.StartInterface(cfg); err == nil {
		t.Fatal("missing wgbin should fail")
	}
}

func TestWgBinManagerDuplicateStart(t *testing.T) {
	mgr := NewWgBinManager(os.Args[0], "")
	mgr.newInstance = func(name, bin string) *WgBinInstance {
		inst := NewWgBinInstance(name, bin)
		inst.BinArgs = []string{"-test.run=TestWgBinHelperProcess", "--"}
		inst.Env = []string{"WG_HELPER_PROCESS=1"}
		return inst
	}
	mgr.newUAPI = func(iface string) (*UAPIClient, error) {
		return NewUAPIClientWithBackend(iface, &mockBackend{})
	}
	cfg := &wgconfig.InterfaceConfig{Name: "sleep", WgBin: os.Args[0]}

	if err := mgr.StartInterface(cfg); err != nil {
		t.Fatalf("first start failed: %v", err)
	}
	defer mgr.StopAll()

	if err := mgr.StartInterface(cfg); err == nil {
		t.Fatal("second start should fail")
	}
}

func TestWgBinManagerAutoCleanupOnExit(t *testing.T) {
	mgr := NewWgBinManager(os.Args[0], "")
	mgr.newInstance = func(name, bin string) *WgBinInstance {
		inst := NewWgBinInstance(name, bin)
		inst.BinArgs = []string{"-test.run=TestWgBinHelperProcess", "--"}
		inst.Env = []string{"WG_HELPER_PROCESS=1"}
		return inst
	}
	mgr.newUAPI = func(iface string) (*UAPIClient, error) {
		return NewUAPIClientWithBackend(iface, &mockBackend{})
	}
	cfg := &wgconfig.InterfaceConfig{Name: "exit3", WgBin: os.Args[0]}

	if err := mgr.StartInterface(cfg); err != nil {
		t.Fatalf("start failed: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		if len(mgr.ListInterfaces()) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("instance should be auto-cleaned after process exit")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
