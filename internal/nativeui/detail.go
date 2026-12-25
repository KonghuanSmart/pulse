package nativeui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/nav"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"pulse/internal/luaexec"
	"pulse/internal/service"
	"pulse/locales"
)

type detailEdit struct {
	name          string
	schedule      scheduleEditor
	enabled       bool
	notifySummary bool
	values        map[string]string
}

type detailState struct {
	open        bool
	id          string
	task        service.TaskRow
	base        service.TaskEdit
	baseEnabled bool
	baseNotify  bool
	edit        detailEdit
	runs        []service.RunRow
	tab         int
	err         string
	reveal      map[string]bool
}

func (s *detailState) adopt(detail service.TaskDetail) {
	s.load(detail, true)
}

// load 用最新任务详情更新基准与编辑态。
// preserveSchedule 为 true 时用于后台每秒刷新：同一任务且原 cron 未变时沿用当前调度编辑态，
// 避免把刚切到自定义的界面拉回可视化模式；为 false 时用于显式保存后按最新数据彻底重置。
func (s *detailState) load(detail service.TaskDetail, preserveSchedule bool) {
	t := detail.Task
	var schedule scheduleEditor
	if preserveSchedule && s.edit.schedule.ready && s.base.ID == t.ID && s.base.Cron == t.Cron {
		schedule = s.edit.schedule
	} else {
		schedule = newScheduleEditor(t.Cron)
	}
	s.task = t
	s.runs = detail.Runs
	values := make(map[string]string, len(t.Params))
	for _, p := range t.Params {
		values[p.Key] = p.Value
	}
	s.base = service.TaskEdit{ID: t.ID, Name: t.Name, Cron: t.Cron, Values: values}
	s.baseEnabled = t.Enabled
	s.baseNotify = t.NotifySummary
	s.resetWith(schedule)
}

func (s *detailState) reset() {
	s.resetWith(newScheduleEditor(s.base.Cron))
}

func (s *detailState) resetWith(schedule scheduleEditor) {
	values := make(map[string]string, len(s.base.Values))
	for k, v := range s.base.Values {
		values[k] = v
	}
	s.edit = detailEdit{
		name:          s.base.Name,
		schedule:      schedule,
		enabled:       s.baseEnabled,
		notifySummary: s.baseNotify,
		values:        values,
	}
	s.err = ""
}

func (s *detailState) dirty() bool {
	if s.edit.name != s.base.Name || s.edit.schedule.changedFrom(s.base.Cron, true) || s.edit.enabled != s.baseEnabled || s.edit.notifySummary != s.baseNotify {
		return true
	}
	return valuesChanged(s.base.Values, s.edit.values)
}

func (s *detailState) paramValue(key string) string {
	return s.edit.values[key]
}

func (a *App) openDetail(id string) {
	detail, err := a.pulse.GetTask(id, detailRunLimit)
	if err != nil {
		a.toastError("打开任务详情失败", err)
		return
	}
	a.detail = detailState{open: true, id: id, reveal: map[string]bool{}}
	a.detail.adopt(detail)
}

const (
	// detailModalWidth 与 detailBodyHeight 把详情弹窗钉成固定尺寸：切页签时宽高都不变，
	// 页签内容在自己的固定高度里滚动，标题、状态、页签与页脚始终在位。
	// 360 能装下运行概况的完整内容与常见数量的参数；弹窗总高约 550，窗口最小高
	// 640 时也不会被外层的滚动容器接管。
	detailModalWidth = 760
	detailBodyHeight = 360
)

func (a *App) modalDetail(c *ui.Context, tk *theme.Tokens) {
	d := &a.detail
	feedback.Modal(c, &d.open, feedback.ModalProps{
		Title:    d.task.Name,
		Width:    detailModalWidth,
		NoFooter: true,
	}, func() {
		a.detailBody(c, tk)
	})
	if !d.open && d.dirty() {
		d.open = true
		d.err = "有未保存的更改，先保存或放弃再关闭"
	}
}

