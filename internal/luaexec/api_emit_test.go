package luaexec

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// eventLua 跑一段脚本，返回运行结果、普通日志行与 ctl 流上的事件行。
func eventLua(t *testing.T, taskID, source string) (Result, []string, []string) {
	t.Helper()
	dir := t.TempDir()
	path := writeScript(t, dir, taskID+".lua", source)
	manager := NewManager(dir, nil)
	events := make([]string, 0, 4)
	lines := make([]string, 0, 4)
	res := manager.Run(context.Background(), Request{
		TaskID:     taskID,
		ScriptPath: path,
		RunID:      "r-" + taskID,
		OnLine: func(stream, line string) {
			if stream == EventStream {
				events = append(events, line)
				return
			}
			lines = append(lines, stream+" "+line)
		},
	})
	return res, lines, events
}

// parseEvents 把事件行逐条解析成 Event。
func parseEvents(t *testing.T, lines []string) []Event {
	t.Helper()
	out := make([]Event, 0, len(lines))
	for _, line := range lines {
		event, ok := ParseEvent(line)
		if !ok {
			t.Fatalf("事件行 %q 不是合法的单行 JSON 事件", line)
		}
		out = append(out, event)
	}
	return out
}

func TestEmitQRUpdatesAndCloses(t *testing.T) {
	res, _, lines := eventLua(t, "qr-update", `
pulse.emit("qr", { value = "https://example.com/device?code=one", title = "扫码登录", hint = "用手机扫一扫", expires_in = 300 })
pulse.emit("qr", { value = "https://example.com/device?code=two" })
pulse.emit("qr", { status = "scanned" })
pulse.emit("qr", { status = "confirmed" })
pulse.emit("qr", { close = true })
`)
	if res.Status != StatusOK {
		t.Fatalf("状态 %s，错误 %s", res.Status, res.Error)
	}
	want := []string{
		`{"type":"qr","value":"https://example.com/device?code=one","title":"扫码登录","hint":"用手机扫一扫","status":"pending","expires_in":300}`,
		`{"type":"qr","value":"https://example.com/device?code=two","status":"pending"}`,
		`{"type":"qr","status":"scanned"}`,
		`{"type":"qr","status":"confirmed"}`,
		`{"type":"qr","close":true}`,
	}
	if len(lines) != len(want) {
		t.Fatalf("事件行 = %v，期望 %v", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Errorf("第 %d 条事件 = %q，期望 %q", i+1, lines[i], want[i])
		}
	}

	events := parseEvents(t, lines)
	if events[1].Value == nil || *events[1].Value != "https://example.com/device?code=two" {
		t.Errorf("第二条事件应带新的二维码内容，实际 %+v", events[1])
	}
	if events[1].ExpiresIn != 0 {
		t.Errorf("新一轮二维码没写 expires_in 时不应倒计时，实际 %d", events[1].ExpiresIn)
	}
	if events[2].Value != nil {
		t.Errorf("只更新状态的事件不应带 value，实际 %q", *events[2].Value)
	}
	if !events[4].Close {
		t.Errorf("收起事件应带 close，实际 %+v", events[4])
	}
}

func TestEmitQRValueValidation(t *testing.T) {
	longValue := strings.Repeat("a", maxQRValueBytes+1)
	cases := []struct {
		name   string
		source string
		want   string
	}{
		{
			name:   "缺少 payload",
			source: `pulse.emit("qr")`,
			want:   "value",
		},
		{
			name:   "payload 不是表",
			source: `pulse.emit("qr", "https://example.com")`,
			want:   "value",
		},
		{
			name:   "value 为空串",
			source: `pulse.emit("qr", { value = "" })`,
			want:   "不能为空",
		},
		{
			name:   "value 类型不对",
			source: `pulse.emit("qr", { value = 123 })`,
			want:   "必须是字符串",
		},
		{
			name:   "value 超过上限",
			source: `pulse.emit("qr", { value = "` + longValue + `" })`,
			want:   "2048",
		},
		{
			name:   "value 不是 UTF-8",
			source: `pulse.emit("qr", { value = string.char(0xff, 0xfe) })`,
			want:   "UTF-8",
		},
		{
			name:   "status 取值不认识",
			source: `pulse.emit("qr", { status = "waiting" })`,
			want:   "status",
		},
		{
			name:   "expires_in 不是正整数",
			source: `pulse.emit("qr", { value = "v", expires_in = 1.5 })`,
			want:   "expires_in",
		},
		{
			name:   "kind 为空",
			source: `pulse.emit("")`,
			want:   "kind",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, _, lines := eventLua(t, "qr-bad", tc.source)
			if res.Status != StatusFailed {
				t.Fatalf("状态 = %s，期望 %s（事件行 %v）", res.Status, StatusFailed, lines)
			}
			if !strings.Contains(res.Error, tc.want) {
				t.Errorf("错误信息 %q 未包含 %q", res.Error, tc.want)
			}
			if len(lines) != 0 {
				t.Errorf("校验失败时不应产生事件行，实际 %v", lines)
			}
		})
	}
}

