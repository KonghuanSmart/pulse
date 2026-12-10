// Package service 实现面板的数据层：任务注册表、运行历史与日志、授时采样与设置，
// 并把它们通过 mygo.Bind 暴露给前端页面。
package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"pulse/internal/clock"
	"pulse/internal/runner"
	"pulse/internal/scheduler"
	"pulse/internal/task"
)

const (
	// deleteStopTimeout 是删除任务前等待它的运行结束的时间上限。
	deleteStopTimeout = 10 * time.Second
	// deleteStopPoll 是等待运行结束时的轮询间隔。
	deleteStopPoll = 50 * time.Millisecond
	// deleteServeTimeout 是删除或停用任务时关闭 serve 进程的时间上限，
	// 要覆盖 Shutdown 自身的 3 秒优雅退出加 5 秒强杀宽限。
	deleteServeTimeout = 15 * time.Second
	// activeRunMaxLines 是一次运行在内存里保留的最大日志行数。
	// 面板是单进程，Lua 与 exec 的输出无上限时会直接撞爆整个宿主。
	activeRunMaxLines = 2000
	// activeRunMaxBytes 是这些保留行的总字节上限。
	activeRunMaxBytes = 4 << 20
	// runDrainPoll 是退出前等待运行收尾的轮询间隔。
	runDrainPoll = 20 * time.Millisecond
)

type Options struct {
	Store       *task.Store
	Runner      *runner.Runner
	Dispatch    *runner.Dispatcher
	Clock       *clock.Clock
	Sampler     *NTPSampler
	Settings    Settings
	SettingsErr error
}

// ActiveRun 是一次正在进行的运行，尚未写入运行历史。
type ActiveRun struct {
	RunID     string
	TaskID    string
	Mode      string
	Scheduled int64
	Started   time.Time
	Manual    bool

	mu      sync.Mutex
	lines   []runner.LogLine
	bytes   int
	dropped int
}

// Snapshot 返回内存里保留的最近一段输出，以及因超出上限被丢弃的行数。
func (r *ActiveRun) Snapshot() ([]runner.LogLine, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]runner.LogLine(nil), r.lines...), r.dropped
}

// append 追加一行输出；超过行数或字节上限时从头丢行，并在 dropped 里计数。
// 日志文件仍然是完整的，这里只限制内存里保留的实时窗口。
func (r *ActiveRun) append(stream, text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, runner.LogLine{At: time.Now(), Stream: stream, Text: text})
	r.bytes += len(text)
	for len(r.lines) > activeRunMaxLines || (r.bytes > activeRunMaxBytes && len(r.lines) > 1) {
		r.bytes -= len(r.lines[0].Text)
		r.lines = r.lines[1:]
		r.dropped++
	}
}

// Core 持有后端组件与面板状态，四个绑定服务都建立在它之上。
type Core struct {
	store    *task.Store
	runner   *runner.Runner
	dispatch *runner.Dispatcher
	clk      *clock.Clock
	sampler  *NTPSampler
	sched    *scheduler.Scheduler
	ctx      context.Context
	cfgErr   string

	mu      sync.Mutex
	reg     *task.Registry
	cfg     Settings
	active  map[string]*ActiveRun
	cancels map[string]context.CancelFunc
	// deleting 是正在被删除的任务：从开始删到删完之间不允许再开始新运行，
	// 否则已删除任务的日志目录与运行记录会被写回来。
	deleting map[string]bool
	syncErr  string

	syncing  atomic.Bool
	syncWake chan struct{}
}

func New(opts Options) (*Core, error) {
	reg, err := opts.Store.Load()
	if err != nil {
		return nil, err
	}
	c := &Core{
		store:    opts.Store,
		runner:   opts.Runner,
		dispatch: opts.Dispatch,
		clk:      opts.Clock,
		sampler:  opts.Sampler,
		reg:      reg,
		cfg:      opts.Settings,
		cfgErr:   errorText(opts.SettingsErr),
		active:   make(map[string]*ActiveRun),
		cancels:  make(map[string]context.CancelFunc),
		deleting: make(map[string]bool),
		syncWake: make(chan struct{}, 1),
	}
	c.sampler.SetOnChange(c.emitClock)
	return c, nil
}

