package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"pulse/internal/luaexec"
)

func inputTestSpec() luaexec.InputSpec {
	return luaexec.InputSpec{
		Title: "手机号登录",
		Hint:  "验证码已发送",
		Fields: []luaexec.InputField{
			{Key: "code", Label: "验证码", Type: luaexec.InputTypeText, MaxLength: 6, Required: true},
			{Key: "note", Label: "备注", Type: luaexec.InputTypeText, MaxLength: 3, Required: false},
		},
	}
}

func TestActiveRunInputSubmitValidation(t *testing.T) {
	run := &ActiveRun{TaskID: "task-1", RunID: "run-1"}
	reply, err := run.onInput(luaexec.InputRequest{RequestID: "req-1", Spec: inputTestSpec()})
	if err != nil {
		t.Fatalf("登记输入请求失败: %v", err)
	}
	row := run.Input()
	if row == nil {
		t.Fatal("待提交表单应出现在 Input() 里")
	}
	if row.RequestID != "req-1" || row.Title != "手机号登录" || row.Hint != "验证码已发送" || len(row.Fields) != 2 {
		t.Errorf("RunInputRow = %+v", row)
	}
	if row.Fields[0].Key != "code" || row.Fields[0].MaxLength != 6 || !row.Fields[0].Required {
		t.Errorf("第一个字段 = %+v", row.Fields[0])
	}
	if row.Fields[1].Required || row.Fields[1].MaxLength != 3 {
		t.Errorf("第二个字段 = %+v", row.Fields[1])
	}

	if _, err := run.onInput(luaexec.InputRequest{RequestID: "req-2", Spec: inputTestSpec()}); err == nil {
		t.Error("同一运行已有待提交表单时，新的输入请求应被拒绝")
	}
	if err := run.submitInput("other", map[string]string{"code": "123456"}); err == nil || !strings.Contains(err.Error(), "过期") {
		t.Errorf("错误请求 id 应被拒绝，得到 %v", err)
	}
	if err := run.submitInput("req-1", map[string]string{"code": ""}); err == nil || !strings.Contains(err.Error(), "验证码 不能为空") {
		t.Errorf("必填为空应被拒绝，得到 %v", err)
	}
	if err := run.submitInput("req-1", map[string]string{"code": "1234567"}); err == nil || !strings.Contains(err.Error(), "不能超过 6 个字符") {
		t.Errorf("超过 max_length 应被拒绝，得到 %v", err)
	}
	if err := run.submitInput("req-1", map[string]string{"code": "123456", "note": "验证码验"}); err == nil || !strings.Contains(err.Error(), "不能超过 3 个字符") {
		t.Errorf("按 rune 计的超长输入应被拒绝，得到 %v", err)
	}
	if run.Input() == nil {
		t.Fatal("校验失败后应保留待提交表单")
	}

	if err := run.submitInput("req-1", map[string]string{"code": "验证码验", "extra": "ignored"}); err != nil {
		t.Fatalf("合法提交被拒绝: %v", err)
	}
	if run.Input() != nil {
		t.Error("提交成功后应清空待提交表单")
	}
	select {
	case values := <-reply:
		if values["code"] != "验证码验" {
			t.Errorf("提交值 code = %q", values["code"])
		}
		if value, ok := values["note"]; !ok || value != "" {
			t.Errorf("未填的可选字段应为空串，实际 %q 存在=%v", value, ok)
		}
		if _, ok := values["extra"]; ok {
			t.Error("spec 未声明的字段不应交回脚本")
		}
	default:
		t.Fatal("提交成功后应把值交给 luaexec")
	}

	if err := run.submitInput("req-1", map[string]string{"code": "123456"}); err == nil {
		t.Error("表单提交后重复提交应被拒绝")
	}
}

func TestCoreSubmitInputChecksRunAndTask(t *testing.T) {
	run := &ActiveRun{TaskID: "task-1", RunID: "run-1"}
	if _, err := run.onInput(luaexec.InputRequest{RequestID: "req-1", Spec: inputTestSpec()}); err != nil {
		t.Fatalf("登记输入请求失败: %v", err)
	}
	core := &Core{active: map[string]*ActiveRun{"run-1": run}}
	if err := core.SubmitInput("task-1", "missing", "req-1", map[string]string{"code": "123456"}); err == nil {
		t.Error("运行不存在时应拒绝提交")
	}
	if err := core.SubmitInput("task-2", "run-1", "req-1", map[string]string{"code": "123456"}); err == nil {
		t.Error("任务与运行不匹配时应拒绝提交")
	}
	if err := core.SubmitInput("task-1", "run-1", "req-1", map[string]string{"code": "123456"}); err != nil {
		t.Errorf("任务与运行匹配的合法提交被拒绝: %v", err)
	}
}

