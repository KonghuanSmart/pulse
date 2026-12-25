package settings

import (
	"fmt"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"pulse/internal/service"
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

func (p *Page) notifyCard(c *ui.Context, tk *theme.Tokens, f faults) {
	card := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined})
	card.Padding(22, 24).Gap(18)
	card.Children(func() {
		sectionHead(c, tk, "QQ 通知（OneBot HTTP）")
		p.notifyEnableField(c, tk)
		p.notifyIntervalField(c, tk, f.notifyInterval)
		p.notifyURLField(c, tk, f.notifyURL)
		p.notifyTokenField(c, tk)
		p.notifyTargetsField(c, tk, f.notifyTargets)
		p.notifyStatus(c, tk)
	})
}

func (p *Page) notifyEnableField(c *ui.Context, tk *theme.Tokens) {
	ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
		ui.Column(c).Gap(4).Children(func() {
			fieldLabel(c, tk, "启用 QQ 通知", "")
			fieldDesc(c, tk, "只统计任务详情里开启「推送运行摘要」的任务的正式运行（配置阶段不计入），按批量间隔汇总发送")
		})
		on := p.notifyEnabled
		sw := choice.Switch(c, &on, choice.SwitchProps{})
		if on != p.notifyEnabled {
			p.notifyEnabled = on
		}
		label := "已关闭"
		if p.notifyEnabled {
			label = "已开启"
		}
		sw.Label(label)
	})
}

func (p *Page) notifyIntervalField(c *ui.Context, tk *theme.Tokens, fault string) {
	ui.Column(c).Gap(6).Children(func() {
		fieldLabel(c, tk, "批量间隔", "(秒)")
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Width(110).Children(func() {
				field.Input(c, &p.notifyInterval, field.InputProps{Invalid: fault != ""})
			})
			ui.Text(c, "秒").FontSize(13).TextColor(tk.TextDescription).SingleLine()
		})
		fieldDesc(c, tk, fmt.Sprintf("默认 %d 秒；允许 %d–%d 秒，到点把这一批运行汇总成一条消息发送",
			service.DefaultNotifyIntervalSec, service.MinNotifyIntervalSec, service.MaxNotifyIntervalSec))
		fieldErr(c, tk, fault)
	})
}

func (p *Page) notifyURLField(c *ui.Context, tk *theme.Tokens, fault string) {
	ui.Column(c).Gap(6).Children(func() {
		fieldLabel(c, tk, "OneBot HTTP 地址", "")
		in := field.Input(c, &p.notifyURL, field.InputProps{Invalid: fault != ""})
		in.Font("monospace")
		fieldDesc(c, tk, "每个启用目标单独发送；网络或接口失败只记录结果，不重试")
		fieldErr(c, tk, fault)
	})
}

func (p *Page) notifyTokenField(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).Gap(6).Children(func() {
		fieldLabel(c, tk, "访问令牌", "(可选，Bearer)")
		placeholder := "未设置；OneBot 开启鉴权时填写"
		switch {
		case p.notifyTokenClear:
			placeholder = "保存后将清除已保存的访问令牌"
		case p.view.NotifyTokenSet:
			placeholder = "已保存（不回显）；留空保持不变，输入新值覆盖"
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			growField(c, func() {
				in := field.Input(c, &p.notifyToken, field.InputProps{Placeholder: placeholder})
				in.Font("monospace")
				in.Password()
			})
			if p.view.NotifyTokenSet {
				if p.notifyTokenClear {
					if b := action.Button(c, "撤销清除", action.ButtonProps{Size: theme.Small}); b.Clicked() {
						p.notifyTokenClear = false
					}
				} else if b := action.Button(c, "清除令牌", action.ButtonProps{Size: theme.Small}); b.Clicked() {
					p.notifyTokenClear = true
					p.notifyToken = ""
				}
			}
		})
		fieldDesc(c, tk, "访问令牌加密保存，界面不回显，留空保持不变")
		if p.view.NotifyTokenErr != "" {
			fieldErr(c, tk, p.view.NotifyTokenErr)
		}
	})
}

func (p *Page) notifyTargetsField(c *ui.Context, tk *theme.Tokens, fault string) {
	removed := -1
	added := false
	ui.Column(c).Gap(8).Children(func() {
		fieldLabel(c, tk, "推送目标", "(可添加多个群聊或私聊)")
		if len(p.notifyTargets) == 0 {
			fieldDesc(c, tk, "尚未添加目标")
		}
		for i := range p.notifyTargets {
			index := i
			target := &p.notifyTargets[index]
			if target.Type != service.NotifyTargetGroup && target.Type != service.NotifyTargetPrivate {
				target.Type = service.NotifyTargetGroup
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				typ := target.Type
				field.Select(c, &typ, field.SelectProps{
					Options: []field.SelectOption{
						{Value: service.NotifyTargetGroup, Label: "群聊"},
						{Value: service.NotifyTargetPrivate, Label: "私聊"},
					},
					Size: theme.Small,
				})
				target.Type = typ
				growField(c, func() {
					placeholder := "群号"
					if target.Type == service.NotifyTargetPrivate {
						placeholder = "QQ 号"
					}
					in := field.Input(c, &target.ID, field.InputProps{Placeholder: placeholder})
					in.Font("monospace")
				})
				on := target.Enabled
				sw := choice.Switch(c, &on, choice.SwitchProps{Size: theme.Small})
				if on != target.Enabled {
					target.Enabled = on
				}
				state := "停用"
				if target.Enabled {
					state = "启用"
				}
				sw.Label(state)
				if b := action.Button(c, "移除", action.ButtonProps{Size: theme.Small}); b.Clicked() {
					removed = index
				}
			})
		}
		if b := action.Button(c, "+ 添加目标", action.ButtonProps{Size: theme.Small}); b.Clicked() {
			added = true
		}
		fieldErr(c, tk, fault)
	})
	if removed >= 0 && removed < len(p.notifyTargets) {
		p.notifyTargets = append(p.notifyTargets[:removed], p.notifyTargets[removed+1:]...)
	}
	if added {
		p.notifyTargets = append(p.notifyTargets, service.NotifyTarget{Type: service.NotifyTargetGroup, Enabled: true})
	}
}

func (p *Page) notifyStatus(c *ui.Context, tk *theme.Tokens) {
	last := p.view.NotifyLast
	if last == nil {
		return
	}
	label := "最近推送 " + time.UnixMilli(last.AtMs).Local().Format("01-02 15:04:05") + "：" + last.Summary
	color := tk.TextDescription
	if !last.OK {
		color = tk.Error
	}
	ui.Text(c, label).FontSize(12).TextColor(color)
}

func growField(c *ui.Context, build func()) {
	box := ui.Box(c).Grow(1).Basis(0).AlignItems(ui.Stretch)
	box.Children(build)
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
