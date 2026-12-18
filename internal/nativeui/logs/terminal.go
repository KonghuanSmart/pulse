package logs

import (
	"math"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"pulse/internal/luaexec"
	"pulse/locales"
)

var terminalDarkTheme = func() *ui.Theme {
	tk := theme.Default().Tokens(true)
	th := *theme.Default().Theme(true)
	th.ScrollbarStyle = ui.ScrollbarStyle{
		TrackWidth: 12,
		ThumbWidth: 6,
		MinLength:  36,
		Thumb:      tk.Text.Alpha(0.22),
		Hover:      tk.Text.Alpha(0.38),
		Active:     tk.Text.Alpha(0.54),
	}
	return &th
}()

func (p *Page) terminal(c *ui.Context) {
	station := ui.Themed(c, terminalDarkTheme).Grow(1).Basis(0).MinWidth(0).Radius(12).Clip().
		Background(theme.Default().Tokens(true).BgLayout).AlignItems(ui.Stretch)
	station.Children(func() {
		tk := theme.TokensOf(c)
		p.chrome(c, tk)
		p.telemetry(c, tk)
		p.console(c, tk)
	})
}

func (p *Page) chrome(c *ui.Context, tk *theme.Tokens) {
	chrome := ui.Row(c).Padding(10, 16).Gap(12).Shrink(0).AlignItems(ui.Center).
		Justify(ui.SpaceBetween).Background(tk.BgContainerSecondary).
		InsetShadow(0, -1, 0, 0, tk.BorderSecondary)
	chrome.Children(func() {
		title := ui.Row(c).Gap(10).AlignItems(ui.Center).Grow(1).Basis(0).MinWidth(0)
		title.Children(func() {
			ui.Row(c).Gap(6).Shrink(0).Children(func() {
				ui.Box(c).Size(10, 10).Radius(5).Background(ui.RGB(239, 68, 68))
				ui.Box(c).Size(10, 10).Radius(5).Background(ui.RGB(245, 158, 11))
				ui.Box(c).Size(10, 10).Radius(5).Background(ui.RGB(16, 185, 129))
			})
			runTitle := "—"
			if run := p.selectedRun(); run != nil {
				runTitle = runTaskLabel(run) + " · " + run.ID
			}
			ui.Box(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				ui.Text(c, runTitle).Font("monospace").FontSize(13).FontWeight(600).
					TextColor(tk.Text).SingleLine()
			})
		})
		ui.Row(c).Gap(12).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Box(c).Width(180).Children(func() {
				field.SearchBar(c, &p.query, field.SearchBarProps{
					Placeholder: "在日志中查找关键字...",
					Size:        theme.Small,
					Variant:     field.InputFilled,
				})
			})
			ui.Row(c).FontSize(12).TextColor(tk.TextSecondary).Shrink(0).Children(func() {
				onlyErr := p.onlyErr
				choice.Checkbox(c, &onlyErr, "仅看 stderr", choice.CheckboxProps{Size: 14})
				p.onlyErr = onlyErr
			})
			ui.Row(c).FontSize(12).TextColor(tk.TextSecondary).Shrink(0).Children(func() {
				follow := p.follow
				choice.Checkbox(c, &follow, "自动滚底", choice.CheckboxProps{Size: 14})
				if follow != p.follow {
					p.follow = follow
					p.held = false
				}
			})
		})
	})
}

func (p *Page) telemetry(c *ui.Context, tk *theme.Tokens) {
	ribbon := ui.Row(c).Padding(8, 16).Gap(16).Shrink(0).Wrap().
		AlignItems(ui.Center).Background(tk.BgContainer).
		InsetShadow(0, -1, 0, 0, tk.BorderSecondary)
	ribbon.Children(func() {
		if run := p.selectedRun(); run != nil {
			if run.Phase == luaexec.PhaseSetup {
				chip(c, tk, locales.RunPhaseLabel()+":", locales.RunPhaseSetup(), tk.Primary, false)
			}
			chip(c, tk, "运行模式:", run.Mode, tk.Text, true)
			chip(c, tk, "开始时刻:", run.Time, tk.Text, true)
			chip(c, tk, "耗时:", run.Duration, tk.Text, true)
			chip(c, tk, "退出码:", run.Code, tk.Text, true)
			skew := "手动触发"
			if run.SkewMs != nil {
				skew = signed(*run.SkewMs) + " ms"
			}
			chip(c, tk, "面板偏差:", skew, tk.Primary, true)
			taskSkew := "—"
			if run.TaskSkewMs != nil {
				taskSkew = signed(*run.TaskSkewMs) + " ms"
			}
			chip(c, tk, "任务自报:", taskSkew, tk.Success, true)
		}
		if p.output != nil && p.output.Dropped > 0 {
			value := "最近 " + number(p.output.Limit) + " 行，已省略 " +
				number(p.output.Dropped) + " 行"
			chip(c, tk, "日志窗口:", value, tk.Text, true)
		}
	})
}

