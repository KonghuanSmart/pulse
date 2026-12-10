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
)

// faults 收集草稿的字段级错误，空串表示该字段通过。
type faults struct {
	scanDir string
	days    string
	servers string
}

// err 把首个字段错误当作可展示的错误返回，全部字段通过时为 nil。
func (f faults) err() error {
	for _, message := range []string{f.scanDir, f.days, f.servers} {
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
	return strings.TrimSpace(p.scanDir) != p.view.ScanDir ||
		p.minutes != p.view.CalibrateMinutes ||
		normalizeServers(splitLines(p.servers)) != normalizeServers(p.view.Servers)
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
