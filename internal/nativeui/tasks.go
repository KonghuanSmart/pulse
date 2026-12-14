package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/motion"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"pulse/internal/service"
)

var statusFilters = []string{"全部", "已启用", "运行中", "异常", "已停用"}

func (a *App) pageTasks(c *ui.Context, tk *theme.Tokens) {
	pageHeader(c, tk, "任务运控中心", func() {
		if b := iconButton(c, "新建任务", lucide.Plus(), action.ButtonProps{Variant: action.Primary, Size: theme.Small}); b.Clicked() {
			a.openCreate()
		}
	})
	ui.Scroll(c).ScrollbarInsets(6, 2, 6, 0).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Padding(20, 28, 40, 28).Gap(20).Children(func() {
			m := a.tasksModel()
			a.kpiDeck(c, tk, m)
			a.taskToolbar(c, tk, m)
			a.taskList(c, tk, m)
		})
	})
}

func (a *App) kpiDeck(c *ui.Context, tk *theme.Tokens, m *tasksModel) {
	k := m.kpi
	nextValue := "—"
	if k.soonest != nil {
		nextValue = a.countdownText(*k.soonest)
	}

	grid := ui.Grid(c).AlignSelf(ui.Stretch).Gap(kpiGridGap)
	grid.Columns(kpiGridColumns(a.kpiGrid.width(c, grid.Bounds().W)))
	grid.Children(func() {
		kpiCard(c, tk, kpiProps{
			accent:    tk.Orange,
			dot:       toneRun,
			label:     "当前活跃任务",
			badgeTone: toneRun,
			badge:     k.activeBadge,
			value:     k.activeValue,
			mono:      true,
			sub:       k.activeSub,
		})
		kpiCard(c, tk, kpiProps{
			accent:    tk.Primary,
			label:     "最近脉冲倒计时",
			badgeTone: toneOK,
			badge:     "准时待命",
			value:     nextValue,
			valueTone: toneRun,
			mono:      true,
			sub:       k.nextSub,
		})
		kpiCard(c, tk, kpiProps{
			accent:    tk.Success,
			label:     "触发偏差 P95",
			badgeTone: toneOK,
			badge:     "微秒级对齐",
			value:     k.p95Value,
			valueTone: toneOK,
			mono:      true,
			sub:       k.p95Sub,
		})
		kpiCard(c, tk, kpiProps{
			accent:    tk.Purple,
			label:     "授时基准同步源",
			badgeTone: k.baseTone,
			badge:     k.baseBadge,
			value:     k.baseValue,
			mono:      true,
			sub:       k.baseSub,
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

func (a *App) taskToolbar(c *ui.Context, tk *theme.Tokens, m *tasksModel) {
	labels := m.labels
	bar := ui.Row(c).Gap(12).AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap()
	bar.Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Box(c).Width(240).Children(func() {
				field.SearchBar(c, &a.search, field.SearchBarProps{
					Placeholder: "搜索任务名称...",
					Size:        theme.Small,
				})
			})
			action.Segmented(c, &a.status, labels, action.SegmentedProps{Size: theme.Small})
		})
		ui.Row(c).Gap(10).AlignItems(ui.Center).Shrink(0).Children(func() {
			if a.tasks.Syncing {
				display.Text(c, "正在扫描任务目录…", display.TextProps{Type: display.TextSecondary, FontSize: 13})
			}
			display.Text(c, m.total, display.TextProps{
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

func (a *App) taskList(c *ui.Context, tk *theme.Tokens, m *tasksModel) {
	rows := m.rows
	if len(rows) == 0 {
		if len(a.tasks.Tasks) == 0 {
			a.emptyTasks(c, tk)
			return
		}
		deck := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined})
		deck.Padding(60, 24)
		deck.Children(func() {
			display.Empty(c, display.EmptyProps{
				Icon:  lucide.Search(),
				Title: "没有找到匹配的任务项",
				Action: func() {
					if b := action.Button(c, "清除当前筛选条件", action.ButtonProps{Size: theme.Small}); b.Clicked() {
						a.search = ""
						a.status = 0
					}
				},
			})
		})
		return
	}
	if a.mode == viewMatrix {
		a.taskMatrix(c, tk, m.groups)
		return
	}
	groups := m.groups
	nextHover := ""
	list := ui.Column(c).Gap(10)
	list.Children(func() {
		a.streamlineHeader(c, tk)
		for _, g := range groups {
			accent, tint := scriptGroupPalette(tk, g.key)
			for i, t := range g.tasks {
				meta := scriptBadgeMeta{
					key:        g.key,
					scriptPath: g.scriptPath,
					index:      i,
					size:       len(g.tasks),
					accent:     accent,
					tint:       tint,
				}
				if a.streamlineRow(c, tk, t, meta) && meta.size > 1 {
					nextHover = t.Script
				}
			}
		}
	})
	a.syncHoverScript(nextHover)
}

func (a *App) emptyTasks(c *ui.Context, tk *theme.Tokens) {
	deck := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined})
	deck.Padding(60, 24)
	deck.Children(func() {
		display.Empty(c, display.EmptyProps{
			Icon:        lucide.FolderPlus(),
			Title:       "还没有任务",
			Description: "新建或导入任务后将在此显示；同一脚本可克隆出多个独立参数任务。",
			Action: func() {
				if b := action.Button(c, "新建任务", action.ButtonProps{Variant: action.Primary, Size: theme.Small}); b.Clicked() {
					a.openCreate()
				}
			},
		})
	})
}

type scriptGroup struct {
	key        string
	scriptPath string
	tasks      []service.TaskRow
}

func groupTasksByScript(rows []service.TaskRow) []scriptGroup {
	groups := make([]scriptGroup, 0, len(rows))
	index := make(map[string]int, len(rows))
	for _, t := range rows {
		if t.Script == "" {
			groups = append(groups, scriptGroup{key: "id:" + t.ID, tasks: []service.TaskRow{t}})
			continue
		}
		if idx, ok := index[t.Script]; ok {
			groups[idx].tasks = append(groups[idx].tasks, t)
			if groups[idx].scriptPath == "" && t.ScriptPath != "" {
				groups[idx].scriptPath = t.ScriptPath
			}
			continue
		}
		index[t.Script] = len(groups)
		groups = append(groups, scriptGroup{
			key:        t.Script,
			scriptPath: t.ScriptPath,
			tasks:      []service.TaskRow{t},
		})
	}
	return groups
}

type scriptBadgeMeta struct {
	key        string
	scriptPath string
	index      int
	size       int
	accent     ui.Color
	tint       ui.Color
}

func (m scriptBadgeMeta) shared() bool {
	return m.size > 1
}

func (m scriptBadgeMeta) tooltip() string {
	tip := m.scriptPath
	if tip == "" {
		tip = m.key
	}
	return fmt.Sprintf("共用脚本（共 %d 个任务）: %s", m.size, tip)
}

// scriptGroupPalette 按 script-id 稳定分配同脚本家族色，避免筛选或排序变化时颜色跳动。
func scriptGroupPalette(tk *theme.Tokens, key string) (accent, tint ui.Color) {
	var h uint32 = 2166136261
	for i := 0; i < len(key); i++ {
		h ^= uint32(key[i])
		h *= 16777619
	}
	switch h % 4 {
	case 0:
		return tk.Orange, tk.OrangeFillTertiary
	case 1:
		return tk.Purple, tk.Purple.Alpha(0.12)
	case 2:
		return tk.Primary, tk.PrimaryFillTertiary
	default:
		return tk.Success, tk.SuccessFillTertiary
	}
}

// syncHoverScript 记下本帧悬停行所属的脚本。同脚本高亮在下一帧才看得到，
// 而界面不再每 200ms 重绘一次，所以值变了就自己排一帧。
func (a *App) syncHoverScript(next string) {
	if a.hoverScript == next {
		return
	}
	a.hoverScript = next
	a.invalidate()
}

func scriptBadge(c *ui.Context, tk *theme.Tokens, meta scriptBadgeMeta, highlighted bool) {
	bg := meta.tint
	badge := ui.Row(c).Height(20).PaddingX(6).Gap(4).Radius(tk.BorderRadiusSM).
		AlignItems(ui.Center).Shrink(0).Background(bg)
	if highlighted {
		badge.Border(1, meta.accent.Alpha(0.55))
	}
	badge.Children(func() {
		ui.Icon(c, lucide.Layers()).FontSize(11).Shrink(0).TextColor(meta.accent)
		ui.Text(c, fmt.Sprintf("同脚本 %d/%d", meta.index+1, meta.size)).
			FontSize(11).FontWeight(500).TextColor(meta.accent).SingleLine()
	})
	overlay.Tooltip(c, badge, meta.tooltip(), overlay.TooltipProps{})
}

type deckContext struct {
	group     scriptGroup
	activeIdx int
	menuOpen  *bool
}

const (
	taskGridCardMinWidth float32 = 248
	taskGridMaxColumns           = 5
	taskGridGap          float32 = 16

	kpiGridItemWidth  float32 = 232
	kpiGridMaxColumns         = 4
	kpiGridGap        float32 = 14

	deckStepX     float32 = 25
	deckStepY     float32 = 25
	deckScaleStep float32 = 0.04
)

// gridWidth 给出网格这一帧可用的宽度：上一帧的测量值只在窗口没变时才信，
// 窗口一变就按当前窗口宽度减去已校准的页面装饰宽度（侧栏、内边距、滚动条）
// 立刻重算，不再让列数落后一帧。
type gridWidth struct {
	winWidth float32
	deco     float32
	known    bool
	asked    bool
}

func (g *gridWidth) width(c *ui.Context, measured float32) float32 {
	winW, _ := c.Size()
	if winW <= 0 {
		return 0
	}
	steady := measured > 0 && winW == g.winWidth
	if steady {
		g.deco, g.known = winW-measured, true
	}
	g.winWidth = winW
	if steady {
		return measured
	}
	if g.known {
		return max(float32(0), winW-g.deco)
	}
	if !g.asked {
		g.asked = true
		c.Invalidate()
	}
	return 0
}

func kpiGridColumns(availW float32) int {
	return max(1, min(kpiGridMaxColumns, int((availW+kpiGridGap)/(kpiGridItemWidth+kpiGridGap))))
}

type taskGridPlan struct {
	cols     int
	colExtra [taskGridMaxColumns]float32
	tracks   []ui.Track
	stepX    float32
}

func deckBackCount(g scriptGroup) int {
	if len(g.tasks) <= 1 {
		return 0
	}
	return min(2, len(g.tasks)-1)
}

// planTaskGrid 按当前可用宽度决定列数与每列轨道：堆叠后层所需的横向错开量由
// 该列自身额外承载，使所有单任务卡与堆叠前景卡保持同一卡面宽度（>= 248px）。
func planTaskGrid(groups []scriptGroup, availW float32) taskGridPlan {
	plan := taskGridPlan{cols: 1, stepX: deckStepX}
	if availW <= 0 {
		plan.tracks = []ui.Track{ui.Fr(1)}
		return plan
	}
	for cols := taskGridMaxColumns; cols >= 1; cols-- {
		var colExtra [taskGridMaxColumns]float32
		var sumExtra float32
		maxBack := 0
		for i, g := range groups {
			bc := deckBackCount(g)
			if bc > maxBack {
				maxBack = bc
			}
			extra := float32(bc) * deckStepX
			col := i % cols
			if extra > colExtra[col] {
				sumExtra += extra - colExtra[col]
				colExtra[col] = extra
			}
		}
		gaps := float32(cols-1) * taskGridGap
		cardW := (availW - gaps - sumExtra) / float32(cols)
		if cardW >= taskGridCardMinWidth || cols == 1 {
			plan.cols = cols
			plan.colExtra = colExtra
			if cols == 1 && cardW < taskGridCardMinWidth && maxBack > 0 {
				// 极端窄窗单列放不下「248 卡面 + 完整错开」时，优先保卡面可读并压缩横向步距防溢出。
				availExtra := max(float32(0), availW-taskGridCardMinWidth)
				plan.stepX = min(deckStepX, availExtra/float32(maxBack))
				plan.colExtra[0] = float32(maxBack) * plan.stepX
				plan.tracks = []ui.Track{ui.Fr(1)}
				return plan
			}
			plan.tracks = make([]ui.Track, cols)
			for j := range cols {
				plan.tracks[j] = ui.Fr(cardW + plan.colExtra[j])
			}
			return plan
		}
	}
	plan.tracks = []ui.Track{ui.Fr(1)}
	return plan
}

func (a *App) taskMatrix(c *ui.Context, tk *theme.Tokens, groups []scriptGroup) {
	// 网格项按底边对齐：同行内单任务卡与不同层数的堆叠前景卡共享同一高度与顶/底基线，
	// 堆叠后层向上错开的空间自然留在行顶，纯单任务行不产生多余顶部留白。
	grid := ui.Grid(c.Key("task-matrix")).AlignSelf(ui.Stretch).Gap(taskGridGap).AlignItems(ui.End)
	plan := planTaskGrid(groups, a.taskGrid.width(c, grid.Bounds().W))
	grid.ColumnTracks(plan.tracks...)
	grid.Children(func() {
		for i, g := range groups {
			a.taskDeck(c, tk, g, plan.colExtra[i%plan.cols], plan.stepX)
		}
	})
}

var deckPoseAnim = ui.Animation{Duration: 180 * time.Millisecond, Ease: motion.EaseOut}

func (a *App) selectStackTask(scriptKey, taskID string) {
	if scriptKey == "" || taskID == "" {
		return
	}
	if a.stackActive == nil {
		a.stackActive = make(map[string]string)
	}
	if a.stackActive[scriptKey] == taskID {
		return
	}
	a.stackActive[scriptKey] = taskID
	a.invalidate()
}

func (a *App) stackActiveIndex(g scriptGroup) int {
	if len(g.tasks) <= 1 || a.stackActive == nil {
		return 0
	}
	want := a.stackActive[g.key]
	for i, t := range g.tasks {
		if t.ID == want {
			return i
		}
	}
	return 0
}

func (a *App) taskDeck(c *ui.Context, tk *theme.Tokens, g scriptGroup, colExtra, stepX float32) {
	if len(g.tasks) == 1 {
		// 始终包一层容器隔离 taskCard 内部的 AlignSelf(ui.Stretch)，防止作为网格直属子节点时
		// 被同行堆叠卡的行高纵向拉长；右侧同步扣除 colExtra 保持与堆叠前景卡等宽。
		slot := ui.Box(c.Key("slot:" + g.key))
		if colExtra > 0 {
			slot.Padding(0, colExtra, 0, 0)
		}
		slot.Children(func() {
			a.taskCard(c, tk, g.tasks[0], nil)
		})
		return
	}
	activeIdx := a.stackActiveIndex(g)
	active := g.tasks[activeIdx]
	backCount := deckBackCount(g)

	// 顶部预留向上错开量，右侧使用该列额外分配的轨道宽度（colExtra），
	// 让后层卡片在网格位内向右上错位推开而不压缩前景卡面宽度或侵入相邻列。
	deck := ui.Box(c.Key("deck:" + g.key)).
		Padding(float32(backCount)*deckStepY, colExtra, 0, 0)
	menuOpen := ui.Local(deck, "menu", func() bool { return false })
	ctx := &deckContext{group: g, activeIdx: activeIdx, menuOpen: menuOpen}

	deck.Children(func() {
		stage := ui.Box(c).AlignSelf(ui.Stretch)
		stage.Children(func() {
			for depth := backCount; depth >= 1; depth-- {
				idx := (activeIdx + depth) % len(g.tasks)
				a.deckBackCard(c, tk, g, g.tasks[idx], depth, stepX)
			}
			a.taskCard(c, tk, active, ctx)
		})
	})
}

func deckSurfaceColors(tk *theme.Tokens, depth int, hovered bool) (bg, border ui.Color) {
	if hovered && depth > 0 {
		if tk.Dark {
			return tk.BgSpotlight, tk.Primary.Alpha(0.78)
		}
		return tk.BgContainer, tk.Primary.Alpha(0.72)
	}
	if tk.Dark {
		switch depth {
		case 0:
			if hovered {
				return tk.BgElevated, tk.PrimaryBorder
			}
			return tk.BgElevated, tk.BorderDisabled
		case 1:
			return tk.PrimaryBg, tk.Border
		default:
			return tk.BgContainer, tk.BorderSecondary
		}
	}
	switch depth {
	case 0:
		if hovered {
			return tk.BgContainer, tk.PrimaryBorder
		}
		return tk.BgContainer, tk.Border
	case 1:
		return tk.PrimaryBg, tk.BorderSecondary
	default:
		return tk.PrimaryBgHover, tk.BorderSecondary.Alpha(0.75)
	}
}

func deckCardShadow(e ui.Element, tk *theme.Tokens, depth int, hovered bool) {
	if depth == 0 {
		if tk.Dark {
			a1, a2 := float32(0.42), float32(0.24)
			if hovered {
				a1, a2 = 0.52, 0.30
			}
			e.Shadow(0, 6, 16, -4, tk.Shadow.Alpha(a1)).Shadow(0, 2, 6, -2, tk.Shadow.Alpha(a2))
			return
		}
		a1, a2 := float32(0.08), float32(0.04)
		if hovered {
			a1, a2 = 0.12, 0.06
		}
		e.Shadow(0, 6, 16, -4, tk.Shadow.Alpha(a1)).Shadow(0, 2, 6, -2, tk.Shadow.Alpha(a2))
		return
	}
	if hovered {
		alpha := float32(0.10)
		if tk.Dark {
			alpha = 0.38
		}
		e.Shadow(0, 0, 0, 1, tk.Primary.Alpha(0.28)).Shadow(0, 4, 12, -3, tk.Shadow.Alpha(alpha))
		return
	}
	if !tk.Dark {
		e.Shadow(0, 2, 6, -3, tk.Shadow.Alpha(0.04))
	}
}

func (a *App) deckBackCard(c *ui.Context, tk *theme.Tokens, g scriptGroup, t service.TaskRow, depth int, stepX float32) {
	card := ui.ButtonBase(c.Key("deck-card:"+t.ID)).Label("切换至 "+t.Name).
		Column().AlignItems(ui.Stretch).Justify(ui.Start).
		Absolute().Top(0).Left(0).Right(0).Bottom(0).
		Radius(tk.BorderRadius).Clip().TransformOrigin(1, 0).
		ZIndex(3 - depth).Cursor(ui.CursorPointer)
	hovered := card.Hovered()
	bg, border := deckSurfaceColors(tk, depth, hovered)
	card.Background(bg).Border(1, border)
	deckCardShadow(card, tk, depth, hovered)

	pose := ui.Pose{
		X:     float32(depth) * stepX,
		Y:     -float32(depth) * deckStepY,
		Scale: 1 - float32(depth)*deckScaleStep,
	}
	if hovered {
		pose.X += 4 * (stepX / deckStepX)
		pose.Y -= 5
		pose.Scale += 0.025
	}
	card.AnimatePose(pose, deckPoseAnim)

	card.Children(func() {
		// 后层保持真实卡片结构轮廓，屏蔽内部控件焦点/点击，点击整张露面直接置顶。
		content := ui.Column(c).AlignItems(ui.Stretch).Grow(1).IgnoreInput(true).AccessHidden(true)
		if !hovered {
			opacity := float32(0.72)
			if depth >= 2 {
				opacity = 0.56
			}
			content.Opacity(opacity)
		}
		content.Children(func() {
			st, statusLabel := taskStatus(t)
			nameColor := tk.TextSecondary
			if hovered {
				nameColor = tk.Text
			}
			ui.Row(c).Height(deckStepY+3).Padding(2, 10, 0, 10).Gap(5).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(5, 5).Radius(3).Shrink(0).Background(toneColor(tk, st))
				ui.Text(c, t.Name).FontSize(11).FontWeight(500).TextColor(nameColor).
					Grow(1).Basis(0).MinWidth(0).SingleLine()
				ui.Text(c, statusLabel).FontSize(10).TextColor(tk.TextTertiary).Shrink(0).SingleLine()
			})
			ui.Column(c).Padding(8, 16, 12, 16).Gap(10).Grow(1).Children(func() {
				ui.Row(c).Height(32).Padding(6, 10).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).
					AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					ui.Text(c, t.Cron).Font("monospace").FontSize(11).TextColor(tk.TextTertiary).SingleLine()
					ui.Text(c, a.countdownText(t)).FontSize(11).TextColor(tk.TextTertiary).SingleLine()
				})
				ui.Row(c).Gap(12).Justify(ui.SpaceBetween).Children(func() {
					ui.Box(c).Height(10).Width(72).Radius(tk.BorderRadiusXS).Background(tk.FillSecondary)
					ui.Box(c).Height(10).Width(48).Radius(tk.BorderRadiusXS).Background(tk.FillSecondary)
				})
			})
		})
	})

	tip := "点击置顶：「" + t.Name + "」"
	if depth == 2 && len(g.tasks) > 3 {
		tip = fmt.Sprintf("共 %d 个同脚本任务，点击置顶：「%s」", len(g.tasks), t.Name)
	}
	overlay.Tooltip(c, card, tip, overlay.TooltipProps{})
	if card.Clicked() {
		a.selectStackTask(g.key, t.ID)
	}
}

