package nativeui

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"pulse/internal/service"
)

type cloneState struct {
	open       bool
	sourceID   string
	sourceName string
	params     []service.ParamRow
	name       string
	values     map[string]string
	reveal     map[string]bool
	err        string
	busy       bool
}

func (a *App) openClone(t service.TaskRow) {
	params := append([]service.ParamRow(nil), t.Params...)
	values := make(map[string]string, len(params))
	for _, p := range params {
		values[p.Key] = p.Value
	}
	a.clone = cloneState{
		open:       true,
		sourceID:   t.ID,
		sourceName: t.Name,
		params:     params,
		values:     values,
		reveal:     map[string]bool{},
	}
}

func (a *App) modalClone(c *ui.Context, tk *theme.Tokens) {
	s := &a.clone
	feedback.Modal(c, &s.open, feedback.ModalProps{
		Title:    "克隆任务",
		Width:    520,
		NoFooter: true,
	}, func() {
		ui.Column(c).Gap(14).Children(func() {
			ui.Text(c, "与「"+s.sourceName+"」共用同一份脚本，仅独立保存任务名与运行参数").
				FontSize(12).TextColor(tk.TextDescription).LineHeight(1.5)
			detailField(c, tk, "任务名称",
				"留空将按「"+s.sourceName+" 2 / 3…」自动命名", func() {
					field.Input(c, &s.name, field.InputProps{
						Placeholder: "留空自动命名（如 " + s.sourceName + " 2）",
					}).AutoFocus()
				})
			if len(s.params) > 0 {
				ui.Column(c).Gap(12).Padding(4, 0, 0, 0).Children(func() {
					ui.Text(c, "运行参数").FontSize(13).FontWeight(600).
						TextColor(tk.Text).SingleLine()
					for i := range s.params {
						a.cloneParamField(c, tk, s.params[i])
					}
				})
			}
			if s.err != "" {
				feedback.Alert(c, s.err, feedback.AlertProps{Type: feedback.Error})
			}
			foot := ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(8, 0, 0, 0)
			foot.Children(func() {
				ui.Box(c).Grow(1)
				cancel := action.Button(c, "取消", action.ButtonProps{Size: theme.Small})
				cancel.Disabled(s.busy)
				if cancel.Clicked() {
					s.open = false
				}
				label := "克隆任务"
				if s.busy {
					label = "克隆中…"
				}
				ok := action.Button(c, label, action.ButtonProps{Variant: action.Primary, Size: theme.Small})
				ok.Disabled(s.busy)
				if ok.Clicked() {
					a.confirmClone()
				}
			})
		})
	})
}

func (a *App) cloneParamField(c *ui.Context, tk *theme.Tokens, p service.ParamRow) {
	s := &a.clone
	label := p.Label
	if p.Required {
		label += " *"
	}
	detailField(c, tk, label, "", func() {
		switch p.Type {
		case "bool":
			want := s.values[p.Key]
			on := want == "true"
			sw := choice.Switch(c.Key("clone:"+p.Key), &on, choice.SwitchProps{})
			sw.Label(p.Label)
			if on != (want == "true") {
				s.values[p.Key] = boolText(on)
			}
		case "select":
			value := s.values[p.Key]
			options := make([]field.SelectOption, 0, len(p.Options))
			for _, o := range p.Options {
				options = append(options, field.SelectOption{Value: o, Label: o})
			}
			field.Select(c.Key("clone:"+p.Key), &value, field.SelectProps{Options: options})
			s.values[p.Key] = value
		default:
			value := s.values[p.Key]
			ui.Row(c.Key("clone:"+p.Key)).Gap(8).AlignItems(ui.Center).Children(func() {
				growField(c, func() {
					in := field.Input(c, &value, field.InputProps{})
					if p.Secret && !s.reveal[p.Key] {
						in.Password()
					}
				})
				if p.Secret {
					toggle := "显示"
					if s.reveal[p.Key] {
						toggle = "隐藏"
					}
					if b := action.Button(c, toggle, action.ButtonProps{Size: theme.Small}); b.Clicked() {
						s.reveal[p.Key] = !s.reveal[p.Key]
					}
				}
			})
			s.values[p.Key] = value
		}
	})
}

func (a *App) confirmClone() {
	s := &a.clone
	if s.busy || s.sourceID == "" {
		return
	}
	sourceID, name := s.sourceID, s.name
	values := copyValues(s.values)
	s.busy = true
	s.err = ""
	a.invalidate()
	go func() {
		detail, err := a.pulse.CloneTask(sourceID, name, values)
		mygo.RunOnMain(func() {
			a.clone.busy = false
			if err != nil {
				a.clone.err = err.Error()
				a.invalidate()
				return
			}
			a.clone.open = false
			if detail.Task.Script != "" {
				a.selectStackTask(detail.Task.Script, detail.Task.ID)
			}
			a.writeGen++
			a.refreshTasks()
			a.toastSuccess("已克隆任务", detail.Task.Name)
			a.invalidate()
		})
	}()
}
