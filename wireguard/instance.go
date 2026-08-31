package wireguard

import (
	"context"
	"crypto/sha256"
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

	BinArgs       []string
	Env           []string
	Wintun        string
	RequireWintun bool
	LogFile       string
	LogFlush      bool

	mu            sync.RWMutex
	cmd           *exec.Cmd
	logFile       *os.File
	exited        chan struct{}
	exitErr       error
	stopRequested bool
	interrupt     func(*os.Process) error
}

// NewWgBinInstance 创建实例。
func NewWgBinInstance(interfaceName, binPath string) *WgBinInstance {
	return &WgBinInstance{
		InterfaceName: interfaceName,
		BinPath:       binPath,
		ExitChan:      make(chan error, 1),
		exited:        make(chan struct{}),
		interrupt:     interruptWgBinProcess,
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

	resolvedBin, workDir, env, err := i.prepareLaunch()
	if err != nil {
		return err
	}

	childCtx, cancel := context.WithCancel(ctx)
	args := make([]string, 0, len(i.BinArgs)+1)
	args = append(args, i.BinArgs...)
	args = append(args, i.InterfaceName)

	cmd := exec.CommandContext(childCtx, resolvedBin, args...)
	configureWgBinCommand(cmd)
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

func (i *WgBinInstance) CheckLaunch() error {
	_, _, _, err := i.prepareLaunch()
	return err
}

func (i *WgBinInstance) prepareLaunch() (resolvedBin, workDir string, env []string, err error) {
	return prepareWgBinLaunch(i.BinPath, i.Env, i.Wintun, i.RequireWintun)
}

func prepareWgBinLaunch(binPath string, extraEnv []string, wintunPath string, requireWintun bool) (resolvedBin, workDir string, env []string, err error) {
	resolvedBin, err = resolveExecutable(binPath)
	if err != nil {
		return "", "", nil, err
	}

	workDir = filepath.Dir(resolvedBin)
	if workDir == "." || workDir == "" {
		workDir, _ = os.Getwd()
	}

	env = append(os.Environ(), extraEnv...)
	if requireWintun {
		wintunDir, err := resolveWintunDir(wintunPath, []string{workDir})
		if err != nil {
			return "", "", nil, fmt.Errorf("userspace WgBin 需要 wintun.dll，%w", err)
		}
		if err := ensureWintunInApplicationDir(wintunDir, workDir); err != nil {
			return "", "", nil, err
		}
		env = prependPath(env, wintunDir)
	}
	return resolvedBin, workDir, env, nil
}

func resolveWintunDir(path string, first []string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return findFileInSearchPath("wintun.dll", first)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("找不到: %s", abs)
	}
	if info.IsDir() {
		candidate := filepath.Join(abs, "wintun.dll")
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
			return abs, nil
		}
		return "", fmt.Errorf("找不到: %s", candidate)
	}
	if !strings.EqualFold(filepath.Base(abs), "wintun.dll") {
		return "", fmt.Errorf("配置路径不是 wintun.dll: %s", abs)
	}
	return filepath.Dir(abs), nil
}

func ensureWintunInApplicationDir(wintunDir, appDir string) error {
	src := filepath.Join(wintunDir, "wintun.dll")
	dst := filepath.Join(appDir, "wintun.dll")
	if samePath(src, dst) {
		return nil
	}
	srcInfo, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("找不到: %s", src)
	}
	if srcInfo.IsDir() {
		return fmt.Errorf("wintun.dll 是目录: %s", src)
	}
	if dstInfo, err := os.Stat(dst); err == nil {
		if dstInfo.IsDir() {
			return fmt.Errorf("WgBin 目录中的 wintun.dll 是目录: %s", dst)
		}
		same, cmpErr := sameFileContent(src, dst)
		if cmpErr != nil {
			return cmpErr
		}
		if same {
			return nil
		}
	}
	input, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("打开 wintun.dll 失败: %w", err)
	}
	defer input.Close()
	if err := os.MkdirAll(appDir, 0755); err != nil {
		return fmt.Errorf("创建 WgBin 目录失败: %w", err)
	}
	tmp, err := os.CreateTemp(appDir, ".wintun-*.dll")
	if err != nil {
		return fmt.Errorf("准备 wintun.dll 失败: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := io.Copy(tmp, input); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("复制 wintun.dll 失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("写入 wintun.dll 失败: %w", err)
	}
	if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("替换 WgBin 目录中的 wintun.dll 失败: %w", err)
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return fmt.Errorf("安装 wintun.dll 到 WgBin 目录失败: %w", err)
	}
	cleanup = false
	return nil
}

func samePath(a, b string) bool {
	aa, errA := filepath.Abs(a)
	bb, errB := filepath.Abs(b)
	if errA == nil {
		a = aa
	}
	if errB == nil {
		b = bb
	}
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func sameFileContent(a, b string) (bool, error) {
	ha, err := fileSHA256(a)
	if err != nil {
		return false, err
	}
	hb, err := fileSHA256(b)
	if err != nil {
		return false, err
	}
	return ha == hb, nil
}

func fileSHA256(path string) ([32]byte, error) {
	var zero [32]byte
	f, err := os.Open(path)
	if err != nil {
		return zero, fmt.Errorf("读取 %s 失败: %w", path, err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return zero, fmt.Errorf("读取 %s 失败: %w", path, err)
	}
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out, nil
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
	return "", fmt.Errorf("找不到: %s", name)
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
	cancel := i.Cancel
	i.Cancel = nil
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
	if cancel != nil {
		cancel()
	}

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
	proc := i.Process
	exited := i.exited
	interrupt := i.interrupt
	i.mu.Unlock()

	if interrupt == nil {
		interrupt = interruptWgBinProcess
	}
	if proc != nil && interrupt(proc) == nil {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case <-exited:
			return nil
		case <-timer.C:
		}
	}

	i.mu.RLock()
	cancel := i.Cancel
	i.mu.RUnlock()
	if cancel != nil {
		cancel()
	} else if proc != nil {
		_ = proc.Kill()
	}
	<-exited
	return nil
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
