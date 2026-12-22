package ubuntu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"osdir/internal/platform"
)

// ifacePattern 限制网络接口名长度与字符集，避免命令注入与 netplan 文件名穿越。
var ifacePattern = regexp.MustCompile(`^[a-zA-Z0-9_.:-]{1,15}$`)

// ipAddrEntry 对应 ip -j addr 返回的网卡条目。
type ipAddrEntry struct {
	IfName    string       `json:"ifname"`
	Address   string       `json:"address"`
	OperState string       `json:"operstate"`
	Flags     []string     `json:"flags"`
	AddrInfo  []ipAddrInfo `json:"addr_info"`
}

// ipAddrInfo 对应网卡上的单个地址（inet=IPv4，inet6=IPv6）。
type ipAddrInfo struct {
	Family string `json:"family"`
	Local  string `json:"local"`
}

// ipRouteEntry 对应 ip -j route 返回的路由条目。
type ipRouteEntry struct {
	Dst     string `json:"dst"`
	Gateway string `json:"gateway"`
}

// NetworkInfo 通过 ip -j addr / ip -j route 与 /etc/resolv.conf 获取网络信息。
func (p *Provider) NetworkInfo(ctx context.Context) (platform.NetworkInfo, error) {
	addrOut, err := p.runner.Run(ctx, "ip", "-j", "addr")
	if err != nil {
		return platform.NetworkInfo{}, fmt.Errorf("ip addr: %w", err)
	}
	routeOut, err := p.runner.Run(ctx, "ip", "-j", "route")
	if err != nil {
		return platform.NetworkInfo{}, fmt.Errorf("ip route: %w", err)
	}
	var addrs []ipAddrEntry
	if err := json.Unmarshal(addrOut, &addrs); err != nil {
		return platform.NetworkInfo{}, fmt.Errorf("parse ip addr json: %w", err)
	}
	var routes []ipRouteEntry
	if err := json.Unmarshal(routeOut, &routes); err != nil {
		return platform.NetworkInfo{}, fmt.Errorf("parse ip route json: %w", err)
	}
	info := platform.NetworkInfo{
		Interfaces: make([]platform.NetworkInterface, 0, len(addrs)),
		DNS:        make([]string, 0),
	}
	for _, entry := range addrs {
		iface := platform.NetworkInterface{
			Name: entry.IfName,
			MAC:  entry.Address,
			Up:   entry.OperState == "UP",
			IPv4: make([]string, 0),
			IPv6: make([]string, 0),
		}
		if !iface.Up {
			for _, flag := range entry.Flags {
				if flag == "UP" {
					iface.Up = true
					break
				}
			}
		}
		for _, ai := range entry.AddrInfo {
			switch ai.Family {
			case "inet":
				iface.IPv4 = append(iface.IPv4, ai.Local)
			case "inet6":
				iface.IPv6 = append(iface.IPv6, ai.Local)
			}
		}
		info.Interfaces = append(info.Interfaces, iface)
	}
	// 优先采用 default 路由的网关；若没有标记 default，则取首个带 gateway 的路由。
	for _, route := range routes {
		if route.Gateway == "" {
			continue
		}
		if info.Gateway == "" {
			info.Gateway = route.Gateway
		}
		if route.Dst == "default" {
			info.Gateway = route.Gateway
			break
		}
	}
	info.DNS = readResolvConf(p.hostPath("/etc/resolv.conf"))
	return info, nil
}

// readResolvConf 读取 nameserver 列表；文件不存在或读取失败返回空非 nil 切片。
func readResolvConf(path string) []string {
	dns := make([]string, 0)
	data, err := os.ReadFile(path)
	if err != nil {
		return dns
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "nameserver" {
			dns = append(dns, fields[1])
		}
	}
	return dns
}

// ConfigureNetwork 校验接口名与配置，存在 nmcli 时调用 nmcli，否则写 netplan 并 apply。
func (p *Provider) ConfigureNetwork(ctx context.Context, iface string, cfg platform.NetworkConfig) error {
	if !ifacePattern.MatchString(iface) || iface == "." || iface == ".." {
		return fmt.Errorf("%w: invalid interface name", platform.ErrInvalid)
	}
	addrCIDR := ""
	switch cfg.Mode {
	case "dhcp":
		// DHCP 忽略 address/gateway/dns。
	case "static":
		if cfg.Address == "" {
			return fmt.Errorf("%w: static mode requires address", platform.ErrInvalid)
		}
		normalized, err := normalizeIPv4CIDR(cfg.Address)
		if err != nil {
			return fmt.Errorf("%w: %v", platform.ErrInvalid, err)
		}
		addrCIDR = normalized
		if cfg.Gateway != "" && !isIPv4(cfg.Gateway) {
			return fmt.Errorf("%w: invalid gateway", platform.ErrInvalid)
		}
		for _, dns := range cfg.DNS {
			if net.ParseIP(strings.TrimSpace(dns)) == nil {
				return fmt.Errorf("%w: invalid dns %q", platform.ErrInvalid, dns)
			}
		}
	default:
		return fmt.Errorf("%w: invalid network mode", platform.ErrInvalid)
	}
	if _, err := p.lookPath("nmcli"); err == nil {
		return p.configureWithNMCLI(ctx, iface, cfg, addrCIDR)
	}
	return p.configureWithNetplan(ctx, iface, cfg, addrCIDR)
}

