package apps

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// repoRoot 返回仓库根目录（internal/apps 的上两级）。
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	return root
}

// TestExamplesManifests 校验两个示例应用的 manifest 均通过 ParseManifest/ValidateManifest。
func TestExamplesManifests(t *testing.T) {
	root := repoRoot(t)
	cases := []struct {
		dir       string
		wantID    string
		wantEntry string
		hasSvc    bool
	}{
		{dir: "examples/apps/static-hello", wantID: "com.example.static-hello", wantEntry: "iframe", hasSvc: false},
		{dir: "examples/apps/service-demo", wantID: "com.example.service-demo", wantEntry: "iframe", hasSvc: true},
	}
	for _, tc := range cases {
		t.Run(tc.wantID, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(root, tc.dir, "manifest.json"))
			if err != nil {
				t.Fatalf("read manifest: %v", err)
			}
			m, err := ParseManifest(data)
			if err != nil {
				t.Fatalf("ParseManifest: %v", err)
			}
			if err := ValidateManifest(m); err != nil {
				t.Fatalf("ValidateManifest: %v", err)
			}
			if m.ID != tc.wantID {
				t.Fatalf("id = %q, want %q", m.ID, tc.wantID)
			}
			if m.Entry.Type != tc.wantEntry {
				t.Fatalf("entry.type = %q, want %q", m.Entry.Type, tc.wantEntry)
			}
			if m.Trust != "trusted" {
				t.Fatalf("trust = %q, want trusted", m.Trust)
			}
			if tc.hasSvc {
				if m.Service == nil {
					t.Fatal("service-demo must declare service")
				}
				if len(m.Service.Command) == 0 || m.Service.Command[0] != "bin/server" {
					t.Fatalf("service.command = %v, want [bin/server]", m.Service.Command)
				}
				if m.Service.Upstream.Kind != "unix" {
					t.Fatalf("upstream.kind = %q, want unix", m.Service.Upstream.Kind)
				}
			} else if m.Service != nil {
				t.Fatal("static-hello must not declare service")
			}
		})
	}
}

// TestExamplesSchema 校验 manifest JSON Schema 是合法 JSON 且覆盖关键字段。
func TestExamplesSchema(t *testing.T) {
	root := repoRoot(t)
	data, err := os.ReadFile(filepath.Join(root, "docs/app-dev/manifest.schema.json"))
	if err != nil {
		t.Fatalf("read schema: %v", err)
	}
	var schema map[string]any
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatalf("schema is not valid JSON: %v", err)
	}
	if _, ok := schema["$schema"].(string); !ok {
		t.Fatal("schema missing $schema string")
	}
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatal("schema missing properties object")
	}
	for _, key := range []string{"schemaVersion", "id", "name", "version", "description", "icon", "publisher", "trust", "entry", "service"} {
		if _, ok := props[key]; !ok {
			t.Fatalf("schema properties missing %q", key)
		}
	}
}

// TestExamplesStaticPackageExtract 用示例目录构造 tar.gz 并交给 ExtractPackage，确认静态示例可安装。
func TestExamplesStaticPackageExtract(t *testing.T) {
	root := repoRoot(t)
	srcDir := filepath.Join(root, "examples/apps/static-hello")
	var buf bytesBuffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	entries := []string{"manifest.json", "icon.svg", "ui/index.html"}
	for _, rel := range entries {
		data, err := os.ReadFile(filepath.Join(srcDir, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		hdr := &tar.Header{Name: rel, Mode: 0o644, Size: int64(len(data)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write header: %v", err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatalf("write body: %v", err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	dest := t.TempDir()
	m, err := ExtractPackage(io.Reader(&buf), MaxPackageBytes, dest)
	if err != nil {
		t.Fatalf("ExtractPackage: %v", err)
	}
	if m.ID != "com.example.static-hello" {
		t.Fatalf("extracted id = %q", m.ID)
	}
	if _, err := os.Stat(filepath.Join(dest, "ui", "index.html")); err != nil {
		t.Fatalf("ui/index.html missing after extract: %v", err)
	}
}

// bytesBuffer 是最小字节缓冲，避免为测试引入额外依赖。
type bytesBuffer struct {
	b []byte
}

func (b *bytesBuffer) Write(p []byte) (int, error) {
	b.b = append(b.b, p...)
	return len(p), nil
}

func (b *bytesBuffer) Read(p []byte) (int, error) {
	if len(b.b) == 0 {
		return 0, io.EOF
	}
	n := copy(p, b.b)
	b.b = b.b[n:]
	return n, nil
}
