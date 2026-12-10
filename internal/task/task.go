// Package task 定义任务的元数据模型（对应 docs/protocol.md 的 describe 输出）、
// 参数校验、describe 探测与 tasks.json 的原子读写。
//
// 所有跨模块边界的时间统一用 UTC 毫秒（int64），界面层负责转本地时间。
package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"pulse/internal/cron"
)

// Mode 是任务的运行模式。
type Mode string

const (
	ModeExec  Mode = "exec"
	ModeServe Mode = "serve"
	ModeBoth  Mode = "both"
)

// Source 是任务的注册来源。
type Source string

const (
	// SourceScan 表示任务来自定时扫描 tasks/ 目录。
	SourceScan Source = "scan"
	// SourceManual 表示用户在界面里手动添加的外部 exe。
	SourceManual Source = "manual"
)

// Kind 是任务的执行类型。
type Kind string

const (
	// KindLua 表示内嵌 Lua 脚本任务，由面板进程内执行。
	KindLua Kind = "lua"
	// KindExe 表示任务二进制，按 docs/protocol.md 的子命令协议执行。
	KindExe Kind = "exe"
)

// 参数类型。
const (
	ParamText   = "text"
	ParamNumber = "number"
	ParamBool   = "bool"
	ParamSelect = "select"
)

// ProtocolVersion 是面板当前支持的协议版本。
const ProtocolVersion = 1

// Param 是任务声明的参数。
type Param struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
	Default  string `json:"default"`
	Secret   bool   `json:"secret"`
	// Options 仅 select 类型使用。
	Options []string `json:"options,omitempty"`
}

// Describe 是任务二进制 describe 子命令声明的元数据。
type Describe struct {
	Protocol   int     `json:"protocol"`
	Name       string  `json:"name"`
	Desc       string  `json:"desc"`
	Cron       string  `json:"cron"`
	TimeoutSec int     `json:"timeout_sec"`
	Mode       Mode    `json:"mode"`
	Params     []Param `json:"params"`
}

// Validate 校验 describe 输出的字段约束。
func (d Describe) Validate() error {
	if d.Protocol != ProtocolVersion {
		return fmt.Errorf("协议版本 %d 不受支持，面板只支持版本 %d", d.Protocol, ProtocolVersion)
	}
	if n := utf8.RuneCountInString(d.Name); n < 1 || n > 64 {
		return fmt.Errorf("name 长度 %d，要求 1–64 字符", n)
	}
	if strings.ContainsFunc(d.Name, unicode.IsControl) {
		return fmt.Errorf("name 含控制字符")
	}
	if _, err := cron.Parse(d.Cron); err != nil {
		return err
	}
	if d.TimeoutSec < 0 {
		return fmt.Errorf("timeout_sec 为 %d，不能为负数", d.TimeoutSec)
	}
	switch d.Mode {
	case ModeExec, ModeServe, ModeBoth:
	default:
		return fmt.Errorf("mode 为 %q，只允许 exec、serve 或 both", d.Mode)
	}

	seen := make(map[string]bool, len(d.Params))
	for _, p := range d.Params {
		if err := p.validate(); err != nil {
			return fmt.Errorf("参数 %q: %w", p.Key, err)
		}
		if seen[p.Key] {
			return fmt.Errorf("参数 %q 重复声明", p.Key)
		}
		seen[p.Key] = true
	}
	return nil
}

func (p Param) validate() error {
	if strings.TrimSpace(p.Key) == "" {
		return fmt.Errorf("key 不能为空")
	}
	if strings.ContainsFunc(p.Key, unicode.IsSpace) {
		return fmt.Errorf("key 不能含空白字符")
	}
	switch p.Type {
	case ParamText, ParamNumber, ParamBool:
		if len(p.Options) > 0 {
			return fmt.Errorf("类型 %s 不支持 options", p.Type)
		}
	case ParamSelect:
		if len(p.Options) == 0 {
			return fmt.Errorf("select 类型必须给出 options")
		}
		if p.Default != "" && !containsString(p.Options, p.Default) {
			return fmt.Errorf("默认值 %q 不在 options 中", p.Default)
		}
	default:
		return fmt.Errorf("类型 %q 只允许 text、number、bool 或 select", p.Type)
	}
	return nil
}

