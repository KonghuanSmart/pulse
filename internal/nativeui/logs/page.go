package logs

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"pulse/internal/luaexec"
	"pulse/internal/service"
)

// Deps 是日志页从应用侧需要的全部能力。页面不直接访问 service.Pulse，
// 由应用侧注入取数、清空、提示与重绘。
type Deps interface {
	// Tasks 返回任务列表，用于左侧目标任务下拉。
	Tasks() (service.TaskList, error)
	// Runs 返回某任务最近的运行记录，最新优先。
	Runs(taskID string, limit int) ([]service.RunRow, error)
	// OutputWindow 返回一次运行最近 maxLines 行的输出窗口。
	OutputWindow(taskID, runID string, maxLines int) (service.RunOutput, error)
	// ClearLog 清空一次运行的输出，运行历史保留。
	ClearLog(taskID, runID string) error
	// ToastError 弹出失败提示。
	ToastError(title string, err error)
	// Invalidate 请求下一帧，用于剪贴板回执等异步结果落地。
	Invalidate()
	// Visible 报告本页当前是否在显示，决定是否轮询进行中的运行。
	Visible() bool
}

const (
	runLimit     = 50
	windowBase   = 2000
	windowMax    = 20000
	pollInterval = 800 * time.Millisecond
	retryGate    = time.Second
	taskRefresh  = time.Second
	copyFeedback = 1500 * time.Millisecond

	rowEstimate  = float32(22)
	renderBuffer = 8
	bottomSlack  = float32(24)
	rowLineBox   = float32(1.75)

	railWidth = float32(320)
)

type logLine struct {
	no     int
	ts     string
	stream string
	text   string
}

type viewKey struct {
	runID   string
	lines   int
	dropped int
	query   string
	onlyErr bool
}

// Page 是执行日志页：任务与运行选择、终端窗体与虚拟滚动的日志区。
type Page struct {
	dep Deps

	tasks   []service.TaskRow
	tasksAt time.Time

	runs     []service.RunRow
	runsTask string
	runsAt   time.Time
	runsOK   bool
	runsFail bool

	taskID string
	runID  string
	// pending 是 Select 显式指定、还没被运行列表确认过的运行号：
	// 列表拉回来时若它已被清理，就落到空态，不再静默换成别的运行。
	pending string

	output      *service.RunOutput
	raw         []service.LogLineView
	lines       []service.LogLineView
	view        []logLine
	rowHeights  []float32
	measured    map[int]float32
	viewBuilt   bool
	viewKey     viewKey
	windowLimit int
	earlierDone bool

	query   string
	onlyErr bool
	follow  bool

	scroll   ui.ScrollState
	held     bool
	viewH    float32
	viewW    float32
	anchorNo int

	copiedUntil time.Time
	cleared     map[string]bool
	clearOpen   bool

	tasksBusy bool
	runsBusy  bool
	loadBusy  bool
	pollBusy  bool
	clearBusy bool

	loadAt   time.Time
	loadFail bool
	pollAt   time.Time
	now      time.Time
}

// New 建立一个日志页。dep 由应用侧实现并持有。
func New(dep Deps) *Page {
	return &Page{
		dep:         dep,
		follow:      true,
		windowLimit: windowBase,
		measured:    map[int]float32{},
		cleared:     map[string]bool{},
	}
}

// Sync 丢弃运行列表快照，让下一次渲染重新拉列表：应用侧在触发一次新运行后、
// 或每次进入本页时调用，这样新出现的运行不会停在旧快照里。
func (p *Page) Sync() {
	mygo.RunOnMain(func() {
		p.forgetRuns()
		p.dep.Invalidate()
	})
}

// Select 切到指定任务与运行：runID 为空时选该任务最近一次运行，
// 并让运行列表与输出都重新加载。页面此时可能还不可见，所以这里只写状态，
// 读盘留给下一次渲染。
func (p *Page) Select(taskID, runID string) {
	mygo.RunOnMain(func() {
		p.taskID = taskID
		p.runID = runID
		p.pending = runID
		p.resetOutput()
		p.forgetRuns()
		p.dep.Invalidate()
	})
}

