package luaexec

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

// kvStore 是每个任务独立的持久 K/V，进程重启后仍然保留。
// 只在任务串行执行期间访问，不需要额外加锁。
type kvStore struct {
	path   string
	values map[string]string
	loaded bool
}

type storeFile struct {
	TaskID string            `json:"task_id"`
	Values map[string]string `json:"values"`
}

// kv 返回任务的持久化 KV。
func (rt *taskRuntime) kv() *kvStore {
	if rt.store == nil {
		rt.store = &kvStore{path: filepath.Join(rt.mgr.dataDir, "lua-store", safeSegment(rt.taskID)+".json")}
	}
	return rt.store
}

func (s *kvStore) load() error {
	if s.loaded {
		return nil
	}
	s.values = make(map[string]string, 8)
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			s.loaded = true
			return nil
		}
		return fmt.Errorf("读取 Lua 任务的持久化数据 %s 失败: %w", s.path, err)
	}
	if len(raw) > 0 {
		var file storeFile
		if err := json.Unmarshal(raw, &file); err != nil {
			return fmt.Errorf("解析 Lua 任务的持久化数据 %s 失败: %w", s.path, err)
		}
		for key, value := range file.Values {
			s.values[key] = value
		}
	}
	s.loaded = true
	return nil
}

func (s *kvStore) save() error {
	file := storeFile{Values: s.values}
	raw, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化 Lua 任务的持久化数据失败: %w", err)
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建目录 %s 失败: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("创建临时文件失败: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("写入临时文件 %s 失败: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("关闭临时文件 %s 失败: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("替换 %s 失败: %w", s.path, err)
	}
	return nil
}

// luaStoreGet 实现 pulse.store.get(key)，键不存在时返回 nil。
func (rt *taskRuntime) luaStoreGet(l *lua.LState) int {
	key := l.CheckString(1)
	store := rt.kv()
	if err := store.load(); err != nil {
		l.RaiseError("%s", err)
		return 0
	}
	value, ok := store.values[key]
	if !ok {
		l.Push(lua.LNil)
		return 1
	}
	l.Push(lua.LString(value))
	return 1
}

// luaStoreSet 实现 pulse.store.set(key, value)，立即落盘。
func (rt *taskRuntime) luaStoreSet(l *lua.LState) int {
	key := l.CheckString(1)
	value := l.CheckString(2)
	store := rt.kv()
	if err := store.load(); err != nil {
		l.RaiseError("%s", err)
		return 0
	}
	store.values[key] = value
	if err := store.save(); err != nil {
		l.RaiseError("%s", err)
		return 0
	}
	return 0
}

// luaStoreDel 实现 pulse.store.del(key)。
func (rt *taskRuntime) luaStoreDel(l *lua.LState) int {
	key := l.CheckString(1)
	store := rt.kv()
	if err := store.load(); err != nil {
		l.RaiseError("%s", err)
		return 0
	}
	delete(store.values, key)
	if err := store.save(); err != nil {
		l.RaiseError("%s", err)
		return 0
	}
	return 0
}

// scriptDir 返回本次运行的工作目录：相对路径与外部命令的工作目录都以它为基准。
// 脚本库与任务目录是两处，运行器会把任务目录作为 WorkDir 传进来；
// 没传时退回脚本所在目录。
func (rt *taskRuntime) scriptDir() string {
	if rt.workDir != "" {
		return rt.workDir
	}
	if rt.path == "" {
		return ""
	}
	return filepath.Dir(rt.path)
}

// resolvePath 把脚本里写的路径解析成绝对路径：相对路径以工作目录为基准。
func (rt *taskRuntime) resolvePath(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	dir := rt.scriptDir()
	if dir == "" {
		return path
	}
	return filepath.Join(dir, path)
}

// luaFSRead 实现 pulse.fs.read(path)，读不到直接报错。
func (rt *taskRuntime) luaFSRead(l *lua.LState) int {
	path := rt.resolvePath(l.CheckString(1))
	raw, err := os.ReadFile(path)
	if err != nil {
		l.RaiseError("读取文件 %s 失败: %s", path, err)
		return 0
	}
	l.Push(lua.LString(string(raw)))
	return 1
}

// luaFSWrite 实现 pulse.fs.write(path, content)，父目录不存在时自动创建。
func (rt *taskRuntime) luaFSWrite(l *lua.LState) int {
	path := rt.resolvePath(l.CheckString(1))
	content := l.CheckString(2)
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			l.RaiseError("创建目录 %s 失败: %s", dir, err)
			return 0
		}
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		l.RaiseError("写入文件 %s 失败: %s", path, err)
		return 0
	}
	return 0
}

// luaFSExists 实现 pulse.fs.exists(path)。
func (rt *taskRuntime) luaFSExists(l *lua.LState) int {
	path := rt.resolvePath(l.CheckString(1))
	info, err := os.Stat(path)
	l.Push(lua.LBool(err == nil && !info.IsDir()))
	return 1
}

// luaFSRemove 实现 pulse.fs.remove(path)，文件本来就不存在时视为成功。
func (rt *taskRuntime) luaFSRemove(l *lua.LState) int {
	path := rt.resolvePath(l.CheckString(1))
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		l.RaiseError("删除文件 %s 失败: %s", path, err)
		return 0
	}
	return 0
}

// safeSegment 把任务 ID 转成安全的文件名片段。
func safeSegment(s string) string {
	replacer := strings.NewReplacer("/", "_", "\\", "_", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_")
	s = strings.TrimSpace(replacer.Replace(s))
	if s == "" || s == "." || s == ".." {
		return "unnamed"
	}
	return s
}
