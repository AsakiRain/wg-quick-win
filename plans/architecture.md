# Windows wg-quick 架构设计文档

## 1. 项目概述

本项目旨在 Windows 平台上实现一个功能完整的 wg-quick 工具，参考 wg-quick-op 的设计，支持：
- **每接口 WgBin**: 每个接口配置文件可独立指定用户空间 WireGuard 二进制
- **增强 DNS 解析**: 支持 SOCKS5H/HTTP 代理，支持 DoT/DoH 查询模式，防止 DNS 污染
- **自动启动**: 服务开机自动监控目录并启动配置的接口
- **灵活控制**: 通过全局配置的 `skip_ifaces` 和 `only_ifaces` 控制 DDNS 和开机启动
- **自动 DDNS 端点更新**: 持续监控端点变化，保持连接稳定
- **以 Windows 服务方式运行**: 实现无状态管理
- **安全的 IPC 通信机制**: 防止未授权访问和 RCE 攻击

## 1.5 Logger 设计

参考 [`mihomo-config-merge/internal/logger/logger.go`](../../usync/mihomo-config-merge/internal/logger/logger.go) 实现。

### 日志级别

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

### Logger 结构

```go
type Logger struct {
    mu           sync.RWMutex
    consoleLevel LogLevel
    fileLevel    LogLevel
    consoleOut   io.Writer
    fileOut      io.Writer
    tag          string  // 用于标识日志来源，如 "DDNS", "UAPI", "NETSH" 等
}

type Config struct {
    ConsoleLevel string `toml:"console_level"`
    FileLevel    string `toml:"file_level"`
    LogFile      string `toml:"log_file"`
    Tag          string `toml:"tag"`  // 程序可自由设置，如 goroutine_id 等
}
```

### 日志格式

```
[2026.04.01 09:16] [WG-QUICK-WIN] INFO    | main.go:123: service started
[2026.04.01 09:16] [DDNS] INFO    | ddns.go:45: endpoint updated
[2026.04.01 09:16] [UAPI-goroutine_123] DEBUG | uapi.go:89: config sent
```

### 功能特性

- 支持控制台和文件双输出
- 独立控制控制台和文件的日志级别
- 自动获取调用者文件名和行号
- 支持带标签的日志记录器 (`WithTag()`) - tag 可自由设置，如模块名、goroutine_id 等
- 支持格式化输出 (`Infof()`, `Debugf()` 等)

### 使用示例

```go
// 创建主日志记录器
logger := logger.New(logger.Config{
    ConsoleLevel: "INFO",
    FileLevel:    "DEBUG",
    LogFile:      "C:\\ProgramData\\wg-quick-win\\logs\\service.log",
    Tag:          "WG-QUICK-WIN",
})

// 记录日志
logger.Info("service started")
logger.Debugf("interface %s configured", ifaceName)

// 创建带标签的子记录器（如用于特定模块）
ddnsLogger := logger.WithTag("DDNS")
ddnsLogger.Info("DDNS monitor started")

// 也可以用于标识 goroutine
go func() {
    goLogger := logger.WithTag(fmt.Sprintf("goroutine_%d", goID))
    goLogger.Info("goroutine started")
}()
```

## 2. 参考项目分析

### 2.1 wg-quick-op (Linux/OpenWrt)
- **架构**: CLI + 后台守护进程
- **服务管理**: systemd/init.d
- **DDNS**: 定期解析域名端点并更新 WireGuard 配置
- **配置**: `/etc/wireguard/` + `/etc/wg-quick-op.toml`

### 2.2 wg-mix (Windows Python)
- **架构**: Python 管理器 + Go 引擎 (wireguard-mix.exe)
- **提权方式**: PsExec 提升到 SYSTEM 权限
- **通信**: 进程组 + 信号控制
- **网络配置**: netsh 配置 IP/MTU/路由

### 2.3 wireguard-mix (Go WireGuard)
- **核心**: 用户空间 WireGuard 协议实现
- **TUN 设备**: Wintun 驱动
- **IPC**: Windows NamedPipe (UAPI)
- **安全**: NamedPipe 支持 SID 验证

## 3. 整体架构设计

### 3.1 系统架构图

```mermaid
graph TB
    subgraph UserContext [用户上下文]
        CLI[wg-quick-win CLI]
        Config[配置文件 /etc/wireguard/]
    end

    subgraph ServiceContext [SYSTEM 服务上下文]
        SVC[wg-quick-win Service]
        subgraph ServiceModules [服务模块]
            SVCWG[WireGuard 管理器]
            SVCDDNS[DDNS 监控器]
            SVCIPC[IPC 服务器]
            SVCSVC[Windows 服务控制]
        end
    end

    subgraph WireGuardLayer [WireGuard 层]
        WGBIN[用户空间 wg/WgBin]
        WINTUN[Wintun 驱动]
        UAPI[UAPI NamedPipe]
    end

    subgraph SystemLayer [系统层]
        NETSH[netsh.exe]
        ROUTE[route.exe]
        DNS[DNS 解析]
        SCM[服务控制管理器]
    end

    CLI -- 安全 NamedPipe IPC --> SVCIPC
    SVC --> SVCWG
    SVC --> SVCDDNS
    SVC --> SVCSVC
    SVCWG -- 启动/配置 --> WGBIN
    SVCWG -- 配置 IP/路由 --> NETSH
    SVCWG -- 配置路由 --> ROUTE
    WGBIN -- UAPI --> UAPI
    WGBIN -- TUN 设备 --> WINTUN
    SVCDDNS -- DNS 查询 --> DNS
    CLI -- 读取 --> Config
    SVC -- 读取 --> Config
    SVCSVC -- 注册/控制 --> SCM
```

