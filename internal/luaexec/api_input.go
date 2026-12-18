package luaexec

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	lua "github.com/yuin/gopher-lua"
)

// 输入表单字段的取值类型。
const (
	InputTypeText     = "text"
	InputTypePassword = "password"
)

// 输入表单的边界：字段数与长度都设上限，避免脚本撑爆弹窗与校验成本。
const (
	maxInputFields            = 8
	maxInputKeyBytes          = 64
	defaultInputMaxLength     = 64
	maxInputMaxLength         = 1024
	maxInputButtonCooldownSec = 3600
)

// pulse.input 各层表允许出现的键：拼写错误直接报错，不悄悄退回默认值。
var (
	inputSpecKeys   = []string{"title", "hint", "submit_label", "fields"}
	inputFieldKeys  = []string{"key", "label", "type", "placeholder", "max_length", "required", "button"}
	inputButtonKeys = []string{"label", "cooldown_sec", "on_click"}
)

// InputSpec 是 pulse.input 的表单声明，界面按它渲染字段并校验提交值。
type InputSpec struct {
	Title       string
	Hint        string
	SubmitLabel string
	Fields      []InputField
}

// InputField 是表单里的一个字段；MaxLength 按字符（rune）计。
type InputField struct {
	Key         string
	Label       string
	Type        string
	Placeholder string
	MaxLength   int
	Required    bool
	Button      *InputButton
}

// InputButton 是字段旁的内嵌动作按钮：点击时在等待输入的 Lua 状态上执行 on_click，
// 成功后按 CooldownSec 进入冷却（0 表示不冷却）。
type InputButton struct {
	Label       string
	CooldownSec int
	onClick     *lua.LFunction
}

// InputClickHook 在等待输入的 Lua 状态上执行字段按钮回调：values 是表单所有字段
// 当前的原始字符串值，返回回调的提示文案；回调抛错或返回值不符合约定时返回 error。
type InputClickHook func(fieldKey string, values map[string]string) (string, error)

// InputRequest 是一次 pulse.input 调用交给界面的请求：RequestID 由运行时生成，
// 界面提交时原样带回；Spec 已经过校验并为缺省字段补齐默认值。
type InputRequest struct {
	RequestID string
	Spec      InputSpec
	Click     InputClickHook
}

// InputHook 把一次输入请求交给界面，返回接收用户提交键值表的通道。
// 为 nil 或返回 error 时 pulse.input 直接报错。
type InputHook func(req InputRequest) (<-chan map[string]string, error)

// luaInput 实现 pulse.input(spec)：阻塞等待用户在界面提交表单，返回键值表。
// 等待没有输入级超时，运行被终止或 @timeout 到点时走运行 ctx 报错。
func (rt *taskRuntime) luaInput(l *lua.LState) int {
	spec, err := luaInputSpec(l.Get(1))
	if err != nil {
		l.RaiseError("%s", err)
		return 0
	}
	rc := rt.current
	if rc == nil || rc.onInput == nil {
		l.RaiseError("pulse.input 当前不可用：本次运行没有接收输入的界面")
		return 0
	}
	ctx := stateContext(l)
	if err := ctx.Err(); err != nil {
		l.RaiseError("%s", err)
		return 0
	}
	requestID, err := newInputRequestID()
	if err != nil {
		l.RaiseError("pulse.input 生成请求 id 失败: %s", err)
		return 0
	}
	clicks := make(chan inputClickCall)
	done := make(chan struct{})
	defer close(done)
	click := func(fieldKey string, values map[string]string) (string, error) {
		call := inputClickCall{fieldKey: fieldKey, values: values, reply: make(chan inputClickResult, 1)}
		select {
		case clicks <- call:
		case <-done:
			return "", fmt.Errorf("表单已过期或已提交，请等待任务的下一次请求")
		case <-ctx.Done():
			return "", fmt.Errorf("%s", contextErrorText(ctx.Err()))
		}
		select {
		case result := <-call.reply:
			return result.message, result.err
		case <-done:
			return "", fmt.Errorf("表单已过期或已提交，请等待任务的下一次请求")
		case <-ctx.Done():
			return "", fmt.Errorf("%s", contextErrorText(ctx.Err()))
		}
	}
	reply, err := rc.onInput(InputRequest{RequestID: requestID, Spec: spec, Click: click})
	if err != nil {
		l.RaiseError("pulse.input 无法等待输入: %s", err)
		return 0
	}
	if reply == nil {
		l.RaiseError("pulse.input 无法等待输入：界面没有返回提交通道")
		return 0
	}
	for {
		select {
		case values := <-reply:
			table := l.NewTable()
			for _, field := range spec.Fields {
				table.RawSetString(field.Key, lua.LString(values[field.Key]))
			}
			l.Push(table)
			return 1
		case call := <-clicks:
			message, clickErr := rt.runInputClick(l, spec, call.fieldKey, call.values)
			call.reply <- inputClickResult{message: message, err: clickErr}
		case <-ctx.Done():
			l.RaiseError("%s", ctx.Err())
			return 0
		}
	}
}

