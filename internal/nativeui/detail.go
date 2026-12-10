package nativeui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/nav"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"pulse/internal/service"
	"pulse/internal/task"
)

type detailEdit struct {
	name   string
	cron   string
	mode   string
	values map[string]string
}

type detailState struct {
	open   bool
	id     string
	task   service.TaskRow
	base   service.TaskEdit
	edit   detailEdit
	runs   []service.RunRow
	tab    int
	err    string
	reveal map[string]bool
}

func (s *detailState) adopt(detail service.TaskDetail) {
	t := detail.Task
	s.task = t
	s.runs = detail.Runs
	values := make(map[string]string, len(t.Params))
	for _, p := range t.Params {
		values[p.Key] = p.Value
	}
	s.base = service.TaskEdit{ID: t.ID, Name: t.Name, Cron: t.Cron, Mode: t.Mode, Values: values}
	s.reset()
}

func (s *detailState) reset() {
	values := make(map[string]string, len(s.base.Values))
	for k, v := range s.base.Values {
		values[k] = v
	}
	s.edit = detailEdit{name: s.base.Name, cron: s.base.Cron, mode: string(s.base.Mode), values: values}
	s.err = ""
}

func (s *detailState) dirty() bool {
	if s.edit.name != s.base.Name || s.edit.cron != s.base.Cron || s.edit.mode != string(s.base.Mode) {
		return true
	}
	for k, v := range s.base.Values {
		if s.edit.values[k] != v {
			return true
		}
	}
	for k, v := range s.edit.values {
		if s.base.Values[k] != v {
			return true
		}
	}
	return false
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

func (a *App) modalDetail(c *ui.Context, tk *theme.Tokens) {
	d := &a.detail
	feedback.Modal(c, &d.open, feedback.ModalProps{
		Title:    d.task.Name,
		Width:    760,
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
			display.Tag(c, string(d.task.Kind), display.TagProps{
				Variant: display.TagBorderless,
				Color:   kindTagColor(d.task.Kind),
				Size:    theme.Small,
			})
			status, label := runStatus(detailStatus(d.task), d.task.StatusText)
			statusChip(c, tk, status, label)
		})
		nav.Tabs(c, &d.tab, nav.TabsProps{
			Items: []nav.TabItem{
				{Label: "运行概况"},
				{Label: "调度与模式"},
				{Label: "启动参数"},
			},
			Variant: nav.TabsSquare,
		}, func(i int) {
			switch i {
			case 1:
				a.detailSchedule(c, tk)
			case 2:
				a.detailParams(c, tk)
			default:
				a.detailOverview(c, tk)
			}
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
		bar := ui.Row(c).Gap(8).AlignItems(ui.Center).Justify(ui.SpaceBetween)
		bar.Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				a.runButton(c, tk, t, "立即运行一次", "停止运行")
				if b := softButton(c, tk, "查看运行日志", toneRun); b.Clicked() {
					a.jumpToLogs(t.ID, "")
				}
			})
			ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.Text(c, "启用调度").FontSize(13).TextColor(tk.TextSecondary).SingleLine()
				on := t.Enabled
				sw := choice.Switch(c, &on, choice.SwitchProps{Size: theme.Small})
				sw.Label(toggleLabel(t.Enabled))
				if on != t.Enabled {
					a.setEnabled(t.ID, on)
				}
			})
		})
		if t.Status == service.StatusServeAbnormal {
			row := ui.Row(c).Gap(12).AlignItems(ui.Center).Justify(ui.SpaceBetween)
			row.Children(func() {
				feedback.Alert(c, "serve 进程连续失败，已暂停并等待手动恢复", feedback.AlertProps{Type: feedback.Error})
				if b := action.Button(c, "恢复 serve", action.ButtonProps{Size: theme.Small}); b.Clicked() {
					a.background("恢复 serve 失败", func() error { return a.pulse.ResumeServe(t.ID) })
				}
			})
		}
		ui.Column(c).Gap(8).Children(func() {
			obsRow(c, tk,
				obsField{label: "任务类型", value: string(t.Kind), mono: true},
				obsField{label: "元数据来源", value: metadataSource(t.Kind)},
			)
			obsRow(c, tk,
				obsField{label: "运行模式", value: string(t.Mode), mono: true},
				obsField{label: "最近执行耗时", value: t.Duration, mono: true},
			)
			if t.ServeState != "" {
				obsRow(c, tk, obsField{label: "serve 状态", value: t.ServeState, mono: true})
			}
			obsRow(c, tk, obsField{label: "任务文件路径", value: t.Path, mono: true})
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

func metadataSource(kind task.Kind) string {
	if kind == task.KindExe {
		return "describe 子命令"
	}
	return "文件头部注释"
}

func (a *App) miniRunRow(c *ui.Context, tk *theme.Tokens, r service.RunRow) {
	row := ui.Row(c).Gap(10).AlignItems(ui.Center).Padding(8, 10).Radius(tk.BorderRadiusSM).
		Background(tk.FillTertiary)
	row.Children(func() {
		ui.Text(c, r.Time).Font("monospace").FontFeatures("tnum").FontSize(12).
			TextColor(tk.TextSecondary).SingleLine()
		status, label := runStatus(r.Status, r.StatusText)
		statusChip(c, tk, status, label)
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
		detailField(c, tk, "任务显示名", "", func() {
			field.Input(c, &d.edit.name, field.InputProps{Size: theme.Middle})
		})
		detailField(c, tk, "Cron 表达式 (秒 分 时 日 月 周)",
			"6 段：秒 分 时 日 月 周（按本机时区）；5 段等价于秒位补 0；留空 = 使用任务声明值", func() {
				in := field.Input(c, &d.edit.cron, field.InputProps{Size: theme.Middle})
				in.Font("monospace")
			})
		if d.task.ModeCap == task.ModeBoth {
			detailField(c, tk, "运行模式", "", func() {
				index := 1
				if d.edit.mode == string(task.ModeServe) {
					index = 0
				}
				action.Segmented(c, &index, []string{"常驻 serve 模式", "按次 exec 模式"}, action.SegmentedProps{})
				if index == 0 {
					d.edit.mode = string(task.ModeServe)
				} else {
					d.edit.mode = string(task.ModeExec)
				}
			})
		}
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
	foot := ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(8, 0, 0, 0)
	foot.Children(func() {
		hint := d.err
		if hint == "" && dirty {
			hint = "有未保存的更改"
		}
		text := ui.Text(c, hint).FontSize(12).SingleLine().Grow(1)
		if d.err != "" {
			text.TextColor(tk.Error)
		} else {
			text.TextColor(tk.TextDescription)
		}
		if dirty {
			if b := action.Button(c, "放弃更改", action.ButtonProps{Size: theme.Small}); b.Clicked() {
				d.reset()
			}
		}
		save := action.Button(c, "保存配置", action.ButtonProps{Variant: action.Primary, Size: theme.Small})
		save.Disabled(!dirty)
		if save.Clicked() && dirty {
			a.saveDetail()
		}
	})
}

func (a *App) saveDetail() {
	a.writeGen++
	d := &a.detail
	name := d.edit.name
	if name == "" {
		name = d.task.Name
	}
	edit := service.TaskEdit{
		ID:     d.id,
		Name:   name,
		Cron:   d.edit.cron,
		Mode:   task.Mode(d.edit.mode),
		Values: copyValues(d.edit.values),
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
		a.detail.adopt(detail)
	}
	a.refreshTasks()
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
