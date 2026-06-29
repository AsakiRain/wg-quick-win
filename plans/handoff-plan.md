# 接手开发计划（待确认）

更新时间：2026-06-23

## 1. 当前工作状态

### 已读文档

- `plans/architecture.md`
- `plans/implementation-plan.md`

### 项目结构现状

当前仓库已有以下主要模块：

- `wgconfig/`：接口配置与全局 TOML 配置解析，已有较完整测试。
- `resolver/`：system、SOCKS5、HTTP、DoT、DoH 与缓存解析器，已有测试。
- `wireguard/`：WgBin 实例、管理器、UAPI、netsh、hooks，已有测试。
- `daemon/`：服务安装、服务生命周期、初始化、开机自启动、daemon 协调，已有测试。
- `plans/`：架构与旧实现计划。

当前尚未看到：

- `ipc/` 模块。
- `cmd/` CLI 模块。
- `daemon/ddns.go` 与 `daemon/watcher.go`。
- README、配置示例与集成测试脚本。

### 当前工作树改动

接手时已有未提交改动：

- `daemon/init.go`：从本地 `pkg/logger` 切换到外部 `github.com/AsakiRain/logger-go`。
- `go.mod` / `go.sum`：新增 `github.com/AsakiRain/logger-go v1.0.0`，原 `zap` 和 `lumberjack` 变为间接依赖。
- `pkg/logger/logger.go`、`pkg/logger/logger_test.go`：已删除。

我不会在未获批准前改动这些实现文件。

## 2. 验证结果

已运行：

```text
go test ./...
```

结果：

- `wgconfig`：通过。
- `resolver`：通过。
- `wireguard`：通过。
- `daemon`：失败。

失败原因集中在 `daemon.TestInitWithConfig`：`Runtime.Close()` 调用外部 logger 的 `Close()` 时发生 nil pointer panic。初步判断与外部 logger 在未实际打开文件输出、或内部 lumberjack 指针为空时仍执行关闭逻辑有关。

## 3. 与旧实现计划的偏差

旧 `implementation-plan.md` 仍按 Phase 0/1/2/3/4 的“待实现”状态描述，但源码实际已经完成了大量底层模块。因此接下来不应从 Phase 1 重新开始，而应以“修复当前接手断点 + 补齐缺失模块”的方式推进。

另外，旧计划 Phase 5.4 仍写着“实现每接口 `SkipDDNS` 配置”，但架构文档已明确 `SkipDDNS` 从接口配置移除，改由全局 `ddns.skip_ifaces` / `ddns.only_ifaces` 控制。后续实现应遵循架构文档，不恢复每接口 `SkipDDNS`。

## 4. 建议推进顺序

### Phase A：稳定当前基线

目标：先让现有测试重新全绿，避免在不稳定基础上继续叠功能。

任务：

- 处理 logger 切换后的关闭 panic。
- 明确项目是否继续使用外部 `github.com/AsakiRain/logger-go`，还是恢复/内置兼容层。
- 保持 `daemon` 初始化测试覆盖 logger、resolver、WgBinManager 初始化。
- 运行 `go test ./...` 确认通过。

验收：

- `go test ./...` 全部通过。
- 不引入新的 public API 破坏。
- 不恢复架构已废弃的接口级 `SkipDDNS`。

### Phase B：补齐 DDNS 监控

目标：实现架构中的 DDNS 端点自动更新核心能力。

任务：

- 新增 `daemon/ddns.go`。
- 实现 `DDNSMonitor` 与接口监控状态。
- 提取接口配置中的域名 endpoint。
- 使用 `resolver.Resolver` 定时解析。
- 根据 `ddns.only_ifaces` / `ddns.skip_ifaces` 过滤接口。
- 设计可测试的 WireGuard 更新抽象，避免单测依赖真实管理员权限。
- 编写单元测试覆盖：过滤逻辑、域名解析变化、无变化、解析失败、更新失败。

