package wireguard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWgBinInstanceStartStop(t *testing.T) {
	inst := NewWgBinInstance("sleep", os.Args[0])
	inst.BinArgs = []string{"-test.run=TestWgBinHelperProcess", "--"}
	inst.Env = []string{"WG_HELPER_PROCESS=1"}

	if err := inst.Start(context.Background()); err != nil {
		t.Fatalf("start failed: %v", err)
	}
	if !inst.IsRunning() {
		t.Fatal("instance should be running")
	}

	if err := inst.Stop(2 * time.Second); err != nil {
		t.Fatalf("stop failed: %v", err)
	}
	if err := inst.Wait(); err != nil {
		t.Fatalf("wait should return nil after stop: %v", err)
	}
}

func TestWgBinInstanceWaitExitError(t *testing.T) {
	inst := NewWgBinInstance("exit3", os.Args[0])
	inst.BinArgs = []string{"-test.run=TestWgBinHelperProcess", "--"}
	inst.Env = []string{"WG_HELPER_PROCESS=1"}

	if err := inst.Start(context.Background()); err != nil {
		t.Fatalf("start failed: %v", err)
	}

	err := inst.Wait()
	if err == nil {
		t.Fatal("wait should return exit error")
	}
}

func TestWgBinInstanceWritesLogFile(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "iface.log")
	inst := NewWgBinInstance("print", os.Args[0])
	inst.BinArgs = []string{"-test.run=TestWgBinHelperProcess", "--"}
	inst.Env = []string{"WG_HELPER_PROCESS=1"}
	inst.LogFile = logFile

	if err := inst.Start(context.Background()); err != nil {
		t.Fatalf("start failed: %v", err)
	}
	if err := inst.Wait(); err != nil {
		t.Fatalf("wait failed: %v", err)
	}

	data, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read log file failed: %v", err)
	}
	text := string(data)
	if !strings.Contains(text, "stdout marker") || !strings.Contains(text, "stderr marker") {
		t.Fatalf("log file should contain stdout and stderr, got %q", text)
	}
}

func TestWgBinInstanceStartValidation(t *testing.T) {
	inst := NewWgBinInstance("", "")
	err := inst.Start(context.Background())
	if err == nil {
		t.Fatal("expected validation error")
	}
	if !errors.Is(err, context.Canceled) && !strings.Contains(strings.ToLower(err.Error()), "required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestPrepareWgBinLaunchWireGuardMixFindsWintun(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "wireguard-mix.exe")
	if err := os.WriteFile(bin, []byte("fake"), 0644); err != nil {
		t.Fatalf("write fake bin failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "wintun.dll"), []byte("fake"), 0644); err != nil {
		t.Fatalf("write fake wintun failed: %v", err)
	}

	resolved, workDir, env, err := prepareWgBinLaunch(bin, nil)
	if err != nil {
		t.Fatalf("prepare launch failed: %v", err)
	}
	if resolved != bin {
		t.Fatalf("unexpected resolved path: %s", resolved)
	}
	if workDir != dir {
		t.Fatalf("unexpected work dir: %s", workDir)
	}

	pathValue := ""
	for _, item := range env {
		if strings.HasPrefix(strings.ToUpper(item), "PATH=") {
			pathValue = strings.SplitN(item, "=", 2)[1]
			break
		}
	}
	if !strings.HasPrefix(strings.ToLower(pathValue), strings.ToLower(dir)) {
		t.Fatalf("wintun dir should be prepended to PATH: %s", pathValue)
	}
}

func TestPrepareWgBinLaunchMissingExecutable(t *testing.T) {
	if _, _, _, err := prepareWgBinLaunch(filepath.Join(t.TempDir(), "missing.exe"), nil); err == nil {
		t.Fatal("missing executable should fail")
	}
}

func TestWgBinHelperProcess(t *testing.T) {
	if os.Getenv("WG_HELPER_PROCESS") != "1" {
		return
	}

	mode := ""
	for idx, arg := range os.Args {
		if arg == "--" && idx+1 < len(os.Args) {
			mode = os.Args[idx+1]
			break
		}
	}

	switch mode {
	case "sleep":
		time.Sleep(30 * time.Second)
		os.Exit(0)
	case "exit3":
		os.Exit(3)
	case "print":
		fmt.Fprintln(os.Stdout, "stdout marker")
		fmt.Fprintln(os.Stderr, "stderr marker")
		os.Exit(0)
	default:
		os.Exit(0)
	}
}
