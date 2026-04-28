package daemon

import (
	"context"
	"fmt"

	"github.com/wg-quick-win/wg-quick-win/wgconfig"
)

// Runner 统一抽象可运行组件。
type Runner interface {
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
}

// BootStarter 抽象开机启动器。
type BootStarter interface {
	Run() error
}

// Daemon 协调服务与开机启动逻辑。
type Daemon struct {
	service     Runner
	bootStarter BootStarter
}

// NewDaemon 创建守护进程协调器。
func NewDaemon(service Runner, bootStarter BootStarter) *Daemon {
	return &Daemon{service: service, bootStarter: bootStarter}
}

// Run 启动主流程：先执行开机启动，再启动服务。
func (d *Daemon) Run(ctx context.Context) error {
	if d == nil {
		return fmt.Errorf("daemon is nil")
	}
	if d.bootStarter != nil {
		if err := d.bootStarter.Run(); err != nil {
			return fmt.Errorf("boot starter failed: %w", err)
		}
	}
	if d.service == nil {
		return fmt.Errorf("service is nil")
	}
	if err := d.service.Start(ctx); err != nil {
		return fmt.Errorf("service start failed: %w", err)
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
	if err := d.service.Stop(ctx); err != nil {
		return fmt.Errorf("service stop failed: %w", err)
	}
	return nil
}

type autoStarter struct {
	cfg     *wgconfig.GlobalConfig
	starter InterfaceStarter
}

func (a *autoStarter) Run() error {
	return StartOnBoot(a.cfg, a.starter)
}

// BuildDaemon 基于 Runtime 构建守护进程。
func BuildDaemon(rt *Runtime) (*Daemon, error) {
	if rt == nil {
		return nil, fmt.Errorf("runtime is nil")
	}

	svc := NewService(nil)
	bs := &autoStarter{cfg: rt.Config, starter: rt.WgManager}
	return NewDaemon(svc, bs), nil
}
