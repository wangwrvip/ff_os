package ubuntu

import (
	"context"
	"os"
	"path/filepath"
	"sort"

	"osdir/internal/platform"
)

// Peripherals 从 sysfs 读取 USB 设备（含 idVendor/idProduct 的条目）与串口设备
// （/sys/class/tty 下存在 device 子目录的条目）。无对应目录时返回空切片且无错误。
func (p *Provider) Peripherals(ctx context.Context) (platform.Peripherals, error) {
	_ = ctx
	out := platform.Peripherals{
		USB:    make([]platform.USBDevice, 0),
		Serial: make([]platform.SerialDevice, 0),
	}

	usbDirs, _ := filepath.Glob(p.hostPath("/sys/bus/usb/devices/*"))
	for _, dir := range usbDirs {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		vendor := readTrimmed(filepath.Join(dir, "idVendor"))
		productID := readTrimmed(filepath.Join(dir, "idProduct"))
		// 只有同时具备 idVendor/idProduct 的目录才是 USB 设备（过滤根 hub 与接口目录）。
		if vendor == "" || productID == "" {
			continue
		}
		out.USB = append(out.USB, platform.USBDevice{
			Bus:          readTrimmed(filepath.Join(dir, "busnum")),
			Address:      readTrimmed(filepath.Join(dir, "devnum")),
			VendorID:     vendor,
			ProductID:    productID,
			Product:      readTrimmed(filepath.Join(dir, "product")),
			Manufacturer: readTrimmed(filepath.Join(dir, "manufacturer")),
		})
	}
	sort.Slice(out.USB, func(i, j int) bool {
		if out.USB[i].Bus != out.USB[j].Bus {
			return out.USB[i].Bus < out.USB[j].Bus
		}
		return out.USB[i].Address < out.USB[j].Address
	})

	ttyDirs, _ := filepath.Glob(p.hostPath("/sys/class/tty/*"))
	for _, dir := range ttyDirs {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		devPath := filepath.Join(dir, "device")
		devInfo, err := os.Stat(devPath)
		if err != nil || !devInfo.IsDir() {
			continue
		}
		name := filepath.Base(dir)
		out.Serial = append(out.Serial, platform.SerialDevice{Name: name, Path: "/dev/" + name})
	}
	sort.Slice(out.Serial, func(i, j int) bool { return out.Serial[i].Name < out.Serial[j].Name })
	return out, nil
}