### 3.2 组件说明

| 组件 | 权限 | 职责 |
|------|------|------|
| CLI | 用户权限 | 解析用户命令，通过 IPC 与服务通信 |
| Service | SYSTEM 权限 | 执行高权限操作，管理 WireGuard 接口 |
| IPC Server | SYSTEM 权限 | 处理 CLI 请求，验证调用者身份 |
| DDNS Monitor | SYSTEM 权限 | 监控端点变化，触发配置更新 |
| WgBin | SYSTEM 权限 | 用户空间 WireGuard 实现 |

## 4. Windows 服务设计

### 4.1 服务注册

### 4.2 开机自动启动配置

服务支持配置自动监控目录，在系统启动时自动启动指定的 WireGuard 接口。

```toml
# C:\ProgramData\wg-quick-win\config.toml

[start_on_boot]
# 启用开机自动启动
enabled = true

# 在 only_ifaces 和 skip_ifaces 之间的选择：
# - 如果 only_ifaces 非空，则仅启动列表中指定的接口
# - 如果 only_ifaces 为空，则启动所有接口（skip_ifaces 除外）
# - skip_ifaces 仅在 only_ifaces 为空时生效

# 跳过自动启动的接口列表
skip_ifaces = ["wg-test", "wg-debug"]

# 仅自动启动的接口列表（优先级高于 skip_ifaces）
only_ifaces = ["wg-home", "wg-work"]
```

### 4.3 接口目录监控

服务启动时自动扫描配置目录中的所有 `.conf` 文件：

```go
type AutoStartConfig struct {
    // 启用开机自动启动
    Enabled bool `toml:"enabled"`
    
    // 仅启动指定的接口
    OnlyIfaces []string `toml:"only_ifaces"`
    
    // 跳过自动启动的接口
    SkipIfaces []string `toml:"skip_ifaces"`
    
    // 配置文件目录
    ConfigDir string `toml:"config_dir"`
}

func (s *Service) startInterfacesOnBoot() {
    if !s.config.AutoStart.Enabled {
        log.Info().Msg("auto start disabled")
        return
    }
    
    // 扫描配置目录
    configs := s.scanConfigDirectory(s.config.AutoStart.ConfigDir)
    
    for iface, cfg := range configs {
        // 检查是否在 only_ifaces 列表中
        if len(s.config.AutoStart.OnlyIfaces) > 0 {
            if !slices.Contains(s.config.AutoStart.OnlyIfaces, iface) {
                log.Info().Str("iface", iface).Msg("skipped: not in only_ifaces")
                continue
            }
        }
        
        // 检查是否在 skip_ifaces 列表中
        if slices.Contains(s.config.AutoStart.SkipIfaces, iface) {
            log.Info().Str("iface", iface).Msg("skipped: in skip_ifaces")
            continue
        }
        
        // 异步启动接口
        go s.startInterface(iface, cfg)
    }
}
```

### 4.4 服务生命周期


```mermaid
sequenceDiagram
    participant CLI
    participant SCM as 服务控制管理器
    participant SVC as 服务进程
    participant REG as 注册表

    CLI->>CLI: install 命令
    CLI->>SVC: 创建服务 (sc create)
    SVC->>SCM: 注册服务
    SCM->>REG: 写入服务配置
    SCM-->>SVC: 服务已注册
    SVC-->>CLI: 安装完成
```

### 4.5 服务生命周期

```mermaid
stateDiagram-v2
    [*] --> Stopped: 初始状态
    Stopped --> Starting: Start 命令
    Starting --> Running: 初始化完成
    Running --> Stopping: Stop 命令
    Stopping --> Stopped: 清理完成
    Running --> Error: 发生错误
    Error --> Stopped: 自动/手动恢复
    Stopped --> [*]: 卸载服务
```

### 4.6 服务配置

服务将以以下配置注册：
- **服务名**: `wg-quick-win`
- **显示名**: `WireGuard Quick for Windows`
- **启动类型**: 自动 (Automatic) - 支持开机启动接口
- **登录账户**: LocalSystem
- **依赖服务**: Wintun 驱动 (如果存在)

## 5. 增强 DNS 解析设计

### 5.1 DNS 污染问题

在某些网络环境中，DNS 查询可能被劫持或污染，导致 WireGuard 端点解析到错误的 IP 地址。为了解决这个问题，本设计支持多种 DNS 解析方式：

1. **SOCKS5H 代理**: 通过 SOCKS5 代理进行 DNS 解析，域名在代理服务器端解析
2. **HTTP 代理**: 通过 HTTP 代理进行 DNS 查询
3. **DoT (DNS over TLS)**: 加密的 DNS 查询，防止中间人攻击
4. **DoH (DNS over HTTPS)**: 基于 HTTPS 的 DNS 查询，难以被识别和拦截

### 5.2 DNS 解析器架构

