package task

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// EntryFileName 是脚本库里固定的入口脚本名。
	EntryFileName = "app.lua"
	// SpecFileName 是任务目录里的配置文件，任务声明的唯一真源。
	SpecFileName = "task.json"
)

// File 是 task.json 的内容：任务声明、启停状态与用户参数值。
type File struct {
	// ID 首次生成后不再变化；缺失时扫描会补一个并写回。
	ID string `json:"id"`
	// Script 指向脚本库里的 script-id（scripts/<script-id>/app.lua）：
	// 同一份脚本可以被多个任务共用，任务只存自己的声明与参数。
	// 旧布局的任务没有这个字段，扫描会把任务目录里的 app.lua 迁进脚本库并补上它。
	Script string `json:"script,omitempty"`
	Spec
	// Enabled 缺失时视为启用，避免手写 task.json 时忘写字段导致任务静默不跑。
	Enabled *bool `json:"enabled,omitempty"`
	// NotifySummary 表示是否把该任务的正式运行汇总进 QQ 通知；缺失时视为关闭。
	NotifySummary bool              `json:"notify_summary,omitempty"`
	Values        map[string]string `json:"values,omitempty"`
}

// EnabledValue 返回任务是否启用，未声明时按启用处理。
func (f File) EnabledValue() bool { return f.Enabled == nil || *f.Enabled }

// Validate 校验 task.json 的内容。
func (f File) Validate() error {
	if err := ValidateID(f.ID); err != nil {
		return err
	}
	// script 直接当目录名用，格式必须与任务 id 一致。
	if f.Script != "" {
		if err := ValidateID(f.Script); err != nil {
			return fmt.Errorf("script 字段 %w", err)
		}
	}
	return f.Spec.Validate()
}

// ValidateID 校验任务 ID 的格式：t- 加 6 位小写十六进制，直接用作日志目录与数据文件名。
func ValidateID(id string) error {
	if id == "" {
		return errors.New("缺少 id")
	}
	if len(id) != len("t-000000") || !strings.HasPrefix(id, "t-") {
		return fmt.Errorf("id %q 的格式不对，要求 t- 加 6 位十六进制", id)
	}
	for _, r := range id[2:] {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return fmt.Errorf("id %q 的格式不对，要求 t- 加 6 位十六进制", id)
		}
	}
	return nil
}

// NewID 生成一个新的任务 ID；与 taken 冲突时重新生成。
func NewID(taken func(string) bool) (string, error) {
	for range 32 {
		var raw [3]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return "", fmt.Errorf("生成任务 id 失败: %w", err)
		}
		id := "t-" + hex.EncodeToString(raw[:])
		if taken == nil || !taken(id) {
			return id, nil
		}
	}
	return "", errors.New("生成任务 id 失败: 连续 32 次都与已有任务冲突")
}

// ReadTaskFile 读取任务目录下的 task.json。文件不存在时返回的错误满足 errors.Is(err, os.ErrNotExist)。
func ReadTaskFile(path string) (File, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return File{}, fmt.Errorf("%w: %s", os.ErrNotExist, path)
		}
		return File{}, fmt.Errorf("读取 %s 失败: %w", path, err)
	}
	return ParseTaskFile(path, raw)
}

// ParseTaskFile 解析 task.json 的内容，path 只用于错误信息。
func ParseTaskFile(path string, raw []byte) (File, error) {
	var file File
	if err := json.Unmarshal(raw, &file); err != nil {
		return File{}, fmt.Errorf("解析 %s 失败: %w", path, err)
	}
	return file, nil
}

// WriteTaskFile 原子写入任务目录下的 task.json。
func WriteTaskFile(path string, file File) error {
	if err := WriteJSONAtomic(path, file); err != nil {
		return fmt.Errorf("写入 %s 失败: %w", path, err)
	}
	return nil
}

// SpecPath 返回任务目录里 task.json 的路径。
func SpecPath(dir string) string { return filepath.Join(dir, SpecFileName) }

// EntryPath 返回旧布局里任务目录内入口脚本的路径。
// 现在入口在脚本库，这个路径只用于导入头部注释与迁移旧脚本。
func EntryPath(dir string) string { return filepath.Join(dir, EntryFileName) }
