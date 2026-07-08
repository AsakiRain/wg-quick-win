# wg-quick-win

`wg-quick-win` 是 Windows 上的 `wg-quick` 风格服务和命令行工具。它通过 Windows 服务统一管理 WireGuard / wireguard-mix 接口，支持按接口指定 WgBin、域名 endpoint DDNS 刷新、DoH/DoT 解析、SOCKS5/HTTP 传输代理、服务日志、WgBin 日志和 NamedPipe IPC。

English documentation: [README.en.md](README.en.md)

## 功能

- Windows 服务托管，CLI 通过 IPC 控制接口。
- `up` / `down` / `sync` / `status` / `list` / `ddns-update` / `wg` 常用命令。
- 支持每个接口配置自己的 `WgBin`，可使用官方 WireGuard 或 wireguard-mix，两种后端使用不同启动模式。
- 启动接口前解析域名 endpoint，避免 userspace WireGuard 收到未解析域名。
- 周期 DDNS：只在解析 IP 变化时更新 peer endpoint，避免不必要的隧道抖动。
- DoH / DoT DNS resolver，SOCKS5 / HTTP 作为 DoH/DoT 的传输代理。
- 服务日志默认立即 flush；WgBin stdout/stderr 重定向到接口日志。
- IPC 可选择允许非提权交互式用户访问，选择写入 Windows 服务 `binPath`，不放在普通 TOML 配置里。

## 从零安装

下面是一台新 Windows 机器的推荐准备顺序。

