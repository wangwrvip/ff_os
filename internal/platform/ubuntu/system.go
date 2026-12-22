package ubuntu

import (
	"bufio"
	"context"
	"os"
	"runtime"
	"strconv"
	"strings"

	"osdir/internal/platform"
)

// SystemInfo 读取系统基础信息：/etc/os-release、内核版本、/proc/cpuinfo、
// /proc/meminfo、/proc/uptime 与设备序列号（DMI 不可读时回退设备树 model）。
func (p *Provider) SystemInfo(ctx context.Context) (platform.SystemInfo, error) {
	_ = ctx
	info := platform.SystemInfo{Arch: runtime.GOARCH, OSName: "Linux"}
	if host, err := os.Hostname(); err == nil {
		info.Hostname = host
	}
	parseOSRelease(p.hostPath("/etc/os-release"), &info)
	info.Kernel = readTrimmed(p.hostPath("/proc/sys/kernel/osrelease"))
	parseCPUInfo(p.hostPath("/proc/cpuinfo"), &info)
	parseMeminfo(p.hostPath("/proc/meminfo"), &info)
	parseUptime(p.hostPath("/proc/uptime"), &info)

	// 序列号优先读 DMI；ARM 单板机通常没有 DMI，回退到设备树 model。
	info.Serial = readTrimmed(p.hostPath("/sys/class/dmi/id/product_serial"))
	if info.Serial == "" {
		if data, err := os.ReadFile(p.hostPath("/proc/device-tree/model")); err == nil {
			info.Serial = strings.Trim(string(data), "\x00 \t\r\n")
		}
	}
	return info, nil
}

// parseOSRelease 解析 os-release 的 NAME 与 VERSION_ID（缺失时退回 VERSION）。
func parseOSRelease(path string, info *platform.SystemInfo) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	var version string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		switch strings.TrimSpace(key) {
		case "NAME":
			if value != "" {
				info.OSName = value
			}
		case "VERSION_ID":
			info.OSVersion = value
		case "VERSION":
			version = value
		}
	}
	if info.OSVersion == "" {
		info.OSVersion = version
	}
}

// parseCPUInfo 解析 CPU 型号（ARM 回退 Hardware）与逻辑核数。
func parseCPUInfo(path string, info *platform.SystemInfo) {
	f, err := os.Open(path)
	if err != nil {
		if info.CPUCores == 0 {
			info.CPUCores = runtime.NumCPU()
		}
		return
	}
	defer f.Close()
	model, hardware := "", ""
	cores := 0
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		switch key {
		case "processor":
			cores++
		case "model name":
			if model == "" {
				model = value
			}
		case "Hardware":
			if hardware == "" {
				hardware = value
			}
		}
	}
	if model == "" {
		model = hardware
	}
	info.CPUModel = model
	if cores > 0 {
		info.CPUCores = cores
	} else {
		info.CPUCores = runtime.NumCPU()
	}
}

// parseMeminfo 从 /proc/meminfo 读取 MemTotal 并换算为字节（支持 kB 单位）。
func parseMeminfo(path string, info *platform.SystemInfo) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 || fields[0] != "MemTotal:" {
			continue
		}
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			return
		}
		if len(fields) >= 3 && strings.EqualFold(fields[2], "kB") {
			value *= 1024
		}
		info.MemTotal = value
		return
	}
}

// parseUptime 读取 /proc/uptime 第一个字段（秒，浮点）并截断为整数秒。
func parseUptime(path string, info *platform.SystemInfo) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return
	}
	seconds, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || seconds < 0 {
		return
	}
	info.UptimeSec = uint64(seconds)
}
