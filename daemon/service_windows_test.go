//go:build windows

package daemon

import (
	"context"
	"testing"

	"golang.org/x/sys/windows/svc"
)

type shutdownAwareRunner struct {
	daemonRunner
	systemShutdowns int
}

func (r *shutdownAwareRunner) ShutdownForSystem(context.Context) error {
	r.systemShutdowns++
	return nil
}

func TestWindowsServiceUsesSystemShutdownPath(t *testing.T) {
	runner := &shutdownAwareRunner{}
	handler := &windowsServiceHandler{service: runner}
	requests := make(chan svc.ChangeRequest, 1)
	changes := make(chan svc.Status, 4)
	requests <- svc.ChangeRequest{Cmd: svc.Shutdown}
	close(requests)

	handler.Execute(nil, requests, changes)
	if runner.systemShutdowns != 1 {
		t.Fatal("SCM shutdown should use the system shutdown path")
	}
	if runner.stopped != 0 {
		t.Fatal("ordinary stop path should not run for SCM shutdown")
	}
}
