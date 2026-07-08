package resolver

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func TestDoHResolverUsesHTTPProxy(t *testing.T) {
	var connectCount int32
	proxyAddr, stopProxy := startHTTPConnectProxy(t, &connectCount)
	defer stopProxy()

	dohServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read DoH query: %v", err)
			return
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(testDNSResponse(query, net.IPv4(203, 0, 113, 10)))
	}))
	defer dohServer.Close()

	res := NewDoHResolverWithProxy(DoHConfig{
		Enabled:   true,
		Endpoints: []string{dohServer.URL},
		Timeout:   2 * time.Second,
		Insecure:  true,
	}, proxyConfig{
		Type:    "http",
		Address: proxyAddr,
		Timeout: 2 * time.Second,
	})

	ips, err := res.Resolve(context.Background(), "peer.example.com")
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if len(ips) != 1 || !ips[0].Equal(net.IPv4(203, 0, 113, 10)) {
		t.Fatalf("unexpected IPs: %v", ips)
	}
	if atomic.LoadInt32(&connectCount) == 0 {
		t.Fatal("expected DoH request to use HTTP CONNECT proxy")
	}
}

func TestDoTResolverUsesHTTPProxy(t *testing.T) {
	var connectCount int32
	proxyAddr, stopProxy := startHTTPConnectProxy(t, &connectCount)
	defer stopProxy()

	dotAddr, stopDoT := startTLSDNSTestServer(t, net.IPv4(198, 51, 100, 20))
	defer stopDoT()

	res := NewDoTResolverWithProxy(DoTConfig{
		Enabled:  true,
		Servers:  []string{dotAddr},
		Timeout:  2 * time.Second,
		Insecure: true,
	}, proxyConfig{
		Type:    "http",
		Address: "http://" + proxyAddr,
		Timeout: 2 * time.Second,
	})

	ips, err := res.Resolve(context.Background(), "peer.example.com")
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if len(ips) != 1 || !ips[0].Equal(net.IPv4(198, 51, 100, 20)) {
		t.Fatalf("unexpected IPs: %v", ips)
	}
	if atomic.LoadInt32(&connectCount) == 0 {
		t.Fatal("expected DoT connection to use HTTP CONNECT proxy")
	}
}

func TestDoHResolverUsesSOCKS5Proxy(t *testing.T) {
	var connectCount int32
	proxyAddr, stopProxy := startSOCKS5Proxy(t, &connectCount)
	defer stopProxy()

	dohServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read DoH query: %v", err)
			return
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(testDNSResponse(query, net.IPv4(203, 0, 113, 11)))
	}))
	defer dohServer.Close()

	res := NewDoHResolverWithProxy(DoHConfig{
		Enabled:   true,
		Endpoints: []string{dohServer.URL},
		Timeout:   2 * time.Second,
		Insecure:  true,
	}, proxyConfig{
		Type:    "socks5",
		Address: proxyAddr,
		Timeout: 2 * time.Second,
	})

	ips, err := res.Resolve(context.Background(), "peer.example.com")
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if len(ips) != 1 || !ips[0].Equal(net.IPv4(203, 0, 113, 11)) {
		t.Fatalf("unexpected IPs: %v", ips)
	}
	if atomic.LoadInt32(&connectCount) == 0 {
		t.Fatal("expected DoH request to use SOCKS5 proxy")
	}
}

func TestDoHResolverResolvesAAAAWhenAIsMissing(t *testing.T) {
	ipv6 := net.ParseIP("2001:db8::1234")
	var queries []uint16
	dohServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read DoH query: %v", err)
			return
		}
		qtype := testDNSQueryType(query)
		queries = append(queries, qtype)
		w.Header().Set("Content-Type", "application/dns-message")
		if qtype == dnsTypeAAAA {
			_, _ = w.Write(testDNSResponse(query, ipv6))
			return
		}
		_, _ = w.Write(testDNSNoAnswerResponse(query))
	}))
	defer dohServer.Close()

	res := NewDoHResolverWithProxy(DoHConfig{
		Enabled:   true,
		Endpoints: []string{dohServer.URL},
		Timeout:   2 * time.Second,
		Insecure:  true,
	}, proxyConfig{})

	ips, err := res.Resolve(context.Background(), "v6.example.com")
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if len(ips) != 1 || !ips[0].Equal(ipv6) {
		t.Fatalf("unexpected IPs: %v", ips)
	}
	if len(queries) != 2 || queries[0] != dnsTypeA || queries[1] != dnsTypeAAAA {
		t.Fatalf("expected A then AAAA queries, got %v", queries)
	}
}