func (a *App) detailBody(c *ui.Context, tk *theme.Tokens) {
	d := &a.detail
	body := ui.Column(c).Gap(12)
	body.Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			status, label := runStatus(detailStatus(d.task), d.task.StatusText)
			statusChip(c, tk, status, label)
		})
		nav.Tabs(c, &d.tab, nav.TabsProps{
			Items: []nav.TabItem{
				{Label: "运行概况"},
				{Label: "调度"},
				{Label: "启动参数"},
			},
			Variant: nav.TabsSquare,
		}, func(i int) {
			ui.Scroll(c).ScrollbarInsets(4, 0, 4, 0).Height(detailBodyHeight).AlignSelf(ui.Stretch).Children(func() {
				ui.Column(c).Padding(2, 12, 2, 0).Children(func() {
					switch i {
					case 1:
						a.detailSchedule(c, tk)
					case 2:
						a.detailParams(c, tk)
					default:
						a.detailOverview(c, tk)
					}
				})
			})
		})
		a.detailFooter(c, tk)
	})
}

func detailStatus(t service.TaskRow) service.Status {
	if t.Running {
		return service.StatusRunning
	}
	return t.Status
}

func (a *App) detailOverview(c *ui.Context, tk *theme.Tokens) {
	d := &a.detail
	t := d.task
	ui.Column(c).Gap(12).Children(func() {
		a.qrDetailSection(c, tk)
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			a.runButton(c, tk, t, "立即运行一次", "停止运行")
			if t.HasSetup {
				b := softButton(c, tk, locales.TaskReconfigure(), toneRun)
				b.Disabled(t.Running)
				if b.Clicked() && !t.Running {
					a.setupTask(t.ID)
				}
			}
			if b := softButton(c, tk, "查看运行日志", toneRun); b.Clicked() {
				a.jumpToLogs(t.ID, "")
			}
		})
		if t.Unavailable != "" {
			feedback.Alert(c, t.Unavailable, feedback.AlertProps{Type: feedback.Error})
		}
		ui.Column(c).Gap(8).Children(func() {
			obsRow(c, tk,
				obsField{label: "任务 ID", value: t.ID, mono: true},
				obsField{label: "最近执行耗时", value: t.Duration, mono: true},
			)
		})
		ui.Column(c).Gap(6).Children(func() {
			ui.Text(c, "近期执行历史").FontSize(13).FontWeight(600).TextColor(tk.Text).SingleLine()
			if len(d.runs) == 0 {
				display.Text(c, "暂无运行记录", display.TextProps{Type: display.TextSecondary, FontSize: 13})
				return
			}
			for _, r := range d.runs {
				a.miniRunRow(c, tk, r)
			}
		})
	})
}

func (a *App) miniRunRow(c *ui.Context, tk *theme.Tokens, r service.RunRow) {
	row := ui.Row(c).Gap(10).AlignItems(ui.Center).Padding(8, 10).Radius(tk.BorderRadiusSM).
		Background(tk.FillTertiary)
	row.Children(func() {
		ui.Text(c, r.Time).Font("monospace").FontFeatures("tnum").FontSize(12).
			TextColor(tk.TextSecondary).SingleLine()
		status, label := runRowStatus(r)
		statusChip(c, tk, status, label)
		if r.Phase == luaexec.PhaseSetup {
			miniTag(c, tk, locales.RunPhaseSetup(), toneRun)
		}
		ui.Text(c, r.Duration).Font("monospace").FontFeatures("tnum").FontSize(12).
			TextColor(tk.TextTertiary).SingleLine()
		ui.Box(c).Grow(1)
		delta, toneOf := "手动触发", toneMuted
		if r.SkewMs != nil {
			delta, toneOf = "Δ "+signed(*r.SkewMs)+" ms", toneRun
		}
		miniTag(c, tk, delta, toneOf)
		if b := softButton(c, tk, "输出", toneRun); b.Clicked() {
			a.jumpToLogs(a.detail.id, r.ID)
		}
	})
}

type obsField struct {
	label string
	value string
	mono  bool
}

func obsRow(c *ui.Context, tk *theme.Tokens, fields ...obsField) {
	ui.Row(c).Gap(8).Children(func() {
		for _, f := range fields {
			obsCell(c, tk, f)
		}
	})
}

