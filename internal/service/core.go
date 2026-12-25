// Package service 实现面板的数据层：任务表、运行历史与日志、授时采样与设置，
// 并把它们通过 mygo.Bind 暴露给前端页面。
package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"pulse/internal/clock"
	"pulse/internal/luaexec"
	"pulse/internal/runner"
	"pulse/internal/scheduler"
	"pulse/internal/task"
)

const (
	// deleteStopTimeout 是删除任务前等待它的运行结束的时间上限。
	deleteStopTimeout = 10 * time.Second
	// deleteStopPoll 是等待运行结束时的轮询间隔。
	deleteStopPoll = 50 * time.Millisecond
	// activeRunMaxLines 是一次运行在内存里保留的最大日志行数。
	// 面板是单进程，脚本的输出无上限时会直接撞爆整个宿主。
	activeRunMaxLines = 2000
	// activeRunMaxBytes 是这些保留行的总字节上限。
	activeRunMaxBytes = 4 << 20
	// runDrainPoll 是退出前等待运行收尾的轮询间隔。
	runDrainPoll = 20 * time.Millisecond
)

// taskEntryTemplate 是新建任务时写入脚本库的入口脚本模板：声明 @setup 并使用
// 双钩子结构，配置阶段与运行阶段分开写，新建后会马上进入配置阶段。
const taskEntryTemplate = `-- @setup
-- pulse 任务入口脚本：配置阶段与运行阶段分开写在两个回调里。
-- 调度（cron）、超时与运行参数配置在任务目录的 task.json 里；头部 -- @setup 声明本脚本支持配置阶段。
pulse.setup(function()
  pulse.log("配置阶段完成")
end)

pulse.run(function()
  pulse.log("pulse 任务已就绪")
end)
`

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
	Scheduled int64
	Started   time.Time
	Manual    bool
	// Phase 只在配置阶段运行时为 "setup"，普通运行留空。
	Phase string

	mu      sync.Mutex
	lines   []runner.LogLine
	bytes   int
	dropped int
	qr      *runQR
	input   *runInput
}

// runQR 是运行中的二维码状态：脚本每次 emit 都在这上面更新，close 时整个清空。
type runQR struct {
	Value       string
	Title       string
	Hint        string
	Status      string
	ExpiresIn   int
	ExpiresAtMs int64
}

// onLine 接收运行输出：普通行进实时窗口，ctl 流的事件更新二维码状态、不进窗口。
func (r *ActiveRun) onLine(stream, line string) {
	if stream == luaexec.EventStream {
		r.applyEvent(line)
		return
	}
	r.append(stream, line)
}

