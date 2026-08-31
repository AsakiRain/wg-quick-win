package wireguard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWgBinInstanceStartStop(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "interrupted")
	ready := filepath.Join(dir, "ready")
	inst := NewWgBinInstance("sleep", os.Args[0])
	inst.interrupt = func(proc *os.Process) error {
		err := interruptWgBinProcess(proc)
		if err != nil {
			t.Logf("graceful interrupt failed: %v", err)
		}
		return err
	}
	inst.BinArgs = []string{"-test.run=TestWgBinHelperProcess", "--"}
	inst.Env = []string{"WG_HELPER_PROCESS=1", "WG_INTERRUPT_MARKER=" + marker, "WG_INTERRUPT_READY=" + ready}

	if err := inst.Start(context.Background()); err != nil {
		t.Fatalf("start failed: %v", err)
	}
	if !inst.IsRunning() {
		t.Fatal("instance should be running")
	}
	waitForTestFile(t, ready, 2*time.Second)

	if err := inst.Stop(2 * time.Second); err != nil {
		t.Fatalf("stop failed: %v", err)
	}
	if err := inst.Wait(); err != nil {
		t.Fatalf("wait should return nil after stop: %v", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("helper did not handle the graceful interrupt: %v", err)
	}
}

func TestWgBinInstanceStopForcesExitAfterGracePeriod(t *testing.T) {
	dir := t.TempDir()
	ready := filepath.Join(dir, "ready")
	inst := NewWgBinInstance("sleep", os.Args[0])
	inst.BinArgs = []string{"-test.run=TestWgBinHelperProcess", "--"}
	inst.Env = []string{"WG_HELPER_PROCESS=1", "WG_INTERRUPT_READY=" + ready}
	inst.interrupt = func(*os.Process) error { return nil }

	if err := inst.Start(context.Background()); err != nil {
		t.Fatalf("start failed: %v", err)
	}
	waitForTestFile(t, ready, 2*time.Second)

	started := time.Now()
	if err := inst.Stop(100 * time.Millisecond); err != nil {
		t.Fatalf("stop failed: %v", err)
	}
	elapsed := time.Since(started)
	if elapsed < 80*time.Millisecond {
		t.Fatalf("process was killed before the graceful timeout elapsed: %v", elapsed)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("forced fallback took too long: %v", elapsed)
	}
}

func waitForTestFile(t *testing.T, path string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", path)
		}
		time.Sleep(10 * time.Millisecond)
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

	resolved, workDir, env, err := prepareWgBinLaunch(bin, nil, "", true)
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

func TestPrepareWgBinLaunchWireGuardMixUsesConfiguredWintun(t *testing.T) {
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	wintunDir := filepath.Join(dir, "driver")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatalf("create bin dir failed: %v", err)
	}
	if err := os.MkdirAll(wintunDir, 0755); err != nil {
		t.Fatalf("create wintun dir failed: %v", err)
	}
	bin := filepath.Join(binDir, "wireguard-mix.exe")
	if err := os.WriteFile(bin, []byte("fake"), 0644); err != nil {
		t.Fatalf("write fake bin failed: %v", err)
	}
	wintun := filepath.Join(wintunDir, "wintun.dll")
	if err := os.WriteFile(wintun, []byte("fake"), 0644); err != nil {
		t.Fatalf("write fake wintun failed: %v", err)
	}

	_, _, env, err := prepareWgBinLaunch(bin, nil, wintun, true)
	if err != nil {
		t.Fatalf("prepare launch failed: %v", err)
	}

	pathValue := ""
	for _, item := range env {
		if strings.HasPrefix(strings.ToUpper(item), "PATH=") {
			pathValue = strings.SplitN(item, "=", 2)[1]
			break
		}
	}
	if !strings.HasPrefix(strings.ToLower(pathValue), strings.ToLower(wintunDir)) {
		t.Fatalf("configured wintun dir should be prepended to PATH: %s", pathValue)
	}
	copied, err := os.ReadFile(filepath.Join(binDir, "wintun.dll"))
	if err != nil {
		t.Fatalf("configured wintun should be copied into WgBin application dir: %v", err)
	}
	if string(copied) != "fake" {
		t.Fatalf("unexpected copied wintun content: %q", string(copied))
	}
}

func TestPrepareWgBinLaunchReplacesStaleApplicationWintun(t *testing.T) {
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	wintunDir := filepath.Join(dir, "driver")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatalf("create bin dir failed: %v", err)
	}
	if err := os.MkdirAll(wintunDir, 0755); err != nil {
		t.Fatalf("create wintun dir failed: %v", err)
	}
	bin := filepath.Join(binDir, "wireguard-mix.exe")
	if err := os.WriteFile(bin, []byte("fake"), 0644); err != nil {
		t.Fatalf("write fake bin failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "wintun.dll"), []byte("old"), 0644); err != nil {
		t.Fatalf("write stale app wintun failed: %v", err)
	}
	wintun := filepath.Join(wintunDir, "wintun.dll")
	if err := os.WriteFile(wintun, []byte("new"), 0644); err != nil {
		t.Fatalf("write configured wintun failed: %v", err)
	}

	_, _, _, err := prepareWgBinLaunch(bin, nil, wintun, true)
	if err != nil {
		t.Fatalf("prepare launch failed: %v", err)
	}

	copied, err := os.ReadFile(filepath.Join(binDir, "wintun.dll"))
	if err != nil {
		t.Fatalf("read app wintun failed: %v", err)
	}
	if string(copied) != "new" {
		t.Fatalf("stale app wintun should be replaced, got %q", string(copied))
	}
}

func TestPrepareWgBinLaunchWireGuardMixFailsConfiguredMissingWintun(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "wireguard-mix.exe")
	if err := os.WriteFile(bin, []byte("fake"), 0644); err != nil {
		t.Fatalf("write fake bin failed: %v", err)
	}

	_, _, _, err := prepareWgBinLaunch(bin, nil, filepath.Join(dir, "missing", "wintun.dll"), true)
	if err == nil {
		t.Fatal("configured missing wintun should fail")
	}
	if !strings.Contains(err.Error(), "userspace WgBin 需要 wintun.dll，找不到:") {
		t.Fatalf("missing wintun error should be concise, got %v", err)
	}
}

func TestPrepareWgBinLaunchMissingExecutable(t *testing.T) {
	if _, _, _, err := prepareWgBinLaunch(filepath.Join(t.TempDir(), "missing.exe"), nil, "", false); err == nil {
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
		term := make(chan os.Signal, 1)
		signal.Notify(term, os.Interrupt)
		defer signal.Stop(term)
		if ready := os.Getenv("WG_INTERRUPT_READY"); ready != "" {
			if err := os.WriteFile(ready, []byte("ready"), 0644); err != nil {
				os.Exit(4)
			}
		}
		select {
		case <-term:
			if marker := os.Getenv("WG_INTERRUPT_MARKER"); marker != "" {
				if err := os.WriteFile(marker, []byte("interrupted"), 0644); err != nil {
					os.Exit(4)
				}
			}
		case <-time.After(30 * time.Second):
		}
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
