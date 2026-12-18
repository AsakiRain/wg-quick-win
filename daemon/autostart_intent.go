package daemon

import (
	"errors"
	"sync"

	"github.com/wg-quick-win/wg-quick-win/wgconfig"
	"github.com/wg-quick-win/wg-quick-win/wireguard"
)

var errAutoStartSuppressed = errors.New("automatic start suppressed by manual down")

// AutoStartIntents records explicit interface choices for the lifetime of the
// service process. A service restart intentionally resets the choices so boot
// policy is evaluated again.
type AutoStartIntents struct {
	mu         sync.RWMutex
	suppressed map[string]struct{}
}

func NewAutoStartIntents() *AutoStartIntents {
	return &AutoStartIntents{suppressed: make(map[string]struct{})}
}

func (s *AutoStartIntents) Suppress(name string) {
	if s == nil || name == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.suppressed == nil {
		s.suppressed = make(map[string]struct{})
	}
	s.suppressed[name] = struct{}{}
}

func (s *AutoStartIntents) Allow(name string) {
	if s == nil || name == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.suppressed, name)
}

func (s *AutoStartIntents) IsSuppressed(name string) bool {
	if s == nil || name == "" {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.suppressed[name]
	return ok
}

// autoStartIntentStarter performs the suppression check while holding the same
// per-interface lock used by IPC down/up operations. This closes the race where
// a scan observes an interface just before a manual down completes.
type autoStartIntentStarter struct {
	starter InterfaceStarter
	locks   interfaceOperationLocker
	intents *AutoStartIntents
}

func newAutoStartIntentStarter(starter InterfaceStarter, locks interfaceOperationLocker, intents *AutoStartIntents) InterfaceStarter {
	if starter == nil || intents == nil {
		return newLockedStarter(starter, locks)
	}
	return &autoStartIntentStarter{starter: starter, locks: locks, intents: intents}
}

func (s *autoStartIntentStarter) StartInterface(cfg *wgconfig.InterfaceConfig) error {
	return s.withLock(cfg, func() error { return s.starter.StartInterface(cfg) })
}

func (s *autoStartIntentStarter) StartInterfaceWithProgress(cfg *wgconfig.InterfaceConfig, progress func(format string, args ...any)) error {
	return s.withLock(cfg, func() error {
		if starter, ok := s.starter.(progressInterfaceStarter); ok {
			return starter.StartInterfaceWithProgress(cfg, progress)
		}
		return s.starter.StartInterface(cfg)
	})
}

func (s *autoStartIntentStarter) withLock(cfg *wgconfig.InterfaceConfig, start func() error) error {
	name := ""
	if cfg != nil {
		name = cfg.Name
	}
	checkAndStart := func() error {
		if s.intents.IsSuppressed(name) {
			return errAutoStartSuppressed
		}
		return start()
	}
	if s.locks == nil {
		return checkAndStart()
	}
	return s.locks.WithInterfaceLock(name, checkAndStart)
}

func (s *autoStartIntentStarter) PreflightInterface(cfg *wgconfig.InterfaceConfig) error {
	if starter, ok := s.starter.(preflightInterfaceStarter); ok {
		return starter.PreflightInterface(cfg)
	}
	return nil
}

func (s *autoStartIntentStarter) GetStatus(name string) (*wireguard.Status, error) {
	checker, ok := s.starter.(interfaceStatusChecker)
	if !ok {
		return nil, errors.New("interface status checker is unavailable")
	}
	return checker.GetStatus(name)
}