// applyEvent 把一次 qr 事件合进二维码状态：带 value 的是新一轮二维码，
// 只带 status 的是就地更新，close 收起。没有二维码时只更新状态没有意义，直接忽略。
func (r *ActiveRun) applyEvent(line string) {
	event, ok := luaexec.ParseEvent(line)
	if !ok || event.Type != luaexec.EventQR {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if event.Close {
		r.qr = nil
		return
	}
	if event.Value == nil && r.qr == nil {
		return
	}
	if r.qr == nil {
		r.qr = &runQR{}
	}
	qr := r.qr
	if event.Value != nil {
		qr.Value, qr.Title, qr.Hint = *event.Value, event.Title, event.Hint
		qr.ExpiresIn, qr.ExpiresAtMs = event.ExpiresIn, 0
	} else {
		if event.Title != "" {
			qr.Title = event.Title
		}
		if event.Hint != "" {
			qr.Hint = event.Hint
		}
		if event.ExpiresIn > 0 {
			qr.ExpiresIn = event.ExpiresIn
		}
	}
	if event.Status != "" {
		qr.Status = event.Status
	}
	if event.ExpiresIn > 0 {
		qr.ExpiresAtMs = time.Now().UnixMilli() + int64(event.ExpiresIn)*1000
	}
}

// QR 返回运行中的二维码，没有时返回 nil。
func (r *ActiveRun) QR() *RunQRRow {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.qr == nil {
		return nil
	}
	waiting := r.qr.Status == luaexec.QRPending || r.qr.Status == luaexec.QRScanned
	row := &RunQRRow{
		Value:       r.qr.Value,
		Title:       r.qr.Title,
		Hint:        r.qr.Hint,
		Status:      r.qr.Status,
		ExpiresIn:   r.qr.ExpiresIn,
		ExpiresAtMs: r.qr.ExpiresAtMs,
		Waiting:     waiting,
	}
	return row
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
	tasks   []task.Task
	cfg     Settings
	active  map[string]*ActiveRun
	cancels map[string]context.CancelFunc
	// deleting 是正在被删除的任务：从开始删到删完之间不允许再开始新运行，
	// 否则已删除任务的日志目录与运行记录会被写回来。
	deleting map[string]bool
	syncErr  string

	syncing  atomic.Bool
	syncWake chan struct{}
	notify   *notifier
}

func New(opts Options) (*Core, error) {
	tasks, err := opts.Store.Scan(opts.Settings.ScanDir)
	if err != nil {
		return nil, err
	}
	c := &Core{
		store:    opts.Store,
		runner:   opts.Runner,
		dispatch: opts.Dispatch,
		clk:      opts.Clock,
		sampler:  opts.Sampler,
		tasks:    tasks,
		cfg:      opts.Settings,
		cfgErr:   errorText(opts.SettingsErr),
		active:   make(map[string]*ActiveRun),
		cancels:  make(map[string]context.CancelFunc),
		deleting: make(map[string]bool),
		syncWake: make(chan struct{}, 1),
	}
	c.sampler.SetOnChange(c.emitClock)
	c.notify = newNotifier(c)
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
	if c.notify != nil {
		go c.notify.run(ctx)
	}
}

// Fire 执行一次调度触发的运行，并把实时输出推给前端。
func (c *Core) Fire(ctx context.Context, req runner.FireRequest) {
	run, err := c.beginRun(req.Meta.TaskID, req.Meta.RunID, req.Meta.ScheduledMs, req.Meta.Manual, req.Meta.Phase, nil)
	if err != nil {
		log.Printf("%v，丢弃本次运行", err)
		return
	}
	c.execute(ctx, run, req)
}

// execute 把已登记的运行跑到底，结束后从活动运行里摘掉。
func (c *Core) execute(ctx context.Context, run *ActiveRun, req runner.FireRequest) {
	req.OnLine = run.onLine
	req.OnInput = run.onInput
	rec := c.dispatch.Fire(ctx, req)
	c.observeRunRecord(rec)
	c.endRun(run.RunID)
}

// beginRun 登记一次正在进行的运行；任务此刻不允许运行时返回原因。
// cancel 非空时同时登记取消函数，让 Stop 在运行开始前后都能叫停它。
// 调度器可能持着过期的触发快照，这里按任务表兜底拦一次，
// 避免已删除或已停用的任务重建 logs/<task-id>/ 并写回一条孤儿运行记录。
func (c *Core) beginRun(taskID, runID string, scheduled int64, manual bool, phase string, cancel context.CancelFunc) (*ActiveRun, error) {
	c.mu.Lock()
	if err := c.runnableLocked(taskID, manual); err != nil {
		c.mu.Unlock()
		return nil, err
	}
	run := &ActiveRun{
		RunID:     runID,
		TaskID:    taskID,
		Scheduled: scheduled,
		Started:   c.clk.Now(),
		Manual:    manual,
		Phase:     recordPhase(phase),
	}
	c.active[runID] = run
	if cancel != nil {
		c.cancels[runID] = cancel
	}
	c.mu.Unlock()
	c.emitRuns(taskID, runID, RunStarted)
	c.emitTasks(ReasonRun)
	return run, nil
}

// runnableLocked 报告任务此刻还能不能开始一次运行，不能时返回原因。
// 正在被删除、或已有一次运行还没结束的任务一律不能，手动运行也一样；
// 调度触发还要求任务仍然存在、启用且可用。
func (c *Core) runnableLocked(taskID string, manual bool) error {
	if c.deleting[taskID] {
		return fmt.Errorf("任务 %s 正在删除，不能开始运行", taskID)
	}
	if c.activeRunLocked(taskID) {
		return fmt.Errorf("任务 %s 上一次运行还没结束，等它结束后再运行", taskID)
	}
	if manual {
		return nil
	}
	tk, ok := findTask(c.tasks, taskID)
	if !ok || !tk.Enabled || tk.Unavailable != "" {
		return fmt.Errorf("任务 %s 已删除、停用或不可用，不能开始运行", taskID)
	}
	return nil
}

// activeRunLocked 报告该任务是否有正在进行的运行。
func (c *Core) activeRunLocked(taskID string) bool {
	for _, run := range c.active {
		if run.TaskID == taskID {
			return true
		}
	}
	return false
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
	return c.startManualRun(tk, luaexec.PhaseRun)
}

// SetupTask 手动触发一次配置阶段运行：校验同 RunNow，不要求任务启用。
func (c *Core) SetupTask(id string) error {
	tk, ok := c.Task(id)
	if !ok {
		return fmt.Errorf("任务 %s 不存在", id)
	}
	return c.startManualRun(tk, luaexec.PhaseSetup)
}

// startManualRun 登记并异步启动一次手动触发的运行；phase 为空按普通运行处理。
func (c *Core) startManualRun(tk task.Task, phase string) error {
	params, err := tk.RunParams()
	if err != nil {
		return err
	}
	now := c.clk.Now()
	meta := runner.Meta{
		TaskID:      tk.ID,
		RunID:       runner.NewRunID(now),
		ScheduledMs: now.UnixMilli(),
		FiredMs:     now.UnixMilli(),
		OffsetMs:    millis(c.clk.Offset()),
		RTTMs:       millis(c.clk.RTT()),
		Manual:      true,
		Phase:       phase,
	}
	runCtx, cancel := context.WithCancel(c.context())
	run, err := c.beginRun(tk.ID, meta.RunID, meta.ScheduledMs, meta.Manual, phase, cancel)
	if err != nil {
		cancel()
		return err
	}
	go func() {
		defer cancel()
		c.execute(runCtx, run, runner.FireRequest{Task: tk, Meta: meta, Params: params})
	}()
	return nil
}

// recordPhase 把运行阶段归一成运行记录里的取值：配置阶段写 "setup"，普通运行留空。
func recordPhase(phase string) string {
	if phase == luaexec.PhaseSetup {
		return luaexec.PhaseSetup
	}
	return ""
}

// autoSetup 在新建或克隆任务后自动启动一次配置阶段运行；脚本未声明 @setup 时什么都不做。
func (c *Core) autoSetup(tk task.Task) {
	if !tk.HasSetup {
		return
	}
	if err := c.startManualRun(tk, luaexec.PhaseSetup); err != nil {
		log.Printf("任务 %s 启动配置阶段失败: %v", tk.ID, err)
	}
}

// Stop 停止任务正在进行的运行。
func (c *Core) Stop(id string) {
	c.cancelRuns(id)
	c.sched.Cancel(id)
	c.emitTasks(ReasonRun)
}

// SubmitInput 提交一次运行中的表单输入：请求 id 必须对应当前待提交表单，
// 提交值按表单 spec 校验；过期或不匹配的提交被拒绝。
func (c *Core) SubmitInput(taskID, runID, requestID string, values map[string]string) error {
	c.mu.Lock()
	run, ok := c.active[runID]
	c.mu.Unlock()
	if !ok {
		return fmt.Errorf("运行已结束，表单已失效")
	}
	if run.TaskID != taskID {
		return fmt.Errorf("运行与任务不匹配，表单已失效")
	}
	return run.submitInput(requestID, values)
}

// ClickInputButton 点击运行中表单字段的按钮：把当前表单原始值交给等待输入的脚本
// 执行该字段的 on_click 回调，回调成功后按按钮配置进入冷却；运行、任务或请求
// 不匹配以及按钮执行中、冷却中时拒绝。
func (c *Core) ClickInputButton(taskID, runID, requestID, fieldKey string, values map[string]string) (InputButtonResult, error) {
	c.mu.Lock()
	run, ok := c.active[runID]
	c.mu.Unlock()
	if !ok {
		return InputButtonResult{}, fmt.Errorf("运行已结束，表单已失效")
	}
	if run.TaskID != taskID {
		return InputButtonResult{}, fmt.Errorf("运行与任务不匹配，表单已失效")
	}
	return run.clickInput(requestID, fieldKey, values)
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

// DeleteTask 彻底删除一个任务：先停掉正在进行的运行，再删掉任务目录、运行历史、
// 日志目录、持久化 KV 与凭据文件，最后重建调度表并通知界面。
// 删除磁盘数据失败时直接返回，不再动其他东西；之后的清理步骤尽力完成，
// 出错也不阻断删除，错误汇总后返回给调用方。
func (c *Core) DeleteTask(id string) error {
	removed, ok := c.Task(id)
	if !ok {
		return fmt.Errorf("任务 %s 不存在", id)
	}
	// 从这里开始这个任务不允许再开始新运行：删除完到调度表重建之间还有一段窗口，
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

	c.runner.CloseLua(id)
	var cleanupErrs []error
	if err := c.runner.History().RemoveTask(id); err != nil {
		cleanupErrs = append(cleanupErrs, err)
	}
	if err := c.store.Remove(removed, c.Settings().ScanDir); err != nil {
		cleanupErrs = append(cleanupErrs, err)
	}

	if err := c.Reload(); err != nil {
		cleanupErrs = append(cleanupErrs, err)
	}
	log.Printf("任务 %s 已删除", id)
	return errors.Join(cleanupErrs...)
}

// stopForDelete 取消任务的运行并等它们结束；超时返回错误，不给无限等待。
// 等待期间反复取消：调度表要到删除完才重建，这中间的触发也能被叫停。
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

// SetEnabled 启用或停用任务：写回任务的 task.json，然后重扫并重设调度表。
func (c *Core) SetEnabled(id string, enabled bool) error {
	tk, ok := c.Task(id)
	if !ok {
		return fmt.Errorf("任务 %s 不存在", id)
	}
	if tk.Unavailable != "" {
		return fmt.Errorf("任务 %s 当前不可用，不能改启停: %s", id, tk.Unavailable)
	}
	if err := c.store.UpdateFile(tk, func(file *task.File) error {
		file.Enabled = &enabled
		return nil
	}); err != nil {
		return err
	}
	return c.Reload()
}

func (c *Core) IsRunning(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.activeRunLocked(id)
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
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]task.Task(nil), c.tasks...)
}

