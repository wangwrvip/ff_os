package ubuntu

import (
	"context"
	"math"
	"testing"
)

// TestSensorsReadsThermalAndHwmon 验证 thermal_zone 与 hwmon 的温度/风扇/电压换算。
func TestSensorsReadsThermalAndHwmon(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "sys/class/thermal/thermal_zone0/type", "x86_pkg_temp\n")
	writeFixture(t, root, "sys/class/thermal/thermal_zone0/temp", "45000\n")
	writeFixture(t, root, "sys/class/hwmon/hwmon0/name", "coretemp\n")
	writeFixture(t, root, "sys/class/hwmon/hwmon0/temp1_input", "52000\n")
	writeFixture(t, root, "sys/class/hwmon/hwmon0/temp1_label", "Package id 0\n")
	writeFixture(t, root, "sys/class/hwmon/hwmon0/fan1_input", "1200\n")
	writeFixture(t, root, "sys/class/hwmon/hwmon0/in0_input", "1200\n")

	p := New(Options{FSRoot: root, Runner: &fakeRunner{}})
	readings, err := p.Sensors(context.Background())
	if err != nil {
		t.Fatalf("Sensors: %v", err)
	}
	// 4 条：thermal、hwmon 温度、风扇、电压。
	if len(readings) != 4 {
		t.Fatalf("len(readings) = %d, want 4: %+v", len(readings), readings)
	}
	found := map[string]bool{}
	for _, r := range readings {
		switch r.Kind {
		case "temperature":
			if r.Unit != "celsius" {
				t.Errorf("temp unit = %q", r.Unit)
			}
			if r.Name == "x86_pkg_temp" && math.Abs(r.Value-45) > 0.001 {
				t.Errorf("thermal value = %v, want 45", r.Value)
			}
			if r.Name == "coretemp Package id 0" && math.Abs(r.Value-52) > 0.001 {
				t.Errorf("hwmon temp value = %v, want 52", r.Value)
			}
			found[r.Name] = true
		case "fan":
			if r.Unit != "rpm" || r.Value != 1200 {
				t.Errorf("fan reading = %+v", r)
			}
			found[r.Kind] = true
		case "voltage":
			if r.Unit != "volt" || math.Abs(r.Value-1.2) > 0.001 {
				t.Errorf("voltage reading = %+v", r)
			}
			found[r.Kind] = true
		default:
			t.Errorf("unexpected reading %+v", r)
		}
	}
	if !found["x86_pkg_temp"] || !found["coretemp Package id 0"] || !found["fan"] || !found["voltage"] {
		t.Errorf("missing readings: got %+v found=%v", readings, found)
	}
}

// TestSensorsEmpty 验证无传感器目录时返回空切片且无错误。
func TestSensorsEmpty(t *testing.T) {
	p := New(Options{FSRoot: t.TempDir(), Runner: &fakeRunner{}})
	readings, err := p.Sensors(context.Background())
	if err != nil {
		t.Fatalf("Sensors: %v", err)
	}
	if readings == nil || len(readings) != 0 {
		t.Errorf("readings = %#v, want empty non-nil slice", readings)
	}
}