func inputButtonTestSpec(cooldownSec int) luaexec.InputSpec {
	return luaexec.InputSpec{
		Title:       "手机号登录",
		Hint:        "验证码已发送",
		SubmitLabel: "登录",
		Fields: []luaexec.InputField{
			{Key: "phone", Label: "手机号", Type: luaexec.InputTypeText, MaxLength: 11, Required: true},
			{Key: "code", Label: "验证码", Type: luaexec.InputTypeText, MaxLength: 6, Required: true,
				Button: &luaexec.InputButton{Label: "获取验证码", CooldownSec: cooldownSec}},
		},
	}
}

func TestInputButtonRowAndClickCooldown(t *testing.T) {
	run := &ActiveRun{TaskID: "task-1", RunID: "run-1"}
	var calls int32
	var gotField string
	var gotValues map[string]string
	click := func(fieldKey string, values map[string]string) (string, error) {
		atomic.AddInt32(&calls, 1)
		gotField, gotValues = fieldKey, values
		if fieldKey != "code" {
			return "", nil
		}
		return "验证码已发送", nil
	}
	if _, err := run.onInput(luaexec.InputRequest{RequestID: "req-1", Spec: inputButtonTestSpec(60), Click: click}); err != nil {
		t.Fatalf("登记输入请求失败: %v", err)
	}
	row := run.Input()
	if row == nil || row.SubmitLabel != "登录" || row.Title != "手机号登录" {
		t.Fatalf("RunInputRow = %+v", row)
	}
	if len(row.Fields) != 2 || row.Fields[0].Button != nil {
		t.Fatalf("字段行 = %+v", row.Fields)
	}
	button := row.Fields[1].Button
	if button == nil || button.Label != "获取验证码" || button.CooldownSec != 60 || button.CooldownEndsMs != 0 || button.Sending {
		t.Fatalf("初始按钮行 = %+v", button)
	}

	values := map[string]string{"phone": "13800000000"}
	result, err := run.clickInput("req-1", "code", values)
	if err != nil {
		t.Fatalf("点击回调被拒绝: %v", err)
	}
	if atomic.LoadInt32(&calls) != 1 || gotField != "code" {
		t.Errorf("回调调用次数 = %d，字段 = %q", calls, gotField)
	}
	if gotValues["phone"] != "13800000000" {
		t.Errorf("回调收到的值 = %+v", gotValues)
	}
	if result.Message != "验证码已发送" {
		t.Errorf("回调提示 = %q", result.Message)
	}
	now := time.Now().UnixMilli()
	if result.CooldownEndsMs <= now || result.CooldownEndsMs > now+61_000 {
		t.Errorf("冷却截止 = %d，当前 %d", result.CooldownEndsMs, now)
	}
	row = run.Input()
	if row.Fields[1].Button.CooldownEndsMs != result.CooldownEndsMs || row.Fields[1].Button.Sending {
		t.Errorf("冷却中的按钮行 = %+v", row.Fields[1].Button)
	}

	if _, err := run.clickInput("req-1", "code", values); err == nil || !strings.Contains(err.Error(), "冷却") {
		t.Errorf("冷却中重复点击应被拒绝，得到 %v", err)
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Error("冷却中不应再执行回调")
	}

	// 冷却过期后按钮恢复可点
	run.mu.Lock()
	run.input.cooldowns["code"] = time.Now().Add(-time.Second).UnixMilli()
	run.mu.Unlock()
	if row := run.Input(); row.Fields[1].Button.CooldownEndsMs != 0 {
		t.Errorf("过期冷却仍显示截止: %+v", row.Fields[1].Button)
	}
	if _, err := run.clickInput("req-1", "code", values); err != nil {
		t.Fatalf("冷却过期后点击被拒绝: %v", err)
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Errorf("冷却过期后回调次数 = %d，期望 2", calls)
	}

	// 提交仍按原规则校验并清除表单；下一次请求不继承冷却
	if err := run.submitInput("req-1", map[string]string{"phone": "13800000000", "code": ""}); err == nil || !strings.Contains(err.Error(), "不能为空") {
		t.Errorf("提交校验应保留原规则，得到 %v", err)
	}
	if err := run.submitInput("req-1", map[string]string{"phone": "13800000000", "code": "123456"}); err != nil {
		t.Fatalf("合法提交被拒绝: %v", err)
	}
	if run.Input() != nil {
		t.Error("提交成功后应清空表单")
	}
	if _, err := run.onInput(luaexec.InputRequest{RequestID: "req-2", Spec: inputButtonTestSpec(60), Click: click}); err != nil {
		t.Fatalf("登记下一次输入请求失败: %v", err)
	}
	next := run.Input()
	if next == nil || next.RequestID != "req-2" || next.Fields[1].Button.CooldownEndsMs != 0 {
		t.Errorf("下一次请求的按钮应无冷却: %+v", next)
	}
}

