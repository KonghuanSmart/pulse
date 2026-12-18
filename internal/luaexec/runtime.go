// Package luaexec 在面板进程内执行 .lua 任务。
//
// 每个任务持有常驻的 *lua.LState：首次触发时创建并编译脚本，之后每次触发直接调用
// 已编译的函数；同一任务串行执行；脚本文件内容变化（或状态被 panic 破坏）时重建状态。
// 取消与超时依赖 L.SetContext(ctx)，面板不强行杀 goroutine。
package luaexec

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync"
	"time"

	lua "github.com/yuin/gopher-lua"

	"pulse/internal/clock"
)

// 运行状态，取值与 runner 的运行记录一致。
const (
	StatusOK       = "ok"
	StatusFailed   = "failed"
	StatusTimeout  = "timeout"
	StatusCanceled = "canceled"
)

// Request 是一次 Lua 任务的运行输入。
type Request struct {
	// TaskID 是任务 ID，用于隔离 cookie jar 与持久化 KV。
	TaskID string
	// ScriptPath 是 .lua 任务文件路径。
	ScriptPath string
	// WorkDir 是 pulse.fs 相对路径与 pulse.exec.run 工作目录的基准，
	// 通常是任务目录而不是脚本所在目录（脚本放在共用的脚本库里）。为空时退回脚本所在目录。
	WorkDir string
	// RunID 与 TargetMs 暴露为 pulse.run_id / pulse.target_ms。
	RunID    string
	TargetMs int64
	// Params 是用户参数，暴露为 pulse.args。
	Params map[string]string
	// OnLine 接收每一行日志，stream 取 "out" 或 "err"。
	OnLine func(stream, line string)
	// OnInput 接收 pulse.input 的输入请求，返回接收用户提交键值表的通道；
	// 为 nil 时 pulse.input 直接报错。
	OnInput InputHook
	// Phase 是本次运行阶段：空或 "run" 为运行阶段，"setup" 为配置阶段。
	Phase string
}

// Result 是一次 Lua 运行的观测结果，字段口径与 runner.RunRecord 对齐。
type Result struct {
	Status string
	Code   int
	Error  string
	// StartupMs 是从开始执行到首行日志的耗时，毫秒。
	StartupMs float64
	// FinishedMs 是运行结束的 UTC 毫秒。
	FinishedMs int64
}

// Manager 管理所有 Lua 任务的常驻状态。
type Manager struct {
	dataDir string

	mu       sync.Mutex
	clk      *clock.Clock
	runtimes map[string]*taskRuntime
}

// NewManager 创建运行时管理器。dataDir 是面板数据目录，KV 存在其下的 lua-store/。
// clk 为 nil 时使用未校准的本地时钟，面板完成 NTP 校准后可用 SetClock 替换。
func NewManager(dataDir string, clk *clock.Clock) *Manager {
	if clk == nil {
		clk = clock.New()
	}
	return &Manager{dataDir: dataDir, clk: clk, runtimes: make(map[string]*taskRuntime)}
}

// SetClock 替换运行时使用的时钟。应在开始调度之前调用。
func (m *Manager) SetClock(clk *clock.Clock) {
	if clk == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.clk = clk
}

func (m *Manager) clock() *clock.Clock {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.clk
}

// Run 跑一次 Lua 任务。任务自身的错误（Lua 报错、超时、脚本读不到）体现在 Result 里，
// 不返回 error，调用方据此写运行记录。
func (m *Manager) Run(ctx context.Context, req Request) Result {
	if req.TaskID == "" || req.ScriptPath == "" {
		return Result{Status: StatusFailed, Code: -1, Error: "Lua 运行缺少 task_id 或脚本路径", FinishedMs: nowMs()}
	}
	return m.runtime(req.TaskID).run(ctx, req)
}

// runtime 返回任务的常驻运行时，不存在则创建。这里不碰 taskRuntime 的锁。
func (m *Manager) runtime(taskID string) *taskRuntime {
	m.mu.Lock()
	defer m.mu.Unlock()
	rt, ok := m.runtimes[taskID]
	if !ok {
		rt = &taskRuntime{mgr: m, taskID: taskID}
		m.runtimes[taskID] = rt
	}
	return rt
}

// Close 关闭并移除任务的常驻运行时，释放 LState 与 HTTP 连接。
// lua-store/ 与 secrets/ 下的文件由 task.Store 在删除任务时清掉；这里只释放进程内状态。
func (m *Manager) Close(taskID string) {
	m.mu.Lock()
	rt, ok := m.runtimes[taskID]
	delete(m.runtimes, taskID)
	m.mu.Unlock()
	if !ok {
		return
	}
	rt.close()
}

