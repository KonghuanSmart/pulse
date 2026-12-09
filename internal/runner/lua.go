package runner

import (
	"context"
	"fmt"
	"time"

	"pulse/internal/clock"
	"pulse/internal/luaexec"
	"pulse/internal/task"
)

// SetClock 给内嵌 Lua 运行时注入 NTP 校准后的时钟，使 pulse.now_ms / pulse.wait_until
// 与调度器使用同一个时间口径。应在开始调度之前调用。
func (r *Runner) SetClock(clk *clock.Clock) {
	r.lua.SetClock(clk)
}

// LuaRequest 是一次内嵌 Lua 运行的输入。
type LuaRequest struct {
	Task   task.Task
	Meta   Meta
	Params map[string]string
	OnLine LineHook
}

// RunLua 在面板进程内跑一次 Lua 任务并返回运行记录。
// 与 RunExec 一样，任务自身失败体现在 RunRecord.Status，只有写日志、写历史失败才返回 error。
func (r *Runner) RunLua(ctx context.Context, req LuaRequest) (rec RunRecord, err error) {
	meta := req.Meta
	if meta.Mode == "" {
		meta.Mode = string(task.ModeExec)
	}
	log, err := openRunLog(r.dir, meta.TaskID, meta.RunID)
	if err != nil {
		return RunRecord{}, err
	}
	defer func() {
		if closeErr := log.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}()

	runCtx := ctx
	if sec := req.Task.Describe.TimeoutSec; sec > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, time.Duration(sec)*time.Second)
		defer cancel()
	}

	result := r.lua.Run(runCtx, luaexec.Request{
		TaskID:     meta.TaskID,
		ScriptPath: req.Task.Path,
		RunID:      meta.RunID,
		TargetMs:   meta.ScheduledMs,
		Params:     req.Params,
		OnLine: func(stream, line string) {
			log.WriteLine(stream, line)
			if req.OnLine != nil {
				req.OnLine(stream, line)
			}
		},
	})

	rec = meta.record(result.Status)
	rec.LogPath = log.Path()
	rec.StartupMs = result.StartupMs
	rec.FinishedMs = result.FinishedMs
	rec.Code = result.Code
	rec.Error = result.Error
	if result.Status == StatusTimeout && req.Task.Describe.TimeoutSec > 0 {
		rec.Error = fmt.Sprintf("超过 %d 秒被终止", req.Task.Describe.TimeoutSec)
	}
	return rec, r.history.Record(rec)
}
