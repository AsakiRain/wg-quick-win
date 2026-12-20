package resolver

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestCacheBasic 测试缓存基本功能
func TestCacheBasic(t *testing.T) {
	config := CacheConfig{
		Size: 100,
	}
	cache := NewCache(config)

	// 测试 Set 和 Get
	host := "example.com"
	record := &DNSRecord{
		IPs:     []net.IP{net.ParseIP("93.184.216.34")},
		Expires: time.Now().Add(5 * time.Minute),
	}

	cache.Set(host, record)

	got, ok := cache.Get(host)
	if !ok {
		t.Error("缓存中应该存在记录")
	}
	if len(got.IPs) != 1 {
		t.Errorf("期望 1 个 IP，得到 %d", len(got.IPs))
	}
	if !got.IPs[0].Equal(record.IPs[0]) {
		t.Errorf("IP 不匹配：期望 %s, 得到 %s", record.IPs[0], got.IPs[0])
	}
}

// TestCacheExpiration 测试缓存过期
func TestCacheExpiration(t *testing.T) {
	config := CacheConfig{
		Size: 100,
	}
	cache := NewCache(config)

	host := "expired.com"
	record := &DNSRecord{
		IPs:     []net.IP{net.ParseIP("1.2.3.4")},
		Expires: time.Now().Add(-1 * time.Second), // 已过期
	}

	cache.Set(host, record)

	_, ok := cache.Get(host)
	if ok {
		t.Error("过期的记录不应该被返回")
	}
}

// TestCacheLRU 测试 LRU 淘汰
func TestCacheLRU(t *testing.T) {
	config := CacheConfig{
		Size: 3,
	}
	cache := NewCache(config)

	// 添加 3 条记录
	cache.Set("host1.com", &DNSRecord{IPs: []net.IP{net.ParseIP("1.1.1.1")}, Expires: time.Now().Add(time.Hour)})
	cache.Set("host2.com", &DNSRecord{IPs: []net.IP{net.ParseIP("2.2.2.2")}, Expires: time.Now().Add(time.Hour)})
	cache.Set("host3.com", &DNSRecord{IPs: []net.IP{net.ParseIP("3.3.3.3")}, Expires: time.Now().Add(time.Hour)})

	// 添加第 4 条，应该淘汰最旧的
	cache.Set("host4.com", &DNSRecord{IPs: []net.IP{net.ParseIP("4.4.4.4")}, Expires: time.Now().Add(time.Hour)})

	count, _ := cache.Stats()
	if count != 3 {
		t.Errorf("缓存大小应该是 3，得到 %d", count)
	}

	// host1.com 应该被淘汰
	_, ok := cache.Get("host1.com")
	if ok {
		t.Error("host1.com 应该被淘汰")
	}
}

func TestCacheLRURefreshesRecentlyUsedRecord(t *testing.T) {
	cache := NewCache(CacheConfig{Size: 2})
	expires := time.Now().Add(time.Hour)
	cache.Set("host1.com", &DNSRecord{Expires: expires})
	cache.Set("host2.com", &DNSRecord{Expires: expires})
	if _, ok := cache.Get("host1.com"); !ok {
		t.Fatal("host1.com should exist")
	}
	cache.Set("host3.com", &DNSRecord{Expires: expires})

	if _, ok := cache.Get("host2.com"); ok {
		t.Fatal("least recently used host2.com should be evicted")
	}
	if _, ok := cache.Get("host1.com"); !ok {
		t.Fatal("recently used host1.com should remain")
	}
}

// TestCacheDelete 测试删除缓存
func TestCacheDelete(t *testing.T) {
	config := CacheConfig{
		Size: 100,
	}
	cache := NewCache(config)

	host := "todelete.com"
	cache.Set(host, &DNSRecord{IPs: []net.IP{net.ParseIP("5.5.5.5")}, Expires: time.Now().Add(time.Hour)})

	cache.Delete(host)

	_, ok := cache.Get(host)
	if ok {
		t.Error("删除后不应该存在")
	}
}

// TestCacheClear 测试清空缓存
func TestCacheClear(t *testing.T) {
	config := CacheConfig{
		Size: 100,
	}
	cache := NewCache(config)

	// 添加一些记录
	cache.Set("host1.com", &DNSRecord{IPs: []net.IP{net.ParseIP("1.1.1.1")}, Expires: time.Now().Add(time.Hour)})
	cache.Set("host2.com", &DNSRecord{IPs: []net.IP{net.ParseIP("2.2.2.2")}, Expires: time.Now().Add(time.Hour)})

	cache.Clear()

	count, _ := cache.Stats()
	if count != 0 {
		t.Errorf("清空后缓存大小应该是 0，得到 %d", count)
	}
}

