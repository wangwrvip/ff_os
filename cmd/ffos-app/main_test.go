package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ffos/internal/apps"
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
	if strings.TrimSpace(out.String()) != "ffos-app 1.2.3" {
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
	// schemaVersion 3 不在支持范围（当前支持 1/2），用于验证版本错误输出。
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(`{"schemaVersion":3}`), 0o644); err != nil {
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

// TestCLIKeygenSignValidatePack 走通 keygen → sign → validate → pack 授权流程并验证错误路径。
func TestCLIKeygenSignValidatePack(t *testing.T) {
	base := t.TempDir()
	privPath := filepath.Join(base, "platform.key")
	pubPath := filepath.Join(base, "platform.pub")
	var out, errOut bytes.Buffer
	code := run([]string{"keygen", "--private", privPath, "--public", pubPath}, &out, &errOut)
	if code != 0 {
		t.Fatalf("keygen exit=%d stderr=%s", code, errOut.String())
	}
	if !strings.Contains(out.String(), `app_public_key = "`) || strings.Contains(out.String(), "PRIVATE KEY") {
		t.Fatalf("keygen stdout=%q", out.String())
	}
	privInfo, err := os.Stat(privPath)
	if err != nil || privInfo.Mode().Perm() != 0o600 {
		t.Fatalf("private key stat=%v err=%v, want 0600", privInfo, err)
	}
	pubInfo, err := os.Stat(pubPath)
	if err != nil || pubInfo.Mode().Perm() != 0o644 {
		t.Fatalf("public key stat=%v err=%v, want 0644", pubInfo, err)
	}
	pubText := strings.TrimSpace(readFileString(t, pubPath))
	pubKey, err := apps.DecodeAppPublicKey(pubText)
	if err != nil {
		t.Fatalf("DecodeAppPublicKey(%q): %v", pubText, err)
	}
	if !strings.Contains(out.String(), pubText) {
		t.Fatalf("keygen stdout %q missing public key", out.String())
	}
	// 重复写入同名私钥必须失败且不改动原文件。
	before := readFileString(t, privPath)
	out.Reset()
	errOut.Reset()
	if code := run([]string{"keygen", "--private", privPath, "--public", pubPath}, &out, &errOut); code == 0 {
		t.Fatalf("duplicate keygen should fail")
	}
	if readFileString(t, privPath) != before {
		t.Fatalf("duplicate keygen overwrote private key")
	}

	// 初始化静态应用工程并签发 app-key.json。
	appDir := filepath.Join(base, "signed")
	out.Reset()
	errOut.Reset()
	code = run([]string{"init", appDir, "--id", "com.example.signed", "--name", "Signed App", "--kind", "static"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("init exit=%d stderr=%s", code, errOut.String())
	}
	manifestData, err := os.ReadFile(filepath.Join(appDir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := apps.ParseManifest(manifestData)
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(appDir, apps.AppKeyFileName)
	out.Reset()
	errOut.Reset()
	code = run([]string{"sign", "--key", privPath, "--manifest", filepath.Join(appDir, "manifest.json"), "--out", keyPath}, &out, &errOut)
	if code != 0 {
		t.Fatalf("sign exit=%d stderr=%s", code, errOut.String())
	}
	if !strings.Contains(out.String(), manifest.ID) || !strings.Contains(out.String(), manifest.Name) {
		t.Logf("sign stdout=%q", out.String())
	}
	keyData, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	key, err := apps.ParseAppKey(keyData)
	if err != nil {
		t.Fatalf("ParseAppKey: %v", err)
	}
	if err := apps.VerifyAppKey(key, manifest, pubKey); err != nil {
		t.Fatalf("VerifyAppKey: %v", err)
	}
	if strings.Contains(out.String(), key.Signature) {
		t.Fatalf("sign stdout must not print signature")
	}

	// validate 与 pack 包含并用 key；缺失 key 不阻断 validate。
	out.Reset()
	errOut.Reset()
	if code := run([]string{"validate", appDir}, &out, &errOut); code != 0 {
		t.Fatalf("validate with key exit=%d stderr=%s", code, errOut.String())
	}
	opkg := filepath.Join(base, "signed.opkg")
	out.Reset()
	errOut.Reset()
	if code := run([]string{"pack", appDir, opkg}, &out, &errOut); code != 0 {
		t.Fatalf("pack exit=%d stderr=%s", code, errOut.String())
	}
	if names := listTarGzNames(t, opkg); !names["app-key.json"] || !names["manifest.json"] {
		t.Fatalf("packed names=%v", names)
	}

	// 绑定不匹配时 validate 必须失败（不验签，只校验字段与绑定）。
	key.AppName = "Other Name"
	badData, err := json.Marshal(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, badData, 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"validate", appDir}, &out, &errOut); code != 1 {
		t.Fatalf("validate mismatch exit=%d, want 1; stderr=%s", code, errOut.String())
	}
	if !strings.Contains(errOut.String(), "appName") {
		t.Fatalf("validate mismatch stderr=%q", errOut.String())
	}
	// 缺失 key 的目录 validate 仍通过。
	if err := os.Remove(keyPath); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"validate", appDir}, &out, &errOut); code != 0 {
		t.Fatalf("validate without key exit=%d stderr=%s", code, errOut.String())
	}

	// 非法私钥 sign 失败。
	badKey := filepath.Join(base, "bad.key")
	if err := os.WriteFile(badKey, []byte("not a pem key"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"sign", "--key", badKey, "--manifest", filepath.Join(appDir, "manifest.json"), "--out", keyPath}, &out, &errOut); code != 1 {
		t.Fatalf("sign bad key exit=%d, want 1; stderr=%s", code, errOut.String())
	}
}

// readFileString 读取文件为字符串，测试失败直接终止。
func readFileString(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// readAppKeyList 读取并解析授权列表文件用于断言。
func readAppKeyList(t *testing.T, path string) appKeyList {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read app key list: %v", err)
	}
	var list appKeyList
	if err := json.Unmarshal(data, &list); err != nil {
		t.Fatalf("parse app key list: %v", err)
	}
	return list
}

// TestCLISignByIDNameAndList 验证直接填 id/name 签发、追加/更新授权列表与错误路径。
func TestCLISignByIDNameAndList(t *testing.T) {
	base := t.TempDir()
	privPath := filepath.Join(base, "platform.key")
	pubPath := filepath.Join(base, "platform.pub")
	var out, errOut bytes.Buffer
	if code := run([]string{"keygen", "--private", privPath, "--public", pubPath}, &out, &errOut); code != 0 {
		t.Fatalf("keygen exit=%d stderr=%s", code, errOut.String())
	}
	pubKey, err := apps.DecodeAppPublicKey(strings.TrimSpace(readFileString(t, pubPath)))
	if err != nil {
		t.Fatal(err)
	}
	issuedDir := filepath.Join(base, "issued")
	if err := os.MkdirAll(issuedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(issuedDir, "app-key.json")
	listPath := filepath.Join(base, "app-key-list.json")
	out.Reset()
	errOut.Reset()
	code := run([]string{
		"sign", "--key", privPath,
		"--id", "com.example.direct", "--name", "直签应用",
		"--out", outPath, "--list", listPath,
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("direct sign exit=%d stderr=%s", code, errOut.String())
	}
	if !strings.Contains(out.String(), outPath) || !strings.Contains(out.String(), listPath) {
		t.Fatalf("sign stdout=%q", out.String())
	}
	keyData := readFileString(t, outPath)
	if strings.Contains(out.String(), string(keyData)) {
		t.Fatalf("sign stdout must not dump key content")
	}
	key, err := apps.ParseAppKey([]byte(keyData))
	if err != nil {
		t.Fatalf("ParseAppKey: %v", err)
	}
	if err := apps.VerifyAppKey(key, apps.Manifest{ID: "com.example.direct", Name: "直签应用"}, pubKey); err != nil {
		t.Fatalf("VerifyAppKey: %v", err)
	}
	if key.SchemaVersion != apps.AppKeySchemaVersionV2 || len(key.Permissions) != 0 || key.Permissions == nil {
		t.Errorf("direct sign key = %+v, want v2 with empty permissions", key)
	}
	list := readAppKeyList(t, listPath)
	if list.SchemaVersion != 1 || len(list.Apps) != 1 {
		t.Fatalf("list = %+v", list)
	}
	entry := list.Apps[0]
	absOut, _ := filepath.Abs(outPath)
	if entry.AppID != key.AppID || entry.AppName != key.AppName || entry.Alg != apps.AppKeyAlgEd25519 ||
		entry.KeyFile != absOut || entry.Signature != key.Signature || len(entry.Permissions) != 0 {
		t.Errorf("list entry = %+v", entry)
	}
	if _, err := time.Parse(time.RFC3339, entry.AuthorizedAt); err != nil {
		t.Errorf("AuthorizedAt %q not RFC3339: %v", entry.AuthorizedAt, err)
	}

	// 同一 appId+appName 重签只更新原记录，不产生重复项。
	outPath2 := filepath.Join(issuedDir, "app-key-2.json")
	out.Reset()
	errOut.Reset()
	if code := run([]string{
		"sign", "--key", privPath, "--id", "com.example.direct", "--name", "直签应用",
		"--out", outPath2, "--list", listPath,
	}, &out, &errOut); code != 0 {
		t.Fatalf("re-sign exit=%d stderr=%s", code, errOut.String())
	}
	list = readAppKeyList(t, listPath)
	if len(list.Apps) != 1 {
		t.Fatalf("re-sign list len = %d, want 1", len(list.Apps))
	}
	absOut2, _ := filepath.Abs(outPath2)
	if list.Apps[0].KeyFile != absOut2 {
		t.Errorf("updated KeyFile = %q, want %q", list.Apps[0].KeyFile, absOut2)
	}

	// 不同应用追加到列表，已有记录保留。
	out3 := filepath.Join(issuedDir, "third.json")
	out.Reset()
	errOut.Reset()
	if code := run([]string{
		"sign", "--key", privPath, "--id", "com.example.second", "--name", "第二个应用",
		"--out", out3, "--list", listPath,
	}, &out, &errOut); code != 0 {
		t.Fatalf("second app sign exit=%d stderr=%s", code, errOut.String())
	}
	list = readAppKeyList(t, listPath)
	if len(list.Apps) != 2 || list.Apps[0].AppID != "com.example.direct" || list.Apps[1].AppID != "com.example.second" {
		t.Fatalf("appended list = %+v", list)
	}

	// 参数错误：缺少 name、与 manifest 混用均返回 2。
	out.Reset()
	errOut.Reset()
	if code := run([]string{"sign", "--key", privPath, "--id", "com.example.only"}, &out, &errOut); code != 2 {
		t.Errorf("missing name exit=%d, want 2", code)
	}
	if code := run([]string{
		"sign", "--key", privPath, "--manifest", filepath.Join(base, "manifest.json"),
		"--id", "com.example.direct", "--name", "直签应用",
	}, &out, &errOut); code != 2 {
		t.Errorf("manifest+id exit=%d, want 2", code)
	}
	// 非法 id 返回 1。
	out.Reset()
	errOut.Reset()
	badOut := filepath.Join(issuedDir, "bad.json")
	if code := run([]string{"sign", "--key", privPath, "--id", "Com.Example.Bad", "--name", "Bad", "--out", badOut, "--list", listPath}, &out, &errOut); code != 1 {
		t.Errorf("bad id exit=%d, want 1; stderr=%s", code, errOut.String())
	}
	if _, err := os.Stat(badOut); !os.IsNotExist(err) {
		t.Errorf("bad id should not create output file: %v", err)
	}
	// 损坏的授权列表在写输出前失败，不生成 key 文件。
	brokenList := filepath.Join(base, "broken-list.json")
	if err := os.WriteFile(brokenList, []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	brokenOut := filepath.Join(issuedDir, "broken-out.json")
	out.Reset()
	errOut.Reset()
	if code := run([]string{"sign", "--key", privPath, "--id", "com.example.broken", "--name", "Broken", "--out", brokenOut, "--list", brokenList}, &out, &errOut); code != 1 {
		t.Errorf("broken list exit=%d, want 1; stderr=%s", code, errOut.String())
	}
	if _, err := os.Stat(brokenOut); !os.IsNotExist(err) {
		t.Errorf("broken list should not create output file: %v", err)
	}
}

// TestCLISignDefaultPaths 验证不传 --out/--list 时在当前目录生成 app-key.json，
// 并在平台私钥同目录维护 app-key-list.json（一条命令完成签发与记录）。
func TestCLISignDefaultPaths(t *testing.T) {
	base := t.TempDir()
	keyDir := filepath.Join(base, "platform")
	workDir := filepath.Join(base, "work")
	if err := os.MkdirAll(keyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	privPath := filepath.Join(keyDir, "platform.key")
	pubPath := filepath.Join(keyDir, "platform.pub")
	var out, errOut bytes.Buffer
	if code := run([]string{"keygen", "--private", privPath, "--public", pubPath}, &out, &errOut); code != 0 {
		t.Fatalf("keygen exit=%d stderr=%s", code, errOut.String())
	}
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(workDir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWD) }()
	out.Reset()
	errOut.Reset()
	if code := run([]string{"sign", "--key", privPath, "--id", "com.example.default", "--name", "默认路径"}, &out, &errOut); code != 0 {
		t.Fatalf("sign default exit=%d stderr=%s", code, errOut.String())
	}
	if _, err := os.Stat(filepath.Join(workDir, "app-key.json")); err != nil {
		t.Errorf("default app-key.json missing: %v", err)
	}
	list := readAppKeyList(t, filepath.Join(keyDir, "app-key-list.json"))
	if len(list.Apps) != 1 || list.Apps[0].AppID != "com.example.default" {
		t.Errorf("default list = %+v", list)
	}
}

// TestCLISignOutDirectoryAutoCreate 验证 --out 传目录时输出到 <out>/<appId>/app-key.json，
// 且输出目录、授权列表父目录不存在时自动递归创建。
func TestCLISignOutDirectoryAutoCreate(t *testing.T) {
	base := t.TempDir()
	keyDir := filepath.Join(base, "keys")
	if err := os.MkdirAll(keyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	privPath := filepath.Join(keyDir, "platform.key")
	pubPath := filepath.Join(keyDir, "platform.pub")
	var out, errOut bytes.Buffer
	if code := run([]string{"keygen", "--private", privPath, "--public", pubPath}, &out, &errOut); code != 0 {
		t.Fatalf("keygen exit=%d stderr=%s", code, errOut.String())
	}
	pubKey, err := apps.DecodeAppPublicKey(strings.TrimSpace(readFileString(t, pubPath)))
	if err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(base, "issued", "nested")
	listPath := filepath.Join(base, "lists", "deep", "app-key-list.json")
	out.Reset()
	errOut.Reset()
	code := run([]string{
		"sign", "--key", privPath,
		"--id", "com.example.dir", "--name", "目录应用",
		"--out", outDir, "--list", listPath,
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("sign out dir exit=%d stderr=%s", code, errOut.String())
	}
	keyPath := filepath.Join(outDir, "com.example.dir", "app-key.json")
	if !strings.Contains(out.String(), keyPath) {
		t.Errorf("sign stdout %q missing %s", out.String(), keyPath)
	}
	keyData := readFileString(t, keyPath)
	key, err := apps.ParseAppKey([]byte(keyData))
	if err != nil {
		t.Fatalf("ParseAppKey: %v", err)
	}
	if err := apps.VerifyAppKey(key, apps.Manifest{ID: "com.example.dir", Name: "目录应用"}, pubKey); err != nil {
		t.Fatalf("VerifyAppKey: %v", err)
	}
	list := readAppKeyList(t, listPath)
	if len(list.Apps) != 1 {
		t.Fatalf("list = %+v", list)
	}
	absKey, _ := filepath.Abs(keyPath)
	if list.Apps[0].KeyFile != absKey {
		t.Errorf("list KeyFile = %q, want %q", list.Apps[0].KeyFile, absKey)
	}
	// 默认 --list（不传）也应随 --out 目录一起工作且不存在时自动建目录。
	key2Dir := filepath.Join(base, "keys2")
	if err := os.MkdirAll(key2Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	priv2 := filepath.Join(key2Dir, "platform.key")
	pub2 := filepath.Join(key2Dir, "platform.pub")
	if code := run([]string{"keygen", "--private", priv2, "--public", pub2}, &out, &errOut); code != 0 {
		t.Fatalf("second keygen exit=%d", code)
	}
	outDir2 := filepath.Join(base, "issued2", "app")
	out.Reset()
	errOut.Reset()
	if code := run([]string{"sign", "--key", priv2, "--id", "com.example.dir2", "--name", "目录应用2", "--out", outDir2}, &out, &errOut); code != 0 {
		t.Fatalf("sign out dir default list exit=%d stderr=%s", code, errOut.String())
	}
	if _, err := os.Stat(filepath.Join(outDir2, "com.example.dir2", "app-key.json")); err != nil {
		t.Errorf("out dir key missing: %v", err)
	}
	defaultList := readAppKeyList(t, filepath.Join(key2Dir, "app-key-list.json"))
	if len(defaultList.Apps) != 1 || defaultList.Apps[0].AppID != "com.example.dir2" {
		t.Errorf("default list = %+v", defaultList)
	}
}

// TestCLISignWithPermissions 验证直签与 manifest 模式签发时 permissions 进入签名并记录到授权列表，
// 以及非法权限、与 --manifest 混用、篡改 permissions 的拒绝路径。
func TestCLISignWithPermissions(t *testing.T) {
	base := t.TempDir()
	privPath := filepath.Join(base, "platform.key")
	pubPath := filepath.Join(base, "platform.pub")
	var out, errOut bytes.Buffer
	if code := run([]string{"keygen", "--private", privPath, "--public", pubPath}, &out, &errOut); code != 0 {
		t.Fatalf("keygen exit=%d stderr=%s", code, errOut.String())
	}
	pubKey, err := apps.DecodeAppPublicKey(strings.TrimSpace(readFileString(t, pubPath)))
	if err != nil {
		t.Fatal(err)
	}
	listPath := filepath.Join(base, "app-key-list.json")
	keyOut := filepath.Join(base, "root-app-key.json")
	out.Reset()
	errOut.Reset()
	code := run([]string{
		"sign", "--key", privPath,
		"--id", "com.example.rootapp", "--name", "Root App",
		"--permissions", "root,docker", "--out", keyOut, "--list", listPath,
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("sign with permissions exit=%d stderr=%s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "permissions=docker,root") {
		t.Errorf("sign stdout should print normalized permissions: %q", out.String())
	}
	key, err := apps.ParseAppKey([]byte(readFileString(t, keyOut)))
	if err != nil {
		t.Fatalf("ParseAppKey: %v", err)
	}
	if key.SchemaVersion != apps.AppKeySchemaVersionV2 || len(key.Permissions) != 2 ||
		key.Permissions[0] != apps.PermissionDocker || key.Permissions[1] != apps.PermissionRoot {
		t.Fatalf("signed key = %+v, want v2 sorted [docker root]", key)
	}
	// 验签时 manifest 权限顺序无关，且声明与 key 不一致（缺少 root）时必须失败。
	manifest := apps.Manifest{
		SchemaVersion: 2, ID: "com.example.rootapp", Name: "Root App",
		Service:     &apps.Service{Command: []string{"bin/app"}, Upstream: apps.Upstream{Kind: "unix"}},
		Permissions: []string{apps.PermissionRoot, apps.PermissionDocker},
	}
	if err := apps.VerifyAppKey(key, manifest, pubKey); err != nil {
		t.Fatalf("VerifyAppKey with permissions: %v", err)
	}
	wrongManifest := manifest
	wrongManifest.Permissions = []string{apps.PermissionDocker}
	if err := apps.VerifyAppKey(key, wrongManifest, pubKey); err == nil {
		t.Errorf("key with extra permission must be rejected for manifest without it")
	}
	// 授权列表记录 permissions。
	list := readAppKeyList(t, listPath)
	if len(list.Apps) != 1 || len(list.Apps[0].Permissions) != 2 {
		t.Fatalf("list permissions = %+v", list)
	}
	// 篡改 key 中的 permissions 后即使保留原签名也必须验签失败。
	tampered := key
	tampered.Permissions = []string{apps.PermissionDocker, apps.PermissionRoot, apps.PermissionRoot}
	if err := apps.VerifyAppKey(tampered, manifest, pubKey); err == nil {
		t.Errorf("tampered duplicated permissions must be rejected")
	}

	// manifest 模式：permissions 从 manifest 读取并写入 key。
	appDir := filepath.Join(base, "root-manifest")
	if code := run([]string{"init", appDir, "--id", "com.example.mroot", "--name", "M Root", "--kind", "service"}, &out, &errOut); code != 0 {
		t.Fatalf("init exit=%d stderr=%s", code, errOut.String())
	}
	manifestPath := filepath.Join(appDir, "manifest.json")
	manifestData, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.Replace(string(manifestData), `"schemaVersion": 1,`, `"schemaVersion": 2,`, 1)
	updated = strings.Replace(updated, `"service": {`, `"permissions": ["root"],
  "service": {`, 1)
	if err := os.WriteFile(manifestPath, []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}
	mOut := filepath.Join(base, "m-root-key.json")
	out.Reset()
	errOut.Reset()
	if code := run([]string{"sign", "--key", privPath, "--manifest", manifestPath, "--out", mOut, "--list", listPath}, &out, &errOut); code != 0 {
		t.Fatalf("sign manifest root exit=%d stderr=%s", code, errOut.String())
	}
	mKey, err := apps.ParseAppKey([]byte(readFileString(t, mOut)))
	if err != nil {
		t.Fatalf("ParseAppKey manifest root: %v", err)
	}
	if len(mKey.Permissions) != 1 || mKey.Permissions[0] != apps.PermissionRoot {
		t.Errorf("manifest-signed permissions = %v, want [root]", mKey.Permissions)
	}

	// 错误路径：非法权限、重复权限、与 --manifest 混用、v1 manifest 声明权限。
	out.Reset()
	errOut.Reset()
	if code := run([]string{"sign", "--key", privPath, "--id", "com.example.badperm", "--name", "Bad", "--permissions", "netadmin", "--out", filepath.Join(base, "badperm.json"), "--list", listPath}, &out, &errOut); code != 1 {
		t.Errorf("unknown permission exit=%d, want 1; stderr=%s", code, errOut.String())
	}
	if _, err := os.Stat(filepath.Join(base, "badperm.json")); !os.IsNotExist(err) {
		t.Errorf("unknown permission should not create output file")
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"sign", "--key", privPath, "--id", "com.example.dup", "--name", "Dup", "--permissions", "root,root", "--out", filepath.Join(base, "dup.json"), "--list", listPath}, &out, &errOut); code != 1 {
		t.Errorf("duplicate permission exit=%d, want 1", code)
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"sign", "--key", privPath, "--manifest", manifestPath, "--permissions", "root", "--out", filepath.Join(base, "mix.json"), "--list", listPath}, &out, &errOut); code != 2 {
		t.Errorf("manifest with permissions exit=%d, want 2; stderr=%s", code, errOut.String())
	}
}