```mermaid
graph TB
    subgraph DDNS[DDNS 监控器]
        RESOLVE[需要解析域名]
    end
    
    subgraph DNSRouter[DNS 路由器]
        ROUTE[选择解析器]
    end
    
    subgraph Resolvers[解析器]
        SOCKS5[SOCKS5H 代理]
        HTTP[HTTP 代理]
        DOT[DoT 解析器]
        DOH[DoH 解析器]
        SYSTEM[系统 DNS]
    end
    
    subgraph Cache[DNS 缓存]
        CACHE[LRU 缓存]
    end
    
    RESOLVE --> ROUTE
    ROUTE --> SOCKS5
    ROUTE --> HTTP
    ROUTE --> DOT
    ROUTE --> DOH
    ROUTE --> SYSTEM
    
    SOCKS5 --> CACHE
    HTTP --> CACHE
    DOT --> CACHE
    DOH --> CACHE
    SYSTEM --> CACHE
    
    CACHE --> RESOLVE
```

### 5.3 DNS 配置

```toml
# C:\ProgramData\wg-quick-win\config.toml

[enhanced_dns]
# 默认解析器类型：system, socks5, http, dot, doh
default_resolver = "doh"

# SOCKS5 代理配置
[enhanced_dns.socks5]
enabled = true
address = "127.0.0.1:1080"
# socks5h 表示域名在代理端解析
resolve_type = "socks5h"
timeout = 10

# HTTP 代理配置
[enhanced_dns.http]
enabled = false
address = "http://127.0.0.1:7890"
timeout = 10

# DoT 配置
[enhanced_dns.dot]
enabled = false
# DoT 服务器地址
servers = ["dns.google:853", "cloudflare-dns.com:853"]
# TLS 配置
insecure_skip_verify = false
server_name = "dns.google"
timeout = 10

# DoH 配置
[enhanced_dns.doh]
enabled = true
# DoH 端点
endpoints = [
    "https://dns.google/dns-query",
    "https://cloudflare-dns.com/dns-query",
    "https://dns.adguard.com/dns-query"
]
# HTTP 客户端配置
timeout = 10
user_agent = "wg-quick-win/1.0"

# DNS 缓存配置
[enhanced_dns.cache]
enabled = true
# 缓存大小（条目数）
max_entries = 1000
# TTL 配置（秒）
default_ttl = 300
max_ttl = 3600
min_ttl = 60

# ROA  finder 配置（用于验证 DNS 响应）
[enhanced_dns.roa_finder]
enabled = false
servers = ["223.5.5.5", "119.29.29.29"]
```

### 5.4 DNS 解析器实现

```go
type DNSResolver interface {
    Resolve(ctx context.Context, host string) ([]net.IP, error)
}

type Socks5Resolver struct {
    ProxyAddr string
    Timeout   time.Duration
}

type HTTPResolver struct {
    ProxyURL  *url.URL
    Timeout   time.Duration
}

type DoTResolver struct {
    Servers  []string
    TLSConfig *tls.Config
    Timeout   time.Duration
}

type DoHResolver struct {
    Endpoints []string
    Client    *http.Client
    Timeout   time.Duration
}

type CachingResolver struct {
    resolver DNSResolver
    cache    *lru.Cache
    ttl      time.Duration
}
```

### 5.5 DoH 解析器实现示例

```go
type DoHResolver struct {
    Endpoints []string
    Client    *http.Client
}

func (r *DoHResolver) Resolve(ctx context.Context, host string) ([]net.IP, error) {
    // DNS over HTTPS RFC 8484 格式
    // 使用 GET 方法
    dnsQuery, err := dns.NewMsg(host, dns.TypeA)
    if err != nil {
        return nil, err
    }
    
    // Base64 URL 编码 DNS 查询
    queryBase64 := base64.RawURLEncoding.EncodeToString(dnsQuery.Pack())
    
    for _, endpoint := range r.Endpoints {
        url := fmt.Sprintf("%s?name=%s&type=A", endpoint, queryBase64)
        
        req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
        if err != nil {
            continue
        }
        
        req.Header.Set("Accept", "application/dns-json")
        
        resp, err := r.Client.Do(req)
        if err != nil {
            continue
        }
        defer resp.Body.Close()
        
        if resp.StatusCode != http.StatusOK {
            continue
        }
        
        var result struct {
            Answer []struct {
                Data string `json:"data"`
                Type string `json:"type"`
            } `json:"Answer"`
        }
        
        if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
            continue
        }
        
        var ips []net.IP
        for _, ans := range result.Answer {
            if ans.Type == "A" {
                ip := net.ParseIP(ans.Data)
                if ip != nil {
                    ips = append(ips, ip)
                }
            }
        }
        
        if len(ips) > 0 {
            return ips, nil
        }
    }
    
    return nil, errors.New("all DoH endpoints failed")
}
```

## 6. IPC 通信安全设计

### 5.1 安全威胁模型

潜在攻击向量：
1. **未授权访问**: 恶意程序连接 IPC 端点
2. **命令注入**: 通过 IPC 发送恶意命令
3. **权限提升**: 利用 IPC 漏洞获取 SYSTEM 权限
4. **中间人攻击**: 拦截/篡改 IPC 通信

### 5.2 安全机制

