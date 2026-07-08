package resolver

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

// DoTResolver DNS over TLS 解析器
type DoTResolver struct {
	servers    []string
	timeout    time.Duration
	insecure   bool
	serverName string
	proxy      proxyConfig
	mu         sync.RWMutex
	current    int
}

// DoT 服务器地址
var defaultDoTServers = []string{
	"1.1.1.1:853",         // Cloudflare
	"1.0.0.1:853",         // Cloudflare
	"8.8.8.8:853",         // Google
	"8.8.4.4:853",         // Google
	"9.9.9.9:853",         // Quad9
	"149.112.112.112:853", // Quad9
}

// NewDoTResolver 创建 DNS over TLS 解析器
func NewDoTResolver(config DoTConfig) *DoTResolver {
	return NewDoTResolverWithProxy(config, proxyConfig{})
}

// NewDoTResolverWithProxy 创建可通过代理访问的 DNS over TLS 解析器。
func NewDoTResolverWithProxy(config DoTConfig, proxyCfg proxyConfig) *DoTResolver {
	timeout := config.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	servers := config.Servers
	if len(servers) == 0 {
		servers = defaultDoTServers
	}

	if proxyCfg.Timeout <= 0 {
		proxyCfg.Timeout = timeout
	}

	return &DoTResolver{
		servers:    servers,
		timeout:    timeout,
		insecure:   config.Insecure,
		serverName: config.ServerName,
		proxy:      proxyCfg,
		current:    0,
	}
}

// Name 返回解析器名称
func (r *DoTResolver) Name() string {
	return "dot"
}

// Resolve 通过 DNS over TLS 解析域名
func (r *DoTResolver) Resolve(ctx context.Context, host string) ([]net.IP, error) {
	r.mu.RLock()
	current := r.current
	r.mu.RUnlock()

	var lastErr error
	// 尝试所有服务器
	for i := 0; i < len(r.servers); i++ {
		server := r.servers[(current+i)%len(r.servers)]
		ips, err := r.resolveAllWithServer(ctx, host, server)
		if err == nil {
			return ips, nil
		}
		lastErr = err
	}

	if lastErr != nil {
		return nil, fmt.Errorf("所有 DoT 服务器都失败: %w", lastErr)
	}
	return nil, fmt.Errorf("所有 DoT 服务器都失败")
}

func (r *DoTResolver) resolveAllWithServer(ctx context.Context, host, server string) ([]net.IP, error) {
	var lastErr error
	for _, qtype := range []uint16{dnsTypeA, dnsTypeAAAA} {
		ips, err := r.resolveWithServer(ctx, host, server, qtype)
		if err != nil {
			lastErr = err
			continue
		}
		return ips, nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("无 A/AAAA 记录")
}

func (r *DoTResolver) resolveWithServer(ctx context.Context, host, server string, qtype uint16) ([]net.IP, error) {
	// 创建 TLS 配置
	serverName := r.serverName
	if serverName == "" {
		serverName = getServerName(server)
	}
	tlsConfig := &tls.Config{
		ServerName:         serverName,
		InsecureSkipVerify: r.insecure,
	}

	rawConn, err := r.proxy.dialContext(ctx, "tcp", server)
	if err != nil {
		return nil, fmt.Errorf("连接 DoT 服务器失败：%w", err)
	}
	conn := tls.Client(rawConn, tlsConfig)
	if err := conn.HandshakeContext(ctx); err != nil {
		rawConn.Close()
		return nil, fmt.Errorf("TLS 握手失败：%w", err)
	}
	defer conn.Close()

	// 设置超时
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(r.timeout)
	}
	conn.SetDeadline(deadline)

	// 构建 DNS 查询
	query, err := buildDNSQueryType(host, qtype)
	if err != nil {
		return nil, err
	}

	// 发送查询（先发送长度）
	length := make([]byte, 2)
	binary.BigEndian.PutUint16(length, uint16(len(query)))
	if _, err := conn.Write(length); err != nil {
		return nil, fmt.Errorf("发送 DNS 查询长度失败：%w", err)
	}

	if _, err := conn.Write(query); err != nil {
		return nil, fmt.Errorf("发送 DNS 查询失败：%w", err)
	}

	// 读取响应长度
	if _, err := io.ReadFull(conn, length); err != nil {
		return nil, fmt.Errorf("读取响应长度失败：%w", err)
	}
	respLen := binary.BigEndian.Uint16(length)

	// 读取响应
	resp := make([]byte, respLen)
	if _, err := io.ReadFull(conn, resp); err != nil {
		return nil, fmt.Errorf("读取 DNS 响应失败：%w", err)
	}

	// 解析 DNS 响应
	return parseDNSResponse(resp)
}

