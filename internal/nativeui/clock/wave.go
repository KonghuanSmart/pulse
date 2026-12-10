package clockpage

import (
	"fmt"
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

const waveHeight = float32(200)

func (p *Page) waveCard(c *ui.Context, tk *theme.Tokens) {
	card := sectionCard(c, tk)
	card.Children(func() {
		tail := cardHead(c, tk, lucide.Activity(), "多轮连续采样与抗抖动滤波波形", nil)
		body := ui.Column(c).Padding(16, 20, 20, 20)
		body.Children(func() { p.waveChart(c, tk) })
		// 卡头的读数在图表构完之后才填：同一帧里读到的就是本帧的选择。
		tail.Children(func() { p.waveReadout(c, tk) })
	})
}

func (p *Page) waveReadout(c *ui.Context, tk *theme.Tokens) {
	text, danger := p.waveText()
	color := tk.TextDescription
	if danger {
		color = tk.Error
	}
	ui.Text(c, text).Font("monospace").FontFeatures("tnum").FontSize(12).
		TextColor(color).SingleLine()
}

func (p *Page) waveText() (string, bool) {
	switch {
	case p.state.Error != "":
		return p.state.Error, true
	case len(p.state.Samples) == 0:
		return "本轮还没有采样数据", false
	}
	return p.sampleText(p.selection()), false
}

func (p *Page) selection() int {
	n := len(p.state.Samples)
	if n == 0 || p.selected < 0 {
		return 0
	}
	if p.selected >= n {
		return n - 1
	}
	return p.selected
}

func (p *Page) sampleText(i int) string {
	s := p.state.Samples[i]
	return fmt.Sprintf("采样 #%d · 偏移 %s ms · RTT %.1f ms · 经多轮滤波",
		s.Idx, signed(s.OffsetMs), s.RTTMs)
}

func (p *Page) waveChart(c *ui.Context, tk *theme.Tokens) {
	samples := p.state.Samples
	if len(samples) == 0 {
		ui.Row(c).Height(waveHeight).Center().Children(func() {
			ui.Text(c, "本轮还没有采样数据").FontSize(11).TextColor(tk.TextTertiary).SingleLine()
		})
		return
	}

	n := len(samples)
	x := chart.NewLinear(1, float64(n))
	xs := make([]float32, n)
	values := make([]float64, 0, n+1)
	for i, s := range samples {
		xs[i] = x.At(float64(s.Idx))
		values = append(values, s.OffsetMs)
	}
	reference := p.state.OffsetMs
	values = append(values, reference)
	lo, hi := chart.Extent(values...)
	y := chart.NewLinear(lo-0.2, hi+0.2)
	y.Format = func(v float64) string { return fmt.Sprintf("%.2f", v) }
	ys := make([]float32, n)
	for i, s := range samples {
		ys[i] = y.At(s.OffsetMs)
	}
	left := y.Ticks(4)
	bottom := make([]chart.Tick, n)
	for i, s := range samples {
		bottom[i] = chart.Tick{At: xs[i], Value: float64(i), Label: "#" + strconv.Itoa(s.Idx)}
	}
	label := func(_ chart.Side, t chart.Tick) {
		ui.Text(c, t.Label).NoWrap().Font("monospace").FontFeatures("tnum").
			FontSize(11).TextColor(tk.TextTertiary)
	}

	plot := chart.Plot(c, chart.Axes{Left: left, Bottom: bottom, Label: label}, func(area ui.Element) {
		area.Draw(func(pt *ui.Painter, r ui.Rect) {
			for _, t := range left {
				row := chart.Y(r, t.At)
				pt.Line(r.X, row, r.X+r.W, row, 1, tk.BorderSecondary)
			}
			refY := chart.Y(r, y.At(reference))
			pt.Line(r.X, refY, r.X+r.W, refY, 1.5, tk.Orange)
			pt.StrokePath(chart.Line(r, xs, ys, chart.CurveLinear), 2.5, tk.Primary)
		})
		chart.Select(c, area, &p.hover, xs, p.sampleText)
		if area.Clicked() && p.hover >= 0 && p.hover < n && p.hover != p.selected {
			// chart.Select 随指针悬停改写选择、在指针离开时置 -1；本页按旧前端的
			// 口径只在点击时落地选择，离开后保留上一次选中。
			p.selected = p.hover
			c.Invalidate()
		}
		for i := range samples {
			chart.Point(c, xs[i], ys[i], 8, 8).Radius(4).
				Background(tk.BgContainer).Border(2, tk.Primary)
		}
		if i := p.selection(); i >= 0 && i < n {
			chart.Point(c, xs[i], ys[i], 12, 12).Radius(6).Background(tk.Primary)
		}
	})
	plot.Height(waveHeight).Gap(6)
}