func (a *App) deckSwitcher(c *ui.Context, tk *theme.Tokens, deck *deckContext) {
	g := deck.group
	bgRunning, bgFailed := 0, 0
	items := make([]overlay.MenuItem, 0, len(g.tasks))
	for i, item := range g.tasks {
		_, statusLabel := taskStatus(item)
		var icon *ui.SVG
		if i == deck.activeIdx {
			icon = lucide.Check()
		} else {
			if item.Running {
				bgRunning++
			} else if item.Status == service.StatusFailed || item.Unavailable != "" {
				bgFailed++
			}
		}
		items = append(items, overlay.MenuItem{
			Key:   item.ID,
			Label: item.Name,
			Extra: statusLabel,
			Icon:  icon,
		})
	}
	tip := fmt.Sprintf("同脚本堆叠（%d/%d）", deck.activeIdx+1, len(g.tasks))
	if bgRunning > 0 {
		tip += fmt.Sprintf(" · 后台 %d 运行中", bgRunning)
	} else if bgFailed > 0 {
		tip += fmt.Sprintf(" · 后台 %d 异常", bgFailed)
	}
	if g.scriptPath != "" {
		tip += "\n" + g.scriptPath
	}
	chosen := overlay.DropdownMenu(c.Key("switcher:"+g.key), deck.menuOpen, overlay.DropdownMenuProps{Items: items}, func(t ui.Element) {
		t.Label("切换同脚本任务").Row().Height(22).PaddingX(7).Gap(4).Radius(tk.BorderRadiusSM).
			AlignItems(ui.Center).Shrink(0).Background(tk.FillTertiary).Border(1, tk.BorderSecondary).
			Cursor(ui.CursorPointer)
		if t.Hovered() {
			t.Border(1, tk.Border).Background(tk.FillSecondary)
		}
		t.Children(func() {
			ui.Icon(c, lucide.Layers()).FontSize(11).Shrink(0).TextColor(tk.TextSecondary)
			if bgRunning > 0 {
				ui.Box(c).Size(5, 5).Radius(3).Shrink(0).Background(tk.Primary)
			} else if bgFailed > 0 {
				ui.Box(c).Size(5, 5).Radius(3).Shrink(0).Background(tk.Error)
			}
			ui.Text(c, fmt.Sprintf("%d/%d", deck.activeIdx+1, len(g.tasks))).
				Font("monospace").FontFeatures("tnum").FontSize(11).FontWeight(500).
				TextColor(tk.TextSecondary).SingleLine()
			ui.Icon(c, lucide.ChevronDown()).FontSize(11).Shrink(0).TextColor(tk.TextTertiary)
		})
		overlay.Tooltip(c, t, tip, overlay.TooltipProps{})
	})
	if chosen != "" {
		a.selectStackTask(g.key, chosen)
	}
}