func getServerName(server string) string {
	host, _, _ := net.SplitHostPort(server)
	return host
}

const (
	dnsTypeA    uint16 = 1
	dnsTypeAAAA uint16 = 28
)

// buildDNSQuery 构建 DNS A 记录查询。
func buildDNSQuery(host string) ([]byte, error) {
	return buildDNSQueryType(host, dnsTypeA)
}

func buildDNSQueryType(host string, qtype uint16) ([]byte, error) {
	// DNS 头部
	header := make([]byte, 12)
	// ID (2 bytes)
	header[0] = 0x12
	header[1] = 0x34
	// Flags: Standard query (2 bytes)
	header[2] = 0x01
	header[3] = 0x00
	// QDCOUNT: 1 (2 bytes)
	header[4] = 0x00
	header[5] = 0x01
	// ANCOUNT: 0 (2 bytes)
	header[6] = 0x00
	header[7] = 0x00
	// NSCOUNT: 0 (2 bytes)
	header[8] = 0x00
	header[9] = 0x00
	// ARCOUNT: 0 (2 bytes)
	header[10] = 0x00
	header[11] = 0x00

	// 问题部分
	question := make([]byte, 0)
	for _, label := range splitDNSName(host) {
		question = append(question, byte(len(label)))
		question = append(question, []byte(label)...)
	}
	// 结束符
	question = append(question, 0x00)
	// 类型
	question = append(question, byte(qtype>>8), byte(qtype))
	// 类：IN (2 bytes)
	question = append(question, 0x00, 0x01)

	return append(header, question...), nil
}

func splitDNSName(host string) []string {
	return split(host, '.')
}

func split(s string, sep byte) []string {
	var result []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == sep {
			result = append(result, s[start:i])
			start = i + 1
		}
	}
	result = append(result, s[start:])
	return result
}

// parseDNSResponse 解析 DNS 响应
func parseDNSResponse(resp []byte) ([]net.IP, error) {
	if len(resp) < 12 {
		return nil, fmt.Errorf("DNS 响应太短")
	}

	// 检查响应码
	flags := binary.BigEndian.Uint16(resp[2:4])
	rcode := flags & 0x000F
	if rcode != 0 {
		return nil, fmt.Errorf("DNS 错误码：%d", rcode)
	}

	// 获取答案数量
	ancount := binary.BigEndian.Uint16(resp[6:8])
	if ancount == 0 {
		return nil, fmt.Errorf("无 DNS 答案")
	}

	// 跳过头部
	offset := 12

	// 跳过问题部分
	for offset < len(resp) && resp[offset] != 0 {
		labelLen := int(resp[offset])
		offset += labelLen + 1
	}
	offset += 5 // 跳过结束符、类型和类

	// 解析答案
	var ips []net.IP
	for i := 0; i < int(ancount) && offset < len(resp); i++ {
		// 跳过名字（可能是指针）
		for offset < len(resp) && resp[offset] != 0 && (resp[offset]&0xC0) == 0 {
			labelLen := int(resp[offset])
			offset += labelLen + 1
		}
		if offset < len(resp) && (resp[offset]&0xC0) == 0xC0 {
			offset += 2 // 指针
		} else if offset < len(resp) {
			offset++ // 结束符
		}

		if offset+10 > len(resp) {
			break
		}

		// 类型 (2 bytes)
		qtype := binary.BigEndian.Uint16(resp[offset : offset+2])
		offset += 2

		// 类 (2 bytes)
		offset += 2

		// TTL (4 bytes)
		offset += 4

		// 数据长度 (2 bytes)
		rdlength := binary.BigEndian.Uint16(resp[offset : offset+2])
		offset += 2

		// 数据
		if offset+int(rdlength) > len(resp) {
			break
		}

		switch {
		case qtype == dnsTypeA && rdlength == 4:
			ip := make(net.IP, 4)
			copy(ip, resp[offset:offset+4])
			ips = append(ips, ip)
		case qtype == dnsTypeAAAA && rdlength == 16:
			ip := make(net.IP, 16)
			copy(ip, resp[offset:offset+16])
			ips = append(ips, ip)
		}

		offset += int(rdlength)
	}

	if len(ips) == 0 {
		return nil, fmt.Errorf("无 A/AAAA 记录")
	}

	return ips, nil
}