func obsCell(c *ui.Context, tk *theme.Tokens, f obsField) {
	cell := ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).Padding(8, 10).
		Radius(tk.BorderRadiusSM).Background(tk.FillTertiary)
	cell.Children(func() {
		ui.Text(c, f.label).FontSize(11).TextColor(tk.TextTertiary).SingleLine()
		text := ui.Text(c, f.value).FontSize(13).TextColor(tk.Text).MaxLines(2).TruncateMiddle()
		if f.mono {
			text.Font("monospace").FontFeatures("tnum")
		}
		if text.Truncated() {
			text.Tooltip(f.value)
		}
	})
}

func (a *App) detailSchedule(c *ui.Context, tk *theme.Tokens) {
	d := &a.detail
	ui.Column(c).Gap(14).Children(func() {
		detailField(c, tk, "任务显示名", "只改显示名，任务目录（等于任务 id）不动", func() {
			field.Input(c, &d.edit.name, field.InputProps{Size: theme.Middle})
		})
		d.edit.schedule.view(c, tk, scheduleEditorProps{
			key:          "detail-schedule",
			allowEmpty:   true,
			fallbackCron: d.base.Cron,
			now:          a.now,
		})
	})
}

func detailField(c *ui.Context, tk *theme.Tokens, label, desc string, control func()) {
	group := ui.Column(c).Gap(6)
	group.Children(func() {
		ui.Text(c, label).FontSize(13).FontWeight(500).TextColor(tk.TextLabel).SingleLine()
		control()
		if desc != "" {
			ui.Text(c, desc).FontSize(12).TextColor(tk.TextDescription)
		}
	})
}

func (a *App) detailParams(c *ui.Context, tk *theme.Tokens) {
	d := &a.detail
	if len(d.task.Params) == 0 {
		display.Text(c, "该任务未声明任何运行参数", display.TextProps{Type: display.TextSecondary})
		return
	}
	ui.Column(c).Gap(14).Children(func() {
		for i := range d.task.Params {
			p := d.task.Params[i]
			label := p.Label
			if p.Required {
				label += " *"
			}
			detailField(c, tk, label, "", func() {
				switch p.Type {
				case "bool":
					want := d.paramValue(p.Key)
					on := want == "true"
					sw := choice.Switch(c, &on, choice.SwitchProps{})
					sw.Label(p.Label)
					if on != (want == "true") {
						d.edit.values[p.Key] = boolText(on)
					}
				case "select":
					value := d.paramValue(p.Key)
					options := make([]field.SelectOption, 0, len(p.Options))
					for _, o := range p.Options {
						options = append(options, field.SelectOption{Value: o, Label: o})
					}
					field.Select(c, &value, field.SelectProps{Options: options})
					d.edit.values[p.Key] = value
				default:
					value := d.paramValue(p.Key)
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						growField(c, func() {
							in := field.Input(c, &value, field.InputProps{})
							if p.Secret && !d.reveal[p.Key] {
								in.Password()
							}
						})
						if p.Secret {
							toggle := "显示"
							if d.reveal[p.Key] {
								toggle = "隐藏"
							}
							if b := action.Button(c, toggle, action.ButtonProps{Size: theme.Small}); b.Clicked() {
								d.reveal[p.Key] = !d.reveal[p.Key]
							}
						}
					})
					d.edit.values[p.Key] = value
				}
			})
		}
	})
}

