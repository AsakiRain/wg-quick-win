package resolver

import (
	"context"
	"net"
	"time"
)

// SystemResolver 系统 DNS 解析器
type SystemResolver struct {
	timeout time.Duration
}

// NewSystemResolver 创建系统 DNS 解析器
func NewSystemResolver(config SystemConfig) *SystemResolver {
	timeout := config.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &SystemResolver{
		timeout: timeout,
	}
}

// Name 返回解析器名称
func (r *SystemResolver) Name() string {
	return "system"
}

// Resolve 使用系统 DNS 解析域名
func (r *SystemResolver) Resolve(ctx context.Context, host string) ([]net.IP, error) {
	// 创建带超时的上下文
	cancelCtx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	// 使用系统解析
	return net.DefaultResolver.LookupIP(cancelCtx, "ip", host)
}
