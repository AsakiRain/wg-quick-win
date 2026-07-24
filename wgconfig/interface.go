package wgconfig

import (
	"encoding/base64"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/curve25519"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

// InterfaceConfig WireGuard 接口配置
type InterfaceConfig struct {
	// Name 接口名称（从文件名推导）
	Name string

	// PrivateKey 私钥
	PrivateKey wgtypes.Key

	// PublicKey 公钥（由私钥推导）
	PublicKey wgtypes.Key

	// Address 地址列表
	Address []net.IPNet

	// DNS DNS 服务器列表
	DNS []net.IP

	// MTU MTU 值
	MTU int

	// ListenPort WireGuard 监听端口（nil 表示未配置）
	ListenPort *int

	// FwMark WireGuard firewall mark（nil 表示未配置）
	FwMark *int

	// Table 路由表（nil 表示关闭）
	Table *int

	// WgBin 用户空间 WireGuard 二进制路径
	WgBin string

	// PreUp 启动前执行的脚本
	PreUp []string

	// PostUp 启动后执行的脚本
	PostUp []string

	// PreDown 停止前执行的脚本
	PreDown []string

	// PostDown 停止后执行的脚本
	PostDown []string

	// Peers 对等点配置
	Peers []PeerConfig
}

// PeerConfig 对等点配置
type PeerConfig struct {
	// PublicKey 公钥
	PublicKey wgtypes.Key

	// PresharedKey 预共享密钥（可选）
	PresharedKey *wgtypes.Key

	// Endpoint 端点地址
	Endpoint *net.UDPAddr

	// AllowedIPs 允许的 IP 列表
	AllowedIPs []net.IPNet

	// Keepalive 保持连接间隔
	Keepalive time.Duration
}

// parseState 解析状态
type parseState int

const (
	stateUnknown parseState = iota
	stateInterface
	statePeer
)

// ParseInterfaceConfig 解析 WireGuard 接口配置文件
func ParseInterfaceConfig(path string) (*InterfaceConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	return ParseInterfaceConfigFromBytes(data)
}

// ParseInterfaceConfigFromBytes 从字节解析配置
func ParseInterfaceConfigFromBytes(data []byte) (*InterfaceConfig, error) {
	cfg := &InterfaceConfig{
		MTU: 1420, // 默认 MTU
	}

	state := stateUnknown
	var currentPeer *PeerConfig

	lines := strings.Split(string(data), "\n")

	for lineNum, line := range lines {
		// 去除注释和空白
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		// 处理节标记
		if line == "[Interface]" {
			state = stateInterface
			continue
		}
		if line == "[Peer]" {
			state = statePeer
			cfg.Peers = append(cfg.Peers, PeerConfig{})
			currentPeer = &cfg.Peers[len(cfg.Peers)-1]
			continue
		}

		// 解析键值对
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("line %d: invalid format, expected key=value", lineNum+1)
		}

		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])

		switch state {
		case stateInterface:
			if err := parseInterfaceLine(cfg, key, value); err != nil {
				return nil, fmt.Errorf("line %d: %w", lineNum+1, err)
			}
		case statePeer:
			if currentPeer == nil {
				return nil, fmt.Errorf("line %d: peer config not initialized", lineNum+1)
			}
			if err := parsePeerLine(currentPeer, key, value); err != nil {
				return nil, fmt.Errorf("line %d: %w", lineNum+1, err)
			}
		default:
			return nil, fmt.Errorf("line %d: unknown state", lineNum+1)
		}
	}

	// 验证必要配置
	if cfg.PrivateKey.String() == "" {
		return nil, fmt.Errorf("missing required field: PrivateKey")
	}

	// 由私钥推导公钥
	cfg.PublicKey = privateKeyToPublicKey(cfg.PrivateKey)

	return cfg, nil
}

