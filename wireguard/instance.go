package wireguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"sync"
	"time"
)

// WgBinInstance 表示一个用户态 WireGuard 二进制实例。
type WgBinInstance struct {
	InterfaceName string
	BinPath       string
	Process       *os.Process
	UAPIConn      net.Conn
	Cancel        context.CancelFunc
	ExitChan      chan error

	BinArgs []string
	Env     []string

	mu            sync.RWMutex
	cmd           *exec.Cmd
	exited        chan struct{}
	exitErr       error
	stopRequested bool
}

// NewWgBinInstance 创建实例。
func NewWgBinInstance(interfaceName, binPath string) *WgBinInstance {
	return &WgBinInstance{
		InterfaceName: interfaceName,
		BinPath:       binPath,
		ExitChan:      make(chan error, 1),
		exited:        make(chan struct{}),
	}
}

// Start 启动 WgBin 进程。
func (i *WgBinInstance) Start(ctx context.Context) error {
	i.mu.Lock()
	defer i.mu.Unlock()

	if i.InterfaceName == "" {
		return errors.New("interface name is required")
	}
	if i.BinPath == "" {
		return errors.New("wgbin path is required")
	}
	if i.cmd != nil {
		return fmt.Errorf("instance %s already started", i.InterfaceName)
	}

	childCtx, cancel := context.WithCancel(ctx)
	args := make([]string, 0, len(i.BinArgs)+1)
	args = append(args, i.BinArgs...)
	args = append(args, i.InterfaceName)

	cmd := exec.CommandContext(childCtx, i.BinPath, args...)
	if len(i.Env) > 0 {
		cmd.Env = append(os.Environ(), i.Env...)
	}

	if err := cmd.Start(); err != nil {
		cancel()
		return fmt.Errorf("start wgbin failed: %w", err)
	}

	i.Cancel = cancel
	i.cmd = cmd
	i.Process = cmd.Process
	i.stopRequested = false
	i.exitErr = nil
	i.ExitChan = make(chan error, 1)
	i.exited = make(chan struct{})

	go i.waitLoop()
	return nil
}

func (i *WgBinInstance) waitLoop() {
	err := i.cmd.Wait()

	i.mu.Lock()
	i.exitErr = err
	stopRequested := i.stopRequested
	i.Process = nil
	i.cmd = nil
	if i.UAPIConn != nil {
		_ = i.UAPIConn.Close()
		i.UAPIConn = nil
	}
	i.mu.Unlock()

	if stopRequested {
		err = nil
	}
	i.ExitChan <- err
	close(i.ExitChan)
	close(i.exited)
}

// Stop 优雅停止实例；超时后强制结束。
func (i *WgBinInstance) Stop(timeout time.Duration) error {
	i.mu.Lock()
	if i.cmd == nil {
		i.mu.Unlock()
		return nil
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	i.stopRequested = true
	cancel := i.Cancel
	proc := i.Process
	exited := i.exited
	i.mu.Unlock()

	if cancel != nil {
		cancel()
	}

	select {
	case <-exited:
		return nil
	case <-time.After(timeout):
		if proc != nil {
			_ = proc.Kill()
		}
		<-exited
		return nil
	}
}

// Wait 等待实例退出。
func (i *WgBinInstance) Wait() error {
	i.mu.RLock()
	exited := i.exited
	i.mu.RUnlock()

	if exited == nil {
		return nil
	}
	<-exited

	i.mu.RLock()
	defer i.mu.RUnlock()
	if i.stopRequested {
		return nil
	}
	return i.exitErr
}

// IsRunning 返回实例是否仍在运行。
func (i *WgBinInstance) IsRunning() bool {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return i.cmd != nil && i.Process != nil
}
