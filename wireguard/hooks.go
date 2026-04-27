package wireguard

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

const defaultHookTimeout = 15 * time.Second

// ExecuteHook 执行钩子命令列表，支持 %i 替换为接口名。
func ExecuteHook(hooks []string, ifaceName string) error {
	return ExecuteHookWithTimeout(hooks, ifaceName, defaultHookTimeout)
}

// ExecuteHookWithTimeout 执行钩子命令并支持超时控制。
func ExecuteHookWithTimeout(hooks []string, ifaceName string, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = defaultHookTimeout
	}

	for _, hook := range hooks {
		cmdStr := strings.ReplaceAll(hook, "%i", ifaceName)
		if strings.TrimSpace(cmdStr) == "" {
			continue
		}

		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		err := runShellCommand(ctx, cmdStr)
		cancel()
		if err != nil {
			return fmt.Errorf("execute hook failed: %w", err)
		}
	}

	return nil
}

func runShellCommand(ctx context.Context, command string) error {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", command)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", command)
	}

	output, err := cmd.CombinedOutput()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if len(output) > 0 {
			return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(output)))
		}
		return err
	}
	return nil
}