// SetScheduler 交给数据层调度器：任务变化后由这里重设调度表。
func (c *Core) SetScheduler(s *scheduler.Scheduler) { c.sched = s }

// Start 设置初始调度表，并开始监听任务目录。
func (c *Core) Start(ctx context.Context) {
	c.ctx = ctx
	c.setTasks(c.Tasks())
	go c.syncWorker(ctx)
	go c.watch(ctx)
}

// Fire 执行一次调度触发的运行，并把实时输出推给前端。
func (c *Core) Fire(ctx context.Context, req runner.FireRequest) {
	run := c.beginRun(req.Meta.TaskID, req.Meta.RunID, req.Meta.Mode, req.Meta.ScheduledMs, req.Meta.Manual)
	if run == nil {
		return
	}
	req.OnLine = run.append
	c.dispatch.Fire(ctx, req)
	c.endRun(req.Meta.RunID)
}

// beginRun 登记一次正在进行的运行；任务此刻不允许运行时返回 nil。
// 调度器可能持着过期的触发快照，这里按注册表兜底拦一次，
// 避免已删除或已停用的任务重建 logs/<task-id>/ 并写回一条孤儿运行记录。
func (c *Core) beginRun(taskID, runID, mode string, scheduled int64, manual bool) *ActiveRun {
	c.mu.Lock()
	if !c.runnableLocked(taskID, manual) {
		c.mu.Unlock()
		log.Printf("任务 %s 已删除、停用或不可用，丢弃本次运行", taskID)
		return nil
	}
	run := &ActiveRun{
		RunID:     runID,
		TaskID:    taskID,
		Mode:      mode,
		Scheduled: scheduled,
		Started:   c.clk.Now(),
		Manual:    manual,
	}
	c.active[runID] = run
	c.mu.Unlock()
	c.emitRuns(taskID, runID, RunStarted)
	c.emitTasks(ReasonRun)
	return run
}

// runnableLocked 报告任务此刻还能不能开始一次运行。正在被删除的任务一律不能；
// 调度触发还要求任务仍在注册表里、启用且可用，手动运行只受删除限制（与界面一致）。
func (c *Core) runnableLocked(taskID string, manual bool) bool {
	if c.deleting[taskID] {
		return false
	}
	if manual {
		return true
	}
	if c.reg == nil {
		return false
	}
	tk, ok := c.reg.Find(taskID)
	if !ok || !tk.Enabled || tk.Unavailable != "" {
		return false
	}
	return true
}

func (c *Core) endRun(runID string) {
	c.mu.Lock()
	run, ok := c.active[runID]
	delete(c.active, runID)
	cancel := c.cancels[runID]
	delete(c.cancels, runID)
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if ok {
		c.emitRuns(run.TaskID, runID, RunFinished)
	}
	c.emitTasks(ReasonRun)
}

// RunNow 手动触发一次运行。
func (c *Core) RunNow(id string) error {
	tk, ok := c.Task(id)
	if !ok {
		return fmt.Errorf("任务 %s 不存在", id)
	}
	params, err := tk.RunParams()
	if err != nil {
		return err
	}
	now := c.clk.Now()
	meta := runner.Meta{
		TaskID:      tk.ID,
		Mode:        string(effectiveMode(tk)),
		RunID:       runner.NewRunID(now),
		ScheduledMs: now.UnixMilli(),
		FiredMs:     now.UnixMilli(),
		OffsetMs:    millis(c.clk.Offset()),
		RTTMs:       millis(c.clk.RTT()),
		Manual:      true,
	}
	ctx := c.context()
	runCtx, cancel := context.WithCancel(ctx)
	c.mu.Lock()
	c.cancels[meta.RunID] = cancel
	c.mu.Unlock()
	go func() {
		defer cancel()
		c.Fire(runCtx, runner.FireRequest{Task: tk, Meta: meta, Params: params})
	}()
	return nil
}

// Stop 停止任务正在进行的运行。
func (c *Core) Stop(id string) {
	c.cancelRuns(id)
	c.sched.Cancel(id)
	c.emitTasks(ReasonRun)
}

