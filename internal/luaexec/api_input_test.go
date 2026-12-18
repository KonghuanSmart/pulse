package luaexec

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// inputLua 跑一段脚本并收集普通日志行，输入请求交给 hook 处理。
func inputLua(t *testing.T, taskID string, ctx context.Context, source string, hook InputHook) (Result, []string, []InputRequest) {
	t.Helper()
	dir := t.TempDir()
	path := writeScript(t, dir, taskID+".lua", source)
	manager := NewManager(dir, nil)
	lines := make([]string, 0, 4)
	requests := make([]InputRequest, 0, 2)
	onInput := hook
	if onInput != nil {
		onInput = func(req InputRequest) (<-chan map[string]string, error) {
			requests = append(requests, req)
			return hook(req)
		}
	}
	res := manager.Run(ctx, Request{
		TaskID:     taskID,
		ScriptPath: path,
		RunID:      "r-" + taskID,
		OnLine: func(stream, line string) {
			lines = append(lines, stream+" "+line)
		},
		OnInput: onInput,
	})
	return res, lines, requests
}

func TestInputReturnsSubmittedValues(t *testing.T) {
	var got InputRequest
	hook := func(req InputRequest) (<-chan map[string]string, error) {
		got = req
		reply := make(chan map[string]string, 1)
		reply <- map[string]string{"code": "123456", "note": "hello", "extra": "ignored"}
		return reply, nil
	}
	res, lines, requests := inputLua(t, "input-ok", context.Background(), `
local form = pulse.input({
  title = "手机号登录",
  hint = "验证码已发送",
  fields = {
    { key = "code", label = "验证码", placeholder = "6 位数字", max_length = 6 },
    { key = "password", label = "密码", type = "password", required = false },
    { key = "note", label = "备注" },
  },
})
pulse.log(form.code, form.password, form.note, tostring(form.none))
`, hook)
	if res.Status != StatusOK {
		t.Fatalf("状态 %s，错误 %s", res.Status, res.Error)
	}
	if len(requests) != 1 {
		t.Fatalf("输入请求次数 = %d，期望 1", len(requests))
	}
	if got.RequestID == "" {
		t.Error("请求 id 不能为空")
	}
	if got.Spec.Title != "手机号登录" || got.Spec.Hint != "验证码已发送" {
		t.Errorf("标题或提示不对: %+v", got.Spec)
	}
	if got.Spec.SubmitLabel != "" {
		t.Errorf("缺省 submit_label 应为空串，实际 %q", got.Spec.SubmitLabel)
	}
	if got.Spec.Fields[0].Button != nil {
		t.Errorf("未声明 button 的字段不应带按钮: %+v", got.Spec.Fields[0].Button)
	}
	if len(got.Spec.Fields) != 3 {
		t.Fatalf("字段数 = %d，期望 3", len(got.Spec.Fields))
	}
	code := got.Spec.Fields[0]
	if code.Key != "code" || code.Label != "验证码" || code.Type != InputTypeText ||
		code.Placeholder != "6 位数字" || code.MaxLength != 6 || !code.Required {
		t.Errorf("第一个字段 = %+v", code)
	}
	password := got.Spec.Fields[1]
	if password.Key != "password" || password.Type != InputTypePassword ||
		password.MaxLength != defaultInputMaxLength || password.Required || password.Placeholder != "" {
		t.Errorf("第二个字段默认值不对: %+v", password)
	}
	note := got.Spec.Fields[2]
	if note.Type != InputTypeText || note.MaxLength != defaultInputMaxLength || !note.Required {
		t.Errorf("第三个字段默认值不对: %+v", note)
	}
	want := []string{"out 123456  hello nil"}
	if len(lines) != len(want) {
		t.Fatalf("日志行 = %v，期望 %v", lines, want)
	}
	if lines[0] != want[0] {
		t.Errorf("日志行 = %q，期望 %q", lines[0], want[0])
	}
}

func TestInputBlocksUntilSubmit(t *testing.T) {
	source := `
local form = pulse.input({ title = "T", fields = { { key = "code", label = "验证码" } } })
pulse.log(form.code)
`
	hook := func(req InputRequest) (<-chan map[string]string, error) {
		reply := make(chan map[string]string)
		go func() {
			time.Sleep(30 * time.Millisecond)
			reply <- map[string]string{"code": "ok"}
		}()
		return reply, nil
	}
	start := time.Now()
	res, lines, _ := inputLua(t, "input-block", context.Background(), source, hook)
	elapsed := time.Since(start)
	if res.Status != StatusOK {
		t.Fatalf("状态 %s，错误 %s", res.Status, res.Error)
	}
	if elapsed < 25*time.Millisecond {
		t.Errorf("pulse.input 没有等待提交就返回了，耗时 %s", elapsed)
	}
	if len(lines) != 1 || lines[0] != "out ok" {
		t.Fatalf("日志行 = %v，期望 [out ok]", lines)
	}
}

