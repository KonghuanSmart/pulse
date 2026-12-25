// Package settings 渲染「系统设置」页：任务发现与日志保留、NTP 授时同步策略，
// 以及带脏状态提示的底部保存条。
package settings

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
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
	applied pageView
	scanDir string
	days    string
	servers string
	minutes int

	notifyEnabled    bool
	notifyInterval   string
	notifyURL        string
	notifyToken      string
	notifyTokenClear bool
	notifyTargets    []service.NotifyTarget

	saving bool
}

// pageView 是同步比较用的可见配置快照，不含最近推送等展示状态。
type pageView struct {
	scanDir          string
	retentionDays    int
	calibrateMinutes int
	servers          []string
	notifyEnabled    bool
	notifyInterval   int
	notifyURL        string
	notifyTokenSet   bool
	notifyTokenErr   string
	notifyTargets    []service.NotifyTarget
	configError      string
}

func snapshotPageView(view service.SettingsView) pageView {
	return pageView{
		scanDir:          view.ScanDir,
		retentionDays:    view.RetentionDays,
		calibrateMinutes: view.CalibrateMinutes,
		servers:          append([]string(nil), view.Servers...),
		notifyEnabled:    view.NotifyEnabled,
		notifyInterval:   view.NotifyIntervalSec,
		notifyURL:        view.NotifyOneBotURL,
		notifyTokenSet:   view.NotifyTokenSet,
		notifyTokenErr:   view.NotifyTokenErr,
		notifyTargets:    append([]service.NotifyTarget(nil), view.NotifyTargets...),
		configError:      view.ConfigError,
	}
}

func (v pageView) equal(other pageView) bool {
	return v.scanDir == other.scanDir &&
		v.retentionDays == other.retentionDays &&
		v.calibrateMinutes == other.calibrateMinutes &&
		sameStringSlice(v.servers, other.servers) &&
		v.notifyEnabled == other.notifyEnabled &&
		v.notifyInterval == other.notifyInterval &&
		v.notifyURL == other.notifyURL &&
		v.notifyTokenSet == other.notifyTokenSet &&
		v.notifyTokenErr == other.notifyTokenErr &&
		samePageTargets(v.notifyTargets, other.notifyTargets) &&
		v.configError == other.configError
}

func sameStringSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func samePageTargets(a, b []service.NotifyTarget) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sameNotifyResult(a, b *service.NotifyResult) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// New 返回一页设置界面，首次渲染时读取宿主配置。
func New(host Host) *Page {
	return &Page{host: host}
}

// Sync 重新读取配置；用户已有未保存修改时保留草稿。
// 返回最近推送结果或可见配置是否变化，供同步循环决定是否重绘。
func (p *Page) Sync() bool {
	beforeLast := p.view.NotifyLast
	beforeView := p.applied
	p.apply(p.host.Settings(), false)
	return !beforeView.equal(p.applied) || !sameNotifyResult(beforeLast, p.view.NotifyLast)
}

// View 渲染整页：页头、配置分组卡与底部保存条。
func (p *Page) View(c *ui.Context) {
	if !p.loaded {
		p.apply(p.host.Settings(), true)
	}
	tk := theme.TokensOf(c)
	_, f := p.draft()
	p.header(c, tk)
	ui.Scroll(c).ScrollbarInsets(6, 2, 6, 0).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Padding(20, 28, 20, 28).Children(func() {
			ui.Column(c).MaxWidth(820).Gap(20).Children(func() {
				p.discoveryCard(c, tk, f)
				p.clockCard(c, tk, f)
				p.notifyCard(c, tk, f)
				p.dock(c, tk, f)
			})
		})
	})
}

func (p *Page) apply(view service.SettingsView, force bool) {
	if !p.loaded {
		force = true
	}
	clean := !p.dirty()
	p.view = view
	p.loaded = true
	if force {
		p.loadDraft(view)
		p.applied = snapshotPageView(view)
		return
	}
	if !clean {
		return
	}
	next := snapshotPageView(view)
	p.applyViewChanges(next)
	p.applied = next
}

func (p *Page) loadDraft(view service.SettingsView) {
	p.scanDir = view.ScanDir
	p.days = strconv.Itoa(view.RetentionDays)
	p.servers = strings.Join(view.Servers, "\n")
	p.minutes = view.CalibrateMinutes
	p.notifyEnabled = view.NotifyEnabled
	p.notifyInterval = strconv.Itoa(view.NotifyIntervalSec)
	p.notifyURL = view.NotifyOneBotURL
	p.notifyToken = ""
	p.notifyTokenClear = false
	p.notifyTargets = cloneNotifyTargets(view.NotifyTargets)
}

// applyViewChanges 只在配置快照的字段确实变化时回填对应草稿，
// 避免逐秒同步把语义等价但文本不同的输入（尾随换行、尾斜杠、前导零等）重写回去。
func (p *Page) applyViewChanges(next pageView) {
	prev := p.applied
	if prev.scanDir != next.scanDir {
		p.scanDir = next.scanDir
	}
	if prev.retentionDays != next.retentionDays {
		p.days = strconv.Itoa(next.retentionDays)
	}
	if prev.calibrateMinutes != next.calibrateMinutes {
		p.minutes = next.calibrateMinutes
	}
	if !sameStringSlice(prev.servers, next.servers) {
		p.servers = strings.Join(next.servers, "\n")
	}
	if prev.notifyEnabled != next.notifyEnabled {
		p.notifyEnabled = next.notifyEnabled
	}
	if prev.notifyInterval != next.notifyInterval {
		p.notifyInterval = strconv.Itoa(next.notifyInterval)
	}
	if prev.notifyURL != next.notifyURL {
		p.notifyURL = next.notifyURL
	}
	if prev.notifyTokenSet != next.notifyTokenSet || prev.notifyTokenErr != next.notifyTokenErr {
		p.notifyToken = ""
		p.notifyTokenClear = false
	}
	if !samePageTargets(prev.notifyTargets, next.notifyTargets) {
		p.notifyTargets = cloneNotifyTargets(next.notifyTargets)
	}
}

func (p *Page) discard() {
	p.apply(p.view, true)
	p.host.Invalidate()
}

func (p *Page) askReset() {
	defaults := p.view.Defaults
	p.host.Confirm(ConfirmRequest{
		Title:   "恢复默认设置？",
		Message: "扫描目录、日志保留天数、自动校准间隔、默认 NTP 服务器与 QQ 通知配置将填入初始值，保存后生效。",
		OKText:  "恢复默认",
		OnOK: func() {
			p.scanDir = defaults.ScanDir
			p.days = strconv.Itoa(defaults.RetentionDays)
			p.servers = strings.Join(defaults.Servers, "\n")
			p.minutes = defaults.CalibrateMinutes
			p.notifyEnabled = defaults.NotifyEnabled
			p.notifyInterval = strconv.Itoa(defaults.NotifyIntervalSec)
			p.notifyURL = defaults.NotifyOneBotURL
			p.notifyToken = ""
			p.notifyTokenClear = p.view.NotifyTokenSet
			p.notifyTargets = cloneNotifyTargets(defaults.NotifyTargets)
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
