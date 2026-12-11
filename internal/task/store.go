package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// Store 负责数据目录下的非任务文件，以及任务目录的删除。
// 目录布局：<dir>/tasks/<任务 id>/、<dir>/logs/<task-id>/、<dir>/runs.jsonl、
// <dir>/lua-store/<task-id>.json、<dir>/secrets/<task-id>.json、<dir>/settings.json。
//
// 扫描会为没有 task.json 的任务导入并把目录改名为生成的 id，因此读改任务目录的操作
// 都在 mu 下串行，避免两次并发扫描各自生成一个 id。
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

// UpdateFile 读改写任务的 task.json：fn 返回错误时不落盘。
func (s *Store) UpdateFile(t Task, fn func(*File) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.updateFile(t, fn)
}

func (s *Store) updateFile(t Task, fn func(*File) error) error {
	path := SpecPath(t.Dir)
	file, err := ReadTaskFile(path)
	if err != nil {
		return err
	}
	if err := fn(&file); err != nil {
		return err
	}
	return WriteTaskFile(path, file)
}

// Remove 删除任务目录与它的日志、持久化 KV、凭据文件。
// 只允许删扫描目录的直接子目录，绝不会动 tasks/ 根或它的上级目录。
func (s *Store) Remove(t Task, scanDir string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.remove(t, scanDir)
}

func (s *Store) remove(t Task, scanDir string) error {
	if err := checkTaskDir(scanDir, t.Dir); err != nil {
		return err
	}
	targets := []struct {
		path string
		what string
	}{
		{t.Dir, "任务目录"},
		{filepath.Join(s.LogsDir(), t.ID), "任务日志目录"},
		{filepath.Join(s.dir, "lua-store", t.ID+".json"), "Lua 持久化数据"},
		{filepath.Join(s.dir, "secrets", t.ID+".json"), "任务凭据"},
	}
	var errs []error
	for _, target := range targets {
		if err := os.RemoveAll(target.path); err != nil {
			errs = append(errs, fmt.Errorf("删除%s %s 失败: %w", target.what, target.path, err))
		}
	}
	return errors.Join(errs...)
}

// checkTaskDir 确认 dir 是 scanDir 的直接子目录，避免误删 tasks/ 根或上级目录。
func checkTaskDir(scanDir, dir string) error {
	root, err := filepath.Abs(scanDir)
	if err != nil {
		return fmt.Errorf("解析任务扫描目录 %s 失败: %w", scanDir, err)
	}
	target, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("解析任务目录 %s 失败: %w", dir, err)
	}
	name := filepath.Base(target)
	if name == "" || name == "." || name == ".." || !samePath(filepath.Dir(target), root) {
		return fmt.Errorf("拒绝操作 %s：它不是 %s 的直接子目录", dir, scanDir)
	}
	return nil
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