func TestInputRequestIDsAreUniqueAndPerCall(t *testing.T) {
	source := `
local first = pulse.input({ title = "第一次", fields = { { key = "code", label = "验证码" } } })
local second = pulse.input({ title = "第二次", fields = { { key = "code", label = "验证码" } } })
pulse.log(first.code, second.code)
`
	count := 0
	hook := func(req InputRequest) (<-chan map[string]string, error) {
		count++
		reply := make(chan map[string]string, 1)
		if count == 1 {
			reply <- map[string]string{"code": "one"}
		} else {
			reply <- map[string]string{"code": "two"}
		}
		return reply, nil
	}
	res, lines, requests := inputLua(t, "input-ids", context.Background(), source, hook)
	if res.Status != StatusOK {
		t.Fatalf("状态 %s，错误 %s", res.Status, res.Error)
	}
	if len(requests) != 2 {
		t.Fatalf("输入请求次数 = %d，期望 2", len(requests))
	}
	if requests[0].RequestID == "" || requests[1].RequestID == "" {
		t.Fatalf("请求 id 不能为空: %q / %q", requests[0].RequestID, requests[1].RequestID)
	}
	if requests[0].RequestID == requests[1].RequestID {
		t.Errorf("两次调用的请求 id 不能相同: %q", requests[0].RequestID)
	}
	if len(lines) != 1 || lines[0] != "out one two" {
		t.Fatalf("日志行 = %v，期望 [out one two]", lines)
	}
}

