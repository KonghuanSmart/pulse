package settings

import (
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

func (p *Page) header(c *ui.Context, tk *theme.Tokens) {
	head := ui.Row(c).Height(64).Shrink(0).PaddingX(28).AlignItems(ui.Center).
		Justify(ui.SpaceBetween).Background(tk.BgContainer).
		InsetShadow(0, -1, 0, 0, tk.BorderSecondary)
	head.Children(func() {
		ui.Text(c, "系统调度与授时配置").FontSize(18).FontWeight(600).TextColor(tk.Text).SingleLine()
		reset := action.Button(c, "恢复默认配置", action.ButtonProps{Size: theme.Small})
		reset.Disabled(p.saving)
		if reset.Clicked() {
			p.askReset()
		}
	})
}

func (p *Page) discoveryCard(c *ui.Context, tk *theme.Tokens, f faults) {
	card := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined})
	card.Padding(22, 24).Gap(18)
	card.Children(func() {
		sectionHead(c, tk, "任务发现与日志保留")
		p.scanDirField(c, tk, f.scanDir)
		p.retentionField(c, tk, f.days)
	})
}

func (p *Page) clockCard(c *ui.Context, tk *theme.Tokens, f faults) {
	card := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined})
	card.Padding(22, 24).Gap(18)
	card.Children(func() {
		sectionHead(c, tk, "NTP 授时同步策略")
		p.intervalField(c, tk)
		p.serversField(c, tk, f.servers)
	})
}

func (p *Page) scanDirField(c *ui.Context, tk *theme.Tokens, fault string) {
	ui.Column(c).Gap(6).Children(func() {
		fieldLabel(c, tk, "任务扫描源目录", "(绝对路径)")
		in := field.Input(c, &p.scanDir, field.InputProps{Invalid: fault != ""})
		in.Font("monospace")
		fieldDesc(c, tk, "自动扫描该目录下的任务子目录（每个任务目录存放 task.json，入口脚本统一位于数据目录的 scripts/<id>/app.lua）")
		fieldErr(c, tk, fault)
	})
}

func (p *Page) retentionField(c *ui.Context, tk *theme.Tokens, fault string) {
	ui.Column(c).Gap(6).Children(func() {
		fieldLabel(c, tk, "运行日志保留周期", "")
		ui.Row(c).Gap(12).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Box(c).Width(110).Children(func() {
				field.Input(c, &p.days, field.InputProps{Invalid: fault != ""})
			})
			ui.Text(c, "天").FontSize(13).TextColor(tk.TextDescription).SingleLine()
			ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
				for _, days := range p.view.RetentionChoices {
					p.daysChip(c, tk, days)
				}
			})
		})
		fieldDesc(c, tk, "超出期限的历史运行输出文件将由后台引擎自动清理")
		fieldErr(c, tk, fault)
	})
}

func (p *Page) daysChip(c *ui.Context, tk *theme.Tokens, days int) {
	chip := action.Button(c, strconv.Itoa(days)+" 天", action.ButtonProps{Size: theme.Small})
	if current, ok := parseRetentionDays(p.days); ok && current == days {
		chip.Background(tk.PrimaryFillTertiary).Border(1, tk.PrimaryBorder).TextColor(tk.Primary)
	}
	if chip.Clicked() {
		p.days = strconv.Itoa(days)
	}
}

func (p *Page) intervalField(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).Gap(6).Children(func() {
		fieldLabel(c, tk, "自动校准轮询间隔", "")
		choices := p.view.IntervalChoices
		if indexOfInt(choices, p.minutes) < 0 {
			choices = append([]int{p.minutes}, choices...)
		}
		labels := make([]string, len(choices))
		for i, minutes := range choices {
			labels[i] = intervalLabel(minutes)
		}
		selected := indexOfInt(choices, p.minutes)
		chosen := selected
		seg := action.Segmented(c, &chosen, labels, action.SegmentedProps{Size: theme.Small})
		seg.AlignSelf(ui.Start)
		if selected >= 0 && chosen != selected && chosen >= 0 && chosen < len(choices) {
			p.minutes = choices[chosen]
		}
		fieldDesc(c, tk, "推荐 15 分钟，在保持毫秒级精度与降低外网请求间取得平衡")
	})
}

