# Windows wg-quick 实现计划

## 实现策略

采用**自底向上**的实现策略：
1. 先实现独立的底层模块（可单元测试）
2. 用 PsExec 测试模块功能
3. 实现服务层，管理和调用底层模块
4. 实现 IPC 通信，暴露服务功能
5. 最后实现 CLI 交互

## 目录结构

```
wg-quick-win/
├── cmd/                    # CLI 命令入口（最后实现）
│   ├── main.go
│   ├── root.go
│   ├── up.go
│   ├── down.go
│   ├── status.go
│   ├── install.go
│   ├── uninstall.go
│   └── service.go
├── daemon/                 # Windows 服务实现
│   ├── service.go          # 服务主逻辑
│   ├── daemon.go           # 守护进程
│   ├── ddns.go             # DDNS 监控
│   ├── watcher.go          # 接口监控
│   └── install.go          # 服务安装/卸载
├── ipc/                    # IPC 通信
│   ├── server.go           # IPC 服务器
│   ├── client.go           # IPC 客户端
│   ├── protocol.go         # 通信协议
│   └── security.go         # 安全验证
├── wgconfig/               # 配置解析（首先实现）
│   ├── parser.go           # 配置文件解析
│   ├── interface.go        # 接口配置
│   └── global.go           # 全局配置
├── resolver/               # DNS 解析器（首先实现）
│   ├── resolver.go         # 解析器接口
│   ├── socks5.go           # SOCKS5H 解析
│   ├── http.go             # HTTP 代理解析
│   ├── dot.go              # DoT 解析
│   ├── doh.go              # DoH 解析
│   └── cache.go            # DNS 缓存
├── wireguard/              # WireGuard 管理
│   ├── manager.go          # WgBin 管理器
│   ├── instance.go         # WgBin 实例
│   ├── uapi.go             # UAPI 通信
│   └── netsh.go            # Windows 网络配置
├── pkg/                    # 公共库
│   ├── logger/             # 日志（首先实现）
│   └── utils/              # 工具函数
└── plans/                  # 设计文档
    ├── architecture.md
    └── implementation-plan.md
```

---

## Phase 0: Logger 模块 (pkg/logger)

### 目标
实现结构化日志记录器，参考 [`mihomo-config-merge/internal/logger/logger.go`](../../usync/mihomo-config-merge/internal/logger/logger.go)。

### 任务列表

#### 0.1 日志级别定义
- [ ] 创建 [`pkg/logger/logger.go`](pkg/logger/logger.go)
- [ ] 定义 `LogLevel` 类型和常量：
  ```go
  type LogLevel int
  
  const (
      TraceLevel LogLevel = iota
      DebugLevel
      InfoLevel
      WarnLevel
      ErrorLevel
      CriticalLevel
  )
  ```
- [ ] 实现 `String()` 方法
- [ ] 实现 `ParseLogLevel(s string) LogLevel` 函数

#### 0.2 Logger 结构
- [ ] 定义 `Logger` 结构：
  ```go
  type Logger struct {
      mu           sync.RWMutex
      consoleLevel LogLevel
      fileLevel    LogLevel
      consoleOut   io.Writer
      fileOut      io.Writer
      tag          string
  }
  ```
- [ ] 定义 `Config` 结构：
  ```go
  type Config struct {
      ConsoleLevel string `yaml:"console_level"`
      FileLevel    string `yaml:"file_level"`
      LogFile      string `yaml:"log_file"`
      Tag          string `yaml:"tag"`
  }
  ```

#### 0.3 日志方法
- [ ] 实现 `New(cfg Config) *Logger` 构造函数
- [ ] 实现 `log(level LogLevel, tag string, msg string)` 内部方法
- [ ] 实现 `Trace/Debug/Info/Warn/Error/Critical` 方法
- [ ] 实现 `Tracef/Debugf/Infof/Warnf/Errorf/Criticalf` 格式化方法
- [ ] 实现 `WithTag(tag string) *Logger` 方法
- [ ] 实现 `SetConsoleLevel(level LogLevel)` 方法
- [ ] 实现 `SetFileLevel(level LogLevel)` 方法
- [ ] 实现 `Close() error` 方法