func TestInputButtonClickFailureNoCooldown(t *testing.T) {
	run := &ActiveRun{TaskID: "task-1", RunID: "run-1"}
	var calls int32
	click := func(fieldKey string, values map[string]string) (string, error) {
		if atomic.AddInt32(&calls, 1) == 1 {
			return "", errString("手机号不正确")
		}
		return "验证码已发送", nil
	}
	if _, err := run.onInput(luaexec.InputRequest{RequestID: "req-1", Spec: inputButtonTestSpec(60), Click: click}); err != nil {
		t.Fatalf("登记输入请求失败: %v", err)
	}
	if _, err := run.clickInput("req-1", "code", map[string]string{"phone": "bad"}); err == nil || !strings.Contains(err.Error(), "手机号不正确") {
		t.Fatalf("失败回调应返回错误，得到 %v", err)
	}
	row := run.Input()
	if row == nil || row.Fields[1].Button.Sending || row.Fields[1].Button.CooldownEndsMs != 0 {
		t.Fatalf("失败后按钮应恢复且不冷却: %+v", row)
	}
	result, err := run.clickInput("req-1", "code", map[string]string{"phone": "13800000000"})
	if err != nil || result.Message != "验证码已发送" || result.CooldownEndsMs == 0 {
		t.Fatalf("失败后重试 = (%+v, %v)", result, err)
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Errorf("回调次数 = %d，期望 2", calls)
	}

	// cooldown_sec = 0 时成功也不冷却
	run2 := &ActiveRun{TaskID: "task-2", RunID: "run-2"}
	clickOK := func(fieldKey string, values map[string]string) (string, error) { return "已发送", nil }
	if _, err := run2.onInput(luaexec.InputRequest{RequestID: "req-1", Spec: inputButtonTestSpec(0), Click: clickOK}); err != nil {
		t.Fatalf("登记输入请求失败: %v", err)
	}
	res, err := run2.clickInput("req-1", "code", nil)
	if err != nil || res.Message != "已发送" || res.CooldownEndsMs != 0 {
		t.Fatalf("无冷却按钮结果 = (%+v, %v)", res, err)
	}
	if row := run2.Input(); row.Fields[1].Button.CooldownEndsMs != 0 {
		t.Errorf("cooldown_sec = 0 不应记录冷却: %+v", row.Fields[1].Button)
	}
	if _, err := run2.clickInput("req-1", "code", nil); err != nil {
		t.Fatalf("无冷却按钮应可再点: %v", err)
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func TestInputButtonClickRejectsConcurrentAndSubmit(t *testing.T) {
	run := &ActiveRun{TaskID: "task-1", RunID: "run-1"}
	var calls int32
	entered := make(chan struct{})
	release := make(chan struct{})
	click := func(fieldKey string, values map[string]string) (string, error) {
		atomic.AddInt32(&calls, 1)
		close(entered)
		<-release
		return "验证码已发送", nil
	}
	if _, err := run.onInput(luaexec.InputRequest{RequestID: "req-1", Spec: inputButtonTestSpec(60), Click: click}); err != nil {
		t.Fatalf("登记输入请求失败: %v", err)
	}

	type outcome struct {
		res InputButtonResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := run.clickInput("req-1", "code", map[string]string{"phone": "13800000000"})
		done <- outcome{res: res, err: err}
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("回调没有开始")
	}
	row := run.Input()
	if row == nil || row.Fields[1].Button == nil || !row.Fields[1].Button.Sending {
		t.Fatalf("执行中按钮行应显示发送中: %+v", row)
	}
	if _, err := run.clickInput("req-1", "code", nil); err == nil || !strings.Contains(err.Error(), "执行中") {
		t.Errorf("重复点击应被拒绝，得到 %v", err)
	}
	if err := run.submitInput("req-1", map[string]string{"phone": "138", "code": "123456"}); err == nil || !strings.Contains(err.Error(), "处理中") {
		t.Errorf("执行中提交应被拒绝，得到 %v", err)
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Errorf("并发点击不应进入回调多次，实际 %d", calls)
	}
	close(release)
	select {
	case got := <-done:
		if got.err != nil || got.res.Message != "验证码已发送" {
			t.Fatalf("首次点击结果 = (%+v, %v)", got.res, got.err)
		}
	case <-time.After(time.Second):
		t.Fatal("首次点击没有返回")
	}
	if row := run.Input(); row.Fields[1].Button.Sending {
		t.Errorf("回调结束后应清除发送中: %+v", row.Fields[1].Button)
	}
}

func TestInputButtonCallbackCannotOpenNestedInput(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "app.lua")
	source := `
local form = pulse.input({
  title = "登录",
  fields = {
    { key = "phone", label = "手机号" },
    { key = "code", label = "验证码", button = {
      label = "获取验证码",
      on_click = function(values)
        local ok, err = pcall(function()
          pulse.input({ title = "嵌套", fields = { { key = "x", label = "X" } } })
        end)
        if ok then return "nested-allowed" end
        return tostring(err)
      end,
    } },
  },
})
pulse.log("submitted", form.phone, form.code)
`
	if err := os.WriteFile(script, []byte(source), 0o644); err != nil {
		t.Fatalf("写入脚本失败: %v", err)
	}
	run := &ActiveRun{TaskID: "task-1", RunID: "run-1"}
	reqCh := make(chan luaexec.InputRequest, 1)
	done := make(chan luaexec.Result, 1)
	manager := luaexec.NewManager(dir, nil)
	go func() {
		done <- manager.Run(context.Background(), luaexec.Request{
			TaskID:     "task-1",
			ScriptPath: script,
			RunID:      "run-1",
			OnInput: func(req luaexec.InputRequest) (<-chan map[string]string, error) {
				reply, err := run.onInput(req)
				if err == nil {
					reqCh <- req
				}
				return reply, err
			},
		})
	}()
	var req luaexec.InputRequest
	select {
	case req = <-reqCh:
	case <-time.After(time.Second):
		t.Fatal("没有收到输入请求")
	}
	result, err := run.clickInput(req.RequestID, "code", map[string]string{"phone": "13800000000"})
	if err != nil {
		t.Fatalf("按钮回调执行失败: %v", err)
	}
	if result.Message == "nested-allowed" || !strings.Contains(result.Message, "上一次表单输入还没有提交") {
		t.Fatalf("回调内嵌套输入应被拒绝，得到 %q", result.Message)
	}
	if err := run.submitInput(req.RequestID, map[string]string{"phone": "138", "code": "123456"}); err != nil {
		t.Fatalf("提交失败: %v", err)
	}
	select {
	case res := <-done:
		if res.Status != luaexec.StatusOK {
			t.Fatalf("状态 %s，错误 %s", res.Status, res.Error)
		}
	case <-time.After(time.Second):
		t.Fatal("运行没有结束")
	}
}

func TestClickInputRejectsMissingHookAndWrongTargets(t *testing.T) {
	run := &ActiveRun{TaskID: "task-1", RunID: "run-1"}
	if _, err := run.onInput(luaexec.InputRequest{RequestID: "req-1", Spec: inputButtonTestSpec(60)}); err != nil {
		t.Fatalf("登记输入请求失败: %v", err)
	}
	if _, err := run.clickInput("req-1", "code", nil); err == nil || !strings.Contains(err.Error(), "不支持按钮") {
		t.Errorf("没有点击回调时应拒绝，得到 %v", err)
	}
	click := func(fieldKey string, values map[string]string) (string, error) { return "ok", nil }
	run2 := &ActiveRun{TaskID: "task-1", RunID: "run-2"}
	if _, err := run2.onInput(luaexec.InputRequest{RequestID: "req-1", Spec: inputButtonTestSpec(60), Click: click}); err != nil {
		t.Fatalf("登记输入请求失败: %v", err)
	}
	if _, err := run2.clickInput("other", "code", nil); err == nil || !strings.Contains(err.Error(), "过期") {
		t.Errorf("错误请求 id 应被拒绝，得到 %v", err)
	}
	if _, err := run2.clickInput("req-1", "phone", nil); err == nil || !strings.Contains(err.Error(), "没有可点击的按钮") {
		t.Errorf("没有按钮的字段应被拒绝，得到 %v", err)
	}
	core := &Core{active: map[string]*ActiveRun{"run-1": run2}}
	if _, err := core.ClickInputButton("task-1", "missing", "req-1", "code", nil); err == nil || !strings.Contains(err.Error(), "运行已结束") {
		t.Errorf("运行不存在时应拒绝，得到 %v", err)
	}
	if _, err := core.ClickInputButton("task-2", "run-1", "req-1", "code", nil); err == nil || !strings.Contains(err.Error(), "不匹配") {
		t.Errorf("任务不匹配时应拒绝，得到 %v", err)
	}
	if res, err := core.ClickInputButton("task-1", "run-1", "req-1", "code", nil); err != nil || res.Message != "ok" {
		t.Errorf("合法点击应成功，得到 (%+v, %v)", res, err)
	}
	delete(core.active, "run-1")
	if _, err := core.ClickInputButton("task-1", "run-1", "req-1", "code", nil); err == nil || !strings.Contains(err.Error(), "运行已结束") {
		t.Errorf("运行结束后点击应被拒绝，得到 %v", err)
	}
}
