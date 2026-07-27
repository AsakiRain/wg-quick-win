package daemon

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/wg-quick-win/wg-quick-win/ipc"
	"github.com/wg-quick-win/wg-quick-win/wgconfig"
)

// Runner 统一抽象可运行组件。
type Runner interface {
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
}

// BootStarter 抽象开机启动器。
type BootStarter interface {
	Run(ctx context.Context) error
}

// Daemon 协调服务与开机启动逻辑。
type Daemon struct {
	service     Runner
	bootStarter BootStarter
	bootCancel  context.CancelFunc
}

// NewDaemon 创建守护进程协调器。
func NewDaemon(service Runner, bootStarter BootStarter) *Daemon {
	return &Daemon{service: service, bootStarter: bootStarter}
}

// Start lets Daemon be hosted directly by platform service wrappers.
func (d *Daemon) Start(ctx context.Context) error {
	return d.Run(ctx)
}

// Stop lets Daemon be hosted directly by platform service wrappers.
func (d *Daemon) Stop(ctx context.Context) error {
	return d.Shutdown(ctx)
}

// Run starts the service first so IPC is available immediately, then runs
// start_on_boot in the background. Boot failures are logged by the boot starter
// and must not make the Windows service look unavailable.
func (d *Daemon) Run(ctx context.Context) error {
	if d == nil {
		return fmt.Errorf("daemon is nil")
	}
	if d.service == nil {
		return fmt.Errorf("service is nil")
	}
	if err := d.service.Start(ctx); err != nil {
		return fmt.Errorf("service start failed: %w", err)
	}
	if d.bootStarter != nil {
		bootCtx, cancel := context.WithCancel(ctx)
		d.bootCancel = cancel
		go func() {
			_ = d.bootStarter.Run(bootCtx)
		}()
	}
	return nil
}

// Shutdown 优雅停止服务。
func (d *Daemon) Shutdown(ctx context.Context) error {
	if d == nil {
		return nil
	}
	if d.service == nil {
		return nil
	}
	if d.bootCancel != nil {
		d.bootCancel()
	}
	if err := d.service.Stop(ctx); err != nil {
		return fmt.Errorf("service stop failed: %w", err)
	}
	return nil
}

type autoStarter struct {
	cfg      *wgconfig.GlobalConfig
	starter  InterfaceStarter
	reporter AutoStartReporter
}

func (a *autoStarter) Run(ctx context.Context) error {
	err := StartOnBootMonitor(ctx, a.cfg, a.starter, a.reporter)
	if err != nil {
		reportAutoStart(a.reporter, "开机启动流程失败 error=%v", err)
	}
	return err
}

// BuildDaemon 基于 Runtime 构建守护进程。
func BuildDaemon(rt *Runtime) (*Daemon, error) {
	if rt == nil {
		return nil, fmt.Errorf("runtime is nil")
	}

	component, err := buildServiceComponent(rt)
	if err != nil {
		return nil, err
	}
	svc := NewService(component)
	starter := newLockedStarter(newResolvingStarter(rt.Resolver, rt.WgManager), rt.InterfaceLocks)
	bs := &autoStarter{cfg: rt.Config, starter: starter, reporter: runtimeAutoStartReporter(rt)}
	return NewDaemon(svc, bs), nil
}

func runtimeAutoStartReporter(rt *Runtime) AutoStartReporter {
	if rt == nil || rt.Logger == nil {
		return nil
	}
	return func(format string, args ...any) {
		rt.Logger.Infof(format, args...)
		syncLogger(rt.Logger, rt.LogFlush)
	}
}

type ddnsServiceComponent struct {
	rt      *Runtime
	monitor *DDNSMonitor
	watcher *InterfaceWatcher
}

func buildServiceComponent(rt *Runtime) (Component, error) {
	if rt.Config == nil {
		return nil, fmt.Errorf("runtime config is nil")
	}
	var components []Component
	if rt.Config.DDNS.Enabled && rt.Resolver != nil && rt.WgManager != nil {
		components = append(components, &ddnsServiceComponent{rt: rt})
	}

	if rt.NewIPCListener != nil && rt.WgManager != nil {
		handler, err := NewIPCHandler(rt)
		if err != nil {
			return nil, err
		}
		components = append(components, newIPCServerComponent(rt.NewIPCListener, handler))
	}

	switch len(components) {
	case 0:
		return nil, nil
	case 1:
		return components[0], nil
	default:
		return componentGroup(components), nil
	}
}

