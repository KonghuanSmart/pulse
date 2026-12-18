package service

import (
	"fmt"
	"time"
	"unicode/utf8"

	"pulse/internal/luaexec"
)

// runInput 是运行中待用户提交的表单：RequestID 区分同一次运行的前后表单，
// Spec 用于服务层校验提交值，reply 是交回 luaexec 的通道，click 执行字段按钮回调。
// clicking 标记回调执行中（期间拒绝重复点击与提交），cooldowns 按字段记录冷却截止毫秒。
type runInput struct {
	RequestID   string
	Spec        luaexec.InputSpec
	reply       chan<- map[string]string
	click       luaexec.InputClickHook
	clicking    bool
	clickingKey string
	cooldowns   map[string]int64
}

// InputButtonResult 是点击表单字段按钮的结果：Message 是回调返回的提示文案，
// CooldownEndsMs 是成功后该按钮的冷却截止时刻（UTC 毫秒，0 表示不冷却）。
type InputButtonResult struct {
	Message        string `json:"message,omitempty"`
	CooldownEndsMs int64  `json:"cooldownEndsMs,omitempty"`
}

// onInput 把脚本的输入请求登记为待提交表单，返回接收提交值的通道。
func (r *ActiveRun) onInput(req luaexec.InputRequest) (<-chan map[string]string, error) {
	reply := make(chan map[string]string, 1)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.input != nil {
		return nil, fmt.Errorf("上一次表单输入还没有提交")
	}
	r.input = &runInput{
		RequestID: req.RequestID,
		Spec:      req.Spec,
		reply:     reply,
		click:     req.Click,
		cooldowns: make(map[string]int64),
	}
	return reply, nil
}

// Input 返回运行中待提交的表单，没有时返回 nil。表单只含字段声明，不含已输入的值。
func (r *ActiveRun) Input() *RunInputRow {
	return r.inputRow(time.Now())
}

// inputRow 按给定时刻整理表单快照：冷却已过期的按钮不再带截止时间。
func (r *ActiveRun) inputRow(now time.Time) *RunInputRow {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.input == nil {
		return nil
	}
	nowMs := now.UnixMilli()
	fields := make([]RunInputFieldRow, 0, len(r.input.Spec.Fields))
	for _, field := range r.input.Spec.Fields {
		row := RunInputFieldRow{
			Key:         field.Key,
			Label:       field.Label,
			Type:        field.Type,
			Placeholder: field.Placeholder,
			MaxLength:   field.MaxLength,
			Required:    field.Required,
		}
		if field.Button != nil {
			row.Button = &RunInputButtonRow{
				Label:       field.Button.Label,
				CooldownSec: field.Button.CooldownSec,
			}
			if ends := r.input.cooldowns[field.Key]; ends > nowMs {
				row.Button.CooldownEndsMs = ends
			}
			if r.input.clicking && r.input.clickingKey == field.Key {
				row.Button.Sending = true
			}
		}
		fields = append(fields, row)
	}
	return &RunInputRow{
		RequestID:   r.input.RequestID,
		Title:       r.input.Spec.Title,
		Hint:        r.input.Spec.Hint,
		SubmitLabel: r.input.Spec.SubmitLabel,
		Fields:      fields,
	}
}

// clickInput 点击字段按钮：把当前字段原始值交给等待输入的脚本执行回调，
// 回调执行期间拒绝重复点击与提交；成功后按按钮配置记录冷却，失败不冷却。
func (r *ActiveRun) clickInput(requestID, fieldKey string, values map[string]string) (InputButtonResult, error) {
	r.mu.Lock()
	input := r.input
	if input == nil || input.RequestID != requestID {
		r.mu.Unlock()
		return InputButtonResult{}, fmt.Errorf("表单已过期或已提交，请等待任务的下一次请求")
	}
	var field *luaexec.InputField
	for i := range input.Spec.Fields {
		if input.Spec.Fields[i].Key == fieldKey {
			field = &input.Spec.Fields[i]
			break
		}
	}
	if field == nil || field.Button == nil {
		r.mu.Unlock()
		return InputButtonResult{}, fmt.Errorf("表单字段 %q 没有可点击的按钮", fieldKey)
	}
	if input.click == nil {
		r.mu.Unlock()
		return InputButtonResult{}, fmt.Errorf("当前表单不支持按钮操作")
	}
	if input.clicking {
		r.mu.Unlock()
		return InputButtonResult{}, fmt.Errorf("按钮回调还在执行中，请稍候再点击")
	}
	nowMs := time.Now().UnixMilli()
	if until := input.cooldowns[fieldKey]; until > nowMs {
		remaining := int((until - nowMs + 999) / 1000)
		r.mu.Unlock()
		return InputButtonResult{}, fmt.Errorf("按钮冷却中，请 %d 秒后再试", remaining)
	}
	input.clicking = true
	input.clickingKey = fieldKey
	click := input.click
	cooldownSec := field.Button.CooldownSec
	r.mu.Unlock()

	message, err := click(fieldKey, values)
	success := err == nil

	r.mu.Lock()
	var ends int64
	if r.input == input {
		if success && cooldownSec > 0 {
			ends = time.Now().Add(time.Duration(cooldownSec) * time.Second).UnixMilli()
			input.cooldowns[fieldKey] = ends
		}
		input.clicking = false
		input.clickingKey = ""
	}
	r.mu.Unlock()
	if err != nil {
		return InputButtonResult{}, err
	}
	return InputButtonResult{Message: message, CooldownEndsMs: ends}, nil
}

// submitInput 校验请求 id 与提交值；校验通过后清空待提交表单并投递值，
// 校验失败时保留表单让用户修改。按钮回调执行期间拒绝提交。
func (r *ActiveRun) submitInput(requestID string, values map[string]string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.input == nil || r.input.RequestID != requestID {
		return fmt.Errorf("表单已过期或已提交，请等待任务的下一次请求")
	}
	if r.input.clicking {
		return fmt.Errorf("按钮操作还在处理中，请稍候再提交")
	}
	normalized, err := validateInputValues(r.input.Spec, values)
	if err != nil {
		return err
	}
	input := r.input
	r.input = nil
	input.reply <- normalized
	return nil
}

// validateInputValues 按 spec 校验提交值：必填为空或超过 max_length 时拒绝，
// 未填的可选字段归一为空串，只返回 spec 中声明的字段。
func validateInputValues(spec luaexec.InputSpec, values map[string]string) (map[string]string, error) {
	normalized := make(map[string]string, len(spec.Fields))
	for _, field := range spec.Fields {
		value := values[field.Key]
		if field.Required && value == "" {
			return nil, fmt.Errorf("%s 不能为空", field.Label)
		}
		if utf8.RuneCountInString(value) > field.MaxLength {
			return nil, fmt.Errorf("%s 不能超过 %d 个字符", field.Label, field.MaxLength)
		}
		normalized[field.Key] = value
	}
	return normalized, nil
}
