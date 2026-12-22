// Command osdir-app 是 osdir 独立应用开发 CLI：
// version / init / validate / pack / dev 子命令。
// 仅作为开发机工具使用，运行时接口契约与 osdir 保持一致。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"osdir/internal/appdev"
)

// version 由构建时 -ldflags "-X main.version=..." 注入，默认 dev。
var version = "dev"

// usageText 是 CLI 帮助文本。
const usageText = `用法：
  osdir-app version
  osdir-app init <dir> --id <app-id> --name <display-name> [--kind service|static] [--port 18090]
  osdir-app validate <app-dir>
  osdir-app pack <app-dir> <output.opkg>
  osdir-app dev <app-dir> [--listen 127.0.0.1:18090] [--user dev] [--role admin] [--no-browser]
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
			fmt.Fprintln(stderr, "osdir-app version: 不接受额外参数")
			return 2
		}
		fmt.Fprintf(stdout, "osdir-app %s\n", version)
		return 0
	case "init":
		return runInit(args[1:], stdout, stderr)
	case "validate":
		return runValidate(args[1:], stdout, stderr)
	case "pack":
		return runPack(args[1:], stdout, stderr)
	case "dev":
		return runDev(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "osdir-app: 未知子命令 %q\n%s", args[0], usageText)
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

// runInit 处理 `osdir-app init <dir> --id --name [--kind] [--port]`。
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
		fmt.Fprintf(stderr, "osdir-app init: %v\n", err)
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "osdir-app init: 需要且仅需要一个目标目录参数")
		return 2
	}
	if *port < 0 || *port > 65535 {
		fmt.Fprintln(stderr, "osdir-app init: --port 必须在 0-65535 之间")
		return 2
	}
	if err := appdev.InitProject(appdev.InitOptions{
		Dir: fs.Arg(0), ID: *id, Name: *name, Kind: *kind, DefaultPort: *port,
	}); err != nil {
		fmt.Fprintf(stderr, "osdir-app init: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "已初始化应用工程：%s（id=%s, kind=%s）\n", fs.Arg(0), *id, *kind)
	return 0
}

// runValidate 处理 `osdir-app validate <app-dir>`。
func runValidate(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || args[0] == "-h" || args[0] == "--help" {
		if len(args) == 1 {
			fmt.Fprint(stdout, usageText)
			return 0
		}
		fmt.Fprintln(stderr, "osdir-app validate: 需要应用目录参数")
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

// runPack 处理 `osdir-app pack <app-dir> <output.opkg>`。
func runPack(args []string, stdout, stderr io.Writer) int {
	if len(args) != 2 {
		fmt.Fprintln(stderr, "osdir-app pack: 需要 <app-dir> 与 <output.opkg> 两个参数")
		return 2
	}
	if err := appdev.Pack(args[0], args[1]); err != nil {
		fmt.Fprintf(stderr, "osdir-app pack: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "已生成应用包：%s\n", args[1])
	return 0
}

// runDev 处理 `osdir-app dev <app-dir> [...]`：阻塞运行本地开发代理直到 Ctrl-C/SIGTERM。
func runDev(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("dev", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	listen := fs.String("listen", "127.0.0.1:18090", "本地监听地址")
	user := fs.String("user", "dev", "模拟用户名（X-Osdir-User）")
	role := fs.String("role", "admin", "模拟角色（X-Osdir-Role）")
	noBrowser := fs.Bool("no-browser", false, "不自动打开浏览器（当前不自动打开）")
	if err := parseInterspersed(fs, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, usageText)
			return 0
		}
		fmt.Fprintf(stderr, "osdir-app dev: %v\n", err)
		return 2
	}
	if fs.NArg() > 1 {
		fmt.Fprintln(stderr, "osdir-app dev: 接受零个或一个应用目录参数")
		return 2
	}
	appDir := "."
	if fs.NArg() == 1 {
		appDir = fs.Arg(0)
	}
	if *user == "" || *role == "" {
		fmt.Fprintln(stderr, "osdir-app dev: --user 与 --role 不能为空")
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
		fmt.Fprintf(stderr, "osdir-app dev: %v\n", err)
		return 1
	}
	return 0
}
