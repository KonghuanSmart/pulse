package nativeui

import (
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/code"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"pulse/internal/luaexec"
	"pulse/internal/service"
)

// qrWaiting 是一次还在等用户扫码的运行：数据来自运行行上的 RunQRRow。
type qrWaiting struct {
	runID  string
	taskID string
	name   string
	qr     service.RunQRRow
}

// qrGate 收集所有带二维码的运行，供侧栏徽标、跨页提示条、任务详情与聚焦弹窗共用。
// 已确认（confirmed）的运行仍保留在列表里用于收尾展示，但不再算「等待扫码」。
type qrGate struct {
	entries []qrWaiting
	focus   string
	open    bool
}

// adopt 用新的运行列表与任务名刷新扫码状态，报告有没有要重画的变化。
func (s *qrGate) adopt(runs []service.RunRow, tasks []service.TaskRow) bool {
	names := make(map[string]string, len(tasks))
	for _, t := range tasks {
		names[t.ID] = t.Name
	}
	entries := make([]qrWaiting, 0, len(runs))
	for _, r := range runs {
		if r.QR == nil {
			continue
		}
		name := names[r.TaskID]
		if name == "" {
			name = r.TaskID
		}
		entries = append(entries, qrWaiting{
			runID:  r.ID,
			taskID: r.TaskID,
			name:   name,
			qr:     *r.QR,
		})
	}
	changed := !slices.Equal(s.entries, entries)
	s.entries = entries
	if !s.has(s.focus) {
		next := ""
		if e := s.firstWaiting(); e != nil {
			next = e.runID
		}
		if next != s.focus {
			s.focus = next
			changed = true
		}
	}
	if s.focus == "" && s.open {
		s.open = false
		changed = true
	}
	return changed
}

func (s *qrGate) has(runID string) bool {
	for i := range s.entries {
		if s.entries[i].runID == runID {
			return true
		}
	}
	return false
}

// banner 返回第一个仍需要用户处理（待扫码 / 已扫码 / 已过期）的运行。
func (s *qrGate) firstWaiting() *qrWaiting {
	for i := range s.entries {
		if s.entries[i].qr.Status != luaexec.QRConfirmed {
			return &s.entries[i]
		}
	}
	return nil
}

func (s *qrGate) activeEntries() []*qrWaiting {
	out := make([]*qrWaiting, 0, len(s.entries))
	for i := range s.entries {
		if s.entries[i].qr.Status != luaexec.QRConfirmed {
			out = append(out, &s.entries[i])
		}
	}
	return out
}

func (s *qrGate) expireAny() bool {
	for i := range s.entries {
		if s.entries[i].qr.Status == luaexec.QRExpired {
			return true
		}
	}
	return false
}

func (s *qrGate) forTask(taskID string) *qrWaiting {
	for i := range s.entries {
		if s.entries[i].taskID == taskID && s.entries[i].qr.Status != luaexec.QRConfirmed {
			return &s.entries[i]
		}
	}
	return nil
}

func (s *qrGate) focused() *qrWaiting {
	for i := range s.entries {
		if s.entries[i].runID == s.focus {
			return &s.entries[i]
		}
	}
	return s.firstWaiting()
}

func qrStatusLabel(status string) string {
	switch status {
	case luaexec.QRScanned:
		return "已扫码待确认"
	case luaexec.QRConfirmed:
		return "已确认"
	case luaexec.QRExpired:
		return "二维码已过期"
	}
	return "等待扫码"
}

func qrStatusCopy(status string) string {
	switch status {
	case luaexec.QRScanned:
		return "已检测到扫码，请在手机端确认以继续运行"
	case luaexec.QRConfirmed:
		return "扫码确认完成，任务已恢复运行"
	case luaexec.QRExpired:
		return "二维码已过期，请重新发起任务获取新二维码"
	}
	return "请使用手机扫描二维码完成确认"
}

func qrTone(status string) tone {
	switch status {
	case luaexec.QRScanned:
		return toneWarn
	case luaexec.QRConfirmed:
		return toneOK
	case luaexec.QRExpired:
		return toneErr
	}
	return toneWarn
}

func qrTitle(entry *qrWaiting) string {
	if entry.qr.Title != "" {
		return entry.qr.Title
	}
	return qrStatusLabel(entry.qr.Status)
}

// qrCounting 报告这条二维码是否带倒计时：没有 expires_in 的运行不显示倒计时。
func qrCounting(entry *qrWaiting) bool {
	if entry.qr.ExpiresAtMs <= 0 {
		return false
	}
	return entry.qr.Status == luaexec.QRPending || entry.qr.Status == luaexec.QRScanned
}

func qrCountdown(entry *qrWaiting, now time.Time) string {
	return fmtQRCountdown(remainingSec(entry.qr.ExpiresAtMs, now))
}

func qrSubtitle(entry *qrWaiting) string {
	switch {
	case entry.qr.Status == luaexec.QRExpired && entry.qr.Hint != "":
		return entry.qr.Hint + " · 二维码已过期，请重新发起任务"
	case entry.qr.Hint != "":
		return entry.qr.Hint
	}
	return qrStatusCopy(entry.qr.Status)
}