func TestInputSpecValidation(t *testing.T) {
	longKey := strings.Repeat("a", maxInputKeyBytes+1)
	nineFields := make([]string, maxInputFields+1)
	for i := range nineFields {
		nineFields[i] = fmt.Sprintf(`{ key = "f%d", label = "字段%d" }`, i, i)
	}
	cases := []struct {
		name   string
		source string
		want   string
	}{
		{
			name:   "缺少参数",
			source: `pulse.input()`,
			want:   "spec 表",
		},
		{
			name:   "spec 不是表",
			source: `pulse.input("title")`,
			want:   "spec 表",
		},
		{
			name:   "缺少 title",
			source: `pulse.input({ fields = { { key = "a", label = "A" } } })`,
			want:   "title",
		},
		{
			name:   "title 为空",
			source: `pulse.input({ title = "  ", fields = { { key = "a", label = "A" } } })`,
			want:   "不能为空",
		},
		{
			name:   "title 类型不对",
			source: `pulse.input({ title = 123, fields = { { key = "a", label = "A" } } })`,
			want:   "必须是字符串",
		},
		{
			name:   "title 不是 UTF-8",
			source: `pulse.input({ title = string.char(0xff), fields = { { key = "a", label = "A" } } })`,
			want:   "UTF-8",
		},
		{
			name:   "hint 类型不对",
			source: `pulse.input({ title = "T", hint = 1, fields = { { key = "a", label = "A" } } })`,
			want:   "hint",
		},
		{
			name:   "缺少 fields",
			source: `pulse.input({ title = "T" })`,
			want:   "fields",
		},
		{
			name:   "fields 为空",
			source: `pulse.input({ title = "T", fields = {} })`,
			want:   "1–8",
		},
		{
			name:   "fields 超过 8 个",
			source: `pulse.input({ title = "T", fields = { ` + strings.Join(nineFields, ", ") + ` } })`,
			want:   "1–8",
		},
		{
			name:   "字段不是表",
			source: `pulse.input({ title = "T", fields = { "a" } })`,
			want:   "第 1 个字段必须是表",
		},
		{
			name:   "缺少 key",
			source: `pulse.input({ title = "T", fields = { { label = "A" } } })`,
			want:   "key",
		},
		{
			name:   "key 含非法字符",
			source: `pulse.input({ title = "T", fields = { { key = "a-b", label = "A" } } })`,
			want:   "字母、数字、下划线",
		},
		{
			name:   "key 超过 64 字节",
			source: `pulse.input({ title = "T", fields = { { key = "` + longKey + `", label = "A" } } })`,
			want:   "64",
		},
		{
			name:   "key 重复",
			source: `pulse.input({ title = "T", fields = { { key = "a", label = "A" }, { key = "a", label = "B" } } })`,
			want:   "重复",
		},
		{
			name:   "缺少 label",
			source: `pulse.input({ title = "T", fields = { { key = "a" } } })`,
			want:   "label",
		},
		{
			name:   "label 为空",
			source: `pulse.input({ title = "T", fields = { { key = "a", label = " " } } })`,
			want:   "label",
		},
		{
			name:   "type 取值不认识",
			source: `pulse.input({ title = "T", fields = { { key = "a", label = "A", type = "number" } } })`,
			want:   "type",
		},
		{
			name:   "placeholder 类型不对",
			source: `pulse.input({ title = "T", fields = { { key = "a", label = "A", placeholder = 5 } } })`,
			want:   "placeholder",
		},
		{
			name:   "max_length 为 0",
			source: `pulse.input({ title = "T", fields = { { key = "a", label = "A", max_length = 0 } } })`,
			want:   "max_length",
		},
		{
			name:   "max_length 超过上限",
			source: `pulse.input({ title = "T", fields = { { key = "a", label = "A", max_length = 1025 } } })`,
			want:   "max_length",
		},
		{
			name:   "max_length 不是整数",
			source: `pulse.input({ title = "T", fields = { { key = "a", label = "A", max_length = 1.5 } } })`,
			want:   "max_length",
		},
		{
			name:   "max_length 不是数字",
			source: `pulse.input({ title = "T", fields = { { key = "a", label = "A", max_length = "6" } } })`,
			want:   "max_length",
		},
		{
			name:   "required 不是布尔值",
			source: `pulse.input({ title = "T", fields = { { key = "a", label = "A", required = "yes" } } })`,
			want:   "required",
		},
		{
			name:   "submit_label 类型不对",
			source: `pulse.input({ title = "T", submit_label = 1, fields = { { key = "a", label = "A" } } })`,
			want:   "submit_label",
		},
		{
			name:   "submit_label 为空",
			source: `pulse.input({ title = "T", submit_label = "  ", fields = { { key = "a", label = "A" } } })`,
			want:   "submit_label 不能为空",
		},
		{
			name:   "submit_label 不是 UTF-8",
			source: `pulse.input({ title = "T", submit_label = string.char(0xff), fields = { { key = "a", label = "A" } } })`,
			want:   "UTF-8",
		},
		{
			name:   "button 不是表",
			source: `pulse.input({ title = "T", fields = { { key = "a", label = "A", button = "x" } } })`,
			want:   "button",
		},
		{
			name:   "button 缺少 label",
			source: `pulse.input({ title = "T", fields = { { key = "a", label = "A", button = { on_click = function() end } } } })`,
			want:   "label",
		},
		{
			name:   "button label 为空",
			source: `pulse.input({ title = "T", fields = { { key = "a", label = "A", button = { label = "  ", on_click = function() end } } } })`,
			want:   "label",
		},
		{
			name:   "button label 类型不对",
			source: `pulse.input({ title = "T", fields = { { key = "a", label = "A", button = { label = 1, on_click = function() end } } } })`,
			want:   "label",
		},
		{
			name:   "button 缺少 on_click",
			source: `pulse.input({ title = "T", fields = { { key = "a", label = "A", button = { label = "获取验证码" } } } })`,
			want:   "on_click",
		},
		{
			name:   "button on_click 不是函数",
			source: `pulse.input({ title = "T", fields = { { key = "a", label = "A", button = { label = "获取验证码", on_click = "x" } } } })`,
			want:   "on_click",
		},
		{
			name:   "button cooldown_sec 为负数",
			source: `pulse.input({ title = "T", fields = { { key = "a", label = "A", button = { label = "获取验证码", on_click = function() end, cooldown_sec = -1 } } } })`,
			want:   "cooldown_sec",
		},
		{
			name:   "button cooldown_sec 超过上限",
			source: `pulse.input({ title = "T", fields = { { key = "a", label = "A", button = { label = "获取验证码", on_click = function() end, cooldown_sec = 3601 } } } })`,
			want:   "cooldown_sec",
		},
		{
			name:   "button cooldown_sec 不是整数",
			source: `pulse.input({ title = "T", fields = { { key = "a", label = "A", button = { label = "获取验证码", on_click = function() end, cooldown_sec = 1.5 } } } })`,
			want:   "cooldown_sec",
		},
		{
			name:   "button cooldown_sec 不是数字",
			source: `pulse.input({ title = "T", fields = { { key = "a", label = "A", button = { label = "获取验证码", on_click = function() end, cooldown_sec = "60" } } } })`,
			want:   "cooldown_sec",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			hook := func(req InputRequest) (<-chan map[string]string, error) {
				called = true
				return nil, fmt.Errorf("不应调用")
			}
			res, lines, _ := inputLua(t, "input-bad", context.Background(), tc.source, hook)
			if res.Status != StatusFailed {
				t.Fatalf("状态 = %s，期望 %s（日志 %v）", res.Status, StatusFailed, lines)
			}
			if !strings.Contains(res.Error, tc.want) {
				t.Errorf("错误信息 %q 未包含 %q", res.Error, tc.want)
			}
			if called {
				t.Error("spec 校验失败时不应把请求交给界面")
			}
		})
	}
}