func TestDoTResolverUsesSOCKS5Proxy(t *testing.T) {
	var connectCount int32
	proxyAddr, stopProxy := startSOCKS5Proxy(t, &connectCount)
	defer stopProxy()

	dotAddr, stopDoT := startTLSDNSTestServer(t, net.IPv4(198, 51, 100, 21))
	defer stopDoT()

	res := NewDoTResolverWithProxy(DoTConfig{
		Enabled:  true,
		Servers:  []string{dotAddr},
		Timeout:  2 * time.Second,
		Insecure: true,
	}, proxyConfig{
		Type:    "socks5",
		Address: proxyAddr,
		Timeout: 2 * time.Second,
	})

	ips, err := res.Resolve(context.Background(), "peer.example.com")
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if len(ips) != 1 || !ips[0].Equal(net.IPv4(198, 51, 100, 21)) {
		t.Fatalf("unexpected IPs: %v", ips)
	}
	if atomic.LoadInt32(&connectCount) == 0 {
		t.Fatal("expected DoT connection to use SOCKS5 proxy")
	}
}

func startHTTPConnectProxy(t *testing.T, connectCount *int32) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen proxy: %v", err)
	}
	done := make(chan struct{})

	go func() {
		for {
			client, err := ln.Accept()
			if err != nil {
				select {
				case <-done:
					return
				default:
					t.Logf("accept proxy: %v", err)
					return
				}
			}
			go handleHTTPConnectProxyConn(t, client, connectCount)
		}
	}()

	return ln.Addr().String(), func() {
		close(done)
		_ = ln.Close()
	}
}

func handleHTTPConnectProxyConn(t *testing.T, client net.Conn, connectCount *int32) {
	t.Helper()
	defer client.Close()

	reader := bufio.NewReader(client)
	req, err := http.ReadRequest(reader)
	if err != nil {
		t.Logf("read proxy request: %v", err)
		return
	}
	if req.Method != http.MethodConnect {
		t.Logf("unexpected proxy method: %s", req.Method)
		return
	}
	atomic.AddInt32(connectCount, 1)

	target, err := net.Dial("tcp", req.Host)
	if err != nil {
		_, _ = io.WriteString(client, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
		return
	}
	defer target.Close()

	_, _ = io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n")
	go func() { _, _ = io.Copy(target, reader) }()
	_, _ = io.Copy(client, target)
}

func startSOCKS5Proxy(t *testing.T, connectCount *int32) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen SOCKS5 proxy: %v", err)
	}
	done := make(chan struct{})

	go func() {
		for {
			client, err := ln.Accept()
			if err != nil {
				select {
				case <-done:
					return
				default:
					t.Logf("accept SOCKS5 proxy: %v", err)
					return
				}
			}
			go handleSOCKS5ProxyConn(t, client, connectCount)
		}
	}()

	return ln.Addr().String(), func() {
		close(done)
		_ = ln.Close()
	}
}

