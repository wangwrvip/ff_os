package ubuntu

import (
	"context"
	"os"
	"runtime"
	"testing"
)

// TestSystemInfoReadsFixtures 验证 /etc/os-release、/proc 与 DMI 序列号解析。
func TestSystemInfoReadsFixtures(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "etc/os-release", "NAME=\"Ubuntu\"\nVERSION_ID=\"24.04\"\n")
	writeFixture(t, root, "proc/sys/kernel/osrelease", "6.8.0-test\n")
	writeFixture(t, root, "proc/cpuinfo",
		"processor\t: 0\nmodel name\t: Test CPU v1\n\nprocessor\t: 1\nmodel name\t: Test CPU v1\n")
	writeFixture(t, root, "proc/meminfo", "MemTotal:       4096 kB\nMemFree:        100 kB\n")
	writeFixture(t, root, "proc/uptime", "123.45 200.00\n")
	writeFixture(t, root, "sys/class/dmi/id/product_serial", "SN-TEST\n")

	p := New(Options{FSRoot: root, Runner: &fakeRunner{}})
	info, err := p.SystemInfo(context.Background())
	if err != nil {
		t.Fatalf("SystemInfo: %v", err)
	}
	host, _ := os.Hostname()
	if info.Hostname != host {
		t.Errorf("Hostname = %q, want %q", info.Hostname, host)
	}
	if info.OSName != "Ubuntu" || info.OSVersion != "24.04" {
		t.Errorf("OS = %q/%q, want Ubuntu/24.04", info.OSName, info.OSVersion)
	}
	if info.Kernel != "6.8.0-test" {
		t.Errorf("Kernel = %q", info.Kernel)
	}
	if info.Arch != runtime.GOARCH {
		t.Errorf("Arch = %q, want %q", info.Arch, runtime.GOARCH)
	}
	if info.CPUModel != "Test CPU v1" {
		t.Errorf("CPUModel = %q", info.CPUModel)
	}
	if info.CPUCores != 2 {
		t.Errorf("CPUCores = %d, want 2", info.CPUCores)
	}
	if info.MemTotal != 4096*1024 {
		t.Errorf("MemTotal = %d, want %d", info.MemTotal, 4096*1024)
	}
	if info.UptimeSec != 123 {
		t.Errorf("UptimeSec = %d, want 123", info.UptimeSec)
	}
	if info.Serial != "SN-TEST" {
		t.Errorf("Serial = %q, want SN-TEST", info.Serial)
	}
}

// TestSystemInfoARMFallback 验证 ARM 设备无 model name/DMI 时回退 Hardware 与设备树 model。
func TestSystemInfoARMFallback(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "proc/cpuinfo", "processor\t: 0\nHardware\t: BCM2711\n")
	writeFixture(t, root, "proc/device-tree/model", "Raspberry Pi 4\x00")

	p := New(Options{FSRoot: root, Runner: &fakeRunner{}})
	info, err := p.SystemInfo(context.Background())
	if err != nil {
		t.Fatalf("SystemInfo: %v", err)
	}
	if info.CPUModel != "BCM2711" {
		t.Errorf("CPUModel = %q, want BCM2711", info.CPUModel)
	}
	if info.Serial != "Raspberry Pi 4" {
		t.Errorf("Serial = %q, want Raspberry Pi 4", info.Serial)
	}
	if info.CPUCores != 1 {
		t.Errorf("CPUCores = %d, want 1", info.CPUCores)
	}
}
