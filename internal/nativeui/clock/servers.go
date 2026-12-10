package clockpage

import (
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"pulse/internal/service"
)

func (p *Page) serversCard(c *ui.Context, tk *theme.Tokens) {
	card := sectionCard(c, tk)
	card.Children(func() {
		cardHead(c, tk, lucide.Globe(), "授时服务器集群状态", func() {
			btn := action.Button(c, "编辑服务器集群", action.ButtonProps{Size: theme.Small})
			if btn.Clicked() {
				p.deps.EditServers()
			}
		})
		body := ui.Box(c).Padding(16, 20, 20, 20)
		body.Children(func() {
			if len(p.state.Servers) == 0 {
				ui.Row(c).Padding(24, 0).Center().Children(func() {
					ui.Text(c, "还没有配置 NTP 服务器").FontSize(13).TextColor(tk.TextDescription)
				})
				return
			}
			grid := layout.Grid(c, layout.GridProps{MaxItemWidth: 280, MaxColumns: 4, Gap: 14})
			grid.Children(func() {
				for _, server := range p.state.Servers {
					p.serverCard(c, tk, server)
				}
			})
		})
	})
}

func (p *Page) serverCard(c *ui.Context, tk *theme.Tokens, s service.ServerRow) {
	base := s.State == service.ServerBase
	ok := base || s.State == service.ServerOK
	card := ui.Box(c).Radius(tk.BorderRadius).Padding(14, 16).Gap(10).
		Background(tk.BgContainer).Border(1, tk.BorderSecondary)
	if base {
		card.Border(1, tk.Orange).Shadow(0, 0, 0, 1, tk.Orange.Alpha(0.35))
	}
	card.Children(func() {
		top := ui.Row(c).Gap(8).AlignItems(ui.Center).Justify(ui.SpaceBetween)
		top.Children(func() {
			addr := ui.Text(c, s.Addr).Font("monospace").FontSize(13).FontWeight(600).
				TextColor(tk.Text).SingleLine().Shrink(1)
			overlay.Tooltip(c, addr, s.Addr, overlay.TooltipProps{})
			p.serverBadge(c, tk, s)
		})
		telemetry := ui.Row(c).Padding(8, 10).Radius(tk.BorderRadiusSM).Gap(8).
			Background(tk.FillTertiary)
		telemetry.Children(func() {
			st := "—"
			offset, rtt, jitter := "—", "—", "—"
			if ok {
				st = strconv.Itoa(int(s.Stratum))
				offset = signed(s.OffsetMs) + "ms"
				rtt = strconv.FormatFloat(s.RTTMs, 'f', 1, 64) + "ms"
				jitter = strconv.FormatFloat(s.JitterMs, 'f', 2, 64) + "ms"
			}
			serverCell(c, tk, "Stratum", st)
			serverCell(c, tk, "Offset", offset)
			serverCell(c, tk, "RTT", rtt)
			serverCell(c, tk, "Jitter", jitter)
		})
	})
}

func serverCell(c *ui.Context, tk *theme.Tokens, label, value string) {
	cell := ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(1)
	cell.Children(func() {
		ui.Text(c, label).FontSize(11).TextColor(tk.TextDescription).SingleLine()
		ui.Text(c, value).Font("monospace").FontFeatures("tnum").FontSize(12).
			FontWeight(600).TextColor(tk.Text).SingleLine()
	})
}

func (p *Page) serverBadge(c *ui.Context, tk *theme.Tokens, s service.ServerRow) {
	t, label := toneMuted, "待采样"
	switch s.State {
	case service.ServerBase:
		t, label = toneBrand, "基准源"
	case service.ServerOK:
		t, label = toneOK, "可用"
	case service.ServerErr:
		t, label = toneErr, "不可用"
	}
	chip := statusChip(c, tk, t, label)
	if s.Err != "" {
		overlay.Tooltip(c, chip, s.Err, overlay.TooltipProps{})
	}
}
