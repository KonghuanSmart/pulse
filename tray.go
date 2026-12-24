package main

import (
	"context"
	_ "embed"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"

	"pulse/internal/service"
)

// trayIcon 与 trayIconPaused 都是 32×32 PNG：前者由 resources/icon.png 缩放而来，
// 后者是调度暂停时用的置灰版本。
//
//go:embed resources/tray.png
var trayIcon []byte

//go:embed resources/tray-paused.png
var trayIconPaused []byte

// toolTipInterval 是托盘 ToolTip 的刷新间隔。
const toolTipInterval = time.Second

// trayUI 持有托盘图标与菜单项，并把主程序状态刷进 ToolTip 与菜单。
// 托盘回调运行在主线程，状态读取都是跨线程安全的。
type trayUI struct {
	ctx  context.Context
	core *service.Core
	// openPage 把界面切到指定页面，托盘菜单的「今日统计」用它打开日志页。
	openPage func(string)

	tray *mygo.Tray
	menu *mygo.Menu

	showItem      *mygo.MenuItem
	pauseItem     *mygo.MenuItem
	calibrateItem *mygo.MenuItem
	todayItem     *mygo.MenuItem
	nextItem      *mygo.MenuItem
	autostartItem *mygo.MenuItem

	// pausedShown 是图标当前显示的暂停状态，避免重复 SetIcon。
	pausedShown bool
	// lastTip 是上一次写进托盘的 ToolTip，避免每秒重复设置。
	lastTip string
}

// startTray 创建托盘图标与菜单。只能在应用就绪、主窗口建好之后调用。
func startTray(ctx context.Context, core *service.Core, openPage func(string)) *trayUI {
	t := &trayUI{ctx: ctx, core: core, openPage: openPage}

	t.showItem = &mygo.MenuItem{
		Label: "显示主窗口",
		Click: func(*mygo.MenuItem, *mygo.Window) { showMainWindow() },
	}
	t.pauseItem = &mygo.MenuItem{
		Type:  mygo.MenuItemCheckbox,
		Label: "暂停全部调度",
		Click: t.togglePause,
	}
	t.calibrateItem = &mygo.MenuItem{
		Label: "立即校准 NTP",
		Click: t.calibrate,
	}
	t.todayItem = &mygo.MenuItem{
		Label: "今日 0 成功·0 失败",
		Click: t.openLogs,
	}
	t.nextItem = &mygo.MenuItem{
		Label:    "下次 —",
		Disabled: true,
	}
	t.autostartItem = &mygo.MenuItem{
		Type:    mygo.MenuItemCheckbox,
		Label:   "开机自启",
		Checked: mygo.App.OpenAtLogin(),
		Click:   t.toggleAutostart,
	}

	t.menu = mygo.NewMenu([]*mygo.MenuItem{
		t.showItem,
		t.pauseItem,
		t.calibrateItem,
		mygo.Separator(),
		t.todayItem,
		t.nextItem,
		mygo.Separator(),
		t.autostartItem,
		{Label: "打开数据目录", Click: t.openDataDir},
		updater.MenuItem(),
		{Label: "退出", Click: t.quit},
	})

	tray, err := mygo.NewTray(mygo.TrayOptions{ID: "pulse", Icon: trayIcon, ToolTip: "Pulse"})
	if err != nil {
		log.Printf("创建托盘图标失败: %v", err)
		return nil
	}
	t.tray = tray
	// 不带菜单，单击才会走到 OnClick；右键在这里临时挂上菜单。
	tray.OnClick(toggleMainWindow)
	tray.OnRightClick(t.openMenu)
	go t.watchToolTip()
	return t
}

// showMainWindow 把主窗口从托盘或最小化状态恢复到前台。
func showMainWindow() {
	if mainWindow == nil {
		return
	}
	if mainWindow.IsMinimized() {
		mainWindow.Restore()
	}
	mainWindow.Show()
	mainWindow.Focus()
}

// toggleMainWindow 是托盘左键单击：可见时收进托盘，隐藏或最小化时恢复。
func toggleMainWindow() {
	if mainWindow == nil {
		return
	}
	if mainWindow.IsVisible() && !mainWindow.IsMinimized() {
		mainWindow.Hide()
		return
	}
	showMainWindow()
}

// showTrayHint 在首次把窗口收进托盘时提示一次。
func showTrayHint() {
	if !mygo.NotificationsSupported() {
		log.Printf("系统不支持桌面通知，跳过「已最小化到托盘」提示")
		return
	}
	n := mygo.NewNotification(mygo.NotificationOptions{
		ID:    "hidden-to-tray",
		Title: "pulse",
		Body:  "已最小化到托盘",
	})
	if err := n.Show(); err != nil {
		log.Printf("显示托盘提示失败: %v", err)
	}
}

func (t *trayUI) watchToolTip() {
	t.refreshToolTip()
	ticker := time.NewTicker(toolTipInterval)
	defer ticker.Stop()
	for {
		select {
		case <-t.ctx.Done():
			return
		case <-ticker.C:
			t.refreshToolTip()
		}
	}
}

