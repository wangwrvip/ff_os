package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestVersionCommand 验证 version 输出格式与退出码。
func TestVersionCommand(t *testing.T) {
	old := version
	version = "1.2.3"
	defer func() { version = old }()
	var out, errOut bytes.Buffer
	if code := run([]string{"version"}, &out, &errOut); code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, errOut.String())
	}
	if strings.TrimSpace(out.String()) != "osdir-app 1.2.3" {
		t.Fatalf("stdout=%q", out.String())
	}
}

// TestCLIInitValidatePack 走通 init（选项后置）→ validate → pack 的 CLI 流程。
func TestCLIInitValidatePack(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "svc")
	var out, errOut bytes.Buffer
	code := run([]string{"init", dir, "--id", "com.example.cli", "--name", "CLI App", "--kind", "service"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("init exit=%d stderr=%s", code, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"validate", dir}, &out, &errOut); code != 0 {
		t.Fatalf("validate exit=%d stderr=%s", code, errOut.String())
	}
	// 占位脚本未构建时 pack 必须拒绝。
	out.Reset()
	errOut.Reset()
	opkg := filepath.Join(t.TempDir(), "cli.opkg")
	if code := run([]string{"pack", dir, opkg}, &out, &errOut); code != 1 {
		t.Fatalf("pack placeholder exit=%d, want 1; out=%s err=%s", code, out.String(), errOut.String())
	}
	if !strings.Contains(errOut.String(), "make build") {
		t.Fatalf("pack placeholder stderr=%q", errOut.String())
	}
	// 用可执行普通文件替代占位脚本后 pack 应成功，且包根含 manifest.json。
	bin := filepath.Join(dir, "bin", "server")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	code = run([]string{"pack", dir, opkg}, &out, &errOut)
	if code != 0 {
		t.Fatalf("pack exit=%d stderr=%s", code, errOut.String())
	}
	names := listTarGzNames(t, opkg)
	if !names["manifest.json"] || !names["bin/server"] {
		t.Fatalf("packed names=%v", names)
	}
}

// TestCLIValidateErrors 验证 validate 对非法目录返回 1 并输出可读错误。
func TestCLIValidateErrors(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(`{"schemaVersion":2}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := run([]string{"validate", dir}, &out, &errOut); code != 1 {
		t.Fatalf("validate exit=%d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "schemaVersion") {
		t.Fatalf("stderr=%q", errOut.String())
	}
}

// TestCLIInitStatic 验证 static init 生成无 service 的合法静态工程。
func TestCLIInitStatic(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "static")
	var out, errOut bytes.Buffer
	code := run([]string{"init", "--kind=static", "--id", "com.example.static", "--name", "Static", dir}, &out, &errOut)
	if code != 0 {
		t.Fatalf("init static exit=%d stderr=%s", code, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"validate", dir}, &out, &errOut); code != 0 {
		t.Fatalf("validate static exit=%d stderr=%s", code, errOut.String())
	}
	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"service"`) {
		t.Fatalf("static manifest should not have service: %s", data)
	}
}

// listTarGzNames 读取 tar.gz 成员名称集合。
func listTarGzNames(t *testing.T, path string) map[string]bool {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	names := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names[hdr.Name] = true
	}
	return names
}