func TestInputSpecAtLimits(t *testing.T) {
	keyAtLimit := strings.Repeat("k", maxInputKeyBytes)
	fieldEntries := make([]string, 0, maxInputFields)
	fieldEntries = append(fieldEntries, `{ key = "`+keyAtLimit+`", label = "最大长度", max_length = 1024 }`)
	for i := 1; i < maxInputFields; i++ {
		fieldEntries = append(fieldEntries, fmt.Sprintf(`{ key = "f%d", label = "字段%d", required = false, max_length = 1024 }`, i, i))
	}
	source := `local form = pulse.input({ title = "T", fields = { ` + strings.Join(fieldEntries, ", ") + ` } })
pulse.log(form.` + keyAtLimit + `)`
	var got InputSpec
	hook := func(req InputRequest) (<-chan map[string]string, error) {
		got = req.Spec
		reply := make(chan map[string]string, 1)
		reply <- map[string]string{keyAtLimit: "ok"}
		return reply, nil
	}
	res, lines, _ := inputLua(t, "input-limit", context.Background(), source, hook)
	if res.Status != StatusOK {
		t.Fatalf("状态 %s，错误 %s", res.Status, res.Error)
	}
	if len(got.Fields) != maxInputFields || got.Fields[0].MaxLength != maxInputMaxLength {
		t.Fatalf("边界 spec 解析不对: %+v", got.Fields)
	}
	if len(lines) != 1 || lines[0] != "out ok" {
		t.Fatalf("日志行 = %v，期望 [out ok]", lines)
	}
}

func TestInputButtonSpec(t *testing.T) {
	var got InputSpec
	hook := func(req InputRequest) (<-chan map[string]string, error) {
		got = req.Spec
		if req.Click == nil {
			t.Error("表单请求应提供按钮点击回调")
		}
		reply := make(chan map[string]string, 1)
		reply <- map[string]string{"phone": "13800000000", "code": "123456", "extra": "x"}
		return reply, nil
	}
	res, _, _ := inputLua(t, "input-button-spec", context.Background(), `
local form = pulse.input({
  title = "手机号登录",
  submit_label = "登录",
  fields = {
    { key = "phone", label = "手机号" },
    { key = "code", label = "验证码", button = { label = "获取验证码", cooldown_sec = 60, on_click = function() return "ok" end } },
    { key = "extra", label = "备注", required = false, button = { label = "其他", on_click = function() return nil end } },
  },
})
pulse.log(form.code)
`, hook)
	if res.Status != StatusOK {
		t.Fatalf("状态 %s，错误 %s", res.Status, res.Error)
	}
	if got.SubmitLabel != "登录" {
		t.Errorf("SubmitLabel = %q，期望 登录", got.SubmitLabel)
	}
	if len(got.Fields) != 3 {
		t.Fatalf("字段数 = %d，期望 3", len(got.Fields))
	}
	if got.Fields[0].Button != nil {
		t.Errorf("第一个字段不应带按钮: %+v", got.Fields[0].Button)
	}
	button := got.Fields[1].Button
	if button == nil || button.Label != "获取验证码" || button.CooldownSec != 60 {
		t.Errorf("第二个字段按钮 = %+v", button)
	}
	other := got.Fields[2].Button
	if other == nil || other.Label != "其他" || other.CooldownSec != 0 {
		t.Errorf("第三个字段按钮缺省冷却应为 0: %+v", other)
	}
}

