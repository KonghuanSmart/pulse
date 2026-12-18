package logs

import (
	"fmt"
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"pulse/internal/luaexec"
	"pulse/internal/service"
	"pulse/locales"
)

func (p *Page) header(c *ui.Context, tk *theme.Tokens) {
	run := p.selectedRun()
	running := p.runActive()
	header := ui.Row(c).Height(64).Shrink(0).PaddingX(28).AlignItems(ui.Center).
		Justify(ui.SpaceBetween).Background(tk.BgContainer).
		InsetShadow(0, -1, 0, 0, tk.BorderSecondary)
	header.Children(func() {
		ui.Text(c, "执行时序与日志工作台").FontSize(18).FontWeight(600).
			TextColor(tk.Text).SingleLine()
		ui.Row(c).Gap(10).AlignItems(ui.Center).Shrink(0).Children(func() {
			if running {
				ui.Text(c, "运行进行中，结束后才能清空").FontSize(12).
					TextColor(tk.TextDescription).SingleLine()
			}
			copyBtn := action.Button(c, p.copyLabel(), action.ButtonProps{Size: theme.Small})
			copyBtn.Disabled(len(p.view) == 0)
			if copyBtn.Clicked() {
				p.copyLogs(c)
			}
			if !p.copiedUntil.IsZero() && p.copiedUntil.After(p.now) {
				c.After(p.copiedUntil.Sub(p.now))
			}
			clearBtn := action.Button(c, "清空本次输出", action.ButtonProps{Size: theme.Small})
			clearBtn.TextColor(tk.Error).Border(1, tk.ErrorBorder)
			clearBtn.Disabled(run == nil || run.Active || len(p.lines) == 0)
			if clearBtn.Clicked() {
				p.clearOpen = true
			}
		})
	})
}

func (p *Page) rail(c *ui.Context, tk *theme.Tokens) {
	rail := ui.Column(c).Width(railWidth).Shrink(0).Radius(tk.BorderRadiusLG).
		Border(1, tk.BorderSecondary).Clip().Background(tk.BgContainer)
	rail.Children(func() {
		p.railHead(c, tk)
		p.runStream(c, tk)
	})
}

func (p *Page) railHead(c *ui.Context, tk *theme.Tokens) {
	head := ui.Column(c).Padding(12, 14).Gap(10).
		InsetShadow(0, -1, 0, 0, tk.BorderSecondary)
	head.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Text(c, "目标任务").FontSize(13).FontWeight(600).
				TextColor(tk.Text).SingleLine()
			ui.Text(c, "近 50 次运行").FontSize(11).TextColor(tk.TextTertiary).SingleLine()
		})
		if len(p.tasks) == 0 {
			ui.Text(c, "还没有任务").FontSize(12).TextColor(tk.TextTertiary).SingleLine()
			return
		}
		options := make([]field.SelectOption, 0, len(p.tasks)+1)
		options = append(options, field.SelectOption{
			Value: "",
			Label: "全部任务",
		})
		for _, t := range p.tasks {
			options = append(options, field.SelectOption{
				Value: t.ID,
				Label: t.Name,
			})
		}
		selected := p.taskID
		field.Select(c, &selected, field.SelectProps{Options: options, Size: theme.Small})
		if selected != p.taskID {
			p.taskID = selected
			p.selectRun("")
			p.forgetRuns()
		}
	})
}

func (p *Page) runStream(c *ui.Context, tk *theme.Tokens) {
	ui.Scroll(c).ScrollbarInsets(6, 1, 6, 0).Grow(1).Basis(0).MinHeight(0).Children(func() {
		list := ui.Column(c).Padding(6, 10, 6, 6).Gap(4).AlignItems(ui.Stretch)
		list.Children(func() {
			if len(p.runs) == 0 {
				message := "暂无历史运行记录"
				if len(p.tasks) == 0 {
					message = "还没有任务"
				} else if p.taskID != "" {
					message = "该任务暂无历史运行记录"
				}
				ui.Text(c, message).FontSize(12).TextColor(tk.TextTertiary).
					Padding(24, 0).SingleLine()
				return
			}
			for i := range p.runs {
				p.runCard(c, tk, p.runs[i])
			}
		})
	})
}

