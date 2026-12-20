package resolver

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// DoHResolver DNS over HTTPS 解析器
type DoHResolver struct {
	endpoints []string
	timeout   time.Duration
	insecure  bool
	userAgent string
	proxy     proxyConfig
	mu        sync.RWMutex
	current   int
	client    *http.Client
}

// 默认 DoH 端点
var defaultDoHEndpoints = []string{
	"https://cloudflare-dns.com/dns-query",
	"https://dns.google/dns-query",
	"https://dns.quad9.net/dns-query",
}

// NewDoHResolver 创建 DNS over HTTPS 解析器
func NewDoHResolver(config DoHConfig) *DoHResolver {
	return NewDoHResolverWithProxy(config, proxyConfig{})
}

// NewDoHResolverWithProxy 创建可通过代理访问的 DNS over HTTPS 解析器。
func NewDoHResolverWithProxy(config DoHConfig, proxyCfg proxyConfig) *DoHResolver {
	timeout := config.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	endpoints := config.Endpoints
	if len(endpoints) == 0 {
		endpoints = defaultDoHEndpoints
	}

	transport := &http.Transport{
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: config.Insecure,
		},
		MaxIdleConns:          10,
		IdleConnTimeout:       30 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	if proxyCfg.enabled() {
		if proxyCfg.Timeout <= 0 {
			proxyCfg.Timeout = timeout
		}
		if proxyCfg.Type == "http" {
			if proxyURL, err := proxyCfg.httpProxyURL(); err == nil {
				transport.Proxy = http.ProxyURL(proxyURL)
			}
		} else {
			transport.DialContext = proxyCfg.dialContext
		}
	}

	return &DoHResolver{
		endpoints: endpoints,
		timeout:   timeout,
		insecure:  config.Insecure,
		userAgent: config.UserAgent,
		proxy:     proxyCfg,
		client: &http.Client{
			Transport: transport,
			Timeout:   timeout,
		},
	}
}

// Name 返回解析器名称
func (r *DoHResolver) Name() string {
	return "doh"
}

// Resolve 通过 DNS over HTTPS 解析域名
func (r *DoHResolver) Resolve(ctx context.Context, host string) ([]net.IP, error) {
	r.mu.RLock()
	current := r.current
	r.mu.RUnlock()

	var lastErr error
	// 尝试所有端点
	for i := 0; i < len(r.endpoints); i++ {
		endpoint := r.endpoints[(current+i)%len(r.endpoints)]
		ips, err := r.resolveAllWithEndpoint(ctx, host, endpoint)
		if err == nil {
			return ips, nil
		}
		lastErr = lookupFailure(lastErr, err)
	}

	if lastErr != nil {
		return nil, fmt.Errorf("所有 DoH 端点都失败: %w", lastErr)
	}
	return nil, fmt.Errorf("所有 DoH 端点都失败")
}

func (r *DoHResolver) resolveAllWithEndpoint(ctx context.Context, host, endpoint string) ([]net.IP, error) {
	if u, err := url.Parse(endpoint); err == nil {
		if ip := net.ParseIP(u.Hostname()); ip.IsMulticast() {
			return nil, fmt.Errorf("DoH 地址 %s 是组播地址，无法建立 TCP 连接，请检查 enhanced_dns.doh.endpoints", ip)
		}
	}
	var lastErr error
	for _, qtype := range []uint16{dnsTypeA, dnsTypeAAAA} {
		ips, err := r.resolveWithEndpoint(ctx, host, endpoint, qtype)
		if err != nil {
			lastErr = lookupFailure(lastErr, err)
			continue
		}
		return ips, nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("无 A/AAAA 记录")
}

func (r *DoHResolver) resolveWithEndpoint(ctx context.Context, host, endpoint string, qtype uint16) ([]net.IP, error) {
	// 构建 DNS 查询
	query, err := buildDNSQueryType(host, qtype)
	if err != nil {
		return nil, err
	}

	// 创建请求
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(query))
	if err != nil {
		return nil, fmt.Errorf("创建 HTTP 请求失败：%w", err)
	}

	// 设置 Content-Type
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")
	if r.userAgent != "" {
		req.Header.Set("User-Agent", r.userAgent)
	}

	// 发送请求
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("发送 DoH 请求失败：%w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		// 尝试 GET 方式
		return r.resolveWithGet(ctx, host, endpoint, qtype)
	}

	// 读取响应
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取 DoH 响应失败：%w", err)
	}

	// 解析 DNS 响应
	return parseDNSResponse(body, host, qtype)
}