// cancelRuns 取消任务正在进行的运行，不改动界面状态。
func (c *Core) cancelRuns(id string) {
	c.mu.Lock()
	for _, run := range c.active {
		if run.TaskID != id {
			continue
		}
		if cancel, ok := c.cancels[run.RunID]; ok {
			cancel()
		}
	}
	c.mu.Unlock()
}

// DeleteTask 彻底删除一个任务：先停掉正在进行的运行与 serve 进程，再从注册表、
// 运行历史、日志目录与磁盘上清掉它，最后重建调度表并通知界面。
// 注册表条目删不掉时直接返回，不再动其他东西；之后的清理步骤尽力完成，
// 出错也不阻断删除，错误汇总后返回给调用方。
func (c *Core) DeleteTask(id string) error {
	if _, ok := c.Task(id); !ok {
		return fmt.Errorf("任务 %s 不存在", id)
	}
	// 从这里开始这个任务不允许再开始新运行：注册表改完到调度表重建之间还有一段窗口，
	// 期间过期的触发不能把日志目录和运行记录写回来。
	c.mu.Lock()
	c.deleting[id] = true
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.deleting, id)
		c.mu.Unlock()
	}()

	if err := c.stopForDelete(id); err != nil {
		return err
	}

	var removed task.Task
	reg, err := c.store.Update(func(reg *task.Registry) error {
		t, err := reg.Remove(id)
		if err != nil {
			return err
		}
		removed = t
		return nil
	})
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.reg = reg
	tasks := append([]task.Task(nil), reg.Tasks...)
	c.mu.Unlock()
	// 先把任务从调度表里摘掉，后面的清理期间不会有新的触发。
	c.setTasks(tasks)

	serveCtx, cancelServe := context.WithTimeout(c.context(), deleteServeTimeout)
	defer cancelServe()
	var cleanupErrs []error
	if err := c.dispatch.CloseServe(serveCtx, id); err != nil {
		cleanupErrs = append(cleanupErrs, err)
	}
	c.runner.CloseLua(id)
	if err := c.runner.History().RemoveTask(id); err != nil {
		cleanupErrs = append(cleanupErrs, err)
	}
	if err := c.runner.RemoveLogs(id); err != nil {
		cleanupErrs = append(cleanupErrs, err)
	}
	if err := removeTaskFile(removed); err != nil {
		cleanupErrs = append(cleanupErrs, err)
	}

	c.emitTasks(ReasonRegistry)
	log.Printf("任务 %s 已删除", id)
	return errors.Join(cleanupErrs...)
}

// stopForDelete 取消任务的运行并等它们结束；超时返回错误，不给无限等待。
// 等待期间反复取消：调度表要到注册表删完才重建，这中间的触发也能被叫停。
func (c *Core) stopForDelete(id string) error {
	deadline := time.Now().Add(deleteStopTimeout)
	for {
		c.cancelRuns(id)
		c.sched.Cancel(id)
		if !c.IsRunning(id) {
			return nil
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("任务 %s 的运行在 %s 内没有结束，已放弃删除", id, deleteStopTimeout)
		}
		time.Sleep(deleteStopPoll)
	}
}

// removeTaskFile 删除磁盘上的任务文件。只删确实存在的普通文件：
// 目录、符号链接等一律跳过，避免误删。文件已不在时视为删完。
func removeTaskFile(tk task.Task) error {
	path := strings.TrimSpace(tk.Path)
	if path == "" {
		return nil
	}
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("检查任务文件 %s 失败: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("任务文件 %s 不是普通文件，已跳过删除", path)
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("删除任务文件 %s 失败: %w", path, err)
	}
	return nil
}

