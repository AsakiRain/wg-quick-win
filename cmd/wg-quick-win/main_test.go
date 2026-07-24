package main

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"

	"github.com/wg-quick-win/wg-quick-win/daemon"
	"github.com/wg-quick-win/wg-quick-win/ipc"
)

func TestRunInstallUsesConfigFlag(t *testing.T) {
	restore := overrideCLIForTest()
	defer restore()

	var gotConfig string
	installServiceWithOptions = func(configPath string, opts daemon.InstallOptions) error {
		gotConfig = configPath
		return nil
	}

	if err := run([]string{"--config", "C:/tmp/config.toml", "--no-allow-interactive-ipc", "install"}); err != nil {
		t.Fatalf("run install failed: %v", err)
	}
	if gotConfig != "C:/tmp/config.toml" {
		t.Fatalf("unexpected config path: %s", gotConfig)
	}
}

func TestRunInterfaceCommandValidation(t *testing.T) {
	restore := overrideCLIForTest()
	defer restore()

	if err := run([]string{"up"}); err == nil {
		t.Fatal("up without interface should fail")
	}
	if err := run([]string{"status", "wg0", "extra"}); err == nil {
		t.Fatal("status with too many args should fail")
	}
}

func TestRunStatusCallsIPC(t *testing.T) {
	restore := overrideCLIForTest()
	defer restore()

	server, err := ipc.NewServer(nilListener{}, ipc.HandlerFunc(func(ctx context.Context, req *ipc.Request) (any, error) {
		if req.Type != ipc.RequestStatus || req.Interface != "wg0" {
			t.Fatalf("unexpected request: %#v", req)
		}
		return map[string]string{"name": "wg0"}, nil
	}))
	if err != nil {
		t.Fatalf("new server failed: %v", err)
	}
	namedPipeDialer = func(path string) ipc.Dialer {
		return func(ctx context.Context) (io.ReadWriteCloser, error) {
			clientConn, serverConn := net.Pipe()
			go func() {
				_ = server.HandleConn(ctx, serverConn)
			}()
			return clientConn, nil
		}
	}

	if err := run([]string{"status", "wg0"}); err != nil {
		t.Fatalf("run status failed: %v", err)
	}
}

func TestRunVersionCallsIPC(t *testing.T) {
	restore := overrideCLIForTest()
	defer restore()

	server, err := ipc.NewServer(nilListener{}, ipc.HandlerFunc(func(ctx context.Context, req *ipc.Request) (any, error) {
		if req.Type != ipc.RequestVersion {
			t.Fatalf("unexpected request: %#v", req)
		}
		return map[string]string{"version": "test-service"}, nil
	}))
	if err != nil {
		t.Fatalf("new server failed: %v", err)
	}
	namedPipeDialer = func(path string) ipc.Dialer {
		return func(ctx context.Context) (io.ReadWriteCloser, error) {
			clientConn, serverConn := net.Pipe()
			go func() {
				_ = server.HandleConn(ctx, serverConn)
			}()
			return clientConn, nil
		}
	}

	if err := run([]string{"version"}); err != nil {
		t.Fatalf("run version failed: %v", err)
	}
}

func TestHintsForCommonFailures(t *testing.T) {
	ipcErr := withIPCHint(errors.New(`connect failed: open \\.\pipe\wg-quick-win: The system cannot find the file specified.`))
	if ipcErr == nil || !strings.Contains(ipcErr.Error(), "安装并启动服务") {
		t.Fatalf("expected IPC hint, got %v", ipcErr)
	}

	serviceErr := withIPCHint(errors.New(`wireguard-mix 需要 wintun.dll，找不到: C:\Program Files\WireGuard\wintun.dll`))
	if serviceErr == nil || strings.Contains(serviceErr.Error(), "无法连接 wg-quick-win 服务 IPC") {
		t.Fatalf("service-side errors should not get IPC connection hints, got %v", serviceErr)
	}

	adminErr := withServiceHint("uninstall", errors.New("[SC] OpenService FAILED 5: Access is denied."))
	if adminErr == nil || !strings.Contains(adminErr.Error(), "管理员权限") {
		t.Fatalf("expected admin hint, got %v", adminErr)
	}

	missingErr := withServiceHint("start-service", errors.New("[SC] OpenService FAILED 1060"))
	if missingErr == nil || !strings.Contains(missingErr.Error(), "服务尚未安装") {
		t.Fatalf("expected missing service hint, got %v", missingErr)
	}

	timeoutErr := withServiceHint("start-service", errors.New("[SC] StartService 失败 1053: 服务没有及时响应启动或控制请求。"))
	if timeoutErr == nil || !strings.Contains(timeoutErr.Error(), "没有及时报告启动完成") {
		t.Fatalf("expected 1053 startup hint, got %v", timeoutErr)
	}

	disabledErr := withServiceHint("start-service", errors.New("[SC] StartService 失败 1058: 无法启动服务，原因可能是已被禁用或与其相关联的设备没有启动。"))
	if disabledErr == nil || !strings.Contains(disabledErr.Error(), "服务已被禁用") {
		t.Fatalf("expected 1058 disabled hint, got %v", disabledErr)
	}

	deletePendingErr := withServiceHint("uninstall", errors.New("[SC] DeleteService 失败 1072: 指定的服务已标记为删除。"))
	if deletePendingErr == nil || !strings.Contains(deletePendingErr.Error(), "标记为删除") {
		t.Fatalf("expected 1072 pending delete hint, got %v", deletePendingErr)
	}
}

func overrideCLIForTest() func() {
	origInstall := installService
	origInstallWithOptions := installServiceWithOptions
	origUninstall := uninstallService
	origStart := startService
	origStop := stopService
	origRunServiceWithOptions := runServiceWithOptions
	origDialer := namedPipeDialer
	origNewClient := newIPCClient
	origDefaultConfig := defaultConfigPathFunc

	installService = func(configPath string) error { return nil }
	installServiceWithOptions = func(configPath string, opts daemon.InstallOptions) error { return nil }
	uninstallService = func() error { return nil }
	startService = func() error { return nil }
	stopService = func() error { return nil }
	runServiceWithOptions = func(configPath string, opts daemon.RuntimeOptions) error { return nil }
	namedPipeDialer = func(path string) ipc.Dialer {
		return func(ctx context.Context) (io.ReadWriteCloser, error) {
			return nil, errors.New("not configured")
		}
	}
	defaultConfigPathFunc = func() string { return "default.toml" }

	return func() {
		installService = origInstall
		installServiceWithOptions = origInstallWithOptions
		uninstallService = origUninstall
		startService = origStart
		stopService = origStop
		runServiceWithOptions = origRunServiceWithOptions
		namedPipeDialer = origDialer
		newIPCClient = origNewClient
		defaultConfigPathFunc = origDefaultConfig
	}
}

type nilListener struct{}

func (nilListener) Accept() (net.Conn, error) { return nil, errors.New("not used") }
func (nilListener) Close() error              { return nil }
func (nilListener) Addr() net.Addr            { return nil }
