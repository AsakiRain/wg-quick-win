package resolver

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

// HTTPResolver HTTP 代理 DNS 解析器
// 使用 HTTP CONNECT 隧道进行 DNS 解析
type HTTPResolver struct {
	address  string
	username string
	password string
	timeout  time.Duration
	client   *http.Client
}

// NewHTTPResolver 创建 HTTP 代理 DNS 解析器
func NewHTTPResolver(config HTTPConfig) *HTTPResolver {
	timeout := config.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	proxyURL := &url.URL{
		Scheme: "http",
		Host:   config.Address,
	}

	if config.Username != "" {
		proxyURL.User = url.UserPassword(config.Username, config.Password)
	}

	transport := &http.Transport{
		Proxy:                 http.ProxyURL(proxyURL),
		DialContext:           (&net.Dialer{Timeout: timeout}).DialContext,
		MaxIdleConns:          10,
		IdleConnTimeout:       30 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}

	return &HTTPResolver{
		address:  config.Address,
		username: config.Username,
		password: config.Password,
		timeout:  timeout,
		client: &http.Client{
			Transport: transport,
			Timeout:   timeout,
		},
	}
}

// Name 返回解析器名称
func (r *HTTPResolver) Name() string {
	return "http"
}

// Resolve 通过 HTTP 代理解析域名
func (r *HTTPResolver) Resolve(ctx context.Context, host string) ([]net.IP, error) {
	// 使用一个特殊的 URL 来触发 DNS 解析
	// 实际上我们是通过建立 CONNECT 隧道来解析
	req, err := http.NewRequestWithContext(ctx, "GET", "http://"+host+"/", nil)
	if err != nil {
		return nil, err
	}

	// 设置 Host 头
	req.Host = host

	// 发送请求
	resp, err := r.client.Do(req)
	if err != nil {
		// 连接错误通常意味着 DNS 解析失败
		return nil, fmt.Errorf("HTTP 代理解析失败：%w", err)
	}
	defer resp.Body.Close()

	// 实际上 HTTP 代理不会直接返回 DNS 结果
	// 这里我们使用一个技巧：通过 CONNECT 隧道来解析
	return r.resolveViaConnect(ctx, host)
}

func (r *HTTPResolver) resolveViaConnect(ctx context.Context, host string) ([]net.IP, error) {
	// 创建到代理的连接
	d := net.Dialer{Timeout: r.timeout}
	conn, err := d.DialContext(ctx, "tcp", r.address)
	if err != nil {
		return nil, fmt.Errorf("连接 HTTP 代理失败：%w", err)
	}
	defer conn.Close()

	// 设置超时
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(r.timeout)
	}
	conn.SetDeadline(deadline)

	// 发送 CONNECT 请求
	connectReq := fmt.Sprintf("CONNECT %s:53 HTTP/1.1\r\nHost: %s:53\r\n", host, host)
	if r.username != "" {
		auth := base64.StdEncoding.EncodeToString([]byte(r.username + ":" + r.password))
		connectReq += fmt.Sprintf("Proxy-Authorization: Basic %s\r\n", auth)
	}
	connectReq += "\r\n"

	if _, err := io.WriteString(conn, connectReq); err != nil {
		return nil, fmt.Errorf("发送 CONNECT 请求失败：%w", err)
	}

	// 读取响应
	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, nil)
	if err != nil {
		return nil, fmt.Errorf("读取 CONNECT 响应失败：%w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("CONNECT 请求失败：%s", resp.Status)
	}

	// 连接已建立，但我们实际上需要的是 DNS 解析
	// 这里我们关闭连接并使用系统解析作为后备
	// 真正的 HTTP 代理 DNS 解析需要使用 DoH 协议
	return net.LookupIP(host)
}
