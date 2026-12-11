// Package runner 负责真正跑任务：在面板进程内执行 Lua 脚本，
// 把输出写进 logs/<task-id>/<run-id>.log，把观测记入 runs.jsonl。
package runner

import (
	"fmt"
	"os"
	"path/filepath"

	"pulse/internal/luaexec"
)

// ModeLua 是本仓库唯一的运行模式：任务全部是内嵌 Lua 脚本，写进运行记录供界面展示。
const ModeLua = "lua"

// LineHook 接收任务输出的每一行。
type LineHook func(stream, line string)

// Runner 执行任务并记录运行结果。一个进程内复用一个实例即可。
type Runner struct {
	dir     string
	history *History
	lua     *luaexec.Manager
	counts  logLineCounter
}

// New 创建 Runner，dir 是数据目录（与 task.Store 的目录一致）。
func New(dir string, retentionDays int) (*Runner, error) {
	if err := os.MkdirAll(filepath.Join(dir, "logs"), 0o755); err != nil {
		return nil, fmt.Errorf("创建日志目录失败: %w", err)
	}
	return &Runner{
		dir:     dir,
		history: OpenHistory(dir, retentionDays),
		lua:     luaexec.NewManager(dir, nil),
	}, nil
}

// Dir 返回数据目录。
func (r *Runner) Dir() string { return r.dir }

// History 返回运行历史。
func (r *Runner) History() *History { return r.history }