验收：

- DDNS 单元测试通过。
- 不依赖真实网络或 SYSTEM 权限即可跑核心测试。

### Phase C：补齐接口 watcher / daemon 集成

目标：让 daemon 能把已有 runtime、开机启动、DDNS 监控串起来。

任务：

- 新增或完善 `daemon/watcher.go`。
- 明确配置目录扫描与动态变化策略。
- 将 DDNS monitor 接入 `BuildDaemon` 或服务组件生命周期。
- 确保关闭时能停止 ticker、后台 goroutine 和所有接口。

验收：

- daemon 生命周期测试覆盖启动、停止、错误传播。
- `go test ./daemon ./wgconfig ./resolver ./wireguard` 通过。

### Phase D：实现 IPC 模块

目标：实现 CLI 与 Windows 服务之间的 NamedPipe 通信基础。

任务：

- 新增 `ipc/protocol.go`：请求/响应类型、序列化、大小限制。
- 新增 `ipc/server.go`：NamedPipe server 与请求路由。
- 新增 `ipc/client.go`：连接、请求、响应、超时。
- 新增 `ipc/security.go`：管理员校验、完整性级别校验；先用可测试接口隔离 Windows API。
- 在 daemon 中接入 Up、Down、Status、Sync、DDNSForceUpdate 请求处理。

验收：

- 协议单测通过。
- 权限校验可通过 mock 测试。
- IPC 请求不会允许任意命令执行。

### Phase E：实现 CLI 模块

目标：提供用户入口。

任务：

- 新增 `cmd/`。
- 实现 `install`、`uninstall`、`service`。
- 实现 `up`、`down`、`status`、`sync`、`ddns-update`。
- 输出保持清晰、可读；错误提示指向服务未运行、权限不足、配置错误等常见原因。

验收：

- CLI 单测覆盖参数校验和 IPC 调用。
- Windows 服务入口可被 SCM 调用。

### Phase F：收尾与文档

目标：把项目从“模块可测”推进到“可交付使用”。

任务：

- README。
- 示例 `config.toml` 与接口配置。
- 手动测试清单。
- 必要的集成测试脚本。
- 审计日志与错误消息梳理。

验收：

- `go test ./...` 通过。
- README 能指导安装、配置、启动、排错。

## 5. 我建议下一步获批后先做什么

获批后，我建议先执行 Phase A：

1. 修复当前 logger 切换导致的 daemon 测试 panic。
2. 保持或明确替代外部 logger 的使用方式。
3. 跑通 `go test ./...`，拿到稳定基线。

之后再进入 DDNS 和 IPC。这样最小化接手风险，也能尽快确认上一个 agent 的未完成改动是可保留的。

## 6. 需要你确认的问题

请确认：

1. 是否同意保留当前方向：继续使用外部 `github.com/AsakiRain/logger-go`，只修复集成问题？
2. 是否同意我按 Phase A 到 Phase F 的顺序推进？

在你批准前，我不会开始实现代码。

## 7. 2026-06-23 执行进度

已获批准后完成：

- Phase A：修复 logger 切换后的测试失败。
  - 在外部项目 `C:\opt\sync\coding\logger-go` 修复无 `LogFile` 时 `Close()` 触发 typed nil panic 的问题。
  - 为 `logger-go` 增加 `TestLoggerCloseWithoutLogFile` 回归测试。
  - 本项目 `go.mod` 使用 `replace github.com/AsakiRain/logger-go => C:/opt/sync/coding/logger-go` 指向本地外部 logger 项目。
- Phase B：实现 DDNS 监控核心。
  - 新增 `daemon/ddns.go`。
  - 支持接口过滤、域名 endpoint 提取、解析结果比较、endpoint 增量更新、后台 Start/Stop 生命周期。
  - 新增 DDNS 单元测试覆盖首次更新、IP 未变化跳过、IP 变化更新、更新失败重试、静态 endpoint 忽略。
