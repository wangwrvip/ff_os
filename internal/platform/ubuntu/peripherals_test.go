package ubuntu

import (
	"context"
	"testing"
)

// TestPeripheralsReadsSysfs 验证 USB 设备与串口设备解析。
func TestPeripheralsReadsSysfs(t *testing.T) {
	root := t.TempDir()
	base := "sys/bus/usb/devices/1-1"
	writeFixture(t, root, base+"/idVendor", "1d6b\n")
	writeFixture(t, root, base+"/idProduct", "0002\n")
	writeFixture(t, root, base+"/product", "Test Hub\n")
	writeFixture(t, root, base+"/manufacturer", "Test Inc\n")
	writeFixture(t, root, base+"/busnum", "1\n")
	writeFixture(t, root, base+"/devnum", "2\n")
	// 根 hub 条目缺少 idVendor/idProduct，应被忽略。
	writeFixture(t, root, "sys/bus/usb/devices/usb1/product", "Root Hub\n")

	// ttyUSB0 带 device 子目录，视为串口；ttyS0 无 device 被忽略。
	writeFixture(t, root, "sys/class/tty/ttyUSB0/device/uevent", "")
	writeFixture(t, root, "sys/class/tty/ttyS0/other", "")
	writeFixture(t, root, "sys/class/tty/console/not-a-dir", "")

	p := New(Options{FSRoot: root, Runner: &fakeRunner{}})
	periph, err := p.Peripherals(context.Background())
	if err != nil {
		t.Fatalf("Peripherals: %v", err)
	}
	if len(periph.USB) != 1 {
		t.Fatalf("USB = %+v, want 1", periph.USB)
	}
	usb := periph.USB[0]
	if usb.Bus != "1" || usb.Address != "2" || usb.VendorID != "1d6b" || usb.ProductID != "0002" ||
		usb.Product != "Test Hub" || usb.Manufacturer != "Test Inc" {
		t.Errorf("USB = %+v", usb)
	}
	if len(periph.Serial) != 1 {
		t.Fatalf("Serial = %+v, want 1", periph.Serial)
	}
	if periph.Serial[0].Name != "ttyUSB0" || periph.Serial[0].Path != "/dev/ttyUSB0" {
		t.Errorf("Serial = %+v", periph.Serial[0])
	}
}

// TestPeripheralsEmpty 验证无外设目录时返回空切片且无错误。
func TestPeripheralsEmpty(t *testing.T) {
	p := New(Options{FSRoot: t.TempDir(), Runner: &fakeRunner{}})
	periph, err := p.Peripherals(context.Background())
	if err != nil {
		t.Fatalf("Peripherals: %v", err)
	}
	if periph.USB == nil || periph.Serial == nil || len(periph.USB) != 0 || len(periph.Serial) != 0 {
		t.Errorf("peripherals = %#v, want empty non-nil slices", periph)
	}
}
