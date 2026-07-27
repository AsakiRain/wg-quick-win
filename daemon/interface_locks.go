package daemon

import (
	"fmt"
	"sync"

	"github.com/wg-quick-win/wg-quick-win/wgconfig"
	"github.com/wg-quick-win/wg-quick-win/wireguard"
)

// InterfaceLocks serializes mutating operations per interface.
type InterfaceLocks struct {
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func NewInterfaceLocks() *InterfaceLocks {
	return &InterfaceLocks{locks: make(map[string]*sync.Mutex)}
}

func (l *InterfaceLocks) WithInterfaceLock(name string, fn func() error) error {
	if l == nil || name == "" {
		return fn()
	}
	lock := l.lockFor(name)
	lock.Lock()
	defer lock.Unlock()
	return fn()
}

func (l *InterfaceLocks) lockFor(name string) *sync.Mutex {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.locks == nil {
		l.locks = make(map[string]*sync.Mutex)
	}
	lock := l.locks[name]
	if lock == nil {
		lock = &sync.Mutex{}
		l.locks[name] = lock
	}
	return lock
}

type interfaceOperationLocker interface {
	WithInterfaceLock(name string, fn func() error) error
}

type lockedStarter struct {
	starter InterfaceStarter
	locks   interfaceOperationLocker
}

func newLockedStarter(starter InterfaceStarter, locks interfaceOperationLocker) InterfaceStarter {
	if starter == nil || locks == nil {
		return starter
	}
	return &lockedStarter{starter: starter, locks: locks}
}

func (s *lockedStarter) StartInterface(cfg *wgconfig.InterfaceConfig) error {
	name := ""
	if cfg != nil {
		name = cfg.Name
	}
	return s.locks.WithInterfaceLock(name, func() error {
		return s.starter.StartInterface(cfg)
	})
}

func (s *lockedStarter) StartInterfaceWithProgress(cfg *wgconfig.InterfaceConfig, progress func(format string, args ...any)) error {
	name := ""
	if cfg != nil {
		name = cfg.Name
	}
	return s.locks.WithInterfaceLock(name, func() error {
		if starter, ok := s.starter.(progressInterfaceStarter); ok {
			return starter.StartInterfaceWithProgress(cfg, progress)
		}
		return s.starter.StartInterface(cfg)
	})
}

func (s *lockedStarter) PreflightInterface(cfg *wgconfig.InterfaceConfig) error {
	if starter, ok := s.starter.(preflightInterfaceStarter); ok {
		return starter.PreflightInterface(cfg)
	}
	return nil
}

func (s *lockedStarter) GetStatus(name string) (*wireguard.Status, error) {
	checker, ok := s.starter.(interfaceStatusChecker)
	if !ok {
		return nil, fmt.Errorf("interface status checker is unavailable")
	}
	return checker.GetStatus(name)
}
