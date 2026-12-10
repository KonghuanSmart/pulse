// Package clockpage 画「高精授时」页：时钟 Hero、三张 KPI、采样波形、
// 授时服务器集群与触发偏差明细。它不依赖 internal/nativeui，页面需要的
// 能力都由 Deps 从应用侧注入。
package clockpage

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"pulse/internal/service"
)

const (
	refreshInterval = time.Second
	feedLimit       = 50
	deckGap         = float32(16)
	wideDeckWidth   = float32(1230)
	heroRadius      = float32(16)
	deckDeferFrames = 2
	defaultSample   = 2
)

var beijing = time.FixedZone("UTC+8", 8*60*60)

var (
	heroTop    = ui.Hex("#090e17")
	heroBottom = ui.Hex("#172133")
	heroSky    = ui.Hex("#38bdf8")
	heroOk     = ui.Hex("#4ade80")
	heroMuted  = ui.Hex("#94a3b8")
	heroInk    = ui.RGB(255, 255, 255)
)

// Deps 是授时页从应用侧需要的全部能力，由持有服务工作区与模态框的界面层实现。
// 页面不直接访问 service.Pulse，取数、校准、提示与打开服务器集群面板都走这里。
type Deps interface {
	// ClockState 返回应用侧每秒刷新的授时页快照，不读服务与磁盘。
	ClockState() (service.ClockState, error)
	// Calibrate 立即做一轮多源多轮校准，返回校准后的状态。
	Calibrate(ctx context.Context) (service.ClockState, error)
	// Runs 返回最新 limit 条运行记录，taskID 为空时取全部任务。
	// 它在页面起的后台协程里调用，不占 UI 线程。
	Runs(taskID string, limit int) ([]service.RunRow, error)
	// TaskName 返回任务的显示名，任务已不在表里时返回空串。
	TaskName(id string) string
	// Now 返回当前本机时间，页内叠加授时偏移换算标准北京时间。
	Now() time.Time
	// ToastError 弹一条错误提示。
	ToastError(title string, err error)
	// EditServers 打开授时服务器集群编辑面板。
	EditServers()
}

type Page struct {
	deps Deps
	ctx  *ui.Context

	state    service.ClockState
	runs     []service.RunRow
	loaded   bool
	loadedAt time.Time
	busy     bool
	selected int
	hover    int

	runsAt   time.Time
	runsGen  int
	runsBusy bool
}

func New(deps Deps) *Page {
	return &Page{deps: deps, selected: defaultSample, hover: -1}
}

func (p *Page) View(c *ui.Context) {
	p.ctx = c
	p.advance()
	tk := theme.TokensOf(c)
	p.header(c, tk)
	layout.ScrollArea(c, layout.ScrollAreaProps{Fade: true}, func() {
		ui.Column(c).Padding(20, 28, 40, 28).Gap(20).Children(func() {
			p.deck(c, tk)
			p.waveCard(c, tk)
			p.serversCard(c, tk)
			p.feedCard(c, tk)
		})
	}).Grow(1).Basis(0).MinHeight(0)
}

func (p *Page) advance() {
	now := p.deps.Now()
	if !p.loaded || now.Sub(p.loadedAt) >= refreshInterval {
		p.loaded, p.loadedAt = true, now
		if state, err := p.deps.ClockState(); err != nil {
			p.deps.ToastError("加载授时状态失败", err)
		} else {
			p.state = state
		}
	}
	p.refreshRuns(false)
}

// refreshRuns 在后台协程里取明细，落地时丢弃过期结果：每次发起取数都把
// runsGen 加一，结果回到 UI 线程时只有它的代次仍是最新的才写入 p.runs，
// 被更新请求盖掉的旧结果直接丢掉，既不改状态也不弹提示。
func (p *Page) refreshRuns(force bool) {
	if p.runsBusy {
		return
	}
	now := p.deps.Now()
	if !force && !p.runsAt.IsZero() && now.Sub(p.runsAt) < refreshInterval {
		return
	}
	p.runsAt = now
	p.runsGen++
	gen := p.runsGen
	p.runsBusy = true
	go func() {
		runs, err := p.deps.Runs("", feedLimit)
		mygo.RunOnMain(func() {
			p.runsBusy = false
			if gen != p.runsGen {
				return
			}
			if err != nil {
				p.deps.ToastError("加载触发偏差明细失败", err)
				return
			}
			p.runs = runs
			p.invalidate()
		})
	}()
}

func (p *Page) calibrate() {
	p.busy = true
	p.invalidate()
	go func() {
		state, err := p.deps.Calibrate(context.Background())
		mygo.RunOnMain(func() {
			p.busy = false
			if err != nil {
				p.deps.ToastError("立即校准失败", err)
			} else {
				p.state = state
				p.loaded, p.loadedAt = true, p.deps.Now()
				p.refreshRuns(true)
			}
			p.invalidate()
		})
	}()
}

