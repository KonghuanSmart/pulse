package nativeui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"pulse/internal/service"
)

type serversState struct {
	open  bool
	draft []string
	input string
	err   string
}

var serverPresets = []struct {
	label string
	addr  string
}{
	{"+ 阿里 NTP", "ntp.aliyun.com"},
	{"+ 腾讯 NTP", "time1.cloud.tencent.com"},
	{"+ 苹果 NTP", "time.apple.com"},
	{"+ Cloudflare", "time.cloudflare.com"},
}

func (a *App) openServers() {
	draft := make([]string, 0, len(a.clock.Servers))
	for _, server := range a.clock.Servers {
		draft = append(draft, server.Addr)
	}
	a.servers = serversState{open: true, draft: draft}
}

func (s *serversState) moveUp(index int) {
	if index <= 0 || index >= len(s.draft) {
		return
	}
	s.draft[index-1], s.draft[index] = s.draft[index], s.draft[index-1]
}

func (s *serversState) remove(index int) {
	if len(s.draft) <= 1 || index < 0 || index >= len(s.draft) {
		return
	}
	s.draft = append(s.draft[:index], s.draft[index+1:]...)
}

func (s *serversState) add(addr string) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return
	}
	s.draft = append(s.draft, addr)
}

func (a *App) modalServers(c *ui.Context, tk *theme.Tokens) {
	s := &a.servers
	feedback.Modal(c, &s.open, feedback.ModalProps{
		Title:    "编辑授时服务器集群",
		Width:    640,
		NoFooter: true,
	}, func() {
		moved, removed := -1, -1
		ui.Column(c).Gap(12).Children(func() {
			ui.Text(c, "优先级自上而下，首个有效节点将优先作为基准源：").FontSize(13).
				TextColor(tk.TextDescription)
			ui.Column(c).Gap(6).Children(func() {
				for i := range s.draft {
					index := i
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						growField(c, func() {
							in := field.Input(c, &s.draft[index], field.InputProps{})
							in.Font("monospace")
						})
						up := action.Button(c, "↑", action.ButtonProps{Size: theme.Small})
						up.Disabled(index == 0)
						if up.Clicked() {
							moved = index
						}
						remove := action.Button(c, "移除", action.ButtonProps{Size: theme.Small})
						remove.Disabled(len(s.draft) <= 1)
						if remove.Clicked() {
							removed = index
						}
					})
				}
			})
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				growField(c, func() {
					in := field.Input(c, &s.input, field.InputProps{
						Placeholder: "输入 NTP 域名或 IP 地址，如 ntp.tencent.com",
					})
					in.Font("monospace")
				})
				if b := action.Button(c, "添加", action.ButtonProps{}); b.Clicked() {
					s.add(s.input)
					s.input = ""
				}
			})
			ui.Column(c).Gap(6).Children(func() {
				ui.Text(c, "常用公用高可用 NTP 节点快速添加：").FontSize(12).TextColor(tk.TextDescription)
				ui.Row(c).Gap(6).Children(func() {
					for _, preset := range serverPresets {
						addr := preset.addr
						if b := action.Button(c, preset.label, action.ButtonProps{Size: theme.Small}); b.Clicked() {
							s.add(addr)
						}
					}
				})
			})
			if s.err != "" {
				ui.Text(c, s.err).FontSize(12).TextColor(tk.Error)
			}
			a.serversFooter(c)
		})
		s.moveUp(moved)
		s.remove(removed)
	})
}

func (a *App) serversFooter(c *ui.Context) {
	s := &a.servers
	foot := ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(8, 0, 0, 0)
	foot.Children(func() {
		display.Text(c, "保存后下次轮询自动生效", display.TextProps{
			Type: display.TextSecondary, FontSize: 12,
		}).Grow(1)
		if b := action.Button(c, "取消", action.ButtonProps{Size: theme.Small}); b.Clicked() {
			s.open = false
		}
		if b := action.Button(c, "保存服务器列表", action.ButtonProps{Variant: action.Primary, Size: theme.Small}); b.Clicked() {
			a.saveServers()
		}
	})
}

func (a *App) saveServers() {
	s := &a.servers
	view := a.pulse.GetSettings()
	input := service.SettingsInput{
		ScanDir:           view.ScanDir,
		RetentionDays:     view.RetentionDays,
		CalibrateMinutes:  view.CalibrateMinutes,
		Servers:           append([]string(nil), s.draft...),
		NotifyEnabled:     view.NotifyEnabled,
		NotifyIntervalSec: view.NotifyIntervalSec,
		NotifyOneBotURL:   view.NotifyOneBotURL,
		NotifyTargets:     append([]service.NotifyTarget(nil), view.NotifyTargets...),
	}
	if err := a.pulse.SaveSettings(input); err != nil {
		s.err = err.Error()
		return
	}
	s.open = false
	s.err = ""
	a.refreshClock()
}