func TestEmitQRValueAtLimit(t *testing.T) {
	value := strings.Repeat("a", maxQRValueBytes)
	res, _, lines := eventLua(t, "qr-limit", `pulse.emit("qr", { value = "`+value+`" })`)
	if res.Status != StatusOK {
		t.Fatalf("状态 %s，错误 %s", res.Status, res.Error)
	}
	events := parseEvents(t, lines)
	if len(events) != 1 || events[0].Value == nil || *events[0].Value != value {
		t.Fatalf("上限长度的 value 应原样发出，实际 %d 条事件", len(events))
	}
}

func TestEmitUnknownKindIgnored(t *testing.T) {
	res, lines, events := eventLua(t, "emit-unknown", `
pulse.emit("plan", { value = "x" })
pulse.log("done")
`)
	if res.Status != StatusOK {
		t.Fatalf("未知事件类型不应让运行失败，状态 %s，错误 %s", res.Status, res.Error)
	}
	if res.Error != "" {
		t.Errorf("未知事件类型不应写进运行错误，实际 %q", res.Error)
	}
	if len(events) != 0 {
		t.Errorf("未知事件类型不应产生事件行，实际 %v", events)
	}
	if len(lines) != 2 || lines[1] != "out done" {
		t.Fatalf("普通日志行 = %v，期望先一行说明日志、再一行 done", lines)
	}
	if !strings.HasPrefix(lines[0], "err ") {
		t.Errorf("这条说明应进错误流（pulse.warn 级别），实际 %q", lines[0])
	}
	if !strings.Contains(lines[0], "plan") || !strings.Contains(lines[0], "不支持") {
		t.Errorf("应写一行 warn 级别日志说明事件类型不被支持，实际 %q", lines[0])
	}
}

func TestEventConstants(t *testing.T) {
	res, lines, events := eventLua(t, "qr-const", `
assert(pulse.event.qr == "qr", "pulse.event.qr")
assert(pulse.qr_status.pending == "pending", "pending")
assert(pulse.qr_status.scanned == "scanned", "scanned")
assert(pulse.qr_status.confirmed == "confirmed", "confirmed")
assert(pulse.qr_status.expired == "expired", "expired")
pulse.emit(pulse.event.qr, { value = "v1", status = pulse.qr_status.pending })
`)
	if res.Status != StatusOK {
		t.Fatalf("状态 %s，错误 %s（日志 %v）", res.Status, res.Error, lines)
	}
	if len(events) != 1 {
		t.Fatalf("事件行 = %v，期望 1 条", events)
	}
	want := `{"type":"qr","value":"v1","status":"pending"}`
	if events[0] != want {
		t.Errorf("用常量 emit 的出线行 = %q，期望 %q", events[0], want)
	}
}

