package nativeui

import (
	"fmt"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"pulse/internal/luaexec"
	"pulse/internal/service"
	"pulse/locales"
)

// inputDraft 是界面上正在填写的表单草稿：按请求 id 保存在内存里，
// 先放后台后再次打开时保留已输入的内容，从不发送给运行日志或历史。
// clicking 记录本窗口正在等待结果的按钮，prompt 展示按钮回调的提示或错误，
// cooldowns 缓存按钮回调返回的冷却截止时刻。
type inputDraft struct {
	values    map[string]string
	err       string
	prompt    string
	promptErr bool
	clicking  string
	cooldowns map[string]int64
	settled   map[string]bool
}

// draft 返回某个表单请求的草稿，没有时新建。
func (s *qrGate) draft(requestID string) *inputDraft {
	if s.drafts == nil {
		s.drafts = make(map[string]*inputDraft)
	}
	draft, ok := s.drafts[requestID]
	if !ok {
		draft = &inputDraft{values: make(map[string]string)}
		s.drafts[requestID] = draft
	}
	return draft
}

// clearInput 在提交成功后立刻摘掉对应等待项，避免刷新前的重复提交。
func (s *qrGate) clearInput(runID, requestID string) {
	delete(s.drafts, requestID)
	for i := range s.entries {
		entry := &s.entries[i]
		if entry.runID == runID && entry.input != nil && entry.input.RequestID == requestID {
			s.entries = append(s.entries[:i], s.entries[i+1:]...)
			return
		}
	}
}

func inputSubtitle(entry *qrWaiting) string {
	if entry.input != nil && entry.input.Hint != "" {
		return entry.input.Hint
	}
	return locales.InputWaitingHint()
}

// inputGlobalBanner 渲染跨页的等待输入提示条：与扫码提示条使用同一展示位。
func (a *App) inputGlobalBanner(c *ui.Context, tk *theme.Tokens, entry *qrWaiting) {
	accent := toneColor(tk, toneWarn)
	banner := ui.Row(c).Margin(12, 28, 0, 28).Padding(10, 14).Gap(12).
		Radius(tk.BorderRadius).AlignItems(ui.Center).Justify(ui.SpaceBetween).
		Background(theme.Mix(tk.BgContainer, accent, 0.06)).
		InsetShadow(0, 0, 0, 1, accent.Alpha(0.22))
	banner.Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Grow(1).Basis(0).MinWidth(0).Children(func() {
			badgeBox := ui.Row(c).Size(28, 28).Radius(7).Center().Shrink(0).
				Background(accent.Alpha(0.12))
			badgeBox.Children(func() {
				ui.Icon(c, lucide.TextCursorInput()).FontSize(15).TextColor(accent)
			})
			ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).Basis(0).MinWidth(0).Children(func() {
				ui.Text(c, entry.name).FontSize(13).FontWeight(600).TextColor(tk.Text).SingleLine().Shrink(0)
				statusChip(c, tk, toneWarn, locales.InputWaiting())
				ui.Text(c, inputSubtitle(entry)).FontSize(12).TextColor(tk.TextSecondary).
					SingleLine().Grow(1).Basis(0).MinWidth(0)
			})
		})
		ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
			if b := action.Button(c, locales.InputLocateTask(), action.ButtonProps{Size: theme.Small, Variant: action.Text}); b.Clicked() {
				a.openDetail(entry.taskID)
			}
			if iconButton(c, locales.InputFillForm(), lucide.TextCursorInput(), action.ButtonProps{Variant: action.Primary, Size: theme.Small}).Clicked() {
				a.openQRModal(entry.runID)
			}
		})
	})
}

// inputDetailSection 渲染任务详情「运行概况」顶部的等待输入卡片。
func (a *App) inputDetailSection(c *ui.Context, tk *theme.Tokens, entry *qrWaiting) {
	accent := toneColor(tk, toneWarn)
	card := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined})
	card.Padding(16).Gap(16).Background(theme.Mix(tk.BgContainer, accent, 0.035)).
		Border(1, accent.Alpha(0.28))
	card.Children(func() {
		ui.Row(c).Gap(20).AlignItems(ui.Center).Children(func() {
			emblem := ui.Row(c).Size(52, 52).Radius(12).Center().Shrink(0).
				Background(accent.Alpha(0.12))
			emblem.Children(func() {
				ui.Icon(c, lucide.TextCursorInput()).FontSize(26).TextColor(accent)
			})
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(10).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, entry.input.Title).FontSize(15).FontWeight(600).TextColor(tk.Text).SingleLine()
					statusChip(c, tk, toneWarn, locales.InputWaiting())
				})
				ui.Text(c, inputSubtitle(entry)).FontSize(13).LineHeight(1.5).TextColor(tk.TextSecondary)
				ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					if iconButton(c, locales.InputFillForm(), lucide.TextCursorInput(), action.ButtonProps{Variant: action.Primary, Size: theme.Small}).Clicked() {
						a.openQRModal(entry.runID)
					}
				})
			})
		})
	})
}