// close 释放运行时的常驻资源；调用方需保证该任务没有正在进行的运行。
func (rt *taskRuntime) close() {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.resetState()
	if rt.client != nil {
		rt.client.CloseIdleConnections()
	}
}

// taskRuntime 是一个任务的全部常驻状态。
type taskRuntime struct {
	mgr    *Manager
	taskID string

	mu      sync.Mutex
	path    string
	workDir string
	l       *lua.LState
	pulse   *lua.LTable
	fn      *lua.LFunction
	src     [sha256.Size]byte
	// hasSetup 表示当前脚本头部声明了 @setup，走 pulse.setup / pulse.run 双钩子。
	hasSetup bool
	setupFn  *lua.LFunction
	runFn    *lua.LFunction
	broken   bool
	client   *http.Client
	store    *kvStore
	current  *runContext
}

// runContext 是单次运行期间可变的上下文，只在串行执行期间有效。
type runContext struct {
	runID    string
	targetMs int64
	params   map[string]string
	onLine   func(stream, line string)
	onInput  InputHook
	phase    string
	started  time.Time

	firstMs    float64
	firstTaken bool
}

func (rc *runContext) emit(stream, line string) {
	if !rc.firstTaken {
		rc.firstTaken = true
		rc.firstMs = float64(time.Since(rc.started)) / float64(time.Millisecond)
	}
	if rc.onLine != nil {
		rc.onLine(stream, line)
	}
}

func (rc *runContext) firstLineMs() float64 {
	if !rc.firstTaken {
		return 0
	}
	return rc.firstMs
}

func (rt *taskRuntime) run(ctx context.Context, req Request) (res Result) {
	rt.mu.Lock()
	defer rt.mu.Unlock()

	rc := &runContext{
		runID:    req.RunID,
		targetMs: req.TargetMs,
		params:   req.Params,
		onLine:   req.OnLine,
		onInput:  req.OnInput,
		phase:    normalizePhase(req.Phase),
		started:  time.Now(),
	}
	rt.current = rc
	// 脚本在脚本库、任务目录在别处：本次运行的工作目录基准由调用方给。
	rt.workDir = req.WorkDir
	res = Result{Status: StatusOK}
	defer func() {
		rt.current = nil
		res.FinishedMs = nowMs()
		res.StartupMs = rc.firstLineMs()
	}()

	if err := rt.load(req.ScriptPath, rc); err != nil {
		res.Status = StatusFailed
		res.Code = -1
		res.Error = err.Error()
		return res
	}

	if err := ctx.Err(); err != nil {
		res.Status = statusForContext(err)
		res.Code = -1
		res.Error = contextErrorText(err)
		return res
	}

	// 运行期间把 ctx 交给 LState，脚本的死循环与阻塞调用都能被取消。
	previous := rt.l.Context()
	rt.l.SetContext(ctx)
	defer func() {
		if previous != nil {
			rt.l.SetContext(previous)
			return
		}
		rt.l.RemoveContext()
	}()

	if !rt.hasSetup && rc.phase == PhaseSetup {
		res.Status = StatusFailed
		res.Code = -1
		res.Error = "脚本未声明 -- @setup，不能运行配置阶段：请在脚本头部添加 -- @setup 并改用 pulse.setup / pulse.run 双钩子结构"
		return res
	}
	// 双钩子在每次运行开头重新注册：顶层先执行，再按阶段调用对应回调。
	rt.setupFn, rt.runFn = nil, nil
	err, panicked := rt.callScript(rc.phase)
	if err == nil {
		return res
	}

	res.Status = StatusFailed
	res.Code = -1
	res.Error = err.Error()
	if panicked {
		// panic 可能留下不一致的栈，下一轮重建状态。
		rt.broken = true
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		res.Status = statusForContext(ctxErr)
		res.Error = contextErrorText(ctxErr)
	}
	return res
}

// load 保证状态与脚本文件同步：路径或内容变化时重建 LState，然后写入本次运行的上下文。
func (rt *taskRuntime) load(path string, rc *runContext) error {
	if path != rt.path {
		rt.path = path
		rt.resetState()
	}

	source, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("读取 Lua 任务 %s 失败: %w", path, err)
	}
	sum := sha256.Sum256(source)
	if rt.l == nil || rt.broken || sum != rt.src {
		rt.resetState()
		if err := rt.buildState(source); err != nil {
			return err
		}
		rt.src = sum
	}

	rt.bindRun(rc)
	return nil
}

