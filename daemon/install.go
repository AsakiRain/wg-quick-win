package daemon

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const serviceName = "wg-quick-win"

type runner interface {
	Run(name string, args ...string) ([]byte, error)
}

type execRunner struct{}

func (r execRunner) Run(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).CombinedOutput()
}

var cmdRunner runner = execRunner{}

func run(name string, args ...string) ([]byte, error) {
	out, err := cmdRunner.Run(name, args...)
	if err != nil {
		msg := strings.TrimSpace(decodeCommandOutput(out))
		if msg != "" {
			return out, fmt.Errorf("%s %v failed: %w: %s", name, args, err, msg)
		}
		return out, fmt.Errorf("%s %v failed: %w", name, args, err)
	}
	return out, nil
}

func currentExe() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Clean(exe), nil
}

// Install 注册 Windows 服务。
func Install(configPath string) error {
	return InstallWithOptions(configPath, InstallOptions{})
}

// InstallOptions 控制服务安装参数。
type InstallOptions struct {
	AllowInteractiveIPC bool
}

// InstallWithOptions 注册 Windows 服务。
func InstallWithOptions(configPath string, opts InstallOptions) error {
	exe, err := currentExe()
	if err != nil {
		return fmt.Errorf("resolve executable failed: %w", err)
	}

	extra := ""
	if opts.AllowInteractiveIPC {
		extra = " --allow-interactive-ipc"
	}
	binPath := fmt.Sprintf("\"%s\" service --config \"%s\"%s", exe, configPath, extra)

	installed, err := IsInstalled()
	if err != nil {
		return err
	}
	if !installed {
		_, err = run("sc.exe", "create", serviceName, "binPath=", binPath, "start=", "auto", "DisplayName=", "wg-quick-win")
		if err != nil {
			return err
		}
	} else {
		_, err = run("sc.exe", "config", serviceName, "binPath=", binPath, "start=", "auto", "DisplayName=", "wg-quick-win")
		if err != nil {
			return err
		}
	}

	_, err = run("sc.exe", "failure", serviceName, "reset=", "60", "actions=", "restart/5000")
	if err != nil {
		return err
	}

	_, err = run("sc.exe", "description", serviceName, "wg-quick for Windows with WgBin and DDNS")
	if err != nil {
		return err
	}
	return nil
}

// Uninstall 卸载 Windows 服务。
func Uninstall() error {
	installed, err := IsInstalled()
	if err != nil {
		return err
	}
	if !installed {
		return nil
	}

	_, _ = run("sc.exe", "stop", serviceName)
	_, err = run("sc.exe", "delete", serviceName)
	if err != nil {
		if isServiceMarkedForDelete(err) {
			return nil
		}
		return err
	}
	return nil
}

// StartService 启动 Windows 服务。
func StartService() error {
	_, err := run("sc.exe", "start", serviceName)
	return err
}

// StopService 停止 Windows 服务。
func StopService() error {
	_, err := run("sc.exe", "stop", serviceName)
	return err
}

// IsInstalled 检查服务是否已安装。
func IsInstalled() (bool, error) {
	out, err := run("sc.exe", "query", serviceName)
	if err == nil {
		return true, nil
	}
	msg := strings.ToLower(decodeCommandOutput(out) + ";" + err.Error())
	if strings.Contains(msg, "does not exist") || strings.Contains(msg, "1060") {
		return false, nil
	}

	// 兜底：如果是可预期的 query 失败，也按未安装处理
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if strings.Contains(msg, "specified service does not exist") {
			return false, nil
		}
	}
	return false, err
}

func isServiceMarkedForDelete(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "1072") ||
		strings.Contains(msg, "marked for deletion") ||
		strings.Contains(msg, "标记为删除")
}