func TestConstantTablesReadOnly(t *testing.T) {
	cases := []struct {
		name   string
		source string
		want   string
	}{
		{
			name:   "改写已有状态常量",
			source: `pulse.qr_status.pending = "waiting"`,
			want:   "只读",
		},
		{
			name:   "新增状态常量",
			source: `pulse.qr_status.waiting = "waiting"`,
			want:   "只读",
		},
		{
			name:   "改写已有事件常量",
			source: `pulse.event.qr = "qr2"`,
			want:   "只读",
		},
		{
			name:   "新增事件常量",
			source: `pulse.event.plan = "plan"`,
			want:   "只读",
		},
		{
			name:   "读取不存在的常量",
			source: `pulse.log(pulse.qr_status.pendng)`,
			want:   "pulse.qr_status.pending / .scanned / .confirmed / .expired",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, _, events := eventLua(t, "qr-const-write", tc.source)
			if res.Status != StatusFailed {
				t.Fatalf("状态 = %s，期望 %s", res.Status, StatusFailed)
			}
			if !strings.Contains(res.Error, tc.want) {
				t.Errorf("错误信息 %q 未包含 %q", res.Error, tc.want)
			}
			if len(events) != 0 {
				t.Errorf("不应产生事件行，实际 %v", events)
			}
		})
	}
}

func TestEmitWithConstantsMatchesBareStrings(t *testing.T) {
	_, _, constants := eventLua(t, "qr-const-match", `
pulse.emit(pulse.event.qr, { value = "https://example.com/d?c=1", title = "扫码", hint = "提示", expires_in = 60, status = pulse.qr_status.scanned })
`)
	_, _, literals := eventLua(t, "qr-literal-match", `
pulse.emit("qr", { value = "https://example.com/d?c=1", title = "扫码", hint = "提示", expires_in = 60, status = "scanned" })
`)
	if len(constants) != 1 || len(literals) != 1 {
		t.Fatalf("常量 %v / 裸字符串 %v，期望各 1 条事件", constants, literals)
	}
	if constants[0] != literals[0] {
		t.Errorf("常量与裸字符串的出线行应完全一致:\n常量 %q\n字面 %q", constants[0], literals[0])
	}
}

func TestRedactEvent(t *testing.T) {
	value := "https://example.com/device?code=secret-token"
	line := fmt.Sprintf(`{"type":"qr","value":%q,"title":"扫码登录","hint":"用手机扫一扫","status":"pending","expires_in":300}`, value)
	redacted := RedactEvent(line)
	if strings.Contains(redacted, "secret-token") || strings.Contains(redacted, "https://example.com") {
		t.Fatalf("脱敏后仍包含二维码内容: %s", redacted)
	}
	event, ok := ParseEvent(redacted)
	if !ok {
		t.Fatalf("脱敏后的行不是合法事件: %s", redacted)
	}
	if event.Value == nil || *event.Value != fmt.Sprintf("<已隐藏 %d 字节>", len(value)) {
		t.Errorf("占位文本 = %v，期望带原值字节数", event.Value)
	}
	if event.Title != "扫码登录" || event.Hint != "用手机扫一扫" {
		t.Errorf("title/hint 应原样保留，实际 %q / %q", event.Title, event.Hint)
	}
	if event.Status != QRPending || event.ExpiresIn != 300 {
		t.Errorf("status/expires_in 应原样保留，实际 %q / %d", event.Status, event.ExpiresIn)
	}

	closeLine := `{"type":"qr","close":true}`
	if got := RedactEvent(closeLine); got != closeLine {
		t.Errorf("收起事件不需要脱敏，得到 %s", got)
	}

	broken := `{"type":"qr","value":"half`
	if got := RedactEvent(broken); strings.Contains(got, "half") {
		t.Errorf("解析失败时不应保留原文，得到 %s", got)
	}
}

func TestEventJSONSingleLine(t *testing.T) {
	res, _, lines := eventLua(t, "qr-multiline", `
pulse.emit("qr", { value = "line1\nline2\t\"quoted\"", title = "标题" })
`)
	if res.Status != StatusOK {
		t.Fatalf("状态 %s，错误 %s", res.Status, res.Error)
	}
	if len(lines) != 1 {
		t.Fatalf("事件行 = %v，期望 1 行", lines)
	}
	if strings.ContainsAny(lines[0], "\n\r") {
		t.Fatalf("事件必须编码成单行，实际 %q", lines[0])
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &decoded); err != nil {
		t.Fatalf("事件行不是合法 JSON: %v", err)
	}
	if decoded["value"] != "line1\nline2\t\"quoted\"" {
		t.Errorf("value 转义后应能还原，实际 %v", decoded["value"])
	}
}