```mermaid
graph LR
    subgraph ClientSide [客户端安全]
        AUTH1[进程令牌验证]
        AUTH2[用户 SID 检查]
    end

    subgraph TransportLayer [传输层安全]
        NP[NamedPipe]
        DACL[访问控制列表]
        IMP[模拟级别控制]
    end

    subgraph ServerSide [服务端安全]
        VALID1[命令白名单]
        VALID2[参数验证]
        VALID3[速率限制]
        AUDIT[操作审计]
    end

    AUTH1 --> NP
    AUTH2 --> NP
    NP --> DACL
    NP --> IMP
    DACL --> VALID1
    IMP --> VALID2
    VALID1 --> VALID3
    VALID2 --> VALID3
    VALID3 --> AUDIT
```

### 5.3 NamedPipe 安全配置

#### 5.3.1 管道创建 (服务端)

```go
// 安全 NamedPipe 配置
config := namedpipe.ListenConfig{
    // 仅允许 Administrators 和 SYSTEM 访问
    SecurityDescriptor: "D:(A;;GA;;;SY)(A;;GA;;;BA)",
    
    // 强制模拟级别为 SecurityIdentification
    // 防止客户端模拟到更高权限
    ImpersonationLevel: windows.SecurityIdentification,
    
    // 拒绝匿名连接
    AcceptAnonymous: false,
}
```

#### 5.3.2 客户端验证 (服务端)

```go
func validateClient(pipe *namedpipe.Conn) error {
    // 1. 获取客户端进程令牌
    token, err := GetClientToken(pipe)
    if err != nil {
        return err
    }
    defer token.Close()
    
    // 2. 验证用户 SID (必须是 Administrators 组成员)
    if !IsUserAdmin(token) {
        return errors.New("access denied: user not in Administrators group")
    }
    
    // 3. 验证进程完整性级别 (拒绝低完整性进程)
    integrityLevel, err := GetProcessIntegrityLevel(token)
    if err != nil {
        return err
    }
    if integrityLevel < windows.MandatoryLabelMedium {
        return errors.New("access denied: process integrity too low")
    }
    
    // 4. 可选：验证调用进程路径 (白名单)
    processPath, err := GetProcessPath(token)
    if err != nil {
        return err
    }
    if !IsPathWhitelisted(processPath) {
        return errors.New("access denied: process not whitelisted")
    }
    
    return nil
}
```

### 5.4 通信协议设计

#### 5.4.1 消息格式

```
+----------------+----------------+----------------+
|  Magic (4B)    |  Version (2B)  |  Type (2B)     |
+----------------+----------------+----------------+
|  RequestID (8B)                |  PayloadLen (4B)|
+----------------+----------------+----------------+
|  Payload (variable length)                      |
+-------------------------------------------------+
|  Signature (64B - Ed25519)                      |
+-------------------------------------------------+
```

#### 5.4.2 命令类型

| 命令 | 描述 | 权限要求 |
|------|------|----------|
| `Up` | 启动 WireGuard 接口 | Admin |
| `Down` | 停止 WireGuard 接口 | Admin |
| `Status` | 查询接口状态 | Admin/User |
| `Sync` | 同步配置 | Admin |
| `DDNSForceUpdate` | 强制 DDNS 更新 | Admin |
| `ServiceInstall` | 安装服务 | Admin |
| `ServiceUninstall` | 卸载服务 | Admin |

#### 5.4.3 响应格式

```go
type Response struct {
    RequestID uint64      `json:"request_id"`
    Success   bool        `json:"success"`
    Error     string      `json:"error,omitempty"`
    Data      interface{} `json:"data,omitempty"`
    Timestamp time.Time   `json:"timestamp"`
}
```

## 7. DDNS 自动更新模块设计

### 7.1 DDNS 工作流程

```mermaid
flowchart TD
    START[开始] --> INIT[初始化 DDNS 监控器]
    INIT --> LOAD[加载接口配置]
    LOAD --> EXTRACT[提取域名端点]
    EXTRACT --> SCHEDULE[设置定时任务]
    
    SCHEDULE --> WAIT{定时等待}
    WAIT --> CHECK{检查间隔}
    CHECK --> RESOLVE[解析域名端点]
    RESOLVE --> COMPARE{IP 是否变化}
    
    COMPARE -- 无变化 --> WAIT
    COMPARE -- 有变化 --> UPDATE[更新 WireGuard 配置]
    UPDATE --> VERIFY{验证连接}
    
    VERIFY -- 成功 --> WAIT
    VERIFY -- 失败 --> RETRY{重试次数 < 最大}
    RETRY -- 是 --> RESOLVE
    RETRY -- 否 --> ALERT[发送告警/日志]
    ALERT --> WAIT
```

### 7.2 端点监控策略

### 7.3 跳过 DDNS 配置

DDNS 功能的跳过/仅启用配置在全局配置文件中进行管理：

```toml
# C:\ProgramData\wg-quick-win\config.toml

[ddns]
# 启用 DDNS 功能
enabled = true

# DDNS 检查间隔（秒）
interval = 60

# 握手超时阈值（秒）
handshake_max = 150

# 跳过 DDNS 的接口列表
# 对于使用静态 IP 端点的接口，可以在此跳过 DDNS 检查
skip_ifaces = ["wg-static", "wg-local"]

# 仅启用 DDNS 的接口列表（优先级高于 skip_ifaces）
# 如果设置了 only_ifaces，则仅监控列表中的接口
only_ifaces = ["wg-dynamic"]
```

**注意**: `skip_ifaces` 和 `only_ifaces` 的选择逻辑：
- 如果 `only_ifaces` 非空，则仅监控列表中指定的接口
- 如果 `only_ifaces` 为空，则监控所有接口（`skip_ifaces` 除外）
- `skip_ifaces` 仅在 `only_ifaces` 为空时生效