#### 0.4 辅助函数
- [ ] 实现 `formatMessage()` 日志格式化
- [ ] 实现 `findCaller()` 查找调用者位置
- [ ] 实现 `getGoID()` 获取 goroutine ID（可选）

#### 0.5 单元测试
- [ ] 编写日志级别解析测试
- [ ] 编写日志输出格式测试
- [ ] 编写文件输出测试

### 验收标准
- [ ] 日志格式正确：`[2026.04.01 09:16] [MAIN] INFO    | main.go:123: message`
- [ ] 控制台和文件独立控制日志级别
- [ ] `WithTag()` 创建带标签的子记录器
- [ ] 单元测试覆盖率 > 80%

---

## Phase 1: 配置解析模块 (wgconfig)

### 目标
实现 WireGuard 配置文件和全局 TOML 配置的解析，支持所有配置项。

### 任务列表

#### 1.1 接口配置结构
- [ ] 创建 [`wgconfig/interface.go`](wgconfig/interface.go)
- [ ] 定义 `InterfaceConfig` 结构：
  ```go
  type InterfaceConfig struct {
      Name        string
      PrivateKey  wgtypes.Key
      PublicKey   wgtypes.Key  // 由私钥推导
      Address     []net.IPNet
      DNS         []net.IP
      MTU         int
      Table       *int
      WgBin       string       // 每接口 WgBin 路径（新增）
      PreUp       []string
      PostUp      []string
      PreDown     []string
      PostDown    []string
      Peers       []PeerConfig
  }
  
  type PeerConfig struct {
      PublicKey    wgtypes.Key
      PresharedKey *wgtypes.Key
      Endpoint     *net.UDPAddr
      AllowedIPs   []net.IPNet
      Keepalive    time.Duration
  }
  ```

**注意**: `SkipDDNS` 字段已移除，改为通过全局配置的 `ddns.skip_ifaces` / `ddns.only_ifaces` 控制。

#### 1.2 接口配置解析
- [ ] 实现 `ParseInterfaceConfig(path string) (*InterfaceConfig, error)`
- [ ] 支持 INI 格式解析
- [ ] 支持注释处理
- [ ] 支持多值配置（Address, DNS, AllowedIPs）
- [ ] 支持可选配置项
- [ ] 实现私钥到公钥的推导

#### 1.3 全局配置结构
- [ ] 创建 [`wgconfig/global.go`](wgconfig/global.go)
- [ ] 定义 `GlobalConfig` 结构：
  ```go
  type GlobalConfig struct {
      Log         LogConfig
      StartOnBoot AutoStartConfig
      DDNS        DDNSConfig
      EnhancedDNS DNSConfig
      WireGuard   WireGuardConfig
  }
  
  type LogConfig struct {
      Level        string `toml:"level"`
      File         string `toml:"file"`
      ConsoleLevel string `toml:"console_level"`  // 可选
      FileLevel    string `toml:"file_level"`     // 可选
  }
  
  type AutoStartConfig struct {
      Enabled    bool     `toml:"enabled"`
      SkipIfaces []string `toml:"skip_ifaces"`
      OnlyIfaces []string `toml:"only_ifaces"`
      ConfigDir  string   `toml:"config_dir"`
  }
  
  type DDNSConfig struct {
      Enabled      bool          `toml:"enabled"`
      Interval     time.Duration `toml:"interval"`
      HandshakeMax time.Duration `toml:"handshake_max"`
      SkipIfaces   []string      `toml:"skip_ifaces"`
      OnlyIfaces   []string      `toml:"only_ifaces"`
  }
  
  type DNSConfig struct {
      DefaultResolver string
      SOCKS5          SOCKS5Config
      HTTP            HTTPConfig
      DoT             DoTConfig
      DoH             DoHConfig
      Cache           CacheConfig
  }
  ```

#### 1.4 全局配置解析
- [ ] 实现 `ParseGlobalConfig(path string) (*GlobalConfig, error)`
- [ ] 支持 TOML 格式解析
- [ ] 实现默认值填充
- [ ] 实现配置验证

#### 1.5 单元测试
- [ ] 编写接口配置解析测试
- [ ] 编写全局配置解析测试
- [ ] 编写 `skip_ifaces` / `only_ifaces` 逻辑测试
- [ ] 编写边界条件测试
- [ ] 使用 PsExec 在 SYSTEM 权限下测试

