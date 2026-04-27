package wireguard

import (
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"strings"
)

type cmdRunner interface {
	Run(name string, args ...string) ([]byte, error)
}

type osCmdRunner struct{}

func (r osCmdRunner) Run(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).CombinedOutput()
}

var commandRunner cmdRunner = osCmdRunner{}

func runCommand(name string, args ...string) error {
	out, err := commandRunner.Run(name, args...)
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("%s %v failed: %w: %s", name, args, err, msg)
		}
		return fmt.Errorf("%s %v failed: %w", name, args, err)
	}
	return nil
}

// SetIPAddress 设置接口 IPv4 地址与掩码。
func SetIPAddress(iface, ip, mask string) error {
	if strings.TrimSpace(iface) == "" || strings.TrimSpace(ip) == "" || strings.TrimSpace(mask) == "" {
		return fmt.Errorf("iface/ip/mask are required")
	}
	return runCommand("netsh", "interface", "ip", "set", "address", fmt.Sprintf("name=%s", iface), "static", ip, mask)
}

// SetMTU 设置接口 MTU。
func SetMTU(iface string, mtu int) error {
	if strings.TrimSpace(iface) == "" {
		return fmt.Errorf("iface is required")
	}
	if mtu <= 0 {
		return fmt.Errorf("invalid mtu: %d", mtu)
	}
	return runCommand("netsh", "interface", "ipv4", "set", "subinterface", iface, fmt.Sprintf("mtu=%d", mtu), "store=active")
}

// AddRoute 添加路由。
func AddRoute(dest, iface string, metric int) error {
	if strings.TrimSpace(dest) == "" || strings.TrimSpace(iface) == "" {
		return fmt.Errorf("dest/iface are required")
	}
	if metric < 0 {
		return fmt.Errorf("invalid metric: %d", metric)
	}
	return runCommand("netsh", "interface", "ipv4", "add", "route", dest, fmt.Sprintf("interface=%s", iface), fmt.Sprintf("metric=%d", metric), "store=active")
}

// DeleteRoute 删除路由。
func DeleteRoute(dest, iface string) error {
	if strings.TrimSpace(dest) == "" || strings.TrimSpace(iface) == "" {
		return fmt.Errorf("dest/iface are required")
	}
	return runCommand("netsh", "interface", "ipv4", "delete", "route", dest, fmt.Sprintf("interface=%s", iface), "store=active")
}

// SetDNS 设置接口 DNS 服务器列表。
func SetDNS(iface string, dns []net.IP) error {
	if strings.TrimSpace(iface) == "" {
		return fmt.Errorf("iface is required")
	}
	if len(dns) == 0 {
		return fmt.Errorf("dns list is empty")
	}

	primary := dns[0].String()
	if err := runCommand("netsh", "interface", "ipv4", "set", "dnsservers", fmt.Sprintf("name=%s", iface), "static", primary, "primary", "validate=no"); err != nil {
		return err
	}

	for i := 1; i < len(dns); i++ {
		idx := strconv.Itoa(i + 1)
		if err := runCommand("netsh", "interface", "ipv4", "add", "dnsservers", fmt.Sprintf("name=%s", iface), dns[i].String(), fmt.Sprintf("index=%s", idx), "validate=no"); err != nil {
			return err
		}
	}
	return nil
}
