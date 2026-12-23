// Package dockerdaemon 提供 /etc/docker/daemon.json 的白名单读写与 docker 重启能力。
// 只管理 registry-mirrors、proxies、data-root、live-restore 四个白名单键，
// 文件中的其它未知键在更新时原样保留；对外的 Settings/Patch JSON 字段与
// daemon.json 内部键名做显式映射，未知字段由 HTTP 层严格解码拒绝。
package dockerdaemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"
)

// 错误哨兵：调用方（HTTP 层）按 errors.Is 映射为对应的错误码。
var (
	// ErrInvalid 表示补丁参数校验失败（非法 URL、路径或超限）。
	ErrInvalid = errors.New("docker daemon settings invalid")
	// ErrReadFailed 表示读取或解析现有 daemon.json 失败。
	ErrReadFailed = errors.New("docker daemon settings read failed")
	// ErrApplyFailed 表示备份或原子写入 daemon.json 失败。
	ErrApplyFailed = errors.New("docker daemon settings apply failed")
	// ErrRestartFailed 表示 systemctl restart docker 失败（已尽力回滚文件并尝试恢复服务）。
	ErrRestartFailed = errors.New("docker daemon restart failed")
)

// daemon.json 白名单键名常量。
const (
	// keyRegistryMirrors 是 daemon.json 中的镜像源数组键。
	keyRegistryMirrors = "registry-mirrors"
	// keyProxies 是 daemon.json 中的代理对象键。
	keyProxies = "proxies"
	// keyDataRoot 是 daemon.json 中的数据根目录键。
	keyDataRoot = "data-root"
	// keyLiveRestore 是 daemon.json 中的实时恢复布尔键。
	keyLiveRestore = "live-restore"
	// maxRegistryMirrors 是允许配置的镜像源最大数量。
	maxRegistryMirrors = 32
)

// Proxies 是 Docker 代理配置；JSON 字段名对应 daemon.json 的 proxies 子键。
type Proxies struct {
	// HTTPProxy 是 HTTP 代理 URL（daemon.json 键 http-proxy）。
	HTTPProxy string `json:"http-proxy"`
	// HTTPSProxy 是 HTTPS 代理 URL（daemon.json 键 https-proxy）。
	HTTPSProxy string `json:"https-proxy"`
	// NoProxy 是不走代理的主机列表（daemon.json 键 no-proxy）。
	NoProxy string `json:"no-proxy"`
}

// Settings 是对外暴露的 daemon.json 白名单配置。
type Settings struct {
	// RegistryMirrors 是镜像加速地址列表；缺失时为空切片以保证 JSON 输出 []。
	RegistryMirrors []string `json:"registryMirrors"`
	// Proxies 是代理配置。
	Proxies Proxies `json:"proxies"`
	// DataRoot 是 Docker 数据根目录。
	DataRoot string `json:"dataRoot"`
	// LiveRestore 表示是否启用 live-restore。
	LiveRestore bool `json:"liveRestore"`
}

// Patch 是部分更新请求；指针为 nil 表示不修改该字段。
type Patch struct {
	// RegistryMirrors 为 nil 不修改；为空切片时删除对应键。
	RegistryMirrors *[]string `json:"registryMirrors,omitempty"`
	// Proxies 为 nil 不修改；三项全空时删除对应键。
	Proxies *Proxies `json:"proxies,omitempty"`
	// DataRoot 为 nil 不修改；非 nil 时必须是合法的绝对路径。
	DataRoot *string `json:"dataRoot,omitempty"`
	// LiveRestore 为 nil 不修改；非 nil 时显式写入 true/false。
	LiveRestore *bool `json:"liveRestore,omitempty"`
}

// Status 是 docker 服务运行状态。
type Status struct {
	// Active 表示 systemctl is-active docker 输出为 active。
	Active bool `json:"active"`
}

// Runner 抽象外部命令执行（禁止 shell），便于测试注入调用记录与错误。
type Runner interface {
	// Run 执行指定程序及参数并返回合并后的输出；退出码非 0 时返回错误。
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
}

// ExecRunner 是基于 os/exec 的默认 Runner 实现。
type ExecRunner struct{}

// Run 使用 exec.CommandContext 执行命令并返回 stdout/stderr 合并输出。
func (ExecRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	return cmd.CombinedOutput()
}

// Store 封装指定 daemon.json 路径的读取、补丁写入与 docker 重启。
type Store struct {
	// mu 串行化 Patch 的读-改-写与重启流程，避免并发 PATCH 丢失更新或交错写 .bak。
	// 只保护写路径；Get 等只读操作无需加锁。
	mu sync.Mutex
	// path 是 daemon.json 的绝对或相对路径（测试中通常为临时文件）。
	path string
	// runner 是外部命令执行器；为 nil 时回退到 ExecRunner。
	runner Runner
}

