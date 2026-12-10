package nativeui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"pulse/internal/service"
)

var statusFilters = []string{"全部", "已启用", "运行中", "异常", "已停用"}

func (a *App) pageTasks(c *ui.Context, tk *theme.Tokens) {
	pageHeader(c, tk, "任务运控中心", func() {
		if iconButton(c, "添加任务", lucide.Plus(), action.ButtonProps{Variant: action.Primary}).Clicked() {
			a.openAdd()
		}
	})
	rows := a.filterTasks()
	layout.ScrollArea(c, layout.ScrollAreaProps{Fade: true}, func() {
		ui.Column(c).Padding(20, 28, 40, 28).Gap(20).Children(func() {
			a.kpiDeck(c, tk)
			a.taskToolbar(c, tk, rows)
			a.taskList(c, tk, rows)
		})
	}).Grow(1).Basis(0).MinHeight(0)
}

func (a *App) kpiDeck(c *ui.Context, tk *theme.Tokens) {
	enabled, running := 0, 0
	var soonest *service.TaskRow
	for i := range a.tasks.Tasks {
		t := &a.tasks.Tasks[i]
		if t.Enabled {
			enabled++
		}
		if t.Running {
			running++
		}
		if t.Enabled && t.NextAtMs > 0 && (soonest == nil || t.NextAtMs < soonest.NextAtMs) {
			soonest = t
		}
	}

	nextValue, nextSub := "—", "暂无启用中的任务"
	if soonest != nil {
		nextValue = countdownText(*soonest, a.now)
		nextSub = soonest.Name
	} else if a.tasks.Paused {
		nextSub = "调度已暂停"
	}

	p95Value, p95Sub := "—", "还没有触发偏差样本"
	if a.clock.P95Ms != nil {
		p95Value = fmt.Sprintf("±%.2f ms", absFloat(*a.clock.P95Ms))
		p95Sub = fmt.Sprintf("采样 %d 次 · P50 %.2f ms", a.clock.SkewCount, valueOr(a.clock.P50Ms, 0))
	}

	var base *service.ServerRow
	for i := range a.clock.Servers {
		if a.clock.Servers[i].State == service.ServerBase {
			base = &a.clock.Servers[i]
			break
		}
	}
	baseValue, baseSub, baseBadge := "—", "还没有可用的授时基准源", "未锁定"
	baseTone := toneMuted
	if base != nil {
		baseValue = base.Addr
		baseSub = fmt.Sprintf("RTT %.1f ms · 抖动 %.2f ms", base.RTTMs, base.JitterMs)
		baseBadge = fmt.Sprintf("Stratum %d", base.Stratum)
		baseTone = toneBrand
	}

	grid := layout.Grid(c, layout.GridProps{MaxItemWidth: 232, MaxColumns: 4, Gap: 14})
	grid.Children(func() {
		kpiCard(c, tk, kpiProps{
			accent:    tk.Orange,
			dot:       toneRun,
			label:     "当前活跃任务",
			badgeTone: toneRun,
			badge:     strconv.Itoa(running) + " 运行中",
			value:     strconv.Itoa(enabled) + " / " + strconv.Itoa(len(a.tasks.Tasks)) + " 项",
			mono:      true,
			sub:       strconv.Itoa(enabled) + " 启用调度 · " + strconv.Itoa(len(a.tasks.Tasks)-enabled) + " 暂停守护",
		})
		kpiCard(c, tk, kpiProps{
			accent:    tk.Primary,
			label:     "最近脉冲倒计时",
			badgeTone: toneOK,
			badge:     "准时待命",
			value:     nextValue,
			valueTone: toneRun,
			mono:      true,
			sub:       nextSub,
		})
		kpiCard(c, tk, kpiProps{
			accent:    tk.Success,
			label:     "触发偏差 P95",
			badgeTone: toneOK,
			badge:     "微秒级对齐",
			value:     p95Value,
			valueTone: toneOK,
			mono:      true,
			sub:       p95Sub,
		})
		kpiCard(c, tk, kpiProps{
			accent:    tk.Purple,
			label:     "授时基准同步源",
			badgeTone: baseTone,
			badge:     baseBadge,
			value:     baseValue,
			mono:      true,
			sub:       baseSub,
		})
	})
}

type kpiProps struct {
	accent    ui.Color
	dot       tone
	label     string
	badgeTone tone
	badge     string
	value     string
	valueTone tone
	mono      bool
	sub       string
}

