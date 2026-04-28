package daemon

import (
	"context"
	"errors"
	"testing"

	"github.com/wg-quick-win/wg-quick-win/wgconfig"
)

type daemonRunner struct {
	startErr error
	stopErr  error
	started  int
	stopped  int
}

func (f *daemonRunner) Start(ctx context.Context) error {
	if f.startErr != nil {
		return f.startErr
	}
	f.started++
	return nil
}

func (f *daemonRunner) Stop(ctx context.Context) error {
	if f.stopErr != nil {
		return f.stopErr
	}
	f.stopped++
	return nil
}

type fakeBoot struct {
	err   error
	calls int
}

func (f *fakeBoot) Run() error {
	f.calls++
	return f.err
}

func TestDaemonRunShutdown(t *testing.T) {
	r := &daemonRunner{}
	b := &fakeBoot{}
	d := NewDaemon(r, b)

	if err := d.Run(context.Background()); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if b.calls != 1 || r.started != 1 {
		t.Fatal("boot and service start should be called once")
	}

	if err := d.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown failed: %v", err)
	}
	if r.stopped != 1 {
		t.Fatal("service stop should be called once")
	}
}

func TestDaemonRunErrors(t *testing.T) {
	d := NewDaemon(nil, nil)
	if err := d.Run(context.Background()); err == nil {
		t.Fatal("nil service should fail")
	}

	r := &daemonRunner{startErr: errors.New("boom")}
	d = NewDaemon(r, nil)
	if err := d.Run(context.Background()); err == nil {
		t.Fatal("start error should be returned")
	}

	r = &daemonRunner{}
	b := &fakeBoot{err: errors.New("boot")}
	d = NewDaemon(r, b)
	if err := d.Run(context.Background()); err == nil {
		t.Fatal("boot error should be returned")
	}
}

func TestBuildDaemon(t *testing.T) {
	rt := &Runtime{Config: wgconfig.DefaultGlobalConfig(), WgManager: nil}
	d, err := BuildDaemon(rt)
	if err != nil {
		t.Fatalf("build daemon failed: %v", err)
	}
	if d == nil {
		t.Fatal("daemon should not be nil")
	}
}
