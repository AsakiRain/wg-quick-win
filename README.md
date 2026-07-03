# wg-quick-win

`wg-quick-win` 是一个面向 Windows 的 `wg-quick` 风格服务和命令行工具。它通过 Windows 服务管理 WireGuard / wireguard-mix 接口，支持按接口启动 WgBin、DDNS endpoint 刷新、增强 DNS 解析器，以及 NamedPipe IPC。

English documentation: [README.en.md](README.en.md)

## 构建

```powershell
go build -o C:\path\to\installation\wg-quick-win.exe .\cmd\wg-quick-win
```

## 配置

默认情况下，`wg-quick-win.exe` 会从可执行文件所在目录读取配置。推荐安装布局如下：

```text
C:\path\to\installation\
  wg-quick-win.exe
  config.toml
  interfaces\
    wg0.conf
  logs\
```

不传 `--config` 时的默认路径：

```text
config:     <exe-dir>\config.toml
interfaces: <配置文件所在目录>\interfaces
```

也就是说，如果程序位于 `C:\opt\bin\wg-quick-win\wg-quick-win.exe`，且没有传 `--config`，它会读取 `C:\opt\bin\wg-quick-win\config.toml`；接口配置目录则默认为 `C:\opt\bin\wg-quick-win\interfaces`。

DNS resolver 通过 `[enhanced_dns].default_resolver` 选择，可选值：

```toml
[enhanced_dns]
default_resolver = "system" # 可选：system, doh, dot
```

`socks5` 和 `http` 不是 resolver 名称，不能填到 `default_resolver`；它们只在选择 `doh` 或 `dot` 时作为传输代理使用。

示例文件位于：

- `examples/config.toml`
- `examples/interfaces/wg0.conf`

服务日志默认写入 `[log].file` 配置的路径，并且立即 flush，方便调试。WgBin 的 stdout/stderr 会重定向到同一日志目录下的 `%interface%.log`；只有在需要 WgBin 日志也立即落盘时，才需要设置 `[log].wgbin_flush = true`。

服务停止时默认会关闭由 wg-quick-win 启动的接口。如果希望停止服务时保留接口运行，可设置 `[service].stop_interfaces_on_exit = false`；下次服务启动后，wg-quick-win 会通过 `wg.exe show interfaces` 发现已有接口，并继续管理状态和 DDNS。

peer endpoint 中的域名会先由 wg-quick-win 解析，再写入 WireGuard 配置。解析器支持 `system`、DoT、DoH 和缓存；SOCKS5/HTTP 只作为 DoT/DoH 的传输代理，不作为普通 DNS resolver。`ddns-update` 会输出配置中的 endpoint、解析到的 IP，以及当前运行接口是否已更新、未变化、跳过或失败。

当 `default_resolver` 选择 `dot` 或 `doh` 时，如果 `[enhanced_dns.socks5]` 或 `[enhanced_dns.http]` 已启用，DoT/DoH 请求会通过该代理访问；两者同时启用时优先使用 SOCKS5。

## 常用命令

```powershell
wg-quick-win help
wg-quick-win --allow-interactive-ipc install
wg-quick-win start-service
wg-quick-win status
wg-quick-win list
wg-quick-win up wg0
wg-quick-win sync wg0
wg-quick-win ddns-update <wg0>
wg-quick-win wg <show wg0>
wg-quick-win down wg0
wg-quick-win stop-service
wg-quick-win uninstall
```

`up`、`down`、`status`、`sync` 和 `ddns-update` 会通过 `\\.\pipe\wg-quick-win` 与 Windows 服务通信。

默认情况下，IPC 管道只允许提升权限后的 Administrators 和 LocalSystem 访问。如果安装时传入 `--allow-interactive-ipc`，这个选择会写入 Windows 服务的 `binPath`，而不是写进可被普通用户修改的 TOML 配置。这样管理员可以显式允许未提权的交互式 CLI 使用 IPC。

**检查 Windows 网络状态：**

   ```powershell
   netsh interface ipv4 show addresses
   netsh interface ipv4 show route
   netsh interface ipv4 show dnsservers
   ```

## 说明

- `only_ifaces` 优先级高于 `skip_ifaces`。
- IPC 管道允许 LocalSystem 和 Administrators 访问，并带有 medium integrity label。
- `wireguard-mix.exe` 需要 `wintun.dll`；启动器会检查 WgBin 目录，并把 Wintun 目录加入子进程 `PATH`。
- 如果直接通过 Go UAPI 无法访问 userspace WgBin，管理器会回退到 `wg.exe setconf`。
- 服务安装、卸载、启动和停止需要管理员权限。CLI 会针对常见的服务和 IPC 启动错误给出提示。