func (p *Page) runCard(c *ui.Context, tk *theme.Tokens, r service.RunRow) {
	active := r.ID == p.runID
	bg, border := tk.BgContainer, ui.Transparent
	if active {
		bg, border = tk.PrimaryFillTertiary, tk.PrimaryBorder
	}
	taskName := runTaskLabel(&r)
	card := ui.ButtonBase(c.Key(r.ID)).Label(taskName+" "+r.Time+" "+runLabel(r)).Column().
		Padding(10, 12).Gap(4).Radius(tk.BorderRadius).Border(1, border).
		Background(bg).AlignItems(ui.Stretch).AlignSelf(ui.Stretch).Cursor(ui.CursorPointer)
	if !active && card.Hovered() {
		card.Background(tk.FillTertiary)
	}
	card.Children(func() {
		if active {
			ui.Box(c).Absolute().Left(0).Top(8).Bottom(8).Width(3).Radius(2).
				Background(tk.Primary).IgnoreInput(true)
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Text(c, taskName).FontSize(13).FontWeight(600).TextColor(tk.Text).
				Grow(1).Basis(0).MinWidth(0).SingleLine()
			statusTag(c, r)
		})
		ui.Row(c).Gap(8).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Text(c, r.Time).Font("monospace").FontFeatures("tnum").
				FontSize(12).TextColor(tk.TextSecondary).SingleLine()
			if r.SkewMs != nil {
				ui.Text(c, "Δ "+signed(*r.SkewMs)+"ms").Font("monospace").
					FontFeatures("tnum").FontSize(11).FontWeight(500).
					TextColor(tk.Primary).Shrink(0).SingleLine()
			}
		})
		ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
			if r.Phase == luaexec.PhaseSetup {
				modeTag(c, tk, locales.RunPhaseSetup())
			}
			modeTag(c, tk, r.Mode)
			meta := "定时脉冲 · " + r.Duration
			if r.Manual {
				meta = "手动触发 · " + r.Duration
			}
			ui.Text(c, meta).FontSize(12).TextColor(tk.TextTertiary).SingleLine().MinWidth(0)
		})
	})
	if card.Clicked() {
		p.selectRun(r.ID)
		p.loadAt = p.now
		p.loadOutput(true)
	}
}

func modeTag(c *ui.Context, tk *theme.Tokens, mode string) ui.Element {
	tag := ui.Row(c).Height(18).PaddingX(5).Radius(tk.BorderRadiusXS).
		AlignItems(ui.Center).Shrink(0).Background(tk.FillTertiary)
	tag.Children(func() {
		ui.Text(c, mode).Font("monospace").FontSize(11).
			TextColor(tk.TextTertiary).SingleLine()
	})
	return tag
}

// qrWaitingTag 返回等待阶段的标签配色：待扫码与已扫码用警告色，过期用错误色；
// 等待输入用警告色；已确认或没有等待项时返回 false，仍按运行状态本身着色。
func qrWaitingTag(r service.RunRow) (display.TagColor, bool) {
	if !r.Active {
		return display.TagGray, false
	}
	if r.Input != nil {
		return display.TagWarning, true
	}
	if r.QR == nil {
		return display.TagGray, false
	}
	switch r.QR.Status {
	case luaexec.QRPending, luaexec.QRScanned:
		return display.TagWarning, true
	case luaexec.QRExpired:
		return display.TagError, true
	}
	return display.TagGray, false
}

func statusTag(c *ui.Context, r service.RunRow) ui.Element {
	color := display.TagGray
	switch r.Status {
	case service.StatusRunning:
		color = display.TagProcessing
	case service.StatusOK:
		color = display.TagSuccess
	case service.StatusFailed:
		color = display.TagError
	}
	if qrColor, waiting := qrWaitingTag(r); waiting {
		color = qrColor
	}
	label := r.StatusText
	if label == "" {
		label = runLabel(r)
	}
	return display.Tag(c, label, display.TagProps{
		Variant: display.TagFilled,
		Color:   color,
		Size:    theme.Small,
	})
}

func runLabel(r service.RunRow) string {
	if _, waiting := qrWaitingTag(r); waiting {
		return r.StatusText
	}
	switch r.Status {
	case service.StatusRunning:
		return "运行中"
	case service.StatusOK:
		return "成功"
	case service.StatusFailed:
		return "失败"
	case service.StatusCanceled:
		return "已取消"
	}
	return "未运行"
}

func signed(v float64) string {
	return fmt.Sprintf("%+.2f", v)
}

func number(v int) string {
	return strconv.Itoa(v)
}

func (p *Page) clearDialog(c *ui.Context, tk *theme.Tokens) {
	if !p.clearOpen {
		return
	}
	runID := p.runID
	message := "将删除 " + runID + " 的全部输出日志，运行历史记录保留。此操作不可撤销。"
	feedbackModal(c, &p.clearOpen, "清空本次运行输出？", message, tk, func() {
		p.clearLog()
	})
}
