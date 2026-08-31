//go:build windows

package daemon

import (
	"context"

	"golang.org/x/sys/windows/svc"
)

// RunWindowsService 在 Windows SCM 下运行服务。
func RunWindowsService(s Runner) error {
	if s == nil {
		return nil
	}
	return svc.Run(serviceName, &windowsServiceHandler{service: s})
}

type windowsServiceHandler struct {
	service Runner
}

type systemShutdownRunner interface {
	ShutdownForSystem(context.Context) error
}

func (h *windowsServiceHandler) Execute(args []string, r <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	const accepted = svc.AcceptStop | svc.AcceptShutdown
	changes <- svc.Status{State: svc.StartPending}

	if err := h.service.Start(context.Background()); err != nil {
		changes <- svc.Status{State: svc.Stopped}
		return false, 1
	}
	changes <- svc.Status{State: svc.Running, Accepts: accepted}

	for c := range r {
		switch c.Cmd {
		case svc.Interrogate:
			changes <- c.CurrentStatus
		case svc.Stop:
			changes <- svc.Status{State: svc.StopPending}
			_ = h.service.Stop(context.Background())
			changes <- svc.Status{State: svc.Stopped}
			return false, 0
		case svc.Shutdown:
			changes <- svc.Status{State: svc.StopPending}
			if shutdowner, ok := h.service.(systemShutdownRunner); ok {
				_ = shutdowner.ShutdownForSystem(context.Background())
			} else {
				_ = h.service.Stop(context.Background())
			}
			changes <- svc.Status{State: svc.Stopped}
			return false, 0
		default:
			// ignore other commands
		}
	}

	_ = h.service.Stop(context.Background())
	changes <- svc.Status{State: svc.Stopped}
	return false, 0
}