// Hash 返回元数据的稳定哈希，面板据此判断是否需要更新注册信息。
func (d Describe) Hash() string {
	raw, err := json.Marshal(d)
	if err != nil {
		// Describe 只含基础类型，序列化不会失败。
		panic(fmt.Sprintf("task: describe 序列化失败: %v", err))
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Task 是注册表里的一条任务记录。
type Task struct {
	ID   string `json:"id"`
	Path string `json:"path"`
	// Kind 是执行类型（lua 或 exe）。旧 tasks.json 没有该字段时按扩展名推断，见 KindResolved。
	Kind   Kind   `json:"kind,omitempty"`
	Source Source `json:"source"`
	// Mode 是实际生效的模式：describe 声明 both 时，这里记录用户选择的那一个。
	Mode         Mode     `json:"mode"`
	Enabled      bool     `json:"enabled"`
	Describe     Describe `json:"describe"`
	DescribeHash string   `json:"describe_hash"`
	// Values 是用户在界面上填写的参数值，缺失时用 describe 的 default。
	Values map[string]string `json:"values,omitempty"`
	// DisplayName 是用户在界面上改过的显示名，空表示沿用 describe 的 name。
	DisplayName string `json:"display_name,omitempty"`
	// CronExpr 是用户在界面上改过的调度表达式，空表示沿用 describe 的 cron。
	CronExpr string `json:"cron_override,omitempty"`
	// DiscoveredAt 与 UpdatedAt 是 UTC 毫秒。
	DiscoveredAt int64 `json:"discovered_at"`
	UpdatedAt    int64 `json:"updated_at"`
	// Unavailable 非空表示任务当前不可用（探测失败、文件缺失等），内容为原因。
	Unavailable string `json:"unavailable,omitempty"`
}

// RunParams 返回填充默认值并校验过的运行参数。
func (t Task) RunParams() (map[string]string, error) {
	return ValidateValues(t.Describe, t.Values)
}

// Name 返回任务的显示名：界面上改过的名字优先，否则用 describe 声明的 name。
func (t Task) Name() string {
	if t.DisplayName != "" {
		return t.DisplayName
	}
	return t.Describe.Name
}

// Cron 返回实际生效的调度表达式：界面上改过的表达式优先，否则用 describe 声明的 cron。
func (t Task) Cron() string {
	if t.CronExpr != "" {
		return t.CronExpr
	}
	return t.Describe.Cron
}

// KindResolved 返回任务实际生效的执行类型。
// 旧版 tasks.json 没有 kind 字段，这里按路径扩展名推断，保证向后兼容。
func (t Task) KindResolved() Kind {
	if t.Kind == KindLua || t.Kind == KindExe {
		return t.Kind
	}
	return kindForPath(t.Path)
}

// kindForPath 按扩展名判断任务类型：.lua 是内嵌脚本，其余都是任务二进制。
func kindForPath(path string) Kind {
	if strings.EqualFold(filepath.Ext(path), ".lua") {
		return KindLua
	}
	return KindExe
}

// ValidateValues 校验用户填写的参数并填充默认值，返回只含已声明键的参数表。
func ValidateValues(d Describe, values map[string]string) (map[string]string, error) {
	out := make(map[string]string, len(d.Params))
	for _, p := range d.Params {
		v := values[p.Key]
		if v == "" {
			v = p.Default
		}
		if v == "" {
			if p.Required {
				return nil, fmt.Errorf("参数 %q（%s）必填", p.Key, p.Label)
			}
			out[p.Key] = ""
			continue
		}
		switch p.Type {
		case ParamNumber:
			if _, err := strconv.ParseFloat(v, 64); err != nil {
				return nil, fmt.Errorf("参数 %q（%s）要求数字，实际为 %q", p.Key, p.Label, v)
			}
		case ParamBool:
			if _, err := strconv.ParseBool(v); err != nil {
				return nil, fmt.Errorf("参数 %q（%s）要求布尔值，实际为 %q", p.Key, p.Label, v)
			}
		case ParamSelect:
			if !containsString(p.Options, v) {
				return nil, fmt.Errorf("参数 %q（%s）取值 %q 不在可选项 %v 中", p.Key, p.Label, v, p.Options)
			}
		}
		out[p.Key] = v
	}
	return out, nil
}

// Registry 是 tasks.json 的内容。
type Registry struct {
	Tasks []Task `json:"tasks"`
}

// Find 按 ID 查找任务。
func (r *Registry) Find(id string) (*Task, bool) {
	for i := range r.Tasks {
		if r.Tasks[i].ID == id {
			return &r.Tasks[i], true
		}
	}
	return nil, false
}

// ByPath 按可执行文件路径查找任务。
func (r *Registry) ByPath(path string) (*Task, bool) {
	for i := range r.Tasks {
		if samePath(r.Tasks[i].Path, path) {
			return &r.Tasks[i], true
		}
	}
	return nil, false
}

// Upsert 按路径写入或更新任务，返回写入后的副本。
func (r *Registry) Upsert(t Task) Task {
	if existing, ok := r.ByPath(t.Path); ok {
		t.ID = existing.ID
		t.DiscoveredAt = existing.DiscoveredAt
		*existing = t
		return t
	}
	r.Tasks = append(r.Tasks, t)
	return t
}

// Remove 从注册表里删除任务，返回被删除的副本。
func (r *Registry) Remove(id string) (Task, error) {
	for i := range r.Tasks {
		if r.Tasks[i].ID != id {
			continue
		}
		removed := r.Tasks[i]
		r.Tasks = append(r.Tasks[:i], r.Tasks[i+1:]...)
		return removed, nil
	}
	return Task{}, fmt.Errorf("任务 %s 不存在", id)
}

// SetEnabled 启用或停用任务。
func (r *Registry) SetEnabled(id string, enabled bool) error {
	t, ok := r.Find(id)
	if !ok {
		return fmt.Errorf("任务 %s 不存在", id)
	}
	if enabled && t.Unavailable != "" {
		return fmt.Errorf("任务 %s 当前不可用: %s", id, t.Unavailable)
	}
	t.Enabled = enabled
	t.UpdatedAt = nowMs()
	return nil
}

// SetMode 切换运行模式。describe 声明单一模式时不允许切换。
func (r *Registry) SetMode(id string, mode Mode) error {
	t, ok := r.Find(id)
	if !ok {
		return fmt.Errorf("任务 %s 不存在", id)
	}
	switch mode {
	case ModeExec, ModeServe:
	default:
		return fmt.Errorf("任务 %s 的模式 %q 只允许 exec 或 serve", id, mode)
	}
	if t.Describe.Mode != ModeBoth && t.Describe.Mode != mode {
		return fmt.Errorf("任务 %s 声明的模式是 %s，不能切换为 %s", id, t.Describe.Mode, mode)
	}
	t.Mode = mode
	t.UpdatedAt = nowMs()
	return nil
}

// SetValues 校验并保存用户填写的参数。
func (r *Registry) SetValues(id string, values map[string]string) error {
	t, ok := r.Find(id)
	if !ok {
		return fmt.Errorf("任务 %s 不存在", id)
	}
	if _, err := ValidateValues(t.Describe, values); err != nil {
		return fmt.Errorf("任务 %s 的参数校验失败: %w", id, err)
	}
	t.Values = values
	t.UpdatedAt = nowMs()
	return nil
}

// SetDisplayName 保存用户在界面上改的显示名；传空串恢复为 describe 声明的 name。
func (r *Registry) SetDisplayName(id, name string) error {
	t, ok := r.Find(id)
	if !ok {
		return fmt.Errorf("任务 %s 不存在", id)
	}
	name = strings.TrimSpace(name)
	if name != "" {
		if n := utf8.RuneCountInString(name); n > 64 {
			return fmt.Errorf("任务 %s 的显示名长度为 %d，要求 1–64 字符", id, n)
		}
		if strings.ContainsFunc(name, unicode.IsControl) {
			return fmt.Errorf("任务 %s 的显示名含控制字符", id)
		}
	}
	t.DisplayName = name
	t.UpdatedAt = nowMs()
	return nil
}

// SetCron 保存用户在界面上改的调度表达式；传空串恢复为 describe 声明的 cron。
func (r *Registry) SetCron(id, expr string) error {
	t, ok := r.Find(id)
	if !ok {
		return fmt.Errorf("任务 %s 不存在", id)
	}
	expr = strings.TrimSpace(expr)
	if expr != "" {
		sched, err := cron.Parse(expr)
		if err != nil {
			return fmt.Errorf("任务 %s 的 cron 无效: %w", id, err)
		}
		// 解析通过不代表会触发：2 月 30 日这类表达式永远不会匹配，存下去只会静默不跑。
		if !sched.Satisfiable(time.Now()) {
			return fmt.Errorf("任务 %s 的 cron %q 永远不会触发，请检查日期、月份与星期的组合", id, expr)
		}
	}
	t.CronExpr = expr
	t.UpdatedAt = nowMs()
	return nil
}

// NewTaskFromDescribe 用探测结果构造新的任务记录。taken 用于避开已有 ID。
func NewTaskFromDescribe(path string, source Source, d Describe, hash string, taken func(string) bool) Task {
	now := nowMs()
	mode := d.Mode
	if mode == ModeBoth {
		mode = ModeServe
	}
	return Task{
		ID:           makeID(d.Name, path, taken),
		Path:         path,
		Kind:         kindForPath(path),
		Source:       source,
		Mode:         mode,
		Enabled:      true,
		Describe:     d,
		DescribeHash: hash,
		Values:       map[string]string{},
		DiscoveredAt: now,
		UpdatedAt:    now,
	}
}

func nowMs() int64 { return time.Now().UnixMilli() }

func samePath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func containsString(list []string, v string) bool {
	for _, item := range list {
		if item == v {
			return true
		}
	}
	return false
}

// makeID 由任务名生成文件系统安全的 ID（用作用日志目录名）。
// taken 非 nil 且返回 true 时，追加路径哈希后缀以避免与已有任务冲突。
func makeID(name, path string, taken func(string) bool) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case (r == '-' || r == '_') && b.Len() > 0 && !lastDash:
			b.WriteRune(r)
			lastDash = true
		default:
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	id := strings.Trim(b.String(), "-_")
	if id == "" {
		id = "task"
	}
	if taken == nil || !taken(id) {
		return id
	}
	sum := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(path))))
	return id + "-" + hex.EncodeToString(sum[:4])
}

// PathExists 报告任务二进制是否仍然存在。
func PathExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