// New 创建 Store；runner 为 nil 时使用 ExecRunner{}。
func New(path string, runner Runner) *Store {
	if runner == nil {
		runner = ExecRunner{}
	}
	return &Store{path: path, runner: runner}
}

// commandRunner 返回可用的命令执行器，避免零值 Store 因 runner 为 nil 而 panic。
func (s *Store) commandRunner() Runner {
	if s.runner == nil {
		return ExecRunner{}
	}
	return s.runner
}

// fileState 保存一次读取得到的 daemon.json 原始内容与解析结果。
type fileState struct {
	// entries 是顶层 JSON 对象的原始键值，未知键也保留在其中。
	entries map[string]json.RawMessage
	// content 是文件的原始字节，用于生成 .bak 与失败回滚。
	content []byte
	// existed 表示读取时文件是否真实存在（不存在时按空对象处理）。
	existed bool
}

// readState 读取并解析 daemon.json；文件不存在视为空对象，非法 JSON 返回 ErrReadFailed。
func (s *Store) readState() (fileState, error) {
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fileState{entries: map[string]json.RawMessage{}}, nil
		}
		return fileState{}, fmt.Errorf("%w: 读取 %s 失败: %v", ErrReadFailed, s.path, err)
	}
	entries := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &entries); err != nil {
		return fileState{}, fmt.Errorf("%w: 解析 %s 失败: %v", ErrReadFailed, s.path, err)
	}
	// JSON null 会解码为 nil map，统一转换为可写入的空 map。
	if entries == nil {
		entries = map[string]json.RawMessage{}
	}
	return fileState{entries: entries, content: data, existed: true}, nil
}

// settingsFromMap 从原始键值中提取白名单配置；白名单键类型非法时返回 ErrReadFailed。
func settingsFromMap(entries map[string]json.RawMessage) (Settings, error) {
	// RegistryMirrors 初始化为空切片而非 nil，保证对外 JSON 始终输出 []。
	settings := Settings{RegistryMirrors: []string{}}
	if raw, ok := entries[keyRegistryMirrors]; ok {
		var mirrors []string
		if err := json.Unmarshal(raw, &mirrors); err != nil {
			return Settings{}, fmt.Errorf("%w: 解析 %s 失败: %v", ErrReadFailed, keyRegistryMirrors, err)
		}
		if mirrors != nil {
			settings.RegistryMirrors = mirrors
		}
	}
	if raw, ok := entries[keyProxies]; ok {
		var proxies Proxies
		if err := json.Unmarshal(raw, &proxies); err != nil {
			return Settings{}, fmt.Errorf("%w: 解析 %s 失败: %v", ErrReadFailed, keyProxies, err)
		}
		settings.Proxies = proxies
	}
	if raw, ok := entries[keyDataRoot]; ok {
		var dataRoot string
		if err := json.Unmarshal(raw, &dataRoot); err != nil {
			return Settings{}, fmt.Errorf("%w: 解析 %s 失败: %v", ErrReadFailed, keyDataRoot, err)
		}
		settings.DataRoot = dataRoot
	}
	if raw, ok := entries[keyLiveRestore]; ok {
		var liveRestore bool
		if err := json.Unmarshal(raw, &liveRestore); err != nil {
			return Settings{}, fmt.Errorf("%w: 解析 %s 失败: %v", ErrReadFailed, keyLiveRestore, err)
		}
		settings.LiveRestore = liveRestore
	}
	return settings, nil
}

// status 调用 systemctl is-active docker 计算服务状态；命令失败按未激活处理且不报错。
func (s *Store) status(ctx context.Context) Status {
	out, err := s.commandRunner().Run(ctx, "systemctl", "is-active", "docker")
	if err != nil {
		return Status{}
	}
	return Status{Active: strings.TrimSpace(string(out)) == "active"}
}

// Get 读取当前白名单配置与 docker 运行状态。
// daemon.json 不存在时返回空配置（不报错）；读取/解析失败返回 ErrReadFailed。
func (s *Store) Get(ctx context.Context) (Settings, Status, error) {
	state, err := s.readState()
	if err != nil {
		return Settings{}, Status{}, err
	}
	settings, err := settingsFromMap(state.entries)
	if err != nil {
		return Settings{}, Status{}, err
	}
	return settings, s.status(ctx), nil
}