// TestCachingResolver 测试带缓存的解析器
func TestCachingResolver(t *testing.T) {
	// 使用 mock 基础解析器
	mockBase := &mockResolver{
		resolveFunc: func(ctx context.Context, host string) ([]net.IP, error) {
			return []net.IP{net.ParseIP("10.0.0.1")}, nil
		},
	}

	config := CacheConfig{
		Enabled: true,
		Size:    100,
		TTL:     5 * time.Minute,
	}

	resolver := NewCachingResolver(mockBase, config)
	ctx := context.Background()

	// 第一次解析
	ips1, err := resolver.Resolve(ctx, "test.com")
	if err != nil {
		t.Errorf("第一次解析失败：%v", err)
	}

	// 第二次解析（应该命中缓存）
	ips2, err := resolver.Resolve(ctx, "test.com")
	if err != nil {
		t.Errorf("第二次解析失败：%v", err)
	}

	if len(ips1) != 1 || len(ips2) != 1 {
		t.Error("IP 数量不正确")
	}

	// 验证缓存统计
	count, _ := resolver.CacheStats()
	if count != 1 {
		t.Errorf("缓存应该有 1 条记录，得到 %d", count)
	}
}

func TestLocalCacheTTLs(t *testing.T) {
	base := &mockResolver{resolveFunc: func(_ context.Context, host string) ([]net.IP, error) {
		if host == "missing.example" {
			return nil, errNXDomain
		}
		return []net.IP{net.IPv4(192, 0, 2, 1)}, nil
	}}
	r := NewCachingResolver(base, CacheConfig{TTL: 2 * time.Hour, CacheNegative: true, NegativeTTL: 7 * time.Second})
	for host, want := range map[string]time.Duration{"ok.example": 2 * time.Hour, "missing.example": 7 * time.Second} {
		start := time.Now()
		r.Resolve(t.Context(), host)
		end := time.Now()
		record, ok := r.cache.Get(host)
		if !ok {
			t.Fatalf("missing cache record for %s", host)
		}
		if record.Expires.Before(start.Add(want)) || record.Expires.After(end.Add(want)) {
			t.Fatalf("%s expires after %v, want %v", host, record.Expires.Sub(start), want)
		}
	}
}

func TestCachingResolverNegative(t *testing.T) {
	for _, tc := range []struct {
		name           string
		failure        error
		enable, cached bool
	}{
		{"default", errNXDomain, false, false},
		{"NXDOMAIN", errNXDomain, true, true},
		{"NODATA", errNoData, true, true},
		{"system", &net.DNSError{Name: "example.org", Err: "no such host", IsNotFound: true}, true, true},
		{"timeout", context.DeadlineExceeded, true, false},
		{"cancel", context.Canceled, true, false},
		{"dial", &net.OpError{Op: "dial", Err: &net.DNSError{IsNotFound: true, Name: "server"}}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			base := &mockResolver{resolveFunc: func(context.Context, string) ([]net.IP, error) {
				calls++
				return nil, tc.failure
			}}
			r := NewCachingResolver(base, CacheConfig{CacheNegative: tc.enable})
			r.Resolve(t.Context(), "example.org")
			_, err := r.Resolve(t.Context(), "example.org")
			if err == nil || strings.Contains(err.Error(), "(cached)") != tc.cached || (calls == 1) != tc.cached {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
		})
	}
}

func TestDoHNegativeCache(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cached string
	}{
		{"EOF", ""}, {"mixed", ""}, {"SERVFAIL", ""}, {"truncated", ""}, {"NXDOMAIN", "NXDOMAIN"}, {"NODATA", "NODATA"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				query, _ := io.ReadAll(r.Body)
				n := calls.Add(1)
				if n > 2 {
					w.Write(testDNSResponse(query, net.IPv4(192, 0, 2, 1)))
					return
				}
				resp := testDNSNoAnswerResponse(query)
				switch tc.name {
				case "EOF":
					panic(http.ErrAbortHandler)
				case "mixed":
					if n == 1 {
						panic(http.ErrAbortHandler)
					}
				case "SERVFAIL":
					resp[3] |= 2
				case "truncated":
					resp[2] |= 2
				case "NXDOMAIN":
					resp[3] |= 3
				}
				w.Write(resp)
			}))
			defer srv.Close()
			base := NewDoHResolver(DoHConfig{Endpoints: []string{srv.URL}, Insecure: true})
			r := NewCachingResolver(base, CacheConfig{CacheNegative: true})
			_, err := r.Resolve(t.Context(), "example.org")
			if err == nil || calls.Load() != 2 {
				t.Fatalf("first lookup: %v calls=%d", err, calls.Load())
			}
			ips, err := r.Resolve(t.Context(), "example.org")
			if tc.cached != "" {
				if err == nil || !strings.Contains(err.Error(), tc.cached+" (cached)") || calls.Load() != 2 {
					t.Fatalf("cached: %v", err)
				}
			} else if err != nil || len(ips) != 1 || calls.Load() != 3 {
				t.Fatalf("retry: %v %v", ips, err)
			}
		})
	}
}

