package luaexec

import (
	"strings"
	"testing"
)

func TestParseMeta(t *testing.T) {
	source := "\ufeff-- 每日签到脚本\r\n" +
		"-- @name 每日签到\r\n" +
		"-- 这一段是自由注释，会被忽略\r\n" +
		"-- @desc 请求示例站点并解析 JSON\r\n" +
		"--\r\n" +
		"-- @cron 0 1 0 * * *\r\n" +
		"-- @timeout 120\r\n" +
		"-- @param token label=\"Cookie\" type=text default=\"\" required=true secret\r\n" +
		"-- @param retry label=\"重试次数\" type=number default=3\r\n" +
		"-- @param mode label=\"模式\" type=select default=fast options=fast,slow\r\n" +
		"\r\n" +
		"-- 下面开始是脚本体\r\n" +
		"local pulse_task = true\r\n" +
		"-- @name 代码之后的注释，不再参与元数据解析\r\n"

	meta, err := ParseMeta("tasks/daily.lua", []byte(source))
	if err != nil {
		t.Fatalf("解析合法元数据失败: %v", err)
	}
	if meta.Name != "每日签到" {
		t.Errorf("name = %q，期望 %q", meta.Name, "每日签到")
	}
	if meta.Desc != "请求示例站点并解析 JSON" {
		t.Errorf("desc = %q", meta.Desc)
	}
	if meta.Cron != "0 1 0 * * *" {
		t.Errorf("cron = %q", meta.Cron)
	}
	if meta.TimeoutSec != 120 {
		t.Errorf("timeout = %d，期望 120", meta.TimeoutSec)
	}
	if len(meta.Params) != 3 {
		t.Fatalf("参数数量 = %d，期望 3", len(meta.Params))
	}

	token := meta.Params[0]
	if token.Key != "token" || token.Label != "Cookie" || token.Type != paramText || !token.Required || !token.Secret {
		t.Errorf("token 参数解析错误: %+v", token)
	}
	retry := meta.Params[1]
	if retry.Key != "retry" || retry.Type != paramNumber || retry.Default != "3" || retry.Required || retry.Secret {
		t.Errorf("retry 参数解析错误: %+v", retry)
	}
	mode := meta.Params[2]
	if mode.Type != paramSelect || mode.Default != "fast" || strings.Join(mode.Options, "|") != "fast|slow" {
		t.Errorf("mode 参数解析错误: %+v", mode)
	}
}

func TestParseMetaUnknownDirectiveIgnored(t *testing.T) {
	source := "-- @name 任务\n" +
		"-- @desc 带未知指令的任务\n" +
		"-- @crno */5 * * * * *\n" +
		"-- @cron */5 * * * * *\n" +
		"-- @timeout 60\n" +
		"-- @param token label=\"Cookie\"\n" +
		"print(1)\n"

	meta, err := ParseMeta("tasks/unknown.lua", []byte(source))
	if err != nil {
		t.Fatalf("未知指令不应导致解析失败: %v", err)
	}
	if meta.Name != "任务" {
		t.Errorf("name = %q，期望 %q", meta.Name, "任务")
	}
	if meta.Desc != "带未知指令的任务" {
		t.Errorf("desc = %q", meta.Desc)
	}
	if meta.Cron != "*/5 * * * * *" {
		t.Errorf("cron = %q", meta.Cron)
	}
	if meta.TimeoutSec != 60 {
		t.Errorf("timeout = %d，期望 60", meta.TimeoutSec)
	}
	if len(meta.Params) != 1 || meta.Params[0].Key != "token" || meta.Params[0].Label != "Cookie" {
		t.Errorf("param 解析错误: %+v", meta.Params)
	}
}