func (rt *taskRuntime) buildState(source []byte) error {
	state := lua.NewState(lua.Options{SkipOpenLibs: true})
	openSandboxLibs(state)
	rt.l = state
	rt.pulse = state.NewTable()
	state.SetGlobal("pulse", rt.pulse)
	rt.hasSetup = hasSetupHeader(source)
	rt.installPulse()

	fn, err := state.Load(bytes.NewReader(source), rt.path)
	if err != nil {
		rt.resetState()
		return fmt.Errorf("编译 Lua 任务 %s 失败: %s", rt.path, errText(err))
	}
	rt.fn = fn
	return nil
}

func (rt *taskRuntime) resetState() {
	if rt.l != nil {
		rt.l.Close()
	}
	rt.l = nil
	rt.pulse = nil
	rt.fn = nil
	rt.hasSetup = false
	rt.setupFn = nil
	rt.runFn = nil
	rt.broken = false
}

// bindRun 把本次运行的上下文写进 pulse 表。
func (rt *taskRuntime) bindRun(rc *runContext) {
	rt.pulse.RawSetString("run_id", lua.LString(rc.runID))
	rt.pulse.RawSetString("target_ms", lua.LNumber(rc.targetMs))
	args := rt.l.NewTable()
	for key, value := range rc.params {
		args.RawSetString(key, lua.LString(value))
	}
	rt.pulse.RawSetString("args", args)
}

// callScript 执行脚本 chunk；声明了 @setup 的脚本先执行顶层，再按阶段调用
// pulse.setup / pulse.run 注册的回调。Lua 报错与 Go 侧 panic 都转成 error，不带崩面板。
func (rt *taskRuntime) callScript(phase string) (err error, panicked bool) {
	defer func() {
		if r := recover(); r != nil {
			panicked = true
			err = fmt.Errorf("脚本运行期 panic: %v", r)
		}
	}()
	if rt.fn == nil {
		return fmt.Errorf("Lua 任务 %s 尚未编译", rt.path), false
	}
	if callErr := rt.callFn(rt.fn); callErr != nil {
		return fmt.Errorf("%s", errText(callErr)), false
	}
	if !rt.hasSetup {
		return nil, false
	}
	var hook *lua.LFunction
	var missing string
	if phase == PhaseSetup {
		hook = rt.setupFn
		missing = "脚本未注册配置回调：请在 app.lua 顶层调用 pulse.setup(fn) 并把配置阶段逻辑放进该函数"
	} else {
		hook = rt.runFn
		missing = "脚本未注册运行回调：请在 app.lua 顶层调用 pulse.run(fn) 并把运行阶段逻辑放进该函数"
	}
	if hook == nil {
		return fmt.Errorf("%s", missing), false
	}
	if callErr := rt.callFn(hook); callErr != nil {
		return fmt.Errorf("%s", errText(callErr)), false
	}
	return nil, false
}

func (rt *taskRuntime) callFn(fn *lua.LFunction) error {
	return rt.l.CallByParam(lua.P{Fn: fn, NRet: 0, Protect: true})
}

// emit 输出一行日志，交给本次运行的回调。
func (rt *taskRuntime) emit(stream, line string) {
	if rt.current == nil {
		return
	}
	rt.current.emit(stream, line)
}

func statusForContext(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return StatusTimeout
	case errors.Is(err, context.Canceled):
		return StatusCanceled
	default:
		return StatusFailed
	}
}

// contextErrorText 把取消/超时归类成界面可读的原因。
func contextErrorText(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "运行被取消"
	case errors.Is(err, context.DeadlineExceeded):
		return "运行超时"
	default:
		return err.Error()
	}
}

// errText 把 Lua 侧的错误对象转成文本，兼容 error("...") 与 error(table) 两种用法。
func errText(err error) string {
	if err == nil {
		return ""
	}
	var apiErr *lua.ApiError
	if errors.As(err, &apiErr) {
		switch obj := apiErr.Object.(type) {
		case lua.LString:
			return string(obj)
		case nil:
		default:
			if obj != nil && obj != lua.LNil {
				return obj.String()
			}
		}
	}
	return err.Error()
}

// stateContext 返回 LState 当前绑定的 ctx，未绑定时退回 background。
func stateContext(l *lua.LState) context.Context {
	if ctx := l.Context(); ctx != nil {
		return ctx
	}
	return context.Background()
}

func nowMs() int64 { return time.Now().UTC().UnixMilli() }
