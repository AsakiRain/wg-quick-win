package resolver

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"time"
)

// Socks5Resolver SOCKS5H DNS 解析器
// 使用 SOCKS5 协议的 ATYP=0x03 (域名) 特性在代理端解析域名
type Socks5Resolver struct {
	address  string
	username string
	password string
	timeout  time.Duration
	pool     *connPool
}

// NewSocks5Resolver 创建 SOCKS5H DNS 解析器
func NewSocks5Resolver(config SOCKS5Config) *Socks5Resolver {
	timeout := config.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &Socks5Resolver{
		address:  config.Address,
		username: config.Username,
		password: config.Password,
		timeout:  timeout,
		pool:     newConnPool(5),
	}
}

// Name 返回解析器名称
func (r *Socks5Resolver) Name() string {
	return "socks5"
}

// Resolve 通过 SOCKS5 代理解析域名
func (r *Socks5Resolver) Resolve(ctx context.Context, host string) ([]net.IP, error) {
	// 获取连接
	conn, err := r.getConn(ctx)
	if err != nil {
		return nil, err
	}
	defer r.putConn(conn)

	// 设置超时
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(r.timeout)
	}
	conn.SetDeadline(deadline)

	// 发送 CONNECT 命令（ATYP=0x03 域名）
	if err := r.sendConnect(conn, host, 80); err != nil {
		return nil, err
	}

	// 读取响应
	ip, err := r.readResponse(conn)
	if err != nil {
		return nil, err
	}

	return []net.IP{ip}, nil
}

func (r *Socks5Resolver) getConn(ctx context.Context) (net.Conn, error) {
	// 尝试从连接池获取
	if conn := r.pool.get(); conn != nil {
		return conn, nil
	}

	// 创建新连接
	d := net.Dialer{Timeout: r.timeout}
	conn, err := d.DialContext(ctx, "tcp", r.address)
	if err != nil {
		return nil, fmt.Errorf("连接 SOCKS5 代理失败：%w", err)
	}

	// 握手
	if err := r.handshake(conn); err != nil {
		conn.Close()
		return nil, err
	}

	return conn, nil
}

func (r *Socks5Resolver) putConn(conn net.Conn) {
	r.pool.put(conn)
}

func (r *Socks5Resolver) handshake(conn net.Conn) error {
	// 发送问候：VER=5, NMETHODS=1, METHODS=0x02 (用户名/密码) 或 0x00 (无认证)
	var authMethod byte = 0x00
	if r.username != "" {
		authMethod = 0x02
	}

	greeting := []byte{0x05, 0x01, authMethod}
	if _, err := conn.Write(greeting); err != nil {
		return fmt.Errorf("发送 SOCKS5 问候失败：%w", err)
	}

	// 读取响应
	resp := make([]byte, 2)
	if _, err := io.ReadFull(conn, resp); err != nil {
		return fmt.Errorf("读取 SOCKS5 问候响应失败：%w", err)
	}

	if resp[0] != 0x05 {
		return fmt.Errorf("不支持的 SOCKS 版本：%d", resp[0])
	}

	// 如果需要认证
	if resp[1] == 0x02 {
		if err := r.authenticate(conn); err != nil {
			return err
		}
	} else if resp[1] != 0x00 {
		return fmt.Errorf("SOCKS5 代理不支持的认证方法：%d", resp[1])
	}

	return nil
}

func (r *Socks5Resolver) authenticate(conn net.Conn) error {
	// 发送认证信息
	username := []byte(r.username)
	password := []byte(r.password)

	auth := make([]byte, 0, 3+len(username)+len(password))
	auth = append(auth, 0x01, byte(len(username)))
	auth = append(auth, username...)
	auth = append(auth, byte(len(password)))
	auth = append(auth, password...)

	if _, err := conn.Write(auth); err != nil {
		return fmt.Errorf("发送认证信息失败：%w", err)
	}

	// 读取响应
	resp := make([]byte, 2)
	if _, err := io.ReadFull(conn, resp); err != nil {
		return fmt.Errorf("读取认证响应失败：%w", err)
	}

	if resp[1] != 0x00 {
		return fmt.Errorf("SOCKS5 认证失败")
	}

	return nil
}

func (r *Socks5Resolver) sendConnect(conn net.Conn, host string, port int) error {
	// 构建 CONNECT 请求
	// VER=5, CMD=1, RSV=0, ATYP=3 (域名)
	req := make([]byte, 0, 7+len(host))
	req = append(req, 0x05, 0x01, 0x00, 0x03)
	req = append(req, byte(len(host)))
	req = append(req, []byte(host)...)

	// 端口（大端序）
	portBytes := make([]byte, 2)
	binary.BigEndian.PutUint16(portBytes, uint16(port))
	req = append(req, portBytes...)

	if _, err := conn.Write(req); err != nil {
		return fmt.Errorf("发送 CONNECT 命令失败：%w", err)
	}

	return nil
}

func (r *Socks5Resolver) readResponse(conn net.Conn) (net.IP, error) {
	// 读取响应头：VER, REP, RSV, ATYP
	header := make([]byte, 4)
	if _, err := io.ReadFull(conn, header); err != nil {
		return nil, fmt.Errorf("读取 CONNECT 响应失败：%w", err)
	}

	if header[0] != 0x05 {
		return nil, fmt.Errorf("不支持的 SOCKS 版本：%d", header[0])
	}

	if header[1] != 0x00 {
		return nil, fmt.Errorf("SOCKS 连接失败，错误码：%d", header[1])
	}

	atyp := header[3]

	// 读取地址和端口
	switch atyp {
	case 0x01: // IPv4
		addr := make([]byte, 4)
		if _, err := io.ReadFull(conn, addr); err != nil {
			return nil, fmt.Errorf("读取 IPv4 地址失败：%w", err)
		}
		return net.IP(addr), nil

	case 0x03: // 域名
		var lenByte [1]byte
		if _, err := io.ReadFull(conn, lenByte[:]); err != nil {
			return nil, fmt.Errorf("读取域名长度失败：%w", err)
		}
		domainLen := int(lenByte[0])
		domain := make([]byte, domainLen)
		if _, err := io.ReadFull(conn, domain); err != nil {
			return nil, fmt.Errorf("读取域名失败：%w", err)
		}
		// 解析域名
		ips, err := net.LookupIP(string(domain))
		if err != nil {
			return nil, fmt.Errorf("解析域名失败：%w", err)
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("域名无 IP 地址")
		}
		return ips[0], nil

	case 0x04: // IPv6
		addr := make([]byte, 16)
		if _, err := io.ReadFull(conn, addr); err != nil {
			return nil, fmt.Errorf("读取 IPv6 地址失败：%w", err)
		}
		return net.IP(addr), nil

	default:
		return nil, fmt.Errorf("不支持的地址类型：%d", atyp)
	}
}

// connPool 简单的连接池
type connPool struct {
	conns chan net.Conn
}

func newConnPool(size int) *connPool {
	return &connPool{
		conns: make(chan net.Conn, size),
	}
}

func (p *connPool) get() net.Conn {
	select {
	case conn := <-p.conns:
		return conn
	default:
		return nil
	}
}

func (p *connPool) put(conn net.Conn) {
	select {
	case p.conns <- conn:
	default:
		conn.Close()
	}
}

func (p *connPool) close() {
	close(p.conns)
	for conn := range p.conns {
		conn.Close()
	}
}
