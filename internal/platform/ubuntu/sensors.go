package ubuntu

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"osdir/internal/platform"
)

// Sensors 读取 thermal_zone 与 hwmon 传感器：
// - thermal_zone 的 temp 为毫摄氏度，除以 1000 得到摄氏度；
// - hwmon 的 temp*_input ÷1000 得摄氏度，fan*_input 为 rpm，in*_input ÷1000 得伏特。
// 没有传感器或目录不存在时返回空切片且不报错。
func (p *Provider) Sensors(ctx context.Context) ([]platform.SensorReading, error) {
	_ = ctx
	readings := make([]platform.SensorReading, 0)

	thermalFiles, _ := filepath.Glob(p.hostPath("/sys/class/thermal/thermal_zone*/temp"))
	sort.Strings(thermalFiles)
	for _, tempFile := range thermalFiles {
		milli, ok := readIntFile(tempFile)
		if !ok {
			continue
		}
		dir := filepath.Dir(tempFile)
		name := readTrimmed(filepath.Join(dir, "type"))
		if name == "" {
			name = filepath.Base(dir)
		}
		readings = append(readings, platform.SensorReading{
			Name:  name,
			Kind:  "temperature",
			Unit:  "celsius",
			Value: float64(milli) / 1000,
		})
	}

	hwmons, _ := filepath.Glob(p.hostPath("/sys/class/hwmon/hwmon*"))
	sort.Strings(hwmons)
	patterns := []string{"temp*_input", "fan*_input", "in*_input"}
	for _, hwmonDir := range hwmons {
		info, err := os.Stat(hwmonDir)
		if err != nil || !info.IsDir() {
			continue
		}
		chipName := readTrimmed(filepath.Join(hwmonDir, "name"))
		if chipName == "" {
			chipName = filepath.Base(hwmonDir)
		}
		for _, pattern := range patterns {
			files, _ := filepath.Glob(filepath.Join(hwmonDir, pattern))
			sort.Strings(files)
			for _, file := range files {
				raw, ok := readIntFile(file)
				if !ok {
					continue
				}
				stem := strings.TrimSuffix(filepath.Base(file), "_input")
				label := readTrimmed(filepath.Join(hwmonDir, stem+"_label"))
				name := chipName + " " + stem
				if label != "" {
					name = chipName + " " + label
				}
				reading := platform.SensorReading{Name: name}
				switch {
				case strings.HasPrefix(stem, "temp"):
					reading.Kind = "temperature"
					reading.Unit = "celsius"
					reading.Value = float64(raw) / 1000
				case strings.HasPrefix(stem, "fan"):
					reading.Kind = "fan"
					reading.Unit = "rpm"
					reading.Value = float64(raw)
				case strings.HasPrefix(stem, "in"):
					reading.Kind = "voltage"
					reading.Unit = "volt"
					reading.Value = float64(raw) / 1000
				default:
					continue
				}
				readings = append(readings, reading)
			}
		}
	}
	// 按类型与名称排序，保证返回顺序稳定。
	sort.SliceStable(readings, func(i, j int) bool {
		if readings[i].Kind != readings[j].Kind {
			return readings[i].Kind < readings[j].Kind
		}
		return readings[i].Name < readings[j].Name
	})
	return readings, nil
}

// readIntFile 读取包含单个整数的 sysfs 文件；文件缺失或格式非法返回 false。
func readIntFile(path string) (int64, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	value, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return 0, false
	}
	return value, true
}