func kpiCard(c *ui.Context, tk *theme.Tokens, p kpiProps) {
	card := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined})
	card.Padding(14, 18).Gap(6).Clip()
	card.Children(func() {
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(3).Background(p.accent).IgnoreInput(true)
		ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
				if p.dot != toneMuted {
					statusDot(c, tk, p.dot)
				}
				ui.Text(c, p.label).FontSize(12).FontWeight(500).TextColor(tk.TextDescription).SingleLine()
			})
			statusChip(c, tk, p.badgeTone, p.badge)
		})
		value := ui.Text(c, p.value).FontSize(22).FontWeight(600).SingleLine()
		if p.valueTone == toneMuted {
			value.TextColor(tk.Text)
		} else {
			value.TextColor(toneColor(tk, p.valueTone))
		}
		if p.mono {
			value.Font("monospace").FontFeatures("tnum")
		}
		ui.Text(c, p.sub).FontSize(12).TextColor(tk.TextTertiary).SingleLine()
	})
}

func (a *App) taskToolbar(c *ui.Context, tk *theme.Tokens, rows []service.TaskRow) {
	counts := a.statusCounts()
	labels := make([]string, len(statusFilters))
	for i, label := range statusFilters {
		labels[i] = label + " " + strconv.Itoa(counts[i])
	}
	bar := ui.Row(c).Gap(12).AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap()
	bar.Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Box(c).Width(240).Children(func() {
				field.SearchBar(c, &a.search, field.SearchBarProps{
					Placeholder: "搜索任务名称或文件路径...",
					Size:        theme.Small,
				})
			})
			field.Select(c, &a.kind, field.SelectProps{
				Options: []field.SelectOption{
					{Value: "all", Label: "全部类型 (Lua / Exe)"},
					{Value: "lua", Label: "Lua 脚本"},
					{Value: "exe", Label: "Exe 原生程序"},
				},
				Size: theme.Small,
			})
			action.Segmented(c, &a.status, labels, action.SegmentedProps{Size: theme.Small})
		})
		ui.Row(c).Gap(10).AlignItems(ui.Center).Shrink(0).Children(func() {
			if a.tasks.Syncing {
				display.Text(c, "正在扫描任务目录…", display.TextProps{Type: display.TextSecondary, FontSize: 13})
			}
			display.Text(c, fmt.Sprintf("共 %d / %d 项", len(rows), len(a.tasks.Tasks)), display.TextProps{
				Type: display.TextSecondary, FontSize: 13,
			})
			toggle := ui.Row(c).Padding(2).Gap(2).Radius(tk.BorderRadius).Background(tk.FillTertiary)
			toggle.Children(func() {
				if action.ActionIcon(c, lucide.LayoutGrid(), action.ActionIconProps{
					Size: theme.Small, Active: a.mode == viewMatrix, Title: "看板矩阵视图",
				}).Clicked() {
					a.mode = viewMatrix
				}
				if action.ActionIcon(c, lucide.AlignLeft(), action.ActionIconProps{
					Size: theme.Small, Active: a.mode == viewStreamline, Title: "流式精简视图",
				}).Clicked() {
					a.mode = viewStreamline
				}
			})
		})
	})
}

func (a *App) taskList(c *ui.Context, tk *theme.Tokens, rows []service.TaskRow) {
	if len(rows) == 0 {
		deck := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined})
		deck.Padding(60, 24)
		deck.Children(func() {
			display.Empty(c, display.EmptyProps{
				Icon:  lucide.Search(),
				Title: "没有找到匹配的任务项",
				Action: func() {
					if b := action.Button(c, "清除当前筛选条件", action.ButtonProps{Size: theme.Small}); b.Clicked() {
						a.search = ""
						a.kind = "all"
						a.status = 0
					}
				},
			})
		})
		return
	}
	if a.mode == viewMatrix {
		grid := layout.Grid(c, layout.GridProps{MaxItemWidth: 248, MaxColumns: 5, Gap: 16})
		grid.Children(func() {
			for _, t := range rows {
				a.taskCard(c, tk, t)
			}
		})
		return
	}
	list := ui.Column(c).Gap(10)
	list.Children(func() {
		a.streamlineHeader(c, tk)
		for _, t := range rows {
			a.streamlineRow(c, tk, t)
		}
	})
}

