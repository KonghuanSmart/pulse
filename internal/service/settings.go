package service

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"pulse/internal/luaexec"
	"pulse/internal/ntp"
	"pulse/internal/runner"
	"pulse/internal/task"
)

// NotifyTarget 是 QQ 通知的一个接收目标：群聊用 group_id，私聊用 user_id。
type NotifyTarget struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

// Settings 是面板的运行配置，保存在数据目录下的 settings.json。
type Settings struct {
	ScanDir           string         `json:"scan_dir"`
	LogRetentionDays  int            `json:"log_retention_days"`
	CalibrateMinutes  int            `json:"calibrate_minutes"`
	NTPServers        []string       `json:"ntp_servers"`
	NotifyEnabled     bool           `json:"notify_enabled,omitempty"`
	NotifyIntervalSec int            `json:"notify_interval_sec,omitempty"`
	NotifyOneBotURL   string         `json:"notify_onebot_url,omitempty"`
	NotifyTokenEnc    string         `json:"notify_token_enc,omitempty"`
	NotifyTargets     []NotifyTarget `json:"notify_targets,omitempty"`
	// NotifyToken 是解密后的访问令牌，只在内存中使用，不写入 settings.json。
	NotifyToken string `json:"-"`
	// NotifyTokenErr 记录访问令牌解密失败的原因，供界面提示重新填写。
	NotifyTokenErr string `json:"-"`
}

const settingsFileName = "settings.json"

const DefaultCalibrateMinutes = 30

// QQ 通知默认值与校验范围。
const (
	NotifyTargetGroup   = "group"
	NotifyTargetPrivate = "private"

	DefaultNotifyIntervalSec = 300
	MinNotifyIntervalSec     = 30
	MaxNotifyIntervalSec     = 86400
)

// CalibrateChoices 是设置页提供的自动校准间隔。
var CalibrateChoices = []int{15, 30, 60, 360}

// RetentionChoices 是设置页提供的日志保留天数快捷键。
var RetentionChoices = []int{7, 30, 90}

