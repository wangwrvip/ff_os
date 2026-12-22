package apps

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tarMember 描述构造测试 tar.gz 包所需的单个条目。
type tarMember struct {
	name     string
	typeflag byte
	mode     int64
	body     string
	linkname string
}

// buildPackage 构造内存中的 tar.gz 应用包。
func buildPackage(t *testing.T, members []tarMember) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, m := range members {
		typeflag := m.typeflag
		if typeflag == 0 {
			typeflag = tar.TypeReg
		}
		mode := m.mode
		if mode == 0 {
			if typeflag == tar.TypeDir {
				mode = 0o755
			} else {
				mode = 0o644
			}
		}
		hdr := &tar.Header{
			Name:     m.name,
			Mode:     mode,
			Typeflag: typeflag,
			Linkname: m.linkname,
		}
		if typeflag == tar.TypeReg {
			hdr.Size = int64(len(m.body))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write header %s: %v", m.name, err)
		}
		if typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(m.body)); err != nil {
				t.Fatalf("write body %s: %v", m.name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	return &buf
}

// staticManifestJSON 是测试用静态应用 manifest。
const staticManifestJSON = `{"schemaVersion":1,"id":"com.example.static-hello","name":"Static Hello","version":"1.0.0","icon":"icon.svg","entry":{"type":"iframe","path":"/"},"trust":"trusted"}`

// serviceManifestJSON 是测试用服务应用 manifest。
const serviceManifestJSON = `{"schemaVersion":1,"id":"com.example.service-demo","name":"Service Demo","version":"1.0.0","icon":"icon.svg","entry":{"type":"iframe","path":"/"},"service":{"command":["bin/app","--socket","${OSDIR_APP_SOCKET}"],"upstream":{"kind":"unix"}},"trust":"trusted"}`

// TestExtractPackageValid 验证合法静态包解压成功并返回 manifest。
func TestExtractPackageValid(t *testing.T) {
	pkg := buildPackage(t, []tarMember{
		{name: "manifest.json", body: staticManifestJSON},
		{name: "ui/", typeflag: tar.TypeDir},
		{name: "ui/index.html", body: "<h1>hello</h1>"},
	})
	dest := filepath.Join(t.TempDir(), "extract")
	manifest, err := ExtractPackage(pkg, 1<<20, dest)
	if err != nil {
		t.Fatalf("ExtractPackage: %v", err)
	}
	if manifest.ID != "com.example.static-hello" || manifest.Entry.Path != "/" {
		t.Errorf("manifest = %+v", manifest)
	}
	data, err := os.ReadFile(filepath.Join(dest, "ui", "index.html"))
	if err != nil || string(data) != "<h1>hello</h1>" {
		t.Errorf("extracted index = %q err=%v", data, err)
	}
}

// TestExtractPackageServiceAppWithoutUI 验证服务应用包允许不含 ui/index.html。
func TestExtractPackageServiceAppWithoutUI(t *testing.T) {
	pkg := buildPackage(t, []tarMember{
		{name: "manifest.json", body: serviceManifestJSON},
		{name: "bin/app", mode: 0o755, body: "#!/bin/sh\n"},
	})
	dest := filepath.Join(t.TempDir(), "svc")
	manifest, err := ExtractPackage(pkg, 1<<20, dest)
	if err != nil {
		t.Fatalf("ExtractPackage service: %v", err)
	}
	if manifest.ID != "com.example.service-demo" || manifest.Service == nil {
		t.Errorf("manifest = %+v", manifest)
	}
	info, err := os.Stat(filepath.Join(dest, "bin", "app"))
	if err != nil || info.Mode().Perm()&0o111 == 0 {
		t.Errorf("executable missing or not executable: info=%v err=%v", info, err)
	}
}

// TestExtractPackageRejectsMaliciousMembers 验证路径穿越、绝对路径与符号链接被拒绝。
func TestExtractPackageRejectsMaliciousMembers(t *testing.T) {
	parent := t.TempDir()
	members := []tarMember{
		{name: "manifest.json", body: staticManifestJSON},
		{name: "ui/index.html", body: "<h1>ok</h1>"},
		{name: "../evil.txt", body: "evil"},
	}
	pkg := buildPackage(t, members)
	dest := filepath.Join(parent, "nested", "dest")
	if _, err := ExtractPackage(pkg, 1<<20, dest); err == nil {
		t.Fatal("expected traversal error")
	}
	if _, err := os.Stat(filepath.Join(parent, "nested", "evil.txt")); err == nil {
		t.Error("traversal file was created outside destination")
	}

	// 绝对路径成员。
	pkg = buildPackage(t, []tarMember{
		{name: "manifest.json", body: staticManifestJSON},
		{name: "ui/index.html", body: "ok"},
		{name: "/tmp/osdir-abs-evil", body: "evil"},
	})
	if _, err := ExtractPackage(pkg, 1<<20, filepath.Join(t.TempDir(), "d2")); err == nil {
		t.Error("expected absolute path error")
	}

	// 符号链接成员。
	pkg = buildPackage(t, []tarMember{
		{name: "manifest.json", body: staticManifestJSON},
		{name: "ui/index.html", body: "ok"},
		{name: "link", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"},
	})
	if _, err := ExtractPackage(pkg, 1<<20, filepath.Join(t.TempDir(), "d3")); err == nil {
		t.Error("expected symlink member error")
	}

	// 设备/FIFO 成员。
	pkg = buildPackage(t, []tarMember{
		{name: "manifest.json", body: staticManifestJSON},
		{name: "ui/index.html", body: "ok"},
		{name: "fifo", typeflag: tar.TypeFifo},
	})
	if _, err := ExtractPackage(pkg, 1<<20, filepath.Join(t.TempDir(), "d4")); err == nil {
		t.Error("expected special file member error")
	}
}

// TestExtractPackageMissingFilesAndLimits 验证缺少 manifest、静态缺 index、超过大小限制均报错。
func TestExtractPackageMissingFilesAndLimits(t *testing.T) {
	// 缺 manifest.json。
	pkg := buildPackage(t, []tarMember{{name: "ui/index.html", body: "ok"}})
	if _, err := ExtractPackage(pkg, 1<<20, filepath.Join(t.TempDir(), "a")); err == nil {
		t.Error("expected missing manifest error")
	}
	// 静态应用缺 ui/index.html。
	pkg = buildPackage(t, []tarMember{
		{name: "manifest.json", body: staticManifestJSON},
		{name: "ui/app.js", body: "x"},
	})
	if _, err := ExtractPackage(pkg, 1<<20, filepath.Join(t.TempDir(), "b")); err == nil {
		t.Error("expected missing ui/index.html error")
	}
	// 超过 maxBytes。
	pkg = buildPackage(t, []tarMember{
		{name: "manifest.json", body: staticManifestJSON},
		{name: "ui/index.html", body: strings.Repeat("x", 500)},
	})
	_, err := ExtractPackage(pkg, 128, filepath.Join(t.TempDir(), "c"))
	if err == nil {
		t.Fatal("expected size limit error")
	}
	if !errors.Is(err, ErrPackageInvalid) {
		t.Errorf("size limit err = %v, want ErrPackageInvalid", err)
	}
	// 损坏的 gzip 数据。
	if _, err := ExtractPackage(bytes.NewReader([]byte("not-gzip")), 1<<20, filepath.Join(t.TempDir(), "d")); err == nil {
		t.Error("expected invalid gzip error")
	}
}