func qrSubtitleWithCountdown(entry *qrWaiting, now time.Time) string {
	text := qrSubtitle(entry)
	if qrCounting(entry) {
		text += " · 剩余 " + qrCountdown(entry, now)
	}
	return text
}

func fmtQRCountdown(sec int) string {
	if sec <= 0 {
		return "00:00"
	}
	return fmt.Sprintf("%02d:%02d", sec/60, sec%60)
}

// qrGlobalBanner 渲染主区域顶部的跨页等待扫码提示条，用户在任意页面都能立即看到并一键打开扫码弹窗。
func (a *App) qrGlobalBanner(c *ui.Context, tk *theme.Tokens) {
	entry := a.qr.firstWaiting()
	if entry == nil {
		return
	}
	accent := toneColor(tk, qrTone(entry.qr.Status))
	icon := lucide.QrCode()
	primaryLabel := "去扫码"
	switch entry.qr.Status {
	case luaexec.QRScanned:
		icon = lucide.Smartphone()
		primaryLabel = "查看进度"
	case luaexec.QRExpired:
		icon = lucide.CircleAlert()
	}

	banner := ui.Row(c).Margin(12, 28, 0, 28).Padding(10, 14).Gap(12).
		Radius(tk.BorderRadius).AlignItems(ui.Center).Justify(ui.SpaceBetween).
		Background(theme.Mix(tk.BgContainer, accent, 0.06)).
		InsetShadow(0, 0, 0, 1, accent.Alpha(0.22))
	banner.Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Grow(1).Basis(0).MinWidth(0).Children(func() {
			badgeBox := ui.Row(c).Size(28, 28).Radius(7).Center().Shrink(0).
				Background(accent.Alpha(0.12))
			badgeBox.Children(func() {
				ui.Icon(c, icon).FontSize(15).TextColor(accent)
			})
			ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).Basis(0).MinWidth(0).Children(func() {
				ui.Text(c, entry.name).FontSize(13).FontWeight(600).TextColor(tk.Text).SingleLine().Shrink(0)
				statusChip(c, tk, qrTone(entry.qr.Status), qrStatusLabel(entry.qr.Status))
				ui.Text(c, qrSubtitleWithCountdown(entry, a.now)).FontSize(12).TextColor(tk.TextSecondary).
					SingleLine().Grow(1).Basis(0).MinWidth(0)
			})
		})
		ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
			if b := action.Button(c, "定位任务", action.ButtonProps{Size: theme.Small, Variant: action.Text}); b.Clicked() {
				a.openDetail(entry.taskID)
			}
			if entry.qr.Status != luaexec.QRExpired {
				if iconButton(c, primaryLabel, lucide.QrCode(), action.ButtonProps{Variant: action.Primary, Size: theme.Small}).Clicked() {
					a.openQRModal(entry.runID)
				}
			}
		})
	})
}

// qrCodeBox 渲染二维码主体：过期时交给 code.QRCode 盖过期层，已扫码/已确认时盖各自的状态层。
func (a *App) qrCodeBox(c *ui.Context, tk *theme.Tokens, entry *qrWaiting, size float32) {
	status := code.QRActive
	if entry.qr.Status == luaexec.QRExpired {
		status = code.QRExpired
	}
	wrap := ui.Box(c).Shrink(0)
	wrap.Children(func() {
		code.QRCode(c, entry.qr.Value, code.QRCodeProps{
			Size:       size,
			ErrorLevel: code.QRLevelM,
			Status:     status,
		})
		switch entry.qr.Status {
		case luaexec.QRScanned:
			mask := ui.Column(c).Absolute().Left(0).Right(0).Top(0).Bottom(0).Radius(16).Gap(8).
				Padding(16).AlignItems(ui.Center).Justify(ui.Center).
				Background(ui.RGBA(255, 255, 255, 0.94))
			mask.Children(func() {
				ui.Row(c).Size(40, 40).Radius(20).Center().Background(tk.SuccessFillTertiary).Children(func() {
					ui.Icon(c, lucide.CircleCheck()).FontSize(22).TextColor(tk.Success)
				})
				ui.Text(c, "扫描成功").FontSize(14).FontWeight(600).TextColor(ui.Hex("#111111")).SingleLine()
				ui.Text(c, "请在手机上确认登录").FontSize(12).TextColor(ui.Hex("#555555")).SingleLine()
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			})
		case luaexec.QRConfirmed:
			mask := ui.Column(c).Absolute().Left(0).Right(0).Top(0).Bottom(0).Radius(16).Gap(8).
				Padding(16).AlignItems(ui.Center).Justify(ui.Center).
				Background(ui.RGBA(255, 255, 255, 0.96))
			mask.Children(func() {
				ui.Row(c).Size(44, 44).Radius(22).Center().Background(tk.Success).Children(func() {
					ui.Icon(c, lucide.Check()).FontSize(22).TextColor(ui.RGB(255, 255, 255))
				})
				ui.Text(c, "验证通过").FontSize(15).FontWeight(600).TextColor(ui.Hex("#111111")).SingleLine()
				ui.Text(c, "任务已恢复后台运行").FontSize(12).TextColor(ui.Hex("#555555")).SingleLine()
			})
		}
	})
}

