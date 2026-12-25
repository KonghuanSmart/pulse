package runner

import (
	"context"

	"pulse/internal/luaexec"
	"pulse/internal/task"
)

// FireRequest 是一次调度触发的输入，由 scheduler 构造。
type FireRequest struct {
	// Task 是这次运行的任务；Path 指向脚本库里的 scripts/<script-id>/app.lua。
	Task    task.Task
	Meta    Meta
	Params  map[string]string
	OnLine  LineHook
	OnInput luaexec.InputHook
}

// Dispatcher 把触发交给 Lua 运行器，并在基础设施失败时补一条失败记录。
type Dispatcher struct {
	runner *Runner
}

// NewDispatcher 创建分派器。
func NewDispatcher(r *Runner) *Dispatcher {
	return &Dispatcher{runner: r}
}

// Fire 执行一次触发：Lua 任务在面板进程内同步跑完，返回这次运行最终写入历史的记录。
func (d *Dispatcher) Fire(ctx context.Context, req FireRequest) RunRecord {
	rec, err := d.runner.RunLua(ctx, LuaRequest{
		Task:    req.Task,
		Meta:    req.Meta,
		Params:  req.Params,
		OnLine:  req.OnLine,
		OnInput: req.OnInput,
	})
	if err != nil {
		// 写日志或写历史失败：补一条失败记录，保证界面能看到。
		rec = req.Meta.record(StatusFailed)
		rec.Error = err.Error()
		rec.FinishedMs = nowMs()
		_ = d.runner.History().Record(rec)
	}
	return rec
}
