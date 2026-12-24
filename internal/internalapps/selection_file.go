package internalapps

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// selectionFile 是前端构建写入的选择标记文件（web/dist/ffos-internal-apps.json）的结构。
// 不持久化到数据库，只存在于前端产物中。
type selectionFile struct {
	// Apps 是前端构建时启用的内部应用 ID，顺序与清单一致。
	Apps []string `json:"apps"`
}

// ParseSelectionFile 解析前端构建写入的选择标记文件。
// 用途：ffos serve 启动时读取嵌入前端的选择标记，与编译期选择比较，防止前后端携带的应用不一致。
// 参数：data — 标记文件的原始字节，不能为空。
// 返回：标记中的应用 ID，保持文件中的顺序；出错时为 nil。
// 错误：错误信息以 "internal apps selection file: " 开头。触发条件：JSON 非法；存在未知字段；
// 之后还有多余数据；apps 不是数组或为空；含清单外的 ID；含重复 ID。
//
// 注意：只做解析与校验，不读取文件系统。
func ParseSelectionFile(data []byte) ([]string, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	// 拒绝未知字段：标记由本项目的构建插件生成，出现别的字段说明前后端两边的版本不一致。
	dec.DisallowUnknownFields()
	var file selectionFile
	if err := dec.Decode(&file); err != nil {
		return nil, fmt.Errorf("internal apps selection file: %w", err)
	}
	if dec.More() {
		return nil, fmt.Errorf("internal apps selection file: unexpected trailing data")
	}
	if len(file.Apps) == 0 {
		return nil, fmt.Errorf("internal apps selection file: apps must not be empty")
	}
	seen := make(map[string]bool, len(file.Apps))
	for _, id := range file.Apps {
		if !ValidID(id) {
			return nil, fmt.Errorf("internal apps selection file: unknown app %q", id)
		}
		if seen[id] {
			return nil, fmt.Errorf("internal apps selection file: duplicate app %q", id)
		}
		seen[id] = true
	}
	return file.Apps, nil
}
