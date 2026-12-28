// Command ffos-app 是 ffos 独立应用开发 CLI：
// version / init / validate / pack / dev / keygen / sign 子命令。
// keygen/sign 供平台方离线生成应用授权密钥并签发 app-key.json；
// 仅作为开发机工具使用，运行时接口契约与 ffos 保持一致。
package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"ffos/internal/appdev"
	"ffos/internal/apps"
)

// version 由构建时 -ldflags "-X main.version=..." 注入，默认 dev。
var version = "dev"

// usageText 是 CLI 帮助文本。
const usageText = `用法：
  ffos-app version
  ffos-app init <dir> --id <app-id> --name <display-name> [--kind service|static] [--port 18090]
  ffos-app validate <app-dir>
  ffos-app pack <app-dir> <output.opkg>
  ffos-app dev <app-dir> [--listen 127.0.0.1:18090] [--user dev] [--role admin] [--no-browser]
  ffos-app keygen --private <platform.key> --public <platform.pub>
  ffos-app sign --key <platform.key> --id <app-id> --name <display-name> [--permissions root,docker] [--out app-key.json] [--list app-key-list.json]
  ffos-app sign --key <platform.key> --manifest <manifest.json> [--out app-key.json] [--list app-key-list.json]
`

// main 是 CLI 入口：运行子命令并以返回码退出。
func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run 解析子命令与参数并返回进程退出码（便于单元测试）。
// args 不含程序名；stdout/stderr 用于输出；0 成功，1 业务失败，2 参数错误。
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(stdout, usageText)
		if len(args) == 0 {
			return 2
		}
		return 0
	}
	switch args[0] {
	case "version":
		if len(args) > 1 {
			fmt.Fprintln(stderr, "ffos-app version: 不接受额外参数")
			return 2
		}
		fmt.Fprintf(stdout, "ffos-app %s\n", version)
		return 0
	case "init":
		return runInit(args[1:], stdout, stderr)
	case "validate":
		return runValidate(args[1:], stdout, stderr)
	case "pack":
		return runPack(args[1:], stdout, stderr)
	case "dev":
		return runDev(args[1:], stdout, stderr)
	case "keygen":
		return runKeygen(args[1:], stdout, stderr)
	case "sign":
		return runSign(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "ffos-app: 未知子命令 %q\n%s", args[0], usageText)
		return 2
	}
}

// parseInterspersed 允许选项出现在位置参数前后（如 `init dir --id x --name y`）。
// fs 需预先注册全部选项；解析后位置参数位于 fs.Args()。
// 返回 flag 解析错误；-h/--help 时返回 flag.ErrHelp。
func parseInterspersed(fs *flag.FlagSet, args []string) error {
	// 将参数重排为：全部选项（含取值）在前，位置参数在后，再交给标准 flag 解析。
	flagArgs := make([]string, 0, len(args))
	positional := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			flagArgs = append(flagArgs, a)
			trimmed := strings.TrimLeft(a, "-")
			if trimmed == "" || strings.Contains(trimmed, "=") {
				continue
			}
			f := fs.Lookup(trimmed)
			if f == nil {
				// 未知选项交给 fs.Parse 报错；不猜测其是否带值。
				continue
			}
			if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
				continue
			}
			// 需要取值的选项：把下一个参数一并作为选项参数。
			if i+1 < len(args) {
				flagArgs = append(flagArgs, args[i+1])
				i++
			}
		} else {
			positional = append(positional, a)
		}
	}
	return fs.Parse(append(flagArgs, positional...))
}

