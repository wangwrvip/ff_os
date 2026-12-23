package apps

import (
	"encoding/json"
	"errors"
	"testing"
)

// TestParseValidManifests 验证合法静态/服务 manifest 的解析与默认值填充。
func TestParseValidManifests(t *testing.T) {
	staticJSON := `{
	  "schemaVersion": 1,
	  "id": "com.example.static-hello",
	  "name": "Static Hello",
	  "version": "1.0.0",
	  "description": "demo",
	  "icon": "icon.svg",
	  "publisher": "example",
	  "trust": "trusted",
	  "entry": {"type": "iframe", "path": "/"}
	}`
	m, err := ParseManifest([]byte(staticJSON))
	if err != nil {
		t.Fatalf("ParseManifest static: %v", err)
	}
	if m.ID != "com.example.static-hello" || m.Entry.Type != "iframe" || m.Entry.Path != "/" || m.Service != nil {
		t.Errorf("static manifest = %+v", m)
	}
	if err := ValidateManifest(m); err != nil {
		t.Errorf("ValidateManifest static: %v", err)
	}

	serviceJSON := `{
	  "schemaVersion": 1,
	  "id": "com.example.service-demo",
	  "name": "Service Demo",
	  "version": "2.0.0",
	  "icon": "icon.svg",
	  "entry": {"type": "iframe"},
	  "service": {
	    "command": ["bin/app", "--socket", "${FFOS_APP_SOCKET}"],
	    "upstream": {"kind": "unix"}
	  }
	}`
	sm, err := ParseManifest([]byte(serviceJSON))
	if err != nil {
		t.Fatalf("ParseManifest service: %v", err)
	}
	if sm.Entry.Path != "/" {
		t.Errorf("default entry path = %q, want /", sm.Entry.Path)
	}
	if sm.Service == nil || sm.Service.Upstream.Kind != "unix" || len(sm.Service.Command) != 3 {
		t.Errorf("service manifest = %+v", sm)
	}
	// trust 缺省视为 trusted；upstream.kind 缺省按 unix 填充。
	minimal := `{"schemaVersion":1,"id":"a","name":"A","version":"1","icon":"i.svg","entry":{"type":"url","path":"/x"},"service":{"command":["bin/a"]}}`
	mm, err := ParseManifest([]byte(minimal))
	if err != nil {
		t.Fatalf("ParseManifest minimal: %v", err)
	}
	if mm.Trust != "" || mm.Service == nil || mm.Service.Upstream.Kind != "unix" {
		t.Errorf("minimal manifest = %+v", mm)
	}
	if err := ValidateManifest(mm); err != nil {
		t.Errorf("ValidateManifest minimal: %v", err)
	}
}

