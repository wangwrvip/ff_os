package ubuntu

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"osdir/internal/platform"
)

// TestNetworkInfoParsesIPJSON 验证 ip -j addr / route / resolv.conf 解析。
func TestNetworkInfoParsesIPJSON(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "etc/resolv.conf", "nameserver 127.0.0.53\nnameserver 8.8.8.8\n# comment\n")
	addrJSON := `[
	  {"ifname":"eth0","address":"aa:bb:cc:dd:ee:ff","operstate":"UP","addr_info":[
	    {"family":"inet","local":"203.0.113.50","prefixlen":24},
	    {"family":"inet6","local":"fe80::1","prefixlen":64}
	  ]},
	  {"ifname":"eth1","address":"11:22:33:44:55:66","operstate":"DOWN","addr_info":[]}
	]`
	routeJSON := `[
	  {"dst":"192.168.0.0/24","dev":"eth0"},
	  {"dst":"default","gateway":"203.0.113.1","dev":"eth0"}
	]`
	runner := &fakeRunner{respond: func(name string, args []string) ([]byte, error) {
		if name != "ip" || len(args) != 2 || args[0] != "-j" {
			return nil, nil
		}
		switch args[1] {
		case "addr":
			return []byte(addrJSON), nil
		case "route":
			return []byte(routeJSON), nil
		}
		return nil, nil
	}}
	p := New(Options{FSRoot: root, Runner: runner})
	info, err := p.NetworkInfo(context.Background())
	if err != nil {
		t.Fatalf("NetworkInfo: %v", err)
	}
	if len(runner.calls) != 2 {
		t.Fatalf("calls = %+v", runner.calls)
	}
	if len(info.Interfaces) != 2 {
		t.Fatalf("interfaces = %+v", info.Interfaces)
	}
	eth0 := info.Interfaces[0]
	if eth0.Name != "eth0" || eth0.MAC != "aa:bb:cc:dd:ee:ff" || !eth0.Up {
		t.Errorf("eth0 = %+v", eth0)
	}
	if strings.Join(eth0.IPv4, ",") != "203.0.113.50" {
		t.Errorf("eth0 IPv4 = %v", eth0.IPv4)
	}
	if strings.Join(eth0.IPv6, ",") != "fe80::1" {
		t.Errorf("eth0 IPv6 = %v", eth0.IPv6)
	}
	eth1 := info.Interfaces[1]
	if eth1.Up || eth1.IPv4 == nil || eth1.IPv6 == nil || len(eth1.IPv4) != 0 {
		t.Errorf("eth1 = %+v", eth1)
	}
	if info.Gateway != "203.0.113.1" {
		t.Errorf("Gateway = %q", info.Gateway)
	}
	if strings.Join(info.DNS, ",") != "127.0.0.53,8.8.8.8" {
		t.Errorf("DNS = %v", info.DNS)
	}
}

