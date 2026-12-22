package files

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SearchOptions 控制搜索资源上限；零值使用默认（最多 10000 项、3 秒超时）。
type SearchOptions struct {
	MaxEntries int
	Timeout    time.Duration
}

// SearchResult 是搜索结果（items 为匹配项，truncated 表示因条目上限或超时提前结束）。
type SearchResult struct {
	Items     []Item `json:"items"`
	Truncated bool   `json:"truncated"`
}

// 默认搜索上限与超时。
const (
	defaultSearchMaxEntries = 10000
	defaultSearchTimeout    = 3 * time.Second
)

// errStopWalk 是内部哨兵，用于在达到上限/超时时提前结束 WalkDir。
var errStopWalk = errors.New("stop search walk")

// Search 在根内相对目录 rel 下递归查找名称包含 q（不区分大小写）的条目。
// 遍历受 MaxEntries 与 Timeout 约束，提前结束时 Truncated=true；不跟随符号链接目录。
func (s *Service) Search(ctx context.Context, userID int64, role string, rootID int64, rel, q string, opts SearchOptions) (SearchResult, error) {
	abs, _, err := s.Resolve(ctx, userID, role, rootID, rel, false)
	if err != nil {
		return SearchResult{}, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return SearchResult{}, mapOSError(err)
	}
	if !info.IsDir() {
		return SearchResult{}, ErrInvalid
	}
	if opts.MaxEntries <= 0 {
		opts.MaxEntries = defaultSearchMaxEntries
	}
	if opts.Timeout <= 0 {
		opts.Timeout = defaultSearchTimeout
	}
	result := SearchResult{Items: make([]Item, 0)}
	query := strings.ToLower(strings.TrimSpace(q))
	if query == "" {
		return result, nil
	}
	walkCtx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()
	scanned := 0
	err = filepath.WalkDir(abs, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			// 单个条目不可读/消失时跳过，不中断整体搜索；起点自身错误向上返回。
			if path == abs {
				return walkErr
			}
			return nil
		}
		if path == abs {
			return nil
		}
		if walkCtx.Err() != nil {
			result.Truncated = true
			return errStopWalk
		}
		if scanned >= opts.MaxEntries {
			result.Truncated = true
			return errStopWalk
		}
		scanned++
		name := d.Name()
		if !strings.Contains(strings.ToLower(name), query) {
			return nil
		}
		itemType := "file"
		if d.Type()&os.ModeSymlink != 0 {
			itemType = "symlink"
		} else if d.IsDir() {
			itemType = "dir"
		}
		var size, mtime int64
		if entryInfo, infoErr := d.Info(); infoErr == nil {
			size = entryInfo.Size()
			mtime = entryInfo.ModTime().Unix()
		}
		result.Items = append(result.Items, Item{Name: name, Type: itemType, Size: size, Mtime: mtime})
		return nil
	})
	if err != nil && !errors.Is(err, errStopWalk) {
		return SearchResult{}, err
	}
	return result, nil
}