// validatePatch 校验补丁中的每个非 nil 字段；任何不合法值都返回 ErrInvalid。
func validatePatch(p Patch) error {
	if p.RegistryMirrors != nil {
		if len(*p.RegistryMirrors) > maxRegistryMirrors {
			return fmt.Errorf("%w: registryMirrors 最多 %d 项", ErrInvalid, maxRegistryMirrors)
		}
		for _, mirror := range *p.RegistryMirrors {
			if err := validateHTTPURL(mirror, "registryMirrors"); err != nil {
				return err
			}
		}
	}
	if p.Proxies != nil {
		if err := validateProxyURL(p.Proxies.HTTPProxy, "proxies.http-proxy"); err != nil {
			return err
		}
		if err := validateProxyURL(p.Proxies.HTTPSProxy, "proxies.https-proxy"); err != nil {
			return err
		}
		// no-proxy 允许为空或主机列表，但不能包含空白或控制字符。
		for _, r := range p.Proxies.NoProxy {
			if unicode.IsSpace(r) || unicode.IsControl(r) {
				return fmt.Errorf("%w: proxies.no-proxy 不能包含空白或控制字符", ErrInvalid)
			}
		}
	}
	if p.DataRoot != nil {
		if err := validateDataRoot(*p.DataRoot); err != nil {
			return err
		}
	}
	return nil
}

// validateHTTPURL 要求镜像源是带 host 的 http/https URL，且不含空白或控制字符。
func validateHTTPURL(raw, field string) error {
	// url.Parse 会接受路径中的普通空格（如 "https://host/a b"），因此需先显式拒绝空白与控制字符。
	for _, r := range raw {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return fmt.Errorf("%w: %s 不能包含空白或控制字符", ErrInvalid, field)
		}
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%w: %s 非法 URL: %v", ErrInvalid, field, err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if (scheme != "http" && scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("%w: %s 必须是带 host 的 http/https URL", ErrInvalid, field)
	}
	return nil
}

// validateProxyURL 校验代理 URL：允许为空，非空时必须是带 host 的 http/https/socks5 URL。
func validateProxyURL(raw, field string) error {
	if raw == "" {
		return nil
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%w: %s 非法 URL: %v", ErrInvalid, field, err)
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https", "socks5":
	default:
		return fmt.Errorf("%w: %s 仅支持 http/https/socks5 URL", ErrInvalid, field)
	}
	if parsed.Host == "" {
		return fmt.Errorf("%w: %s 必须包含 host", ErrInvalid, field)
	}
	return nil
}

// validateDataRoot 要求数据根目录为非空、已规范化、不含控制字符且不含 .. 的绝对路径。
func validateDataRoot(raw string) error {
	if raw == "" {
		return fmt.Errorf("%w: dataRoot 不能为空", ErrInvalid)
	}
	// 控制字符（含换行、制表符等）不允许出现在路径中，避免写入异常配置。
	for _, r := range raw {
		if unicode.IsControl(r) {
			return fmt.Errorf("%w: dataRoot 不能包含控制字符", ErrInvalid)
		}
	}
	if !filepath.IsAbs(raw) {
		return fmt.Errorf("%w: dataRoot 必须是绝对路径", ErrInvalid)
	}
	if filepath.Clean(raw) != raw {
		return fmt.Errorf("%w: dataRoot 必须是规范化路径", ErrInvalid)
	}
	for _, segment := range strings.Split(filepath.ToSlash(raw), "/") {
		if segment == ".." {
			return fmt.Errorf("%w: dataRoot 不能包含 ..", ErrInvalid)
		}
	}
	return nil
}

// daemonProxies 是写入 daemon.json 时使用的代理结构，只输出非空子键。
type daemonProxies struct {
	// HTTPProxy 是 HTTP 代理地址。
	HTTPProxy string `json:"http-proxy,omitempty"`
	// HTTPSProxy 是 HTTPS 代理地址。
	HTTPSProxy string `json:"https-proxy,omitempty"`
	// NoProxy 是不走代理的主机列表。
	NoProxy string `json:"no-proxy,omitempty"`
}

// applyPatch 把补丁应用到原始键值映射：空值删除键，其余按 daemon.json 键名写入。
// 未涉及的键（包括未知键）保持原样。
func applyPatch(entries map[string]json.RawMessage, p Patch) error {
	if p.RegistryMirrors != nil {
		if len(*p.RegistryMirrors) == 0 {
			delete(entries, keyRegistryMirrors)
		} else {
			encoded, err := json.Marshal(*p.RegistryMirrors)
			if err != nil {
				return err
			}
			entries[keyRegistryMirrors] = encoded
		}
	}
	if p.Proxies != nil {
		proxies := daemonProxies{
			HTTPProxy:  p.Proxies.HTTPProxy,
			HTTPSProxy: p.Proxies.HTTPSProxy,
			NoProxy:    p.Proxies.NoProxy,
		}
		if proxies.HTTPProxy == "" && proxies.HTTPSProxy == "" && proxies.NoProxy == "" {
			delete(entries, keyProxies)
		} else {
			encoded, err := json.Marshal(proxies)
			if err != nil {
				return err
			}
			entries[keyProxies] = encoded
		}
	}
	if p.DataRoot != nil {
		encoded, err := json.Marshal(*p.DataRoot)
		if err != nil {
			return err
		}
		entries[keyDataRoot] = encoded
	}
	if p.LiveRestore != nil {
		if *p.LiveRestore {
			entries[keyLiveRestore] = json.RawMessage("true")
		} else {
			entries[keyLiveRestore] = json.RawMessage("false")
		}
	}
	return nil
}