### 7.5 DDNS 配置结构

```go
type DDNSConfig struct {
    // 启用 DDNS 功能
    Enabled bool `toml:"enabled"`
    
    // 检查间隔（秒）
    Interval time.Duration `toml:"interval"`
    
    // 握手超时阈值（秒）
    HandshakeMax time.Duration `toml:"handshake_max"`
    
    // 跳过 DDNS 的接口列表
    SkipIfaces []string `toml:"skip_ifaces"`
    
    // 仅启用 DDNS 的接口列表
    OnlyIfaces []string `toml:"only_ifaces"`
    
    // DNS 解析器配置
    Resolver DNSResolverConfig `toml:"resolver"`
}
```


```go
type DDNSConfig struct {
    // 检查间隔 (默认 60 秒)
    Interval time.Duration `toml:"interval"`
    
    // 握手超时阈值 (默认 150 秒)
    HandshakeTimeout time.Duration `toml:"handshake_timeout"`
    
    // 仅监控的接口列表
    InterfaceAllowList []string `toml:"allow_interfaces"`
    
    // 跳过的接口列表
    InterfaceDenyList []string `toml:"deny_interfaces"`
    
    // DNS 解析器配置
    Resolver DNSResolverConfig `toml:"resolver"`
}

type EndpointMonitor struct {
    InterfaceName     string
    UnresolvedEndpoints map[wgtypes.Key]string // PublicKey -> Domain
    LastKnownIPs      map[wgtypes.Key]net.IP
    LastHandshake     map[wgtypes.Key]time.Time
}
```

### 7.6 更新触发条件

1. **定时检查**: 每隔 `Interval` 检查一次
2. **握手超时**: 超过 `HandshakeTimeout` 未握手
3. **接口变化**: 检测到接口配置变化
4. **手动触发**: CLI 命令强制更新

## 8. 每接口 WgBin 支持

### 8.1 WireGuard 接口配置

WireGuard 接口配置文件格式与原版 wg-quick 保持一致，仅增加 `WgBin` 选项：

```ini
# C:\ProgramData\wg-quick-win\interfaces\wg0.conf

[Interface]
# 必填：私钥
PrivateKey = ABC123...

# 可选：接口地址（支持多个）
Address = 10.0.0.1/24

# 可选：DNS 服务器
DNS = 8.8.8.8, 8.8.4.4

# 可选：MTU
MTU = 1420

# 可选：用户空间 WireGuard 二进制路径（新增）
# 留空则使用内核模式或默认用户空间程序
WgBin = C:\Program Files\WireGuard\wireguard.exe

# 可选：脚本钩子
PreUp = netsh advfirewall firewall add rule ...
PostUp = route add ...

[Peer]
# 必填：公钥
PublicKey = XYZ789...

# 可选：预共享密钥
PresharedKey = <base64 编码的 PSK>

# 必填：允许的 IP 范围
AllowedIPs = 0.0.0.0/0

# 可选：端点（支持域名，会自动 DDNS）
Endpoint = example.com:51820
```

### 8.2 每接口 WgBin 配置

每个 WireGuard 接口配置文件可以独立指定使用的用户空间二进制程序：

```ini
# C:\ProgramData\wg-quick-win\interfaces\wg0.conf
[Interface]
PrivateKey = ABC123...
Address = 10.0.0.1/24
WgBin = C:\Program Files\WireGuard\wireguard.exe

[Peer]
PublicKey = XYZ789...
Endpoint = example.com:51820
AllowedIPs = 0.0.0.0/0
```

```ini
# C:\ProgramData\wg-quick-win\interfaces\wg1.conf
[Interface]
PrivateKey = DEF456...
Address = 10.0.1.1/24
# 使用不同的用户空间程序（例如测试版本）
WgBin = C:\Users\test\wireguard-dev.exe

[Peer]
PublicKey = GHI789...
Endpoint = peer.example.com:51820
AllowedIPs = 0.0.0.0/0
```

```ini
# C:\ProgramData\wg-quick-win\interfaces\wg2.conf
[Interface]
PrivateKey = JKL012...
Address = 10.0.2.1/24
# 不指定 WgBin，使用内核模式（如果可用）或默认用户空间程序

[Peer]
PublicKey = MNO345...
Endpoint = 1.2.3.4:51820
AllowedIPs = 0.0.0.0/0
```

```ini
# C:\ProgramData\wg-quick-win\interfaces\wg1.conf

[Interface]
PrivateKey = DEF456...
Address = 10.0.1.1/24
# 使用不同的用户空间程序（例如测试版本）
WgBin = C:\Users\test\wireguard-dev.exe

[Peer]
PublicKey = GHI789...
Endpoint = peer.example.com:51820
AllowedIPs = 0.0.0.0/0
```

```ini
# C:\ProgramData\wg-quick-win\interfaces\wg2.conf

[Interface]
PrivateKey = JKL012...
Address = 10.0.2.1/24
# 不指定 WgBin，使用内核模式（如果可用）或默认用户空间程序
# WgBin =

[Peer]
PublicKey = MNO345...
Endpoint = 1.2.3.4:51820
AllowedIPs = 0.0.0.0/0
```

### 8.3 接口配置结构