// TestValidateManifestRejectsInvalid 覆盖 brief 列出的所有非法字段。
func TestValidateManifestRejectsInvalid(t *testing.T) {
	base := func() Manifest {
		return Manifest{
			SchemaVersion: 1,
			ID:            "com.example.app",
			Name:          "App",
			Version:       "1.0.0",
			Icon:          "icon.svg",
			Trust:         "trusted",
			Entry:         Entry{Type: "iframe", Path: "/"},
		}
	}
	baseService := func() Manifest {
		m := base()
		m.Service = &Service{
			Command:  []string{"bin/app", "--socket", "${FFOS_APP_SOCKET}"},
			Upstream: Upstream{Kind: "unix"},
		}
		return m
	}

	cases := []struct {
		name   string
		mutate func(*Manifest)
	}{
		{"id uppercase/underscore", func(m *Manifest) { m.ID = "Bad_ID" }},
		{"id leading dash", func(m *Manifest) { m.ID = "-bad" }},
		{"schema version", func(m *Manifest) { m.SchemaVersion = 3 }},
		{"entry type", func(m *Manifest) { m.Entry.Type = "popup" }},
		{"entry path traversal", func(m *Manifest) { m.Entry.Path = "../x" }},
		{"entry path relative", func(m *Manifest) { m.Entry.Path = "ui" }},
		{"name empty", func(m *Manifest) { m.Name = "" }},
		{"version empty", func(m *Manifest) { m.Version = "" }},
		{"icon empty", func(m *Manifest) { m.Icon = "" }},
		{"icon traversal", func(m *Manifest) { m.Icon = "../icon.svg" }},
		{"icon absolute", func(m *Manifest) { m.Icon = "/icon.svg" }},
		{"trust untrusted", func(m *Manifest) { m.Trust = "untrusted" }},
		{"command empty", func(m *Manifest) { m.Service = &Service{Command: []string{}, Upstream: Upstream{Kind: "unix"}} }},
		{"command absolute", func(m *Manifest) { m.Service.Command[0] = "/bin/sh" }},
		{"command traversal", func(m *Manifest) { m.Service.Command[0] = "../bin/app" }},
		{"command arg whitespace", func(m *Manifest) { m.Service.Command[1] = "a b" }},
		{"upstream bogus", func(m *Manifest) { m.Service.Upstream.Kind = "bogus" }},
		// v1 不允许声明 permissions，即使应用带 service 也必须拒绝。
		{"v1 permissions", func(m *Manifest) { m.Permissions = []string{PermissionDocker} }},
		{"v2 static permissions", func(m *Manifest) {
			m.SchemaVersion = 2
			m.Service = nil
			m.Permissions = []string{PermissionDocker}
		}},
		{"v2 unknown permission", func(m *Manifest) {
			m.SchemaVersion = 2
			m.Permissions = []string{"net"}
		}},
		{"v2 duplicate permission", func(m *Manifest) {
			m.SchemaVersion = 2
			m.Permissions = []string{PermissionDocker, PermissionDocker}
		}},
	}
	for _, tc := range cases {
		m := baseService()
		tc.mutate(&m)
		if err := ValidateManifest(m); err == nil {
			t.Errorf("%s: expected error, got nil", tc.name)
		}
	}

	// 非 service 应用不校验 service 字段。
	static := base()
	if err := ValidateManifest(static); err != nil {
		t.Errorf("static manifest should be valid: %v", err)
	}
	// 非法 JSON 解析失败。
	if _, err := ParseManifest([]byte("{not json")); err == nil {
		t.Error("expected parse error for invalid JSON")
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(`{"schemaVersion":1}`), &raw); err != nil {
		t.Fatal(err)
	}
	// 空白 command 参数属于 ErrCommandInvalid，便于 HTTP 层返回专用错误码。
	m := baseService()
	m.Service.Command[1] = "bad\targ"
	_ = m
	if err := ValidateManifest(m); !errors.Is(err, ErrCommandInvalid) {
		t.Errorf("whitespace arg error = %v, want ErrCommandInvalid", err)
	}
}

// TestParseManifestV2Permissions 验证 schemaVersion 2 的 manifest 可声明 docker 权限并保留。
func TestParseManifestV2Permissions(t *testing.T) {
	v2 := `{"schemaVersion":2,"id":"com.ffos.docker","name":"Docker 管理","version":"0.1.0","icon":"icon.svg","entry":{"type":"iframe"},"permissions":["docker"],"service":{"command":["bin/server"]}}`
	m, err := ParseManifest([]byte(v2))
	if err != nil {
		t.Fatalf("ParseManifest v2: %v", err)
	}
	if len(m.Permissions) != 1 || m.Permissions[0] != PermissionDocker {
		t.Fatalf("permissions = %v", m.Permissions)
	}
}

// TestParseManifestRejectsUnknownAndKeepsHomepage 验证未知字段拒绝与 homepage 保留。
func TestParseManifestRejectsUnknownAndKeepsHomepage(t *testing.T) {
	withHome := `{"schemaVersion":1,"id":"a","name":"A","version":"1","icon":"i.svg","homepage":"https://example.com","entry":{"type":"iframe","path":"/"}}`
	m, err := ParseManifest([]byte(withHome))
	if err != nil {
		t.Fatalf("ParseManifest homepage: %v", err)
	}
	if m.Homepage != "https://example.com" {
		t.Errorf("Homepage = %q", m.Homepage)
	}
	unknown := `{"schemaVersion":1,"id":"a","name":"A","version":"1","icon":"i.svg","entry":{"type":"iframe","path":"/"},"extra":1}`
	if _, err := ParseManifest([]byte(unknown)); err == nil {
		t.Error("expected unknown field to be rejected")
	}
}
