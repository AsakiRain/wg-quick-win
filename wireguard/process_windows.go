//go:build windows

package wireguard

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

const ctrlBreakHelperEnv = "WG_QUICK_WIN_INTERNAL_CTRL_BREAK_PID"

var (
	kernel32Console   = windows.NewLazySystemDLL("kernel32.dll")
	procAttachConsole = kernel32Console.NewProc("AttachConsole")
	procFreeConsole   = kernel32Console.NewProc("FreeConsole")
)

// The helper runs in a separate process so the service never has to detach
// from its own console while attaching to the userspace backend's console.
func init() {
	pidText := strings.TrimSpace(os.Getenv(ctrlBreakHelperEnv))
	if pidText == "" {
		return
	}
	pid, err := strconv.ParseUint(pidText, 10, 32)
	if err == nil {
		err = sendConsoleBreak(uint32(pid))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func configureWgBinCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_CONSOLE | windows.CREATE_NEW_PROCESS_GROUP,
		HideWindow:    true,
	}
}

func interruptWgBinProcess(proc *os.Process) error {
	if proc == nil {
		return nil
	}
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("定位 Ctrl+Break helper 失败: %w", err)
	}
	helper := exec.Command(executable)
	helper.Env = replaceEnv(os.Environ(), ctrlBreakHelperEnv, strconv.Itoa(proc.Pid))
	helper.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NO_WINDOW,
		HideWindow:    true,
	}
	output, err := helper.CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(output))
		if message != "" {
			return fmt.Errorf("发送 Ctrl+Break 失败: %w: %s", err, message)
		}
		return fmt.Errorf("发送 Ctrl+Break 失败: %w", err)
	}
	return nil
}

func sendConsoleBreak(processGroupID uint32) error {
	// CREATE_NO_WINDOW can still inherit a console in some hosts. Detach first
	// so AttachConsole reliably targets the WgBin process.
	procFreeConsole.Call()
	r1, _, attachErr := procAttachConsole.Call(uintptr(processGroupID))
	if r1 == 0 {
		return fmt.Errorf("AttachConsole(%d) 失败: %w", processGroupID, attachErr)
	}
	defer procFreeConsole.Call()
	if err := windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, processGroupID); err != nil {
		return fmt.Errorf("GenerateConsoleCtrlEvent(%d) 失败: %w", processGroupID, err)
	}
	return nil
}

func replaceEnv(env []string, key, value string) []string {
	prefix := strings.ToUpper(key) + "="
	out := make([]string, 0, len(env)+1)
	for _, item := range env {
		if strings.HasPrefix(strings.ToUpper(item), prefix) {
			continue
		}
		out = append(out, item)
	}
	return append(out, key+"="+value)
}
