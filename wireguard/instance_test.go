package wireguard

import (
	"context"
	"errors"
	"os"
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
	default:
		os.Exit(0)
	}
}