- Phase C：集成 DDNS 到 daemon 生命周期。
  - `BuildDaemon` 在 DDNS 启用且 runtime 依赖齐全时挂载 DDNS 服务组件。
  - 服务启动时扫描配置目录并加入符合规则的接口，停止时关闭 DDNS 监控。
- Phase D：实现 IPC 协议基础。
  - 新增 `ipc/protocol.go`。
  - 实现带 magic、version、request type、request id、payload length 的消息帧。
  - 增加最大 payload 限制和请求/响应 JSON 编解码。

验证：

```text
go test ./...
```

当前通过模块：

- `daemon`
- `ipc`
- `resolver`
- `wgconfig`
- `wireguard`

下一步建议：

1. 实现 IPC server/client 与 Windows NamedPipe 传输。
2. 补 IPC 安全验证。
3. 接入 daemon 请求路由。
4. 再实现 CLI 命令。

## 8. 2026-06-23 继续执行进度

本轮完成：

- IPC 通用 client/server。
  - 新增 `ipc/server.go` 与 `ipc/client.go`。
  - 支持 handler 路由、错误响应、请求 ID 校验。
  - 增加可插拔连接验证钩子，为后续客户端令牌/完整性级别校验预留入口。
- daemon IPC 请求路由。
  - 新增 `daemon/ipc.go`。
  - 支持 `up`、`down`、`status`、`sync`、`ddns-update` 请求。
  - `sync` 当前行为：读取接口配置；如果接口正在运行则先停止再启动，否则直接启动。
- Windows NamedPipe 传输骨架。
  - 新增 `ipc/namedpipe_windows.go`。
  - 默认管道：`\\.\pipe\wg-quick-win`。
  - 默认安全描述符：LocalSystem 与 Administrators 可访问。
  - 新增非 Windows stub，便于跨环境编译时给出清晰错误。
- daemon 生命周期集成。
  - Runtime 真实初始化时注入 NamedPipe listener factory。
  - `BuildDaemon` 会把 DDNS 与 IPC server 组合成服务组件，随服务启动/停止。

新增依赖：

- `github.com/Microsoft/go-winio v0.6.2`

验证：

```text
go test ./...
```

当前通过模块：

- `daemon`
- `ipc`
- `resolver`
- `wgconfig`
- `wireguard`

下一步建议：

1. 完成 IPC 安全验证：客户端令牌、Administrators 组、完整性级别。
2. 实现 CLI 模块并通过 IPC 调用 daemon。
3. 增加真实 NamedPipe 集成测试或手动测试脚本。

## 9. 2026-06-23 提交后继续执行进度

已完成本地提交：

- `logger-go`
  - commit：`39dd91f fix close without log file`
- `wg-quick-win`
  - commit：`d8e52d5 add ddns monitor and ipc foundation`

提交后继续完成：

- IPC 安全基础。
  - Windows NamedPipe 客户端改为 `PipeImpLevelIdentification` 连接。
  - 新增 `ipc.DefaultConnValidator()`。
  - Windows 上校验服务端连接确实是 `go-winio` NamedPipe 连接。
  - daemon IPC server 默认挂载该连接验证器。
- CLI 入口。
  - 新增 `cmd/wg-quick-win/main.go`。
  - 支持命令：`install`、`uninstall`、`start-service`、`stop-service`、`service`、`up`、`down`、`status`、`sync`、`ddns-update`。
  - 接口管理命令通过 IPC NamedPipe 调用 daemon。
  - 服务安装/卸载/启动/停止直接调用 daemon 服务管理函数。
- 服务运行入口。
  - 新增 `daemon.RunServiceFromConfig()`，用于 `service --config ...` 入口。
  - 新增 `daemon.StartService()` 和 `daemon.StopService()`。

验证：

```text
go test ./...
```

当前通过模块：