func (a *App) taskCard(c *ui.Context, tk *theme.Tokens, t service.TaskRow) {
	card := layout.Block(c.Key(t.ID), layout.BlockProps{Variant: layout.BlockOutlined, Clickable: true})
	card.MinHeight(264).Clip()
	if t.Running {
		card.Border(1, tk.Primary)
	}
	if !t.Enabled {
		card.Opacity(0.68)
	}
	card.Children(func() {
		a.cardTop(c, tk, t)
		a.cardCadence(c, tk, t)
		a.cardMetrics(c, tk, t)
		a.cardFoot(c, tk, t)
	})
	a.cardMenu(c, t, card)
	if card.Clicked() {
		a.openDetail(t.ID)
	}
}

func (a *App) cardTop(c *ui.Context, tk *theme.Tokens, t service.TaskRow) {
	block := ui.Column(c).Padding(16, 16, 12, 16).Gap(8)
	block.Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			emblem := ui.Row(c).Size(36, 36).Radius(10).Center().Shrink(0).Background(kindFill(tk, t.Kind))
			emblem.Children(func() {
				ui.Icon(c, kindIcon(t.Kind)).FontSize(20).TextColor(kindColor(tk, t.Kind))
				st, _ := taskStatus(t)
				ui.Box(c).Absolute().Right(-3).Top(-3).Size(9, 9).Radius(5).
					Background(toneColor(tk, st)).Shadow(0, 0, 0, 2, tk.BgContainer)
			})
			ui.Text(c, t.Name).FontSize(15).LineHeight(1.35).FontWeight(600).TextColor(tk.Text).
				Grow(1).Basis(0).MinWidth(0).SingleLine()
			on := t.Enabled
			sw := choice.Switch(c, &on, choice.SwitchProps{Size: theme.Small})
			sw.Label(toggleLabel(t.Enabled))
			if on != t.Enabled {
				a.setEnabled(t.ID, on)
			}
		})
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			display.Tag(c, string(t.Kind), display.TagProps{
				Variant: display.TagBorderless,
				Color:   kindTagColor(t.Kind),
				Size:    theme.Small,
			})
			display.Tag(c, string(t.Mode), display.TagProps{
				Variant: display.TagFilled,
				Size:    theme.Small,
			})
			st, label := taskStatus(t)
			statusChip(c, tk, st, label)
		})
	})
}

func (a *App) cardCadence(c *ui.Context, tk *theme.Tokens, t service.TaskRow) {
	block := ui.Row(c).Margin(0, 16, 0, 16).Padding(10, 12).Radius(tk.BorderRadiusSM).
		Background(tk.FillTertiary).Gap(8).AlignItems(ui.Center).Justify(ui.SpaceBetween)
	block.Children(func() {
		next := "—"
		if t.Enabled && t.NextAtMs > 0 {
			next = "下次 " + t.Next
		}
		pill := ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0)
		pill.Children(func() {
			ui.Icon(c, lucide.Clock()).FontSize(13).Shrink(0).TextColor(tk.TextTertiary)
			ui.Text(c, next).FontSize(13).LineHeight(1.35).TextColor(tk.TextSecondary).SingleLine()
		})
		overlay.Tooltip(c, pill, "原始 Cron: "+t.Cron, overlay.TooltipProps{})
		miniTag(c, tk, countdownText(t, a.now), toneRun)
	})
}

func (a *App) cardMetrics(c *ui.Context, tk *theme.Tokens, t service.TaskRow) {
	row := ui.Row(c).Padding(10, 16, 12, 16).Gap(16).AlignItems(ui.Start)
	row.Children(func() {
		first := ui.Column(c).Grow(1).Basis(0).Gap(4)
		first.Children(func() {
			ui.Text(c, "最近对齐偏差").FontSize(12).LineHeight(1.35).TextColor(tk.TextTertiary).SingleLine()
			precisionTag(c, t.SkewMs)
		})
		second := ui.Column(c).Gap(4).Shrink(0).AlignItems(ui.End)
		second.Children(func() {
			ui.Text(c, "最近执行耗时").FontSize(12).LineHeight(1.35).TextColor(tk.TextTertiary).SingleLine()
			ui.Text(c, t.Duration).Font("monospace").FontFeatures("tnum").FontSize(14).
				FontWeight(600).TextColor(tk.Text).SingleLine()
		})
	})
}

