package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// errHostKeyChanged 表示已知主机的公钥与当前服务端公钥不一致（必须拒绝连接）。
var errHostKeyChanged = errors.New("host key changed")

// errHostKeyRejected 表示用户拒绝或超时未确认主机密钥。
var errHostKeyRejected = errors.New("host key rejected")

// errHostKeyAborted 表示等待确认期间连接被取消/关闭。
var errHostKeyAborted = errors.New("host key confirmation aborted")

// HostKeyRecord 是 known_hosts 中持久化的一条主机密钥记录。
// Host/Port 标识目标；Algorithm 为公钥类型；PublicKey 为 base64(公钥 wire 格式)；
// Fingerprint 为 SHA256 指纹；AddedAt 为首次确认的 RFC3339 时间。
type HostKeyRecord struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Algorithm   string `json:"algorithm"`
	PublicKey   string `json:"publicKey"`
	Fingerprint string `json:"fingerprint"`
	AddedAt     string `json:"addedAt"`
}

// HostKeyStore 管理 known_hosts 文件的读取、查询与原子写入（文件权限 0600）。
// 并发访问由 mu 保护；只持久化主机密钥，不保存任何登录凭据。
type HostKeyStore struct {
	mu      sync.Mutex
	path    string
	records map[string]HostKeyRecord
}

// hostKeyID 返回记录键：规范化 host 与 port。
func hostKeyID(host string, port int) string {
	return fmt.Sprintf("%s:%d", host, port)
}

// NewHostKeyStore 准备数据目录并加载已有 known_hosts（不存在视为空）。
// 参数 dataDir 为应用数据目录；返回存储对象或读写/解析错误。
func NewHostKeyStore(dataDir string) (*HostKeyStore, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	s := &HostKeyStore{
		path:    filepath.Join(dataDir, "known_hosts"),
		records: map[string]HostKeyRecord{},
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return nil, fmt.Errorf("read known_hosts: %w", err)
	}
	// 已有文件强制收紧权限为 0600，避免被同组或其他用户读取。
	_ = os.Chmod(s.path, 0o600)
	if len(strings.TrimSpace(string(data))) == 0 {
		return s, nil
	}
	var list []HostKeyRecord
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("parse known_hosts: %w", err)
	}
	for _, rec := range list {
		if rec.Host == "" || rec.Port <= 0 || rec.PublicKey == "" {
			continue
		}
		s.records[hostKeyID(rec.Host, rec.Port)] = rec
	}
	return s, nil
}

// Lookup 查询指定 host:port 的已保存主机密钥记录。
// 返回记录与是否存在；不存在返回零值与 false。
func (s *HostKeyStore) Lookup(host string, port int) (HostKeyRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.records[hostKeyID(host, port)]
	return rec, ok
}

// Add 在用户确认后保存新的主机密钥记录并原子落盘（0600）。
// 若已存在相同公钥记录直接返回；若已存在不同公钥返回 errHostKeyChanged，绝不覆盖。
// 参数 host/port 为目标，key 为服务端公钥；返回保存后的记录或错误。
func (s *HostKeyStore) Add(host string, port int, key ssh.PublicKey) (HostKeyRecord, error) {
	if key == nil {
		return HostKeyRecord{}, errors.New("nil public key")
	}
	pub := base64.StdEncoding.EncodeToString(key.Marshal())
	fp := ssh.FingerprintSHA256(key)
	id := hostKeyID(host, port)

	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.records[id]; ok {
		if existing.PublicKey == pub {
			return existing, nil
		}
		return HostKeyRecord{}, errHostKeyChanged
	}
	rec := HostKeyRecord{
		Host:        host,
		Port:        port,
		Algorithm:   key.Type(),
		PublicKey:   pub,
		Fingerprint: fp,
		AddedAt:     time.Now().UTC().Format(time.RFC3339),
	}
	// 复制当前记录集用于持久化；写入失败不污染内存状态。
	next := make(map[string]HostKeyRecord, len(s.records)+1)
	for k, v := range s.records {
		next[k] = v
	}
	next[id] = rec
	if err := writeKnownHosts(s.path, next); err != nil {
		return HostKeyRecord{}, err
	}
	s.records = next
	return rec, nil
}

// writeKnownHosts 将记录排序后以 JSON 写入临时文件（0600）并原子重命名。
func writeKnownHosts(path string, records map[string]HostKeyRecord) error {
	list := make([]HostKeyRecord, 0, len(records))
	for _, rec := range records {
		list = append(list, rec)
	}
	sort.Slice(list, func(i, j int) bool {
		return hostKeyID(list[i].Host, list[i].Port) < hostKeyID(list[j].Host, list[j].Port)
	})
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".known_hosts-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	_ = os.Chmod(path, 0o600)
	cleanup = false
	return nil
}
