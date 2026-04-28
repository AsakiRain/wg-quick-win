package daemon

import (
	"context"
	"errors"
	"sync"
)

// State 表示服务状态。
type State string

const (
	StateStopped State = "stopped"
	StateRunning State = "running"
)

// Component 抽象服务依赖组件（便于测试与后续集成）。
type Component interface {
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
}

// Service 服务主逻辑（平台无关骨架）。
type Service struct {
	mu        sync.RWMutex
	state     State
	component Component
	cancel    context.CancelFunc
	done      chan struct{}
}

// NewService 创建服务。
func NewService(component Component) *Service {
	return &Service{
		state:     StateStopped,
		component: component,
		done:      make(chan struct{}),
	}
}

// Start 启动服务。
func (s *Service) Start(parent context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.state == StateRunning {
		return errors.New("service already running")
	}

	ctx, cancel := context.WithCancel(parent)
	if s.component != nil {
		if err := s.component.Start(ctx); err != nil {
			cancel()
			return err
		}
	}

	s.cancel = cancel
	s.state = StateRunning
	s.done = make(chan struct{})
	return nil
}

// Stop 停止服务。
func (s *Service) Stop(parent context.Context) error {
	s.mu.Lock()
	if s.state == StateStopped {
		s.mu.Unlock()
		return nil
	}
	cancel := s.cancel
	s.state = StateStopped
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}

	if s.component != nil {
		if err := s.component.Stop(parent); err != nil {
			return err
		}
	}

	s.mu.Lock()
	select {
	case <-s.done:
	default:
		close(s.done)
	}
	s.mu.Unlock()
	return nil
}

// State 返回当前状态。
func (s *Service) State() State {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state
}

// Done 返回停止信号。
func (s *Service) Done() <-chan struct{} {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.done
}
