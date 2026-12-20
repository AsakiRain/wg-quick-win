package resolver

import (
	"context"
	"errors"
	"net"
	"time"
)

// CachingResolver 带缓存的 DNS 解析器（装饰器模式）
type CachingResolver struct {
	base          Resolver
	cache         *Cache
	defaultTTL    time.Duration
	maxTTL        time.Duration
	cacheNegative bool
	negativeTTL   time.Duration
}

// NewCachingResolver 创建带缓存的 DNS 解析器
func NewCachingResolver(base Resolver, config CacheConfig) *CachingResolver {
	defaultTTL := config.DefaultTTL
	if defaultTTL <= 0 {
		defaultTTL = 5 * time.Minute
	}

	maxTTL := config.MaxTTL
	if maxTTL <= 0 {
		maxTTL = 1 * time.Hour
	}

	negativeTTL := config.NegativeTTL
	if negativeTTL <= 0 {
		negativeTTL = 1 * time.Minute
	}

	return &CachingResolver{
		base:          base,
		cache:         NewCache(config),
		defaultTTL:    defaultTTL,
		maxTTL:        maxTTL,
		cacheNegative: config.CacheNegative,
		negativeTTL:   negativeTTL,
	}
}

// Name 返回解析器名称
func (r *CachingResolver) Name() string {
	return r.base.Name() + "+cache"
}

// Resolve 解析域名（带缓存）
func (r *CachingResolver) Resolve(ctx context.Context, host string) ([]net.IP, error) {
	// 尝试从缓存获取
	if record, ok := r.cache.Get(host); ok {
		if record.NegativeReason != "" {
			return nil, &net.DNSError{
				Err:        record.NegativeReason + " (cached)",
				IsNotFound: true,
				Name:       host,
			}
		}
		return record.IPs, nil
	}

	// 查询基础解析器
	ips, err := r.base.Resolve(ctx, host)

	now := time.Now()
	if err != nil {
		if r.cacheNegative && ctx.Err() == nil {
			if reason := negativeReason(host, err); reason != "" {
				r.cache.Set(host, &DNSRecord{
					NegativeReason: reason,
					Expires:        now.Add(r.negativeTTL),
				})
			}
		}
		return nil, err
	}

	if len(ips) == 0 {
		return nil, nil
	}

	// 计算 TTL
	ttl := r.defaultTTL
	if ttl > r.maxTTL {
		ttl = r.maxTTL
	}

	// 缓存结果
	r.cache.Set(host, &DNSRecord{
		IPs:     ips,
		Expires: now.Add(ttl),
	})

	return ips, nil
}

func negativeReason(host string, err error) string {
	switch {
	case errors.Is(err, errNXDomain):
		return errNXDomain.Error()
	case errors.Is(err, errNoData):
		return errNoData.Error()
	}
	// 仅接受系统解析器直接返回的错误，避免缓存代理或 DoH 服务器自身的解析失败。
	if dnsErr, ok := err.(*net.DNSError); ok && dnsErr.Name == host && dnsErr.IsNotFound &&
		!dnsErr.IsTimeout && !dnsErr.IsTemporary {
		return dnsErr.Err
	}
	return ""
}

// Invalidate 使缓存失效
func (r *CachingResolver) Invalidate(host string) {
	r.cache.Delete(host)
}

// ClearCache 清空缓存
func (r *CachingResolver) ClearCache() {
	r.cache.Clear()
}

// CacheStats 返回缓存统计
func (r *CachingResolver) CacheStats() (count int, size int) {
	return r.cache.Stats()
}