// runInit 处理 `ffos-app init <dir> --id --name [--kind] [--port]`。
func runInit(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	id := fs.String("id", "", "应用 id")
	name := fs.String("name", "", "显示名称")
	kind := fs.String("kind", "service", "应用类型：service 或 static")
	port := fs.Int("port", 0, "服务应用默认 TCP 端口（不设置则使用 unix 上游）")
	if err := parseInterspersed(fs, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, usageText)
			return 0
		}
		fmt.Fprintf(stderr, "ffos-app init: %v\n", err)
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "ffos-app init: 需要且仅需要一个目标目录参数")
		return 2
	}
	if *port < 0 || *port > 65535 {
		fmt.Fprintln(stderr, "ffos-app init: --port 必须在 0-65535 之间")
		return 2
	}
	if err := appdev.InitProject(appdev.InitOptions{
		Dir: fs.Arg(0), ID: *id, Name: *name, Kind: *kind, DefaultPort: *port,
	}); err != nil {
		fmt.Fprintf(stderr, "ffos-app init: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "已初始化应用工程：%s（id=%s, kind=%s）\n", fs.Arg(0), *id, *kind)
	return 0
}

// runValidate 处理 `ffos-app validate <app-dir>`。
func runValidate(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || args[0] == "-h" || args[0] == "--help" {
		if len(args) == 1 {
			fmt.Fprint(stdout, usageText)
			return 0
		}
		fmt.Fprintln(stderr, "ffos-app validate: 需要应用目录参数")
		return 2
	}
	res := appdev.ValidateDir(args[0])
	if len(res.Errors) > 0 {
		for _, msg := range res.Errors {
			fmt.Fprintf(stderr, "错误：%s\n", msg)
		}
		return 1
	}
	kind := "static"
	if res.Manifest.Service != nil {
		kind = "service"
	}
	fmt.Fprintf(stdout, "校验通过：%s@%s（%s）\n", res.Manifest.ID, res.Manifest.Version, kind)
	return 0
}

// runPack 处理 `ffos-app pack <app-dir> <output.opkg>`。
func runPack(args []string, stdout, stderr io.Writer) int {
	if len(args) != 2 {
		fmt.Fprintln(stderr, "ffos-app pack: 需要 <app-dir> 与 <output.opkg> 两个参数")
		return 2
	}
	if err := appdev.Pack(args[0], args[1]); err != nil {
		fmt.Fprintf(stderr, "ffos-app pack: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "已生成应用包：%s\n", args[1])
	return 0
}

// runDev 处理 `ffos-app dev <app-dir> [...]`：阻塞运行本地开发代理直到 Ctrl-C/SIGTERM。
func runDev(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("dev", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	listen := fs.String("listen", "127.0.0.1:18090", "本地监听地址")
	user := fs.String("user", "dev", "模拟用户名（X-Ffos-User）")
	role := fs.String("role", "admin", "模拟角色（X-Ffos-Role）")
	noBrowser := fs.Bool("no-browser", false, "不自动打开浏览器（当前不自动打开）")
	if err := parseInterspersed(fs, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, usageText)
			return 0
		}
		fmt.Fprintf(stderr, "ffos-app dev: %v\n", err)
		return 2
	}
	if fs.NArg() > 1 {
		fmt.Fprintln(stderr, "ffos-app dev: 接受零个或一个应用目录参数")
		return 2
	}
	appDir := "."
	if fs.NArg() == 1 {
		appDir = fs.Arg(0)
	}
	if *user == "" || *role == "" {
		fmt.Fprintln(stderr, "ffos-app dev: --user 与 --role 不能为空")
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := appdev.RunDev(ctx, appdev.DevOptions{
		AppDir:    appDir,
		Listen:    *listen,
		UserID:    1,
		Username:  *user,
		Role:      *role,
		Output:    stdout,
		NoBrowser: *noBrowser,
	})
	if err != nil {
		fmt.Fprintf(stderr, "ffos-app dev: %v\n", err)
		return 1
	}
	return 0
}

// runKeygen 处理 `ffos-app keygen --private <key> --public <pub>`：
// 生成平台 Ed25519 密钥对，私钥写为 0600 PKCS#8 PEM、公钥写为 0644 Base64 文本，
// 标准输出仅打印 app_public_key 配置行；拒绝覆盖已存在的密钥文件。
// 参数 args 为子命令参数（不含子命令名）；stdout/stderr 用于输出。
// 返回 0 成功，1 业务/IO 失败，2 参数错误。
func runKeygen(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	privatePath := fs.String("private", "", "平台私钥输出路径（PKCS#8 PEM，0600）")
	publicPath := fs.String("public", "", "平台公钥输出路径（Base64）")
	if err := parseInterspersed(fs, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, usageText)
			return 0
		}
		fmt.Fprintf(stderr, "ffos-app keygen: %v\n", err)
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "ffos-app keygen: 不接受位置参数")
		return 2
	}
	if *privatePath == "" || *publicPath == "" {
		fmt.Fprintln(stderr, "ffos-app keygen: 需要 --private 与 --public 路径")
		return 2
	}
	if *privatePath == *publicPath {
		fmt.Fprintln(stderr, "ffos-app keygen: --private 与 --public 不能是同一路径")
		return 2
	}
	priv, pub, err := apps.GenerateAppKeyPair()
	if err != nil {
		fmt.Fprintf(stderr, "ffos-app keygen: %v\n", err)
		return 1
	}
	pemData, err := apps.EncodeAppPrivateKeyPEM(priv)
	if err != nil {
		fmt.Fprintf(stderr, "ffos-app keygen: %v\n", err)
		return 1
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)
	// 先创建私钥（O_EXCL 拒绝覆盖），再创建公钥；任一失败清理本次新建文件，避免半成品。
	if err := writeNewFileExclusive(*privatePath, pemData, 0o600); err != nil {
		fmt.Fprintf(stderr, "ffos-app keygen: 写入私钥失败: %v\n", err)
		return 1
	}
	if err := writeNewFileExclusive(*publicPath, []byte(pubB64+"\n"), 0o644); err != nil {
		_ = os.Remove(*privatePath)
		fmt.Fprintf(stderr, "ffos-app keygen: 写入公钥失败: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "app_public_key = %q\n", pubB64)
	return 0
}

// writeNewFileExclusive 以 O_EXCL 创建新文件并写入数据，已存在则报错且不覆盖。
// 参数 path 为目标路径；data 为写入内容；perm 为期望权限（写入后显式 chmod）。
// 返回创建/写入/权限设置错误；写入失败时删除本次创建的空/半成品文件。
func writeNewFileExclusive(path string, data []byte, perm os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	// 显式 chmod，避免进程 umask 让关键私钥权限比期望更宽/公钥不达预期。
	if err := f.Chmod(perm); err != nil {
		f.Close()
		_ = os.Remove(path)
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		_ = os.Remove(path)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

// runSign 处理平台方应用授权签发：
//   - 直签：`ffos-app sign --key <priv> --id <app-id> --name <name> [--out app-key.json] [--list <list.json>]`
//   - 兼容 manifest：`ffos-app sign --key <priv> --manifest <manifest.json> [--out ...] [--list ...]`
//
// 无需应用目录即可按 manifest.id/manifest.name 签发 app-key.json，并同时把授权记录追加/更新到
// 平台授权列表（默认平台私钥同目录 app-key-list.json；--out 默认当前目录 app-key.json）。
// 参数 args 为子命令参数（不含子命令行名）；stdout/stderr 用于输出。
// 返回 0 成功，1 业务/IO 失败，2 参数错误。
func runSign(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sign", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	keyPath := fs.String("key", "", "平台私钥 PEM 路径（必需）")
	manifestPath := fs.String("manifest", "", "应用 manifest.json 路径（与 --id/--name 二选一）")
	appID := fs.String("id", "", "应用 manifest.id（直接填写，无需应用目录）")
	appName := fs.String("name", "", "应用 manifest.name（逐字节绑定，无需应用目录）")
	permissionsArg := fs.String("permissions", "", "直签模式授权的权限列表（逗号分隔，如 root,docker；空表示无特权权限）")
	outPath := fs.String("out", defaultAppKeyOutFileName, "授权 key 输出目录（生成 <out>/<appId>/app-key.json，自动建目录；以 .json 结尾时按文件路径；默认当前目录 app-key.json）")
	listPath := fs.String("list", "", "授权记录列表路径（默认平台私钥同目录 app-key-list.json）")
	if err := parseInterspersed(fs, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, usageText)
			return 0
		}
		fmt.Fprintf(stderr, "ffos-app sign: %v\n", err)
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "ffos-app sign: 不接受位置参数")
		return 2
	}
	if *keyPath == "" {
		fmt.Fprintln(stderr, "ffos-app sign: 需要 --key 平台私钥路径")
		return 2
	}
	if *outPath == "" {
		fmt.Fprintln(stderr, "ffos-app sign: --out 不能为空")
		return 2
	}
	directMode := *appID != "" || *appName != ""
	if *manifestPath != "" && directMode {
		fmt.Fprintln(stderr, "ffos-app sign: --manifest 与 --id/--name 不能同时使用")
		return 2
	}
	if *manifestPath != "" && *permissionsArg != "" {
		// manifest 模式已包含 permissions 字段，避免命令行覆盖导致签出的权限与 manifest 不一致。
		fmt.Fprintln(stderr, "ffos-app sign: --manifest 模式从 manifest 读取 permissions，不能同时指定 --permissions")
		return 2
	}
	if *manifestPath == "" {
		if *appID == "" || *appName == "" {
			fmt.Fprintln(stderr, "ffos-app sign: 需要 --manifest，或同时提供 --id 与 --name")
			return 2
		}
	}
	list := *listPath
	if list == "" {
		list = defaultAppKeyListPath(*keyPath)
	}
	keyData, err := os.ReadFile(*keyPath)
	if err != nil {
		fmt.Fprintf(stderr, "ffos-app sign: 读取私钥失败: %v\n", err)
		return 1
	}
	priv, err := apps.ParseAppPrivateKeyPEM(keyData)
	if err != nil {
		fmt.Fprintf(stderr, "ffos-app sign: 私钥无效: %v\n", err)
		return 1
	}
	var key apps.AppKey
	if *manifestPath != "" {
		manifestData, err := os.ReadFile(*manifestPath)
		if err != nil {
			fmt.Fprintf(stderr, "ffos-app sign: 读取 manifest 失败: %v\n", err)
			return 1
		}
		manifest, err := apps.ParseManifest(manifestData)
		if err != nil {
			fmt.Fprintf(stderr, "ffos-app sign: manifest 无效: %v\n", err)
			return 1
		}
		key, err = apps.SignAppKey(priv, manifest)
		if err != nil {
			fmt.Fprintf(stderr, "ffos-app sign: 签发失败: %v\n", err)
			return 1
		}
	} else {
		// 直签模式只依赖 id/name/permissions，不读取任何应用目录或 manifest。
		// 空权限列表表示不含任何特权权限（与 manifest 未声明 permissions 等价）。
		permissions := parsePermissionList(*permissionsArg)
		key, err = apps.SignAppKeyByIDName(priv, *appID, *appName, permissions)
		if err != nil {
			fmt.Fprintf(stderr, "ffos-app sign: 签发失败: %v\n", err)
			return 1
		}
	}
	// --out 为目录时输出到 <out>/<appId>/app-key.json（目录不存在自动创建）；
	// 以 .json 结尾时保留旧的显式文件路径语义（如 --out apps/ssh-terminal/app-key.json）。
	outFile := *outPath
	if !strings.HasSuffix(strings.ToLower(*outPath), ".json") {
		outFile = filepath.Join(*outPath, key.AppID, defaultAppKeyOutFileName)
	}
	// 防止把公钥签名文件/列表误写到平台私钥路径，或输出与列表互相覆盖。
	if sameFilePath(*keyPath, outFile) || sameFilePath(*keyPath, list) || sameFilePath(outFile, list) {
		fmt.Fprintln(stderr, "ffos-app sign: --key、--out 与 --list 不能指向同一文件")
		return 2
	}
	absOut, err := filepath.Abs(outFile)
	if err != nil {
		fmt.Fprintf(stderr, "ffos-app sign: 解析输出路径失败: %v\n", err)
		return 1
	}
	// 先校验/构造授权列表，列表损坏时在写 key 文件前失败，避免留下半成品。
	listJSON, err := prepareAppKeyListUpdate(list, key, absOut, time.Now())
	if err != nil {
		fmt.Fprintf(stderr, "ffos-app sign: %v\n", err)
		return 1
	}
	// 自动创建输出与列表的父目录。
	if err := ensureParentDir(outFile); err != nil {
		fmt.Fprintf(stderr, "ffos-app sign: 输出目录不可用: %v\n", err)
		return 1
	}
	if err := ensureParentDir(list); err != nil {
		fmt.Fprintf(stderr, "ffos-app sign: 授权列表目录不可用: %v\n", err)
		return 1
	}
	encoded, err := json.MarshalIndent(key, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "ffos-app sign: 编码授权 key 失败: %v\n", err)
		return 1
	}
	encoded = append(encoded, '\n')
	if err := writeFileAtomic(outFile, encoded, 0o644); err != nil {
		fmt.Fprintf(stderr, "ffos-app sign: 写入授权 key 失败: %v\n", err)
		return 1
	}
	if err := writeFileAtomic(list, listJSON, 0o644); err != nil {
		fmt.Fprintf(stderr, "ffos-app sign: 写入授权列表失败: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "已生成授权 key：%s（appId=%s, appName=%s, permissions=%s）\n", outFile, key.AppID, key.AppName, formatPermissionList(key.Permissions))
	fmt.Fprintf(stdout, "已记录授权列表：%s\n", list)
	return 0
}

// parsePermissionList 解析命令行 --permissions 参数（逗号分隔，允许前后空白与空项）。
// 参数 raw 为原始参数串；空串返回 nil（无特权权限）；返回去空白后的权限字符串列表（允许重复，由签发函数校验拒绝）。
func parsePermissionList(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		out = append(out, part)
	}
	return out
}

// formatPermissionList 把权限列表格式化为 stdout 摘要文本（空列表显示 "-"）。
func formatPermissionList(perms []string) string {
	if len(perms) == 0 {
		return "-"
	}
	return strings.Join(perms, ",")
}

// writeFileAtomic 将数据写入目标路径：先在同目录创建临时文件并设置权限，再 rename 覆盖。
// 参数 path 为目标路径；data 为写入内容；perm 为最终权限。
// 返回临时文件创建/写入/关闭/重命名错误；失败时清理临时文件，不破坏已有目标。
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return err
	}
	return nil
}
