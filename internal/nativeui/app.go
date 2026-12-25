package nativeui

import (
	"reflect"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"pulse/internal/nativeui/clock"
	"pulse/internal/nativeui/logs"
	"pulse/internal/nativeui/settings"
	"pulse/internal/service"
)

const (
	syncInterval   = time.Second
	detailRunLimit = 3
	sidebarWidth   = 232
	qrRunLimit     = 256
)

var (
	beijingZone = time.FixedZone("UTC+8", 8*60*60)
	lightTheme  = buildTheme(false)
	darkTheme   = buildTheme(true)
)

func buildTheme(dark bool) *ui.Theme {
	tk := theme.Default().Tokens(dark)
	th := *theme.Default().Theme(dark)
	thumbAlpha, hoverAlpha, activeAlpha := float32(0.20), float32(0.36), float32(0.52)
	if dark {
		thumbAlpha, hoverAlpha, activeAlpha = 0.22, 0.38, 0.54
	}
	th.ScrollbarStyle = ui.ScrollbarStyle{
		TrackWidth: 12,
		ThumbWidth: 6,
		MinLength:  36,
		Thumb:      tk.Text.Alpha(thumbAlpha),
		Hover:      tk.Text.Alpha(hoverAlpha),
		Active:     tk.Text.Alpha(activeAlpha),
	}
	return &th
}

func applyTheme(c *ui.Context) {
	if c.Theme().Dark {
		c.SetTheme(darkTheme)
		return
	}
	c.SetTheme(lightTheme)
}

type pageID int

const (
	pageTasks pageID = iota
	pageLogs
	pageClock
	pageSettings
)

var pageIDs = []struct {
	id   pageID
	name string
}{
	{pageTasks, "tasks"},
	{pageLogs, "logs"},
	{pageClock, "clock"},
	{pageSettings, "settings"},
}

type viewMode int

const (
	viewMatrix viewMode = iota
	viewStreamline
)

type App struct {
	pulse *service.Pulse
	ctx   *ui.Context

	page    pageID
	mode    viewMode
	now     time.Time
	synced  time.Time
	syncing bool

	toasts []feedback.ToastProps

	tasks service.TaskList
	clock service.ClockState

	writeGen uint64

	search      string
	status      int
	hoverScript string
	stackActive map[string]string

	kpiGrid  gridWidth
	taskGrid gridWidth

	dataGen    uint64
	model      *tasksModel
	countdowns map[string]countdownEntry

	detail  detailState
	servers serversState

	confirm     *confirmSpec
	confirmOpen bool
	confirmBusy bool

	create createState
	clone  cloneState

	qr qrGate

	logsPage     *logs.Page
	clockPage    *clockpage.Page
	settingsPage *settings.Page
}

func New(pulse *service.Pulse) *App {
	a := &App{pulse: pulse, countdowns: make(map[string]countdownEntry)}
	a.logsPage = logs.New(a)
	a.clockPage = clockpage.New(a)
	a.settingsPage = settings.New(a)
	return a
}

func (a *App) View(c *ui.Context) {
	a.ctx = c
	applyTheme(c)
	a.flushToasts(c)
	a.advance(c)
	tk := theme.TokensOf(c)
	root := ui.Column(c).Fill()
	if !c.Vibrancy() {
		root.Background(tk.BgLayout)
	}
	root.Children(func() {
		ui.Row(c).Grow(1).Basis(0).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			a.sidebar(c, tk)
			a.mainArea(c, tk)
		})
		feedback.ToastHost(c, feedback.ToastHostProps{Placement: feedback.ToastTopRight})
		a.modalDetail(c, tk)
		a.modalServers(c, tk)
		a.modalConfirm(c, tk)
		a.modalCreate(c, tk)
		a.modalClone(c, tk)
		a.modalQR(c, tk)
	})
}

// advance 记下本帧的时间，并排下一次唤醒。
// 界面上随时间变化的只有秒级的东西（侧栏原子钟、任务与扫码倒计时），
// 所以对齐到下一个整秒唤醒一次就够：其余时间不产生帧，也就不重建元素树。
func (a *App) advance(c *ui.Context) {
	a.now = time.Now()
	if !a.syncing && a.now.Sub(a.synced) >= syncInterval {
		a.synced = a.now
		a.sync()
	}
	c.After(time.Second - time.Duration(a.now.Nanosecond()))
}

// tasksChanged 报告两次刷新之间有没有要重画的变化。
// CountdownSec 是按当前时刻算出的展示值，界面每个整秒自己重算，不算数据变化。
func tasksChanged(old, next service.TaskList) bool {
	if old.RunningCount != next.RunningCount || old.Syncing != next.Syncing ||
		old.Paused != next.Paused || old.ScanError != next.ScanError ||
		old.HistoryError != next.HistoryError || len(old.Tasks) != len(next.Tasks) {
		return true
	}
	for i := range next.Tasks {
		before, after := old.Tasks[i], next.Tasks[i]
		before.CountdownSec, after.CountdownSec = 0, 0
		if !reflect.DeepEqual(before, after) {
			return true
		}
	}
	return false
}