func (p *Page) serversField(c *ui.Context, tk *theme.Tokens, fault string) {
	ui.Column(c).Gap(6).Children(func() {
		fieldLabel(c, tk, "默认 NTP 服务器集群列表", "(每行一个地址)")
		area := field.TextArea(c, &p.servers, field.TextAreaProps{
			MinRows: 6,
			MaxRows: 6,
			Invalid: fault != "",
		})
		area.Font("monospace")
		fieldDesc(c, tk, "多源采样将自动剔除离群抖动，选择中位数对齐本机时钟")
		fieldErr(c, tk, fault)
	})
}

func (p *Page) dock(c *ui.Context, tk *theme.Tokens, f faults) {
	dirty := p.dirty()
	bar := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined})
	bar.Padding(14, 20)
	bar.Children(func() {
		ui.Row(c).Gap(16).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			p.dirtyIndicator(c, tk, dirty)
			ui.Row(c).Gap(10).AlignItems(ui.Center).Shrink(0).Children(func() {
				if dirty {
					if b := action.Button(c, "放弃修改", action.ButtonProps{Size: theme.Small}); b.Clicked() {
						p.discard()
					}
				}
				save := action.Button(c, "保存更改", action.ButtonProps{
					Variant: action.Primary,
					Size:    theme.Small,
				})
				save.Disabled(!dirty || p.saving || f.err() != nil)
				if save.Clicked() {
					p.save()
				}
			})
		})
	})
}

func (p *Page) dirtyIndicator(c *ui.Context, tk *theme.Tokens, dirty bool) {
	row := ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0)
	row.Children(func() {
		switch {
		case p.view.ConfigError != "":
			statusDot(c, tk.Error)
			ui.Text(c, p.view.ConfigError).FontSize(13).TextColor(tk.Error)
		case dirty:
			statusDot(c, tk.Warning)
			ui.Text(c, "发现未保存的配置更改").FontSize(13).FontWeight(500).
				TextColor(tk.Warning).SingleLine()
		default:
			statusDot(c, tk.Success)
			ui.Text(c, "配置已是最新状态").FontSize(13).TextColor(tk.TextDescription).SingleLine()
		}
	})
}

func sectionHead(c *ui.Context, tk *theme.Tokens, title string) {
	head := ui.Column(c).Padding(0, 0, 12, 0).InsetShadow(0, -1, 0, 0, tk.BorderSecondary)
	head.Children(func() {
		ui.Text(c, title).FontSize(16).FontWeight(600).TextColor(tk.Text).SingleLine()
	})
}

func fieldLabel(c *ui.Context, tk *theme.Tokens, label, note string) {
	row := ui.Row(c).Gap(6).AlignItems(ui.Center)
	row.Children(func() {
		ui.Text(c, label).FontSize(13).FontWeight(500).TextColor(tk.TextLabel).SingleLine()
		if note != "" {
			ui.Text(c, note).FontSize(13).TextColor(tk.TextDescription).SingleLine()
		}
	})
}

func fieldDesc(c *ui.Context, tk *theme.Tokens, text string) {
	ui.Text(c, text).FontSize(12).TextColor(tk.TextDescription)
}

func fieldErr(c *ui.Context, tk *theme.Tokens, text string) {
	if text == "" {
		return
	}
	ui.Text(c, text).FontSize(12).TextColor(tk.Error)
}

func statusDot(c *ui.Context, color ui.Color) ui.Element {
	return ui.Box(c).Size(7, 7).Radius(4).Shrink(0).Background(color)
}

func indexOfInt(list []int, value int) int {
	for i, item := range list {
		if item == value {
			return i
		}
	}
	return -1
}
