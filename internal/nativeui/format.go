package nativeui

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"pulse/internal/luaexec"
	"pulse/internal/service"
)

type tone int

const (
	toneMuted tone = iota
	toneRun
	toneOK
	toneErr
	toneWarn
	toneBrand
)

func toneColor(tk *theme.Tokens, t tone) ui.Color {
	switch t {
	case toneRun:
		return tk.Primary
	case toneOK:
		return tk.Success
	case toneErr:
		return tk.Error
	case toneWarn:
		return tk.Warning
	case toneBrand:
		return tk.Orange
	}
	return tk.TextQuaternary
}

func toneFill(tk *theme.Tokens, t tone) (bg, fg ui.Color) {
	switch t {
	case toneRun:
		return tk.PrimaryFillTertiary, tk.Primary
	case toneOK:
		return tk.SuccessFillTertiary, tk.Success
	case toneErr:
		return tk.ErrorFillTertiary, tk.Error
	case toneWarn:
		return tk.WarningFillTertiary, tk.Warning
	case toneBrand:
		return tk.OrangeFillTertiary, tk.Orange
	}
	return tk.FillTertiary, tk.TextSecondary
}

func statusName(s service.Status) string {
	switch s {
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

func runStatus(s service.Status, text string) (tone, string) {
	t := toneMuted
	switch s {
	case service.StatusRunning:
		t = toneRun
	case service.StatusOK:
		t = toneOK
	case service.StatusFailed:
		t = toneErr
	case service.StatusCanceled:
		t = toneMuted
	}
	if text == "" {
		text = statusName(s)
	}
	return t, text
}

// qrRunTone 返回等扫码阶段的提示等级：待扫码与已扫码用警告色，过期用错误色；
// 等待输入用警告色；已确认或没有等待项时返回 false，仍按运行状态本身着色。
func qrRunTone(r service.RunRow) (tone, bool) {
	if !r.Active {
		return toneMuted, false
	}
	if r.Input != nil {
		return toneWarn, true
	}
	if r.QR == nil {
		return toneMuted, false
	}
	switch r.QR.Status {
	case luaexec.QRPending, luaexec.QRScanned:
		return toneWarn, true
	case luaexec.QRExpired:
		return toneErr, true
	}
	return toneMuted, false
}

// runRowStatus 是运行行的状态色调与文案：等扫码的运行仍是活动运行，文案来自服务端，
// 只有提示等级按二维码阶段抬高。
func runRowStatus(r service.RunRow) (tone, string) {
	t, label := runStatus(r.Status, r.StatusText)
	if qt, ok := qrRunTone(r); ok {
		return qt, label
	}
	return t, label
}

func taskStatus(t service.TaskRow) (tone, string) {
	switch {
	case t.Running:
		return toneRun, "运行中"
	case t.Status == service.StatusFailed:
		return toneErr, t.StatusText
	case t.Status == service.StatusCanceled:
		return toneMuted, t.StatusText
	case !t.Enabled:
		return toneMuted, "已停用"
	case t.Status == service.StatusOK:
		return toneOK, t.StatusText
	}
	return toneMuted, t.StatusText
}

func toggleLabel(enabled bool) string {
	if enabled {
		return "停用任务"
	}
	return "启用任务"
}

func statusDot(c *ui.Context, tk *theme.Tokens, t tone) ui.Element {
	color := toneColor(tk, t)
	dot := ui.Box(c).Size(7, 7).Radius(4).Shrink(0).Background(color)
	if t == toneRun {
		dot.Shadow(0, 0, 0, 3, color.Alpha(0.28))
	}
	return dot
}

func statusChip(c *ui.Context, tk *theme.Tokens, t tone, label string) ui.Element {
	bg, fg := toneFill(tk, t)
	chip := ui.Row(c).Height(22).PaddingX(8).Gap(6).Radius(tk.BorderRadiusSM).
		AlignItems(ui.Center).Shrink(0).Background(bg)
	chip.Children(func() {
		statusDot(c, tk, t)
		ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(fg).SingleLine()
	})
	return chip
}

func miniTag(c *ui.Context, tk *theme.Tokens, text string, t tone) ui.Element {
	bg, fg := toneFill(tk, t)
	tag := ui.Row(c).Height(20).PaddingX(6).Radius(tk.BorderRadiusSM).
		AlignItems(ui.Center).Shrink(0).Background(bg)
	tag.Children(func() {
		ui.Text(c, text).FontSize(11).FontWeight(500).TextColor(fg).SingleLine()
	})
	return tag
}

func signed(v float64) string {
	return fmt.Sprintf("%+.2f", v)
}

func fmtCountdown(sec int) string {
	if sec <= 0 {
		return "即将触发"
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	switch {
	case h > 0:
		return fmt.Sprintf("%dh %dm 后", h, m)
	case m > 0:
		return fmt.Sprintf("%d分 %d秒后", m, s)
	}
	return fmt.Sprintf("%d 秒后", s)
}

func countdownText(t service.TaskRow, now time.Time) string {
	if !t.Enabled {
		return "调度已暂停"
	}
	if t.NextAtMs <= 0 {
		return "—"
	}
	return fmtCountdown(remainingSec(t.NextAtMs, now))
}

func remainingSec(nextAtMs int64, now time.Time) int {
	if nextAtMs <= 0 {
		return 0
	}
	ms := nextAtMs - now.UnixMilli()
	if ms <= 0 {
		return 0
	}
	return int((ms + 500) / 1000)
}

type precisionGrade int

const (
	gradeMicro precisionGrade = iota
	gradeGood
	gradeWarn
)

func gradeOf(v float64) precisionGrade {
	abs := v
	if abs < 0 {
		abs = -abs
	}
	switch {
	case abs <= 1:
		return gradeMicro
	case abs <= 5:
		return gradeGood
	}
	return gradeWarn
}

func precisionTag(c *ui.Context, v *float64) ui.Element {
	if v == nil {
		return display.Text(c, "—", display.TextProps{Type: display.TextSecondary, FontSize: 12})
	}
	color := display.TagInfo
	switch gradeOf(*v) {
	case gradeMicro:
		color = display.TagSuccess
	case gradeWarn:
		color = display.TagWarning
	}
	return display.Tag(c, "Δ "+signed(*v)+" ms", display.TagProps{
		Variant: display.TagFilled,
		Color:   color,
		Size:    theme.Small,
	})
}