// View 画出整页：页头、左侧运行栏、右侧终端窗体。
func (p *Page) View(c *ui.Context) {
	p.now = c.Now()
	p.sync()
	if p.runActive() && p.dep.Visible() {
		c.After(pollInterval)
	}
	p.rebuildView()
	tk := theme.TokensOf(c)
	root := ui.Column(c).Grow(1).Basis(0).MinHeight(0).AlignItems(ui.Stretch)
	if !c.Vibrancy() {
		root.Background(tk.BgLayout)
	}
	root.Children(func() {
		p.header(c, tk)
		p.body(c, tk)
		p.clearDialog(c, tk)
	})
}

func (p *Page) body(c *ui.Context, tk *theme.Tokens) {
	row := ui.Row(c).Grow(1).Basis(0).MinHeight(0).Padding(16, 28, 24, 28).
		Gap(16).AlignItems(ui.Stretch)
	row.Children(func() {
		p.rail(c, tk)
		p.terminal(c)
	})
}

func (p *Page) sync() {
	p.refreshTasks()
	p.refreshRuns()
	p.refreshOutput()
}

// forgetRuns 丢弃运行列表快照：下一次渲染重新拉取，旧行在结果到达前继续显示。
func (p *Page) forgetRuns() {
	p.runsTask, p.runsOK, p.runsFail = "", false, false
	p.runsAt = time.Time{}
}

func (p *Page) refreshTasks() {
	if p.tasksBusy {
		return
	}
	if p.now.Sub(p.tasksAt) < taskRefresh && !p.tasksAt.IsZero() {
		return
	}
	p.tasksAt = p.now
	p.tasksBusy = true
	go func() {
		list, err := p.dep.Tasks()
		mygo.RunOnMain(func() {
			p.tasksBusy = false
			if err != nil {
				p.fail("刷新任务列表失败", err)
			} else {
				p.tasks = list.Tasks
			}
			p.dep.Invalidate()
		})
	}()
}

// refreshRuns 按每秒节拍重拉运行列表：选中运行结束后状态能跟上，
// 选中的运行不活动时也能发现新出现的运行。taskID 为空时拉取全部任务的运行。
func (p *Page) refreshRuns() {
	if p.runsBusy {
		return
	}
	if p.runsFail && p.now.Sub(p.runsAt) < retryGate {
		return
	}
	if p.runsOK && p.runsTask == p.taskID && p.now.Sub(p.runsAt) < taskRefresh {
		return
	}
	taskID := p.taskID
	p.runsAt = p.now
	p.runsBusy = true
	go func() {
		runs, err := p.dep.Runs(taskID, runLimit)
		mygo.RunOnMain(func() {
			p.runsBusy = false
			if p.taskID != taskID {
				p.dep.Invalidate()
				return
			}
			if err != nil {
				p.runsFail = true
				p.fail("加载运行记录失败", err)
			} else {
				p.adoptRuns(runs, taskID)
			}
			p.dep.Invalidate()
		})
	}()
}

func (p *Page) adoptRuns(runs []service.RunRow, taskID string) {
	p.runsFail = false
	p.runs, p.runsTask, p.runsOK = runs, taskID, true
	if p.hasRun(p.runID) {
		p.pending = ""
		return
	}
	if p.pending != "" {
		p.pending = ""
		p.runID = ""
		p.resetOutput()
		return
	}
	next := ""
	if len(runs) > 0 {
		next = runs[0].ID
	}
	p.selectRun(next)
}

func (p *Page) refreshOutput() {
	if p.runID == "" {
		if p.output != nil {
			p.resetOutput()
		}
		return
	}
	if p.output == nil || p.output.RunID != p.runID {
		if p.loadBusy || p.pollBusy {
			return
		}
		if p.loadFail && p.now.Sub(p.loadAt) < retryGate {
			return
		}
		p.loadAt = p.now
		p.loadOutput(true)
		return
	}
	if p.pollBusy || p.loadBusy {
		return
	}
	if p.runActive() && p.dep.Visible() && p.now.Sub(p.pollAt) >= pollInterval {
		p.pollAt = p.now
		p.pollOutput()
	}
}

// staleOutput 报告一次读取的结果是否已在读取期间过期：任务、运行或窗口变了。
func (p *Page) staleOutput(taskID, runID string, limit int) bool {
	return p.taskID != taskID || p.runID != runID || p.windowLimit != limit
}