### 验收标准
- [ ] 能够正确解析 wg-quick-op 格式的配置文件
- [ ] 能够正确解析与 wg-quick-op 行为一致的 TOML 配置
- [ ] `skip_ifaces` / `only_ifaces` 逻辑正确
- [ ] 所有配置项有合理的默认值
- [ ] 单元测试覆盖率 > 80%

---

## Phase 2: DNS 解析器模块 (resolver)

### 目标
实现多种 DNS 解析方式，支持防 DNS 污染。

### 任务列表

#### 2.1 解析器接口
- [ ] 创建 [`resolver/resolver.go`](resolver/resolver.go)
- [ ] 定义 `Resolver` 接口：
  ```go
  type Resolver interface {
      Resolve(ctx context.Context, host string) ([]net.IP, error)
  }
  ```
- [ ] 定义 `ResolverConfig` 结构
- [ ] 实现 `NewResolver(config DNSConfig) (Resolver, error)` 工厂函数

#### 2.2 系统 DNS 解析器
- [ ] 创建 [`resolver/system.go`](resolver/system.go)
- [ ] 实现 `SystemResolver` 结构
- [ ] 使用 `net.LookupIP()` 实现
- [ ] 实现超时控制

#### 2.3 SOCKS5H 解析器
- [ ] 创建 [`resolver/socks5.go`](resolver/socks5.go)
- [ ] 实现 `Socks5Resolver` 结构
- [ ] 实现 SOCKS5 协议握手
- [ ] 实现域名在代理端解析（ATYP=0x03）
- [ ] 实现连接复用

#### 2.4 HTTP 代理解析器
- [ ] 创建 [`resolver/http.go`](resolver/http.go)
- [ ] 实现 `HTTPResolver` 结构
- [ ] 实现 HTTP CONNECT 隧道
- [ ] 通过隧道进行 DNS 解析

#### 2.5 DoT 解析器
- [ ] 创建 [`resolver/dot.go`](resolver/dot.go)
- [ ] 实现 `DoTResolver` 结构
- [ ] 实现 DNS over TLS 协议（RFC 7858）
- [ ] 实现 TLS 握手和证书验证
- [ ] 支持多个 DoT 服务器故障转移

#### 2.6 DoH 解析器
- [ ] 创建 [`resolver/doh.go`](resolver/doh.go)
- [ ] 实现 `DoHResolver` 结构
- [ ] 实现 DNS over HTTPS 协议（RFC 8484）
- [ ] 实现 JSON 格式响应解析
- [ ] 实现多个端点故障转移

#### 2.7 DNS 缓存
- [ ] 创建 [`resolver/cache.go`](resolver/cache.go)
- [ ] 实现 `CachingResolver` 装饰器
- [ ] 实现 LRU 缓存
- [ ] 实现 TTL 管理
- [ ] 实现缓存统计

#### 2.8 单元测试
- [ ] 编写各解析器单元测试
- [ ] 编写缓存测试
- [ ] 编写故障转移测试
- [ ] 使用 PsExec 测试实际 DNS 查询

### 验收标准
- [ ] 所有解析器类型正常工作
- [ ] DNS 缓存有效减少查询
- [ ] 故障转移机制正常
- [ ] 单元测试覆盖率 > 80%

---

## Phase 3: WireGuard 接口管理 (wireguard)

### 目标
实现 WireGuard 接口的启动、停止、配置功能，支持每接口 WgBin。

### 任务列表

#### 3.1 WgBin 实例管理
- [ ] 创建 [`wireguard/instance.go`](wireguard/instance.go)
- [ ] 定义 `WgBinInstance` 结构：
  ```go
  type WgBinInstance struct {
      InterfaceName string
      BinPath       string
      Process       *os.Process
      UAPIConn      net.Conn
      Cancel        context.CancelFunc
      ExitChan      chan error
  }
  ```
- [ ] 实现 `Start()` 方法 - 启动 WgBin 进程
- [ ] 实现 `Stop()` 方法 - 优雅停止进程
- [ ] 实现 `Wait()` 方法 - 等待进程退出
- [ ] 实现进程退出信号处理（Ctrl+Break）