func (a *App) taskCard(c *ui.Context, tk *theme.Tokens, t service.TaskRow, deck *deckContext) {
	cardKey := t.ID
	if deck != nil {
		cardKey = "deck-card:" + t.ID
	}
	card := layout.Block(c.Key(cardKey), layout.BlockProps{
		Variant:   layout.BlockOutlined,
		Clickable: true,
	})
	card.Clip().AlignSelf(ui.Stretch)
	if deck != nil {
		hovered := card.Hovered()
		bg, border := deckSurfaceColors(tk, 0, hovered)
		card.Background(bg).Border(1, border).TransformOrigin(1, 0).ZIndex(3)
		deckCardShadow(card, tk, 0, hovered)
		pose := ui.Pose{Scale: 1}
		if hovered {
			pose = ui.Pose{Y: -2, Scale: 1.005}
		}
		card.AnimatePose(pose, deckPoseAnim)
	}
	if t.Running {
		card.Border(1, tk.Primary)
	}
	card.Children(func() {
		inner := ui.Column(c).AlignItems(ui.Stretch)
		if !t.Enabled {
			inner.Opacity(0.68)
		}
		inner.Children(func() {
			a.cardTop(c, tk, t, deck)
			a.cardCadence(c, tk, t)
			a.cardMetrics(c, tk, t)
			a.cardFoot(c, tk, t)
		})
	})
	a.cardMenu(c, t, card)
	if card.Clicked() {
		a.openDetail(t.ID)
	}
}