func TestDoHMulticast(t *testing.T) {
	r := NewCachingResolver(NewDoHResolver(DoHConfig{Endpoints: []string{"https://233.5.5.5/dns-query"}}), CacheConfig{CacheNegative: true})
	for range 2 {
		_, err := r.Resolve(t.Context(), "example.org")
		if err == nil || !strings.Contains(err.Error(), "组播地址") {
			t.Fatalf("unexpected error: %v", err)
		}
	}
}

// TestCachingResolverInvalidate 测试使缓存失效
func TestCachingResolverInvalidate(t *testing.T) {
	callCount := 0
	mockBase := &mockResolver{
		resolveFunc: func(ctx context.Context, host string) ([]net.IP, error) {
			callCount++
			return []net.IP{net.ParseIP("10.0.0.1")}, nil
		},
	}

	config := CacheConfig{
		Enabled: true,
		Size:    100,
		TTL:     5 * time.Minute,
	}

	resolver := NewCachingResolver(mockBase, config)
	ctx := context.Background()

	// 第一次解析
	resolver.Resolve(ctx, "test.com")

	// 第二次解析（命中缓存）
	resolver.Resolve(ctx, "test.com")

	// 使缓存失效
	resolver.Invalidate("test.com")

	// 第三次解析（应该再次调用基础解析器）
	resolver.Resolve(ctx, "test.com")

	if callCount != 2 {
		t.Errorf("基础解析器应该被调用 2 次，实际 %d 次", callCount)
	}
}

// TestSystemResolver 测试系统解析器
func TestSystemResolver(t *testing.T) {
	config := SystemConfig{
		Timeout: 5 * time.Second,
	}
	resolver := NewSystemResolver(config)
	ctx := context.Background()

	// 测试解析 localhost
	ips, err := resolver.Resolve(ctx, "localhost")
	if err != nil {
		t.Skipf("跳过测试（可能无网络）：%v", err)
	}

	if len(ips) == 0 {
		t.Error("localhost 应该至少返回一个 IP")
	}
}

// TestResolverFactory 测试解析器工厂
func TestResolverFactory(t *testing.T) {
	// 测试默认系统解析器
	config := ResolverConfig{
		DefaultResolver: "system",
		System: SystemConfig{
			Timeout: 5 * time.Second,
		},
	}

	resolver, err := NewResolver(config)
	if err != nil {
		t.Fatalf("创建解析器失败：%v", err)
	}

	if resolver.Name() != "system" {
		t.Errorf("期望解析器名称为 system，得到 %s", resolver.Name())
	}

	// 测试带缓存的解析器
	config.Cache.Enabled = true
	config.Cache.Size = 100

	resolver, err = NewResolver(config)
	if err != nil {
		t.Fatalf("创建带缓存的解析器失败：%v", err)
	}

	expectedName := "system+cache"
	if resolver.Name() != expectedName {
		t.Errorf("期望解析器名称为 %s，得到 %s", expectedName, resolver.Name())
	}
}

func TestResolverFactoryRejectsProxyAsResolver(t *testing.T) {
	for _, defaultResolver := range []string{"socks5", "http"} {
		_, err := NewResolver(ResolverConfig{
			DefaultResolver: defaultResolver,
			SOCKS5: SOCKS5Config{
				Enabled: true,
				Address: "127.0.0.1:1080",
			},
			HTTP: HTTPConfig{
				Enabled: true,
				Address: "127.0.0.1:7890",
			},
		})
		if err == nil {
			t.Fatalf("%s should be rejected as a DNS resolver", defaultResolver)
		}
	}
}

// mockResolver 模拟解析器用于测试
type mockResolver struct {
	resolveFunc func(ctx context.Context, host string) ([]net.IP, error)
}

func (m *mockResolver) Resolve(ctx context.Context, host string) ([]net.IP, error) {
	if m.resolveFunc != nil {
		return m.resolveFunc(ctx, host)
	}
	return nil, nil
}

func (m *mockResolver) Name() string {
	return "mock"
}