// modalInput 渲染聚焦的等待输入弹窗：表单字段、提交、先放后台、终止运行与校验错误。
func (a *App) modalInput(c *ui.Context, tk *theme.Tokens, entry *qrWaiting) {
	form := entry.input
	draft := a.qr.draft(form.RequestID)
	feedback.Modal(c, &a.qr.open, feedback.ModalProps{
		Title:    form.Title,
		Width:    440,
		NoFooter: true,
	}, func() {
		ui.Column(c).Gap(16).AlignItems(ui.Stretch).Children(func() {
			head := ui.Row(c).Padding(10, 12).Gap(10).Radius(tk.BorderRadius).
				Background(tk.FillTertiary).AlignItems(ui.Center).Justify(ui.SpaceBetween)
			head.Children(func() {
				ui.Row(c).Gap(10).AlignItems(ui.Center).Grow(1).Basis(0).MinWidth(0).Children(func() {
					emblem := ui.Row(c).Size(32, 32).Radius(8).Center().Shrink(0).
						Background(tk.PrimaryFillTertiary)
					emblem.Children(func() {
						ui.Icon(c, lucide.TextCursorInput()).FontSize(17).TextColor(tk.Primary)
					})
					ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, entry.name).FontSize(14).FontWeight(600).TextColor(tk.Text).SingleLine()
						ui.Text(c, entry.runID).Font("monospace").FontSize(11).
							TextColor(tk.TextTertiary).SingleLine()
					})
				})
				statusChip(c, tk, toneWarn, locales.InputWaiting())
			})

			if others := a.qr.activeEntries(); len(others) > 1 {
				labels := make([]string, len(others))
				index := 0
				for i, e := range others {
					labels[i] = e.name
					if e.runID == entry.runID {
						index = i
					}
				}
				action.Segmented(c, &index, labels, action.SegmentedProps{Size: theme.Small})
				if others[index].runID != entry.runID {
					a.openQRModal(others[index].runID)
				}
			}

			if form.Hint != "" {
				ui.Text(c, form.Hint).FontSize(13).LineHeight(1.5).TextColor(tk.TextSecondary)
			}

			ui.Column(c).Gap(12).Children(func() {
				for _, f := range form.Fields {
					key := f.Key
					label := f.Label
					if f.Required {
						label += " *"
					}
					ui.Column(c).Gap(6).Children(func() {
						ui.Text(c, label).FontSize(13).FontWeight(500).TextColor(tk.TextLabel).SingleLine()
						buildInput := func() {
							value := draft.values[key]
							props := field.InputProps{Size: theme.Middle, Placeholder: f.Placeholder}
							if f.Type == luaexec.InputTypePassword {
								field.InputPassword(c, &value, props)
							} else {
								field.Input(c, &value, props)
							}
							draft.values[key] = value
						}
						if f.Button == nil {
							buildInput()
							return
						}
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							growField(c, buildInput)
							a.inputButton(c, entry, draft, form, f)
						})
					})
				}
			})

			if draft.err != "" {
				feedback.Alert(c, draft.err, feedback.AlertProps{Type: feedback.Error})
			}
			if draft.prompt != "" {
				alertType := feedback.Success
				if draft.promptErr {
					alertType = feedback.Error
				}
				feedback.Alert(c, draft.prompt, feedback.AlertProps{Type: alertType})
			}

			foot := ui.Row(c).Padding(12, 0, 0, 0).Gap(8).AlignItems(ui.Center).
				Justify(ui.SpaceBetween).InsetShadow(0, 1, 0, 0, tk.BorderSecondary)
			foot.Children(func() {
				stopBtn := action.Button(c, locales.InputStopRun(), action.ButtonProps{Size: theme.Small})
				stopBtn.TextColor(tk.Error).Border(1, tk.ErrorBorder)
				if stopBtn.Clicked() {
					a.qr.open = false
					a.stopTask(entry.taskID)
				}
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					if b := action.Button(c, locales.InputOpenTaskDetail(), action.ButtonProps{Size: theme.Small, Variant: action.Text}); b.Clicked() {
						a.qr.open = false
						a.openDetail(entry.taskID)
					}
					if b := action.Button(c, locales.InputSendToBackground(), action.ButtonProps{Size: theme.Small}); b.Clicked() {
						a.qr.open = false
					}
					submitLabel := form.SubmitLabel
					if submitLabel == "" {
						submitLabel = locales.InputSubmit()
					}
					busy := draft.clicking != "" || inputFormBusy(form, draft)
					submit := action.Button(c, submitLabel, action.ButtonProps{Variant: action.Primary, Size: theme.Small})
					submit.Disabled(busy)
					if submit.Clicked() {
						a.submitInput(entry, draft)
					}
				})
			})
		})
	})
}

