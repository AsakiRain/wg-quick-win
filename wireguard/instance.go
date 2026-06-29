package wireguard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

	BinArgs  []string
	Env      []string
	LogFile  string
	LogFlush bool

	mu            sync.RWMutex
	cmd           *exec.Cmd
	logFile       *os.File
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

	resolvedBin, workDir, env, err := prepareWgBinLaunch(i.BinPath, i.Env)
	if err != nil {
		cancel()
		return err
	}

	cmd := exec.CommandContext(childCtx, resolvedBin, args...)
	cmd.Dir = workDir
	if len(env) > 0 {
		cmd.Env = env
	}
	if i.LogFile != "" {
		if err := os.MkdirAll(filepath.Dir(i.LogFile), 0755); err != nil {
			cancel()
			return fmt.Errorf("create wgbin log dir failed: %w", err)
		}
		logFile, err := os.OpenFile(i.LogFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
		if err != nil {
			cancel()
			return fmt.Errorf("open wgbin log file failed: %w", err)
		}
		i.logFile = logFile
		var logWriter io.Writer = logFile
		if i.LogFlush {
			logWriter = &syncFileWriter{file: logFile}
		}
		cmd.Stdout = logWriter
		cmd.Stderr = logWriter
	}

	if err := cmd.Start(); err != nil {
		if i.logFile != nil {
			_ = i.logFile.Close()
			i.logFile = nil
		}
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

func prepareWgBinLaunch(binPath string, extraEnv []string) (resolvedBin, workDir string, env []string, err error) {
	resolvedBin, err = resolveExecutable(binPath)
	if err != nil {
		return "", "", nil, err
	}

	workDir = filepath.Dir(resolvedBin)
	if workDir == "." || workDir == "" {
		workDir, _ = os.Getwd()
	}

	env = append(os.Environ(), extraEnv...)
	if isWireGuardMix(resolvedBin) {
		wintunDir, err := findFileInSearchPath("wintun.dll", []string{workDir})
		if err != nil {
			return "", "", nil, fmt.Errorf("wireguard-mix requires wintun.dll: %w", err)
		}
		env = prependPath(env, wintunDir)
	}
	return resolvedBin, workDir, env, nil
}

func resolveExecutable(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("wgbin path is required")
	}
	if filepath.IsAbs(path) || strings.ContainsAny(path, `\/`) {
		abs, err := filepath.Abs(path)
		if err != nil {
			return "", err
		}
		info, err := os.Stat(abs)
		if err != nil {
			return "", fmt.Errorf("wgbin not found: %w", err)
		}
		if info.IsDir() {
			return "", fmt.Errorf("wgbin is a directory: %s", abs)
		}
		return abs, nil
	}
	found, err := exec.LookPath(path)
	if err != nil {
		return "", fmt.Errorf("wgbin %q not found in PATH: %w", path, err)
	}
	return found, nil
}

func isWireGuardMix(path string) bool {
	name := strings.ToLower(filepath.Base(path))
	return name == "wireguard-mix.exe" || name == "wireguard-mix"
}

func findFileInSearchPath(name string, first []string) (string, error) {
	var dirs []string
	dirs = append(dirs, first...)
	dirs = append(dirs, filepath.SplitList(os.Getenv("PATH"))...)
	dirs = append(dirs,
		filepath.Join(os.Getenv("ProgramFiles"), "WireGuard"),
		filepath.Join(os.Getenv("ProgramFiles(x86)"), "WireGuard"),
		filepath.Join(os.Getenv("SystemRoot"), "System32"),
	)

	seen := map[string]bool{}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		clean := filepath.Clean(dir)
		key := strings.ToLower(clean)
		if seen[key] {
			continue
		}
		seen[key] = true
		candidate := filepath.Join(clean, name)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return clean, nil
		}
	}
	return "", fmt.Errorf("%s not found", name)
}

func prependPath(env []string, dir string) []string {
	if dir == "" {
		return env
	}
	for i, item := range env {
		if strings.HasPrefix(strings.ToUpper(item), "PATH=") {
			parts := strings.SplitN(item, "=", 2)
			current := ""
			if len(parts) == 2 {
				current = parts[1]
			}
			env[i] = parts[0] + "=" + dir + string(os.PathListSeparator) + current
			return env
		}
	}
	return append(env, "PATH="+dir)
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
	if i.logFile != nil {
		_ = i.logFile.Close()
		i.logFile = nil
	}
	i.mu.Unlock()

	if stopRequested {
		err = nil
	}
	i.ExitChan <- err
	close(i.ExitChan)
	close(i.exited)
}

type syncFileWriter struct {
	mu   sync.Mutex
	file *os.File
}

func (w *syncFileWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	n, err := w.file.Write(p)
	if err != nil {
		return n, err
	}
	if syncErr := w.file.Sync(); syncErr != nil {
		return n, syncErr
	}
	return n, nil
}

// Stop 优雅停止实例；超时后强制结束。
func (i *WgBinInstance) Stop(timeout time.Duration) error {
	i.mu.Lock()
	if i.cmd == nil {
		proc := i.Process
		i.Process = nil
		i.mu.Unlock()
		if proc != nil {
			_ = proc.Kill()
			_ = proc.Release()
		}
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
	return i.Process != nil
}
