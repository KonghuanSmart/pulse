package service

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"pulse/internal/ntp"
	"pulse/internal/runner"
	"pulse/internal/task"
)

// Settings 是面板的运行配置，保存在数据目录下的 settings.json。
type Settings struct {
	ScanDir string `json:"scan_dir"`
	LogRetentionDays int `json:"log_retention_days"`
	CalibrateMinutes int `json:"calibrate_minutes"`
	NTPServers []string `json:"ntp_servers"`
}

const settingsFileName = "settings.json"

const DefaultCalibrateMinutes = 30

// CalibrateChoices 是设置页提供的自动校准间隔。
var CalibrateChoices = []int{15, 30, 60, 360}

// RetentionChoices 是设置页提供的日志保留天数快捷键。
var RetentionChoices = []int{7, 30, 90}

func DefaultSettings(dir string) Settings {
	return Settings{
		ScanDir:          filepath.Join(dir, "tasks"),
		LogRetentionDays: runner.DefaultRetentionDays,
		CalibrateMinutes: DefaultCalibrateMinutes,
		NTPServers:       append([]string(nil), ntp.DefaultServers...),
	}
}

func LoadSettings(dir string) (Settings, error) {
	s := DefaultSettings(dir)
	ok, err := task.ReadJSONFile(filepath.Join(dir, settingsFileName), &s)
	if err != nil {
		return DefaultSettings(dir), err
	}
	if !ok {
		return s, nil
	}
	return s.normalized(dir), nil
}

func (s Settings) Save(dir string) error {
	return task.WriteJSONAtomic(filepath.Join(dir, settingsFileName), s.normalized(dir))
}

func (s Settings) normalized(dir string) Settings {
	if strings.TrimSpace(s.ScanDir) == "" {
		s.ScanDir = filepath.Join(dir, "tasks")
	}
	if s.LogRetentionDays <= 0 {
		s.LogRetentionDays = runner.DefaultRetentionDays
	}
	if s.CalibrateMinutes <= 0 {
		s.CalibrateMinutes = DefaultCalibrateMinutes
	}
	s.NTPServers = NormalizeServers(s.NTPServers)
	if len(s.NTPServers) == 0 {
		s.NTPServers = append([]string(nil), ntp.DefaultServers...)
	}
	return s
}

func (s Settings) Interval() time.Duration {
	return time.Duration(s.CalibrateMinutes) * time.Minute
}

// NormalizeServers 去掉空白项与重复项，保持原有顺序。
func NormalizeServers(list []string) []string {
	out := make([]string, 0, len(list))
	seen := make(map[string]bool, len(list))
	for _, item := range list {
		item = strings.TrimSpace(item)
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	return out
}

// ErrNoServer 表示服务器列表为空。
var ErrNoServer = errors.New("至少需要一个 NTP 服务器地址")

// ValidateServers 校验并规整一份服务器列表：去空行、去重，并逐项校验格式。
func ValidateServers(list []string) ([]string, error) {
	out := make([]string, 0, len(list))
	seen := make(map[string]bool, len(list))
	for _, item := range list {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if err := ValidateServerAddr(item); err != nil {
			return nil, err
		}
		if seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil, ErrNoServer
	}
	return out, nil
}

// ValidateServerAddr 校验一条 NTP 服务器地址：主机名，或主机名:端口。
func ValidateServerAddr(addr string) error {
	if strings.ContainsFunc(addr, unicode.IsSpace) {
		return fmt.Errorf("服务器地址 %q 含空白字符", addr)
	}
	if strings.ContainsAny(addr, "/\\") {
		return fmt.Errorf("服务器地址 %q 只写主机名或主机名:端口", addr)
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		if strings.Contains(addr, ":") {
			return fmt.Errorf("服务器地址 %q 的端口无效", addr)
		}
		return nil
	}
	if host == "" {
		return fmt.Errorf("服务器地址 %q 缺少主机名", addr)
	}
	if n, convErr := strconv.Atoi(port); convErr != nil || n < 1 || n > 65535 {
		return fmt.Errorf("服务器地址 %q 的端口无效", addr)
	}
	return nil
}

// EnsureScanDir 确认扫描目录可用：不存在就创建，并实际写一个临时文件确认可写。
func EnsureScanDir(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建扫描目录 %s 失败: %w", dir, err)
	}
	file, err := os.CreateTemp(dir, ".pulse-write-*")
	if err != nil {
		return fmt.Errorf("扫描目录 %s 不可写: %w", dir, err)
	}
	name := file.Name()
	closeErr := file.Close()
	removeErr := os.Remove(name)
	if closeErr != nil {
		return fmt.Errorf("扫描目录 %s 不可写: %w", dir, closeErr)
	}
	if removeErr != nil {
		return fmt.Errorf("扫描目录 %s 不可写（临时文件无法删除）: %w", dir, removeErr)
	}
	return nil
}