func (c *ddnsServiceComponent) Start(ctx context.Context) error {
	monitor, err := NewDDNSMonitor(&c.rt.Config.DDNS, c.rt.Resolver, c.rt.WgManager)
	if err != nil {
		return err
	}
	monitor.SetInterfaceLocker(c.rt.InterfaceLocks)
	monitor.SetReporter(c.logDDNSResults)

	watcher, err := NewInterfaceWatcher(c.rt.Config.StartOnBoot.ConfigDir, defaultWatchInterval, monitor)
	if err != nil {
		return err
	}
	if err := watcher.Sync(); err != nil {
		return err
	}

	if err := monitor.Start(ctx); err != nil {
		return err
	}
	if err := watcher.Start(ctx); err != nil {
		_ = monitor.Stop(ctx)
		return err
	}
	c.monitor = monitor
	c.watcher = watcher
	c.logf("ddns monitor started interval=%s monitored_interfaces=%d", ddnsInterval(c.rt.Config.DDNS.Interval), len(monitor.snapshot()))
	return nil
}

func (c *ddnsServiceComponent) Stop(ctx context.Context) error {
	if c == nil {
		return nil
	}
	if c.watcher != nil {
		if err := c.watcher.Stop(ctx); err != nil {
			return err
		}
	}
	if c.monitor != nil {
		return c.monitor.Stop(ctx)
	}
	return nil
}

func (c *ddnsServiceComponent) logDDNSResults(results []DDNSCheckResult, err error) {
	status := formatDDNSResults(results)
	if err != nil {
		c.logf("ddns check completed with error: %s; %s", err, status)
		return
	}
	c.logf("ddns check completed: %s", status)
}

func (c *ddnsServiceComponent) logf(format string, args ...any) {
	if c != nil && c.rt != nil && c.rt.Logger != nil {
		c.rt.Logger.Infof(format, args...)
		syncLogger(c.rt.Logger, c.rt.LogFlush)
	}
}

func ddnsInterval(interval time.Duration) time.Duration {
	if interval <= 0 {
		return defaultDDNSInterval
	}
	return interval
}

type componentGroup []Component

func (g componentGroup) Start(ctx context.Context) error {
	started := make([]Component, 0, len(g))
	for _, component := range g {
		if component == nil {
			continue
		}
		if err := component.Start(ctx); err != nil {
			for i := len(started) - 1; i >= 0; i-- {
				_ = started[i].Stop(ctx)
			}
			return err
		}
		started = append(started, component)
	}
	return nil
}

func (g componentGroup) Stop(ctx context.Context) error {
	var err error
	for i := len(g) - 1; i >= 0; i-- {
		if g[i] == nil {
			continue
		}
		if stopErr := g[i].Stop(ctx); stopErr != nil && err == nil {
			err = stopErr
		}
	}
	return err
}

type ipcServerComponent struct {
	newListener func() (net.Listener, error)
	handler     ipc.Handler
	cancel      context.CancelFunc
	done        chan error
	listener    net.Listener
}

func newIPCServerComponent(newListener func() (net.Listener, error), handler ipc.Handler) *ipcServerComponent {
	return &ipcServerComponent{newListener: newListener, handler: handler}
}

func (c *ipcServerComponent) Start(ctx context.Context) error {
	listener, err := c.newListener()
	if err != nil {
		return err
	}

	server, err := ipc.NewServerWithValidator(listener, c.handler, ipc.DefaultConnValidator())
	if err != nil {
		_ = listener.Close()
		return err
	}

	runCtx, cancel := context.WithCancel(ctx)
	c.cancel = cancel
	c.listener = listener
	c.done = make(chan error, 1)
	go func() {
		c.done <- server.Serve(runCtx)
	}()
	return nil
}

func (c *ipcServerComponent) Stop(ctx context.Context) error {
	if c == nil {
		return nil
	}
	if c.cancel != nil {
		c.cancel()
	}
	if c.listener != nil {
		_ = c.listener.Close()
	}
	if c.done == nil {
		return nil
	}
	select {
	case err := <-c.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