#### 3.2 UAPI 通信
- [ ] 创建 [`wireguard/uapi.go`](wireguard/uapi.go)
- [ ] 实现 `UAPIClient` 结构
- [ ] 实现连接到 UAPI NamedPipe
- [ ] 实现 `SetConfig(config *wgtypes.Config) error`
- [ ] 实现 `GetConfig() (*wgtypes.Config, error)`
- [ ] 实现 `GetDevice() (*wgtypes.Device, error)`

#### 3.3 Windows 网络配置
- [ ] 创建 [`wireguard/netsh.go`](wireguard/netsh.go)
- [ ] 实现 `SetIPAddress(iface, ip, mask string) error`
- [ ] 实现 `SetMTU(iface string, mtu int) error`
- [ ] 实现 `AddRoute(dest, iface string, metric int) error`
- [ ] 实现 `DeleteRoute(dest, iface string) error`
- [ ] 实现 `SetDNS(iface string, dns []net.IP) error`

#### 3.4 WgBin 管理器
- [ ] 创建 [`wireguard/manager.go`](wireguard/manager.go)
- [ ] 实现 `WgBinManager` 结构：
  ```go
  type WgBinManager struct {
      mu          sync.RWMutex
      instances   map[string]*WgBinInstance
      defaultBin  string
      configDir   string
  }
  ```
- [ ] 实现 `StartInterface(cfg *wgconfig.InterfaceConfig) error`
- [ ] 实现 `StopInterface(name string) error`
- [ ] 实现 `GetStatus(name string) (*Status, error)`
- [ ] 实现 `ListInterfaces() []string`

#### 3.5 脚本钩子执行
- [ ] 创建 [`wireguard/hooks.go`](wireguard/hooks.go)
- [ ] 实现 `ExecuteHook(hooks []string, ifaceName string) error`
- [ ] 支持 `%i` 变量替换
- [ ] 实现命令超时控制

#### 3.6 单元测试
- [ ] 编写 WgBin 实例管理测试（需要 WgBin 二进制）
- [ ] 编写网络配置测试（需要管理员权限）
- [ ] 使用 PsExec 在 SYSTEM 权限下测试
- [ ] 编写 Mock 测试 UAPI 通信

### 验收标准
- [ ] 能够启动和停止 WireGuard 接口
- [ ] 支持每接口 WgBin 配置
- [ ] IP/路由/DNS 配置正确
- [ ] 脚本钩子正常执行
- [ ] 进程优雅退出，无残留

---

## Phase 4: Windows 服务框架 (daemon)

### 目标
实现 Windows 服务，管理和调用底层模块。

### 任务列表

#### 4.1 服务安装/卸载
- [ ] 创建 [`daemon/install.go`](daemon/install.go)
- [ ] 实现 `Install(configPath string) error` - 注册 Windows 服务
- [ ] 实现 `Uninstall() error` - 卸载 Windows 服务
- [ ] 实现 `IsInstalled() (bool, error)` - 检查服务是否已安装
- [ ] 实现服务二进制路径配置

#### 4.2 服务主逻辑
- [ ] 创建 [`daemon/service.go`](daemon/service.go)
- [ ] 实现 `Service` 结构，实现 `svc.Handler` 接口
- [ ] 处理 `Start` 控制命令
- [ ] 处理 `Stop` 控制命令
- [ ] 处理 `Shutdown` 控制命令
- [ ] 实现服务状态报告

#### 4.3 服务初始化
- [ ] 创建 [`daemon/init.go`](daemon/init.go)
- [ ] 实现配置加载
- [ ] 实现日志初始化
- [ ] 实现 WgBinManager 初始化
- [ ] 实现 DNS Resolver 初始化

#### 4.4 开机自启动
- [ ] 创建 [`daemon/autostart.go`](daemon/autostart.go)
- [ ] 实现 `StartOnBoot()` 函数
- [ ] 实现配置目录扫描
- [ ] 实现 `only_ifaces` / `skip_ifaces` 过滤
- [ ] 实现接口启动队列（带重试）