func (a *App) cardTop(c *ui.Context, tk *theme.Tokens, t service.TaskRow, deck *deckContext) {
	block := ui.Column(c).Padding(16, 16, 12, 16).Gap(8)
	block.Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			emblemIcon := lucide.FileCode()
			if deck != nil {
				emblemIcon = lucide.Layers()
			}
			emblem := ui.Row(c).Size(36, 36).Radius(10).Center().Shrink(0).Background(tk.OrangeFillTertiary)
			emblem.Children(func() {
				ui.Icon(c, emblemIcon).FontSize(20).TextColor(tk.Orange)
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
		ui.Row(c).Gap(6).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			st, label := taskStatus(t)
			chip := statusChip(c, tk, st, label)
			if t.Unavailable != "" {
				overlay.Tooltip(c, chip, t.Unavailable, overlay.TooltipProps{})
			}
			if deck != nil {
				a.deckSwitcher(c, tk, deck)
			}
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
		miniTag(c, tk, a.countdownText(t), toneRun)
	})
}

const cardMetricValueHeight = float32(20)

func (a *App) cardMetrics(c *ui.Context, tk *theme.Tokens, t service.TaskRow) {
	row := ui.Row(c).Padding(10, 16, 12, 16).Gap(16).AlignItems(ui.Start)
	row.Children(func() {
		first := ui.Column(c).Grow(1).Basis(0).Gap(4)
		first.Children(func() {
			ui.Text(c, "最近对齐偏差").FontSize(12).LineHeight(1.35).TextColor(tk.TextTertiary).SingleLine()
			metricValue(c, func() { precisionTag(c, t.SkewMs) })
		})
		second := ui.Column(c).Gap(4).Shrink(0).AlignItems(ui.End)
		second.Children(func() {
			ui.Text(c, "最近执行耗时").FontSize(12).LineHeight(1.35).TextColor(tk.TextTertiary).SingleLine()
			metricValue(c, func() {
				ui.Text(c, t.Duration).Font("monospace").FontFeatures("tnum").FontSize(14).
					FontWeight(600).TextColor(tk.Text).SingleLine()
			})
		})
	})
}