func chip(c *ui.Context, tk *theme.Tokens, label, value string, color ui.Color, mono bool) {
	row := ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0)
	row.Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(tk.TextTertiary).SingleLine()
		text := ui.Text(c, value).FontSize(12).FontWeight(500).TextColor(color).SingleLine()
		if mono {
			text.Font("monospace").FontFeatures("tnum")
		}
	})
}

func (p *Page) console(c *ui.Context, tk *theme.Tokens) {
	if p.follow {
		switch {
		case p.scroll.MaxY <= 0:
			p.held = false
		case p.scroll.Y < p.scroll.MaxY-bottomSlack:
			p.held = true
		default:
			p.held = false
		}
	}
	p.rebuildView()
	p.loadEarlier()
	p.rebuildView()

	if len(p.view) == 0 {
		box := ui.Box(c).Grow(1).Basis(0).MinHeight(0).Center()
		box.Children(func() {
			ui.Text(c, p.emptyMessage()).FontSize(13).TextColor(tk.TextTertiary)
		})
		return
	}

	offs := p.offsets()
	p.applyAnchor(offs)
	following := p.follow && !p.held
	if following && p.viewH > 0 && p.scroll.Y < max(0, offs[len(p.view)]-p.viewH)-0.5 {
		p.scroll.Y = math.MaxFloat32
	}
	start, end := p.window(offs, following)

	type rowRef struct {
		element ui.Element
		index   int
		no      int
	}
	rows := make([]rowRef, 0, end-start+2)
	bottom := offs[len(p.view)] - offs[end]

	area := ui.Scroll(c).TrackScroll(&p.scroll).ScrollbarInsets(6, 2, 6, 0).Grow(1).Basis(0).MinHeight(0)
	area.Children(func() {
		content := ui.Column(c).Gap(0).AlignItems(ui.Stretch)
		content.Children(func() {
			if top := offs[start]; top > 0 {
				ui.Box(c).Height(top).Shrink(0)
			}
			for i := start; i < end; i++ {
				line := p.view[i]
				rows = append(rows, rowRef{element: p.logRow(c, tk, line), index: i, no: line.no})
			}
			if bottom > 0 {
				ui.Box(c).Height(bottom).Shrink(0)
			}
		})
	})

	measured := false
	for _, row := range rows {
		h := row.element.Bounds().H
		if h <= 0.1 || absDiff(p.rowHeights[row.index], h) <= 0.01 {
			continue
		}
		p.rowHeights[row.index] = h
		p.measured[row.no] = h
		measured = true
	}
	if measured && !following {
		next := p.offsets()
		if shift := next[start] - offs[start]; shift != 0 {
			p.scroll.Y = max(0, p.scroll.Y+shift)
		}
	}
	if b := area.Bounds(); b.H > 0 {
		p.viewH = b.H
		if p.viewW > 0 && absDiff(p.viewW, b.W) > 0.5 {
			p.measured = map[int]float32{}
			p.viewBuilt = false
		}
		if b.W > 0 {
			p.viewW = b.W
		}
	}
}

func (p *Page) logRow(c *ui.Context, tk *theme.Tokens, line logLine) ui.Element {
	row := ui.Row(c.Key(line.no)).Label(number(line.no)).Padding(0, 16).Gap(12).
		MinHeight(rowEstimate).AlignItems(ui.Start).AlignSelf(ui.Stretch)
	if line.stream == "err" {
		row.Background(tk.ErrorFillTertiary)
	} else if row.Hovered() {
		row.Background(tk.FillTertiary)
	}
	row.Children(func() {
		num := ui.Box(c).Width(40).Shrink(0).AlignItems(ui.End)
		num.Children(func() {
			ui.Text(c, number(line.no)).Font("monospace").FontSize(12.5).
				TextColor(tk.TextQuaternary).SingleLine()
		})
		ts := ui.Box(c).Width(140).Shrink(0)
		ts.Children(func() {
			ui.Text(c, line.ts).Font("monospace").FontSize(12.5).
				TextColor(tk.TextTertiary).SingleLine()
		})
		stream := ui.Box(c).Width(36).Shrink(0)
		stream.Children(func() {
			text := ui.Text(c, line.stream).Font("monospace").FontSize(12.5).
				TextColor(tk.TextTertiary).SingleLine()
			if line.stream == "err" {
				text.TextColor(tk.Error).FontWeight(600)
			}
		})
		body := ui.Text(c, line.text).Font("monospace").FontSize(12.5).
			TextColor(tk.Text).Grow(1).Basis(0).MinWidth(0).LineHeight(rowLineBox)
		if line.stream == "err" {
			body.TextColor(tk.ErrorText)
		}
	})
	return row
}

