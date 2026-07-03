# wg-quick-win

`wg-quick-win` 是 Windows 上的 `wg-quick` 风格服务和命令行工具。它通过 Windows 服务统一管理 WireGuard / wireguard-mix 接口，支持按接口指定 WgBin、域名 endpoint DDNS 刷新、DoH/DoT 解析、SOCKS5/HTTP 传输代理、服务日志、WgBin 日志和 NamedPipe IPC。

English documentation: [README.en.md](README.en.md)

## 功能

- Windows 服务托管，CLI 通过 IPC 控制接口。
- `up` / `down` / `sync` / `status` / `list` / `ddns-update` / `wg` 常用命令。
- 支持每个接口配置自己的 `WgBin`，可使用官方 WireGuard 或 wireguard-mix。
- 启动接口前解析域名 endpoint，避免 userspace WireGuard 收到未解析域名。
- 周期 DDNS：只在解析 IP 变化时更新 peer endpoint，避免不必要的隧道抖动。
- DoH / DoT DNS resolver，SOCKS5 / HTTP 作为 DoH/DoT 的传输代理。
- 服务日志默认立即 flush；WgBin stdout/stderr 重定向到接口日志。
- IPC 可选择允许非提权交互式用户访问，选择写入 Windows 服务 `binPath`，不放在普通 TOML 配置里。

## 构建

```powershell
go test ./...
go build -o C:\opt\bin\wg-quick-win\wg-quick-win.exe .\cmd\wg-quick-win
```

## 安装布局

默认情况下，`wg-quick-win.exe` 从可执行文件所在目录读取 `config.toml`。推荐布局：

```text
C:\opt\bin\wg-quick-win\
  wg-quick-win.exe
  config.toml
  interfaces\
    wg0.conf
  logs\
```

不传 `--config` 时：

```text
config:     <exe-dir>\config.toml
interfaces: <配置文件所在目录>\interfaces
```

示例文件：

- `examples/config.toml`
- `examples/interfaces/wg0.conf`

复制示例：

```powershell
New-Item -ItemType Directory -Force C:\opt\bin\wg-quick-win\interfaces
Copy-Item .\examples\config.toml C:\opt\bin\wg-quick-win\config.toml
Copy-Item .\examples\interfaces\wg0.conf C:\opt\bin\wg-quick-win\interfaces\wg0.conf
```

Windows 路径写进 TOML 双引号字符串时要转义反斜杠：

```toml
default_bin = "C:\\Program Files\\WireGuard\\wireguard.exe"
```

也可以使用 TOML 单引号避免转义：

```toml
default_bin = 'C:\Program Files\WireGuard\wireguard.exe'
```

## 服务

以管理员权限运行：

```powershell
wg-quick-win --allow-interactive-ipc install
wg-quick-win start-service
```

`--allow-interactive-ipc` 表示允许登录用户不提权访问 IPC。默认 IPC 只允许 LocalSystem 和提升权限后的 Administrators。

卸载：

```powershell
wg-quick-win stop-service
wg-quick-win uninstall
```

如果 Windows 返回 `1072`，表示服务已标记删除但仍有句柄未释放。关闭 Services 管理器、Event Viewer、旧终端后稍等；必要时重启 Windows。

## DNS 和 DDNS

DNS resolver 通过 `[enhanced_dns].default_resolver` 选择：

```toml
[enhanced_dns]
default_resolver = "system" # 可选：system, doh, dot
```

`socks5` 和 `http` 不是 resolver 名称，不能填到 `default_resolver`。它们只在 `default_resolver = "doh"` 或 `"dot"` 时作为传输代理使用；两者同时启用时优先使用 SOCKS5。

`ddns-update` 会输出：

```text
wg0  endpoint=example.com:51820  previous_ip=1.2.3.4  resolved_ip=1.2.3.4  status=unchanged
```

状态含义：

- `updated`：解析 IP 与当前 endpoint 不同，已更新。
- `unchanged`：解析 IP 没变，没有重写 endpoint。
- `skipped: interface not running`：接口未运行，不更新。
- `error: ...`：解析或更新失败。

## 常用命令

```powershell
wg-quick-win help
wg-quick-win list
wg-quick-win status
wg-quick-win status wg0
wg-quick-win up wg0
wg-quick-win sync wg0
wg-quick-win ddns-update
wg-quick-win ddns-update wg0
wg-quick-win wg show
wg-quick-win wg show wg0
wg-quick-win down wg0
```

`up`、`down`、`sync`、`ddns-update` 和 `wg` 会实时打印服务端进度，便于定位 WgBin 启动、UAPI、`wg.exe setconf` 和网络配置错误。

## 日志

服务日志由 `[log].file` 配置，默认示例写到：

```text
C:\opt\bin\wg-quick-win\logs\service.log
```

每个接口的 WgBin stdout/stderr 默认写到同目录：

```text
C:\opt\bin\wg-quick-win\logs\<接口名>.log
```

`[log].flush = true` 会让服务日志立即落盘。`[log].wgbin_flush = true` 会让 WgBin 日志也立即落盘，通常只在调试 wireguard-mix 时开启。

## 说明

- `only_ifaces` 优先级高于 `skip_ifaces`。
- `[service].stop_interfaces_on_exit = true` 时服务停止会关闭接口；设为 `false` 可保留接口运行。
- `wireguard-mix.exe` 需要 `wintun.dll`；启动器会检查 WgBin 目录，并把 Wintun 目录加入子进程 `PATH`。
- 如果 Go UAPI 无法访问 userspace WgBin，管理器会回退到 `wg.exe setconf`。
- 服务安装、卸载、启动和停止需要管理员权限。CLI 会针对 1053、1058、1072、权限不足和 IPC pipe 不存在给出提示。

## 排障

查看 Windows 网络状态：

```powershell
netsh interface ipv4 show addresses
netsh interface ipv4 show route
netsh interface ipv4 show dnsservers
```

查看 WireGuard 状态：

```powershell
wg-quick-win wg show
```

如果 `start-service` 报 `1058`，服务可能被禁用，重新运行：

```powershell
wg-quick-win --allow-interactive-ipc install
wg-quick-win start-service
```