func (c *Core) Task(id string) (task.Task, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	tk, ok := findTask(c.tasks, id)
	if !ok {
		return task.Task{}, false
	}
	return tk, true
}

// findTask 按 ID 在任务表里查找。
func findTask(tasks []task.Task, id string) (task.Task, bool) {
	for _, tk := range tasks {
		if tk.ID == id {
			return tk, true
		}
	}
	return task.Task{}, false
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

// TodayRuns 统计今日运行记录的成功与失败条数；取消的记录两边都不算。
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
		case runner.StatusCanceled:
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

	oldCfg := cfg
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
	if c.notify != nil {
		if oldCfg.NotifyEnabled && !cfg.NotifyEnabled {
			c.notify.clearBatch()
		}
		if notifySettingsChanged(oldCfg, cfg) {
			c.notify.settingsChanged()
		}
	}
	c.emitSettings()
	c.emitClock()
	return nil
}

// Reload 重新扫描任务目录并重设调度表。
func (c *Core) Reload() error {
	tasks, err := c.store.Scan(c.Settings().ScanDir)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.tasks = tasks
	c.mu.Unlock()
	c.setTasks(tasks)
	c.emitTasks(ReasonRegistry)
	return nil
}

// SaveTask 把任务详情里的改动写回 task.json；改名只改显示名，任务目录（= 任务 id）不动。
// name、cron 为空时保留现有值（界面上清空输入等同于不改）。
func (c *Core) SaveTask(edit TaskEdit) error {
	tk, ok := c.Task(edit.ID)
	if !ok {
		return fmt.Errorf("任务 %s 不存在", edit.ID)
	}
	if edit.Enabled != nil && tk.Unavailable != "" {
		return fmt.Errorf("任务 %s 当前不可用，不能改启停: %s", edit.ID, tk.Unavailable)
	}
	name := strings.TrimSpace(edit.Name)
	cron := strings.TrimSpace(edit.Cron)
	if cron != "" {
		if err := task.ValidateCron(cron); err != nil {
			return fmt.Errorf("任务 %s 的 cron 无效: %w", edit.ID, err)
		}
	}
	if edit.Values != nil {
		if _, err := task.ValidateValues(tk.Spec, edit.Values); err != nil {
			return fmt.Errorf("任务 %s 的参数校验失败: %w", edit.ID, err)
		}
	}

	if err := c.store.UpdateFile(tk, func(file *task.File) error {
		if name != "" {
			file.Spec.Name = name
		}
		if cron != "" {
			file.Spec.Cron = cron
		}
		if edit.Values != nil {
			file.Values = edit.Values
		}
		if edit.Enabled != nil {
			enabled := *edit.Enabled
			file.Enabled = &enabled
		}
		if edit.NotifySummary != nil {
			file.NotifySummary = *edit.NotifySummary
		}
		return nil
	}); err != nil {
		return err
	}
	return c.Reload()
}

