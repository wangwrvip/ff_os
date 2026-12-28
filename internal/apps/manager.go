package apps

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"ffos/internal/auth"
)

// ErrDockerUnavailable 表示应用声明了 docker 权限，但宿主机缺少 docker 组
// 或 /var/run/docker.sock 不可用（不存在或不是 socket）；HTTP 层映射为 409 APP_DOCKER_UNAVAILABLE。
var ErrDockerUnavailable = errors.New("docker permission unavailable")

// ErrRootUnavailable 表示应用声明了 root 权限，但宿主机不满足 root 运行前置条件
// （如 /dev/net/tun 不存在或不可访问）；HTTP 层映射为 409 APP_ROOT_UNAVAILABLE。
var ErrRootUnavailable = errors.New("root permission unavailable")

const (
	// dockerGroupName 是声明 docker 权限的应用运行用户需要加入的系统组。
	dockerGroupName = "docker"
	// dockerSocketPath 是宿主机 Docker daemon 监听的 Unix socket 路径。
	dockerSocketPath = "/var/run/docker.sock"
	// tunDevicePath 是 Linux TUN 字符设备路径，root 权限应用安装前必须可打开并创建 TUN 设备。
	tunDevicePath = "/dev/net/tun"
)

// ManagerOptions 配置应用管理器；零值目录使用系统默认路径。
type ManagerOptions struct {
	DB      *sql.DB
	AppsDir string
	DataDir string
	RunDir  string
	UnitDir string
	// AppPublicKey 是应用安装授权校验使用的 Ed25519 公钥（Base64 原始 32 字节）；
	// 为空表示未配置，安装入口拒绝并返回 ErrAppKeyUnconfigured。
	AppPublicKey string
	Lifecycle    Lifecycle
	Runner       Runner
	Now          func() time.Time
	// DockerPrereq 检查宿主机是否满足 docker 权限前置条件（docker 组存在且 docker socket 可用）；
	// 为空时使用 defaultDockerPrereq。测试可注入替身以隔离宿主机环境。
	DockerPrereq func() error
	// RootPrereq 检查宿主机是否满足 root 权限前置条件（/dev/net/tun 可访问等）；
	// 为空时使用 defaultRootPrereq。测试可注入替身以隔离宿主机环境。
	RootPrereq func() error
}

// AppView 是返回给管理界面的应用视图。
type AppView struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Version        string  `json:"version"`
	Description    string  `json:"description"`
	Icon           string  `json:"icon"`
	Publisher      string  `json:"publisher"`
	Homepage       string  `json:"homepage,omitempty"`
	Entry          Entry   `json:"entry"`
	Status         string  `json:"status"`
	Autostart      bool    `json:"autostart"`
	AllowedUserIDs []int64 `json:"allowedUserIds"`
}

// IconPath 解析应用图标的绝对磁盘路径，并校验调用用户是否有权访问该应用。
// 规则：
// - 管理员可访问任意已安装应用；普通用户需要 app_access 授权记录；
// - 图标路径来自 manifest.icon（相对安装目录），解析符号链接后必须仍位于应用安装目录内；
// - 图标缺失、非常规文件或路径逃逸返回 ErrNotFound（HTTP 404）。
// 参数 userID/role 为当前会话身份；id 为应用 id。返回可读取的图标文件路径或错误。
func (m *Manager) IconPath(ctx context.Context, userID int64, role, id string) (string, error) {
	_, manifest, err := m.loadApp(ctx, id)
	if err != nil {
		return "", err
	}
	if role != auth.RoleAdmin {
		var count int
		if err := m.db.QueryRowContext(ctx,
			`SELECT count(*) FROM app_access WHERE app_id = ? AND user_id = ?`, id, userID).Scan(&count); err != nil {
			return "", err
		}
		if count == 0 {
			return "", ErrForbidden
		}
	}
	installDir := filepath.Join(m.appsDir, id)
	installRoot, err := filepath.EvalSymlinks(installDir)
	if err != nil {
		return "", fmt.Errorf("%w: app files missing", ErrNotFound)
	}
	installRoot = filepath.Clean(installRoot)
	rel := manifest.Icon
	if rel == "" || filepath.IsAbs(rel) || strings.ContainsRune(rel, 0) || strings.Contains(rel, "\\") {
		return "", fmt.Errorf("%w: invalid icon path", ErrNotFound)
	}
	candidate := filepath.Join(installRoot, filepath.FromSlash(rel))
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil || !withinAppDir(installRoot, resolved) {
		return "", fmt.Errorf("%w: icon missing", ErrNotFound)
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("%w: icon missing", ErrNotFound)
	}
	return resolved, nil
}