func metricValue(c *ui.Context, build func()) {
	slot := ui.Row(c).MinHeight(cardMetricValueHeight).AlignItems(ui.Center)
	slot.Children(build)
}

func (a *App) cardFoot(c *ui.Context, tk *theme.Tokens, t service.TaskRow) {
	foot := ui.Row(c).Padding(10, 16, 12, 16).Gap(8).AlignItems(ui.Center).Justify(ui.End).
		InsetShadow(0, 1, 0, 0, tk.BorderSecondary)
	foot.Children(func() {
		a.runButton(c, tk, t, "立即运行", "停止")
		if b := softButton(c, tk, "日志", toneRun); b.Clicked() {
			a.openLogs(t.ID)
		}
		if b := action.Button(c, "配置", action.ButtonProps{Size: theme.Small, Variant: action.Text}); b.Clicked() {
			a.openDetail(t.ID)
		}
	})
}

func (a *App) streamlineHeader(c *ui.Context, tk *theme.Tokens) {
	row := ui.Row(c).Padding(8, 14).Gap(10).AlignItems(ui.Center)
	row.Children(func() {
		ui.Box(c).Width(14)
		columnLabel(c, tk, "任务名称 / 目录", 0)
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

func (a *App) streamlineRow(c *ui.Context, tk *theme.Tokens, t service.TaskRow, meta scriptBadgeMeta) bool {
	row := ui.ButtonBase(c.Key(t.ID)).Label(t.Name).Row().Padding(10, 14).Gap(10).
		AlignItems(ui.Center).Radius(tk.BorderRadius).Border(1, tk.BorderSecondary).
		Background(tk.BgContainer).AlignSelf(ui.Stretch).Cursor(ui.CursorPointer)
	siblingHover := meta.shared() && a.hoverScript != "" && a.hoverScript == t.Script
	if t.Running {
		row.Border(1, tk.Primary)
	} else if siblingHover {
		row.Border(1, meta.accent)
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
			ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
				ui.Text(c, t.Name).FontSize(13).FontWeight(600).TextColor(tk.Text).MinWidth(0).SingleLine()
				if meta.shared() {
					scriptBadge(c, tk, meta, siblingHover)
				}
			})
			ui.Text(c, t.Path).Font("monospace").FontSize(11).TextColor(tk.TextTertiary).SingleLine()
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
	return row.Hovered()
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
		{Key: "clone", Label: "克隆任务", Icon: lucide.CopyPlus(), Disabled: t.Unavailable != "" || t.Script == ""},
		{Divider: true},
	}
	if t.ScriptPath != "" {
		items = append(items, overlay.MenuItem{Key: "open-script", Label: "打开脚本目录", Icon: lucide.FolderCode()})
	}
	items = append(items, overlay.MenuItem{Key: "open-task", Label: "打开任务目录", Icon: lucide.FolderOpen()})
	if t.ScriptPath != "" {
		items = append(items, overlay.MenuItem{Key: "copy-script", Label: "复制脚本路径", Icon: lucide.Copy()})
	}
	items = append(items,
		overlay.MenuItem{Divider: true},
		overlay.MenuItem{Key: "delete", Label: "删除", Icon: lucide.Trash2(), Danger: true},
	)
	switch overlay.ContextMenu(c, target, overlay.DropdownMenuProps{Items: items}) {
	case "clone":
		a.openClone(t)
	case "open-script":
		if err := openTaskPath(t.ScriptPath); err != nil {
			a.toastError("打开脚本目录失败", err)
		}
	case "open-task":
		if err := openDir(t.Path); err != nil {
			a.toastError("打开任务目录失败", err)
		}
	case "copy-script":
		c.WriteClipboard(t.ScriptPath)
		a.toastSuccess("已复制！", t.ScriptPath)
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
		if t.Status == service.StatusFailed {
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
			if t.Status != service.StatusFailed {
				continue
			}
		case 4:
			if t.Enabled {
				continue
			}
		}
		if query != "" && !strings.Contains(strings.ToLower(t.Name), query) {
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