func (t *trayUI) refreshToolTip() {
	paused := t.core.Paused()
	t.showPausedIcon(paused)

	parts := []string{}
	if paused {
		parts = append(parts, "已暂停")
	} else if next, _, ok := t.core.ScheduleNext(); ok {
		parts = append(parts, "下次 "+next.In(time.Local).Format("15:04:05"))
	}
	if offset, ok := t.offsetMs(); ok {
		parts = append(parts, "偏差 "+formatOffset(offset))
	}
	tip := "Pulse"
	if len(parts) > 0 {
		tip += " · " + strings.Join(parts, " · ")
	}
	if tip == t.lastTip {
		return
	}
	t.lastTip = tip
	t.tray.SetToolTip(tip)
}

// showPausedIcon 在暂停状态变化时换用置灰图标。
func (t *trayUI) showPausedIcon(paused bool) {
	if t.pausedShown == paused {
		return
	}
	t.pausedShown = paused
	icon := trayIcon
	if paused {
		icon = trayIconPaused
	}
	if err := t.tray.SetIcon(icon, false); err != nil {
		log.Printf("更新托盘图标失败: %v", err)
	}
}

// openMenu 是托盘右键单击：把最新状态写进菜单项后弹出，关闭后摘掉菜单，
// 让左键单击继续走 OnClick。
func (t *trayUI) openMenu() {
	t.refreshMenu()
	t.tray.SetMenu(t.menu)
	t.tray.PopUpMenu()
	t.tray.SetMenu(nil)
}

// refreshMenu 把暂停、偏差、今日统计、下次触发与自启状态写进菜单项：
// 托盘菜单每次弹出前都会重建快照，直接改字段即可。
func (t *trayUI) refreshMenu() {
	paused := t.core.Paused()
	t.pauseItem.Checked = paused

	if ok, fail, err := t.core.TodayRuns(); err != nil {
		t.todayItem.Label = "今日统计不可用"
		log.Printf("统计今日运行记录失败: %v", err)
	} else {
		t.todayItem.Label = fmt.Sprintf("今日 %d 成功·%d 失败", ok, fail)
	}

	if offset, ok := t.offsetMs(); ok {
		t.calibrateItem.Badge = formatOffset(offset)
	} else {
		t.calibrateItem.Badge = ""
	}

	if paused {
		t.nextItem.Label = "下次 — 调度已暂停"
	} else if next, name, ok := t.core.ScheduleNext(); ok {
		t.nextItem.Label = "下次 " + next.In(time.Local).Format("15:04:05") + " " + truncateName(name)
	} else {
		t.nextItem.Label = "下次 —"
	}

	t.autostartItem.Checked = mygo.App.OpenAtLogin()
}

func (t *trayUI) togglePause(item *mygo.MenuItem, _ *mygo.Window) {
	t.core.SetPaused(item.Checked)
	t.showPausedIcon(item.Checked)
}

func (t *trayUI) calibrate(*mygo.MenuItem, *mygo.Window) {
	go func() {
		if _, err := t.core.Sampler().Sample(t.ctx); err != nil {
			if t.ctx.Err() != nil {
				return
			}
			log.Printf("托盘触发的 NTP 校准失败: %v", err)
			mygo.Dialog.Error("NTP 校准失败", err.Error())
		}
	}()
}

func (t *trayUI) openLogs(*mygo.MenuItem, *mygo.Window) {
	showMainWindow()
	if t.openPage != nil {
		t.openPage("logs")
	}
}

func (t *trayUI) toggleAutostart(item *mygo.MenuItem, _ *mygo.Window) {
	if err := mygo.App.SetOpenAtLogin(item.Checked); err != nil {
		log.Printf("设置开机自启失败: %v", err)
		item.SetChecked(mygo.App.OpenAtLogin())
		go func() { mygo.Dialog.Error("设置开机自启失败", err.Error()) }()
		return
	}
	if item.Checked {
		log.Printf("已登记开机自启")
	} else {
		log.Printf("已取消开机自启")
	}
}

func (t *trayUI) openDataDir(*mygo.MenuItem, *mygo.Window) {
	if err := mygo.Shell.OpenPath(t.core.Dir()); err != nil {
		log.Printf("打开数据目录失败: %v", err)
		go func() { mygo.Dialog.Error("打开数据目录失败", err.Error()) }()
	}
}

func (t *trayUI) quit(*mygo.MenuItem, *mygo.Window) {
	go func() {
		if n := t.core.RunningCount(); n > 0 {
			res, err := mygo.Dialog.Message(mygo.MessageOptions{
				Type:               mygo.MessageWarning,
				Title:              "退出 pulse",
				Message:            fmt.Sprintf("还有 %d 个任务正在运行，退出会先停止它们。", n),
				Buttons:            []string{"退出", "取消"},
				DefaultButton:      1,
				CancelButton:       1,
				DestructiveButtons: []int{0},
			})
			if err != nil {
				log.Printf("退出确认失败: %v", err)
				return
			}
			if res.Button != 0 {
				return
			}
		}
		mygo.App.Quit()
	}()
}

// offsetMs 返回当前时钟偏差（毫秒）；从未校准过时报告 false。
func (t *trayUI) offsetMs() (float64, bool) {
	clk := t.core.Clock()
	if clk.LastCalibration().IsZero() {
		return 0, false
	}
	return float64(clk.Offset()) / float64(time.Millisecond), true
}

func formatOffset(ms float64) string {
	return fmt.Sprintf("%+.1f ms", ms)
}

func truncateName(name string) string {
	const maxRunes = 8
	runes := []rune(name)
	if len(runes) <= maxRunes {
		return name
	}
	return string(runes[:maxRunes]) + "…"
}