1. 安装官方 WireGuard for Windows。

   从 [WireGuard 安装页](https://www.wireguard.com/install/) 安装官方客户端。它提供官方 NT 后端需要的 `wireguard.exe`、公共控制工具 `wg.exe`，以及 WireGuardNT 系统组件。接口配置里不写 `WgBin` 时，wg-quick-win 就使用这个官方 NT 后端。

2. 准备 wg-quick-win 目录。

   推荐把程序和配置都放在同一个透明目录里：

   ```text
   C:\opt\bin\wg-quick-win\
     wg-quick-win.exe
     config.toml
     interfaces\
       wg0.conf
     logs\
   ```

   复制示例配置：

   ```powershell
   New-Item -ItemType Directory -Force C:\opt\bin\wg-quick-win\interfaces
   Copy-Item .\examples\config.toml C:\opt\bin\wg-quick-win\config.toml
   Copy-Item .\examples\interfaces\wg0.conf C:\opt\bin\wg-quick-win\interfaces\wg0.conf
   ```

3. 如果只使用官方 NT 后端，可以跳过 Wintun DLL 和 wireguard-mix。

   这种模式下接口配置不要写 `WgBin`。wg-quick-win 会自动查找官方 `wireguard.exe` 和 `wg.exe`，再统一写入 WireGuard 配置、地址、DNS 和路由。

4. 如果要使用 userspace 后端，下载 Wintun DLL。

   从 [wintun.net](https://www.wintun.net/) 下载 Wintun，解压后选择与系统架构匹配的 `wintun.dll`，通常是 amd64 版本。可以把 `wintun.dll` 放在 `wireguard-mix.exe` 同目录，也可以在 `config.toml` 的 `[wireguard].wintun` 里显式填写 DLL 路径。userspace 后端启动前，wg-quick-win 会把配置的 DLL 同步到 WgBin 所在目录，因为上游 Wintun 加载器只查 WgBin 目录和 System32。

   注意：官方 WireGuard 安装后系统里可能已经有 Wintun/WireGuardNT 驱动，但它通常不会在安装目录放一个可供 userspace 程序加载的 `wintun.dll`。userspace 后端需要的是这个 DLL 文件。

5. 如果要使用 wireguard-mix，下载 WgBin。

   从 [BaiMeow/wireguard-mix](https://github.com/BaiMeow/wireguard-mix/) 下载 `wireguard-mix.exe`，例如放到：

   ```text
   C:\opt\bin\wg-quick-win\wireguard-mix.exe
   ```

   然后在对应接口配置里写：

   ```ini
   [Interface]
   WgBin = C:\opt\bin\wg-quick-win\wireguard-mix.exe
   ```

   只要接口配置写了 `WgBin`，wg-quick-win 就按 userspace 后端启动，不会根据文件名猜测它是官方版还是改版。

6. 安装并启动服务。

   以管理员权限运行：

   ```powershell
   C:\opt\bin\wg-quick-win\wg-quick-win.exe --allow-interactive-ipc install
   C:\opt\bin\wg-quick-win\wg-quick-win.exe start-service
   ```

7. 启动接口并查看状态。

   ```powershell
   C:\opt\bin\wg-quick-win\wg-quick-win.exe list
   C:\opt\bin\wg-quick-win\wg-quick-win.exe up wg0
   C:\opt\bin\wg-quick-win\wg-quick-win.exe status
   C:\opt\bin\wg-quick-win\wg-quick-win.exe wg show
   ```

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

如果你已经按“从零安装”复制过示例，这里不需要重复执行。复制示例：

```powershell
New-Item -ItemType Directory -Force C:\opt\bin\wg-quick-win\interfaces
Copy-Item .\examples\config.toml C:\opt\bin\wg-quick-win\config.toml
Copy-Item .\examples\interfaces\wg0.conf C:\opt\bin\wg-quick-win\interfaces\wg0.conf
```

Windows 路径写进 TOML 双引号字符串时要转义反斜杠：

```toml
official_bin = "C:\\Program Files\\WireGuard\\wireguard.exe"
```

也可以使用 TOML 单引号避免转义：

```toml
official_bin = 'C:\Program Files\WireGuard\wireguard.exe'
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

## WireGuard 后端

`wg-quick-win` 支持两类后端：

- 官方 NT 后端：接口配置不写 `WgBin` 时使用。wg-quick-win 调用官方 WireGuard for Windows 的 `wireguard.exe /installtunnelservice` 创建 WireGuardNT 接口，然后自行写入运行时配置并配置地址、DNS 和路由。
- userspace 后端：接口配置写了 `WgBin` 时使用。无论二进制叫什么名字，都按 userspace 程序启动，并按 `[wireguard].wintun` 或自动查找结果注入 Wintun。

全局 WireGuard 路径配置：

```toml
[wireguard]
official_bin = ""
wg_tool = ""
wintun = ""
```

`official_bin`、`wg_tool` 和 `wintun` 都是可选项：

- 为空或不写时才会自动查找；只要显式填了路径，就严格使用该路径。配置路径不存在会立即报错，不会再 fallback 到自动查找。
- `official_bin` 为空时，会自动查找官方 WireGuard for Windows 的 `wireguard.exe`，查找顺序包括 `C:\Program Files\WireGuard`、`C:\Program Files (x86)\WireGuard` 和 `PATH`。
- `wg_tool` 为空时，会自动查找 `wg.exe`，用于 `wg` 子命令、状态查询和 userspace 后端的 `setconf` 回退。
- `wintun` 可填 `wintun.dll` 文件路径或所在目录；为空时，userspace 后端会从 WgBin 自身目录、`PATH`、官方 WireGuard 目录和 `System32` 自动查找。找到后会同步到 WgBin 所在目录，确保 Wintun 加载器能找到它。
- 官方 `wireguard.exe` 后端使用 WireGuard for Windows 自己的 tunnel service，不需要 wg-quick-win 注入 Wintun 路径。
- 如果使用自动查找，请先安装官方 WireGuard for Windows；它提供 `wireguard.exe`、`wg.exe` 和官方 NT 后端所需的系统组件。
- 如果使用 userspace 后端，请另外准备来自 [wintun.net](https://www.wintun.net/) 的 `wintun.dll`。官方 WireGuard 安装目录通常没有这个 DLL。
- `default_bin` 已废弃并会被忽略；userspace 后端必须在接口配置里显式写 `WgBin`。

userspace 后端示例：

```ini
[Interface]
WgBin = C:\opt\bin\wg-quick-win\wireguard-mix.exe
```

## DNS 和 DDNS

DNS resolver 通过 `[enhanced_dns].default_resolver` 选择：

```toml
[enhanced_dns]
default_resolver = "system" # 可选：system, doh, dot
```

`socks5` 和 `http` 不是 resolver 名称，不能填到 `default_resolver`。它们只在 `default_resolver = "doh"` 或 `"dot"` 时作为传输代理使用；两者同时启用时优先使用 SOCKS5。

DoH / DoT 解析 endpoint 时会先查 A 记录；如果没有可用 IPv4 结果，会继续查 AAAA 记录，因此 IPv6-only endpoint 也能写入 WireGuard 运行时配置。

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
- `[start_on_boot].only_ifaces` 只控制开机启动；`[ddns].only_ifaces` 只控制 DDNS 监控。两者互不影响。
- `[start_on_boot].enabled = true` 且 `[start_on_boot].only_ifaces = []` 时，会启动配置目录下所有未被 `skip_ifaces` 排除的接口。
- `[service].stop_interfaces_on_exit = true` 时服务停止会关闭接口；设为 `false` 可保留接口运行。
- `official_bin`、`wg_tool`、`wintun` 显式配置后不会自动 fallback；如果希望自动查找，请删除该项或设为空字符串。
- userspace WgBin 需要 `wintun.dll`；启动器会检查 WgBin 目录，并把配置的 Wintun DLL 同步到 WgBin 所在目录。推荐从 [wintun.net](https://www.wintun.net/) 下载 DLL。
- 官方 NT 后端不需要单独配置 Wintun；如果官方 WireGuard 安装在默认目录，`official_bin` 也可以不写。
- `default_bin` 是废弃配置项，保留解析但不再影响后端选择。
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