func (a *App) cardFoot(c *ui.Context, tk *theme.Tokens, t service.TaskRow) {
	foot := ui.Column(c).Padding(10, 16, 12, 16).Gap(8).InsetShadow(0, 1, 0, 0, tk.BorderSecondary)
	foot.Children(func() {
		path := ui.Text(c, t.Path).Font("monospace").FontSize(12).LineHeight(1.35).TextColor(tk.TextTertiary).SingleLine()
		overlay.Tooltip(c, path, t.Path, overlay.TooltipProps{})
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			a.runButton(c, tk, t, "立即运行", "停止")
			if b := softButton(c, tk, "日志", toneRun); b.Clicked() {
				a.openLogs(t.ID)
			}
			if b := action.Button(c, "配置", action.ButtonProps{Size: theme.Small, Variant: action.Text}); b.Clicked() {
				a.openDetail(t.ID)
			}
		})
	})
}

func (a *App) streamlineHeader(c *ui.Context, tk *theme.Tokens) {
	row := ui.Row(c).Padding(8, 14).Gap(10).AlignItems(ui.Center)
	row.Children(func() {
		ui.Box(c).Width(14)
		columnLabel(c, tk, "任务名称 / 路径", 0)
		columnLabel(c, tk, "运行模式", streamlineTags)
		columnLabel(c, tk, "Cron 调度", streamlineCron)
		columnLabel(c, tk, "下次触发", streamlineNextWidth)
		columnLabel(c, tk, "最近偏差", streamlineSkew)
		columnLabel(c, tk, "耗时", streamlineDuration)
		columnLabel(c, tk, "启用", streamlineSwitch)
		columnLabel(c, tk, "操作", streamlineActions)
	})
	row.Justify(ui.Start)
	row.AlignSelf(ui.Stretch)
}

const (
	streamlineTags      = float32(92)
	streamlineCron      = float32(108)
	streamlineNextWidth = float32(94)
	streamlineSkew      = float32(88)
	streamlineDuration  = float32(60)
	streamlineSwitch    = float32(36)
	streamlineActions   = float32(132)
)

func columnLabel(c *ui.Context, tk *theme.Tokens, label string, width float32) {
	cell := ui.Box(c).Shrink(0)
	if width > 0 {
		cell.Width(width)
	} else {
		cell.Grow(1).Basis(0)
	}
	cell.Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(tk.TextDescription).SingleLine()
	})
}

func (a *App) streamlineRow(c *ui.Context, tk *theme.Tokens, t service.TaskRow) {
	row := ui.ButtonBase(c.Key(t.ID)).Label(t.Name).Row().Padding(10, 14).Gap(10).
		AlignItems(ui.Center).Radius(tk.BorderRadius).Border(1, tk.BorderSecondary).
		Background(tk.BgContainer).AlignSelf(ui.Stretch).Cursor(ui.CursorPointer)
	if t.Running {
		row.Border(1, tk.Primary)
	} else if row.Hovered() {
		row.Border(1, tk.Border)
	}
	if !t.Enabled {
		row.Opacity(0.68)
	}
	row.Children(func() {
		st, _ := taskStatus(t)
		ui.Box(c).Width(14).Shrink(0).AlignItems(ui.Center).Children(func() {
			statusDot(c, tk, st)
		})
		name := ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2)
		name.Children(func() {
			ui.Text(c, t.Name).FontSize(13).FontWeight(600).TextColor(tk.Text).SingleLine()
			ui.Text(c, t.Path).Font("monospace").FontSize(11).TextColor(tk.TextTertiary).SingleLine()
		})
		ui.Box(c).Width(streamlineTags).Shrink(0).Children(func() {
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				display.Tag(c, string(t.Kind), display.TagProps{
					Variant: display.TagBorderless, Color: kindTagColor(t.Kind), Size: theme.Small,
				})
				ui.Text(c, string(t.Mode)).FontSize(11).TextColor(tk.TextSecondary).SingleLine()
			})
		})
		cellText(c, tk, t.Cron, tk.TextSecondary, streamlineCron, t.Cron)
		cellText(c, tk, streamlineNext(t), tk.TextDescription, streamlineNextWidth, "")
		ui.Box(c).Width(streamlineSkew).Shrink(0).Children(func() {
			precisionTag(c, t.SkewMs)
		})
		ui.Box(c).Width(streamlineDuration).Shrink(0).Children(func() {
			ui.Text(c, t.Duration).Font("monospace").FontFeatures("tnum").FontSize(12).
				TextColor(tk.Text).SingleLine()
		})
		ui.Box(c).Width(streamlineSwitch).Shrink(0).Children(func() {
			on := t.Enabled
			sw := choice.Switch(c, &on, choice.SwitchProps{Size: theme.Small})
			sw.Label(toggleLabel(t.Enabled))
			if on != t.Enabled {
				a.setEnabled(t.ID, on)
			}
		})
		ui.Row(c).Width(streamlineActions).Shrink(0).Gap(6).Justify(ui.End).Children(func() {
			a.runButton(c, tk, t, "运行", "停止")
			if b := softButton(c, tk, "日志", toneRun); b.Clicked() {
				a.openLogs(t.ID)
			}
		})
	})
	a.cardMenu(c, t, row)
	if row.Clicked() {
		a.openDetail(t.ID)
	}
}