// loadOutput 在 goroutine 里读取当前运行窗口。wholesale 为真时整窗替换，
// 并丢弃按行号缓存的行高。
func (p *Page) loadOutput(wholesale bool) {
	if p.loadBusy || p.pollBusy || p.runID == "" {
		return
	}
	filterTaskID, runTaskID, runID, limit := p.taskID, p.selectedRunTaskID(), p.runID, p.windowLimit
	p.loadBusy = true
	go func() {
		data, err := p.dep.OutputWindow(runTaskID, runID, limit)
		mygo.RunOnMain(func() {
			p.loadBusy = false
			if p.staleOutput(filterTaskID, runID, limit) {
				p.dep.Invalidate()
				return
			}
			if err != nil {
				p.loadFail = true
				p.fail("读取运行输出失败", err)
			} else {
				p.loadFail = false
				p.adopt(data, wholesale)
			}
			p.dep.Invalidate()
		})
	}()
}

func (p *Page) pollOutput() {
	if p.pollBusy || p.runID == "" {
		return
	}
	filterTaskID, runTaskID, runID, limit := p.taskID, p.selectedRunTaskID(), p.runID, p.windowLimit
	p.pollBusy = true
	go func() {
		data, err := p.dep.OutputWindow(runTaskID, runID, limit)
		mygo.RunOnMain(func() {
			p.pollBusy = false
			if p.staleOutput(filterTaskID, runID, limit) {
				p.dep.Invalidate()
				return
			}
			if err != nil {
				p.fail("刷新运行输出失败", err)
				p.dep.Invalidate()
				return
			}
			p.adopt(data, false)
			if !data.Active {
				p.runsOK = false
			}
			p.dep.Invalidate()
		})
	}()
}

func (p *Page) adopt(data service.RunOutput, wholesale bool) {
	prev := p.output
	if prev == nil || prev.RunID != data.RunID {
		p.replaceWindow(data.Lines)
		p.output = &data
		p.viewBuilt = false
		return
	}
	if wholesale || windowShrank(*prev, data) {
		p.replaceWindow(data.Lines)
	} else if merged, ok := mergeLines(*prev, data, p.raw); ok {
		p.raw = merged
		p.lines = visibleLines(merged)
	} else {
		p.replaceWindow(data.Lines)
	}
	if prev.Active && !data.Active {
		p.earlierDone = false
	}
	p.output = &data
	p.viewBuilt = false
}

func (p *Page) replaceWindow(raw []service.LogLineView) {
	p.raw = cloneLines(raw)
	p.lines = visibleLines(p.raw)
	p.measured = map[int]float32{}
}

func windowShrank(prev, next service.RunOutput) bool {
	return len(next.Lines) < len(prev.Lines) || next.Dropped < prev.Dropped
}

func mergeLines(prev, next service.RunOutput, raw []service.LogLineView) ([]service.LogLineView, bool) {
	shift := next.Dropped - prev.Dropped
	if len(raw) != len(prev.Lines) || shift < 0 || shift > len(raw) {
		return nil, false
	}
	if shift == 0 && len(raw) == len(next.Lines) {
		return raw, true
	}
	keep := len(raw) - shift
	if keep > len(next.Lines) {
		return nil, false
	}
	merged := make([]service.LogLineView, 0, len(next.Lines))
	merged = append(merged, raw[shift:]...)
	merged = append(merged, next.Lines[keep:]...)
	return merged, true
}

func cloneLines(lines []service.LogLineView) []service.LogLineView {
	out := make([]service.LogLineView, len(lines))
	copy(out, lines)
	return out
}

func visibleLines(lines []service.LogLineView) []service.LogLineView {
	out := make([]service.LogLineView, 0, len(lines))
	for _, line := range lines {
		if line.Stream == luaexec.EventStream {
			continue
		}
		out = append(out, line)
	}
	return out
}

func (p *Page) selectRun(id string) {
	p.pending = ""
	if p.runID == id && p.output != nil {
		return
	}
	p.runID = id
	p.resetOutput()
}

func (p *Page) resetOutput() {
	p.output = nil
	p.raw = nil
	p.lines = nil
	p.measured = map[int]float32{}
	p.windowLimit = windowBase
	p.earlierDone = false
	p.held = false
	p.viewBuilt = false
	p.anchorNo = 0
	p.scroll.Y = 0
	p.loadAt = time.Time{}
	p.loadFail = false
	p.pollAt = time.Time{}
}