func TestInputButtonClickCallback(t *testing.T) {
	source := `
local clicks = 0
local form = pulse.input({
  title = "手机号登录",
  submit_label = "登录",
  fields = {
    { key = "phone", label = "手机号", max_length = 11 },
    { key = "code", label = "验证码", max_length = 6, button = {
      label = "获取验证码",
      cooldown_sec = 60,
      on_click = function(values)
        clicks = clicks + 1
        pulse.log("click", tostring(values.phone), tostring(values.code))
        if values.phone == "bad" then
          error("手机号不正确")
        end
        if values.phone == "number" then
          return 123
        end
        if values.phone == "nil" then
          return nil
        end
        if values.phone == "missing" then
          return "code=" .. values.code .. ";phone=" .. values.phone
        end
        return "验证码已发送 " .. clicks
      end,
    } },
  },
})
pulse.log("submitted", form.phone, form.code)
`
	requests := make(chan InputRequest, 1)
	reply := make(chan map[string]string, 1)
	type outcome struct {
		res   Result
		lines []string
	}
	done := make(chan outcome, 1)
	go func() {
		res, lines, _ := inputLua(t, "input-button-click", context.Background(), source, func(req InputRequest) (<-chan map[string]string, error) {
			requests <- req
			return reply, nil
		})
		done <- outcome{res: res, lines: lines}
	}()
	var req InputRequest
	select {
	case req = <-requests:
	case <-time.After(time.Second):
		t.Fatal("没有收到输入请求")
	}
	if req.Click == nil {
		t.Fatal("输入请求应提供按钮点击回调")
	}

	// 超长值原样传给回调，不做提交校验
	message, err := req.Click("code", map[string]string{"phone": "13800000000", "code": "toolong"})
	if err != nil || message != "验证码已发送 1" {
		t.Fatalf("第一次回调 = (%q, %v)，期望成功提示", message, err)
	}
	// 回调抛错返回错误文案，等待继续
	if message, err := req.Click("code", map[string]string{"phone": "bad", "code": "1"}); err == nil || !strings.Contains(err.Error(), "手机号不正确") || message != "" {
		t.Fatalf("回调报错 = (%q, %v)，期望包含手机号不正确", message, err)
	}
	// 返回其他类型按失败处理
	if _, err := req.Click("code", map[string]string{"phone": "number"}); err == nil || !strings.Contains(err.Error(), "nil 或字符串") {
		t.Fatalf("返回数字应失败，得到 %v", err)
	}
	// 返回 nil 视为成功且无提示文案
	if message, err := req.Click("code", map[string]string{"phone": "nil"}); err != nil || message != "" {
		t.Fatalf("返回 nil = (%q, %v)，期望成功且无文案", message, err)
	}
	// 缺失字段按空串传入
	if message, err := req.Click("code", map[string]string{"phone": "missing"}); err != nil || message != "code=;phone=missing" {
		t.Fatalf("缺失字段值 = (%q, %v)", message, err)
	}
	// 没有按钮的字段拒绝点击
	if _, err := req.Click("phone", map[string]string{"phone": "138"}); err == nil || !strings.Contains(err.Error(), "没有可点击的按钮") {
		t.Fatalf("点击无按钮字段应失败，得到 %v", err)
	}
	// 再次成功回调证明等待与 Lua 状态仍可用
	if message, err := req.Click("code", map[string]string{"phone": "13800000000", "code": "123456"}); err != nil || message != "验证码已发送 6" {
		t.Fatalf("后续回调 = (%q, %v)，期望 验证码已发送 6", message, err)
	}

	reply <- map[string]string{"phone": "13800000000", "code": "123456"}
	select {
	case got := <-done:
		if got.res.Status != StatusOK {
			t.Fatalf("状态 %s，错误 %s", got.res.Status, got.res.Error)
		}
		joined := strings.Join(got.lines, "\n")
		if !strings.Contains(joined, "out click 13800000000 toolong") || !strings.Contains(joined, "out submitted 13800000000 123456") {
			t.Fatalf("日志行未包含回调与提交结果: %q", joined)
		}
	case <-time.After(time.Second):
		t.Fatal("提交后运行没有结束")
	}
}

