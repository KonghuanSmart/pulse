package nativeui

import (
	"context"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"pulse/internal/service"
)

type addState struct {
	open   bool
	path   string
	name   string
	probed *service.ProbeInfo
	err    string
	busy   bool
}

func (a *App) openAdd() {
	a.add = addState{open: true}
}

func (a *App) modalAdd(c *ui.Context, tk *theme.Tokens) {
	s := &a.add
	feedback.Modal(c, &s.open, feedback.ModalProps{
		Title:    "添加定时任务",
		Width:    640,
		NoFooter: true,
	}, func() {
		ui.Column(c).Gap(14).Children(func() {
			ui.Column(c).Gap(6).Children(func() {
				ui.Text(c, "任务文件路径 (.lua 脚本或已编译 exe)").FontSize(13).FontWeight(500).
					TextColor(tk.TextLabel).SingleLine()
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					growField(c, func() {
						in := field.Input(c, &s.path, field.InputProps{
							Placeholder: `例如 D:\tasks\daily-report.lua`,
						})
						in.Font("monospace")
					})
					probe := action.Button(c, "读取元数据", action.ButtonProps{})
					probe.Disabled(s.busy)
					if probe.Clicked() {
						a.probeAdd()
					}
				})
				ui.Text(c, "自动检测文件头部注释声明或执行 describe 子命令").FontSize(12).
					TextColor(tk.TextDescription)
				if s.err != "" {
					ui.Text(c, s.err).FontSize(12).TextColor(tk.Error)
				}
			})
			if s.probed != nil {
				a.probedBox(c, tk)
			}
			a.addFooter(c)
		})
	})
}

func (a *App) probedBox(c *ui.Context, tk *theme.Tokens) {
	s := &a.add
	p := s.probed
	box := ui.Column(c).Gap(10).Padding(12).Radius(tk.BorderRadius).Background(tk.FillTertiary)
	box.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			statusChip(c, tk, toneOK, "元数据解析通过")
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				display.Tag(c, string(p.Kind), display.TagProps{
					Variant: display.TagBorderless,
					Color:   kindTagColor(p.Kind),
					Size:    theme.Small,
				})
				display.Tag(c, string(p.Mode), display.TagProps{
					Variant: display.TagFilled,
					Size:    theme.Small,
				})
			})
		})
		ui.Column(c).Gap(6).Children(func() {
			ui.Text(c, "任务显示名").FontSize(13).FontWeight(500).TextColor(tk.TextLabel).SingleLine()
			field.Input(c, &s.name, field.InputProps{})
		})
		obsRow(c, tk,
			obsField{label: "默认 Cron", value: textOr(p.Cron), mono: true},
			obsField{label: "参数声明", value: strconv.Itoa(len(p.Params)) + " 项"},
		)
		obsRow(c, tk, obsField{label: "说明描述", value: textOr(p.Desc)})
	})
}

func (a *App) addFooter(c *ui.Context) {
	s := &a.add
	foot := ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(8, 0, 0, 0)
	foot.Children(func() {
		display.Text(c, "添加后可随时修改调度规则", display.TextProps{
			Type: display.TextSecondary, FontSize: 12,
		}).Grow(1)
		if b := action.Button(c, "取消", action.ButtonProps{Size: theme.Small}); b.Clicked() {
			s.open = false
		}
		confirm := action.Button(c, "确认添加", action.ButtonProps{Variant: action.Primary, Size: theme.Small})
		confirm.Disabled(s.probed == nil || s.busy)
		if confirm.Clicked() {
			a.confirmAdd()
		}
	})
}

func (a *App) probeAdd() {
	s := &a.add
	path := strings.TrimSpace(s.path)
	if path == "" {
		s.err = "请先输入 .lua 或 .exe 文件路径"
		return
	}
	if s.busy {
		return
	}
	s.busy = true
	s.err = ""
	go func() {
		info, err := a.pulse.ProbeTask(context.Background(), path)
		mygo.RunOnMain(func() {
			a.add.busy = false
			a.invalidate()
			if strings.TrimSpace(a.add.path) != path {
				a.add.probed = nil
				return
			}
			if err != nil {
				a.add.probed = nil
				a.toastError("读取任务元数据失败", err)
				return
			}
			a.add.probed = &info
			a.add.name = info.Name
		})
	}()
}

func (a *App) confirmAdd() {
	s := &a.add
	if s.probed == nil || s.busy {
		return
	}
	path := s.probed.Path
	name := strings.TrimSpace(s.name)
	s.busy = true
	go func() {
		err := a.pulse.AddTask(context.Background(), path, name)
		mygo.RunOnMain(func() {
			a.add.busy = false
			if err != nil {
				a.toastError("添加任务失败", err)
				a.invalidate()
				return
			}
			a.add.open = false
			a.refreshTasks()
			a.invalidate()
		})
	}()
}

func textOr(text string) string {
	if text == "" {
		return "—"
	}
	return text
}

func growField(c *ui.Context, build func()) {
	box := ui.Box(c).Grow(1).Basis(0).AlignItems(ui.Stretch)
	box.Children(build)
}