func (p *Page) invalidate() {
	if p.ctx != nil {
		p.ctx.Invalidate()
	}
}

func (p *Page) busyCalibration() bool {
	return p.busy || p.state.Busy
}

func (p *Page) header(c *ui.Context, tk *theme.Tokens) {
	busy := p.busyCalibration()
	head := ui.Row(c).Height(64).Shrink(0).PaddingX(28).AlignItems(ui.Center).
		Justify(ui.SpaceBetween).Background(tk.BgContainer).
		InsetShadow(0, -1, 0, 0, tk.BorderSecondary)
	head.Children(func() {
		ui.Text(c, "高精授时与时钟对齐").FontSize(18).FontWeight(600).TextColor(tk.Text).SingleLine()
		ui.Row(c).Gap(10).AlignItems(ui.Center).Shrink(0).Children(func() {
			label := "立即多轮校准"
			if busy {
				label = "正在进行多轮多源校准…"
			}
			btn := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{Variant: action.Primary})
			btn.Label(label).Disabled(busy)
			btn.Children(func() {
				ui.Icon(c, lucide.RefreshCcw()).FontSize(14).Shrink(0)
				ui.Text(c, label).SingleLine()
			})
			if btn.Clicked() {
				p.calibrate()
			}
		})
	})
}

func (p *Page) deck(c *ui.Context, tk *theme.Tokens) {
	deck := ui.Box(c)
	wide := ui.Local(deck, "wide", func() bool { return false })
	deferred := ui.Local(deck, "defer", func() int { return 0 })
	if w := deck.Bounds().W; w == 0 {
		if *deferred < deckDeferFrames {
			*deferred += 1
			c.Invalidate()
			return
		}
	} else if *wide != (w >= wideDeckWidth) {
		*wide = w >= wideDeckWidth
		c.Invalidate()
	}
	if *wide {
		row := deck.Row().AlignItems(ui.Stretch).Gap(deckGap)
		row.Children(func() {
			p.hero(c, tk).Grow(16).Basis(0)
			p.kpiBase(c, tk).Grow(10).Basis(0)
			p.kpiSkew(c, tk).Grow(10).Basis(0)
			p.kpiOffset(c, tk).Grow(10).Basis(0)
		})
		return
	}
	column := deck.Column().AlignItems(ui.Stretch).Gap(deckGap)
	column.Children(func() {
		p.hero(c, tk)
		row := ui.Row(c).Gap(deckGap).AlignItems(ui.Stretch)
		row.Children(func() {
			p.kpiBase(c, tk).Grow(1).Basis(0)
			p.kpiSkew(c, tk).Grow(1).Basis(0)
			p.kpiOffset(c, tk).Grow(1).Basis(0)
		})
	})
}

func (p *Page) hero(c *ui.Context, tk *theme.Tokens) ui.Element {
	card := ui.Box(c).Clip().Radius(heroRadius).Padding(22, 24)
	card.Gradient(heroTop, heroBottom, 135)
	card.Children(func() {
		lead := ui.Row(c).Gap(12).AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap()
		lead.Children(func() {
			tag := ui.Row(c).Height(22).PaddingX(9).Radius(999).Gap(6).AlignItems(ui.Center).
				Shrink(0).Background(heroSky.Alpha(0.12))
			tag.Children(func() {
				ui.Box(c).Size(7, 7).Radius(4).Shrink(0).Background(heroOk)
				ui.Text(c, "NTP 校准标准北京时间").FontSize(12).FontWeight(500).TextColor(heroSky).SingleLine()
			})
			ui.Text(c, p.accuracy()).FontSize(12).TextColor(heroMuted).SingleLine()
		})
		clock, millis := p.clockText()
		digits := ui.Row(c).Gap(6).AlignItems(ui.Baseline).Margin(12, 0, 6, 0)
		digits.Children(func() {
			ui.Text(c, clock).Font("monospace").FontFeatures("tnum").FontSize(32).
				FontWeight(600).TextColor(heroInk).SingleLine()
			ui.Text(c, millis).Font("monospace").FontFeatures("tnum").FontSize(20).
				TextColor(heroSky).SingleLine()
		})
		drift := ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap()
		drift.Children(func() {
			ui.Text(c, "本机时钟状态：").FontSize(13).TextColor(heroMuted).SingleLine()
			pill := ui.Row(c).Height(20).PaddingX(7).Radius(tk.BorderRadiusXS).AlignItems(ui.Center).
				Shrink(0).Background(heroOk.Alpha(0.15))
			pill.Children(func() {
				ui.Text(c, offsetPill(p.state.OffsetMs)).Font("monospace").FontFeatures("tnum").
					FontSize(13).FontWeight(600).TextColor(heroOk).SingleLine()
			})
			ui.Box(c).Grow(1)
			ui.Text(c, p.driftRate()).FontSize(12).TextColor(heroMuted).SingleLine()
		})
	})
	return card
}

