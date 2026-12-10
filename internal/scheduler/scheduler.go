// Package scheduler 用单个 timer 调度多个任务：只睡到最近的下一次触发时刻，
// 并在触发前 60 秒的窗口里检查 NTP 校准是否过期（超过 5 分钟）并异步补校；
// 进入目标前的 settle 窗口后再按当时的偏移重算剩余等待，
// 所以能在此之前完成的补校会真正作用到本次触发。
package scheduler

import (
	"context"
	"log"
	"sync"
	"time"

	"pulse/internal/clock"
	"pulse/internal/cron"
	"pulse/internal/runner"
	"pulse/internal/task"
)

const (
	// calibrateLead 是触发前进入「补校窗口」的提前量。
	calibrateLead = 60 * time.Second
	// calibrationMaxAge 是校准结果的最长有效期。
	calibrationMaxAge = 5 * time.Minute
	// calibrateSettle 是目标时刻前的 settle 窗口：进入它之后用那时的偏移
	// 重新计算剩余等待，于是触发前完成的补校会作用于本次触发。
	//
	// 取值要覆盖一轮采样的最坏耗时：界面侧预算是每台 5 次采样、100ms 间隔、
	// 单次 800ms 超时且多台并发，最坏约 4.4s；留出余量取 6s。
	calibrateSettle = 6 * time.Second
	// maxConcurrentRuns 是进程级的并发运行上限。到点任务超过这个数时触发延后，
	// 不丢弃：同一秒几十个任务一起拉起进程会把面板和机器一起拖死。
	maxConcurrentRuns = 8
)

// Handler 接收一次触发。实现方负责按任务模式分派 runner。
type Handler interface {
	Fire(ctx context.Context, req runner.FireRequest)
}

// Calibrator 提供时间校准能力。
type Calibrator interface {
	Calibrate(ctx context.Context) error
	LastCalibration() time.Time
}

// Scheduler 维护每个任务的下一次触发时刻，并串行地驱动单个 timer。
type Scheduler struct {
	clk     *clock.Clock
	cal     Calibrator
	handler Handler

	mu      sync.Mutex
	entries []*entry
	busy    map[string]bool
	// paused 是全局调度开关：暂停时不触发新运行，手动运行不受影响。
	paused bool
	// cancels 是各任务正在进行运行的取消函数，供界面停止运行。
	cancels map[string]context.CancelFunc
	// lastCalibrateAttempt 是上一次补校尝试的时刻，避免校准失败后密集重试。
	lastCalibrateAttempt time.Time
	wake                 chan struct{}
	// slots 是全局并发名额，容量为 maxConcurrentRuns。名额满时到点触发保持待发、
	// 不阻塞调度循环；名额释放时由 releaseSlot 唤醒循环重试。
	slots chan struct{}
}

type entry struct {
	task  task.Task
	sched *cron.Schedule
	next  time.Time
}

// New 创建调度器。cal 为 nil 时不补校。
func New(clk *clock.Clock, cal Calibrator, handler Handler) *Scheduler {
	return &Scheduler{
		clk:     clk,
		cal:     cal,
		handler: handler,
		busy:    make(map[string]bool),
		cancels: make(map[string]context.CancelFunc),
		wake:    make(chan struct{}, 1),
		slots:   make(chan struct{}, maxConcurrentRuns),
	}
}