```go
type InterfaceConfig struct {
    wgtypes.Config
    
    // 地址列表
    Address []net.IPNet
    
    // DNS 服务器
    DNS []net.IP
    
    // MTU
    MTU int
    
    // 路由表
    Table *int
    
    // 每接口 WgBin 路径（可选）
    WgBin string
    
    // 脚本钩子
    PreUp    []string
    PostUp   []string
    PreDown  []string
    PostDown []string
}
```

**注意**: `SkipDDNS` 不再配置在接口文件中，而是通过全局配置的 `ddns.skip_ifaces` 或 `ddns.only_ifaces` 控制。

### 8.3 WgBin 管理器

```go
type WgBinManager struct {
    mu sync.RWMutex
    
    // 接口 -> WgBin 实例映射
    instances map[string]*WgBinInstance
    
    // 默认 WgBin 路径
    defaultBin string
}

type WgBinInstance struct {
    InterfaceName string
    BinPath       string
    Process       *os.Process
    UAPIConn      net.Conn
    Cancel        context.CancelFunc
}

func (m *WgBinManager) StartInterface(iface string, cfg *InterfaceConfig) error {
    m.mu.Lock()
    defer m.mu.Unlock()
    
    if _, exists := m.instances[iface]; exists {
        return errors.New("interface already running")
    }
    
    // 确定使用的 WgBin 路径
    binPath := cfg.WgBin
    if binPath == "" {
        binPath = m.defaultBin
    }
    
    // 如果 binPath 为空，使用内核模式
    if binPath == "" {
        return m.startKernelMode(iface, cfg)
    }
    
    return m.startUserMode(iface, binPath, cfg)
}
```


```toml
# /etc/wireguard/wg0.conf
[Interface]
PrivateKey = ABC123...
Address = 10.0.0.1/24
MTU = 1420
WgBin = "C:\Program Files\WireGuard\wireguard.exe"  # 可选

[Peer]
PublicKey = XYZ789...
Endpoint = example.com:51820
AllowedIPs = 0.0.0.0/0
```

### 8.4 WgBin 启动流程

```mermaid
sequenceDiagram
    participant SVC as Service
    participant WGB as WgBin 进程
    participant UAPI as UAPI 管道
    participant TUN as Wintun

    SVC->>WGB: 启动 WgBin (interface_name)
    WGB->>TUN: 创建 TUN 设备
    WGB->>UAPI: 创建 UAPI NamedPipe
    WGB-->>SVC: 启动完成信号
    
    SVC->>UAPI: 连接 UAPI 管道
    SVC->>UAPI: 发送配置 (wg setconf)
    UAPI->>WGB: 应用配置
    WGB-->>UAPI: 配置成功
    UAPI-->>SVC: 响应成功
    
    SVC->>SVC: 配置 IP/路由 (netsh/route)
```

### 8.5 WgBin 管理

```go
type WgBinManager struct {
    // WgBin 路径 (空则使用内核模式)
    BinPath string
    
    // 进程管理
    process *os.Process
    
    // UAPI 连接
    uapiConn net.Conn
    
    // 接口名称
    interfaceName string
    
    // 进程退出通道
    exitChan chan error
}

func (m *WgBinManager) Start() error {
    if m.BinPath == "" {
        // 使用内核模式，无需启动进程
        return nil
    }
    
    // 启动 WgBin 进程
    cmd := exec.Command(m.BinPath, m.interfaceName)
    cmd.SysProcAttr = &syscall.SysProcAttr{
        // 以 SYSTEM 权限运行
        Token: m.systemToken,
    }
    
    // 捕获标准输出用于日志
    // ...
    
    return cmd.Start()
}
```

## 8. CLI 命令设计

### 9.1 命令结构

```
wg-quick-win <command> [arguments] [options]
```

### 9.2 可用命令

| 命令 | 描述 | 示例 |
|------|------|------|
| `up` | 启动接口 | `wg-quick-win up wg0` |
| `down` | 停止接口 | `wg-quick-win down wg0` |
| `status` | 查询状态 | `wg-quick-win status [wg0]` |
| `sync` | 同步配置 | `wg-quick-win sync wg0` |
| `install` | 安装服务 | `wg-quick-win install` |
| `uninstall` | 卸载服务 | `wg-quick-win uninstall` |
| `start-service` | 启动服务 | `wg-quick-win start-service` |
| `stop-service` | 停止服务 | `wg-quick-win stop-service` |
| `ddns-update` | 强制 DDNS 更新 | `wg-quick-win ddns-update wg0` |

### 9.3 CLI 与服务交互流程

```mermaid
sequenceDiagram
    participant USER as 用户
    participant CLI as CLI
    participant IPC as IPC Client
    participant SVC as Service IPC Server
    participant WG as WireGuard Manager

    USER->>CLI: wg-quick-win up wg0
    CLI->>IPC: 连接到 NamedPipe
    
    alt 连接失败
        IPC-->>CLI: 错误：服务未运行
        CLI-->>USER: 显示错误信息
    end
    
    IPC->>SVC: 发送 Up 请求
    SVC->>SVC: 验证客户端权限
    
    alt 验证失败
        SVC-->>IPC: 拒绝访问
        IPC-->>CLI: 错误：权限不足
        CLI-->>USER: 显示错误
    end
    
    SVC->>WG: 启动 WireGuard 接口
    WG->>WG: 读取配置文件
    WG->>WG: 启动 WgBin (如果需要)
    WG->>WG: 配置 UAPI
    WG->>WG: 配置 IP/路由 (netsh)
    WG-->>SVC: 完成
    
    SVC-->>IPC: 返回成功响应
    IPC-->>CLI: 转发响应
    CLI-->>USER: 显示成功信息
```

