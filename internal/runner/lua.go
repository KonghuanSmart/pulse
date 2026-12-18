package runner

import (
	"context"
	"fmt"
	"time"

	"pulse/internal/clock"
	"pulse/internal/luaexec"
	"pulse/internal/task"
)

// defaultLuaTimeout 是 Lua 任务未声明 @timeout（或声明 0）时的默认墙钟上限。
// Lua 跑在面板进程内，没有上限的死循环会一直占着面板；需要更长时间的任务应显式声明 @timeout。
const defaultLuaTimeout = 5 * time.Minute

// SetClock 给内嵌 Lua 运行时注入 NTP 校准后的时钟，使 pulse.now_ms / pulse.wait_until
// 与调度器使用同一个时间口径。应在开始调度之前调用。
func (r *Runner) SetClock(clk *clock.Clock) {
	r.lua.SetClock(clk)
}

// CloseLua 关闭任务的常驻 Lua 运行时，释放 LState 与 HTTP 连接。
// lua-store/ 下的持久 KV 数据保留在磁盘上，任务重新加入时照常读回。
func (r *Runner) CloseLua(taskID string) { r.lua.Close(taskID) }

// LuaRequest 是一次内嵌 Lua 运行的输入。
type LuaRequest struct {
	Task    task.Task
	Meta    Meta
	Params  map[string]string
	OnLine  LineHook
	OnInput luaexec.InputHook
}

// RunLua 在面板进程内跑一次 Lua 任务并返回运行记录。
// 任务自身失败体现在 RunRecord.Status，只有写日志、写历史失败才返回 error。
func (r *Runner) RunLua(ctx context.Context, req LuaRequest) (rec RunRecord, err error) {
	meta := req.Meta
	log, err := openRunLog(r.dir, meta.TaskID, meta.RunID)
	if err != nil {
		return RunRecord{}, err
	}
	defer func() {
		if closeErr := log.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}()

	timeout := time.Duration(req.Task.Spec.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = defaultLuaTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	result := r.lua.Run(runCtx, luaexec.Request{
		TaskID:     meta.TaskID,
		ScriptPath: req.Task.Path,
		WorkDir:    req.Task.Dir,
		RunID:      meta.RunID,
		TargetMs:   meta.ScheduledMs,
		Params:     req.Params,
		Phase:      meta.Phase,
		OnLine: func(stream, line string) {
			// 事件行落盘前把二维码内容换成占位文本；界面拿到的仍是原值。
			logged := line
			if stream == luaexec.EventStream {
				logged = luaexec.RedactEvent(line)
			}
			log.WriteLine(stream, truncateLine(logged))
			if req.OnLine != nil {
				req.OnLine(stream, truncateLine(line))
			}
		},
		OnInput: req.OnInput,
	})

	rec = meta.record(result.Status)
	rec.LogPath = log.Path()
	rec.StartupMs = result.StartupMs
	rec.FinishedMs = result.FinishedMs
	rec.Code = result.Code
	rec.Error = result.Error
	if result.Status == StatusTimeout {
		rec.Error = fmt.Sprintf("超过 %d 秒被终止", int(timeout/time.Second))
	}
	if rec.Error != "" {
		// 把失败原因写进运行日志，日志页能直接看到报错内容。
		log.WriteLine("err", truncateLine(rec.Error))
	}
	return rec, r.history.Record(rec)
}