type inputClickCall struct {
	fieldKey string
	values   map[string]string
	reply    chan inputClickResult
}

type inputClickResult struct {
	message string
	err     error
}

// runInputClick 在当前等待输入的 Lua 状态上执行字段按钮回调：回调出错或返回
// 不支持的类型都转成 error 交还界面，不中止本次等待。
func (rt *taskRuntime) runInputClick(l *lua.LState, spec InputSpec, fieldKey string, values map[string]string) (message string, err error) {
	var button *InputButton
	for i := range spec.Fields {
		if spec.Fields[i].Key == fieldKey {
			button = spec.Fields[i].Button
			break
		}
	}
	if button == nil {
		return "", fmt.Errorf("表单字段 %q 没有可点击的按钮", fieldKey)
	}
	if button.onClick == nil {
		return "", fmt.Errorf("表单字段 %q 的按钮没有 on_click 回调", fieldKey)
	}
	table := l.NewTable()
	for _, field := range spec.Fields {
		table.RawSetString(field.Key, lua.LString(values[field.Key]))
	}
	if callErr := callInputButton(l, button.onClick, table); callErr != nil {
		return "", callErr
	}
	result := l.Get(-1)
	l.Pop(1)
	switch value := result.(type) {
	case *lua.LNilType:
		return "", nil
	case lua.LString:
		return string(value), nil
	default:
		return "", fmt.Errorf("pulse.input 字段 %q 的按钮回调必须返回 nil 或字符串，收到 %s", fieldKey, result.Type().String())
	}
}

// callInputButton 用受保护调用执行按钮回调，捕获 error() 与 panic，保证等待不被中止。
func callInputButton(l *lua.LState, fn *lua.LFunction, values *lua.LTable) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("按钮回调 panic: %v", r)
		}
	}()
	if callErr := l.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}, values); callErr != nil {
		return fmt.Errorf("%s", errText(callErr))
	}
	return nil
}

// newInputRequestID 生成一次 pulse.input 调用的请求 id。
func newInputRequestID() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// luaInputSpec 校验 spec 表并按契约补齐缺省值；违反约定直接返回 error，不做截断。
func luaInputSpec(value lua.LValue) (InputSpec, error) {
	table, ok := value.(*lua.LTable)
	if !ok {
		return InputSpec{}, fmt.Errorf("pulse.input 需要表单 spec 表，例如 { title = \"...\", fields = { { key = \"code\", label = \"验证码\" } } }")
	}
	if err := checkInputKeys(table, "pulse.input 的 spec", inputSpecKeys); err != nil {
		return InputSpec{}, err
	}
	title, err := inputString(table, "pulse.input 的 title", "title", true)
	if err != nil {
		return InputSpec{}, err
	}
	hint, err := inputString(table, "pulse.input 的 hint", "hint", false)
	if err != nil {
		return InputSpec{}, err
	}
	submitLabel, err := inputSubmitLabel(table)
	if err != nil {
		return InputSpec{}, err
	}
	spec := InputSpec{Title: title, Hint: hint, SubmitLabel: submitLabel}

	fieldsValue := table.RawGetString("fields")
	fieldsTable, ok := fieldsValue.(*lua.LTable)
	if !ok {
		return InputSpec{}, fmt.Errorf("pulse.input 的 fields 必须是包含 1–%d 个字段的表", maxInputFields)
	}
	count := fieldsTable.Len()
	if count < 1 || count > maxInputFields {
		return InputSpec{}, fmt.Errorf("pulse.input 的 fields 需要 1–%d 个字段，收到 %d 个", maxInputFields, count)
	}
	seen := make(map[string]bool, count)
	spec.Fields = make([]InputField, 0, count)
	for i := 1; i <= count; i++ {
		entry := fieldsTable.RawGetInt(i)
		fieldTable, ok := entry.(*lua.LTable)
		if !ok {
			return InputSpec{}, fmt.Errorf("pulse.input 的第 %d 个字段必须是表", i)
		}
		field, err := inputField(fieldTable, i, seen)
		if err != nil {
			return InputSpec{}, err
		}
		spec.Fields = append(spec.Fields, field)
	}
	return spec, nil
}