// CreateTask 新建一个任务：先生成 id，再往脚本库写入口脚本模板、建 tasks/<id>/
// 并写入指向该脚本的 task.json，重新扫描后返回新任务。任务名只写进 task.json，
// 不再用作目录名；cron 是用户这次填写的调度。
func (c *Core) CreateTask(name, cron string) (task.Task, error) {
	enabled := true
	file := task.File{
		Spec:    task.Spec{Name: name, Cron: strings.TrimSpace(cron)},
		Enabled: &enabled,
	}
	id, err := task.NewID(func(id string) bool {
		_, taken := c.Task(id)
		return taken
	})
	if err != nil {
		return task.Task{}, err
	}
	file.ID = id
	file.Script = id
	if err := file.Validate(); err != nil {
		return task.Task{}, err
	}
	dir := filepath.Join(c.Settings().ScanDir, id)
	if _, err := os.Lstat(dir); err == nil {
		return task.Task{}, fmt.Errorf("任务目录 %s 已存在，请先清理它再试", dir)
	} else if !errors.Is(err, os.ErrNotExist) {
		return task.Task{}, fmt.Errorf("检查任务目录 %s 失败: %w", dir, err)
	}
	if err := c.writeNewTask(dir, file); err != nil {
		os.RemoveAll(dir)
		os.RemoveAll(c.store.ScriptDir(id))
		return task.Task{}, err
	}
	if err := c.Reload(); err != nil {
		return task.Task{}, err
	}
	tk, ok := c.Task(id)
	if !ok {
		return task.Task{}, fmt.Errorf("新建任务 %s 后重新扫描没有找到它", name)
	}
	c.autoSetup(tk)
	return tk, nil
}