// settingsEqual 按语义比较两份配置；镜像源顺序不同视为变化。
func settingsEqual(a, b Settings) bool {
	return slices.Equal(a.RegistryMirrors, b.RegistryMirrors) &&
		a.Proxies == b.Proxies &&
		a.DataRoot == b.DataRoot &&
		a.LiveRestore == b.LiveRestore
}

// writeAtomically 以同目录临时文件 + chmod + fsync + rename 的方式原子写入文件。
func writeAtomically(path string, content []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	// 任一步骤失败时清理临时文件，避免遗留脏文件。
	done := false
	defer func() {
		if !done {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(content); err != nil {
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	done = true
	return nil
}

// rollback 在重启失败后恢复旧文件；原来不存在则删除新建文件。
func (s *Store) rollback(old fileState) error {
	if !old.existed {
		if err := os.Remove(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return writeAtomically(s.path, old.content, 0o644)
}

// Patch 校验并部分更新 daemon.json。
// 语义无变化时直接返回 changed=false，不写文件、不备份、不重启 docker，
// 但会只读查询 is-active 以返回与 GET 一致的真实状态；
// 有变化时备份 .bak、原子写入并重启 docker，重启失败则回滚文件并尽力重新启动 docker，
// 无论恢复是否成功都返回 ErrRestartFailed（因为请求的修改未生效）。
func (s *Store) Patch(ctx context.Context, p Patch) (settings Settings, status Status, changed bool, err error) {
	// 参数校验必须先于任何文件读写，且无需持锁。
	if err := validatePatch(p); err != nil {
		return Settings{}, Status{}, false, err
	}
	// 串行化读-改-写、备份与重启，避免并发 Patch 互相覆盖或交错写 .bak。
	s.mu.Lock()
	defer s.mu.Unlock()

	old, err := s.readState()
	if err != nil {
		return Settings{}, Status{}, false, err
	}
	before, err := settingsFromMap(old.entries)
	if err != nil {
		return Settings{}, Status{}, false, err
	}
	if err := applyPatch(old.entries, p); err != nil {
		return Settings{}, Status{}, false, fmt.Errorf("%w: 生成配置失败: %v", ErrApplyFailed, err)
	}
	after, err := settingsFromMap(old.entries)
	if err != nil {
		return Settings{}, Status{}, false, err
	}
	// 语义比较相同则视为无变化：不写文件、不备份、不重启 docker，仅只读查询服务状态。
	if settingsEqual(before, after) {
		return before, s.status(ctx), false, nil
	}

	newContent, err := json.MarshalIndent(old.entries, "", "  ")
	if err != nil {
		return Settings{}, Status{}, false, fmt.Errorf("%w: 序列化配置失败: %v", ErrApplyFailed, err)
	}
	newContent = append(newContent, '\n')

	// 仅当原文件存在时写 .bak，内容为原文件原始字节。
	if old.existed {
		if err := os.WriteFile(s.path+".bak", old.content, 0o644); err != nil {
			return Settings{}, Status{}, false, fmt.Errorf("%w: 写入备份失败: %v", ErrApplyFailed, err)
		}
	}
	if err := writeAtomically(s.path, newContent, 0o644); err != nil {
		return Settings{}, Status{}, false, fmt.Errorf("%w: 写入 %s 失败: %v", ErrApplyFailed, s.path, err)
	}

	if _, restartErr := s.commandRunner().Run(ctx, "systemctl", "restart", "docker"); restartErr != nil {
		if rbErr := s.rollback(old); rbErr != nil {
			return Settings{}, Status{}, false, fmt.Errorf("%w: %v（回滚失败: %v）", ErrRestartFailed, restartErr, rbErr)
		}
		// 文件已恢复旧配置，但失败的 restart 可能已把 docker 停掉；
		// 尽力执行 systemctl start docker 恢复服务（同一 runner 与 ctx）。
		if _, startErr := s.commandRunner().Run(ctx, "systemctl", "start", "docker"); startErr != nil {
			return Settings{}, Status{}, false, fmt.Errorf("%w: %v（已恢复旧配置，但重新启动 docker 失败: %v）", ErrRestartFailed, restartErr, startErr)
		}
		// 恢复成功仍返回错误：请求的新配置未生效，调用方应告知保存失败。
		return Settings{}, Status{}, false, fmt.Errorf("%w: %v（已恢复旧配置并已启动 docker）", ErrRestartFailed, restartErr)
	}
	return after, s.status(ctx), true, nil
}