// SetEnabled 启用或停用任务。停用时关闭该任务正在被监督的 serve 进程，
// 不让它在后台被自动重启；重新启用后下一次触发会重新拉起。
func (c *Core) SetEnabled(id string, enabled bool) error {
	if err := c.updateRegistry(func(reg *task.Registry) error { return reg.SetEnabled(id, enabled) }); err != nil {
		return err
	}
	if enabled {
		return nil
	}
	serveCtx, cancelServe := context.WithTimeout(c.context(), deleteServeTimeout)
	defer cancelServe()
	if err := c.dispatch.CloseServe(serveCtx, id); err != nil {
		return fmt.Errorf("任务 %s 已停用，但 serve 进程关闭失败: %w", id, err)
	}
	c.emitTasks(ReasonServe)
	return nil
}

func (c *Core) ServeState(taskID string) (runner.ServeState, bool) {
	mgr, ok := c.dispatch.ServeManager(taskID)
	if !ok {
		return runner.ServeStopped, false
	}
	return mgr.State(), true
}

// ResumeServe 让被标记异常的 serve 任务重新开始监督。
func (c *Core) ResumeServe(taskID string) error {
	mgr, ok := c.dispatch.ServeManager(taskID)
	if !ok {
		return fmt.Errorf("这个任务还没有 serve 进程，先等它被调度一次")
	}
	mgr.Resume()
	c.emitTasks(ReasonServe)
	log.Printf("任务 %s 的 serve 进程已请求恢复", taskID)
	return nil
}

func (c *Core) IsRunning(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, run := range c.active {
		if run.TaskID == id {
			return true
		}
	}
	return false
}

func (c *Core) RunningIDs() map[string]bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]bool, len(c.active))
	for _, run := range c.active {
		out[run.TaskID] = true
	}
	return out
}

func (c *Core) RunningCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.active)
}

// WaitRuns 等所有进行中的运行结束（运行记录已写入 runs.jsonl），最多等到 ctx 结束。
// 返回 false 表示还有运行没结束，调用方应当放弃等待、按超时退出。
func (c *Core) WaitRuns(ctx context.Context) bool {
	ticker := time.NewTicker(runDrainPoll)
	defer ticker.Stop()
	for {
		if c.RunningCount() == 0 {
			return true
		}
		select {
		case <-ctx.Done():
			return c.RunningCount() == 0
		case <-ticker.C:
		}
	}
}

// ActiveRuns 返回正在进行的运行，最新的在最前。
func (c *Core) ActiveRuns() []*ActiveRun {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]*ActiveRun, 0, len(c.active))
	for _, run := range c.active {
		out = append(out, run)
	}
	return out
}

func (c *Core) LiveRun(runID string) (*ActiveRun, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	run, ok := c.active[runID]
	return run, ok
}

func (c *Core) Tasks() []task.Task {
	reg := c.registry()
	if reg == nil {
		return nil
	}
	return append([]task.Task(nil), reg.Tasks...)
}

func (c *Core) Task(id string) (task.Task, bool) {
	reg := c.registry()
	if reg == nil {
		return task.Task{}, false
	}
	t, ok := reg.Find(id)
	if !ok {
		return task.Task{}, false
	}
	return *t, true
}

func (c *Core) registry() *task.Registry {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reg
}

func (c *Core) Settings() Settings {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

func (c *Core) ConfigError() string { return c.cfgErr }

func (c *Core) Dir() string { return c.store.Dir() }

func (c *Core) Clock() *clock.Clock { return c.clk }

func (c *Core) Sampler() *NTPSampler { return c.sampler }

func (c *Core) SyncError() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.syncErr
}

func (c *Core) Syncing() bool { return c.syncing.Load() }

func (c *Core) NextFire(taskID string) (time.Time, bool) { return c.sched.NextFire(taskID) }

// ScheduleNext 返回最近的下一次调度触发时刻与任务名。
func (c *Core) ScheduleNext() (time.Time, string, bool) { return c.sched.Next() }

// SetPaused 切换全局调度开关：暂停后 cron 不再触发新运行，手动运行不受影响。
func (c *Core) SetPaused(paused bool) {
	c.sched.SetPaused(paused)
	if paused {
		log.Printf("全局调度已暂停，cron 不再触发新运行")
	} else {
		log.Printf("全局调度已恢复，按当前时刻重新排程")
	}
	c.emitTasks(ReasonPause)
}

// Paused 报告全局调度是否暂停。
func (c *Core) Paused() bool { return c.sched.Paused() }