// SetTasks 重设调度表：只调度已启用且可用的任务。cron 解析失败的任务被跳过并记录原因。
// cron 没变的任务沿用原有的下一次触发时刻，因此重设调度表不会把「已经到点、
// 循环还没发出」的触发丢成一次新的等待（那种情况会立即补跑）。
func (s *Scheduler) SetTasks(tasks []task.Task) {
	now := s.clk.Now()
	entries := make([]*entry, 0, len(tasks))
	for _, t := range tasks {
		if !t.Enabled {
			continue
		}
		if t.Unavailable != "" {
			log.Printf("任务 %s（%s）不可用，跳过调度: %s", t.Describe.Name, t.ID, t.Unavailable)
			continue
		}
		sched, err := cron.Parse(t.Cron())
		if err != nil {
			log.Printf("任务 %s（%s）的 cron 无法解析，跳过调度: %v", t.Describe.Name, t.ID, err)
			continue
		}
		next := nextFire(sched, now)
		if next.IsZero() {
			// 解析通过但永远匹配不到（例如 2 月 30 日）：留在表里只会显示一个零值时刻，
			// 任务静默不触发，所以这里告警并跳过。保存这类表达式时已被校验拦下。
			log.Printf("任务 %s（%s）的 cron %q 永远不会触发，跳过调度", t.Describe.Name, t.ID, t.Cron())
			continue
		}
		entries = append(entries, &entry{task: t, sched: sched, next: next})
	}

	// 读写旧调度表与换表在同一临界区里：并发 fire 刚重排的 next 不会被旧快照覆盖。
	s.mu.Lock()
	previous := make(map[string]scheduledEntry, len(s.entries))
	for _, e := range s.entries {
		previous[e.task.ID] = scheduledEntry{cron: e.task.Cron(), next: e.next}
	}
	for _, e := range entries {
		if before, ok := previous[e.task.ID]; ok && before.cron == e.task.Cron() && !before.next.IsZero() {
			// 已经排好的时刻（包括刚过点、尚未发出的）优先：循环会立即补跑过期的。
			e.next = before.next
		}
	}
	s.entries = entries
	s.mu.Unlock()
	s.poke()
}

// scheduledEntry 是重设调度表时从上一次安排里拷下来的触发信息。
type scheduledEntry struct {
	cron string
	next time.Time
}

// nextFire 按本机时区解释 cron 字段，返回校准后 UTC 时间轴上的下一次触发时刻。
// clk.Now() 是带 NTP 偏移的 UTC 时刻，先转本地求值，再把结果转回 UTC，
// 保证返回值与 clock.Now() 处于同一时间轴。
func nextFire(sched *cron.Schedule, after time.Time) time.Time {
	return sched.Next(after.In(time.Local)).UTC()
}

// SetPaused 打开或关闭全局调度开关。暂停时不触发新运行；恢复时按当前时刻重新排程，
// 暂停期间错过的触发不补跑。
func (s *Scheduler) SetPaused(paused bool) {
	s.mu.Lock()
	if s.paused == paused {
		s.mu.Unlock()
		return
	}
	s.paused = paused
	if !paused {
		now := s.clk.Now()
		for _, e := range s.entries {
			e.next = nextFire(e.sched, now)
		}
	}
	s.mu.Unlock()
	s.poke()
}

// Paused 报告调度是否处于暂停状态。
func (s *Scheduler) Paused() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.paused
}

// Next 返回最近的下一次触发时刻与任务名。
func (s *Scheduler) Next() (time.Time, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var at time.Time
	var name string
	found := false
	for _, e := range s.entries {
		if e.next.IsZero() {
			continue
		}
		if !found || e.next.Before(at) {
			at, name, found = e.next, e.task.Describe.Name, true
		}
	}
	return at, name, found
}

// NextFire 返回任务的下一次触发时刻。
func (s *Scheduler) NextFire(taskID string) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.entries {
		if e.task.ID == taskID {
			return e.next, true
		}
	}
	return time.Time{}, false
}

// Run 阻塞调度，直到 ctx 被取消。
func (s *Scheduler) Run(ctx context.Context) {
	timer := time.NewTimer(time.Hour)
	if !timer.Stop() {
		<-timer.C
	}
	defer timer.Stop()

	for {
		if ctx.Err() != nil {
			return
		}
		if s.Paused() {
			// 暂停期间只等唤醒信号，恢复时由 SetPaused 重新排程。
			if !waitFor(timer, 0, s.wake, ctx) {
				return
			}
			continue
		}
		now := s.clk.Now()
		e, ok := s.earliest()
		if !ok {
			if !waitFor(timer, 0, s.wake, ctx) {
				return
			}
			continue
		}

		lead := e.next.Sub(now)
		switch {
		case lead <= 0:
			// 已经错过目标时刻（例如机器刚从休眠恢复），立即触发并记录实际偏差。
			// 名额已满时本次触发留在表里等名额：先去等唤醒信号（名额释放或换表），
			// 不能为了这一个触发把整个调度循环停下来。
			if s.fire(ctx, e, e.next, now) && !waitFor(timer, 0, s.wake, ctx) {
				return
			}

		case lead > calibrateLead:
			// 先睡到补校窗口的起点，再决定是否需要补校。
			if !waitFor(timer, lead-calibrateLead, s.wake, ctx) {
				return
			}

		default:
			if s.staleCalibration(now) {
				s.markCalibrateAttempt(now)
				// 补校在后台进行，不阻塞调度循环；进入 settle 窗口后会按最新偏移重算等待。
				go s.calibrateAsync(ctx)
			}
			fired, err := s.waitTarget(ctx, e.next)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				log.Printf("任务 %s（%s）等待目标时刻失败: %v", e.task.Describe.Name, e.task.ID, err)
				continue
			}
			if s.fire(ctx, e, e.next, fired) && !waitFor(timer, 0, s.wake, ctx) {
				return
			}
		}
	}
}