func (a *App) detailFooter(c *ui.Context, tk *theme.Tokens) {
	d := &a.detail
	dirty := d.dirty()
	schedErr := d.edit.schedule.validateErr(true)
	errMsg := d.err
	if errMsg == "" {
		errMsg = schedErr
	}

	foot := ui.Column(c).Gap(8).Padding(12, 0, 0, 0).InsetShadow(0, 1, 0, 0, tk.BorderSecondary)
	foot.Children(func() {
		if errMsg != "" {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(tk.Error)
				ui.Text(c, errMsg).FontSize(12).TextColor(tk.Error)
			})
		}
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			// 左侧固定放任务级开关，避免右侧「放弃」按钮出现时推动开关位移。
			ui.Row(c).Gap(12).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "启用调度").FontSize(13).TextColor(tk.TextSecondary).SingleLine()
					on := d.edit.enabled
					sw := choice.Switch(c, &on, choice.SwitchProps{Size: theme.Small})
					sw.Label("启用调度")
					if on != d.edit.enabled {
						d.edit.enabled = on
					}
				})
				ui.Box(c).Size(1, 14).Shrink(0).Background(tk.BorderSecondary)
				ui.Row(c).AlignItems(ui.Center).FontSize(13).TextColor(tk.TextSecondary).Children(func() {
					on := d.edit.notifySummary
					cb := choice.Checkbox(c, &on, "推送运行摘要", choice.CheckboxProps{Size: 14})
					overlay.Tooltip(c, cb, "汇总正式运行到 QQ 通知", overlay.TooltipProps{})
					if on != d.edit.notifySummary {
						d.edit.notifySummary = on
					}
				})
			})
			ui.Box(c).Grow(1)
			ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
				if dirty && errMsg == "" {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Padding(0, 4, 0, 0).Children(func() {
						ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(tk.Warning)
						ui.Text(c, "未保存").FontSize(12).TextColor(tk.TextDescription).SingleLine()
					})
				}
				if dirty {
					if b := action.Button(c, "放弃", action.ButtonProps{Size: theme.Small}); b.Clicked() {
						d.reset()
					}
				}
				canSave := dirty && schedErr == ""
				save := action.Button(c, "保存", action.ButtonProps{Variant: action.Primary, Size: theme.Small})
				save.Disabled(!canSave)
				if save.Clicked() && canSave {
					a.saveDetail()
				}
			})
		})
	})
}

func (a *App) saveDetail() {
	d := &a.detail
	// 与页脚 canSave 互补的二次守卫，防止绕过按钮或状态在帧间变化时写入非法 cron。
	cronExpr, validCron := d.edit.schedule.cronForSave(true)
	if !validCron {
		d.err = d.edit.schedule.validateErr(true)
		return
	}
	// 调度相对原值未变化时向 SaveTask 传空串，保留 task.json 原 cron 文本（避免把如 "0 9 * * 1-5" 规范化写回）。
	if !d.edit.schedule.changedFrom(d.base.Cron, true) {
		cronExpr = ""
	}
	a.writeGen++
	name := d.edit.name
	if name == "" {
		name = d.task.Name
	}
	edit := service.TaskEdit{
		ID:   d.id,
		Name: name,
		Cron: cronExpr,
	}
	if d.edit.enabled != d.baseEnabled {
		enabled := d.edit.enabled
		edit.Enabled = &enabled
	}
	if d.edit.notifySummary != d.baseNotify {
		notifySummary := d.edit.notifySummary
		edit.NotifySummary = &notifySummary
	}
	if valuesChanged(d.base.Values, d.edit.values) {
		edit.Values = copyValues(d.edit.values)
	}
	id := d.id
	if err := a.pulse.SaveTask(edit); err != nil {
		a.toastError("保存任务失败", err)
		return
	}
	detail, err := a.pulse.GetTask(id, detailRunLimit)
	if err != nil {
		a.toastError("重新读取任务详情失败", err)
		return
	}
	if a.detail.id == id {
		// 显式保存后按最新任务数据彻底重置编辑态，不沿用保存前的调度编辑模式（如自定义留空后恢复回填态）。
		a.detail.load(detail, false)
	}
	a.refreshTasks()
	a.toastSuccess("已保存", "")
}

func (a *App) jumpToLogs(taskID, runID string) {
	if a.detail.dirty() {
		a.detail.err = "有未保存的更改，先保存或放弃再离开"
		return
	}
	a.detail.open = false
	a.page = pageLogs
	a.logsPage.Select(taskID, runID)
}

func valuesChanged(base, edit map[string]string) bool {
	for k, v := range base {
		if edit[k] != v {
			return true
		}
	}
	for k, v := range edit {
		if base[k] != v {
			return true
		}
	}
	return false
}

func copyValues(values map[string]string) map[string]string {
	out := make(map[string]string, len(values))
	for k, v := range values {
		out[k] = v
	}
	return out
}

func boolText(v bool) string {
	if v {
		return "true"
	}
	return "false"
}