// TodayRuns 统计今日运行记录的成功与失败条数；跳过的记录两边都不算。
func (c *Core) TodayRuns() (ok int, fail int, err error) {
	records, err := c.runner.History().List()
	if err != nil {
		return 0, 0, err
	}
	now := time.Now()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local).UnixMilli()
	for _, rec := range records {
		if rec.FiredMs < start {
			continue
		}
		switch rec.Status {
		case runner.StatusOK:
			ok++
		case runner.StatusSkipped, runner.StatusCanceled:
		default:
			fail++
		}
	}
	return ok, fail, nil
}

// AllRecords 返回全部运行记录（按写入顺序）。
func (c *Core) AllRecords() ([]runner.RunRecord, error) { return c.runner.History().List() }

// TaskRuns 返回任务的运行记录，最新的一页在最前。
func (c *Core) TaskRuns(taskID string, limit int) ([]runner.RunRecord, error) {
	records, err := c.runner.History().List()
	if err != nil {
		return nil, err
	}
	out := make([]runner.RunRecord, 0, limit)
	for i := len(records) - 1; i >= 0 && len(out) < limit; i-- {
		if taskID != "" && records[i].TaskID != taskID {
			continue
		}
		out = append(out, records[i])
	}
	return out, nil
}

// LastRecords 返回每个任务最近一次运行记录。
func (c *Core) LastRecords() (map[string]runner.RunRecord, error) {
	records, err := c.runner.History().List()
	if err != nil {
		return nil, err
	}
	out := make(map[string]runner.RunRecord, len(records))
	for _, rec := range records {
		out[rec.TaskID] = rec
	}
	return out, nil
}

func (c *Core) ReadLogTail(taskID, runID string, maxLines int) (runner.LogTail, error) {
	return c.runner.ReadLogTail(taskID, runID, maxLines)
}

func (c *Core) ClearLog(taskID, runID string) error {
	if _, ok := c.LiveRun(runID); ok {
		return fmt.Errorf("运行进行中，结束后才能清空输出")
	}
	if err := c.runner.ClearLog(taskID, runID); err != nil {
		return err
	}
	return nil
}

// ApplySettings 在当前配置上应用改动：写盘、替换内存配置，并让后台组件立即生效。
func (c *Core) ApplySettings(mutate func(cfg *Settings)) error {
	dir := c.store.Dir()
	c.mu.Lock()
	cfg := c.cfg
	c.mu.Unlock()

	mutate(&cfg)
	cfg = cfg.normalized(dir)
	if err := cfg.Save(dir); err != nil {
		return err
	}

	c.mu.Lock()
	c.cfg = cfg
	c.mu.Unlock()

	c.runner.History().SetRetentionDays(cfg.LogRetentionDays)
	c.sampler.SetServers(cfg.NTPServers)
	c.sampler.SetInterval(cfg.Interval())
	c.cfgErr = ""
	c.emitSettings()
	c.emitClock()
	return nil
}

// Reload 从磁盘重新读取注册表并重设调度表。
func (c *Core) Reload() error {
	reg, err := c.store.Load()
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.reg = reg
	tasks := append([]task.Task(nil), reg.Tasks...)
	c.mu.Unlock()
	c.setTasks(tasks)
	c.emitTasks(ReasonRegistry)
	return nil
}

// AddTask 探测并注册一个外部任务文件，name 非空时作为显示名。
func (c *Core) AddTask(ctx context.Context, path, name string) (task.Task, error) {
	created, err := c.store.AddExternal(ctx, path)
	if err != nil {
		return task.Task{}, err
	}
	name = strings.TrimSpace(name)
	if name != "" && name != created.Describe.Name {
		if _, err := c.store.Update(func(reg *task.Registry) error {
			return reg.SetDisplayName(created.ID, name)
		}); err != nil {
			return task.Task{}, err
		}
	}
	if err := c.Reload(); err != nil {
		return task.Task{}, err
	}
	if tk, ok := c.Task(created.ID); ok {
		return tk, nil
	}
	return created, nil
}