// waitTarget 等到目标时刻，分两段：
//
//  1. 先睡到目标时刻前 calibrateSettle；
//  2. 再让 clock 等真正的目标时刻——它在入口重新读取偏移，deadline 由那份偏移算出
//     （等待期间再完成的补校也会反映在返回的触发时刻上）。
//
// 于是「触发前完成的补校」会作用于本次触发；若第一段结束时已进入 settle 窗口
// （或已过点），第二段直接用当前偏移触发。两段都可被 ctx 取消，全程不忙等，
// 收尾只有 clock 自身的 3ms busy-wait。
func (s *Scheduler) waitTarget(ctx context.Context, target time.Time) (time.Time, error) {
	if err := s.sleepUntil(ctx, target.Add(-calibrateSettle)); err != nil {
		return time.Time{}, err
	}
	return s.clk.WaitUntilContext(ctx, target)
}

// sleepUntil 按校准后的时钟睡到 at，可被 ctx 取消；已经过点时立即返回。
func (s *Scheduler) sleepUntil(ctx context.Context, at time.Time) error {
	d := at.Sub(s.clk.Now())
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// calibrateAsync 在后台补校一次时钟，失败只记日志、沿用旧偏移照常触发。
// 它在本轮 settle 窗口之前完成时，waitTarget 的第二段会用到新偏移。
func (s *Scheduler) calibrateAsync(ctx context.Context) {
	if err := s.cal.Calibrate(ctx); err != nil && ctx.Err() == nil {
		log.Printf("触发前的 NTP 补校失败: %v", err)
	}
}

// fire 重排下一次触发并异步分派本次触发。返回 true 表示全局并发已满、本次触发
// 仍在等名额：它既不销毁也不重复（next 保留在过去的触发时刻），调度循环先去处理
// 暂停、换表和其它到点任务，等 releaseSlot 唤醒后再回到这里重试。
//
// 触发前要确认这条 entry 仍是当前调度表的成员：调度循环可能在 waitTarget 里
// 持着一个旧快照睡了几秒，期间任务可能已被删除或停用（SetTasks 重建了表）。
//
// 延后补跑时 fired 是真正发起分派的时刻（循环用当时的 now 重试），于是运行历史里
// 的 started 与下一次触发都从这一刻算，不会把等待名额的时间显示成准时。
func (s *Scheduler) fire(ctx context.Context, e *entry, scheduled, fired time.Time) bool {
	if !s.current(e) {
		log.Printf("任务 %s（%s）已不在调度表中，丢弃本次触发", e.task.Describe.Name, e.task.ID)
		return false
	}

	if !s.tryAcquireSlot() {
		return true
	}

	started := fired
	base := scheduled
	if started.After(base) {
		base = started
	}
	next := nextFire(e.sched, base)

	if !s.dispatchFire(ctx, e, scheduled, started) {
		s.releaseSlot()
	}
	s.setNext(e, next)
	return false
}

// dispatchFire 分派一次触发。返回 false 表示这次没有真正开始运行，调用方负责归还名额。
func (s *Scheduler) dispatchFire(ctx context.Context, e *entry, scheduled, started time.Time) bool {
	// 等名额期间任务可能已被删除或停用。
	if !s.current(e) {
		log.Printf("任务 %s（%s）已不在调度表中，丢弃本次触发", e.task.Describe.Name, e.task.ID)
		return false
	}
	if s.Paused() {
		// 等待目标时刻期间被暂停：本次触发不发出，只排下一次。
		log.Printf("调度已暂停，跳过任务 %s（%s）的本次触发", e.task.Describe.Name, e.task.ID)
		return false
	}
	params, err := e.task.RunParams()
	if err != nil {
		log.Printf("任务 %s（%s）本次触发跳过: %v", e.task.Describe.Name, e.task.ID, err)
		return false
	}
	if !s.markBusy(e.task.ID) {
		log.Printf("任务 %s（%s）上一次运行尚未结束，跳过本次触发", e.task.Describe.Name, e.task.ID)
		return false
	}

	req := runner.FireRequest{
		Task:   e.task,
		Params: params,
		Meta: runner.Meta{
			TaskID:      e.task.ID,
			Mode:        string(e.task.Mode),
			RunID:       runner.NewRunID(started),
			ScheduledMs: scheduled.UnixMilli(),
			FiredMs:     started.UnixMilli(),
			OffsetMs:    millis(s.clk.Offset()),
			RTTMs:       millis(s.clk.RTT()),
		},
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	s.cancels[e.task.ID] = cancel
	s.mu.Unlock()
	go func() {
		defer s.releaseSlot()
		defer s.clearBusy(e.task.ID)
		s.handler.Fire(runCtx, req)
	}()
	return true
}

// current 报告 e 是否仍是当前调度表里的条目。SetTasks 每次都重建 entries，
// 所以指针相等就等价于「同一次换表留下的成员」——被删掉或停用的任务不在里面。
func (s *Scheduler) current(e *entry) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.currentLocked(e)
}

func (s *Scheduler) currentLocked(e *entry) bool {
	for _, item := range s.entries {
		if item == e {
			return true
		}
	}
	return false
}

// setNext 把 e 的下一次触发时刻写回调度表；e 已不在表里时什么都不做。
func (s *Scheduler) setNext(e *entry, next time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.currentLocked(e) {
		e.next = next
	}
}

// tryAcquireSlot 尝试占用一个全局并发名额；名额已满时立即返回 false。
// 它绝不阻塞：唯一的调度循环一旦停在这里，所有任务都不再触发。
func (s *Scheduler) tryAcquireSlot() bool {
	select {
	case s.slots <- struct{}{}:
		return true
	default:
		return false
	}
}

// releaseSlot 归还名额，并唤醒调度循环重新评估因名额满而延后的触发。
func (s *Scheduler) releaseSlot() {
	<-s.slots
	s.poke()
}

// earliest 返回下一次触发时刻最早的任务。
func (s *Scheduler) earliest() (*entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var best *entry
	for _, e := range s.entries {
		if e.next.IsZero() {
			continue
		}
		if best == nil || e.next.Before(best.next) {
			best = e
		}
	}
	return best, best != nil
}

// staleCalibration 报告是否需要补校。刚尝试过的 5 分钟内不再重复尝试。
func (s *Scheduler) staleCalibration(now time.Time) bool {
	if s.cal == nil {
		return false
	}
	s.mu.Lock()
	lastAttempt := s.lastCalibrateAttempt
	s.mu.Unlock()
	if now.Sub(lastAttempt) < calibrationMaxAge {
		return false
	}
	last := s.cal.LastCalibration()
	return last.IsZero() || now.Sub(last) > calibrationMaxAge
}

func (s *Scheduler) markCalibrateAttempt(now time.Time) {
	s.mu.Lock()
	s.lastCalibrateAttempt = now
	s.mu.Unlock()
}

func (s *Scheduler) markBusy(taskID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy[taskID] {
		return false
	}
	s.busy[taskID] = true
	return true
}

func (s *Scheduler) clearBusy(taskID string) {
	s.mu.Lock()
	delete(s.busy, taskID)
	cancel := s.cancels[taskID]
	delete(s.cancels, taskID)
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Cancel 请求停止任务正在进行的运行；返回 false 表示该任务当前没有运行。
func (s *Scheduler) Cancel(taskID string) bool {
	s.mu.Lock()
	cancel, ok := s.cancels[taskID]
	s.mu.Unlock()
	if ok {
		cancel()
	}
	return ok
}

// poke 唤醒调度循环重新计算。
func (s *Scheduler) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// waitFor 用同一个 timer 等待 d（d <= 0 表示只等唤醒信号）。
// 返回 false 表示 ctx 已取消。
func waitFor(timer *time.Timer, d time.Duration, wake <-chan struct{}, ctx context.Context) bool {
	if d <= 0 {
		select {
		case <-wake:
		case <-ctx.Done():
			return false
		}
		return true
	}
	timer.Reset(d)
	select {
	case <-timer.C:
	case <-wake:
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
	case <-ctx.Done():
		timer.Stop()
		return false
	}
	return true
}

func millis(d time.Duration) float64 {
	return float64(d) / float64(time.Millisecond)
}