#### 4.5 守护进程
- [ ] 创建 [`daemon/daemon.go`](daemon/daemon.go)
- [ ] 实现主运行循环
- [ ] 实现子模块协调
- [ ] 实现优雅关闭

### 验收标准
- [ ] 服务能够正确安装和卸载
- [ ] 服务能够在 SCM 管理下启动/停止
- [ ] 服务启动时自动启动配置的接口
- [ ] 服务关闭时优雅停止所有接口

---

## Phase 5: DDNS 监控模块 (daemon/ddns)

### 目标
实现 DDNS 端点监控和自动更新功能。

### 任务列表

#### 5.1 DDNS 监控器
- [ ] 创建 [`daemon/ddns.go`](daemon/ddns.go)
- [ ] 实现 `DDNSMonitor` 结构：
  ```go
  type DDNSMonitor struct {
      mu                sync.RWMutex
      config            *wgconfig.DDNSConfig
      resolver          resolver.Resolver
      wgManager         *wireguard.WgBinManager
      interfaces        map[string]*InterfaceMonitor
  }
  
  type InterfaceMonitor struct {
      Name                string
      Config              *wgconfig.InterfaceConfig
      UnresolvedEndpoints map[wgtypes.Key]string
      LastKnownIPs        map[wgtypes.Key]net.IP
      LastHandshake       map[wgtypes.Key]time.Time
  }
  ```

#### 5.2 定时检查循环
- [ ] 实现 `Run()` 主循环
- [ ] 实现定时检查（ticker）
- [ ] 实现握手超时检测
- [ ] 实现域名解析触发

#### 5.3 端点更新
- [ ] 实现 `UpdateEndpoint(iface, peer string, newIP net.IP) error`
- [ ] 实现 Peer Endpoint 更新
- [ ] 实现 `wg set` 命令下发
- [ ] 实现连接验证

#### 5.4 跳过 DDNS 配置
- [ ] 实现全局 `ddns.skip_ifaces` 过滤
- [ ] 实现全局 `ddns.only_ifaces` 过滤
- [ ] 实现每接口 `SkipDDNS` 配置
- [ ] 实现配置优先级处理

#### 5.5 接口监控
- [ ] 创建 [`daemon/watcher.go`](daemon/watcher.go)
- [ ] 实现接口创建/删除事件监控
- [ ] 实现动态添加/移除 DDNS 监控

#### 5.6 单元测试
- [ ] 编写 DDNS 监控逻辑测试
- [ ] 编写端点更新测试
- [ ] 使用 Mock DNS 解析器测试
- [ ] 使用 PsExec 进行集成测试

### 验收标准
- [ ] DDNS 定时检查正常工作
- [ ] 端点 IP 变化时自动更新
- [ ] 跳过配置正确生效
- [ ] 失败重试机制正常

---

## Phase 6: IPC 通信模块 (ipc)

### 目标
实现安全的 NamedPipe IPC 通信。

### 任务列表

#### 6.1 通信协议
- [ ] 创建 [`ipc/protocol.go`](ipc/protocol.go)
- [ ] 定义消息头结构
- [ ] 定义请求类型枚举
- [ ] 定义请求/响应结构体
- [ ] 实现序列化/反序列化

#### 6.2 IPC 服务器
- [ ] 创建 [`ipc/server.go`](ipc/server.go)
- [ ] 实现 `Server` 结构
- [ ] 实现 NamedPipe 监听器创建
- [ ] 实现安全描述符配置（DACL）
- [ ] 实现客户端连接处理循环
- [ ] 实现请求路由分发

#### 6.3 IPC 客户端
- [ ] 创建 [`ipc/client.go`](ipc/client.go)
- [ ] 实现 `Client` 结构
- [ ] 实现 NamedPipe 拨号连接
- [ ] 实现请求发送
- [ ] 实现响应接收
- [ ] 实现超时处理

#### 6.4 安全验证
- [ ] 创建 [`ipc/security.go`](ipc/security.go)
- [ ] 实现 `ValidateClient(pipe net.Conn) error`
- [ ] 实现客户端令牌获取
- [ ] 实现 Administrators 组成员验证
- [ ] 实现进程完整性级别检查

