// Package settings 渲染「系统设置」页：任务发现与日志保留、NTP 授时同步策略，
// 以及带脏状态提示的底部保存条。
package settings

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"pulse/internal/service"
)

// Host 是设置页依赖的宿主能力，由持有服务与模态框的界面层实现。
type Host interface {
	// Settings 返回当前配置、可选项、默认值与配置错误。
	Settings() service.SettingsView
	// SaveSettings 校验并写盘配置。
	SaveSettings(service.SettingsInput) error
	// ShowError 呈现一次操作失败。
	ShowError(title string, err error)
	// Confirm 弹出二次确认模态，确认后执行 OnOK。
	Confirm(ConfirmRequest)
	// Invalidate 请求重绘。
	Invalidate()
}

// ConfirmRequest 描述一次二次确认。
type ConfirmRequest struct {
	Title   string
	Message string
	OKText  string
	OnOK    func()
}

// Page 持有设置页的草稿与保存状态。
type Page struct {
	host Host

	loaded  bool
	view    service.SettingsView
	scanDir string
	days    string
	servers string
	minutes int

	saving bool
}

// New 返回一页设置界面，首次渲染时读取宿主配置。
func New(host Host) *Page {
	return &Page{host: host}
}

// Sync 重新读取配置；用户已有未保存修改时保留草稿。
func (p *Page) Sync() {
	p.apply(p.host.Settings(), false)
}

// View 渲染整页：页头、配置分组卡与底部保存条。
func (p *Page) View(c *ui.Context) {
	if !p.loaded {
		p.apply(p.host.Settings(), true)
	}
	tk := theme.TokensOf(c)
	_, f := p.draft()
	p.header(c, tk)
	layout.ScrollArea(c, layout.ScrollAreaProps{Fade: true}, func() {
		ui.Column(c).Padding(20, 28, 20, 28).Children(func() {
			ui.Column(c).MaxWidth(820).Gap(20).Children(func() {
				p.discoveryCard(c, tk, f)
				p.clockCard(c, tk, f)
				p.dock(c, tk, f)
			})
		})
	}).Grow(1).Basis(0).MinHeight(0)
}

func (p *Page) apply(view service.SettingsView, force bool) {
	clean := !p.dirty()
	p.view = view
	p.loaded = true
	if !force && !clean {
		return
	}
	p.scanDir = view.ScanDir
	p.days = strconv.Itoa(view.RetentionDays)
	p.servers = strings.Join(view.Servers, "\n")
	p.minutes = view.CalibrateMinutes
}

func (p *Page) discard() {
	p.apply(p.view, true)
	p.host.Invalidate()
}

func (p *Page) askReset() {
	defaults := p.view.Defaults
	p.host.Confirm(ConfirmRequest{
		Title:   "恢复默认设置？",
		Message: "扫描目录、日志保留天数、自动校准间隔与默认 NTP 服务器将填入初始值，保存后生效。",
		OKText:  "恢复默认",
		OnOK: func() {
			p.scanDir = defaults.ScanDir
			p.days = strconv.Itoa(defaults.RetentionDays)
			p.servers = strings.Join(defaults.Servers, "\n")
			p.minutes = defaults.CalibrateMinutes
			p.host.Invalidate()
		},
	})
}

func (p *Page) save() {
	if p.saving || !p.dirty() {
		return
	}
	input, f := p.draft()
	if err := f.err(); err != nil {
		p.host.ShowError("保存设置失败", err)
		p.host.Invalidate()
		return
	}
	p.saving = true
	go func() {
		err := p.host.SaveSettings(input)
		mygo.RunOnMain(func() {
			p.saving = false
			if err != nil {
				p.host.ShowError("保存设置失败", err)
				p.host.Invalidate()
				return
			}
			p.apply(p.host.Settings(), true)
			p.host.Invalidate()
		})
	}()
}