func TestParseMetaInvalid(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "缺少 name",
			src:  "-- @cron */5 * * * * *\nprint(1)\n",
			want: "缺少 @name",
		},
		{
			name: "缺少 cron",
			src:  "-- @name 只有名字\nprint(1)\n",
			want: "缺少 @cron",
		},
		{
			name: "重复声明",
			src:  "-- @name 任务\n-- @name 又一个\n-- @cron */5 * * * * *\n",
			want: "第 2 行: @name 与第 1 行的声明重复",
		},
		{
			name: "timeout 不是整数",
			src:  "-- @name 任务\n-- @cron */5 * * * * *\n-- @timeout 很快\n",
			want: "第 3 行: @timeout 要求非负整数秒",
		},
		{
			name: "timeout 为负数",
			src:  "-- @name 任务\n-- @cron */5 * * * * *\n-- @timeout -1\n",
			want: "第 3 行: @timeout 要求非负整数秒",
		},
		{
			name: "param 缺少 key",
			src:  "-- @name 任务\n-- @cron */5 * * * * *\n-- @param\n",
			want: "第 3 行: @param 缺少参数 key",
		},
		{
			name: "param 未知属性",
			src:  "-- @name 任务\n-- @cron */5 * * * * *\n-- @param token labl=\"x\"\n",
			want: "第 3 行: 参数 \"token\" 的未知属性 \"labl\"",
		},
		{
			name: "param 类型非法",
			src:  "-- @name 任务\n-- @cron */5 * * * * *\n-- @param token type=json\n",
			want: "第 3 行: 参数 \"token\" 的 type \"json\"",
		},
		{
			name: "select 缺少 options",
			src:  "-- @name 任务\n-- @cron */5 * * * * *\n-- @param mode type=select\n",
			want: "第 3 行: 参数 \"mode\" 是 select，必须给出 options",
		},
		{
			name: "param key 重复",
			src:  "-- @name 任务\n-- @cron */5 * * * * *\n-- @param a\n-- @param a type=number\n",
			want: "第 4 行: 参数 \"a\" 与第 3 行的声明重复",
		},
		{
			name: "required 不是布尔值",
			src:  "-- @name 任务\n-- @cron */5 * * * * *\n-- @param token required=也许\n",
			want: "第 3 行: 参数 \"token\" 的 required 取值 \"也许\" 不是布尔值",
		},
		{
			name: "引号未闭合",
			src:  "-- @name 任务\n-- @cron */5 * * * * *\n-- @param token label=\"未闭合\n",
			want: "第 3 行: @param 的双引号未闭合",
		},
		{
			name: "setup 带取值",
			src:  "-- @name 任务\n-- @cron */5 * * * * *\n-- @setup yes\n",
			want: "第 3 行: @setup 不需要取值",
		},
		{
			name: "setup 重复声明",
			src:  "-- @name 任务\n-- @cron */5 * * * * *\n-- @setup\n-- @setup\n",
			want: "第 4 行: @setup 与第 3 行的声明重复",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseMeta("tasks/bad.lua", []byte(tc.src))
			if err == nil {
				t.Fatalf("期望解析失败，实际成功")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("错误信息 %q 不含 %q", err.Error(), tc.want)
			}
			if !strings.Contains(err.Error(), "tasks/bad.lua") {
				t.Errorf("错误信息 %q 未包含文件路径", err.Error())
			}
		})
	}
}

func TestParseMetaSetupFlag(t *testing.T) {
	source := "\ufeff-- @name 任务\r\n-- @cron */5 * * * * *\r\n-- @setup\r\nprint(1)\r\n"
	meta, err := ParseMeta("tasks/setup.lua", []byte(source))
	if err != nil {
		t.Fatalf("解析 @setup 失败: %v", err)
	}
	if !meta.Setup {
		t.Errorf("meta.Setup = false，期望 true")
	}

	plain, err := ParseMeta("tasks/plain.lua", []byte("-- @name 任务\n-- @cron */5 * * * * *\nprint(1)\n"))
	if err != nil {
		t.Fatalf("解析普通脚本失败: %v", err)
	}
	if plain.Setup {
		t.Errorf("未声明 @setup 时 meta.Setup 应为 false")
	}
}

func TestScriptHasSetup(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name   string
		source string
		want   bool
	}{
		{
			name:   "头部声明",
			source: "\ufeff-- 注释\r\n\r\n-- @setup\r\npulse.run(function() end)\r\n",
			want:   true,
		},
		{
			name:   "未声明",
			source: "-- @name 任务\npulse.log(1)\n",
			want:   false,
		},
		{
			name:   "代码之后不算头部",
			source: "pulse.log(1)\n-- @setup\n",
			want:   false,
		},
		{
			name:   "普通注释里提到不算",
			source: "-- 说明：本脚本不用 @setup\npulse.log(1)\n",
			want:   false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeScript(t, dir, tc.name+".lua", tc.source)
			if got := ScriptHasSetup(path); got != tc.want {
				t.Errorf("ScriptHasSetup = %v，期望 %v", got, tc.want)
			}
		})
	}
	if ScriptHasSetup(dir + "/missing.lua") {
		t.Error("读不到脚本时 ScriptHasSetup 应返回 false")
	}
}
