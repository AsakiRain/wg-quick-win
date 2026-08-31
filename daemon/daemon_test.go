package daemon

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wg-quick-win/wg-quick-win/wgconfig"
	"github.com/wg-quick-win/wg-quick-win/wireguard"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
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
	err     error
	calls   int
	done    chan struct{}
	waitCtx bool
}

func (f *fakeBoot) Run(ctx context.Context) error {
	f.calls++
	if f.done != nil {
		close(f.done)
	}
	if f.waitCtx {
		<-ctx.Done()
		return nil
	}
	return f.err
}

func TestDaemonRunShutdown(t *testing.T) {
	r := &daemonRunner{}
	b := &fakeBoot{done: make(chan struct{})}
	d := NewDaemon(r, b)

	if err := d.Run(context.Background()); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	waitBoot(t, b.done)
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

func TestDaemonShutdownCancelsBootStarter(t *testing.T) {
	r := &daemonRunner{}
	bootDone := make(chan struct{})
	b := BootStarterFunc(func(ctx context.Context) error {
		<-ctx.Done()
		close(bootDone)
		return nil
	})
	d := NewDaemon(r, b)

	if err := d.Run(context.Background()); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if err := d.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown failed: %v", err)
	}
	waitBoot(t, bootDone)
}

func TestDaemonSystemShutdownStopsInterfaces(t *testing.T) {
	r := &daemonRunner{}
	d := NewDaemon(r, nil)
	interfacesStopped := 0
	d.stopInterfacesOnShutdown = func() { interfacesStopped++ }

	if err := d.Run(context.Background()); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if err := d.ShutdownForSystem(context.Background()); err != nil {
		t.Fatalf("system shutdown failed: %v", err)
	}
	if r.stopped != 1 {
		t.Fatal("service should stop during system shutdown")
	}
	if interfacesStopped != 1 {
		t.Fatal("interfaces should always stop during system shutdown")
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
	b := &fakeBoot{err: errors.New("boot"), done: make(chan struct{})}
	d = NewDaemon(r, b)
	if err := d.Run(context.Background()); err != nil {
		t.Fatalf("boot error should not prevent service start: %v", err)
	}
	waitBoot(t, b.done)
	if r.started != 1 || b.calls != 1 {
		t.Fatal("service should start and boot should run in background")
	}
}

func TestDaemonStartsServiceBeforeBootCompletes(t *testing.T) {
	r := &daemonRunner{}
	bootStarted := make(chan struct{})
	releaseBoot := make(chan struct{})
	b := BootStarterFunc(func(ctx context.Context) error {
		close(bootStarted)
		<-releaseBoot
		return nil
	})
	d := NewDaemon(r, b)

	if err := d.Run(context.Background()); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	waitBoot(t, bootStarted)
	if r.started != 1 {
		t.Fatal("service should be started before boot completes")
	}
	close(releaseBoot)
}

type BootStarterFunc func(context.Context) error

func (f BootStarterFunc) Run(ctx context.Context) error {
	return f(ctx)
}

func waitBoot(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("boot starter did not run")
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

func TestBuildDaemonWithDDNSComponent(t *testing.T) {
	dir := t.TempDir()
	mustWriteDomainIface(t, filepath.Join(dir, "wg0.conf"), "peer.example.com")

	cfg := wgconfig.DefaultGlobalConfig()
	cfg.StartOnBoot.ConfigDir = dir
	cfg.DDNS.Enabled = true
	cfg.DDNS.Interval = time.Hour

	rt := &Runtime{
		Config:    cfg,
		Resolver:  &fakeResolver{ips: map[string][]net.IP{}},
		WgManager: wireguard.NewWgBinManager("wg.exe", dir),
	}
	d, err := BuildDaemon(rt)
	if err != nil {
		t.Fatalf("build daemon failed: %v", err)
	}

	svc, ok := d.service.(*Service)
	if !ok {
		t.Fatal("daemon service should be Service")
	}
	if svc.component == nil {
		t.Fatal("ddns component should be attached")
	}

	if err := svc.Start(context.Background()); err != nil {
		t.Fatalf("service start failed: %v", err)
	}
	if err := svc.Stop(context.Background()); err != nil {
		t.Fatalf("service stop failed: %v", err)
	}
}

func TestBuildDaemonHonorsStopInterfacesOnExitDuringSystemShutdown(t *testing.T) {
	for _, tc := range []struct {
		name string
		stop bool
	}{
		{name: "enabled", stop: true},
		{name: "disabled", stop: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := wgconfig.DefaultGlobalConfig()
			cfg.Service.StopInterfacesOnExit = tc.stop
			rt := &Runtime{
				Config:    cfg,
				WgManager: wireguard.NewWgBinManager("", t.TempDir()),
			}
			d, err := BuildDaemon(rt)
			if err != nil {
				t.Fatalf("build daemon failed: %v", err)
			}
			if got := d.stopInterfacesOnShutdown != nil; got != tc.stop {
				t.Fatalf("shutdown interface hook present=%v, want %v", got, tc.stop)
			}
		})
	}
}

func TestNetworkProfileReaperRunsPeriodicallyAndStops(t *testing.T) {
	called := make(chan struct{}, 2)
	component := &networkProfileReaperComponent{
		interval: 5 * time.Millisecond,
		reconcile: func() (wireguard.NetworkProfileReconcileResult, error) {
			called <- struct{}{}
			return wireguard.NetworkProfileReconcileResult{}, nil
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := component.Start(ctx); err != nil {
		t.Fatalf("start reaper failed: %v", err)
	}
	select {
	case <-called:
	case <-time.After(time.Second):
		t.Fatal("profile reaper did not run")
	}
	if err := component.Stop(context.Background()); err != nil {
		t.Fatalf("stop reaper failed: %v", err)
	}
	callsAfterStop := len(called)
	time.Sleep(20 * time.Millisecond)
	if len(called) != callsAfterStop {
		t.Fatal("profile reaper ran after stop")
	}
}

func mustWriteDomainIface(t *testing.T, path, host string) {
	t.Helper()
	privateKey, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatalf("generate private key failed: %v", err)
	}
	peerKey, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatalf("generate peer key failed: %v", err)
	}
	content := "[Interface]\nPrivateKey = " + privateKey.String() + "\nAddress = 10.0.0.1/24\n\n" +
		"[Peer]\nPublicKey = " + peerKey.PublicKey().String() + "\nEndpoint = " + host + ":51820\nAllowedIPs = 10.0.0.2/32\n"
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("write iface failed: %v", err)
	}
}
