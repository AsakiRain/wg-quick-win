package wireguard

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestExecuteHookReplaceIface(t *testing.T) {
	var cmd string
	if runtime.GOOS == "windows" {
		cmd = "if \"%i\"==\"wg0\" (exit /b 0) else (exit /b 1)"
	} else {
		cmd = "[ \"%i\" = \"wg0\" ]"
	}

	err := ExecuteHook([]string{cmd}, "wg0")
	if err != nil {
		t.Fatalf("ExecuteHook failed: %v", err)
	}
}

func TestExecuteHookFailure(t *testing.T) {
	err := ExecuteHook([]string{"this-command-should-not-exist-12345"}, "wg0")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestExecuteHookTimeout(t *testing.T) {
	cmd := longRunningCommand()
	err := ExecuteHookWithTimeout([]string{cmd}, "wg0", 100*time.Millisecond)
	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "deadline") &&
		!errors.Is(err, os.ErrDeadlineExceeded) &&
		!errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline related error, got: %v", err)
	}
}

func longRunningCommand() string {
	if runtime.GOOS == "windows" {
		return "ping 127.0.0.1 -n 6 >nul"
	}
	return "sleep 3"
}