// CloneTask 用源任务的脚本与声明克隆出一个新任务：脚本库里只有一份脚本，克隆体
// 只复制 task.json 里的声明（参数声明、说明、cron、超时）与本次填写的参数值，默认启用。
// name 留空时按「源名称 2」「源名称 3」……自动命名。
func (c *Core) CloneTask(sourceID, name string, values map[string]string) (task.Task, error) {
	src, ok := c.Task(sourceID)
	if !ok {
		return task.Task{}, fmt.Errorf("任务 %s 不存在", sourceID)
	}
	if src.Unavailable != "" {
		return task.Task{}, fmt.Errorf("任务 %s 当前不可用，不能克隆: %s", sourceID, src.Unavailable)
	}
	if src.Script == "" || !task.PathExists(src.Path) {
		return task.Task{}, fmt.Errorf("任务 %s 没有可用的脚本，不能克隆", sourceID)
	}

	spec := src.Spec
	spec.Params = append([]task.Param(nil), src.Spec.Params...)
	spec.Name = strings.TrimSpace(name)
	if spec.Name == "" {
		auto, err := c.autoCloneName(src.Name())
		if err != nil {
			return task.Task{}, err
		}
		spec.Name = auto
	}
	vals, err := task.ValidateValues(spec, values)
	if err != nil {
		return task.Task{}, fmt.Errorf("克隆任务 %s 的参数校验失败: %w", sourceID, err)
	}

	id, err := task.NewID(func(id string) bool {
		if _, taken := c.Task(id); taken {
			return true
		}
		_, err := os.Lstat(filepath.Join(c.Settings().ScanDir, id))
		return err == nil
	})
	if err != nil {
		return task.Task{}, err
	}
	enabled := true
	file := task.File{
		ID:      id,
		Script:  src.Script,
		Spec:    spec,
		Enabled: &enabled,
		Values:  vals,
	}
	if err := file.Validate(); err != nil {
		return task.Task{}, err
	}

	dir := filepath.Join(c.Settings().ScanDir, id)
	if _, err := os.Lstat(dir); err == nil {
		return task.Task{}, fmt.Errorf("任务目录 %s 已存在，请先清理它再试", dir)
	} else if !errors.Is(err, os.ErrNotExist) {
		return task.Task{}, fmt.Errorf("检查任务目录 %s 失败: %w", dir, err)
	}
	if err := c.store.CreateTaskDir(dir, file); err != nil {
		os.RemoveAll(dir)
		return task.Task{}, err
	}
	if err := c.Reload(); err != nil {
		return task.Task{}, err
	}
	tk, ok := c.Task(id)
	if !ok {
		return task.Task{}, fmt.Errorf("克隆任务 %s 后重新扫描没有找到它", spec.Name)
	}
	c.autoSetup(tk)
	return tk, nil
}

