package luaexec

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	lua "github.com/yuin/gopher-lua"
)

// EventStream 是 pulse.emit 事件在 LineHook 里使用的流名。
// 事件不混进 out/err：普通输出是给人读的日志，事件是给界面用的结构化数据。
const EventStream = "ctl"

// EventQR 是当前唯一的事件类型：任务运行中要求用户扫码。
const EventQR = "qr"

// 二维码状态，语义对齐 OAuth 2.0 设备授权流程（RFC 8628）的等待阶段。
const (
	QRPending   = "pending"
	QRScanned   = "scanned"
	QRConfirmed = "confirmed"
	QRExpired   = "expired"
)

// maxQRValueBytes 是二维码内容的字节上限：二维码容量有限，超长内容扫不出来。
const maxQRValueBytes = 2048

// constant 是 pulse 表里一个常量的名字与取值：值就是线上字符串，名字供 Lua 侧取值。
type constant struct {
	Name  string
	Value string
}

// eventConstants 是 pulse.event 的全部取值。
var eventConstants = []constant{
	{"qr", EventQR},
}

// qrStatusConstants 是 pulse.qr_status 的全部取值，顺序就是提示串里的顺序。
var qrStatusConstants = []constant{
	{"pending", QRPending},
	{"scanned", QRScanned},
	{"confirmed", QRConfirmed},
	{"expired", QRExpired},
}

// readOnlyTable 装上 pulse 的常量表：表本身是空代理，值由 __index 提供，
// 任何写入都走 __newindex 报错。空表是必要的——Lua 只对「不存在的键」调 __newindex，
// 直接写进表里的键会被静默改掉，常量就不再是常量了。
func readOnlyTable(l *lua.LState, table string, constants []constant) *lua.LTable {
	tbl := l.NewTable()
	meta := l.NewTable()
	meta.RawSetString("__index", l.NewFunction(func(l *lua.LState) int {
		key := l.CheckString(2)
		for _, item := range constants {
			if item.Name == key {
				l.Push(lua.LString(item.Value))
				return 1
			}
		}
		l.RaiseError("%s 没有 %q，可用 %s", table, key, constantHint(table, constants))
		return 0
	}))
	meta.RawSetString("__newindex", l.NewFunction(func(l *lua.LState) int {
		l.RaiseError("%s 是只读常量表，不能改动", table)
		return 0
	}))
	l.SetMetatable(tbl, meta)
	return tbl
}

// constantHint 把常量拼成能直接照抄的提示串，例如
// "pulse.qr_status.pending / .scanned / .confirmed / .expired"。
func constantHint(table string, constants []constant) string {
	parts := make([]string, 0, len(constants))
	for i, item := range constants {
		if i == 0 {
			parts = append(parts, table+"."+item.Name)
			continue
		}
		parts = append(parts, "."+item.Name)
	}
	return strings.Join(parts, " / ")
}

// redactedEventLine 是事件行解析失败时的落盘替身：宁可丢掉整行，也不把二维码内容写进日志。
const redactedEventLine = `{"type":"ctl","redacted":true}`

// qrCall 是错误信息里的调用形式：写常量名而不是裸字符串，脚本可以直接照抄。
const qrCall = "pulse.emit(pulse.event.qr)"

// Event 是 ctl 流上的一行事件，编码成单行 JSON。
// Value 用指针区分「没有这个字段」与「空值」：只更新 status 的事件不带 value，
// 界面沿用上一次的二维码内容。
type Event struct {
	Type      string  `json:"type"`
	Value     *string `json:"value,omitempty"`
	Title     string  `json:"title,omitempty"`
	Hint      string  `json:"hint,omitempty"`
	Status    string  `json:"status,omitempty"`
	ExpiresIn int     `json:"expires_in,omitempty"`
	Close     bool    `json:"close,omitempty"`
}

// ParseEvent 解析 ctl 流的一行事件；格式不对时返回 false。
func ParseEvent(line string) (Event, bool) {
	var event Event
	if err := json.Unmarshal([]byte(line), &event); err != nil {
		return Event{}, false
	}
	if event.Type == "" {
		return Event{}, false
	}
	return event, true
}

// RedactEvent 把事件行里的 value 换成占位文本。
// 二维码内容通常是一次性登录凭据，落盘只保留「有二维码、多少字节」，
// title / hint / status / expires_in / close 原样保留。
func RedactEvent(line string) string {
	event, ok := ParseEvent(line)
	if !ok {
		return redactedEventLine
	}
	if event.Value == nil {
		return line
	}
	placeholder := fmt.Sprintf("<已隐藏 %d 字节>", len(*event.Value))
	event.Value = &placeholder
	raw, err := marshalEvent(event)
	if err != nil {
		return redactedEventLine
	}
	return string(raw)
}

