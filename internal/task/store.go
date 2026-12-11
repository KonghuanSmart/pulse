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
// 目录布局：<dir>/scripts/<script-id>/app.lua、<dir>/tasks/<任务 id>/、
// <dir>/logs/<task-id>/、<dir>/runs.jsonl、<dir>/lua-store/<task-id>.json、
// <dir>/secrets/<task-id>.json、<dir>/settings.json。
//
// 脚本库里每个脚本只有一份，可以同时被多个任务（克隆体）引用；
// 任务目录里只有 task.json，它的 script 字段指向脚本库里的脚本。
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
	for _, sub := range []string{dir, filepath.Join(dir, "logs"), filepath.Join(dir, "scripts")} {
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

// TasksDir 返回默认的任务扫描目录：设置页把扫描目录改成了任意路径时，默认值仍是这个。
func (s *Store) TasksDir() string { return filepath.Join(s.dir, "tasks") }

// ScriptsDir 返回脚本库根目录。
func (s *Store) ScriptsDir() string { return filepath.Join(s.dir, "scripts") }

// ScriptDir 返回一个脚本的目录。
func (s *Store) ScriptDir(scriptID string) string { return filepath.Join(s.ScriptsDir(), scriptID) }

// ScriptPath 返回脚本库里入口脚本的路径。
func (s *Store) ScriptPath(scriptID string) string {
	return filepath.Join(s.ScriptDir(scriptID), EntryFileName)
}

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

// CreateTaskDir 建任务目录并写入 task.json。与 Remove 共用 store 锁：写完之前
// 别的任务不会被按「没有引用」把共用的脚本删掉，克隆体不会指向刚被删掉的脚本。
func (s *Store) CreateTaskDir(dir string, file File) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if file.Script != "" && !PathExists(s.ScriptPath(file.Script)) {
		return fmt.Errorf("脚本 %s 已不存在，未创建任务目录 %s", s.ScriptPath(file.Script), dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建任务目录 %s 失败: %w", dir, err)
	}
	return WriteTaskFile(SpecPath(dir), file)
}

// Remove 删除任务目录与它的日志、持久化 KV、凭据文件；扫描目录就是默认任务目录时，
// 脚本库里已经没有任何任务引用的脚本一并删掉。只允许删扫描目录的直接子目录，绝不会动 tasks/ 根或它的上级目录。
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
	// 任务目录已经删掉，剩下的引用只可能来自别的任务：一个都没有时脚本一起删。
	// 脚本库固定在本数据目录，扫描目录却可以被用户改成任意路径：不是默认任务目录时
	// 数不到别的目录里的引用，宁可把脚本留在脚本库当孤儿（不自动清理），也不删掉
	// 仍被引用的脚本。
	if t.Script != "" && samePath(scanDir, s.TasksDir()) {
		refs, err := s.scriptRefs(scanDir, t.Script)
		if err != nil {
			errs = append(errs, err)
		} else if refs == 0 {
			if err := os.RemoveAll(s.ScriptDir(t.Script)); err != nil {
				errs = append(errs, fmt.Errorf("删除脚本目录 %s 失败: %w", s.ScriptDir(t.Script), err))
			}
		}
	}
	return errors.Join(errs...)
}

// scriptRefs 数扫描目录里还有多少个任务的 task.json 指向这个脚本。
// 只读 task.json，不走扫描的导入与迁移：删除路径上不该有别的副作用。
func (s *Store) scriptRefs(scanDir, scriptID string) (int, error) {
	entries, err := os.ReadDir(scanDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, fmt.Errorf("统计脚本 %s 的引用失败: %w", scriptID, err)
	}
	refs := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		file, err := ReadTaskFile(SpecPath(filepath.Join(scanDir, entry.Name())))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return 0, err
		}
		if file.Script == scriptID {
			refs++
		}
	}
	return refs, nil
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