func DefaultSettings(dir string) Settings {
	return Settings{
		ScanDir:           filepath.Join(dir, "tasks"),
		LogRetentionDays:  runner.DefaultRetentionDays,
		CalibrateMinutes:  DefaultCalibrateMinutes,
		NTPServers:        append([]string(nil), ntp.DefaultServers...),
		NotifyIntervalSec: DefaultNotifyIntervalSec,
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
	s = s.normalized(dir)
	s.loadNotifyToken(dir)
	return s, nil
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
	switch {
	case s.NotifyIntervalSec <= 0:
		s.NotifyIntervalSec = DefaultNotifyIntervalSec
	case s.NotifyIntervalSec < MinNotifyIntervalSec:
		s.NotifyIntervalSec = MinNotifyIntervalSec
	case s.NotifyIntervalSec > MaxNotifyIntervalSec:
		s.NotifyIntervalSec = MaxNotifyIntervalSec
	}
	s.NotifyOneBotURL = strings.TrimSpace(s.NotifyOneBotURL)
	s.NotifyTargets = normalizeNotifyTargets(s.NotifyTargets)
	return s
}

func (s Settings) notifyIntervalSec() int {
	switch {
	case s.NotifyIntervalSec <= 0:
		return DefaultNotifyIntervalSec
	case s.NotifyIntervalSec < MinNotifyIntervalSec:
		return MinNotifyIntervalSec
	case s.NotifyIntervalSec > MaxNotifyIntervalSec:
		return MaxNotifyIntervalSec
	default:
		return s.NotifyIntervalSec
	}
}

func (s Settings) notifyURL() string {
	return strings.TrimSpace(s.NotifyOneBotURL)
}

func (s *Settings) loadNotifyToken(dir string) {
	s.NotifyToken = ""
	s.NotifyTokenErr = ""
	if s.NotifyTokenEnc == "" {
		return
	}
	token, err := luaexec.OpenWithMasterKey(dir, s.NotifyTokenEnc)
	if err != nil {
		s.NotifyTokenErr = "已保存的访问令牌无法解密，请重新填写后再保存"
		return
	}
	s.NotifyToken = token
}

func normalizeNotifyTargets(list []NotifyTarget) []NotifyTarget {
	if len(list) == 0 {
		return nil
	}
	out := make([]NotifyTarget, 0, len(list))
	for _, target := range list {
		typ := strings.ToLower(strings.TrimSpace(target.Type))
		id := strings.TrimSpace(target.ID)
		if typ == "" && id == "" {
			continue
		}
		out = append(out, NotifyTarget{Type: typ, ID: id, Enabled: target.Enabled})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ValidateNotifyIntervalSec 校验 QQ 通知批量间隔（秒）。
func ValidateNotifyIntervalSec(sec int) error {
	if sec < MinNotifyIntervalSec || sec > MaxNotifyIntervalSec {
		return fmt.Errorf("QQ 通知批量间隔需在 %d–%d 秒之间，实际 %d 秒", MinNotifyIntervalSec, MaxNotifyIntervalSec, sec)
	}
	return nil
}

// ValidateNotifyURL 校验并规整 OneBot HTTP 地址：只接受 http/https，不带账号或查询参数。
// 失败文案不回显输入原文，避免把误粘贴的令牌/密码带进界面或日志。
func ValidateNotifyURL(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", errors.New("OneBot HTTP 地址不能为空")
	}
	if strings.ContainsFunc(value, unicode.IsSpace) {
		return "", errors.New("OneBot HTTP 地址含空白字符，请去掉空格或换行")
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return "", errors.New("OneBot HTTP 地址格式无效，请填写完整的 http:// 或 https:// 地址")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", errors.New("OneBot HTTP 地址只支持 http:// 或 https://")
	}
	if parsed.Hostname() == "" {
		return "", errors.New("OneBot HTTP 地址缺少主机名")
	}
	if parsed.User != nil {
		return "", errors.New("OneBot HTTP 地址不能包含账号或密码，请改用访问令牌")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("OneBot HTTP 地址不能包含查询参数或片段")
	}
	return strings.TrimRight(value, "/"), nil
}

// ValidateNotifyToken 校验访问令牌不含换行或控制字符，避免请求头写入失败。
func ValidateNotifyToken(token string) error {
	if strings.ContainsFunc(token, unicode.IsControl) {
		return errors.New("QQ 通知访问令牌不能包含换行或控制字符")
	}
	return nil
}

func notifySettingsChanged(old, next Settings) bool {
	return old.NotifyEnabled != next.NotifyEnabled ||
		old.notifyIntervalSec() != next.notifyIntervalSec() ||
		old.notifyURL() != next.notifyURL() ||
		old.NotifyTokenEnc != next.NotifyTokenEnc ||
		old.NotifyToken != next.NotifyToken ||
		old.NotifyTokenErr != next.NotifyTokenErr ||
		!sameNotifyTargets(old.NotifyTargets, next.NotifyTargets)
}

func sameNotifyTargets(a, b []NotifyTarget) bool {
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

// ValidateQQID 校验 QQ 号或群号：正整数。
func ValidateQQID(id string) error {
	if id == "" {
		return errors.New("缺少目标 ID")
	}
	for _, r := range id {
		if r < '0' || r > '9' {
			return fmt.Errorf("目标 ID %q 无效，要求正整数 QQ 号或群号", id)
		}
	}
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n <= 0 {
		return fmt.Errorf("目标 ID %q 无效，要求正整数 QQ 号或群号", id)
	}
	return nil
}

// ValidateNotifyTargets 校验并规整 QQ 通知目标列表，拒绝重复目标。
func ValidateNotifyTargets(list []NotifyTarget) ([]NotifyTarget, error) {
	out := make([]NotifyTarget, 0, len(list))
	seen := make(map[string]bool, len(list))
	for i, target := range list {
		typ := strings.ToLower(strings.TrimSpace(target.Type))
		id := strings.TrimSpace(target.ID)
		if typ != NotifyTargetGroup && typ != NotifyTargetPrivate {
			return nil, fmt.Errorf("第 %d 个 QQ 通知目标的类型 %q 无效，只支持群聊（group）或私聊（private）", i+1, target.Type)
		}
		if err := ValidateQQID(id); err != nil {
			return nil, fmt.Errorf("第 %d 个 QQ 通知目标（%s）%s", i+1, notifyTargetTypeText(typ), err.Error())
		}
		key := typ + ":" + id
		if seen[key] {
			return nil, fmt.Errorf("QQ 通知目标 %s %s 重复", notifyTargetTypeText(typ), id)
		}
		seen[key] = true
		out = append(out, NotifyTarget{Type: typ, ID: id, Enabled: target.Enabled})
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func notifyTargetTypeText(typ string) string {
	switch typ {
	case NotifyTargetGroup:
		return "群聊"
	case NotifyTargetPrivate:
		return "私聊"
	default:
		return typ
	}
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