## 10. 配置文件设计

### 10.1 WireGuard 接口配置

位置：`C:\ProgramData\wg-quick-win\interfaces\wg0.conf`

```ini
[Interface]
PrivateKey = <base64 私钥>
Address = 10.0.0.1/24
DNS = 8.8.8.8, 8.8.4.4
MTU = 1420
Table = auto
WgBin = C:\Program Files\WireGuard\wireguard.exe

PreUp = netsh advfirewall firewall add rule ...
PostUp = route add ...
PreDown = netsh advfirewall firewall delete rule ...
PostDown = route delete ...

[Peer]
PublicKey = <base64 公钥>
PresharedKey = <可选>
Endpoint = example.com:51820
AllowedIPs = 0.0.0.0/0
PersistentKeepalive = 25
```

### 10.2 全局服务配置

位置：`C:\ProgramData\wg-quick-win\config.toml`

```toml
# wg-quick-win 全局配置文件
# 位置：C:\ProgramData\wg-quick-win\config.toml

# =============================================================================
# 日志配置
# =============================================================================
[log]
level = "info"                   # trace, debug, info, warn, error, fatal, panic
file = "C:\\ProgramData\\wg-quick-win\\logs\\service.log"
max_size = 10                    # MB
max_backups = 3
max_age = 30                     # 天

# =============================================================================
# 开机自动启动配置
# =============================================================================
[start_on_boot]
enabled = true                   # 启用开机自动启动

# choose between skip and only, if both skip and only are empty, all interfaces will be started
# if only_ifaces is not empty, skip_ifaces will be ignored

skip_ifaces = ["wg-test"]        # 跳过自动启动的接口
#only_ifaces = ["wg-home", "wg-work"]  # 仅自动启动的接口

# =============================================================================
# DDNS 配置
# =============================================================================
[ddns]
enabled = true                   # 启用 DDNS 功能
interval = 60                    # 检查间隔 (秒)
handshake_max = 150              # 握手超时阈值 (秒)

skip_ifaces = ["wg-static"]      # 跳过 DDNS 的接口
#only_ifaces = ["wg-dynamic"]    # 仅启用 DDNS 的接口

# =============================================================================
# 增强 DNS 配置 - 防止 DNS 污染
# =============================================================================
[enhanced_dns]
default_resolver = "doh"         # system, socks5, http, dot, doh

# SOCKS5H 代理配置
[enhanced_dns.socks5]
enabled = true
address = "127.0.0.1:1080"
resolve_type = "socks5h"         # socks5h 表示域名在代理端解析
timeout = 10

# HTTP 代理配置
[enhanced_dns.http]
enabled = false
address = "http://127.0.0.1:7890"
timeout = 10

# DoT (DNS over TLS) 配置
[enhanced_dns.dot]
enabled = false
servers = ["dns.google:853", "cloudflare-dns.com:853"]
insecure_skip_verify = false
server_name = "dns.google"
timeout = 10

# DoH (DNS over HTTPS) 配置
[enhanced_dns.doh]
enabled = true
endpoints = [
    "https://dns.google/dns-query",
    "https://cloudflare-dns.com/dns-query",
    "https://dns.adguard.com/dns-query"
]
timeout = 10
user_agent = "wg-quick-win/1.0"

# DNS 缓存配置
[enhanced_dns.cache]
enabled = true
max_entries = 1000
default_ttl = 300
max_ttl = 3600
min_ttl = 60

# ROA finder 配置（用于验证 DNS 响应）
[enhanced_dns.roa_finder]
enabled = false
servers = ["223.5.5.5", "119.29.29.29"]

# =============================================================================
# WireGuard 默认配置
# =============================================================================
[wireguard]
MTU = 1420                       # 默认 MTU
random_port = true               # 健康检查时随机端口

# =============================================================================
# 服务配置
# =============================================================================
[service]
config_dir = "C:\\ProgramData\\wg-quick-win\\interfaces"  # 配置文件目录
```

## 11. 目录结构

```
C:\Program Files\wg-quick-win\
├── wg-quick-win.exe           # 主程序 (CLI + Service)
├── wireguard-mix.exe          # 可选：用户空间 WireGuard
└── wintun.dll                 # Wintun 驱动 DLL

C:\ProgramData\wg-quick-win\
├── config.toml                # 全局配置
├── interfaces\                # 接口配置目录
│   ├── wg0.conf
│   └── wg1.conf
├── logs\                      # 日志目录
│   └── service.log
└── state\                     # 运行时状态
    └── interfaces.json

%USERPROFILE%\.wg-quick-win\   # 用户配置 (可选)
└── config.toml
```

## 12. 错误处理与恢复

### 11.1 错误分类

| 错误类型 | 处理方式 | 示例 |
|----------|----------|------|
| 配置错误 | 返回错误，不执行操作 | 配置文件不存在/格式错误 |
| 权限错误 | 提示提权或检查服务状态 | 服务未运行/用户非管理员 |
| 网络错误 | 重试机制 | DNS 解析失败/端点不可达 |
| 系统错误 | 记录日志，尝试恢复 | Wintun 驱动加载失败 |