// marshalEvent 把事件编码成单行 JSON。不转义 < > &：日志里的占位文本要能直接读。
func marshalEvent(event Event) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(event); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// luaEmit 实现 pulse.emit(kind, payload)，无返回值。
func (rt *taskRuntime) luaEmit(l *lua.LState) int {
	kind := l.CheckString(1)
	if kind == "" {
		l.RaiseError("pulse.emit 的 kind 不能为空，可用 %s", constantHint("pulse.event", eventConstants))
		return 0
	}
	payload, _ := l.Get(2).(*lua.LTable)
	switch kind {
	case EventQR:
		event, err := luaQREvent(payload)
		if err != nil {
			l.RaiseError("%s", err)
			return 0
		}
		rt.emitEvent(event)
	default:
		rt.emit("err", fmt.Sprintf("pulse.emit 不支持事件类型 %q（可用 %s），已忽略", kind, constantHint("pulse.event", eventConstants)))
	}
	return 0
}

// emitEvent 把事件编码成单行 JSON 写进 ctl 流。
func (rt *taskRuntime) emitEvent(event Event) {
	raw, err := marshalEvent(event)
	if err != nil {
		rt.emit("err", fmt.Sprintf("pulse.emit 编码 %s 事件失败: %s", event.Type, err))
		return
	}
	rt.emit(EventStream, string(raw))
}

// luaQREvent 校验 qr 事件的 payload；payload 不是表时按空表处理。
func luaQREvent(payload *lua.LTable) (Event, error) {
	if payload != nil && lua.LVAsBool(payload.RawGetString("close")) {
		return Event{Type: EventQR, Close: true}, nil
	}
	if payload == nil {
		return Event{}, fmt.Errorf("%s 需要 value；只更新状态时请带上 status", qrCall)
	}

	event := Event{Type: EventQR, Status: QRPending}
	value, hasValue, err := eventString(payload, "value")
	if err != nil {
		return Event{}, err
	}
	if hasValue {
		if err := checkQRValue(value); err != nil {
			return Event{}, err
		}
		event.Value = &value
	}

	event.Title, _, err = eventString(payload, "title")
	if err != nil {
		return Event{}, err
	}
	event.Hint, _, err = eventString(payload, "hint")
	if err != nil {
		return Event{}, err
	}

	status, hasStatus, err := eventString(payload, "status")
	if err != nil {
		return Event{}, err
	}
	if hasStatus {
		switch status {
		case QRPending, QRScanned, QRConfirmed, QRExpired:
			event.Status = status
		default:
			return Event{}, fmt.Errorf("%s 的 status 只能是 %s，收到 %q", qrCall, constantHint("pulse.qr_status", qrStatusConstants), status)
		}
	}

	event.ExpiresIn, err = eventExpires(payload)
	if err != nil {
		return Event{}, err
	}
	if event.Value == nil && !hasStatus {
		return Event{}, fmt.Errorf("%s 需要 value；只更新状态时请带上 status", qrCall)
	}
	return event, nil
}

// checkQRValue 校验二维码内容：非空、不超过上限、是合法的 UTF-8。
// 超长内容不截断——截断后的二维码扫出来是另一个东西。
func checkQRValue(value string) error {
	if value == "" {
		return fmt.Errorf("%s 的 payload.value 不能为空", qrCall)
	}
	if len(value) > maxQRValueBytes {
		return fmt.Errorf("%s 的 payload.value 超过 %d 字节（实际 %d 字节）", qrCall, maxQRValueBytes, len(value))
	}
	if !utf8.ValidString(value) {
		return fmt.Errorf("%s 的 payload.value 不是合法的 UTF-8 字符串", qrCall)
	}
	return nil
}

// eventString 读取事件表里的字符串字段：字段缺失时 has=false，类型不对直接报错。
func eventString(payload *lua.LTable, key string) (string, bool, error) {
	value := payload.RawGetString(key)
	if value == lua.LNil {
		return "", false, nil
	}
	text, ok := value.(lua.LString)
	if !ok {
		return "", false, fmt.Errorf("pulse.emit 事件的 %s 必须是字符串", key)
	}
	return string(text), true, nil
}

// eventExpires 读取 expires_in：可选的整数秒，缺省为 0（界面不展示倒计时）。
func eventExpires(payload *lua.LTable) (int, error) {
	value := payload.RawGetString("expires_in")
	if value == lua.LNil {
		return 0, nil
	}
	number, ok := value.(lua.LNumber)
	if !ok {
		return 0, fmt.Errorf("%s 的 expires_in 必须是正整数秒", qrCall)
	}
	seconds := float64(number)
	if seconds <= 0 || seconds != math.Trunc(seconds) {
		return 0, fmt.Errorf("%s 的 expires_in 必须是正整数秒，收到 %v", qrCall, seconds)
	}
	return int(seconds), nil
}