// clockChanged 报告授时状态里界面要用的部分有没有变化。
// BeijingTime 与 LastCalibration 是按当前时刻算出的展示值，整秒重绘时就地取新的，
// 不必为它们另排一帧。
func clockChanged(old, next service.ClockState) bool {
	old.BeijingTime, next.BeijingTime = "", ""
	old.LastCalibration, next.LastCalibration = "", ""
	return !reflect.DeepEqual(old, next)
}

func (a *App) sync() {
	if a.syncing {
		return
	}
	a.syncing = true
	gen := a.writeGen
	detailID := ""
	if a.detail.open && !a.detail.dirty() {
		detailID = a.detail.id
	}
	go func() {
		list, listErr := a.pulse.ListTasks()
		state, clockErr := a.pulse.ClockState()
		runs, runsErr := a.pulse.ListRuns("", qrRunLimit)
		var detail service.TaskDetail
		var detailErr error
		if detailID != "" {
			detail, detailErr = a.pulse.GetTask(detailID, detailRunLimit)
		}
		mygo.RunOnMain(func() {
			a.syncing = false
			if gen != a.writeGen {
				a.invalidate()
				return
			}
			changed := false
			if listErr != nil {
				a.toastError("刷新任务列表失败", listErr)
			} else {
				changed = tasksChanged(a.tasks, list)
				a.tasks = list
			}
			if clockErr != nil {
				a.toastError("加载授时状态失败", clockErr)
			} else {
				changed = clockChanged(a.clock, state) || changed
				a.clock = state
			}
			if runsErr != nil {
				a.toastError("刷新扫码状态失败", runsErr)
			} else if a.qr.adopt(runs, a.tasks.Tasks) {
				changed = true
			}
			if detailID != "" {
				// 详情弹窗每秒都在看新的运行数据，打开时就按秒重绘。
				a.adoptDetail(detailID, detail, detailErr)
				changed = true
			}
			if a.page == pageSettings {
				if a.settingsPage.Sync() {
					changed = true
				}
			}
			// 数据真的变了才补排一帧，让调度触发、运行结束这类非本地操作
			// 立刻显示；没有变化时空闲仍是每秒一帧。
			if changed {
				a.dataGen++
				a.invalidate()
			}
		})
	}()
}

func (a *App) adoptDetail(id string, detail service.TaskDetail, err error) {
	if !a.detail.open || a.detail.dirty() || a.detail.id != id {
		return
	}
	if !a.hasTask(id) {
		a.detail.open = false
		return
	}
	if err != nil {
		return
	}
	a.detail.adopt(detail)
}

func (a *App) hasTask(id string) bool {
	for _, t := range a.tasks.Tasks {
		if t.ID == id {
			return true
		}
	}
	return false
}

func (a *App) ShowPage(name string) {
	for _, p := range pageIDs {
		if p.name == name {
			a.gotoPage(p.id)
			return
		}
	}
}

func (a *App) gotoPage(id pageID) {
	if a.page == id {
		return
	}
	a.page = id
	switch id {
	case pageLogs:
		a.logsPage.Sync()
	case pageSettings:
		a.settingsPage.Sync()
	}
	a.invalidate()
}

func (a *App) invalidate() {
	if a.ctx != nil {
		a.ctx.Invalidate()
	}
}

func (a *App) toastError(title string, err error) {
	message := err.Error()
	a.queueToast(feedback.ToastProps{
		ID:          "error:" + title + ":" + message,
		Title:       title,
		Description: message,
		Type:        feedback.ToastError,
		Timeout:     6 * time.Second,
	})
}

func (a *App) toastSuccess(title, description string) {
	a.queueToast(feedback.ToastProps{
		ID:          "success:" + title + ":" + description,
		Title:       title,
		Description: description,
		Type:        feedback.ToastSuccess,
	})
}

func (a *App) queueToast(props feedback.ToastProps) {
	a.toasts = append(a.toasts, props)
	a.invalidate()
}

func (a *App) flushToasts(c *ui.Context) {
	queued := a.toasts
	if len(queued) == 0 {
		return
	}
	a.toasts = nil
	for _, props := range queued {
		feedback.ShowToast(c, props)
	}
}

func (a *App) refreshTasks() {
	list, err := a.pulse.ListTasks()
	if err != nil {
		a.toastError("刷新任务列表失败", err)
		return
	}
	a.tasks = list
	a.dataGen++
}

func (a *App) refreshClock() {
	state, err := a.pulse.ClockState()
	if err != nil {
		a.toastError("加载授时状态失败", err)
		return
	}
	a.clock = state
	a.dataGen++
}

func (a *App) background(failTitle string, run func() error) {
	go func() {
		err := run()
		mygo.RunOnMain(func() {
			if err != nil {
				a.toastError(failTitle, err)
			} else {
				a.refreshTasks()
			}
			a.invalidate()
		})
	}()
}

func (a *App) clockText() (string, string) {
	calibrated := a.now.Add(time.Duration(a.clock.OffsetMs * float64(time.Millisecond)))
	stamp := calibrated.In(beijingZone).Format("15:04:05.000")
	return stamp[:8], stamp[8:]
}
