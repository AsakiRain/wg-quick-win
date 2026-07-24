package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wg-quick-win/wg-quick-win/daemon"
	"github.com/wg-quick-win/wg-quick-win/internal/buildinfo"
	"github.com/wg-quick-win/wg-quick-win/ipc"
)

const defaultTimeout = 15 * time.Second

var (
	installService            = daemon.Install
	installServiceWithOptions = daemon.InstallWithOptions
	uninstallService          = daemon.Uninstall
	startService              = daemon.StartService
	stopService               = daemon.StopService
	runServiceWithOptions     = daemon.RunServiceFromConfigWithOptions
	namedPipeDialer           = ipc.NamedPipeDialer
	newIPCClient              = ipc.NewClient
	defaultConfigPathFunc     = defaultConfigPath
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	cfg := defaultConfigPathFunc()
	args = extractStringFlag(args, "--config", &cfg)
	args = extractStringFlag(args, "-config", &cfg)
	allowInteractiveIPC, hasAllowInteractiveIPC := extractBoolChoiceFlag(&args, "--allow-interactive-ipc", "--no-allow-interactive-ipc")

	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		printUsage()
		return nil
	}

	switch args[0] {
	case "install":
		if !hasAllowInteractiveIPC {
			choice, err := promptAllowInteractiveIPC()
			if err != nil {
				return err
			}
			allowInteractiveIPC = choice
		}
		return withServiceHint("install", installServiceWithOptions(cfg, daemon.InstallOptions{AllowInteractiveIPC: allowInteractiveIPC}))
	case "uninstall":
		return withServiceHint("uninstall", uninstallService())
	case "start-service":
		return withServiceHint("start-service", startService())
	case "stop-service":
		return withServiceHint("stop-service", stopService())
	case "service":
		return runServiceWithOptions(cfg, daemon.RuntimeOptions{AllowInteractiveIPC: allowInteractiveIPC})
	case "version":
		return printVersion()
	case "up":
		return callInterfaceCommand(ipc.RequestUp, args[1:])
	case "down":
		return callInterfaceCommand(ipc.RequestDown, args[1:])
	case "status":
		return callOptionalInterfaceCommand(ipc.RequestStatus, args[1:])
	case "list":
		return callDaemon(ipc.RequestList, "", nil)
	case "sync":
		return callInterfaceCommand(ipc.RequestSync, args[1:])
	case "ddns-update":
		return callOptionalInterfaceCommand(ipc.RequestDDNSForceUpdate, args[1:])
	case "wg":
		return callWG(args[1:])
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

type versionOutput struct {
	CLI          buildinfo.Info  `json:"cli"`
	Service      *buildinfo.Info `json:"service,omitempty"`
	ServiceError string          `json:"service_error,omitempty"`
}

func printVersion() error {
	out := versionOutput{CLI: buildinfo.Current()}

	resp, err := callDaemonRaw(ipc.RequestVersion, "", nil, nil)
	if err != nil {
		out.ServiceError = withIPCHint(err).Error()
	} else if resp != nil && len(resp.Data) > 0 {
		var service buildinfo.Info
		if err := json.Unmarshal(resp.Data, &service); err != nil {
			out.ServiceError = fmt.Sprintf("decode service version failed: %v", err)
		} else {
			out.Service = &service
		}
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

func extractBoolChoiceFlag(args *[]string, yesFlag, noFlag string) (bool, bool) {
	out := make([]string, 0, len(*args))
	value := false
	found := false
	for _, arg := range *args {
		switch arg {
		case yesFlag:
			value = true
			found = true
		case noFlag:
			value = false
			found = true
		default:
			out = append(out, arg)
		}
	}
	*args = out
	return value, found
}

func promptAllowInteractiveIPC() (bool, error) {
	fmt.Print("Allow non-elevated interactive users to connect to IPC? This avoids UAC for status but exposes the pipe to logged-in users. [y/N]: ")
	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return false, err
	}
	line = strings.TrimSpace(strings.ToLower(line))
	return line == "y" || line == "yes", nil
}

func callInterfaceCommand(reqType ipc.RequestType, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("interface name is required")
	}
	return callDaemon(reqType, args[0], nil)
}

func callOptionalInterfaceCommand(reqType ipc.RequestType, args []string) error {
	if len(args) > 1 {
		return fmt.Errorf("too many arguments")
	}
	iface := ""
	if len(args) == 1 {
		iface = args[0]
	}
	return callDaemon(reqType, iface, nil)
}

func callWG(args []string) error {
	payload, err := json.Marshal(map[string][]string{"args": args})
	if err != nil {
		return err
	}
	return callDaemon(ipc.RequestWG, "", payload)
}

func callDaemon(reqType ipc.RequestType, iface string, options json.RawMessage) error {
	resp, err := callDaemonRaw(reqType, iface, options, nil)
	if err != nil {
		if resp != nil && len(resp.Data) > 0 {
			printResponseData(resp.Data)
		}
		return withIPCHint(err)
	}
	if resp == nil {
		return errors.New("empty response from service")
	}
	if len(resp.Data) > 0 {
		return printResponseData(resp.Data)
	}
	fmt.Println("ok")
	return nil
}

func callDaemonRaw(reqType ipc.RequestType, iface string, options json.RawMessage, onEvent ipc.EventHandler) (*ipc.Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), defaultTimeout)
	defer cancel()

	client, err := newIPCClient(namedPipeDialer(""))
	if err != nil {
		return nil, err
	}
	req := ipc.Request{Type: reqType, Interface: iface, Options: options}
	if onEvent == nil && shouldStreamEvents(reqType) {
		onEvent = func(event ipc.LogEvent) {
			if event.Message != "" {
				fmt.Fprintf(os.Stderr, "[service] %s\n", event.Message)
			}
		}
	}
	return client.CallStreaming(ctx, req, onEvent)
}