func (r *DoHResolver) resolveWithGet(ctx context.Context, host, endpoint string, qtype uint16) ([]net.IP, error) {
	// 构建 DNS 查询
	query, err := buildDNSQueryType(host, qtype)
	if err != nil {
		return nil, err
	}

	// Base64 URL 编码
	dnsParam := base64.RawURLEncoding.EncodeToString(query)

	// 创建 GET 请求
	reqURL := endpoint + "?dns=" + dnsParam
	req, err := http.NewRequestWithContext(ctx, "GET", reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("创建 HTTP 请求失败：%w", err)
	}

	req.Header.Set("Accept", "application/dns-message")
	if r.userAgent != "" {
		req.Header.Set("User-Agent", r.userAgent)
	}

	// 发送请求
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("发送 DoH 请求失败：%w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("DoH 请求失败：%s", resp.Status)
	}

	// 读取响应
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取 DoH 响应失败：%w", err)
	}

	// 解析 DNS 响应
	return parseDNSResponse(body, host, qtype)
}

// DoHJSONResponse JSON 格式的 DoH 响应
type DoHJSONResponse struct {
	Status   int  `json:"Status"`
	TC       bool `json:"TC"`
	RD       bool `json:"RD"`
	RA       bool `json:"RA"`
	AD       bool `json:"AD"`
	CD       bool `json:"CD"`
	Question []struct {
		Name string `json:"name"`
		Type int    `json:"type"`
	} `json:"Question"`
	Answer []struct {
		Name string `json:"name"`
		Type int    `json:"type"`
		TTL  int    `json:"TTL"`
		Data string `json:"data"`
	} `json:"Answer"`
}

// ResolveJSON 使用 JSON 格式的 DoH 端点解析
func (r *DoHResolver) ResolveJSON(ctx context.Context, host string) ([]net.IP, error) {
	// 创建 GET 请求到 JSON 端点
	reqURL := fmt.Sprintf("https://cloudflare-dns.com/dns-query?name=%s&type=A", host)
	req, err := http.NewRequestWithContext(ctx, "GET", reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("创建 HTTP 请求失败：%w", err)
	}

	req.Header.Set("Accept", "application/dns-json")
	if r.userAgent != "" {
		req.Header.Set("User-Agent", r.userAgent)
	}

	// 发送请求
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("发送 DoH 请求失败：%w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("DoH 请求失败：%s", resp.Status)
	}

	// 读取响应
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取 DoH 响应失败：%w", err)
	}

	// 解析 JSON
	var jsonResp DoHJSONResponse
	if err := json.Unmarshal(body, &jsonResp); err != nil {
		return nil, fmt.Errorf("解析 JSON 响应失败：%w", err)
	}

	if jsonResp.Status != 0 {
		return nil, fmt.Errorf("DNS 错误码：%d", jsonResp.Status)
	}

	// 提取 IP 地址
	var ips []net.IP
	for _, answer := range jsonResp.Answer {
		if answer.Type == 1 { // A 记录
			ip := net.ParseIP(answer.Data)
			if ip != nil {
				ips = append(ips, ip)
			}
		}
	}

	if len(ips) == 0 {
		return nil, fmt.Errorf("无 A 记录")
	}

	return ips, nil
}
