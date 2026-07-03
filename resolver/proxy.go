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
	"strings"
	"time"
)

type proxyConfig struct {
	Type     string
	Address  string
	Username string
	Password string
	Timeout  time.Duration
}

func (p proxyConfig) enabled() bool {
	return p.Type != "" && p.Address != ""
}

func (p proxyConfig) dialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if !p.enabled() {
		timeout := p.Timeout
		if timeout <= 0 {
			timeout = 10 * time.Second
		}
		return (&net.Dialer{Timeout: timeout}).DialContext(ctx, network, address)
	}

	switch p.Type {
	case "socks5":
		return p.dialSOCKS5(ctx, network, address)
	case "http":
		return p.dialHTTPConnect(ctx, network, address)
	default:
		return nil, fmt.Errorf("unsupported proxy type %q", p.Type)
	}
}

func (p proxyConfig) httpProxyURL() (*url.URL, error) {
	if !p.enabled() || p.Type != "http" {
		return nil, nil
	}
	raw := p.Address
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if u.Scheme == "" {
		u.Scheme = "http"
	}
	if p.Username != "" {
		u.User = url.UserPassword(p.Username, p.Password)
	}
	return u, nil
}

func (p proxyConfig) proxyHost() string {
	if strings.Contains(p.Address, "://") {
		if u, err := url.Parse(p.Address); err == nil && u.Host != "" {
			return u.Host
		}
	}
	return p.Address
}

func (p proxyConfig) dialHTTPConnect(ctx context.Context, network, address string) (net.Conn, error) {
	if network != "tcp" {
		return nil, fmt.Errorf("HTTP proxy only supports tcp, got %s", network)
	}
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	conn, err := (&net.Dialer{Timeout: timeout}).DialContext(ctx, "tcp", p.proxyHost())
	if err != nil {
		return nil, fmt.Errorf("connect HTTP proxy failed: %w", err)
	}

	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(timeout)
	}
	_ = conn.SetDeadline(deadline)

	req := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n", address, address)
	if p.Username != "" {
		auth := base64.StdEncoding.EncodeToString([]byte(p.Username + ":" + p.Password))
		req += fmt.Sprintf("Proxy-Authorization: Basic %s\r\n", auth)
	}
	req += "\r\n"

	if _, err := io.WriteString(conn, req); err != nil {
		conn.Close()
		return nil, fmt.Errorf("send HTTP CONNECT failed: %w", err)
	}

	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("read HTTP CONNECT response failed: %w", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		conn.Close()
		return nil, fmt.Errorf("HTTP CONNECT failed: %s", resp.Status)
	}

	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

func (p proxyConfig) dialSOCKS5(ctx context.Context, network, address string) (net.Conn, error) {
	if network != "tcp" {
		return nil, fmt.Errorf("SOCKS5 proxy only supports tcp, got %s", network)
	}
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	conn, err := (&net.Dialer{Timeout: timeout}).DialContext(ctx, "tcp", p.proxyHost())
	if err != nil {
		return nil, fmt.Errorf("connect SOCKS5 proxy failed: %w", err)
	}

	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(timeout)
	}
	_ = conn.SetDeadline(deadline)

	authMethod := byte(0x00)
	if p.Username != "" {
		authMethod = 0x02
	}
	if _, err := conn.Write([]byte{0x05, 0x01, authMethod}); err != nil {
		conn.Close()
		return nil, fmt.Errorf("send SOCKS5 greeting failed: %w", err)
	}

	resp := make([]byte, 2)
	if _, err := io.ReadFull(conn, resp); err != nil {
		conn.Close()
		return nil, fmt.Errorf("read SOCKS5 greeting failed: %w", err)
	}
	if resp[0] != 0x05 {
		conn.Close()
		return nil, fmt.Errorf("unsupported SOCKS version %d", resp[0])
	}
	if resp[1] == 0x02 {
		if err := p.socks5Auth(conn); err != nil {
			conn.Close()
			return nil, err
		}
	} else if resp[1] != 0x00 {
		conn.Close()
		return nil, fmt.Errorf("unsupported SOCKS5 auth method %d", resp[1])
	}

	host, port, err := net.SplitHostPort(address)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("invalid target address %q: %w", address, err)
	}
	portNum, err := net.LookupPort("tcp", port)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("invalid target port %q: %w", port, err)
	}

	req := []byte{0x05, 0x01, 0x00}
	ip := net.ParseIP(host)
	if ip4 := ip.To4(); ip4 != nil {
		req = append(req, 0x01)
		req = append(req, ip4...)
	} else if ip != nil {
		req = append(req, 0x04)
		req = append(req, ip.To16()...)
	} else {
		if len(host) > 255 {
			conn.Close()
			return nil, fmt.Errorf("target host too long")
		}
		req = append(req, 0x03, byte(len(host)))
		req = append(req, []byte(host)...)
	}
	req = append(req, byte(portNum>>8), byte(portNum))

	if _, err := conn.Write(req); err != nil {
		conn.Close()
		return nil, fmt.Errorf("send SOCKS5 connect failed: %w", err)
	}

	header := make([]byte, 4)
	if _, err := io.ReadFull(conn, header); err != nil {
		conn.Close()
		return nil, fmt.Errorf("read SOCKS5 connect response failed: %w", err)
	}
	if header[1] != 0x00 {
		conn.Close()
		return nil, fmt.Errorf("SOCKS5 connect failed with code %d", header[1])
	}
	if err := discardSOCKS5BindAddr(conn, header[3]); err != nil {
		conn.Close()
		return nil, err
	}

	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

func (p proxyConfig) socks5Auth(conn net.Conn) error {
	if len(p.Username) > 255 || len(p.Password) > 255 {
		return fmt.Errorf("SOCKS5 username/password too long")
	}
	req := []byte{0x01, byte(len(p.Username))}
	req = append(req, []byte(p.Username)...)
	req = append(req, byte(len(p.Password)))
	req = append(req, []byte(p.Password)...)
	if _, err := conn.Write(req); err != nil {
		return fmt.Errorf("send SOCKS5 auth failed: %w", err)
	}
	resp := make([]byte, 2)
	if _, err := io.ReadFull(conn, resp); err != nil {
		return fmt.Errorf("read SOCKS5 auth failed: %w", err)
	}
	if resp[1] != 0x00 {
		return fmt.Errorf("SOCKS5 auth failed")
	}
	return nil
}

func discardSOCKS5BindAddr(conn net.Conn, atyp byte) error {
	switch atyp {
	case 0x01:
		_, err := io.ReadFull(conn, make([]byte, 6))
		return err
	case 0x03:
		var lenByte [1]byte
		if _, err := io.ReadFull(conn, lenByte[:]); err != nil {
			return err
		}
		_, err := io.ReadFull(conn, make([]byte, int(lenByte[0])+2))
		return err
	case 0x04:
		_, err := io.ReadFull(conn, make([]byte, 18))
		return err
	default:
		return fmt.Errorf("unsupported SOCKS5 bind address type %d", atyp)
	}
}
