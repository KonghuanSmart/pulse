package clockpage

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

type tone int

const (
	toneMuted tone = iota
	toneBrand
	toneOK
	toneErr
)

func toneFill(tk *theme.Tokens, t tone) (bg, fg ui.Color) {
	switch t {
	case toneBrand:
		return tk.OrangeFillTertiary, tk.Orange
	case toneOK:
		return tk.SuccessFillTertiary, tk.Success
	case toneErr:
		return tk.ErrorFillTertiary, tk.Error
	}
	return tk.FillTertiary, tk.TextDescription
}

func statusDot(c *ui.Context, color ui.Color) ui.Element {
	return ui.Box(c).Size(7, 7).Radius(4).Shrink(0).Background(color)
}

func statusChip(c *ui.Context, tk *theme.Tokens, t tone, label string) ui.Element {
	bg, fg := toneFill(tk, t)
	chip := ui.Row(c).Height(22).PaddingX(8).Gap(6).Radius(tk.BorderRadiusSM).
		AlignItems(ui.Center).Shrink(0).Background(bg)
	chip.Children(func() {
		statusDot(c, fg)
		ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(fg).SingleLine()
	})
	return chip
}

func modeTag(c *ui.Context, tk *theme.Tokens, mode string) ui.Element {
	tag := ui.Row(c).Height(18).PaddingX(6).Radius(tk.BorderRadiusXS).AlignItems(ui.Center).
		Shrink(0).Background(tk.FillTertiary).Border(1, tk.BorderSecondary)
	tag.Children(func() {
		ui.Text(c, mode).Font("monospace").FontSize(11).TextColor(tk.TextDescription).SingleLine()
	})
	return tag
}

func gradeFill(tk *theme.Tokens, g grade) (bg, fg ui.Color) {
	switch g {
	case gradeMicro:
		return tk.SuccessFillTertiary, tk.Success
	case gradeGood:
		return tk.InfoFillTertiary, tk.Info
	}
	return tk.WarningFillTertiary, tk.Warning
}

func gradePill(c *ui.Context, tk *theme.Tokens, g grade) ui.Element {
	bg, fg := gradeFill(tk, g)
	pill := ui.Row(c).Height(20).PaddingX(8).Radius(tk.BorderRadiusXS).AlignItems(ui.Center).
		Shrink(0).Background(bg).Border(1, fg.Alpha(0.24))
	pill.Children(func() {
		ui.Text(c, gradeLabel(g)).Font("monospace").FontSize(12).FontWeight(600).
			TextColor(fg).SingleLine()
	})
	return pill
}
