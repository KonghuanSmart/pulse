package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// storeFileName 是任务注册表文件名。
const storeFileName = "tasks.json"

// Store 负责数据目录下的任务注册表读写。
// 目录布局：<dir>/tasks.json、<dir>/logs/<task-id>/、<dir>/runs.jsonl（旧版 runs.json 启动时迁移）。
type Store struct {
	mu  sync.Mutex
	dir string
}

// DefaultDir 返回数据目录：优先环境变量 PULSE_HOME，否则 os.UserConfigDir()/pulse。
func DefaultDir() (string, error) {
	if v := os.Getenv("PULSE_HOME"); v != "" {
		return filepath.Clean(v), nil
	}
	cfg, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("无法确定用户配置目录: %w", err)
	}
	return filepath.Join(cfg, "pulse"), nil
}

// Open 打开（必要时创建）数据目录。
func Open(dir string) (*Store, error) {
	if dir == "" {
		var err error
		if dir, err = DefaultDir(); err != nil {
			return nil, err
		}
	}
	for _, sub := range []string{dir, filepath.Join(dir, "logs")} {
		if err := os.MkdirAll(sub, 0o755); err != nil {
			return nil, fmt.Errorf("创建数据目录 %s 失败: %w", sub, err)
		}
	}
	return &Store{dir: dir}, nil
}

// Dir 返回数据目录。
func (s *Store) Dir() string { return s.dir }

// LogsDir 返回日志根目录。
func (s *Store) LogsDir() string { return filepath.Join(s.dir, "logs") }

// Path 返回注册表文件路径。
func (s *Store) Path() string { return filepath.Join(s.dir, storeFileName) }

// Load 读取注册表。文件不存在时返回空注册表。
func (s *Store) Load() (*Registry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked()
}

func (s *Store) loadLocked() (*Registry, error) {
	reg := &Registry{}
	ok, err := ReadJSONFile(s.Path(), reg)
	if err != nil {
		return nil, fmt.Errorf("读取任务注册表 %s 失败: %w", s.Path(), err)
	}
	if !ok {
		return &Registry{}, nil
	}
	if reg.Tasks == nil {
		reg.Tasks = []Task{}
	}
	return reg, nil
}

// Save 原子写入注册表（临时文件 + rename）。
func (s *Store) Save(reg *Registry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked(reg)
}

func (s *Store) saveLocked(reg *Registry) error {
	if err := WriteJSONAtomic(s.Path(), reg); err != nil {
		return fmt.Errorf("写入任务注册表 %s 失败: %w", s.Path(), err)
	}
	return nil
}

// Update 在一个事务里读改写注册表。fn 返回错误时不落盘。
func (s *Store) Update(fn func(reg *Registry) error) (*Registry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reg, err := s.loadLocked()
	if err != nil {
		return nil, err
	}
	if err := fn(reg); err != nil {
		return nil, err
	}
	if err := s.saveLocked(reg); err != nil {
		return nil, err
	}
	return reg, nil
}

// ReadJSONFile 读取 JSON 文件，文件不存在时返回 ok=false 且无错误。
func ReadJSONFile(path string, out any) (ok bool, err error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if len(raw) == 0 {
		return false, nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return false, fmt.Errorf("解析 %s 失败: %w", path, err)
	}
	return true, nil
}

// WriteJSONAtomic 以「临时文件 + rename」方式写入 JSON，避免半截文件。
func WriteJSONAtomic(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化 %s 的内容失败: %w", path, err)
	}
	raw = append(raw, '\n')
	return WriteFileAtomic(path, raw)
}

// WriteFileAtomic 以「临时文件 + rename」方式写入文件。
func WriteFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建目录 %s 失败: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("创建临时文件失败: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		// 成功 rename 后该文件已不存在，这里只清理失败路径。
		os.Remove(tmpName)
	}()

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("写入临时文件 %s 失败: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("同步临时文件 %s 失败: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭临时文件 %s 失败: %w", tmpName, err)
	}
	// Windows 上 os.Rename 会覆盖已存在的目标文件。
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("替换 %s 失败: %w", path, err)
	}
	return nil
}