// parseInterfaceLine 解析 Interface 节的行
func parseInterfaceLine(cfg *InterfaceConfig, key, value string) error {
	switch strings.ToLower(key) {
	case "privatekey":
		key, err := wgtypes.ParseKey(value)
		if err != nil {
			return fmt.Errorf("invalid PrivateKey: %w", err)
		}
		cfg.PrivateKey = key

	case "address":
		// 支持多个地址，逗号分隔
		addrs := strings.Split(value, ",")
		for _, addr := range addrs {
			addr = strings.TrimSpace(addr)
			ip, ipnet, err := net.ParseCIDR(addr)
			if err != nil {
				// 尝试添加/32 掩码
				if ip := net.ParseIP(addr); ip != nil {
					parsedIP, parsedNet, err := net.ParseCIDR(addr + "/32")
					if err != nil {
						return fmt.Errorf("invalid Address: %s", addr)
					}
					ip = parsedIP
					ipnet = parsedNet
				} else {
					return fmt.Errorf("invalid Address: %s", addr)
				}
			}
			ipnet.IP = ip
			cfg.Address = append(cfg.Address, *ipnet)
		}

	case "dns":
		// 支持多个 DNS，逗号分隔
		dnsList := strings.Split(value, ",")
		for _, dns := range dnsList {
			dns = strings.TrimSpace(dns)
			ip := net.ParseIP(dns)
			if ip == nil {
				return fmt.Errorf("invalid DNS: %s", dns)
			}
			cfg.DNS = append(cfg.DNS, ip)
		}

	case "mtu":
		var mtu int
		if _, err := fmt.Sscanf(value, "%d", &mtu); err != nil {
			return fmt.Errorf("invalid MTU: %s", value)
		}
		cfg.MTU = mtu

	case "listenport":
		var port int
		if _, err := fmt.Sscanf(value, "%d", &port); err != nil {
			return fmt.Errorf("invalid ListenPort: %s", value)
		}
		if port < 0 || port > 65535 {
			return fmt.Errorf("invalid ListenPort: %s", value)
		}
		cfg.ListenPort = &port

	case "fwmark":
		mark, err := parseFwMark(value)
		if err != nil {
			return err
		}
		cfg.FwMark = &mark

	case "saveconfig":
		return fmt.Errorf("unsupported Interface option SaveConfig: wg-quick-win does not write back interface config files")

	case "table":
		if strings.ToLower(value) == "off" || strings.ToLower(value) == "false" {
			off := 0
			cfg.Table = &off
		} else if strings.ToLower(value) == "auto" || strings.ToLower(value) == "true" {
			// nil 表示 auto
			cfg.Table = nil
		} else {
			var table int
			if _, err := fmt.Sscanf(value, "%d", &table); err != nil {
				return fmt.Errorf("invalid Table: %s", value)
			}
			cfg.Table = &table
		}

	case "wgbin":
		cfg.WgBin = value

	case "preup":
		cfg.PreUp = append(cfg.PreUp, value)

	case "postup":
		cfg.PostUp = append(cfg.PostUp, value)

	case "predown":
		cfg.PreDown = append(cfg.PreDown, value)

	case "postdown":
		cfg.PostDown = append(cfg.PostDown, value)

	default:
		return fmt.Errorf("unsupported Interface option: %s", key)
	}

	return nil
}

// parsePeerLine 解析 Peer 节的行
func parsePeerLine(peer *PeerConfig, key, value string) error {
	switch strings.ToLower(key) {
	case "publickey":
		key, err := wgtypes.ParseKey(value)
		if err != nil {
			return fmt.Errorf("invalid PublicKey: %w", err)
		}
		peer.PublicKey = key

	case "presharedkey":
		key, err := wgtypes.ParseKey(value)
		if err != nil {
			return fmt.Errorf("invalid PresharedKey: %w", err)
		}
		peer.PresharedKey = &key

	case "endpoint":
		// 解析 endpoint，支持域名和 IP
		host, portStr, err := net.SplitHostPort(value)
		if err != nil {
			return fmt.Errorf("invalid Endpoint: %w", err)
		}

		var port int
		if _, err := fmt.Sscanf(portStr, "%d", &port); err != nil {
			return fmt.Errorf("invalid Endpoint port: %s", portStr)
		}

		// 尝试解析为 IP
		if ip := net.ParseIP(host); ip != nil {
			peer.Endpoint = &net.UDPAddr{IP: ip, Port: port}
		} else {
			// 保留域名，在运行时解析
			// 这里我们存储一个临时的端点，实际解析在 DDNS 模块进行
			peer.Endpoint = &net.UDPAddr{
				IP:   net.ParseIP("0.0.0.0"), // 占位符
				Port: port,
				Zone: host, // 使用 Zone 存储域名
			}
		}

	case "allowedips":
		// 支持多个 IP，逗号分隔
		ips := strings.Split(value, ",")
		for _, ip := range ips {
			ip = strings.TrimSpace(ip)
			_, ipnet, err := net.ParseCIDR(ip)
			if err != nil {
				return fmt.Errorf("invalid AllowedIPs: %s", ip)
			}
			peer.AllowedIPs = append(peer.AllowedIPs, *ipnet)
		}

	case "persistentkeepalive":
		var interval int
		if _, err := fmt.Sscanf(value, "%d", &interval); err != nil {
			return fmt.Errorf("invalid PersistentKeepalive: %s", value)
		}
		peer.Keepalive = time.Duration(interval) * time.Second

	default:
		return fmt.Errorf("unsupported Peer option: %s", key)
	}

	return nil
}

