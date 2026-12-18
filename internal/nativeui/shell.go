package nativeui

import (
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"pulse/locales"
)

var navPages = []struct {
	id    pageID
	label string
}{
	{pageTasks, "任务运控"},
	{pageLogs, "执行日志"},
	{pageClock, "高精授时"},
	{pageSettings, "系统设置"},
}

func navIcon(id pageID) *ui.SVG {
	switch id {
	case pageTasks:
		return lucide.LayoutGrid()
	case pageLogs:
		return lucide.AlignLeft()
	case pageClock:
		return lucide.Clock()
	}
	return lucide.Settings()
}

func (a *App) sidebar(c *ui.Context, tk *theme.Tokens) {
	side := ui.Column(c).Width(sidebarWidth).Shrink(0).Padding(16, 12).Gap(12).
		Background(tk.BgContainer).InsetShadow(-1, 0, 0, 0, tk.BorderSecondary)
	side.Children(func() {
		a.brand(c, tk)
		a.navList(c, tk)
		ui.Box(c).Grow(1).Basis(0)
		a.heartbeat(c, tk)
	})
}

func (a *App) brand(c *ui.Context, tk *theme.Tokens) {
	row := ui.Row(c).Gap(10).Padding(4, 8, 12, 8).AlignItems(ui.Center).
		InsetShadow(0, -1, 0, 0, tk.BorderSecondary)
	row.Children(func() {
		emblem := ui.Row(c).Size(30, 30).Radius(8).Center().Shrink(0).Background(tk.Primary)
		emblem.Children(func() {
			ui.Icon(c, lucide.Activity()).FontSize(18).TextColor(tk.PrimaryForeground)
		})
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "pulse").FontSize(17).FontWeight(600).TextColor(tk.Text).SingleLine()
			display.Tag(c, "v2.0", display.TagProps{
				Variant: display.TagBorderless,
				Color:   display.TagOrange,
				Size:    theme.Small,
			})
		})
	})
}

func (a *App) navList(c *ui.Context, tk *theme.Tokens) {
	list := ui.Column(c).Gap(2)
	list.Children(func() {
		for _, p := range navPages {
			a.navItem(c, tk, p.id, p.label)
		}
	})
}

func (a *App) navItem(c *ui.Context, tk *theme.Tokens, id pageID, label string) {
	active := a.page == id
	row := ui.ButtonBase(c.Key(id)).Label(label).Row().Height(38).PaddingX(12).Gap(10).
		AlignItems(ui.Center).Justify(ui.Start).Radius(tk.BorderRadius).Cursor(ui.CursorPointer)
	hovered := row.Hovered()
	switch {
	case active && hovered:
		row.Background(tk.FillSecondary)
	case active, hovered:
		row.Background(tk.FillTertiary)
	}
	text, glyph := tk.TextSecondary, tk.TextDescription
	if active {
		text, glyph = tk.Text, tk.Text
	}
	row.Children(func() {
		ui.Icon(c, navIcon(id)).FontSize(18).Shrink(0).TextColor(glyph)
		ui.Text(c, label).FontSize(14).FontWeight(500).TextColor(text).SingleLine()
		if id == pageTasks {
			badgeCount := a.tasks.RunningCount
			if entry := a.qr.firstWaiting(); entry != nil {
				ui.Box(c).Grow(1)
				tagColor := display.TagWarning
				label := "待扫码"
				if entry.isInput() {
					label = locales.InputWaitingBadge()
				} else if a.qr.expireAny() {
					tagColor = display.TagError
				}
				display.Tag(c, label, display.TagProps{
					Variant: display.TagSolid,
					Color:   tagColor,
					Size:    theme.Small,
					Round:   true,
				})
			} else if badgeCount > 0 {
				ui.Box(c).Grow(1)
				display.Tag(c, strconv.Itoa(badgeCount), display.TagProps{
					Variant: display.TagSolid,
					Color:   display.TagInfo,
					Size:    theme.Small,
					Round:   true,
				})
			}
		}
	})
	if row.Clicked() {
		a.gotoPage(id)
	}
}

func (a *App) heartbeat(c *ui.Context, tk *theme.Tokens) {
	box := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined})
	box.Padding(12).Gap(8)
	box.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Text(c, "原子校准时钟").FontSize(12).FontWeight(600).TextColor(tk.Text).SingleLine()
			ui.Row(c).Gap(5).AlignItems(ui.Center).Shrink(0).Children(func() {
				statusDot(c, tk, toneOK)
				ui.Text(c, "已锁定").FontSize(12).TextColor(tk.Success).SingleLine()
			})
		})
		clock, millis := a.clockText()
		ui.Row(c).AlignItems(ui.End).Justify(ui.SpaceBetween).Children(func() {
			ui.Text(c, clock).Font("monospace").FontFeatures("tnum").FontSize(16).
				FontWeight(600).TextColor(tk.Text).SingleLine()
			ui.Text(c, millis).Font("monospace").FontFeatures("tnum").FontSize(12).
				TextColor(tk.Primary).SingleLine()
		})
		ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Text(c, "NTP 偏移量").FontSize(12).TextColor(tk.TextDescription).SingleLine()
			ui.Text(c, signed(a.clock.OffsetMs)+" ms").Font("monospace").FontFeatures("tnum").
				FontSize(12).TextColor(tk.Text).SingleLine()
		})
	})
}

func (a *App) mainArea(c *ui.Context, tk *theme.Tokens) {
	area := ui.Column(c).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Stretch)
	area.Children(func() {
		if a.tasks.Paused {
			alert := feedback.Alert(c, "调度已暂停 · cron 不再触发新运行（可从托盘菜单恢复）", feedback.AlertProps{
				Type: feedback.Warning,
			})
			alert.Margin(12, 28, 0, 28)
		}
		a.qrGlobalBanner(c, tk)
		switch a.page {
		case pageTasks:
			a.pageTasks(c, tk)
		case pageLogs:
			a.logsPage.View(c)
		case pageClock:
			a.clockPage.View(c)
		default:
			a.settingsPage.View(c)
		}
	})
}

func pageHeader(c *ui.Context, tk *theme.Tokens, title string, actions func()) {
	header := ui.Row(c).Height(64).Shrink(0).PaddingX(28).AlignItems(ui.Center).
		Justify(ui.SpaceBetween).Background(tk.BgContainer).InsetShadow(0, -1, 0, 0, tk.BorderSecondary)
	header.Children(func() {
		ui.Text(c, title).FontSize(18).FontWeight(600).TextColor(tk.Text).SingleLine()
		if actions != nil {
			ui.Row(c).Gap(10).AlignItems(ui.Center).Shrink(0).Children(actions)
		}
	})
}

func iconButton(c *ui.Context, label string, svg *ui.SVG, props action.ButtonProps) ui.Element {
	b := action.StyleButton(c, ui.ButtonBase(c).Label(label), "", props)
	b.Children(func() {
		ui.Icon(c, svg).FontSize(14).Shrink(0)
		ui.Text(c, label).SingleLine()
	})
	return b
}

func growField(c *ui.Context, build func()) {
	box := ui.Box(c).Grow(1).Basis(0).AlignItems(ui.Stretch)
	box.Children(build)
}