#### 6.5 服务集成
- [ ] 在 [`daemon/service.go`](daemon/service.go) 中集成 IPC 服务器
- [ ] 实现 `Up` 请求处理
- [ ] 实现 `Down` 请求处理
- [ ] 实现 `Status` 请求处理
- [ ] 实现 `Sync` 请求处理
- [ ] 实现 `DDNSForceUpdate` 请求处理

#### 6.6 单元测试
- [ ] 编写协议序列化测试
- [ ] 编写安全验证测试
- [ ] 编写 IPC 通信测试
- [ ] 使用 PsExec 测试权限验证

### 验收标准
- [ ] CLI 能够通过 IPC 与服务通信
- [ ] 非管理员用户被拒绝访问
- [ ] 低完整性进程被拒绝访问
- [ ] 请求/响应正确序列化
- [ ] 超时和错误处理正常

---

## Phase 7: CLI 命令实现 (cmd)

### 目标
实现用户交互的 CLI 命令。

### 任务列表

#### 7.1 根命令
- [ ] 创建 [`cmd/main.go`](cmd/main.go)
- [ ] 创建 [`cmd/root.go`](cmd/root.go)
- [ ] 实现全局标志（--config, --verbose）
- [ ] 实现日志初始化

#### 7.2 服务管理命令
- [ ] 创建 [`cmd/install.go`](cmd/install.go) - `wg-quick-win install`
- [ ] 创建 [`cmd/uninstall.go`](cmd/uninstall.go) - `wg-quick-win uninstall`
- [ ] 创建 [`cmd/service.go`](cmd/service.go) - `wg-quick-win service`

#### 7.3 接口管理命令
- [ ] 创建 [`cmd/up.go`](cmd/up.go) - `wg-quick-win up <iface>`
- [ ] 创建 [`cmd/down.go`](cmd/down.go) - `wg-quick-win down <iface>`
- [ ] 创建 [`cmd/status.go`](cmd/status.go) - `wg-quick-win status [iface]`
- [ ] 创建 [`cmd/sync.go`](cmd/sync.go) - `wg-quick-win sync <iface>`

#### 7.4 DDNS 命令
- [ ] 创建 [`cmd/ddns.go`](cmd/ddns.go) - `wg-quick-win ddns-update <iface>`

#### 7.5 输出格式化
- [ ] 实现人类可读的输出
- [ ] 实现 JSON 格式输出（可选）
- [ ] 实现错误消息友好提示

### 验收标准
- [ ] 所有 CLI 命令正常工作
- [ ] 输出清晰易懂
- [ ] 错误消息友好
- [ ] 帮助信息完整

---

## Phase 8: 完善与测试

### 任务列表

#### 8.1 错误处理
- [ ] 定义统一错误类型
- [ ] 实现错误包装
- [ ] 实现友好的错误消息

#### 8.2 日志系统
- [ ] 实现结构化日志
- [ ] 实现日志轮转
- [ ] 实现审计日志

#### 8.3 文档
- [ ] 编写 README.md
- [ ] 编写配置示例
- [ ] 编写使用指南

#### 8.4 测试
- [ ] 编写集成测试脚本
- [ ] 进行手动测试
- [ ] 修复发现的 bug

---

## 依赖关系图

```mermaid
graph TD
    P1[Phase 1: wgconfig] --> P3
    P1[Phase 1: wgconfig] --> P4
    P2[Phase 2: resolver] --> P5
    P3[Phase 3: wireguard] --> P4
    P3[Phase 3: wireguard] --> P5
    P4[Phase 4: daemon] --> P6
    P5[Phase 5: ddns] --> P4
    P6[Phase 6: ipc] --> P7
    P7[Phase 7: cmd] --> P8
    P8[Phase 8: 完善]
```

---

## 测试策略

### 单元测试
- 每个模块独立测试
- 使用 Mock 隔离外部依赖
- 目标覆盖率 > 80%

### 集成测试
- 使用 PsExec 在 SYSTEM 权限下测试
- 测试真实场景
- 验证模块间交互

### 手动测试
- 完整功能测试
- 边界条件测试
- 错误恢复测试

---

## 下一步行动

1. **确认实现计划** - 审阅本计划并确认
2. **开始 Phase 1** - 切换到 Code 模式，实现 wgconfig 模块
3. **编写单元测试** - 确保配置解析正确