- `cmd/wg-quick-win`
- `daemon`
- `ipc`
- `resolver`
- `wgconfig`
- `wireguard`

后续仍建议：

1. 完成更深的 IPC 客户端令牌校验：Administrators 组、完整性级别。
2. 增加真实 Windows NamedPipe 手动测试脚本。
3. 为 CLI 增加参数解析单元测试与更友好的输出。

## 10. 2026-06-23 集成测试前收尾进度

继续完成：

- WireGuard 网络配置。
  - `WgBinManager.StartInterface` 在 UAPI 配置后会应用 IPv4 地址、MTU、DNS 与 IPv4 AllowedIPs 路由。
  - `StopInterface` 会删除本次启动添加的路由。
  - 修正 `wgconfig` 地址解析：`Address = 10.0.0.2/24` 现在保留主机 IP `10.0.0.2`，不再误用网络地址。
- DDNS watcher。
  - 新增 `daemon/watcher.go`。
  - 服务运行中会轮询接口配置目录，新增/删除/修改 `.conf` 后同步刷新 DDNS monitor。
  - `DDNSMonitor.SetInterfaces` 会保留仍存在 peer 的 last-known IP，避免无变化时重复更新。
- CLI 测试。
  - 新增 `cmd/wg-quick-win/main_test.go`。
  - 覆盖 `--config`、参数校验、内存 IPC 调用。
- IPC 安全描述符收紧。
  - NamedPipe SDDL 加入 medium integrity label：`S:(ML;;NW;;;ME)`。
- 文档、示例与预检脚本。
  - 新增 `README.md`。
  - 新增 `examples/config.toml`。
  - 新增 `examples/interfaces/wg0.conf`。
  - 新增 `scripts/integration-check.ps1`。

验证：

```text
go test ./...
go build -o .\bin\wg-quick-win.exe .\cmd\wg-quick-win
.\bin\wg-quick-win.exe --help
.\scripts\integration-check.ps1
```

结果：

- 单元测试通过。
- CLI 构建通过。
- CLI help 正常。
- 集成预检脚本通过。

当前状态：

- 项目已达到本地 Windows 集成测试前状态。
- 尚未 push。
- 当前仍需真实管理员环境、真实 WgBin/Wintun、真实接口配置来验证服务安装、NamedPipe IPC、网络配置、路由、DNS 和 DDNS 端点更新。

## 11. 2026-06-23 Windows 集成测试结果

测试使用本地真实 WireGuard/WgBin 环境完成。为避免提交环境细节，本节不记录真实接口名、密钥、内网地址、endpoint、WgBin 私有路径或 DNS 结果。

集成中发现并修复：

- IPC 放权不能来自普通 TOML 配置。
  - 已改为安装时选择，并写入 Windows 服务 `binPath`：`service --config ... --allow-interactive-ipc`。
  - 这需要管理员权限修改服务配置，避免普通用户改配置文件绕过 IPC 策略。
- `wireguard-mix.exe` 依赖同目录 `wintun.dll`。
  - 已在 WgBin 启动前解析可执行文件、设置工作目录，并将 Wintun 目录 prepend 到子进程 `PATH`。
- 域名 endpoint 必须先由 wg-quick-win resolver 解析为 IP。
  - 启动接口前会使用配置的 system/SOCKS5/HTTP/DoT/DoH/cache resolver 解析域名。
  - 运行中 `ddns-update` 会读取当前 peer endpoint，IP 未变化时跳过更新，避免无意义重写 endpoint。

已通过：

- `go test ./...`
- CLI 构建。
- 服务安装、启动、停止、卸载。
- 普通非提升 CLI `status`（安装时启用 `--allow-interactive-ipc`）。
- 接口 `up`、`status`、`wg show`、`ddns-update`、`down`。
- WgBin 进程启动和退出。
- IPv4 地址、DNS、路由配置与清理。
- 服务重启后发现已有 WireGuard 接口。