// qrDetailSection 渲染任务详情「运行概况」顶部的等待扫码卡片。
func (a *App) qrDetailSection(c *ui.Context, tk *theme.Tokens) {
	entry := a.qr.forTask(a.detail.id)
	if entry == nil {
		return
	}
	accent := toneColor(tk, qrTone(entry.qr.Status))
	card := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined})
	card.Padding(16).Gap(16).Background(theme.Mix(tk.BgContainer, accent, 0.035)).
		Border(1, accent.Alpha(0.28))
	card.Children(func() {
		ui.Row(c).Gap(20).AlignItems(ui.Center).Children(func() {
			a.qrCodeBox(c, tk, entry, 136)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(10).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, qrTitle(entry)).FontSize(15).FontWeight(600).TextColor(tk.Text).SingleLine()
					statusChip(c, tk, qrTone(entry.qr.Status), qrStatusLabel(entry.qr.Status))
				})
				ui.Text(c, qrSubtitle(entry)).FontSize(13).LineHeight(1.5).TextColor(tk.TextSecondary)
				if qrCounting(entry) {
					ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, lucide.Clock()).FontSize(13).TextColor(tk.TextTertiary)
						ui.Text(c, "剩余 "+qrCountdown(entry, a.now)).
							Font("monospace").FontFeatures("tnum").FontSize(12).TextColor(tk.TextSecondary).SingleLine()
					})
				}
				ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					if iconButton(c, "放大扫码", lucide.Maximize2(), action.ButtonProps{Variant: action.Primary, Size: theme.Small}).Clicked() {
						a.openQRModal(entry.runID)
					}
				})
			})
		})
	})
}

// openQRModal 打开聚焦扫码弹窗；runID 为空时锁定当前第一个等待中的运行。
func (a *App) openQRModal(runID string) {
	if runID == "" {
		if entry := a.qr.firstWaiting(); entry != nil {
			runID = entry.runID
		}
	}
	if runID == "" {
		return
	}
	a.qr.focus = runID
	a.qr.open = true
	a.invalidate()
}

// modalQR 渲染聚焦扫码弹窗：固定居中 440px，展示大尺寸二维码、实时倒计时与安全操作栏。
func (a *App) modalQR(c *ui.Context, tk *theme.Tokens) {
	entry := a.qr.focused()
	if entry == nil {
		a.qr.open = false
		return
	}
	feedback.Modal(c, &a.qr.open, feedback.ModalProps{
		Title:    "任务等待扫码确认",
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
						ui.Icon(c, lucide.QrCode()).FontSize(17).TextColor(tk.Primary)
					})
					ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, entry.name).FontSize(14).FontWeight(600).TextColor(tk.Text).SingleLine()
						ui.Text(c, entry.runID).Font("monospace").FontSize(11).
							TextColor(tk.TextTertiary).SingleLine()
					})
				})
				statusChip(c, tk, qrTone(entry.qr.Status), qrStatusLabel(entry.qr.Status))
			})

			if others := a.qr.activeEntries(); len(others) > 1 && entry.qr.Status != luaexec.QRConfirmed {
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

			ui.Column(c).AlignItems(ui.Center).Gap(12).Padding(4, 0).Children(func() {
				a.qrCodeBox(c, tk, entry, 200)
				if entry.qr.Title != "" {
					ui.Text(c, entry.qr.Title).FontSize(14).FontWeight(500).TextColor(tk.Text).SingleLine()
				}
				if entry.qr.Status != luaexec.QRConfirmed {
					ui.Text(c, qrSubtitleWithCountdown(entry, a.now)).FontSize(13).
						LineHeight(1.5).TextColor(tk.TextSecondary)
				}
			})

			foot := ui.Row(c).Padding(12, 0, 0, 0).Gap(8).AlignItems(ui.Center).
				Justify(ui.SpaceBetween).InsetShadow(0, 1, 0, 0, tk.BorderSecondary)
			foot.Children(func() {
				stopBtn := action.Button(c, "终止运行", action.ButtonProps{Size: theme.Small})
				stopBtn.TextColor(tk.Error).Border(1, tk.ErrorBorder)
				if stopBtn.Clicked() {
					a.qr.open = false
					a.stopTask(entry.taskID)
				}
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					if b := action.Button(c, "打开任务详情", action.ButtonProps{Size: theme.Small, Variant: action.Text}); b.Clicked() {
						a.qr.open = false
						a.openDetail(entry.taskID)
					}
					if b := action.Button(c, "先放后台", action.ButtonProps{Size: theme.Small}); b.Clicked() {
						a.qr.open = false
					}
				})
			})
		})
	})
}
