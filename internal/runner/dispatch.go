package runner

import (
	"context"
	"fmt"
	"log"
	"sync"

	"pulse/internal/task"
)

// FireRequest 是一次调度触发的输入，由 scheduler 构造。
type FireRequest struct {
	Task   task.Task
	Meta   Meta
	Params map[string]string
	OnLine LineHook
}

// Dispatcher 按任务类型与模式把触发分派到内嵌 Lua、exec 或 serve，
// 并负责 serve 进程的生命周期。
type Dispatcher struct {
	runner *Runner

	mu      sync.Mutex
	ctx     context.Context
	started bool
	serves  map[string]*serveEntry
}

type serveEntry struct {
	task task.Task
	mgr  *ServeManager
}

// NewDispatcher 创建分派器。
func NewDispatcher(r *Runner) *Dispatcher {
	return &Dispatcher{runner: r, serves: make(map[string]*serveEntry)}
}

// Start 记录生命周期 ctx；此后创建的 serve 进程都会被监督，ctx 取消时优雅关闭。
func (d *Dispatcher) Start(ctx context.Context) {
	d.mu.Lock()
	d.ctx = ctx
	entries := make([]*serveEntry, 0, len(d.serves))
	for _, entry := range d.serves {
		entries = append(entries, entry)
	}
	d.started = true
	d.mu.Unlock()

	for _, entry := range entries {
		go entry.mgr.Run(ctx)
	}
}

// Fire 执行一次触发。Lua 任务在面板进程内同步跑完；exe 任务的 exec 模式同步跑完后返回，
// serve 模式同步等到 done。
func (d *Dispatcher) Fire(ctx context.Context, req FireRequest) {
	if req.Task.KindResolved() == task.KindLua {
		d.fireLua(ctx, req)
		return
	}
	if req.Task.Mode == task.ModeServe {
		// Trigger 自己会把每次触发（包括重叠触发与日志打开失败）写成运行记录，
		// 这里的错误只用于记日志，避免界面完全静默。
		if err := d.fireServe(ctx, req); err != nil {
			log.Printf("任务 %s 的 serve 触发失败（已记入运行历史）: %v", req.Task.ID, err)
		}
		return
	}
	if _, err := d.runner.RunExec(ctx, ExecRequest{
		Task:   req.Task,
		Meta:   req.Meta,
		Params: req.Params,
		OnLine: req.OnLine,
	}); err != nil {
		// 启动失败等基础设施问题：写一条失败记录，保证界面能看到。
		rec := req.Meta.record(StatusFailed)
		rec.Error = err.Error()
		rec.FinishedMs = nowMs()
		_ = d.runner.History().Record(rec)
	}
}

// fireLua 在面板进程内跑一次 Lua 任务。
func (d *Dispatcher) fireLua(ctx context.Context, req FireRequest) {
	if _, err := d.runner.RunLua(ctx, LuaRequest{
		Task:   req.Task,
		Meta:   req.Meta,
		Params: req.Params,
		OnLine: req.OnLine,
	}); err != nil {
		// 写日志或写历史失败：补一条失败记录，保证界面能看到。
		rec := req.Meta.record(StatusFailed)
		rec.Error = err.Error()
		rec.FinishedMs = nowMs()
		_ = d.runner.History().Record(rec)
	}
}

func (d *Dispatcher) fireServe(ctx context.Context, req FireRequest) error {
	mgr, err := d.serveManager(req.Task)
	if err != nil {
		rec := req.Meta.record(StatusFailed)
		rec.Error = err.Error()
		rec.FinishedMs = nowMs()
		_ = d.runner.History().Record(rec)
		return err
	}
	_, err = mgr.Trigger(ctx, ServeRequest{
		Task:   req.Task,
		Meta:   req.Meta,
		Params: req.Params,
		OnLine: req.OnLine,
	})
	return err
}

// serveManager 返回任务的 serve 管理器；任务路径或元数据变化时重建。
func (d *Dispatcher) serveManager(t task.Task) (*ServeManager, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.ctx == nil {
		return nil, fmt.Errorf("任务 %s 的 serve 分派失败: 分派器尚未 Start", t.ID)
	}
	if entry, ok := d.serves[t.ID]; ok {
		if entry.task.Path == t.Path && entry.task.DescribeHash == t.DescribeHash {
			return entry.mgr, nil
		}
		old := entry.mgr
		go func() {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownGrace+graceKillTimeout)
			defer cancel()
			_ = old.Shutdown(shutdownCtx)
		}()
	}

	mgr := d.runner.Serve(t)
	d.serves[t.ID] = &serveEntry{task: t, mgr: mgr}
	go mgr.Run(d.ctx)
	return mgr, nil
}

// ServeManager 返回任务的 serve 管理器，供界面取消运行、查看状态或手动恢复。
func (d *Dispatcher) ServeManager(taskID string) (*ServeManager, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	entry, ok := d.serves[taskID]
	if !ok {
		return nil, false
	}
	return entry.mgr, true
}

// CloseServe 关闭并移除任务的 serve 进程，之后该任务不再被监督。
// 任务没有 serve 进程时直接返回。
func (d *Dispatcher) CloseServe(ctx context.Context, taskID string) error {
	d.mu.Lock()
	entry, ok := d.serves[taskID]
	delete(d.serves, taskID)
	d.mu.Unlock()
	if !ok {
		return nil
	}
	if err := entry.mgr.Stop(ctx); err != nil {
		return fmt.Errorf("关闭任务 %s 的 serve 进程失败: %w", taskID, err)
	}
	return nil
}

// Shutdown 关闭所有 serve 进程。
func (d *Dispatcher) Shutdown(ctx context.Context) error {
	d.mu.Lock()
	entries := make([]*serveEntry, 0, len(d.serves))
	for _, entry := range d.serves {
		entries = append(entries, entry)
	}
	d.serves = make(map[string]*serveEntry)
	d.mu.Unlock()

	var firstErr error
	for _, entry := range entries {
		if err := entry.mgr.Shutdown(ctx); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("关闭任务 %s 的 serve 进程失败: %w", entry.task.ID, err)
		}
	}
	return firstErr
}
