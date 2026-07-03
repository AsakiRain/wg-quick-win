package resolver

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"
)

// Resolver DNS 解析器接口
type Resolver interface {
	// Resolve 解析域名返回 IP 地址列表
	Resolve(ctx context.Context, host string) ([]net.IP, error)
	// Name 返回解析器名称
	Name() string
}

// ResolverConfig DNS 解析器配置
type ResolverConfig struct {
	// 系统 DNS
	System SystemConfig `toml:"system"`
	// SOCKS5 代理
	SOCKS5 SOCKS5Config `toml:"socks5"`
	// HTTP 代理
	HTTP HTTPConfig `toml:"http"`
	// DoT
	DoT DoTConfig `toml:"dot"`
	// DoH
	DoH DoHConfig `toml:"doh"`
	// 缓存
	Cache CacheConfig `toml:"cache"`
	// 默认解析器类型：system, dot, doh
	DefaultResolver string `toml:"default_resolver"`
}

// SystemConfig 系统 DNS 配置
type SystemConfig struct {
	Timeout time.Duration `toml:"timeout"`
}

// SOCKS5Config SOCKS5 代理配置
type SOCKS5Config struct {
	Enabled  bool          `toml:"enabled"`
	Address  string        `toml:"address"`
	Username string        `toml:"username"`
	Password string        `toml:"password"`
	Timeout  time.Duration `toml:"timeout"`
}

// HTTPConfig HTTP 代理配置
type HTTPConfig struct {
	Enabled  bool          `toml:"enabled"`
	Address  string        `toml:"address"`
	Username string        `toml:"username"`
	Password string        `toml:"password"`
	Timeout  time.Duration `toml:"timeout"`
}

// DoTConfig DNS over TLS 配置
type DoTConfig struct {
	Enabled    bool          `toml:"enabled"`
	Servers    []string      `toml:"servers"`
	Timeout    time.Duration `toml:"timeout"`
	Insecure   bool          `toml:"insecure"`
	ServerName string        `toml:"server_name"`
}

// DoHConfig DNS over HTTPS 配置
type DoHConfig struct {
	Enabled   bool          `toml:"enabled"`
	Endpoints []string      `toml:"endpoints"`
	Timeout   time.Duration `toml:"timeout"`
	Insecure  bool          `toml:"insecure"`
	UserAgent string        `toml:"user_agent"`
}

// CacheConfig DNS 缓存配置
type CacheConfig struct {
	Enabled     bool          `toml:"enabled"`
	Size        int           `toml:"size"`
	DefaultTTL  time.Duration `toml:"default_ttl"`
	MaxTTL      time.Duration `toml:"max_ttl"`
	NegativeTTL time.Duration `toml:"negative_ttl"`
}

// DNSRecord 缓存的 DNS 记录
type DNSRecord struct {
	IPs      []net.IP
	Expires  time.Time
	Negative bool // 是否是否定缓存
}

// Cache DNS 缓存
type Cache struct {
	mu    sync.RWMutex
	items map[string]*DNSRecord
	size  int
}

// NewCache 创建 DNS 缓存
func NewCache(config CacheConfig) *Cache {
	if config.Size <= 0 {
		config.Size = 1000
	}
	return &Cache{
		items: make(map[string]*DNSRecord),
		size:  config.Size,
	}
}

// Get 从缓存获取记录
func (c *Cache) Get(host string) (*DNSRecord, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	record, ok := c.items[host]
	if !ok {
		return nil, false
	}
	if time.Now().After(record.Expires) {
		return nil, false
	}
	return record, true
}

// Set 设置缓存记录
func (c *Cache) Set(host string, record *DNSRecord) {
	c.mu.Lock()
	defer c.mu.Unlock()

	// 简单的 LRU：如果缓存满了，删除最旧的一个
	if len(c.items) >= c.size {
		for k := range c.items {
			delete(c.items, k)
			break
		}
	}
	c.items[host] = record
}

// Delete 删除缓存记录
func (c *Cache) Delete(host string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.items, host)
}

// Clear 清空缓存
func (c *Cache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items = make(map[string]*DNSRecord)
}

// Stats 返回缓存统计
func (c *Cache) Stats() (count int, size int) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.items), c.size
}

// NewResolver 根据配置创建解析器
func NewResolver(config ResolverConfig) (Resolver, error) {
	var base Resolver

	// 根据默认解析器类型创建基础解析器
	switch config.DefaultResolver {
	case "socks5":
		return nil, fmt.Errorf("socks5 is a transport proxy, not a DNS resolver; use default_resolver = \"doh\" or \"dot\" with [socks5] enabled")
	case "http":
		return nil, fmt.Errorf("http is a transport proxy, not a DNS resolver; use default_resolver = \"doh\" or \"dot\" with [http] enabled")
	case "dot":
		if config.DoT.Enabled {
			base = NewDoTResolverWithProxy(config.DoT, proxyConfigFromResolverConfig(config))
		} else {
			base = NewSystemResolver(config.System)
		}
	case "doh":
		if config.DoH.Enabled {
			base = NewDoHResolverWithProxy(config.DoH, proxyConfigFromResolverConfig(config))
		} else {
			base = NewSystemResolver(config.System)
		}
	default:
		base = NewSystemResolver(config.System)
	}

	// 如果启用缓存，包装缓存层
	if config.Cache.Enabled {
		return NewCachingResolver(base, config.Cache), nil
	}

	return base, nil
}

func proxyConfigFromResolverConfig(config ResolverConfig) proxyConfig {
	switch {
	case config.SOCKS5.Enabled && config.SOCKS5.Address != "":
		return proxyConfig{
			Type:     "socks5",
			Address:  config.SOCKS5.Address,
			Username: config.SOCKS5.Username,
			Password: config.SOCKS5.Password,
			Timeout:  config.SOCKS5.Timeout,
		}
	case config.HTTP.Enabled && config.HTTP.Address != "":
		return proxyConfig{
			Type:     "http",
			Address:  config.HTTP.Address,
			Username: config.HTTP.Username,
			Password: config.HTTP.Password,
			Timeout:  config.HTTP.Timeout,
		}
	default:
		return proxyConfig{}
	}
}