// checkInputKeys 校验表只包含允许的字符串键：未知键或非字符串键返回中文错误并列出允许的键。
func checkInputKeys(table *lua.LTable, call string, allowed []string) error {
	var firstErr error
	table.ForEach(func(k, _ lua.LValue) {
		if firstErr != nil {
			return
		}
		name, ok := k.(lua.LString)
		if !ok {
			firstErr = fmt.Errorf("%s 的字段名必须是字符串，支持: %s", call, strings.Join(allowed, "、"))
			return
		}
		if !slices.Contains(allowed, string(name)) {
			firstErr = fmt.Errorf("%s 包含未知字段 %q，支持: %s", call, string(name), strings.Join(allowed, "、"))
		}
	})
	return firstErr
}

// inputField 校验单个字段并补齐缺省值。
func inputField(table *lua.LTable, index int, seen map[string]bool) (InputField, error) {
	key, err := inputString(table, fmt.Sprintf("pulse.input 第 %d 个字段的 key", index), "key", true)
	if err != nil {
		return InputField{}, err
	}
	if len(key) > maxInputKeyBytes {
		return InputField{}, fmt.Errorf("pulse.input 字段 key 超过 %d 字节（实际 %d 字节）", maxInputKeyBytes, len(key))
	}
	if !validInputKey(key) {
		return InputField{}, fmt.Errorf("pulse.input 字段 key %q 只能由字母、数字、下划线组成", key)
	}
	if seen[key] {
		return InputField{}, fmt.Errorf("pulse.input 字段 key %q 重复", key)
	}
	seen[key] = true
	if err := checkInputKeys(table, fmt.Sprintf("pulse.input 字段 %q", key), inputFieldKeys); err != nil {
		return InputField{}, err
	}

	label, err := inputString(table, fmt.Sprintf("pulse.input 字段 %q 的 label", key), "label", true)
	if err != nil {
		return InputField{}, err
	}
	placeholder, err := inputString(table, fmt.Sprintf("pulse.input 字段 %q 的 placeholder", key), "placeholder", false)
	if err != nil {
		return InputField{}, err
	}
	fieldType, err := inputFieldType(table, key)
	if err != nil {
		return InputField{}, err
	}
	maxLength, err := inputFieldMaxLength(table, key)
	if err != nil {
		return InputField{}, err
	}
	required, err := inputFieldRequired(table, key)
	if err != nil {
		return InputField{}, err
	}
	button, err := inputFieldButton(table, key)
	if err != nil {
		return InputField{}, err
	}
	return InputField{
		Key:         key,
		Label:       label,
		Type:        fieldType,
		Placeholder: placeholder,
		MaxLength:   maxLength,
		Required:    required,
		Button:      button,
	}, nil
}

// inputSubmitLabel 读取可选的提交按钮文案：出现时必须是非空白字符串。
func inputSubmitLabel(table *lua.LTable) (string, error) {
	if table.RawGetString("submit_label") == lua.LNil {
		return "", nil
	}
	label, err := inputString(table, "pulse.input 的 submit_label", "submit_label", false)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(label) == "" {
		return "", fmt.Errorf("pulse.input 的 submit_label 不能为空")
	}
	return label, nil
}

