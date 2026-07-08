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
	prefix, err := maskToPrefix(mask)
	if err != nil {
		return err
	}
	return runCommand("powershell.exe", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command",
		`$ErrorActionPreference='Stop';`+
			`$iface=`+psQuote(iface)+`;`+
			`$ip=`+psQuote(ip)+`;`+
			`$prefix=`+strconv.Itoa(prefix)+`;`+
			`$existing=Get-NetIPAddress -InterfaceAlias $iface -AddressFamily IPv4 -ErrorAction SilentlyContinue;`+
			`$same=$existing | Where-Object { $_.IPAddress -eq $ip -and $_.PrefixLength -eq $prefix };`+
			`if (-not $same) {`+
			`$existing | Remove-NetIPAddress -Confirm:$false -ErrorAction SilentlyContinue;`+
			`New-NetIPAddress -InterfaceAlias $iface -IPAddress $ip -PrefixLength $prefix -AddressFamily IPv4 -PolicyStore ActiveStore | Out-Null`+
			`}`)
}

// SetMTU 设置接口 MTU。
func SetMTU(iface string, mtu int) error {
	if strings.TrimSpace(iface) == "" {
		return fmt.Errorf("iface is required")
	}
	if mtu <= 0 {
		return fmt.Errorf("invalid mtu: %d", mtu)
	}
	return runCommand("netsh", "interface", "ipv4", "set", "subinterface", netshQuote(iface), fmt.Sprintf("mtu=%d", mtu), "store=active")
}

// AddRoute 添加路由。
func AddRoute(dest, iface string, metric int) error {
	if strings.TrimSpace(dest) == "" || strings.TrimSpace(iface) == "" {
		return fmt.Errorf("dest/iface are required")
	}
	if metric < 0 {
		return fmt.Errorf("invalid metric: %d", metric)
	}
	return runCommand("netsh", "interface", "ipv4", "add", "route", dest, netshKV("interface", iface), fmt.Sprintf("metric=%d", metric), "store=active")
}

// DeleteRoute 删除路由。
func DeleteRoute(dest, iface string) error {
	if strings.TrimSpace(dest) == "" || strings.TrimSpace(iface) == "" {
		return fmt.Errorf("dest/iface are required")
	}
	return runCommand("netsh", "interface", "ipv4", "delete", "route", dest, netshKV("interface", iface), "store=active")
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
	if err := runCommand("netsh", "interface", "ipv4", "set", "dnsservers", netshKV("name", iface), "static", primary, "primary", "validate=no"); err != nil {
		return err
	}

	for i := 1; i < len(dns); i++ {
		idx := strconv.Itoa(i + 1)
		if err := runCommand("netsh", "interface", "ipv4", "add", "dnsservers", netshKV("name", iface), dns[i].String(), fmt.Sprintf("index=%s", idx), "validate=no"); err != nil {
			return err
		}
	}
	return nil
}

func netshKV(key, value string) string {
	return key + "=" + netshQuote(value)
}

func netshQuote(value string) string {
	return `"` + strings.ReplaceAll(value, `"`, `\"`) + `"`
}

func psQuote(value string) string {
	return `'` + strings.ReplaceAll(value, `'`, `''`) + `'`
}

func maskToPrefix(mask string) (int, error) {
	ip := net.ParseIP(mask)
	if ip == nil {
		return 0, fmt.Errorf("invalid ipv4 mask: %s", mask)
	}
	v4 := ip.To4()
	if v4 == nil {
		return 0, fmt.Errorf("invalid ipv4 mask: %s", mask)
	}
	ones, bits := net.IPMask(v4).Size()
	if bits != 32 || ones < 0 {
		return 0, fmt.Errorf("invalid ipv4 mask: %s", mask)
	}
	return ones, nil
}