func handleSOCKS5ProxyConn(t *testing.T, client net.Conn, connectCount *int32) {
	t.Helper()
	defer client.Close()

	var header [2]byte
	if _, err := io.ReadFull(client, header[:]); err != nil {
		t.Logf("read SOCKS5 greeting: %v", err)
		return
	}
	methods := make([]byte, int(header[1]))
	if _, err := io.ReadFull(client, methods); err != nil {
		t.Logf("read SOCKS5 methods: %v", err)
		return
	}
	if _, err := client.Write([]byte{0x05, 0x00}); err != nil {
		return
	}

	reqHead := make([]byte, 4)
	if _, err := io.ReadFull(client, reqHead); err != nil {
		t.Logf("read SOCKS5 request: %v", err)
		return
	}
	if reqHead[1] != 0x01 {
		t.Logf("unexpected SOCKS5 command: %d", reqHead[1])
		return
	}
	host, err := readSOCKS5Host(client, reqHead[3])
	if err != nil {
		t.Logf("read SOCKS5 host: %v", err)
		return
	}
	var portBuf [2]byte
	if _, err := io.ReadFull(client, portBuf[:]); err != nil {
		t.Logf("read SOCKS5 port: %v", err)
		return
	}
	port := binary.BigEndian.Uint16(portBuf[:])

	target, err := net.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(int(port))))
	if err != nil {
		_, _ = client.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer target.Close()
	atomic.AddInt32(connectCount, 1)

	_, _ = client.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})
	go func() { _, _ = io.Copy(target, client) }()
	_, _ = io.Copy(client, target)
}

func readSOCKS5Host(r io.Reader, atyp byte) (string, error) {
	switch atyp {
	case 0x01:
		buf := make([]byte, 4)
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", err
		}
		return net.IP(buf).String(), nil
	case 0x03:
		var lenBuf [1]byte
		if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
			return "", err
		}
		buf := make([]byte, int(lenBuf[0]))
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", err
		}
		return string(buf), nil
	case 0x04:
		buf := make([]byte, 16)
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", err
		}
		return net.IP(buf).String(), nil
	default:
		return "", io.ErrUnexpectedEOF
	}
}

func startTLSDNSTestServer(t *testing.T, answer net.IP) (string, func()) {
	t.Helper()

	cert, err := generateTestCert()
	if err != nil {
		t.Fatalf("generate cert: %v", err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatalf("listen DoT: %v", err)
	}
	done := make(chan struct{})

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				select {
				case <-done:
					return
				default:
					t.Logf("accept DoT: %v", err)
					return
				}
			}
			go func(conn net.Conn) {
				defer conn.Close()
				var lenBuf [2]byte
				if _, err := io.ReadFull(conn, lenBuf[:]); err != nil {
					return
				}
				query := make([]byte, binary.BigEndian.Uint16(lenBuf[:]))
				if _, err := io.ReadFull(conn, query); err != nil {
					return
				}
				resp := testDNSResponse(query, answer)
				binary.BigEndian.PutUint16(lenBuf[:], uint16(len(resp)))
				_, _ = conn.Write(lenBuf[:])
				_, _ = conn.Write(resp)
			}(conn)
		}
	}()

	return ln.Addr().String(), func() {
		close(done)
		_ = ln.Close()
	}
}

func testDNSResponse(query []byte, answer net.IP) []byte {
	question := query[12:]
	qtype := testDNSQueryType(query)
	answerBytes := answer.To4()
	if qtype == dnsTypeAAAA {
		answerBytes = answer.To16()
	}
	resp := make([]byte, 0, 12+len(question)+28)
	resp = append(resp, query[0], query[1], 0x81, 0x80)
	resp = append(resp, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00)
	resp = append(resp, question...)
	resp = append(resp, 0xc0, 0x0c)
	resp = append(resp, byte(qtype>>8), byte(qtype), 0x00, 0x01)
	resp = append(resp, 0x00, 0x00, 0x00, 0x3c)
	resp = append(resp, byte(len(answerBytes)>>8), byte(len(answerBytes)))
	resp = append(resp, answerBytes...)
	return resp
}

func testDNSNoAnswerResponse(query []byte) []byte {
	question := query[12:]
	resp := make([]byte, 0, 12+len(question))
	resp = append(resp, query[0], query[1], 0x81, 0x80)
	resp = append(resp, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00)
	resp = append(resp, question...)
	return resp
}

func testDNSQueryType(query []byte) uint16 {
	offset := 12
	for offset < len(query) && query[offset] != 0 {
		offset += int(query[offset]) + 1
	}
	if offset+3 >= len(query) {
		return 0
	}
	offset++
	return binary.BigEndian.Uint16(query[offset : offset+2])
}

func generateTestCert() (tls.Certificate, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return tls.Certificate{}, err
	}
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	return tls.X509KeyPair(certPEM, keyPEM)
}
