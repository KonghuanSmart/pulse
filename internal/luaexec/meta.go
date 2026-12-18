package luaexec

import (
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"unicode"
)

// Meta 是 .lua 任务写在文件头注释里的元数据，字段与 task.json 对应。
//
// 头部注释指文件开头的连续注释行（中间允许空行），遇到第一行非注释内容即结束。
// 它只在任务目录里还没有 task.json 时作为导入来源：扫描会读它生成 task.json
// 并立即写回，之后改 task.json 才是改任务。
// 每条指令形如「-- @name 每日签到」：
//
//	@name   <显示名>                     必填
//	@desc   <说明>                       可选
//	@cron   <5 段或 6 段 cron>            必填
//	@timeout <单次执行超时秒数>            可选，未声明或声明 0 时使用默认上限
//	@setup                                可选，声明脚本提供配置阶段（pulse.setup / pulse.run 双钩子）
//	@param  <key> label="..." type=text default="..." required secret options="a,b"
//
// 未知指令只打警告不阻断：任务仍然可用、可调度，避免因为一行 @author 之类的注释整任务不可用。
type Meta struct {
	Name       string
	Desc       string
	Cron       string
	TimeoutSec int
	// Setup 表示脚本头部声明了 @setup，支持配置阶段。
	Setup  bool
	Params []MetaParam
}

// MetaParam 是 .lua 任务声明的一个参数。
type MetaParam struct {
	Key      string
	Label    string
	Type     string
	Default  string
	Required bool
	Secret   bool
	Options  []string
}

// 参数类型，取值与 task.json 的 params.type 一致。
const (
	paramText   = "text"
	paramNumber = "number"
	paramBool   = "bool"
	paramSelect = "select"
)

// ParseMetaFile 解析一个 .lua 任务文件的头部注释元数据。
func ParseMetaFile(path string) (Meta, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Meta{}, fmt.Errorf("读取 Lua 任务 %s 失败: %w", path, err)
	}
	return ParseMeta(path, raw)
}

// ScriptHasSetup 报告脚本头部注释是否声明了 @setup。
// 读不到脚本时返回 false，缺脚本由扫描统一标为不可用。
func ScriptHasSetup(path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return hasSetupHeader(raw)
}