func parseFwMark(value string) (int, error) {
	value = strings.TrimSpace(value)
	if strings.EqualFold(value, "off") {
		return 0, nil
	}
	mark, err := strconv.ParseInt(value, 0, 64)
	if err != nil || mark < 0 || mark > 0xffffffff {
		return 0, fmt.Errorf("invalid FwMark: %s", value)
	}
	return int(mark), nil
}

// privateKeyToPublicKey 由私钥推导公钥
// 使用 curve25519 算法从私钥推导公钥
func privateKeyToPublicKey(privateKey wgtypes.Key) wgtypes.Key {
	var publicKey, privBytes [32]byte
	copy(privBytes[:], privateKey[:])

	// 使用 curve25519 ScalarBaseMult 从私钥推导公钥
	// 注意：wgctrl 的 Key 类型底层是 [32]byte
	curve25519.ScalarBaseMult(&publicKey, &privBytes)

	var result wgtypes.Key
	copy(result[:], publicKey[:])
	return result
}

// HasDomainEndpoint 检查是否有域名端点（需要 DDNS）
func (cfg *InterfaceConfig) HasDomainEndpoint() bool {
	for _, peer := range cfg.Peers {
		if peer.Endpoint != nil && peer.Endpoint.IP.Equal(net.ParseIP("0.0.0.0")) {
			return true
		}
	}
	return false
}

// GetDomainEndpoints 获取所有域名端点
func (cfg *InterfaceConfig) GetDomainEndpoints() map[string]string {
	endpoints := make(map[string]string)
	for _, peer := range cfg.Peers {
		if peer.Endpoint != nil && peer.Endpoint.IP.Equal(net.ParseIP("0.0.0.0")) {
			// Zone 中存储了域名
			endpoints[peer.PublicKey.String()] = peer.Endpoint.Zone
		}
	}
	return endpoints
}

// parseIPNet 解析 IPNet
func parseIPNet(s string) (net.IPNet, error) {
	var zero net.IPNet

	// 尝试直接解析为 CIDR
	_, ipnet, err := net.ParseCIDR(s)
	if err == nil {
		return *ipnet, nil
	}

	// 尝试解析为 IP，添加/32 掩码
	if ip := net.ParseIP(s); ip != nil {
		if ip.To4() != nil {
			_, ipnet, _ = net.ParseCIDR(s + "/32")
		} else {
			_, ipnet, _ = net.ParseCIDR(s + "/128")
		}
		if ipnet != nil {
			return *ipnet, nil
		}
	}

	return zero, fmt.Errorf("invalid IP/CIDR: %s", s)
}

// parseIP 解析 IP
func parseIP(s string) (net.IP, error) {
	ip := net.ParseIP(s)
	if ip == nil {
		return nil, fmt.Errorf("invalid IP: %s", s)
	}
	return ip, nil
}

// netipPrefixToIPNet 转换 netip.Prefix 为 net.IPNet
func netipPrefixToIPNet(prefix netip.Prefix) net.IPNet {
	return net.IPNet{
		IP:   prefix.Addr().AsSlice(),
		Mask: net.CIDRMask(prefix.Bits(), prefix.Addr().BitLen()),
	}
}

// encodeBase64 Base64 编码
func encodeBase64(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}

// decodeBase64 Base64 解码
func decodeBase64(s string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(s)
}