func (p *Page) rowHeight(i int) float32 {
	if h := p.rowHeights[i]; h > 0 {
		return h
	}
	return rowEstimate
}

func (p *Page) offsets() []float32 {
	offs := make([]float32, len(p.view)+1)
	for i := range p.view {
		offs[i+1] = offs[i] + p.rowHeight(i)
	}
	return offs
}

// window 返回本帧要渲染的行区间。控制台高度要等首次布局后才知道，
// 未知时从顶部渲染一小段，而不是拿估计高度定位，避免首帧顶部空一屏。
func (p *Page) window(offs []float32, following bool) (start, end int) {
	total := len(p.view)
	view := p.viewH
	if view <= 0 {
		return 0, min(total, renderBuffer+1)
	}
	if following {
		end = total
		start = total
		for acc := float32(0); start > 0 && acc < view; {
			start--
			acc += p.rowHeight(start)
		}
		if start > renderBuffer {
			start -= renderBuffer
		} else {
			start = 0
		}
		return start, end
	}
	scroll := min(max(p.scroll.Y, 0), max(0, offs[total]-view))
	start = max(0, indexAt(offs, scroll)-renderBuffer)
	end = min(total, indexAt(offs, scroll+view)+1+renderBuffer)
	return start, end
}

func indexAt(offs []float32, y float32) int {
	n := len(offs) - 1
	if n <= 0 {
		return 0
	}
	lo, hi := 0, n-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if offs[mid] <= y {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}

// loadEarlier 在滚到顶且还有被省略的行时扩大窗口，并记住顶行以便重新定位。
func (p *Page) loadEarlier() {
	if p.output == nil || p.runID == "" || p.earlierDone || p.windowLimit >= windowMax {
		return
	}
	if p.loadBusy || p.pollBusy {
		return
	}
	if p.output.Dropped <= 0 || p.scroll.Y > 0.5 || (p.follow && !p.held) {
		return
	}
	anchor := 0
	if len(p.view) > 0 {
		anchor = p.view[indexAt(p.offsets(), p.scroll.Y)].no
	}
	next := min(windowMax, max(p.windowLimit*2, windowBase*2))
	filterTaskID, runTaskID, runID := p.taskID, p.selectedRunTaskID(), p.runID
	p.windowLimit = next
	p.loadBusy = true
	go func() {
		data, err := p.dep.OutputWindow(runTaskID, runID, next)
		mygo.RunOnMain(func() {
			p.loadBusy = false
			if p.staleOutput(filterTaskID, runID, next) {
				p.dep.Invalidate()
				return
			}
			if err != nil {
				p.earlierDone = true
				p.fail("加载更早的日志失败", err)
				p.dep.Invalidate()
				return
			}
			grew := len(data.Lines) > len(p.lines)
			p.adopt(data, true)
			p.earlierDone = !grew
			p.anchorNo = anchor
			p.dep.Invalidate()
		})
	}()
}

func (p *Page) applyAnchor(offs []float32) {
	if p.anchorNo <= 0 {
		return
	}
	no := p.anchorNo
	p.anchorNo = 0
	for i := range p.view {
		if p.view[i].no == no {
			p.scroll.Y = offs[i]
			return
		}
	}
}

func absDiff(a, b float32) float32 {
	if a > b {
		return a - b
	}
	return b - a
}

func feedbackModal(c *ui.Context, open *bool, title, message string, tk *theme.Tokens, confirm func()) {
	feedback.Modal(c, open, feedback.ModalProps{
		Title:    title,
		Width:    460,
		NoFooter: true,
	}, func() {
		ui.Column(c).Gap(16).Children(func() {
			ui.Text(c, message).FontSize(14).TextColor(tk.Text).LineHeight(1.55)
			ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
				if action.Button(c, "取消操作", action.ButtonProps{Size: theme.Small}).Clicked() {
					*open = false
				}
				ok := action.Button(c, "清空输出", action.ButtonProps{Size: theme.Small})
				ok.Background(tk.Error).Border(1, tk.Error).TextColor(tk.PrimaryForeground)
				if ok.Clicked() {
					confirm()
				}
			})
		})
	})
}