// normalizeIPv4CIDR 校验 IPv4 地址；未带前缀时按 /24 规范化（与常见 LAN 配置一致）。
func normalizeIPv4CIDR(address string) (string, error) {
	address = strings.TrimSpace(address)
	if strings.Contains(address, "/") {
		ip, _, err := net.ParseCIDR(address)
		if err != nil || ip.To4() == nil {
			return "", errors.New("invalid IPv4 address")
		}
		return address, nil
	}
	ip := net.ParseIP(address)
	if ip == nil || ip.To4() == nil {
		return "", errors.New("invalid IPv4 address")
	}
	return address + "/24", nil
}

// isIPv4 判断字符串是否为合法点分十进制 IPv4。
func isIPv4(s string) bool {
	ip := net.ParseIP(strings.TrimSpace(s))
	return ip != nil && ip.To4() != nil
}

// configureWithNMCLI 通过 nmcli 修改连接并重新激活（连接名假定与接口名一致）。
func (p *Provider) configureWithNMCLI(ctx context.Context, iface string, cfg platform.NetworkConfig, addrCIDR string) error {
	args := []string{"connection", "modify", iface}
	if cfg.Mode == "dhcp" {
		args = append(args, "ipv4.method", "auto")
	} else {
		args = append(args, "ipv4.method", "manual", "ipv4.addresses", addrCIDR)
		if cfg.Gateway != "" {
			args = append(args, "ipv4.gateway", cfg.Gateway)
		}
		if len(cfg.DNS) > 0 {
			args = append(args, "ipv4.dns", strings.Join(cfg.DNS, ","))
		}
	}
	if _, err := p.runner.Run(ctx, "nmcli", args...); err != nil {
		return fmt.Errorf("nmcli modify: %w", err)
	}
	if _, err := p.runner.Run(ctx, "nmcli", "connection", "up", iface); err != nil {
		return fmt.Errorf("nmcli up: %w", err)
	}
	return nil
}

// configureWithNetplan 在无 nmcli 环境写入 0600 的 90-osdir-<iface>.yaml 并执行 netplan apply。
func (p *Provider) configureWithNetplan(ctx context.Context, iface string, cfg platform.NetworkConfig, addrCIDR string) error {
	var b strings.Builder
	b.WriteString("network:\n")
	b.WriteString("  version: 2\n")
	b.WriteString("  ethernets:\n")
	b.WriteString("    " + yamlKey(iface) + ":\n")
	if cfg.Mode == "dhcp" {
		b.WriteString("      dhcp4: true\n")
	} else {
		b.WriteString("      dhcp4: false\n")
		b.WriteString("      addresses:\n")
		b.WriteString("        - " + addrCIDR + "\n")
		if cfg.Gateway != "" {
			b.WriteString("      routes:\n")
			b.WriteString("        - to: default\n")
			b.WriteString("          via: " + cfg.Gateway + "\n")
		}
		if len(cfg.DNS) > 0 {
			b.WriteString("      nameservers:\n")
			b.WriteString("        addresses:\n")
			for _, dns := range cfg.DNS {
				b.WriteString("          - " + strings.TrimSpace(dns) + "\n")
			}
		}
	}
	dir := p.hostPath("/etc/netplan")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create netplan dir: %w", err)
	}
	path := filepath.Join(dir, "90-osdir-"+iface+".yaml")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		return fmt.Errorf("write netplan config: %w", err)
	}
	// 文件已存在时 WriteFile 不会收紧权限，显式 chmod 保证始终为 0600。
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("chmod netplan config: %w", err)
	}
	if _, err := p.runner.Run(ctx, "netplan", "apply"); err != nil {
		return fmt.Errorf("netplan apply: %w", err)
	}
	return nil
}

// yamlKey 在接口名仅含安全字符时原样输出，否则加双引号作为 YAML 键。
func yamlKey(s string) string {
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			continue
		}
		return strconv.Quote(s)
	}
	return s
}