// SaveTask 把任务详情里的改动写回注册表；Mode 为空时保持原有模式。
func (c *Core) SaveTask(edit TaskEdit) error {
	tk, ok := c.Task(edit.ID)
	if !ok {
		return fmt.Errorf("任务 %s 不存在", edit.ID)
	}
	both := tk.Describe.Mode == task.ModeBoth
	return c.updateRegistry(func(reg *task.Registry) error {
		if err := reg.SetDisplayName(edit.ID, edit.Name); err != nil {
			return err
		}
		if err := reg.SetCron(edit.ID, edit.Cron); err != nil {
			return err
		}
		if both && edit.Mode != "" {
			if err := reg.SetMode(edit.ID, edit.Mode); err != nil {
				return err
			}
		}
		if edit.Values == nil {
			return nil
		}
		return reg.SetValues(edit.ID, edit.Values)
	})
}

// updateRegistry 在事务里修改注册表，成功后替换内存快照并重设调度表。
func (c *Core) updateRegistry(fn func(reg *task.Registry) error) error {
	reg, err := c.store.Update(fn)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.reg = reg
	tasks := append([]task.Task(nil), reg.Tasks...)
	c.mu.Unlock()
	c.setTasks(tasks)
	c.emitTasks(ReasonRegistry)
	return nil
}

func (c *Core) setTasks(tasks []task.Task) { c.sched.SetTasks(tasks) }

// hasUnavailable 报告是否有「文件仍在、但探测失败」的扫描来源任务。
func (c *Core) hasUnavailable() bool {
	reg := c.registry()
	if reg == nil {
		return false
	}
	for _, tk := range reg.Tasks {
		if tk.Unavailable == "" || tk.Source != task.SourceScan {
			continue
		}
		if task.PathExists(tk.Path) {
			return true
		}
	}
	return false
}

// requestSync 请求重新扫描任务目录，合并成一次待处理请求。
func (c *Core) requestSync() {
	select {
	case c.syncWake <- struct{}{}:
	default:
	}
}

func (c *Core) syncWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.syncWake:
		}
		c.syncing.Store(true)
		c.syncOnce()
		c.syncing.Store(false)
	}
}

func (c *Core) syncOnce() {
	cfg := c.Settings()
	reg, _, err := c.store.Sync(c.context(), cfg.ScanDir)

	c.mu.Lock()
	if err != nil {
		c.syncErr = err.Error()
		log.Printf("扫描任务目录失败: %v", err)
	} else {
		c.reg = reg
		c.syncErr = ""
	}
	tasks := append([]task.Task(nil), c.reg.Tasks...)
	c.mu.Unlock()

	c.setTasks(tasks)
	c.emitTasks(ReasonScan)
}

func (c *Core) context() context.Context {
	if c.ctx == nil {
		return context.Background()
	}
	return c.ctx
}

// effectiveMode 返回任务实际生效的运行模式，空值按 exec 处理。
func effectiveMode(tk task.Task) task.Mode {
	if tk.Mode == "" {
		return task.ModeExec
	}
	return tk.Mode
}

func millis(d time.Duration) float64 {
	return float64(d) / float64(time.Millisecond)
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (c *Core) emitTasks(reason ChangeReason) {
	_ = TasksChanged.Broadcast(TasksChangedEvent{
		At:           time.Now().UnixMilli(),
		Reason:       reason,
		RunningCount: c.RunningCount(),
	})
}

func (c *Core) emitRuns(taskID, runID string, state RunState) {
	_ = RunsChanged.Broadcast(RunsChangedEvent{
		At:     time.Now().UnixMilli(),
		TaskID: taskID,
		RunID:  runID,
		State:  state,
	})
}

func (c *Core) emitClock() {
	_ = ClockChanged.Broadcast(ClockChangedEvent{
		At:       time.Now().UnixMilli(),
		Busy:     c.sampler.Busy(),
		OffsetMs: millis(c.clk.Offset()),
		RTTMs:    millis(c.clk.RTT()),
	})
}

func (c *Core) emitSettings() {
	_ = SettingsChanged.Broadcast(SettingsChangedEvent{At: time.Now().UnixMilli()})
}