func streamlineNext(t service.TaskRow) string {
	if !t.Enabled {
		return "已停用"
	}
	return t.Next
}

func cellText(c *ui.Context, tk *theme.Tokens, text string, color ui.Color, width float32, tip string) {
	cell := ui.Box(c).Width(width).Shrink(0)
	cell.Children(func() {
		t := ui.Text(c, text).Font("monospace").FontFeatures("tnum").FontSize(12).TextColor(color).SingleLine()
		if tip != "" {
			overlay.Tooltip(c, t, tip, overlay.TooltipProps{})
		}
	})
}

func (a *App) runButton(c *ui.Context, tk *theme.Tokens, t service.TaskRow, label, stopLabel string) {
	if t.Running {
		b := action.Button(c, stopLabel, action.ButtonProps{Size: theme.Small})
		b.TextColor(tk.Error).Border(1, tk.ErrorBorder)
		if b.Clicked() {
			a.stopTask(t.ID)
		}
		return
	}
	if b := iconButton(c, label, lucide.Zap(), action.ButtonProps{Size: theme.Small}); b.Clicked() {
		a.runTask(t.ID)
	}
}

func softButton(c *ui.Context, tk *theme.Tokens, label string, t tone) ui.Element {
	bg, fg := toneFill(tk, t)
	b := action.Button(c, label, action.ButtonProps{Size: theme.Small})
	b.Background(bg).TextColor(fg).Border(1, bg)
	return b
}

func (a *App) cardMenu(c *ui.Context, t service.TaskRow, target ui.Element) {
	items := []overlay.MenuItem{
		{Key: "open-path", Label: "打开路径", Icon: lucide.FolderOpen()},
		{Key: "copy-path", Label: "复制路径", Icon: lucide.Copy()},
		{Divider: true},
		{Key: "delete", Label: "删除", Icon: lucide.Trash2(), Danger: true},
	}
	switch overlay.ContextMenu(c, target, overlay.DropdownMenuProps{Items: items}) {
	case "open-path":
		if err := openTaskPath(t.Path); err != nil {
			a.toastError("打开路径失败", err)
		}
	case "copy-path":
		c.WriteClipboard(t.Path)
		a.toastSuccess("已复制！", t.Path)
	case "delete":
		a.askDelete(t)
	}
}

func (a *App) statusCounts() [5]int {
	var counts [5]int
	tasks := a.tasks.Tasks
	counts[0] = len(tasks)
	for _, t := range tasks {
		if t.Enabled {
			counts[1]++
		}
		if t.Running {
			counts[2]++
		}
		if t.Status == service.StatusFailed || t.Status == service.StatusServeAbnormal {
			counts[3]++
		}
		if !t.Enabled {
			counts[4]++
		}
	}
	return counts
}

func (a *App) filterTasks() []service.TaskRow {
	query := strings.ToLower(strings.TrimSpace(a.search))
	rows := make([]service.TaskRow, 0, len(a.tasks.Tasks))
	for _, t := range a.tasks.Tasks {
		if a.kind != "all" && string(t.Kind) != a.kind {
			continue
		}
		switch a.status {
		case 1:
			if !t.Enabled {
				continue
			}
		case 2:
			if !t.Running {
				continue
			}
		case 3:
			if t.Status != service.StatusFailed && t.Status != service.StatusServeAbnormal {
				continue
			}
		case 4:
			if t.Enabled {
				continue
			}
		}
		if query != "" &&
			!strings.Contains(strings.ToLower(t.Name), query) &&
			!strings.Contains(strings.ToLower(t.Path), query) {
			continue
		}
		rows = append(rows, t)
	}
	return rows
}

func absFloat(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func valueOr(v *float64, fallback float64) float64 {
	if v == nil {
		return fallback
	}
	return *v
}
