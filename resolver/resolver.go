package resolver

import (
	"container/list"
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
	CacheNegative bool          `toml:"cache_negative"`
	Enabled       bool          `toml:"enabled"`
	Size          int           `toml:"size"`
	DefaultTTL    time.Duration `toml:"default_ttl"`
	MaxTTL        time.Duration `toml:"max_ttl"`
	NegativeTTL   time.Duration `toml:"negative_ttl"`
}

// DNSRecord 缓存的 DNS 记录
type DNSRecord struct {
	IPs            []net.IP
	Expires        time.Time
	NegativeReason string
}

// Cache DNS 缓存
type Cache struct {
	mu    sync.Mutex
	items map[string]*cacheEntry
	order *list.List
	size  int
}

type cacheEntry struct {
	host   string
	record *DNSRecord
	elem   *list.Element
}

// NewCache 创建 DNS 缓存
func NewCache(config CacheConfig) *Cache {
	if config.Size <= 0 {
		config.Size = 1000
	}
	return &Cache{
		items: make(map[string]*cacheEntry),
		order: list.New(),
		size:  config.Size,
	}
}

// Get 从缓存获取记录
func (c *Cache) Get(host string) (*DNSRecord, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.items[host]
	if !ok {
		return nil, false
	}
	if time.Now().After(entry.record.Expires) {
		c.removeEntry(entry)
		return nil, false
	}
	c.order.MoveToFront(entry.elem)
	return entry.record, true
}

// Set 设置缓存记录
func (c *Cache) Set(host string, record *DNSRecord) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if entry, ok := c.items[host]; ok {
		entry.record = record
		c.order.MoveToFront(entry.elem)
		return
	}

	entry := &cacheEntry{host: host, record: record}
	entry.elem = c.order.PushFront(entry)
	c.items[host] = entry
	if len(c.items) > c.size {
		if oldest := c.order.Back(); oldest != nil {
			c.removeEntry(oldest.Value.(*cacheEntry))
		}
	}
}

// Delete 删除缓存记录
func (c *Cache) Delete(host string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if entry, ok := c.items[host]; ok {
		c.removeEntry(entry)
	}
}

// Clear 清空缓存
func (c *Cache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items = make(map[string]*cacheEntry)
	c.order.Init()
}

// Stats 返回缓存统计
func (c *Cache) Stats() (count int, size int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.items), c.size
}

func (c *Cache) removeEntry(entry *cacheEntry) {
	delete(c.items, entry.host)
	c.order.Remove(entry.elem)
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