func (p *Page) hasRun(id string) bool {
	for i := range p.runs {
		if p.runs[i].ID == id {
			return true
		}
	}
	return false
}

func (p *Page) selectedRun() *service.RunRow {
	for i := range p.runs {
		if p.runs[i].ID == p.runID {
			return &p.runs[i]
		}
	}
	return nil
}

// selectedRunTaskID 返回当前选中运行所属的任务 ID：在「全部任务」视图下 p.taskID 为空，
// 读取/清空历史运行输出时必须传该运行自身的 TaskID。
func (p *Page) selectedRunTaskID() string {
	if run := p.selectedRun(); run != nil && run.TaskID != "" {
		return run.TaskID
	}
	return p.taskID
}

func runTaskLabel(r *service.RunRow) string {
	if r == nil {
		return ""
	}
	if r.TaskName != "" {
		return r.TaskName
	}
	return r.TaskID
}

func (p *Page) runActive() bool {
	if run := p.selectedRun(); run != nil && run.Active {
		return true
	}
	return p.output != nil && p.output.Active
}

func (p *Page) fail(title string, err error) {
	p.dep.ToastError(title, err)
}

// rebuildView 按关键字与 stderr 过滤重建可视行，行高从按行号的测量缓存取。
func (p *Page) rebuildView() {
	key := viewKey{runID: p.runID, lines: len(p.lines), query: p.query, onlyErr: p.onlyErr}
	if p.output != nil {
		key.dropped = p.output.Dropped
	}
	if p.viewBuilt && key == p.viewKey {
		return
	}
	p.viewKey, p.viewBuilt = key, true

	base := 0
	if p.output != nil {
		base = p.output.Dropped
	}
	kw := strings.ToLower(strings.TrimSpace(p.query))
	view := make([]logLine, 0, len(p.lines))
	heights := make([]float32, 0, len(p.lines))
	for i, line := range p.lines {
		if p.onlyErr && line.Stream != "err" {
			continue
		}
		if kw != "" && !strings.Contains(strings.ToLower(line.Text), kw) {
			continue
		}
		no := base + i + 1
		view = append(view, logLine{no: no, ts: line.TS, stream: line.Stream, text: line.Text})
		heights = append(heights, p.measured[no])
	}
	p.view, p.rowHeights = view, heights
}

func (p *Page) emptyMessage() string {
	if run := p.selectedRun(); run != nil && p.cleared[run.ID] {
		return "本次运行日志已清空"
	}
	if len(p.lines) > 0 {
		return "无匹配日志行输出"
	}
	return "这次运行还没有输出"
}

func (p *Page) copyLabel() string {
	if !p.copiedUntil.IsZero() && time.Now().Before(p.copiedUntil) {
		return "已复制！"
	}
	if p.output != nil && p.output.Dropped > 0 {
		return "复制当前窗口"
	}
	return "复制全部"
}

func (p *Page) copyLogs(c *ui.Context) {
	if len(p.lines) == 0 {
		return
	}
	var b strings.Builder
	for i, line := range p.lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "[%s] [%s] %s", line.TS, line.Stream, line.Text)
	}
	c.WriteClipboardThen(b.String(), func(err error) {
		if err != nil {
			p.dep.ToastError("复制日志失败", err)
			return
		}
		p.copiedUntil = time.Now().Add(copyFeedback)
		p.dep.Invalidate()
	})
}

func (p *Page) clearLog() {
	if p.clearBusy {
		return
	}
	taskID, runID := p.selectedRunTaskID(), p.runID
	if runID == "" {
		p.clearOpen = false
		return
	}
	p.clearBusy = true
	go func() {
		err := p.dep.ClearLog(taskID, runID)
		mygo.RunOnMain(func() {
			p.clearBusy = false
			if err != nil {
				p.fail("清空运行输出失败", err)
				p.dep.Invalidate()
				return
			}
			p.clearOpen = false
			p.cleared[runID] = true
			if p.runID == runID {
				p.output = nil
				p.raw = nil
				p.lines = nil
				p.measured = map[int]float32{}
				p.viewBuilt = false
				p.loadAt = time.Time{}
			}
			p.dep.Invalidate()
		})
	}()
}