### 11.2 重试策略

```go
type RetryConfig struct {
    MaxRetries   int           // 最大重试次数
    InitialDelay time.Duration // 初始延迟
    MaxDelay     time.Duration // 最大延迟
    Multiplier   float64       // 延迟倍增系数
}

// 指数退避重试
func RetryWithBackoff(fn func() error, config RetryConfig) error {
    delay := config.InitialDelay
    for attempt := 0; attempt < config.MaxRetries; attempt++ {
        if err := fn(); err == nil {
            return nil
        }
        time.Sleep(delay)
        delay = time.Duration(float64(delay) * config.Multiplier)
        if delay > config.MaxDelay {
            delay = config.MaxDelay
        }
    }
    return errors.New("max retries exceeded")
}
```

## 13. 安全审计

### 12.1 审计日志

所有 IPC 请求都应记录审计日志：

```json
{
  "timestamp": "2026-04-17T12:00:00Z",
  "event": "ipc_request",
  "client": {
    "pid": 12345,
    "user": "DOMAIN\\Administrator",
    "sid": "S-1-5-32-544",
    "integrity_level": "High"
  },
  "request": {
    "id": "abc123",
    "type": "Up",
    "interface": "wg0"
  },
  "result": {
    "success": true,
    "error": null
  }
}
```

### 12.2 安全建议

1. **最小权限原则**: 服务仅以所需最小权限运行
2. **输入验证**: 所有外部输入必须验证
3. **命令白名单**: 仅允许预定义命令
4. **速率限制**: 防止 DoS 攻击
5. **审计日志**: 记录所有敏感操作
6. **定期更新**: 及时修复安全漏洞

## 14. 实现路线图

### Phase 1: 基础框架
- [ ] 项目初始化和目录结构
- [ ] Windows 服务框架
- [ ] 基本 CLI 命令

### Phase 2: IPC 通信
- [ ] NamedPipe 服务器实现
- [ ] 客户端身份验证
- [ ] 消息协议实现

### Phase 3: WireGuard 集成
- [ ] WgBin 启动和管理
- [ ] UAPI 配置下发
- [ ] IP/路由配置 (netsh/route)

### Phase 4: DDNS 功能
- [ ] 域名端点解析
- [ ] 定时监控循环
- [ ] 配置热更新

### Phase 5: 完善与测试
- [ ] 错误处理和恢复
- [ ] 日志和监控
- [ ] 安全审计
- [ ] 集成测试

## 15. 技术选型

| 组件 | 技术 | 理由 |
|------|------|------|
| 语言 | Go 1.21+ | 跨平台、并发友好、有 WireGuard 生态 |
| CLI 框架 | Cobra | 成熟、功能完整 |
| 配置解析 | TOML (BurntSushi) | 人类可读、支持注释 |
| 日志 | zerolog | 高性能、结构化 |
| Windows 服务 | golang.org/x/sys/windows/svc | 官方支持 |
| NamedPipe | github.com/Microsoft/go-winio | 微软官方库 |
| Wintun | golang.zx2c4.com/wireguard/tun | WireGuard 官方 |

## 16. 总结

本架构设计参考了 wg-quick-op、wg-mix 和 wireguard-mix 的实现，针对 Windows 平台特点和用户需求进行了优化：

1. **服务化架构**: 将高权限操作封装在 Windows 服务中，CLI 通过安全 IPC 通信
2. **安全 IPC**: 使用 NamedPipe + DACL + 客户端验证，防止未授权访问和 RCE 攻击
3. **每接口 WgBin**: 每个接口可独立指定用户空间 WireGuard 二进制程序
4. **增强 DNS**: 支持 SOCKS5H/HTTP 代理、DoT/DoH 查询，有效防止 DNS 污染
5. **灵活启动**: 通过全局配置的 `skip_ifaces`/`only_ifaces` 控制开机启动接口
6. **DDNS 控制**: 通过全局配置的 `skip_ifaces`/`only_ifaces` 控制 DDNS 监控
7. **无状态管理**: 配置驱动，服务重启后自动恢复状态
8. **结构化日志**: 参考 mihomo-config-merge 实现，支持双输出和独立级别控制

### 配置行为对比（与 wg-quick-op 一致）

| 配置项 | wg-quick-op | wg-quick-win |
|--------|-------------|--------------|
| `log.level` | ✅ | ✅ |
| `log.file` | ✅ | ✅ |
| `start_on_boot.enabled` | ✅ | ✅ |
| `start_on_boot.skip_ifaces` | ✅ | ✅ |
| `start_on_boot.only_ifaces` | ✅ | ✅ |
| `ddns.enabled` | ✅ | ✅ |
| `ddns.interval` | ✅ | ✅ |
| `ddns.handshake_max` | ✅ | ✅ |
| `ddns.skip_ifaces` | ✅ | ✅ |
| `ddns.only_ifaces` | ✅ | ✅ |
| `enhanced_dns.direct_resolver` | ✅ | ✅ (扩展为多解析器) |
| `wireguard.MTU` | ✅ | ✅ |
| `wireguard.random_port` | ✅ | ✅ |
| 每接口 WgBin | ❌ | ✅ (新增) |
| DoT/DoH 支持 | ❌ | ✅ (新增) |
| 接口配置 SkipDDNS | ❌ | ❌ (移除，使用全局配置) |