// TestConfigureNetworkValidation 验证接口名、模式与静态 IPv4 校验。
func TestConfigureNetworkValidation(t *testing.T) {
	p := New(Options{Runner: &fakeRunner{}})
	ctx := context.Background()
	for _, iface := range []string{"", "eth 0", "eth0/../x", "..", ".", "abcdefghijklmnop"} {
		err := p.ConfigureNetwork(ctx, iface, platform.NetworkConfig{Mode: "dhcp"})
		if err == nil || !strings.Contains(err.Error(), "invalid") {
			t.Errorf("iface %q err = %v, want invalid", iface, err)
		}
	}
	for name, cfg := range map[string]platform.NetworkConfig{
		"bad mode":     {Mode: "pppoe"},
		"missing addr": {Mode: "static"},
		"bad ip":       {Mode: "static", Address: "not-an-ip"},
		"ipv6":         {Mode: "static", Address: "fe80::1/64"},
		"bad gateway":  {Mode: "static", Address: "203.0.113.50/24", Gateway: "999.1.1.1"},
		"bad dns":      {Mode: "static", Address: "203.0.113.50/24", DNS: []string{"not dns"}},
	} {
		err := p.ConfigureNetwork(ctx, "eth0", cfg)
		if err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

// TestConfigureNetworkWithNMCLI 验证存在 nmcli 时的 argv 与调用顺序。
func TestConfigureNetworkWithNMCLI(t *testing.T) {
	runner := &fakeRunner{}
	p := New(Options{Runner: runner})
	p.lookPath = func(name string) (string, error) {
		if name == "nmcli" {
			return "/usr/bin/nmcli", nil
		}
		return "", os.ErrNotExist
	}
	ctx := context.Background()
	err := p.ConfigureNetwork(ctx, "eth0", platform.NetworkConfig{
		Mode:    "static",
		Address: "203.0.113.50/24",
		Gateway: "203.0.113.1",
		DNS:     []string{"8.8.8.8", "1.1.1.1"},
	})
	if err != nil {
		t.Fatalf("ConfigureNetwork static: %v", err)
	}
	if len(runner.calls) != 2 {
		t.Fatalf("calls = %+v", runner.calls)
	}
	modify := runner.calls[0]
	wantModify := []string{
		"connection", "modify", "eth0",
		"ipv4.method", "manual",
		"ipv4.addresses", "203.0.113.50/24",
		"ipv4.gateway", "203.0.113.1",
		"ipv4.dns", "8.8.8.8,1.1.1.1",
	}
	if modify.name != "nmcli" || strings.Join(modify.args, " ") != strings.Join(wantModify, " ") {
		t.Errorf("modify call = %s %v, want %v", modify.name, modify.args, wantModify)
	}
	up := runner.calls[1]
	if up.name != "nmcli" || strings.Join(up.args, " ") != "connection up eth0" {
		t.Errorf("up call = %s %v", up.name, up.args)
	}

	runner.calls = nil
	if err := p.ConfigureNetwork(ctx, "eth0", platform.NetworkConfig{Mode: "dhcp"}); err != nil {
		t.Fatalf("ConfigureNetwork dhcp: %v", err)
	}
	if len(runner.calls) != 2 {
		t.Fatalf("dhcp calls = %+v", runner.calls)
	}
	wantDHCP := "connection modify eth0 ipv4.method auto"
	if strings.Join(runner.calls[0].args, " ") != wantDHCP {
		t.Errorf("dhcp modify args = %v, want %s", runner.calls[0].args, wantDHCP)
	}
}

// TestConfigureNetworkNetplanFallback 验证无 nmcli 时写 0600 netplan 文件并执行 netplan apply。
func TestConfigureNetworkNetplanFallback(t *testing.T) {
	root := t.TempDir()
	runner := &fakeRunner{}
	p := New(Options{FSRoot: root, Runner: runner})
	p.lookPath = func(name string) (string, error) {
		return "", os.ErrNotExist
	}
	ctx := context.Background()
	cfg := platform.NetworkConfig{
		Mode:    "static",
		Address: "203.0.113.50/24",
		Gateway: "203.0.113.1",
		DNS:     []string{"8.8.8.8", "1.1.1.1"},
	}
	if err := p.ConfigureNetwork(ctx, "eth0", cfg); err != nil {
		t.Fatalf("ConfigureNetwork: %v", err)
	}
	path := filepath.Join(root, "etc", "netplan", "90-osdir-eth0.yaml")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat netplan file: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("netplan file mode = %o, want 600", info.Mode().Perm())
	}
	data, _ := os.ReadFile(path)
	content := string(data)
	for _, want := range []string{"dhcp4: false", "203.0.113.50/24", "via: 203.0.113.1", "8.8.8.8", "1.1.1.1", "eth0:"} {
		if !strings.Contains(content, want) {
			t.Errorf("netplan content missing %q:\n%s", want, content)
		}
	}
	if len(runner.calls) != 1 || runner.calls[0].name != "netplan" || strings.Join(runner.calls[0].args, " ") != "apply" {
		t.Errorf("calls = %+v, want netplan apply", runner.calls)
	}

	// 解析生成的 YAML 至少保证语法合法（仅用 JSON 兼容子集无法解析，这里检查换行缩进结构）。
	if !strings.HasPrefix(content, "network:\n  version: 2\n") {
		t.Errorf("netplan header unexpected:\n%s", content)
	}

	// DHCP 文件内容应仅开启 dhcp4。
	if err := p.ConfigureNetwork(ctx, "eth1", platform.NetworkConfig{Mode: "dhcp"}); err != nil {
		t.Fatalf("ConfigureNetwork dhcp: %v", err)
	}
	dhcpData, err := os.ReadFile(filepath.Join(root, "etc", "netplan", "90-osdir-eth1.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(dhcpData), "dhcp4: true") {
		t.Errorf("dhcp netplan content = %s", dhcpData)
	}
}

// TestNetworkInfoEmptyResolvConf 验证无 DNS 配置时返回空切片而非 nil。
func TestNetworkInfoEmptyResolvConf(t *testing.T) {
	root := t.TempDir()
	runner := &fakeRunner{respond: func(name string, args []string) ([]byte, error) {
		if len(args) == 2 && args[1] == "addr" {
			return []byte(`[]`), nil
		}
		return []byte(`[]`), nil
	}}
	p := New(Options{FSRoot: root, Runner: runner})
	info, err := p.NetworkInfo(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if info.Interfaces == nil || info.DNS == nil {
		t.Errorf("slices should be non-nil: %+v", info)
	}
	if _, err := json.Marshal(info); err != nil {
		t.Fatal(err)
	}
	// 确认未读取本机 DNS：空文件应为空。
	if len(info.DNS) != 0 {
		t.Errorf("DNS = %v", info.DNS)
	}
}
