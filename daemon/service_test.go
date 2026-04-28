package daemon

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
)

type mockComponent struct {
	startErr error
	stopErr  error
	started  atomic.Int32
	stopped  atomic.Int32
}

func (m *mockComponent) Start(ctx context.Context) error {
	if m.startErr != nil {
		return m.startErr
	}
	m.started.Add(1)
	return nil
}

func (m *mockComponent) Stop(ctx context.Context) error {
	if m.stopErr != nil {
		return m.stopErr
	}
	m.stopped.Add(1)
	return nil
}

func TestServiceStartStop(t *testing.T) {
	mc := &mockComponent{}
	s := NewService(mc)

	if s.State() != StateStopped {
		t.Fatal("initial state should be stopped")
	}
	if err := s.Start(context.Background()); err != nil {
		t.Fatalf("start failed: %v", err)
	}
	if s.State() != StateRunning {
		t.Fatal("state should be running")
	}
	if mc.started.Load() != 1 {
		t.Fatal("component start should be called once")
	}

	if err := s.Stop(context.Background()); err != nil {
		t.Fatalf("stop failed: %v", err)
	}
	if s.State() != StateStopped {
		t.Fatal("state should be stopped")
	}
	if mc.stopped.Load() != 1 {
		t.Fatal("component stop should be called once")
	}
}

func TestServiceStartTwice(t *testing.T) {
	s := NewService(&mockComponent{})
	if err := s.Start(context.Background()); err != nil {
		t.Fatalf("first start failed: %v", err)
	}
	if err := s.Start(context.Background()); err == nil {
		t.Fatal("second start should fail")
	}
}

func TestServiceStartError(t *testing.T) {
	s := NewService(&mockComponent{startErr: errors.New("boom")})
	if err := s.Start(context.Background()); err == nil {
		t.Fatal("start should fail")
	}
	if s.State() != StateStopped {
		t.Fatal("state should remain stopped")
	}
}

func TestServiceStopIdempotent(t *testing.T) {
	s := NewService(&mockComponent{})
	if err := s.Stop(context.Background()); err != nil {
		t.Fatalf("stop on stopped service should not fail: %v", err)
	}
}
