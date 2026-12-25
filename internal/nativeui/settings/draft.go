package settings

import (
	"errors"
	"strconv"
	"strings"

	"pulse/internal/service"
)

const (
	errScanDirEmpty      = "任务扫描目录不能为空"
	errRetentionPositive = "运行日志保留天数需为正整数"
	errNotifyInterval    = "QQ 通知批量间隔需为整数"
)

// faults 收集草稿的字段级错误，空串表示该字段通过。
type faults struct {
	scanDir        string
	days           string
	servers        string
	notifyInterval string
	notifyURL      string
	notifyTargets  string
}

// err 把首个字段错误当作可展示的错误返回，全部字段通过时为 nil。
func (f faults) err() error {
	for _, message := range []string{f.scanDir, f.days, f.servers, f.notifyInterval, f.notifyURL, f.notifyTargets} {
		if message != "" {
			return errors.New(message)
		}
	}
	return nil
}

// draft 把草稿转换为保存载荷，并给出各字段的错误。
func (p *Page) draft() (service.SettingsInput, faults) {
	var in service.SettingsInput
	var f faults
	in.ScanDir = strings.TrimSpace(p.scanDir)
	if in.ScanDir == "" {
		f.scanDir = errScanDirEmpty
	}
	days, ok := parseRetentionDays(p.days)
	if !ok {
		f.days = errRetentionPositive
	}
	servers, err := service.ValidateServers(splitLines(p.servers))
	if err != nil {
		f.servers = err.Error()
	}
	in.RetentionDays = days
	in.CalibrateMinutes = p.minutes
	in.Servers = servers
	in.NotifyEnabled = p.notifyEnabled
	interval, ok := parseNotifyInterval(p.notifyInterval)
	if !ok {
		f.notifyInterval = errNotifyInterval
	} else if err := service.ValidateNotifyIntervalSec(interval); err != nil {
		f.notifyInterval = err.Error()
	}
	in.NotifyIntervalSec = interval
	if oneBotURL, err := service.ValidateNotifyURL(p.notifyURL); err != nil {
		f.notifyURL = err.Error()
	} else {
		in.NotifyOneBotURL = oneBotURL
	}
	if targets, err := service.ValidateNotifyTargets(p.notifyTargets); err != nil {
		f.notifyTargets = err.Error()
	} else {
		in.NotifyTargets = targets
	}
	in.NotifyToken = strings.TrimSpace(p.notifyToken)
	in.NotifyTokenClear = p.notifyTokenClear && in.NotifyToken == ""
	return in, f
}

func (p *Page) dirty() bool {
	if !p.loaded {
		return false
	}
	days, ok := parseRetentionDays(p.days)
	if !ok || days != p.view.RetentionDays {
		return true
	}
	if strings.TrimSpace(p.scanDir) != p.view.ScanDir ||
		p.minutes != p.view.CalibrateMinutes ||
		normalizeServers(splitLines(p.servers)) != normalizeServers(p.view.Servers) {
		return true
	}
	if p.notifyEnabled != p.view.NotifyEnabled {
		return true
	}
	if interval, ok := parseNotifyInterval(p.notifyInterval); !ok || interval != p.view.NotifyIntervalSec {
		return true
	}
	if normalizeNotifyURL(p.notifyURL) != normalizeNotifyURL(p.view.NotifyOneBotURL) {
		return true
	}
	if !notifyTargetsEqual(p.notifyTargets, p.view.NotifyTargets) {
		return true
	}
	return strings.TrimSpace(p.notifyToken) != "" || (p.notifyTokenClear && p.view.NotifyTokenSet)
}

func parseNotifyInterval(text string) (int, bool) {
	sec, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil {
		return 0, false
	}
	return sec, true
}

func normalizeNotifyURL(raw string) string {
	return strings.TrimRight(strings.TrimSpace(raw), "/")
}

func cloneNotifyTargets(list []service.NotifyTarget) []service.NotifyTarget {
	if len(list) == 0 {
		return nil
	}
	return append([]service.NotifyTarget(nil), list...)
}

func notifyTargetsEqual(a, b []service.NotifyTarget) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if strings.ToLower(strings.TrimSpace(a[i].Type)) != strings.ToLower(strings.TrimSpace(b[i].Type)) ||
			strings.TrimSpace(a[i].ID) != strings.TrimSpace(b[i].ID) ||
			a[i].Enabled != b[i].Enabled {
			return false
		}
	}
	return true
}

func parseRetentionDays(text string) (int, bool) {
	days, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil || days < 1 {
		return 0, false
	}
	return days, true
}

func splitLines(text string) []string {
	return strings.Split(text, "\n")
}

func normalizeServers(list []string) string {
	out := make([]string, 0, len(list))
	for _, item := range list {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return strings.Join(out, "\n")
}

func intervalLabel(minutes int) string {
	if minutes < 60 {
		return strconv.Itoa(minutes) + " 分钟"
	}
	return strconv.Itoa(minutes/60) + " 小时"
}
