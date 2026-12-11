package nativeui

import (
	"fmt"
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
	tickInterval   = 200 * time.Millisecond
	syncInterval   = time.Second
	detailRunLimit = 3
	sidebarWidth   = 232
	qrRunLimit     = 256
)

var beijingZone = time.FixedZone("UTC+8", 8*60*60)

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

	search string
	status int

	detail  detailState
	servers serversState

	confirm     *confirmSpec
	confirmOpen bool
	confirmBusy bool

	create createState

	qr qrGate

	logsPage     *logs.Page
	clockPage    *clockpage.Page
	settingsPage *settings.Page
}

func New(pulse *service.Pulse) *App {
	a := &App{pulse: pulse}
	a.logsPage = logs.New(a)
	a.clockPage = clockpage.New(a)
	a.settingsPage = settings.New(a)
	return a
}

func (a *App) View(c *ui.Context) {
	a.ctx = c
	theme.Apply(c)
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
		a.modalQR(c, tk)
	})
}

func (a *App) advance(c *ui.Context) {
	a.now = time.Now()
	if !a.syncing && a.now.Sub(a.synced) >= syncInterval {
		a.synced = a.now
		a.sync()
	}
	c.After(tickInterval)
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
			if listErr != nil {
				a.toastError("刷新任务列表失败", listErr)
			} else {
				a.tasks = list
			}
			if clockErr != nil {
				a.toastError("加载授时状态失败", clockErr)
			} else {
				a.clock = state
			}
			if runsErr != nil {
				a.toastError("刷新扫码状态失败", runsErr)
			} else {
				a.qr.adopt(runs, a.tasks.Tasks)
			}
			if detailID != "" {
				a.adoptDetail(detailID, detail, detailErr)
			}
			a.invalidate()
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
}

func (a *App) refreshClock() {
	state, err := a.pulse.ClockState()
	if err != nil {
		a.toastError("加载授时状态失败", err)
		return
	}
	a.clock = state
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
	at := calibrated.In(beijingZone)
	return at.Format("15:04:05"), fmt.Sprintf(".%03d", at.Nanosecond()/int(time.Millisecond))
}