func TestInputSpecRejectsUnknownKeys(t *testing.T) {
	cases := []struct {
		name   string
		source string
		wants  []string
	}{
		{
			name:   "spec 未知键",
			source: `pulse.input({ title = "T", max_len = 6, fields = { { key = "a", label = "A" } } })`,
			wants:  []string{`pulse.input 的 spec`, `未知字段 "max_len"`, "title、hint、submit_label、fields"},
		},
		{
			name:   "spec 非字符串键",
			source: `pulse.input({ title = "T", [1] = true, fields = { { key = "a", label = "A" } } })`,
			wants:  []string{`pulse.input 的 spec`, "字段名必须是字符串", "title、hint、submit_label、fields"},
		},
		{
			name:   "字段未知键",
			source: `pulse.input({ title = "T", fields = { { key = "code", label = "验证码", max_len = 6 } } })`,
			wants:  []string{`pulse.input 字段 "code"`, `未知字段 "max_len"`, "key、label、type、placeholder、max_length、required、button"},
		},
		{
			name:   "按钮未知键",
			source: `pulse.input({ title = "T", fields = { { key = "code", label = "验证码", button = { label = "获取验证码", cooldown = 60, on_click = function() end } } } })`,
			wants:  []string{`pulse.input 字段 "code" 的 button`, `未知字段 "cooldown"`, "label、cooldown_sec、on_click"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			hook := func(req InputRequest) (<-chan map[string]string, error) {
				called = true
				return nil, fmt.Errorf("不应调用")
			}
			res, _, _ := inputLua(t, "input-unknown-key", context.Background(), tc.source, hook)
			if res.Status != StatusFailed {
				t.Fatalf("状态 = %s，期望 %s", res.Status, StatusFailed)
			}
			if called {
				t.Error("未知键校验失败时不应把请求交给界面")
			}
			for _, want := range tc.wants {
				if !strings.Contains(res.Error, want) {
					t.Errorf("错误信息 %q 未包含 %q", res.Error, want)
				}
			}
		})
	}
}

func TestInputCanceledByContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	called := false
	hook := func(req InputRequest) (<-chan map[string]string, error) {
		called = true
		cancel()
		return make(chan map[string]string), nil
	}
	res, _, _ := inputLua(t, "input-cancel", ctx, `
pulse.input({ title = "T", fields = { { key = "code", label = "验证码" } } })
`, hook)
	if !called {
		t.Fatal("应把输入请求交给界面后再等待取消")
	}
	if res.Status != StatusCanceled {
		t.Fatalf("状态 = %s，期望 %s（错误 %q）", res.Status, StatusCanceled, res.Error)
	}
	if !strings.Contains(res.Error, "运行被取消") {
		t.Errorf("错误信息 = %q，期望包含运行被取消", res.Error)
	}
}

func TestInputTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	hook := func(req InputRequest) (<-chan map[string]string, error) {
		return make(chan map[string]string), nil
	}
	res, _, _ := inputLua(t, "input-timeout", ctx, `
pulse.input({ title = "T", fields = { { key = "code", label = "验证码" } } })
`, hook)
	if res.Status != StatusTimeout {
		t.Fatalf("状态 = %s，期望 %s（错误 %q）", res.Status, StatusTimeout, res.Error)
	}
	if !strings.Contains(res.Error, "运行超时") {
		t.Errorf("错误信息 = %q，期望包含运行超时", res.Error)
	}
}

func TestInputUnavailableWithoutHook(t *testing.T) {
	res, lines, _ := inputLua(t, "input-no-hook", context.Background(), `
pulse.input({ title = "T", fields = { { key = "code", label = "验证码" } } })
`, nil)
	if res.Status != StatusFailed {
		t.Fatalf("状态 = %s，期望 %s", res.Status, StatusFailed)
	}
	if !strings.Contains(res.Error, "没有接收输入的界面") {
		t.Errorf("错误信息 = %q，期望说明没有接收输入的界面", res.Error)
	}
	if len(lines) != 0 {
		t.Errorf("不应产生日志行，实际 %v", lines)
	}
}

func TestInputHookErrors(t *testing.T) {
	cases := []struct {
		name string
		hook InputHook
		want string
	}{
		{
			name: "hook 返回错误",
			hook: func(req InputRequest) (<-chan map[string]string, error) {
				return nil, fmt.Errorf("界面不可用")
			},
			want: "无法等待输入",
		},
		{
			name: "hook 没有返回通道",
			hook: func(req InputRequest) (<-chan map[string]string, error) {
				return nil, nil
			},
			want: "提交通道",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, _, _ := inputLua(t, "input-hook-err", context.Background(), `
pulse.input({ title = "T", fields = { { key = "code", label = "验证码" } } })
`, tc.hook)
			if res.Status != StatusFailed {
				t.Fatalf("状态 = %s，期望 %s", res.Status, StatusFailed)
			}
			if !strings.Contains(res.Error, tc.want) {
				t.Errorf("错误信息 %q 未包含 %q", res.Error, tc.want)
			}
		})
	}
}
