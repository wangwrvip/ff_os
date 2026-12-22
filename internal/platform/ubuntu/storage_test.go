package ubuntu

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestStorageDevicesParsesLSBLK 验证 lsblk JSON 解析、子树展平与使用率范围。
func TestStorageDevicesParsesLSBLK(t *testing.T) {
	root := t.TempDir()
	mountDir := filepath.Join(root, "mnt", "data")
	if err := os.MkdirAll(mountDir, 0o755); err != nil {
		t.Fatal(err)
	}
	lsblkJSON := fmt.Sprintf(`{"blockdevices":[
	  {"name":"sda","kname":"sda","path":"/dev/sda","type":"disk","size":1000000,"fstype":null,"mountpoint":null,"model":"Test Disk","serial":"DISK1","children":[
	    {"name":"sda1","kname":"sda1","path":"/dev/sda1","type":"part","size":500000,"fstype":"ext4","mountpoint":%q,"model":null,"serial":null},
	    {"name":"sda2","type":"part","size":500000,"fstype":"swap","mountpoint":"[SWAP]","model":null,"serial":null}
	  ]},
	  {"name":"vg0-root","path":"/dev/mapper/vg0-root","type":"lvm","size":200000,"fstype":"xfs","mountpoint":null,"model":null,"serial":null}
	]}`, mountDir)

	runner := &fakeRunner{respond: func(name string, args []string) ([]byte, error) {
		if name != "lsblk" {
			return nil, fmt.Errorf("unexpected command %s", name)
		}
		return []byte(lsblkJSON), nil
	}}
	p := New(Options{Runner: runner})
	devices, err := p.StorageDevices(context.Background())
	if err != nil {
		t.Fatalf("StorageDevices: %v", err)
	}
	if len(runner.calls) != 1 || runner.calls[0].name != "lsblk" {
		t.Fatalf("calls = %+v", runner.calls)
	}
	wantArgs := []string{"--json", "-b", "-o", "NAME,KNAME,PATH,TYPE,SIZE,FSTYPE,MOUNTPOINT,MODEL,SERIAL,LABEL,UUID"}
	if strings.Join(runner.calls[0].args, " ") != strings.Join(wantArgs, " ") {
		t.Errorf("lsblk args = %v, want %v", runner.calls[0].args, wantArgs)
	}
	if len(devices) != 4 {
		t.Fatalf("len(devices) = %d, want 4: %+v", len(devices), devices)
	}
	byName := map[string]int{}
	for i, d := range devices {
		byName[d.Name] = i
	}
	sda := devices[byName["sda"]]
	if sda.Type != "disk" || sda.Size != 1000000 || sda.Model != "Test Disk" || sda.Serial != "DISK1" {
		t.Errorf("sda = %+v", sda)
	}
	sda1 := devices[byName["sda1"]]
	if sda1.KName != "sda1" || sda1.Path != "/dev/sda1" || sda1.FSType != "ext4" || sda1.Mountpoint != mountDir {
		t.Errorf("sda1 = %+v", sda1)
	}
	if sda1.UsagePercent < 0 || sda1.UsagePercent > 100 {
		t.Errorf("sda1 UsagePercent = %d, want 0..100", sda1.UsagePercent)
	}
	sda2 := devices[byName["sda2"]]
	if sda2.KName != "sda2" || sda2.Path != "/dev/sda2" {
		t.Errorf("sda2 fallback KName/Path = %+v", sda2)
	}
	lvm := devices[byName["vg0-root"]]
	if lvm.Type != "lvm" || lvm.FSType != "xfs" {
		t.Errorf("lvm = %+v", lvm)
	}
}

// TestStorageDevicesReturnsError 验证 lsblk 命令失败时向上返回错误。
func TestStorageDevicesReturnsError(t *testing.T) {
	runner := &fakeRunner{respond: func(string, []string) ([]byte, error) {
		return nil, errors.New("lsblk failed: secret detail")
	}}
	p := New(Options{Runner: runner})
	if _, err := p.StorageDevices(context.Background()); err == nil {
		t.Fatal("expected error")
	}
}