// inputFormBusy 报告表单是否有按钮回调正在服务端执行；本窗口已完成回调的字段
// 忽略轮询旧快照里的发送中，避免按钮与提交没及时恢复。
func inputFormBusy(form *service.RunInputRow, draft *inputDraft) bool {
	if form == nil {
		return false
	}
	for _, f := range form.Fields {
		if f.Button != nil && f.Button.Sending && !draft.settled[f.Key] {
			return true
		}
	}
	return false
}

// inputCooldownSec 返回按钮冷却剩余秒数（向上取整），未在冷却时为 0。
func inputCooldownSec(endsMs, nowMs int64) int {
	if endsMs <= 0 || endsMs <= nowMs {
		return 0
	}
	return int((endsMs - nowMs + 999) / 1000)
}

// inputButton 渲染字段旁的内嵌按钮：发送中禁用，成功后按剩余冷却展示倒计时。
func (a *App) inputButton(c *ui.Context, entry *qrWaiting, draft *inputDraft, form *service.RunInputRow, f service.RunInputFieldRow) {
	button := f.Button
	if button == nil {
		return
	}
	sending := draft.clicking == f.Key || (button.Sending && !draft.settled[f.Key])
	busy := sending || draft.clicking != "" || inputFormBusy(form, draft)
	label := button.Label
	if sending {
		label = locales.InputButtonSending()
	} else {
		ends := button.CooldownEndsMs
		if local := draft.cooldowns[f.Key]; local > ends {
			ends = local
		}
		if remaining := inputCooldownSec(ends, a.now.UnixMilli()); remaining > 0 {
			label = fmt.Sprintf("%s (%ds)", button.Label, remaining)
			busy = true
		}
	}
	b := action.Button(c, label, action.ButtonProps{})
	b.Disabled(busy)
	if b.Clicked() {
		a.clickInputButton(entry, draft, f.Key)
	}
}

// clickInputButton 异步执行字段按钮回调：点击期间按钮显示发送中并禁用，
// 返回后在表单内展示提示或错误，并刷新冷却状态。
func (a *App) clickInputButton(entry *qrWaiting, draft *inputDraft, fieldKey string) {
	form := entry.input
	if form == nil || draft.clicking != "" || inputFormBusy(form, draft) {
		return
	}
	values := make(map[string]string, len(form.Fields))
	for _, f := range form.Fields {
		values[f.Key] = draft.values[f.Key]
	}
	taskID, runID, requestID := entry.taskID, entry.runID, form.RequestID
	draft.clicking = fieldKey
	delete(draft.settled, fieldKey)
	draft.err = ""
	draft.prompt = ""
	draft.promptErr = false
	a.invalidate()
	go func() {
		result, err := a.pulse.ClickInputButton(taskID, runID, requestID, fieldKey, values)
		mygo.RunOnMain(func() {
			if draft.clicking == fieldKey {
				draft.clicking = ""
			}
			if draft.settled == nil {
				draft.settled = make(map[string]bool)
			}
			draft.settled[fieldKey] = true
			if err != nil {
				draft.prompt = err.Error()
				draft.promptErr = true
			} else {
				draft.prompt = result.Message
				draft.promptErr = false
				if result.CooldownEndsMs > 0 {
					if draft.cooldowns == nil {
						draft.cooldowns = make(map[string]int64)
					}
					draft.cooldowns[fieldKey] = result.CooldownEndsMs
				}
			}
			a.sync()
			a.invalidate()
		})
	}()
}

// submitInput 把表单草稿提交给服务层校验；校验失败时在弹窗内展示错误并保留输入，
// 成功后立刻摘掉等待项并刷新运行列表。
func (a *App) submitInput(entry *qrWaiting, draft *inputDraft) {
	form := entry.input
	if form == nil {
		return
	}
	values := make(map[string]string, len(form.Fields))
	for _, f := range form.Fields {
		values[f.Key] = draft.values[f.Key]
	}
	draft.err = ""
	draft.prompt = ""
	draft.promptErr = false
	if err := a.pulse.SubmitInput(entry.taskID, entry.runID, form.RequestID, values); err != nil {
		draft.err = err.Error()
		a.invalidate()
		return
	}
	a.qr.clearInput(entry.runID, form.RequestID)
	a.qr.open = false
	a.sync()
	a.invalidate()
}
