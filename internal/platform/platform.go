// Package platform 定义设备管理所需的平台适配层抽象与数据模型。
// 业务与 HTTP 层只依赖本包的 Provider 接口，Ubuntu 具体实现位于 platform/ubuntu。
package platform

import (
	"context"
	"errors"
)

// ErrInvalid 标记参数或操作目标不合法（例如设备路径非法、挂载点越界）。
// HTTP 层将其映射为 400；其他错误一律视为内部错误并返回 500。
var ErrInvalid = errors.New("invalid device operation")

// Provider 是平台设备管理能力接口，实现可替换（Ubuntu 实现在 platform/ubuntu）。
type Provider interface {
	// SystemInfo 返回主机基础信息（系统版本、内核、CPU、内存、运行时长、序列号）。
	SystemInfo(ctx context.Context) (SystemInfo, error)
	// StorageDevices 返回块设备列表（含使用率，无法获取时为 0）。
	StorageDevices(ctx context.Context) ([]StorageDevice, error)
	// Mount 把块设备挂载到指定挂载点。
	Mount(ctx context.Context, device, mountpoint string) error
	// Unmount 卸载指定挂载点。
	Unmount(ctx context.Context, mountpoint string) error
	// NetworkInfo 返回网卡地址、网关与 DNS 配置。
	NetworkInfo(ctx context.Context) (NetworkInfo, error)
	// ConfigureNetwork 修改指定网卡的 IPv4 配置（DHCP 或静态）。
	ConfigureNetwork(ctx context.Context, iface string, cfg NetworkConfig) error
	// Sensors 返回温度、风扇、电压等传感器读数。
	Sensors(ctx context.Context) ([]SensorReading, error)
	// Peripherals 返回 USB 与串口外设列表。
	Peripherals(ctx context.Context) (Peripherals, error)
}

// SystemInfo 描述主机基础信息；MemTotal 单位为字节，UptimeSec 单位为秒。
type SystemInfo struct {
	Hostname  string `json:"hostname"`
	OSName    string `json:"osName"`
	OSVersion string `json:"osVersion"`
	Kernel    string `json:"kernel"`
	Arch      string `json:"arch"`
	CPUModel  string `json:"cpuModel"`
	Serial    string `json:"serial"`
	CPUCores  int    `json:"cpuCores"`
	MemTotal  uint64 `json:"memTotal"`
	UptimeSec uint64 `json:"uptimeSec"`
}

// StorageDevice 描述一个块设备；Size 单位为字节，UsagePercent 范围 0-100。
type StorageDevice struct {
	Name         string `json:"name"`
	KName        string `json:"kname"`
	Path         string `json:"path"`
	Type         string `json:"type"`
	FSType       string `json:"fstype"`
	Mountpoint   string `json:"mountpoint"`
	Model        string `json:"model"`
	Serial       string `json:"serial"`
	Size         uint64 `json:"size"`
	UsagePercent int    `json:"usagePercent"`
}

// NetworkInterface 描述一张网卡及其地址。
type NetworkInterface struct {
	Name string   `json:"name"`
	MAC  string   `json:"mac"`
	Up   bool     `json:"up"`
	IPv4 []string `json:"ipv4"`
	IPv6 []string `json:"ipv6"`
}

// NetworkInfo 描述系统网络配置（网关为默认路由网关，DNS 来自 resolv.conf）。
type NetworkInfo struct {
	Interfaces []NetworkInterface `json:"interfaces"`
	Gateway    string             `json:"gateway"`
	DNS        []string           `json:"dns"`
}

// NetworkConfig 是网络变更配置；Mode 取 "dhcp" 或 "static"。
// static 模式下 Address（IPv4，可带 /prefix）、Gateway 与 DNS 生效。
type NetworkConfig struct {
	Mode    string   `json:"mode"`
	Address string   `json:"address,omitempty"`
	Gateway string   `json:"gateway,omitempty"`
	DNS     []string `json:"dns,omitempty"`
}

// SensorReading 是一条传感器读数；Kind 取 temperature/fan/voltage，Unit 取 celsius/rpm/volt。
type SensorReading struct {
	Name  string  `json:"name"`
	Kind  string  `json:"kind"`
	Unit  string  `json:"unit"`
	Value float64 `json:"value"`
}

// USBDevice 描述一个 USB 设备。
type USBDevice struct {
	Bus          string `json:"bus"`
	Address      string `json:"address"`
	VendorID     string `json:"vendorId"`
	ProductID    string `json:"productId"`
	Product      string `json:"product"`
	Manufacturer string `json:"manufacturer"`
}

// SerialDevice 描述一个串口设备。
type SerialDevice struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// Peripherals 汇总外设列表（无外设时实现应返回空切片而非 nil）。
type Peripherals struct {
	USB    []USBDevice    `json:"usb"`
	Serial []SerialDevice `json:"serial"`
}