func (p *Page) accuracy() string {
	if p.state.P95Ms == nil {
		return "误差范围 —"
	}
	return fmt.Sprintf("误差范围 ±%.2fms", *p.state.P95Ms)
}

func (p *Page) driftRate() string {
	if p.state.DriftPPM == nil {
		return "漂移率 —"
	}
	return "漂移率 " + signed(*p.state.DriftPPM) + " ppm"
}

func (p *Page) clockText() (string, string) {
	offset := time.Duration(p.state.OffsetMs * float64(time.Millisecond))
	at := p.deps.Now().Add(offset).In(beijing)
	return at.Format("15:04:05"), fmt.Sprintf(".%03d", at.Nanosecond()/int(time.Millisecond))
}

func (p *Page) kpiBase(c *ui.Context, tk *theme.Tokens) ui.Element {
	var base *service.ServerRow
	for i := range p.state.Servers {
		if p.state.Servers[i].State == service.ServerBase {
			base = &p.state.Servers[i]
			break
		}
	}
	value, sub := "—", "还没有配置 NTP 服务器"
	if base != nil {
		value = base.Addr
		sub = fmt.Sprintf("Stratum %d · RTT %.1f ms · 抖动 %.2f ms", base.Stratum, base.RTTMs, base.JitterMs)
	} else if len(p.state.Servers) > 0 {
		sub = "本轮没有可用基准源"
	}
	card := p.kpiCard(c, tk, "当前最优基准源")
	card.Children(func() {
		addr := ui.Text(c, value).Font("monospace").FontFeatures("tnum").FontSize(18).
			FontWeight(600).TextColor(tk.Text).SingleLine().Shrink(1)
		if base != nil {
			overlay.Tooltip(c, addr, base.Addr, overlay.TooltipProps{})
		}
		ui.Text(c, sub).FontSize(12).TextColor(tk.TextDescription).SingleLine()
	})
	return card
}

func (p *Page) kpiSkew(c *ui.Context, tk *theme.Tokens) ui.Element {
	card := p.kpiCard(c, tk, "触发偏差 P95 实测")
	card.Children(func() {
		ui.Text(c, msOrDash(p.state.P95Ms)).Font("monospace").FontFeatures("tnum").FontSize(22).
			FontWeight(600).TextColor(tk.Success).SingleLine()
		ui.Text(c, fmt.Sprintf("P50 %s · P99 %s", msOrDash(p.state.P50Ms), msOrDash(p.state.P99Ms))).
			FontSize(12).TextColor(tk.TextDescription).SingleLine()
	})
	return card
}

func (p *Page) kpiOffset(c *ui.Context, tk *theme.Tokens) ui.Element {
	card := p.kpiCard(c, tk, "本机时钟偏差")
	card.Children(func() {
		ui.Text(c, signed(p.state.OffsetMs)+" ms").Font("monospace").FontFeatures("tnum").
			FontSize(22).FontWeight(600).TextColor(tk.Text).SingleLine()
		ui.Text(c, offsetNote(p.state.OffsetMs)).FontSize(12).TextColor(tk.TextDescription).SingleLine()
		ui.Text(c, "上次校准: "+p.state.LastCalibration+" · 自动间隔 "+p.state.Interval).
			FontSize(11).TextColor(tk.TextDescription).SingleLine()
	})
	return card
}

func (p *Page) kpiCard(c *ui.Context, tk *theme.Tokens, label string) ui.Element {
	card := sectionCard(c, tk)
	card.Padding(16, 20).Gap(8)
	card.Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(tk.TextDescription).SingleLine()
	})
	return card
}

func sectionCard(c *ui.Context, tk *theme.Tokens) ui.Element {
	card := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined})
	card.Radius(tk.BorderRadiusLG).Clip()
	return card
}

// cardHead builds the head of a section card and returns the row holding its
// trailing controls, so a caller can fill it after building what the trailing
// content reads.
func cardHead(c *ui.Context, tk *theme.Tokens, icon *ui.SVG, title string, trailing func()) ui.Element {
	var tail ui.Element
	head := ui.Row(c).Padding(14, 20).Gap(16).AlignItems(ui.Center).
		Justify(ui.SpaceBetween).Wrap().
		InsetShadow(0, -1, 0, 0, tk.BorderSecondary)
	head.Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Icon(c, icon).FontSize(16).Shrink(0).TextColor(tk.Text)
			ui.Text(c, title).FontSize(15).FontWeight(600).TextColor(tk.Text).SingleLine()
		})
		tail = ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(trailing)
	})
	return tail
}
