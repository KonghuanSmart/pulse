// Package task 定义目录式任务的模型：每个任务是 tasks/ 下的一个目录，目录名就是
// 任务 id（t- 加 6 位十六进制），元数据与用户配置存在同目录的 task.json 里。
// 入口脚本不在这里，它放在数据目录的脚本库 scripts/<script-id>/app.lua，由 task.json
// 的 script 字段指向：同一份脚本可以被多个任务共用，任务名只存在于 task.json 的 name。
//
// task.json 是唯一真源；脚本头部注释只在 task.json 缺失时作为导入来源。
package task

import (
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

// 参数类型。
const (
	ParamText   = "text"
	ParamNumber = "number"
	ParamBool   = "bool"
	ParamSelect = "select"
)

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

// Spec 是 task.json 里的任务声明：调度器、参数校验与界面都读这一份。
type Spec struct {
	Name       string  `json:"name"`
	Desc       string  `json:"desc"`
	Cron       string  `json:"cron"`
	TimeoutSec int     `json:"timeout_sec"`
	Params     []Param `json:"params,omitempty"`
}

// Validate 校验任务声明的字段约束。
func (s Spec) Validate() error {
	if n := utf8.RuneCountInString(s.Name); n < 1 || n > 64 {
		return fmt.Errorf("name 长度 %d，要求 1–64 字符", n)
	}
	if strings.ContainsFunc(s.Name, unicode.IsControl) {
		return fmt.Errorf("name 含控制字符")
	}
	if s.TimeoutSec < 0 {
		return fmt.Errorf("timeout_sec 为 %d，不能为负数", s.TimeoutSec)
	}
	if err := ValidateCron(s.Cron); err != nil {
		return err
	}

	seen := make(map[string]bool, len(s.Params))
	for _, p := range s.Params {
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

// ValidateCron 校验调度表达式：语法要能解析，且之后确实会触发。
func ValidateCron(expr string) error {
	sched, err := cron.Parse(expr)
	if err != nil {
		return err
	}
	// 解析通过不代表会触发：2 月 30 日这类表达式永远不会匹配，存下去只会静默不跑。
	if !sched.Satisfiable(time.Now()) {
		return fmt.Errorf("cron %q 永远不会触发，请检查日期、月份与星期的组合", expr)
	}
	return nil
}

// Task 是扫描出来的一个任务。
type Task struct {
	// ID 由 task.json 声明，首次生成后不再变化；日志与持久化数据都按它定位。
	ID string
	// DirName 是任务目录名，按契约等于 ID：目录名不跟随任务名，改名只改显示名。
	DirName string
	// Dir 是任务目录的绝对路径。pulse.fs 的相对路径与 pulse.exec.run 的工作目录
	// 都以它为基准。
	Dir string
	// Script 是脚本库里的 script-id（scripts/<script-id>/app.lua），
	// 同一份脚本可以被多个任务共用。
	Script string
	// Path 是入口脚本的绝对路径，位于脚本库而不是任务目录。
	Path string
	// HasSetup 表示入口脚本头部声明了 -- @setup，任务支持配置阶段。
	HasSetup bool
	Spec     Spec
	// Enabled 是任务是否参与调度。
	Enabled bool
	// NotifySummary 表示这个任务的正式运行是否计入 QQ 通知批量摘要。
	NotifySummary bool
	// Values 是用户在界面上填写的参数值，缺失时用 Spec 里的 default。
	Values map[string]string
	// Unavailable 非空表示任务当前不可用，内容为原因。
	Unavailable string
}

// Name 返回任务的显示名。
func (t Task) Name() string { return t.Spec.Name }

// Cron 返回生效的调度表达式。
func (t Task) Cron() string { return t.Spec.Cron }

// RunParams 返回填充默认值并校验过的运行参数。
func (t Task) RunParams() (map[string]string, error) {
	return ValidateValues(t.Spec, t.Values)
}

// ValidateValues 校验用户填写的参数并填充默认值，返回只含已声明键的参数表。
func ValidateValues(s Spec, values map[string]string) (map[string]string, error) {
	out := make(map[string]string, len(s.Params))
	for _, p := range s.Params {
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

// PathExists 报告任务入口文件是否仍然存在。
func PathExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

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
