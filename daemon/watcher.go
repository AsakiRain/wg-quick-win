package daemon

import (
	"context"
	"errors"
	"time"

	"github.com/wg-quick-win/wg-quick-win/wgconfig"
)

const defaultWatchInterval = 5 * time.Second

// InterfaceSetUpdater applies a freshly scanned interface config set.
type InterfaceSetUpdater interface {
	SetInterfaces(configs map[string]*wgconfig.InterfaceConfig) error
}

// InterfaceWatcher polls the interface config directory and updates a consumer.
type InterfaceWatcher struct {
	configDir string
	interval  time.Duration
	updater   InterfaceSetUpdater

	cancel context.CancelFunc
	done   chan struct{}
}

// NewInterfaceWatcher creates a config directory watcher.
func NewInterfaceWatcher(configDir string, interval time.Duration, updater InterfaceSetUpdater) (*InterfaceWatcher, error) {
	if configDir == "" {
		return nil, errors.New("config dir is required")
	}
	if updater == nil {
		return nil, errors.New("updater is required")
	}
	if interval <= 0 {
		interval = defaultWatchInterval
	}
	return &InterfaceWatcher{configDir: configDir, interval: interval, updater: updater, done: make(chan struct{})}, nil
}

// Sync scans the directory once and applies the result.
func (w *InterfaceWatcher) Sync() error {
	if w == nil {
		return errors.New("interface watcher is nil")
	}
	configs, err := wgconfig.ScanInterfaceConfigs(w.configDir)
	if err != nil {
		return err
	}
	return w.updater.SetInterfaces(configs)
}

// Start begins polling.
func (w *InterfaceWatcher) Start(ctx context.Context) error {
	if w == nil {
		return errors.New("interface watcher is nil")
	}
	runCtx, cancel := context.WithCancel(ctx)
	w.cancel = cancel
	w.done = make(chan struct{})
	go func() {
		defer close(w.done)
		ticker := time.NewTicker(w.interval)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				_ = w.Sync()
			}
		}
	}()
	return nil
}

// Stop stops polling.
func (w *InterfaceWatcher) Stop(ctx context.Context) error {
	if w == nil {
		return nil
	}
	if w.cancel != nil {
		w.cancel()
	}
	select {
	case <-w.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