// inputFieldButton 读取字段可选的按钮声明：label 与 on_click 必填，cooldown_sec 缺省为 0。
func inputFieldButton(table *lua.LTable, key string) (*InputButton, error) {
	value := table.RawGetString("button")
	if value == lua.LNil {
		return nil, nil
	}
	buttonTable, ok := value.(*lua.LTable)
	if !ok {
		return nil, fmt.Errorf("pulse.input 字段 %q 的 button 必须是表", key)
	}
	if err := checkInputKeys(buttonTable, fmt.Sprintf("pulse.input 字段 %q 的 button", key), inputButtonKeys); err != nil {
		return nil, err
	}
	label, err := inputString(buttonTable, fmt.Sprintf("pulse.input 字段 %q 的 button 的 label", key), "label", true)
	if err != nil {
		return nil, err
	}
	onClickValue := buttonTable.RawGetString("on_click")
	if onClickValue == lua.LNil {
		return nil, fmt.Errorf("pulse.input 字段 %q 的 button 的 on_click 不能为空", key)
	}
	onClick, ok := onClickValue.(*lua.LFunction)
	if !ok {
		return nil, fmt.Errorf("pulse.input 字段 %q 的 button 的 on_click 必须是函数", key)
	}
	cooldownSec, err := inputButtonCooldownSec(buttonTable, key)
	if err != nil {
		return nil, err
	}
	return &InputButton{Label: label, CooldownSec: cooldownSec, onClick: onClick}, nil
}

// inputButtonCooldownSec 读取按钮冷却秒数：0–3600 的整数，缺省 0。
func inputButtonCooldownSec(table *lua.LTable, key string) (int, error) {
	value := table.RawGetString("cooldown_sec")
	if value == lua.LNil {
		return 0, nil
	}
	number, ok := value.(lua.LNumber)
	if !ok {
		return 0, fmt.Errorf("pulse.input 字段 %q 的 button 的 cooldown_sec 必须是 0–%d 的整数，收到 %s", key, maxInputButtonCooldownSec, value.String())
	}
	seconds := float64(number)
	if seconds < 0 || seconds != math.Trunc(seconds) || seconds > maxInputButtonCooldownSec {
		return 0, fmt.Errorf("pulse.input 字段 %q 的 button 的 cooldown_sec 必须是 0–%d 的整数，收到 %v", key, maxInputButtonCooldownSec, seconds)
	}
	return int(seconds), nil
}

// inputString 读取字符串字段：required 时不能为空或纯空白，非空字符串必须是合法 UTF-8。
func inputString(table *lua.LTable, call, key string, required bool) (string, error) {
	value := table.RawGetString(key)
	if value == lua.LNil {
		if required {
			return "", fmt.Errorf("%s 不能为空", call)
		}
		return "", nil
	}
	text, ok := value.(lua.LString)
	if !ok {
		return "", fmt.Errorf("%s 必须是字符串", call)
	}
	if !utf8.ValidString(string(text)) {
		return "", fmt.Errorf("%s 不是合法的 UTF-8 字符串", call)
	}
	if required && strings.TrimSpace(string(text)) == "" {
		return "", fmt.Errorf("%s 不能为空", call)
	}
	return string(text), nil
}

func validInputKey(key string) bool {
	if key == "" {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' {
			continue
		}
		return false
	}
	return true
}

func inputFieldType(table *lua.LTable, key string) (string, error) {
	value := table.RawGetString("type")
	if value == lua.LNil {
		return InputTypeText, nil
	}
	text, ok := value.(lua.LString)
	if !ok {
		return "", fmt.Errorf("pulse.input 字段 %q 的 type 必须是字符串", key)
	}
	switch string(text) {
	case InputTypeText, InputTypePassword:
		return string(text), nil
	}
	return "", fmt.Errorf("pulse.input 字段 %q 的 type 只能是 %q 或 %q，收到 %q", key, InputTypeText, InputTypePassword, string(text))
}

func inputFieldMaxLength(table *lua.LTable, key string) (int, error) {
	value := table.RawGetString("max_length")
	if value == lua.LNil {
		return defaultInputMaxLength, nil
	}
	number, ok := value.(lua.LNumber)
	if !ok {
		return 0, fmt.Errorf("pulse.input 字段 %q 的 max_length 必须是 1–%d 的整数，收到 %s", key, maxInputMaxLength, value.String())
	}
	length := float64(number)
	if length <= 0 || length != math.Trunc(length) || length > maxInputMaxLength {
		return 0, fmt.Errorf("pulse.input 字段 %q 的 max_length 必须是 1–%d 的整数，收到 %v", key, maxInputMaxLength, length)
	}
	return int(length), nil
}

func inputFieldRequired(table *lua.LTable, key string) (bool, error) {
	value := table.RawGetString("required")
	if value == lua.LNil {
		return true, nil
	}
	flag, ok := value.(lua.LBool)
	if !ok {
		return false, fmt.Errorf("pulse.input 字段 %q 的 required 必须是布尔值", key)
	}
	return bool(flag), nil
}