// autoCloneName 给没填名字的克隆体起名「源名称 2」「源名称 3」……，跳过已被占用的名字。
func (c *Core) autoCloneName(base string) (string, error) {
	tasks := c.Tasks()
	used := make(map[string]bool, len(tasks))
	for _, tk := range tasks {
		used[tk.Name()] = true
	}
	for n := 2; n <= 99; n++ {
		if name := numberedName(base, n); !used[name] {
			return name, nil
		}
	}
	return "", fmt.Errorf("自动命名失败：%s 的克隆体已经排到 99 个，请手动填写任务名", base)
}

// numberedName 把任务名加上序号；原名过长时截断，保证加上序号后仍不超过任务名的
// 长度上限（见 task.Spec.Validate）。
func numberedName(base string, n int) string {
	suffix := " " + strconv.Itoa(n)
	runes := []rune(base)
	if limit := 64 - utf8.RuneCountInString(suffix); len(runes) > limit {
		runes = runes[:limit]
	}
	return string(runes) + suffix
}

// writeNewTask 创建一个任务目录与脚本库里的入口脚本；失败时由调用方清掉半成品。
func (c *Core) writeNewTask(dir string, file task.File) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建任务目录 %s 失败: %w", dir, err)
	}
	entry := c.store.ScriptPath(file.Script)
	if err := os.MkdirAll(filepath.Dir(entry), 0o755); err != nil {
		return fmt.Errorf("创建脚本目录 %s 失败: %w", filepath.Dir(entry), err)
	}
	if err := os.WriteFile(entry, []byte(taskEntryTemplate), 0o644); err != nil {
		return fmt.Errorf("写入入口脚本 %s 失败: %w", entry, err)
	}
	return task.WriteTaskFile(task.SpecPath(dir), file)
}

func (c *Core) setTasks(tasks []task.Task) { c.sched.SetTasks(tasks) }

// hasUnavailable 报告是否有「入口仍在、但解析失败」的任务，供目录监听定期重试。
func (c *Core) hasUnavailable() bool {
	for _, tk := range c.Tasks() {
		if tk.Unavailable != "" && task.PathExists(tk.Path) {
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
	tasks, err := c.store.Scan(cfg.ScanDir)

	c.mu.Lock()
	if err != nil {
		c.syncErr = err.Error()
		log.Printf("扫描任务目录失败: %v", err)
	} else {
		c.tasks = tasks
		c.syncErr = ""
	}
	tasks = append([]task.Task(nil), c.tasks...)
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