func shouldStreamEvents(reqType ipc.RequestType) bool {
	switch reqType {
	case ipc.RequestUp, ipc.RequestDown, ipc.RequestSync, ipc.RequestDDNSForceUpdate, ipc.RequestWG:
		return true
	default:
		return false
	}
}

func printResponseData(data json.RawMessage) error {
	var output struct {
		Output string `json:"output"`
	}
	if err := json.Unmarshal(data, &output); err == nil && output.Output != "" {
		fmt.Print(output.Output)
		return nil
	}

	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		fmt.Println(string(data))
		return nil
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

func extractStringFlag(args []string, name string, target *string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == name {
			if i+1 < len(args) {
				*target = args[i+1]
				i++
			}
			continue
		}
		prefix := name + "="
		if strings.HasPrefix(arg, prefix) {
			*target = strings.TrimPrefix(arg, prefix)
			continue
		}
		out = append(out, arg)
	}
	return out
}

func defaultConfigPath() string {
	dir, err := executableDir()
	if err != nil {
		return "config.toml"
	}
	return filepath.Join(dir, "config.toml")
}

func executableDir() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Dir(filepath.Clean(exe)), nil
}

func withServiceHint(command string, err error) error {
	if err == nil {
		return nil
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "1053") {
		return fmt.Errorf("%s 失败：Windows 服务没有及时报告启动完成；请查看 `C:\\opt\\bin\\wg-quick-win\\logs\\service.log` 和 Windows 事件查看器中的服务端错误: %w", command, err)
	}
	if strings.Contains(msg, "1058") || strings.Contains(msg, "disabled") || strings.Contains(msg, "已被禁用") {
		return fmt.Errorf("%s 失败：Windows 服务已被禁用；请重新运行 `wg-quick-win install` 修复服务启动类型，然后运行 `wg-quick-win start-service`: %w", command, err)
	}
	if strings.Contains(msg, "1072") || strings.Contains(msg, "marked for deletion") || strings.Contains(msg, "标记为删除") {
		return fmt.Errorf("%s 无法完成：Windows 已将服务标记为删除；请关闭 Services、Event Viewer 或仍占用服务的旧终端，稍等或重启后再运行 `wg-quick-win install`: %w", command, err)
	}
	if strings.Contains(msg, "1060") || strings.Contains(msg, "does not exist") || strings.Contains(msg, "not exist") || strings.Contains(msg, "服务不存在") {
		return fmt.Errorf("%s 失败：wg-quick-win 服务尚未安装；请先运行 `wg-quick-win install`: %w", command, err)
	}
	if strings.Contains(msg, "access is denied") || strings.Contains(msg, "denied") || strings.Contains(msg, "拒绝") || strings.Contains(msg, " 5") {
		return fmt.Errorf("%s 需要管理员权限；请用管理员 PowerShell 运行，或使用 sudo: %w", command, err)
	}
	return fmt.Errorf("%s 失败: %w", command, err)
}

func withIPCHint(err error) error {
	if err == nil {
		return nil
	}
	msg := strings.ToLower(err.Error())
	isConnectError := strings.Contains(msg, "connect failed")
	if isConnectError && (strings.Contains(msg, `\\.\pipe\wg-quick-win`) ||
		strings.Contains(msg, "cannot find the file") ||
		strings.Contains(msg, "system cannot find") ||
		strings.Contains(msg, "pipe") ||
		strings.Contains(msg, "找不到")) {
		return fmt.Errorf("无法连接 wg-quick-win 服务 IPC；请先安装并启动服务，或运行 `wg-quick-win install` 后再运行 `wg-quick-win start-service`: %w", err)
	}
	return err
}

func printUsage() {
	fmt.Println("Usage:")
	fmt.Println("  wg-quick-win [global options] <command> [arguments]")
	fmt.Println()
	fmt.Println("Global options:")
	fmt.Printf("  --config, -config <path>     Global config file (default: %s)\n", defaultConfigPathFunc())
	fmt.Println("  --allow-interactive-ipc      Store service IPC ACL allowing non-elevated interactive users; install/service only")
	fmt.Println("  --no-allow-interactive-ipc   Store service IPC ACL restricted to elevated Administrators and LocalSystem")
	fmt.Println("  -h, --help, help             Show this help")
	fmt.Println()
	fmt.Println("Commands:")
	fmt.Println("  version                 Show CLI and running service version")
	fmt.Println("  install                 Install Windows service")
	fmt.Println("  uninstall               Uninstall Windows service")
	fmt.Println("  start-service           Start Windows service")
	fmt.Println("  stop-service            Stop Windows service")
	fmt.Println("  service                 Run as Windows service")
	fmt.Println("  up <iface>              Start interface")
	fmt.Println("  down <iface>            Stop interface")
	fmt.Println("  status [iface]          Show status")
	fmt.Println("  list                    List configured interfaces")
	fmt.Println("  sync <iface>            Reload interface config")
	fmt.Println("  ddns-update [iface]     Force DDNS update")
	fmt.Println("  wg [args...]            Run wg.exe through the service")
	fmt.Println()
	fmt.Println("Default files:")
	dir, err := executableDir()
	if err != nil {
		dir = "."
	}
	fmt.Printf("  config.toml             %s\n", filepath.Join(dir, "config.toml"))
	fmt.Printf("  interfaces              %s\n", filepath.Join(dir, "interfaces"))
	fmt.Println()
	fmt.Println("Examples:")
	fmt.Println("  wg-quick-win install --allow-interactive-ipc")
	fmt.Println("  wg-quick-win status")
	fmt.Println("  wg-quick-win up wg0")
	fmt.Println("  wg-quick-win wg show wg0")
}
