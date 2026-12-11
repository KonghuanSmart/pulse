package nativeui

import (
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// newTaskCronDefault 是新建对话框里调度输入框的初始值，只是界面预填：
// 用户改了就把填的值写进 task.json，界面不替用户决定调度。
const newTaskCronDefault = "0 9 * * *"

type createState struct {
	open bool
	name string
	cron string
	err  string
	busy bool
}

func (a *App) openCreate() {
	a.create = createState{open: true, cron: newTaskCronDefault}
}

func (a *App) modalCreate(c *ui.Context, tk *theme.Tokens) {
	s := &a.create
	feedback.Modal(c, &s.open, feedback.ModalProps{
		Title:    "新建任务",
		Width:    520,
		NoFooter: true,
	}, func() {
		ui.Column(c).Gap(14).Children(func() {
			detailField(c, tk, "任务名称",
				`只作显示名：1–64 字符，不能含控制字符；任务目录用自动生成的 id`, func() {
					field.Input(c, &s.name, field.InputProps{
						Placeholder: "例如 每日签到",
					}).AutoFocus()
				})
			detailField(c, tk, "Cron 表达式 (秒 分 时 日 月 周)",
				"6 段：秒 分 时 日 月 周（按本机时区）；5 段等价于秒位补 0", func() {
					in := field.Input(c, &s.cron, field.InputProps{
						Placeholder: newTaskCronDefault,
					})
					in.Font("monospace")
				})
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
				label := "创建任务"
				if s.busy {
					label = "创建中…"
				}
				ok := action.Button(c, label, action.ButtonProps{Variant: action.Primary, Size: theme.Small})
				ok.Disabled(s.busy || strings.TrimSpace(s.name) == "" || strings.TrimSpace(s.cron) == "")
				if ok.Clicked() {
					a.confirmCreate()
				}
			})
		})
	})
}

func (a *App) confirmCreate() {
	s := &a.create
	if s.busy || strings.TrimSpace(s.name) == "" || strings.TrimSpace(s.cron) == "" {
		return
	}
	name, cron := s.name, s.cron
	s.busy = true
	s.err = ""
	a.invalidate()
	go func() {
		detail, err := a.pulse.CreateTask(name, cron)
		mygo.RunOnMain(func() {
			a.create.busy = false
			if err != nil {
				a.create.err = err.Error()
				a.invalidate()
				return
			}
			a.create.open = false
			a.writeGen++
			a.refreshTasks()
			a.detail = detailState{open: true, id: detail.Task.ID, reveal: map[string]bool{}}
			a.detail.adopt(detail)
			a.invalidate()
		})
	}()
}