// withinAppDir 判断 target 是否等于或位于 root 内（均为清理后的绝对路径）。
func withinAppDir(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// Target 是统一网关路由所需的解析结果；Kind 为 static|unix|tcp。
type Target struct {
	ID           string
	Kind         string
	UpstreamAddr string
	UIDir        string
}

// Manager 管理应用包安装、生命周期、授权与上游目标解析。
type Manager struct {
	db           *sql.DB
	appsDir      string
	dataDir      string
	runDir       string
	unitDir      string
	appPublicKey ed25519.PublicKey
	lifecycle    Lifecycle
	runner       Runner
	now          func() time.Time
	// dockerPrereq 是 docker 权限安装前置校验函数，构造时默认为 defaultDockerPrereq。
	dockerPrereq func() error
	// rootPrereq 是 root 权限安装前置校验函数，构造时默认为 defaultRootPrereq。
	rootPrereq func() error
}

// defaultDockerPrereq 检查 docker 权限的宿主机前置条件：
// docker 系统组必须存在，且 /var/run/docker.sock 必须存在并且是 Unix socket。
// 任一条件不满足返回包装 ErrDockerUnavailable 的错误，阻止声明 docker 权限的应用安装。
func defaultDockerPrereq() error {
	if _, err := user.LookupGroup(dockerGroupName); err != nil {
		return fmt.Errorf("%w: docker group not found: %v", ErrDockerUnavailable, err)
	}
	info, err := os.Stat(dockerSocketPath)
	if err != nil {
		return fmt.Errorf("%w: docker socket unavailable: %v", ErrDockerUnavailable, err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("%w: %s is not a socket", ErrDockerUnavailable, dockerSocketPath)
	}
	return nil
}

// defaultRootPrereq 检查 root 权限的宿主机前置条件：/dev/net/tun 必须存在且当前
// ffos 进程确实能够打开它并执行 TUNSETIFF 创建 TUN 设备（仅 stat 存在不能证明具备
// root/CAP_NET_ADMIN 权限）。不满足返回包装 ErrRootUnavailable 的错误，阻止声明
// root 权限的应用安装。
func defaultRootPrereq() error {
	return checkTunPrereq(tunDevicePath)
}

// checkTunPrereq 验证指定 TUN 设备节点可打开且可创建 TUN 设备：
// 打开设备后以空接口名 + IFF_TUN|IFF_NO_PI 执行 TUNSETIFF，由内核分配临时 tun%d，
// 随后关闭 fd（关闭即销毁该临时接口），不留下持久设备。失败返回包装 ErrRootUnavailable 的错误。
func checkTunPrereq(devicePath string) error {
	f, err := os.OpenFile(devicePath, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("%w: %s is not accessible: %v", ErrRootUnavailable, devicePath, err)
	}
	defer f.Close()
	ifr, err := unix.NewIfreq("")
	if err != nil {
		return fmt.Errorf("%w: build TUN ioctl request: %v", ErrRootUnavailable, err)
	}
	ifr.SetUint16(uint16(unix.IFF_TUN | unix.IFF_NO_PI))
	if err := unix.IoctlIfreq(int(f.Fd()), unix.TUNSETIFF, ifr); err != nil {
		return fmt.Errorf("%w: cannot create TUN device on %s (root or CAP_NET_ADMIN required): %v", ErrRootUnavailable, devicePath, err)
	}
	return nil
}

// NewManager 构造应用管理器并填充默认目录/依赖。
func NewManager(opts ManagerOptions) *Manager {
	appsDir := opts.AppsDir
	if appsDir == "" {
		appsDir = "/opt/ffos/apps"
	}
	dataDir := opts.DataDir
	if dataDir == "" {
		dataDir = "/var/lib/ffos"
	}
	runDir := opts.RunDir
	if runDir == "" {
		runDir = "/run/ffos"
	}
	unitDir := opts.UnitDir
	if unitDir == "" {
		unitDir = "/etc/systemd/system"
	}
	runner := opts.Runner
	if runner == nil {
		runner = OSRunner{}
	}
	lifecycle := opts.Lifecycle
	if lifecycle == nil {
		lifecycle = NewSystemdLifecycle(runner)
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	dockerPrereq := opts.DockerPrereq
	if dockerPrereq == nil {
		dockerPrereq = defaultDockerPrereq
	}
	rootPrereq := opts.RootPrereq
	if rootPrereq == nil {
		rootPrereq = defaultRootPrereq
	}
	var appPublicKey ed25519.PublicKey
	if opts.AppPublicKey != "" {
		// 非法公钥在配置加载阶段已报错；直接构造 Manager 时按未配置处理，安装入口 fail-closed。
		if pub, err := DecodeAppPublicKey(opts.AppPublicKey); err == nil {
			appPublicKey = pub
		}
	}
	return &Manager{
		db:           opts.DB,
		appsDir:      appsDir,
		dataDir:      dataDir,
		runDir:       runDir,
		unitDir:      unitDir,
		appPublicKey: appPublicKey,
		lifecycle:    lifecycle,
		runner:       runner,
		now:          now,
		dockerPrereq: dockerPrereq,
		rootPrereq:   rootPrereq,
	}
}

// unitName 返回应用对应的 systemd 单元名。
func unitName(id string) string {
	return "ffos-app-" + id + ".service"
}

// appUserName 生成专用系统用户名：ffos-app-<前15位 [a-z0-9-] 字符>-<sha256(id)前6位hex>。
// 前缀截断到 15 位，使总长度不超过 Linux useradd 常用的 32 字符上限（10+15+1+6=32）；
// 唯一性由 id 的 sha256 前 6 位保证。
func appUserName(id string) string {
	var b strings.Builder
	for _, r := range id {
		if b.Len() >= 15 {
			break
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		}
	}
	prefix := b.String()
	if prefix == "" {
		prefix = "app"
	}
	sum := sha256.Sum256([]byte(id))
	return fmt.Sprintf("ffos-app-%s-%s", prefix, hex.EncodeToString(sum[:])[:6])
}

// appRow 是 apps 表的一行查询结果。
type appRow struct {
	id           string
	name         string
	version      string
	manifestJSON string
	upstreamKind string
	upstreamAddr string
	autostart    bool
	createdBy    sql.NullInt64
}

// loadApp 查询应用行并解析 manifest；不存在返回 ErrNotFound。
func (m *Manager) loadApp(ctx context.Context, id string) (appRow, Manifest, error) {
	var row appRow
	var autostart int
	err := m.db.QueryRowContext(ctx,
		`SELECT id, name, version, manifest_json, upstream_kind, upstream_addr, autostart, created_by
		 FROM apps WHERE id = ?`, id).
		Scan(&row.id, &row.name, &row.version, &row.manifestJSON, &row.upstreamKind, &row.upstreamAddr, &autostart, &row.createdBy)
	if errors.Is(err, sql.ErrNoRows) {
		return appRow{}, Manifest{}, ErrNotFound
	}
	if err != nil {
		return appRow{}, Manifest{}, err
	}
	row.autostart = autostart != 0
	var manifest Manifest
	if err := json.Unmarshal([]byte(row.manifestJSON), &manifest); err != nil {
		return appRow{}, Manifest{}, fmt.Errorf("parse stored manifest %s: %w", id, err)
	}
	if manifest.Entry.Path == "" {
		manifest.Entry.Path = "/"
	}
	return row, manifest, nil
}

// ensureDir 创建目录并显式设为指定权限（MkdirAll 对已存在目录不修改权限）。
// 用于修复历史遗留或手工创建的过紧目录权限，保证服务应用专用用户可遍历。
func ensureDir(path string, mode os.FileMode) error {
	if err := os.MkdirAll(path, mode); err != nil {
		return err
	}
	return os.Chmod(path, mode)
}

// hasPermission 判断 manifest 是否声明了指定权限；权限集合由 manifest 校验保证已去重。
func hasPermission(manifest Manifest, permission string) bool {
	for _, p := range manifest.Permissions {
		if p == permission {
			return true
		}
	}
	return false
}

// checkPermissions 在安装副作用产生前校验 manifest 声明的特权权限在宿主机是否可用。
// docker 权限调用 Manager.dockerPrereq；root 权限调用 Manager.rootPrereq。
// 任一失败直接返回其错误（通常为 ErrDockerUnavailable 或 ErrRootUnavailable），由调用方中止安装。
func (m *Manager) checkPermissions(manifest Manifest) error {
	if hasPermission(manifest, PermissionDocker) {
		if err := m.dockerPrereq(); err != nil {
			return err
		}
	}
	if hasPermission(manifest, PermissionRoot) {
		if err := m.rootPrereq(); err != nil {
			return err
		}
	}
	return nil
}

// Install 安装应用包：安全解压到临时目录 → 计算上游 → 创建目录/用户/unit → 启停 → 写数据库。
// 任一环节失败都会回滚已创建的目录、unit、系统用户与数据库记录。
func (m *Manager) Install(ctx context.Context, r io.Reader, installedBy int64) (AppView, error) {
	// 父目录必须对应用专用用户可遍历（0755）；已有过紧权限（历史版本/手工目录）在此修复。
	if err := ensureDir(m.appsDir, 0o755); err != nil {
		return AppView{}, fmt.Errorf("create apps dir: %w", err)
	}
	tempDir, err := os.MkdirTemp(m.appsDir, ".tmp-")
	if err != nil {
		return AppView{}, fmt.Errorf("create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tempDir) }()

	manifest, err := ExtractPackage(r, MaxPackageBytes, tempDir)
	if err != nil {
		return AppView{}, err
	}
	// 安装准入授权：必须在创建安装目录/用户/unit/DB 记录前完成离线验签；
	// 校验失败由外层 defer 清理临时目录，不产生任何安装副作用。
	if len(m.appPublicKey) != ed25519.PublicKeySize {
		return AppView{}, ErrAppKeyUnconfigured
	}
	if err := VerifyAppKeyDir(tempDir, manifest, m.appPublicKey); err != nil {
		return AppView{}, err
	}
	// 特权权限前置校验：必须在创建安装目录/用户/unit/DB 记录前完成，
	// 失败（如宿主机缺少 docker 组或 socket）时不产生任何安装副作用。
	if err := m.checkPermissions(manifest); err != nil {
		return AppView{}, err
	}
	id := manifest.ID
	installDir := filepath.Join(m.appsDir, id)

	// 校验 id 不存在（数据库与安装目录均检查）。
	var exists int
	if err := m.db.QueryRowContext(ctx, `SELECT count(*) FROM apps WHERE id = ?`, id).Scan(&exists); err != nil {
		return AppView{}, err
	}
	if exists > 0 {
		return AppView{}, ErrAlreadyExists
	}
	if _, err := os.Stat(installDir); err == nil {
		return AppView{}, ErrAlreadyExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return AppView{}, err
	}

	// 计算上游类型与地址。
	kind, addr := "", ""
	portStr := ""
	socketPath := ""
	if manifest.Service != nil {
		kind = manifest.Service.Upstream.Kind
		if kind == "" {
			kind = "unix"
		}
		switch kind {
		case "unix":
			socketPath = filepath.Join(m.runDir, "apps", id, "app.sock")
			addr = socketPath
		case "tcp":
			ln, listenErr := net.Listen("tcp", "127.0.0.1:0")
			if listenErr != nil {
				return AppView{}, fmt.Errorf("allocate tcp port: %w", listenErr)
			}
			port := ln.Addr().(*net.TCPAddr).Port
			_ = ln.Close()
			addr = fmt.Sprintf("127.0.0.1:%d", port)
			portStr = strconv.Itoa(port)
		default:
			return AppView{}, fmt.Errorf("%w: unsupported upstream kind %q", ErrInvalid, kind)
		}
	}

	dataPath := filepath.Join(m.dataDir, "apps", id)
	configPath := filepath.Join(dataPath, "config")
	runPath := filepath.Join(m.runDir, "apps", id)
	pathUnit := filepath.Join(m.unitDir, unitName(id))
	username := appUserName(id)

	// 回滚状态：按创建顺序记录，失败时逆序清理。
	var (
		installCreated bool
		dataCreated    bool
		runCreated     bool
		unitCreated    bool
		userCreated    bool
		committed      bool
	)
	rollback := func() {
		bg := context.Background()
		if unitCreated {
			_ = m.lifecycle.Stop(bg, unitName(id))
			_ = m.lifecycle.Disable(bg, unitName(id))
			_ = os.Remove(pathUnit)
			_ = m.lifecycle.DaemonReload(bg)
		}
		if userCreated {
			_, _ = m.runner.Run(bg, "userdel", username)
		}
		if installCreated {
			_ = os.RemoveAll(installDir)
		}
		if dataCreated {
			_ = os.RemoveAll(dataPath)
		}
		if runCreated {
			_ = os.RemoveAll(runPath)
		}
	}
	defer func() {
		if !committed {
			rollback()
		}
	}()

	// 把解压好的临时目录原子移动到最终安装目录（同一 AppsDir 文件系统内）。
	if err := os.Rename(tempDir, installDir); err != nil {
		return AppView{}, fmt.Errorf("move app files: %w", err)
	}
	installCreated = true
	// os.MkdirTemp 默认 0700，必须放宽为 0755，否则 systemd 以专用用户启动时 WorkingDirectory/ExecStart 不可访问。
	if err := ensureDir(installDir, 0o755); err != nil {
		return AppView{}, fmt.Errorf("chmod install dir: %w", err)
	}

	if manifest.Service != nil {
		// 数据根、数据 apps 父目录、运行根与运行 apps 父目录必须对专用用户可遍历（0755）；
		// 应用自身数据目录保持 0700 并 chown 给专用用户。
		if err := ensureDir(m.dataDir, 0o755); err != nil {
			return AppView{}, fmt.Errorf("chmod data root: %w", err)
		}
		if err := ensureDir(filepath.Join(m.dataDir, "apps"), 0o755); err != nil {
			return AppView{}, fmt.Errorf("create data apps dir: %w", err)
		}
		if err := ensureDir(m.runDir, 0o755); err != nil {
			return AppView{}, fmt.Errorf("chmod run root: %w", err)
		}
		if err := ensureDir(filepath.Join(m.runDir, "apps"), 0o755); err != nil {
			return AppView{}, fmt.Errorf("create run apps dir: %w", err)
		}
		// 记录数据目录是否在本次安装前已存在：卸载默认保留数据，重装失败回滚时不得删除既有数据。
		_, statErr := os.Stat(dataPath)
		dataExisted := statErr == nil
		if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
			return AppView{}, fmt.Errorf("stat data dir: %w", statErr)
		}
		if err := ensureDir(dataPath, 0o700); err != nil {
			return AppView{}, fmt.Errorf("create data dir: %w", err)
		}
		dataCreated = !dataExisted
		if err := ensureDir(configPath, 0o700); err != nil {
			return AppView{}, fmt.Errorf("create config dir: %w", err)
		}
		if err := ensureDir(runPath, 0o755); err != nil {
			return AppView{}, fmt.Errorf("create run dir: %w", err)
		}
		runCreated = true
		if _, err := m.runner.Run(ctx, "useradd", "--system", "--no-create-home", "--shell", "/usr/sbin/nologin", username); err != nil {
			// 若用户已存在（例如上次卸载未清理用户），通过 id 确认后继续复用，回滚时也不删除既有用户。
			if _, idErr := m.runner.Run(ctx, "id", "-u", username); idErr != nil {
				return AppView{}, fmt.Errorf("create app user: %w", err)
			}
		} else {
			userCreated = true
		}
		if _, err := m.runner.Run(ctx, "chown", "-R", username, dataPath); err != nil {
			return AppView{}, fmt.Errorf("chown app data: %w", err)
		}
		// 运行目录用于存放应用 Unix socket，必须归属专用用户，否则 systemd 以非特权用户启动时无法创建 socket。
		if _, err := m.runner.Run(ctx, "chown", "-R", username, runPath); err != nil {
			return AppView{}, fmt.Errorf("chown app run dir: %w", err)
		}
		unitContent, err := renderUnit(manifest, installDir, dataPath, configPath, socketPath, portStr, username)
		if err != nil {
			return AppView{}, err
		}
		if err := os.MkdirAll(m.unitDir, 0o755); err != nil {
			return AppView{}, fmt.Errorf("create unit dir: %w", err)
		}
		if err := os.WriteFile(pathUnit, []byte(unitContent), 0o644); err != nil {
			return AppView{}, fmt.Errorf("write unit file: %w", err)
		}
		unitCreated = true
		uname := unitName(id)
		if err := m.lifecycle.DaemonReload(ctx); err != nil {
			return AppView{}, fmt.Errorf("daemon reload: %w", err)
		}
		if err := m.lifecycle.Enable(ctx, uname); err != nil {
			return AppView{}, fmt.Errorf("enable unit: %w", err)
		}
		if err := m.lifecycle.Start(ctx, uname); err != nil {
			return AppView{}, fmt.Errorf("start unit: %w", err)
		}
	}

	// created_by 仅在用户存在时写入，避免测试/异常调用破坏外键约束。
	var createdBy any
	if installedBy > 0 {
		var count int
		if err := m.db.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE id = ?`, installedBy).Scan(&count); err == nil && count > 0 {
			createdBy = installedBy
		}
	}
	manifestJSON, err := json.Marshal(manifest)
	if err != nil {
		return AppView{}, err
	}
	if _, err := m.db.ExecContext(ctx,
		`INSERT INTO apps (id, name, version, manifest_json, upstream_kind, upstream_addr, installed_at, autostart, created_by)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?)`,
		id, manifest.Name, manifest.Version, string(manifestJSON), kind, addr, m.now().Unix(), createdBy); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return AppView{}, ErrAlreadyExists
		}
		return AppView{}, fmt.Errorf("insert app row: %w", err)
	}
	committed = true

	status := "static"
	if manifest.Service != nil {
		status = "running"
	}
	return AppView{
		ID:             id,
		Name:           manifest.Name,
		Version:        manifest.Version,
		Description:    manifest.Description,
		Icon:           manifest.Icon,
		Publisher:      manifest.Publisher,
		Homepage:       manifest.Homepage,
		Entry:          manifest.Entry,
		Status:         status,
		Autostart:      true,
		AllowedUserIDs: []int64{},
	}, nil
}

// renderUnit 生成 systemd unit 内容：替换命令参数中的环境变量占位符，
// 并把 command[0] 拼成安装目录下的绝对路径（systemd ExecStart 要求绝对路径）。
func renderUnit(manifest Manifest, installDir, dataPath, configPath, socketPath, portStr, username string) (string, error) {
	if manifest.Service == nil {
		return "", ErrNoService
	}
	replacements := map[string]string{
		"${FFOS_APP_ID}":         manifest.ID,
		"${FFOS_APP_PORT}":       portStr,
		"${FFOS_APP_SOCKET}":     socketPath,
		"${FFOS_APP_DATA_DIR}":   dataPath,
		"${FFOS_APP_CONFIG_DIR}": configPath,
	}
	args := make([]string, 0, len(manifest.Service.Command))
	for i, arg := range manifest.Service.Command {
		replaced := arg
		for placeholder, value := range replacements {
			replaced = strings.ReplaceAll(replaced, placeholder, value)
		}
		if i == 0 {
			replaced = filepath.Join(installDir, replaced)
		}
		args = append(args, replaced)
	}
	var b strings.Builder
	b.WriteString("[Unit]\n")
	b.WriteString("Description=ffos app " + manifest.ID + "\n")
	// 声明 docker 权限的服务应用需等待 docker.service 就绪，确保启动时 daemon socket 可用。
	if hasPermission(manifest, PermissionDocker) {
		b.WriteString("After=network.target docker.service\n\n")
	} else {
		b.WriteString("After=network.target\n\n")
	}
	b.WriteString("[Service]\n")
	// 声明 root 权限的应用以 root 运行（官方应用或客户特殊需求应用）：不设置 User=，
	// 使其可创建 TUN 设备、配置路由与 DNS；其余应用仍以专用非特权用户运行。
	if !hasPermission(manifest, PermissionRoot) {
		b.WriteString("User=" + username + "\n")
	}
	// 声明 docker 权限时把专用用户加入 docker 附加组，使其可访问 /var/run/docker.sock。
	if hasPermission(manifest, PermissionDocker) {
		b.WriteString("SupplementaryGroups=docker\n")
	}
	b.WriteString("WorkingDirectory=" + installDir + "\n")
	escapedArgs := make([]string, 0, len(args))
	for _, arg := range args {
		escapedArgs = append(escapedArgs, systemdEscapeValue(arg))
	}
	b.WriteString("ExecStart=" + strings.Join(escapedArgs, " ") + "\n")
	b.WriteString("Environment=FFOS_APP_ID=" + systemdEscapeValue(manifest.ID) + "\n")
	b.WriteString("Environment=FFOS_APP_PORT=" + systemdEscapeValue(portStr) + "\n")
	b.WriteString("Environment=FFOS_APP_SOCKET=" + systemdEscapeValue(socketPath) + "\n")
	b.WriteString("Environment=FFOS_APP_DATA_DIR=" + systemdEscapeValue(dataPath) + "\n")
	b.WriteString("Environment=FFOS_APP_CONFIG_DIR=" + systemdEscapeValue(configPath) + "\n")
	b.WriteString("Restart=on-failure\n\n")
	b.WriteString("[Install]\n")
	b.WriteString("WantedBy=multi-user.target\n")
	return b.String(), nil
}

// systemdEscapeValue 按 systemd 单元语法转义单个参数或环境变量值：
// "%" 必须写成 "%%" 防止被当作 specifier 展开；含空白、引号或反斜杠时整体用双引号包裹并转义。
func systemdEscapeValue(value string) string {
	value = strings.ReplaceAll(value, "%", "%%")
	if strings.ContainsAny(value, " \t\r\n\"'\\") {
		value = strings.ReplaceAll(value, "\\", "\\\\")
		value = strings.ReplaceAll(value, "\"", "\\\"")
		return `"` + value + `"`
	}
	return value
}

// List 返回应用列表：管理员看到全部；普通用户仅看到被授权的应用。
func (m *Manager) List(ctx context.Context, userID int64, role string) ([]AppView, error) {
	rows, err := m.db.QueryContext(ctx,
		`SELECT id, name, version, manifest_json, upstream_kind, upstream_addr, autostart FROM apps ORDER BY id`)
	if err != nil {
		return nil, err
	}
	type listRow struct {
		id           string
		name         string
		version      string
		manifestJSON string
		upstreamKind string
		upstreamAddr string
		autostart    bool
	}
	var all []listRow
	for rows.Next() {
		var r listRow
		var autostart int
		if err := rows.Scan(&r.id, &r.name, &r.version, &r.manifestJSON, &r.upstreamKind, &r.upstreamAddr, &autostart); err != nil {
			rows.Close()
			return nil, err
		}
		r.autostart = autostart != 0
		all = append(all, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	// 先关闭 rows 再查 app_access，SQLite 单连接下避免嵌套查询阻塞。
	rows.Close()

	accessRows, err := m.db.QueryContext(ctx, `SELECT app_id, user_id FROM app_access ORDER BY user_id`)
	if err != nil {
		return nil, err
	}
	allowedByApp := make(map[string][]int64)
	for accessRows.Next() {
		var appID string
		var uid int64
		if err := accessRows.Scan(&appID, &uid); err != nil {
			accessRows.Close()
			return nil, err
		}
		allowedByApp[appID] = append(allowedByApp[appID], uid)
	}
	if err := accessRows.Err(); err != nil {
		accessRows.Close()
		return nil, err
	}
	accessRows.Close()

	views := make([]AppView, 0, len(all))
	for _, r := range all {
		var manifest Manifest
		if err := json.Unmarshal([]byte(r.manifestJSON), &manifest); err != nil {
			return nil, fmt.Errorf("parse stored manifest %s: %w", r.id, err)
		}
		if manifest.Entry.Path == "" {
			manifest.Entry.Path = "/"
		}
		allowed := allowedByApp[r.id]
		if allowed == nil {
			allowed = []int64{}
		}
		if role != auth.RoleAdmin {
			authorized := false
			for _, uid := range allowed {
				if uid == userID {
					authorized = true
					break
				}
			}
			if !authorized {
				continue
			}
		}
		status := "static"
		if r.upstreamKind != "" {
			status = "stopped"
			if active, err := m.lifecycle.IsActive(ctx, unitName(r.id)); err == nil && active {
				status = "running"
			}
		}
		views = append(views, AppView{
			ID:             r.id,
			Name:           r.name,
			Version:        r.version,
			Description:    manifest.Description,
			Icon:           manifest.Icon,
			Publisher:      manifest.Publisher,
			Homepage:       manifest.Homepage,
			Entry:          manifest.Entry,
			Status:         status,
			Autostart:      r.autostart,
			AllowedUserIDs: allowed,
		})
	}
	return views, nil
}

// serviceAction 对服务应用执行生命周期动作；静态应用返回 ErrNoService。
func (m *Manager) serviceAction(ctx context.Context, id, actionName string, action func(context.Context, string) error) error {
	row, _, err := m.loadApp(ctx, id)
	if err != nil {
		return err
	}
	if row.upstreamKind == "" {
		return ErrNoService
	}
	if err := action(ctx, unitName(id)); err != nil {
		return fmt.Errorf("%s app %s: %w", actionName, id, err)
	}
	return nil
}

// Start 启动应用服务。
func (m *Manager) Start(ctx context.Context, id string) error {
	return m.serviceAction(ctx, id, "start", m.lifecycle.Start)
}

// Stop 停止应用服务。
func (m *Manager) Stop(ctx context.Context, id string) error {
	return m.serviceAction(ctx, id, "stop", m.lifecycle.Stop)
}

// Restart 重启应用服务。
func (m *Manager) Restart(ctx context.Context, id string) error {
	return m.serviceAction(ctx, id, "restart", m.lifecycle.Restart)
}

// Uninstall 卸载应用：停止并禁用服务、移除 unit 与安装目录、按 deleteData 决定是否删除数据目录。
func (m *Manager) Uninstall(ctx context.Context, id string, deleteData bool) error {
	row, _, err := m.loadApp(ctx, id)
	if err != nil {
		return err
	}
	if row.upstreamKind != "" {
		uname := unitName(id)
		if err := m.lifecycle.Stop(ctx, uname); err != nil {
			return fmt.Errorf("stop app: %w", err)
		}
		if err := m.lifecycle.Disable(ctx, uname); err != nil {
			return fmt.Errorf("disable app: %w", err)
		}
		if err := os.Remove(filepath.Join(m.unitDir, uname)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove unit file: %w", err)
		}
		if err := m.lifecycle.DaemonReload(ctx); err != nil {
			return fmt.Errorf("daemon reload: %w", err)
		}
		_ = os.RemoveAll(filepath.Join(m.runDir, "apps", id))
	}
	if err := os.RemoveAll(filepath.Join(m.appsDir, id)); err != nil {
		return fmt.Errorf("remove install dir: %w", err)
	}
	if deleteData {
		if err := os.RemoveAll(filepath.Join(m.dataDir, "apps", id)); err != nil {
			return fmt.Errorf("remove data dir: %w", err)
		}
	}
	if row.upstreamKind != "" {
		// 删除应用专用系统用户（设计 6.5）：先确认用户存在，避免重复卸载或手工清理时报错。
		username := appUserName(id)
		if _, err := m.runner.Run(ctx, "id", "-u", username); err == nil {
			if _, err := m.runner.Run(ctx, "userdel", username); err != nil {
				return fmt.Errorf("remove app user: %w", err)
			}
		}
	}
	if _, err := m.db.ExecContext(ctx, `DELETE FROM apps WHERE id = ?`, id); err != nil {
		return err
	}
	return nil
}

// UpdateSettings 更新应用自启与授权用户；autostart 对服务应用同步调用 Enable/Disable。
func (m *Manager) UpdateSettings(ctx context.Context, id string, autostart *bool, allowedUserIDs *[]int64) error {
	row, _, err := m.loadApp(ctx, id)
	if err != nil {
		return err
	}
	if autostart != nil && row.upstreamKind != "" {
		uname := unitName(id)
		if *autostart {
			if err := m.lifecycle.Enable(ctx, uname); err != nil {
				return fmt.Errorf("enable app: %w", err)
			}
		} else {
			if err := m.lifecycle.Disable(ctx, uname); err != nil {
				return fmt.Errorf("disable app: %w", err)
			}
		}
	}
	var uniqueUsers []int64
	if allowedUserIDs != nil {
		seen := make(map[int64]bool)
		for _, uid := range *allowedUserIDs {
			if uid <= 0 {
				return fmt.Errorf("%w: invalid user id %d", ErrInvalid, uid)
			}
			if seen[uid] {
				continue
			}
			var count int
			if err := m.db.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE id = ?`, uid).Scan(&count); err != nil {
				return err
			}
			if count == 0 {
				return fmt.Errorf("%w: user %d not found", ErrInvalid, uid)
			}
			seen[uid] = true
			uniqueUsers = append(uniqueUsers, uid)
		}
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if autostart != nil {
		value := 0
		if *autostart {
			value = 1
		}
		if _, err := tx.ExecContext(ctx, `UPDATE apps SET autostart = ? WHERE id = ?`, value, id); err != nil {
			return err
		}
	}
	if allowedUserIDs != nil {
		if _, err := tx.ExecContext(ctx, `DELETE FROM app_access WHERE app_id = ?`, id); err != nil {
			return err
		}
		for _, uid := range uniqueUsers {
			if _, err := tx.ExecContext(ctx, `INSERT INTO app_access (app_id, user_id) VALUES (?, ?)`, id, uid); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// Logs 返回应用最近 lines 行日志；静态应用返回空列表。
func (m *Manager) Logs(ctx context.Context, id string, lines int) ([]string, error) {
	row, _, err := m.loadApp(ctx, id)
	if err != nil {
		return nil, err
	}
	if row.upstreamKind == "" {
		return []string{}, nil
	}
	if lines <= 0 {
		lines = 200
	}
	out, err := m.lifecycle.Logs(ctx, unitName(id), lines)
	if err != nil {
		return nil, err
	}
	out = strings.TrimRight(out, "\n")
	if out == "" {
		return []string{}, nil
	}
	return strings.Split(out, "\n"), nil
}

// Target 解析应用网关目标：校验存在与访问授权（admin 或 app_access），
// 静态应用返回 UI 目录，服务应用返回上游类型与地址。
func (m *Manager) Target(ctx context.Context, userID int64, role, id string) (Target, error) {
	var kind, addr string
	err := m.db.QueryRowContext(ctx, `SELECT upstream_kind, upstream_addr FROM apps WHERE id = ?`, id).Scan(&kind, &addr)
	if errors.Is(err, sql.ErrNoRows) {
		return Target{}, ErrNotFound
	}
	if err != nil {
		return Target{}, err
	}
	if role != auth.RoleAdmin {
		var count int
		if err := m.db.QueryRowContext(ctx,
			`SELECT count(*) FROM app_access WHERE app_id = ? AND user_id = ?`, id, userID).Scan(&count); err != nil {
			return Target{}, err
		}
		if count == 0 {
			return Target{}, ErrForbidden
		}
	}
	if kind == "" {
		return Target{ID: id, Kind: "static", UIDir: filepath.Join(m.appsDir, id, "ui")}, nil
	}
	return Target{ID: id, Kind: kind, UpstreamAddr: addr}, nil
}