// hasSetupHeader 只查头部注释里的 @setup，不要求 @name / @cron 等其他元数据。
func hasSetupHeader(src []byte) bool {
	for i, raw := range strings.Split(string(src), "\n") {
		line := strings.TrimRight(raw, "\r")
		if i == 0 {
			line = strings.TrimPrefix(line, "\ufeff")
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if !strings.HasPrefix(trimmed, "--") {
			return false
		}
		body := strings.TrimSpace(strings.TrimPrefix(trimmed, "--"))
		if !strings.HasPrefix(body, "@") {
			continue
		}
		directive, _ := splitDirective(body)
		if directive == "setup" {
			return true
		}
	}
	return false
}

// ParseMeta 解析 Lua 源码的头部注释元数据。path 只用于错误信息与脚本名。
func ParseMeta(path string, src []byte) (Meta, error) {
	meta := Meta{}
	declared := make(map[string]int, 4)
	paramLines := make(map[string]int, 4)

	for i, raw := range strings.Split(string(src), "\n") {
		lineNo := i + 1
		line := strings.TrimRight(raw, "\r")
		if lineNo == 1 {
			line = strings.TrimPrefix(line, "\ufeff")
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if !strings.HasPrefix(trimmed, "--") {
			break
		}
		body := strings.TrimSpace(strings.TrimPrefix(trimmed, "--"))
		if !strings.HasPrefix(body, "@") {
			continue
		}

		directive, rest := splitDirective(body)
		switch directive {
		case "name", "desc", "cron", "timeout", "setup":
			if prev, ok := declared[directive]; ok {
				return Meta{}, parseError(path, lineNo, "@%s 与第 %d 行的声明重复", directive, prev)
			}
			declared[directive] = lineNo
		}

		switch directive {
		case "name":
			if rest == "" {
				return Meta{}, parseError(path, lineNo, "@name 缺少取值")
			}
			meta.Name = rest
		case "desc":
			meta.Desc = rest
		case "cron":
			if rest == "" {
				return Meta{}, parseError(path, lineNo, "@cron 缺少取值")
			}
			meta.Cron = rest
		case "timeout":
			sec, err := strconv.Atoi(rest)
			if err != nil || sec < 0 {
				return Meta{}, parseError(path, lineNo, "@timeout 要求非负整数秒，实际为 %q", rest)
			}
			meta.TimeoutSec = sec
		case "setup":
			if rest != "" {
				return Meta{}, parseError(path, lineNo, "@setup 不需要取值，实际为 %q", rest)
			}
			meta.Setup = true
		case "param":
			p, err := parseParam(rest)
			if err != nil {
				return Meta{}, parseError(path, lineNo, "%s", err)
			}
			if prev, ok := paramLines[p.Key]; ok {
				return Meta{}, parseError(path, lineNo, "参数 %q 与第 %d 行的声明重复", p.Key, prev)
			}
			paramLines[p.Key] = lineNo
			meta.Params = append(meta.Params, p)
		default:
			log.Printf("Lua 任务 %s 第 %d 行: 忽略未知指令 @%s", path, lineNo, directive)
		}
	}

	if meta.Name == "" {
		return Meta{}, fmt.Errorf("Lua 任务 %s 的头部注释缺少 @name 声明", path)
	}
	if meta.Cron == "" {
		return Meta{}, fmt.Errorf("Lua 任务 %s 的头部注释缺少 @cron 声明", path)
	}
	return meta, nil
}

func parseError(path string, line int, format string, args ...any) error {
	return fmt.Errorf("Lua 任务 %s 第 %d 行: %s", path, line, fmt.Sprintf(format, args...))
}

// splitDirective 把「@name 每日签到」拆成指令名与取值。
func splitDirective(body string) (string, string) {
	body = strings.TrimPrefix(body, "@")
	idx := strings.IndexFunc(body, unicode.IsSpace)
	if idx < 0 {
		return strings.ToLower(body), ""
	}
	return strings.ToLower(body[:idx]), strings.TrimSpace(body[idx+1:])
}

// parseParam 解析 @param 的「key 属性=值 ...」形式，第一段是参数 key。
func parseParam(rest string) (MetaParam, error) {
	tokens, err := splitTokens(rest)
	if err != nil {
		return MetaParam{}, fmt.Errorf("@param 的%w", err)
	}
	if len(tokens) == 0 {
		return MetaParam{}, fmt.Errorf("@param 缺少参数 key")
	}

	p := MetaParam{Key: tokens[0], Type: paramText}
	if p.Key == "" || strings.ContainsFunc(p.Key, unicode.IsSpace) {
		return MetaParam{}, fmt.Errorf("@param 的参数 key %q 非法", p.Key)
	}

	for _, token := range tokens[1:] {
		name, value := token, ""
		if idx := strings.Index(token, "="); idx >= 0 {
			name, value = token[:idx], token[idx+1:]
		}
		switch strings.ToLower(name) {
		case "label":
			p.Label = value
		case "type":
			if !validParamType(value) {
				return MetaParam{}, fmt.Errorf("参数 %q 的 type %q 只允许 text、number、bool 或 select", p.Key, value)
			}
			p.Type = value
		case "default":
			p.Default = value
		case "required":
			flag, err := parseFlag(value)
			if err != nil {
				return MetaParam{}, fmt.Errorf("参数 %q 的 required %w", p.Key, err)
			}
			p.Required = flag
		case "secret":
			flag, err := parseFlag(value)
			if err != nil {
				return MetaParam{}, fmt.Errorf("参数 %q 的 secret %w", p.Key, err)
			}
			p.Secret = flag
		case "options":
			p.Options = splitOptions(value)
			if len(p.Options) == 0 {
				return MetaParam{}, fmt.Errorf("参数 %q 的 options 为空", p.Key)
			}
		default:
			return MetaParam{}, fmt.Errorf("参数 %q 的未知属性 %q，只支持 label、type、default、required、secret、options", p.Key, name)
		}
	}

	if p.Type == paramSelect && len(p.Options) == 0 {
		return MetaParam{}, fmt.Errorf("参数 %q 是 select，必须给出 options", p.Key)
	}
	return p, nil
}

// splitTokens 按空白切分，双引号内的空白不切分且引号不计入取值。
func splitTokens(s string) ([]string, error) {
	tokens := make([]string, 0, 4)
	var cur strings.Builder
	inQuote := false
	for _, r := range s {
		switch {
		case r == '"':
			inQuote = !inQuote
		case unicode.IsSpace(r) && !inQuote:
			if cur.Len() > 0 {
				tokens = append(tokens, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if inQuote {
		return nil, fmt.Errorf("双引号未闭合")
	}
	if cur.Len() > 0 {
		tokens = append(tokens, cur.String())
	}
	return tokens, nil
}

// parseFlag 解析布尔属性：裸写（无 = 值）视为 true。
func parseFlag(v string) (bool, error) {
	if v == "" {
		return true, nil
	}
	flag, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("取值 %q 不是布尔值", v)
	}
	return flag, nil
}

func validParamType(t string) bool {
	switch t {
	case paramText, paramNumber, paramBool, paramSelect:
		return true
	}
	return false
}

func splitOptions(v string) []string {
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}
