package ubuntu

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"syscall"

	"osdir/internal/platform"
)

// lsblkOutput 是 lsblk --json 的顶层结构。
type lsblkOutput struct {
	Blockdevices []lsblkDevice `json:"blockdevices"`
}

// lsblkDevice 是 lsblk JSON 中单个块设备节点（Children 为分区的嵌套树）。
type lsblkDevice struct {
	Name       string        `json:"name"`
	KName      string        `json:"kname"`
	Path       string        `json:"path"`
	Type       string        `json:"type"`
	Size       uint64        `json:"size"`
	FSType     string        `json:"fstype"`
	Mountpoint string        `json:"mountpoint"`
	Model      string        `json:"model"`
	Serial     string        `json:"serial"`
	Children   []lsblkDevice `json:"children"`
}

// StorageDevices 调用 lsblk（禁止 shell）解析块设备树并展平为列表。
// 挂载点的使用率通过 statfs 计算（符号链接/特殊挂载点如 [SWAP] 读不到时为 0）。
func (p *Provider) StorageDevices(ctx context.Context) ([]platform.StorageDevice, error) {
	out, err := p.runner.Run(ctx, "lsblk", "--json", "-b", "-o",
		"NAME,KNAME,PATH,TYPE,SIZE,FSTYPE,MOUNTPOINT,MODEL,SERIAL,LABEL,UUID")
	if err != nil {
		return nil, fmt.Errorf("lsblk: %w", err)
	}
	var parsed lsblkOutput
	if err := json.Unmarshal(out, &parsed); err != nil {
		return nil, fmt.Errorf("parse lsblk json: %w", err)
	}
	devices := make([]platform.StorageDevice, 0)
	for _, dev := range parsed.Blockdevices {
		flattenLSBLK(dev, &devices)
	}
	return devices, nil
}

// flattenLSBLK 深度优先展平 lsblk 设备树并补齐缺失的 KName/Path 与使用率。
func flattenLSBLK(dev lsblkDevice, out *[]platform.StorageDevice) {
	kname := dev.KName
	if kname == "" {
		kname = dev.Name
	}
	path := dev.Path
	if path == "" && dev.Name != "" {
		path = "/dev/" + dev.Name
	}
	item := platform.StorageDevice{
		Name:       dev.Name,
		KName:      kname,
		Path:       path,
		Type:       dev.Type,
		FSType:     dev.FSType,
		Mountpoint: dev.Mountpoint,
		Model:      strings.TrimSpace(dev.Model),
		Serial:     strings.TrimSpace(dev.Serial),
		Size:       dev.Size,
	}
	// 仅对真实绝对路径挂载点统计使用率；"[SWAP]" 等伪挂载点保持 0。
	if strings.HasPrefix(dev.Mountpoint, "/") {
		item.UsagePercent = usagePercent(dev.Mountpoint)
	}
	*out = append(*out, item)
	for _, child := range dev.Children {
		flattenLSBLK(child, out)
	}
}

// usagePercent 使用 statfs 计算挂载点已用比例（0-100 的整数），失败时返回 0。
func usagePercent(mountpoint string) int {
	var st syscall.Statfs_t
	if err := syscall.Statfs(mountpoint, &st); err != nil || st.Blocks == 0 {
		return 0
	}
	used := st.Blocks - st.Bfree
	pct := int(used * 100 / st.Blocks)
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}
