package cron

import (
	"testing"
	"time"
)

func TestRuleCronGeneration(t *testing.T) {
	cases := []struct {
		name string
		rule Rule
		want string
	}{
		{"每分钟", Rule{Kind: KindEveryMinute}, "* * * * *"},
		{"每 N 分钟", Rule{Kind: KindEveryNMinutes, Interval: 5}, "*/5 * * * *"},
		{"每小时", Rule{Kind: KindHourly, Minute: 30}, "30 * * * *"},
		{"每小时第 0 分", Rule{Kind: KindHourly, Minute: 0}, "0 * * * *"},
		{"每天", Rule{Kind: KindDaily, Hour: 9, Minute: 0}, "0 9 * * *"},
		{"每周", Rule{Kind: KindWeekly, Hour: 9, Minute: 0, Weekdays: []time.Weekday{time.Monday, time.Wednesday}}, "0 9 * * 1,3"},
		{"每周去重并排序", Rule{Kind: KindWeekly, Hour: 8, Minute: 5, Weekdays: []time.Weekday{time.Friday, time.Monday, time.Friday}}, "5 8 * * 1,5"},
		{"每周日", Rule{Kind: KindWeekly, Hour: 23, Minute: 59, Weekdays: []time.Weekday{time.Sunday}}, "59 23 * * 0"},
		{"每月", Rule{Kind: KindMonthly, Day: 15, Hour: 9, Minute: 0}, "0 9 15 * *"},
		{"每月 31 号", Rule{Kind: KindMonthly, Day: 31, Hour: 0, Minute: 0}, "0 0 31 * *"},
		{"自定义 5 段", Rule{Kind: KindCustom, Expr: " 0 9 * * 1-5 "}, "0 9 * * 1-5"},
		{"自定义 6 段", Rule{Kind: KindCustom, Expr: "0 0 9 * * *"}, "0 0 9 * * *"},
	}
	for _, c := range cases {
		got, err := c.rule.Cron()
		if err != nil {
			t.Fatalf("%s: Cron() 返回错误: %v", c.name, err)
		}
		if got != c.want {
			t.Fatalf("%s: Cron() = %q，期望 %q", c.name, got, c.want)
		}
		if _, err := Parse(got); err != nil {
			t.Fatalf("%s: 生成的 %q 无法解析: %v", c.name, got, err)
		}
	}
}

func TestParseRuleRecognizes(t *testing.T) {
	cases := []struct {
		expr string
		want Rule
	}{
		{"* * * * *", Rule{Kind: KindEveryMinute}},
		{"*/5 * * * *", Rule{Kind: KindEveryNMinutes, Interval: 5}},
		{"0/15 * * * *", Rule{Kind: KindEveryNMinutes, Interval: 15}},
		{"0-59/10 * * * *", Rule{Kind: KindEveryNMinutes, Interval: 10}},
		{"0 * * * *", Rule{Kind: KindHourly, Minute: 0}},
		{"30 * * * *", Rule{Kind: KindHourly, Minute: 30}},
		{"0 9 * * *", Rule{Kind: KindDaily, Hour: 9, Minute: 0}},
		{"5 23 * * *", Rule{Kind: KindDaily, Hour: 23, Minute: 5}},
		{"0 9 * * 1,3", Rule{Kind: KindWeekly, Hour: 9, Minute: 0, Weekdays: []time.Weekday{time.Monday, time.Wednesday}}},
		{"0 9 * * 1-5", Rule{Kind: KindWeekly, Hour: 9, Minute: 0, Weekdays: []time.Weekday{time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday}}},
		{"0 9 * * 7", Rule{Kind: KindWeekly, Hour: 9, Minute: 0, Weekdays: []time.Weekday{time.Sunday}}},
		{"0 9 15 * *", Rule{Kind: KindMonthly, Day: 15, Hour: 9, Minute: 0}},
		{"0 0 31 * *", Rule{Kind: KindMonthly, Day: 31, Hour: 0, Minute: 0}},
		{"0 9 * * 0-6", Rule{Kind: KindDaily, Hour: 9, Minute: 0}},
	}
	for _, c := range cases {
		got := ParseRule(c.expr)
		if !sameRule(got, c.want) {
			t.Fatalf("ParseRule(%q) = %+v，期望 %+v", c.expr, got, c.want)
		}
	}
}

func TestParseRuleFallsBackToCustom(t *testing.T) {
	cases := []string{
		"",
		"不是 cron",
		"0 0 9 * * *",
		"*/5 * * * * *",
		"0 0 12 ? * ?",
		"0 9 1,15 * *",
		"0 9,18 * * *",
		"1,3 * * * *",
		"0 12 1 * 3",
		"0 0 0 1 1 *",
		"* 9 * * *",
		"0 0 9 1 *",
	}
	for _, expr := range cases {
		got := ParseRule(expr)
		if got.Kind != KindCustom {
			t.Fatalf("ParseRule(%q) = %+v，期望归为自定义", expr, got)
		}
		if got.Expr != expr {
			t.Fatalf("ParseRule(%q).Expr = %q，期望保留原文", expr, got.Expr)
		}
	}
}

func TestRuleRoundTrip(t *testing.T) {
	rules := []Rule{
		{Kind: KindEveryMinute},
		{Kind: KindEveryNMinutes, Interval: 5},
		{Kind: KindHourly, Minute: 30},
		{Kind: KindDaily, Hour: 9, Minute: 0},
		{Kind: KindWeekly, Hour: 9, Minute: 0, Weekdays: []time.Weekday{time.Monday, time.Wednesday}},
		{Kind: KindMonthly, Day: 31, Hour: 23, Minute: 59},
	}
	for _, rule := range rules {
		expr, err := rule.Cron()
		if err != nil {
			t.Fatalf("%+v: Cron() 返回错误: %v", rule, err)
		}
		back := ParseRule(expr)
		if !sameRule(back, rule) {
			t.Fatalf("%q 识别回 %+v，期望 %+v", expr, back, rule)
		}
		again, err := back.Cron()
		if err != nil {
			t.Fatalf("%q 识别后的规则 Cron() 返回错误: %v", expr, err)
		}
		if again != expr {
			t.Fatalf("%q 往返后变成 %q", expr, again)
		}
	}
}

func TestRuleValidate(t *testing.T) {
	valid := []Rule{
		{Kind: KindEveryMinute},
		{Kind: KindEveryNMinutes, Interval: 1},
		{Kind: KindEveryNMinutes, Interval: 59},
		{Kind: KindHourly, Minute: 0},
		{Kind: KindHourly, Minute: 59},
		{Kind: KindDaily, Hour: 0, Minute: 0},
		{Kind: KindDaily, Hour: 23, Minute: 59},
		{Kind: KindWeekly, Hour: 9, Minute: 0, Weekdays: []time.Weekday{time.Sunday}},
		{Kind: KindMonthly, Day: 1, Hour: 0, Minute: 0},
		{Kind: KindMonthly, Day: 31, Hour: 0, Minute: 0},
		{Kind: KindCustom, Expr: "0 0 9 * * *"},
	}
	for _, rule := range valid {
		if err := rule.Validate(); err != nil {
			t.Fatalf("%+v 应当通过校验: %v", rule, err)
		}
	}

	invalid := []Rule{
		{Kind: Kind("")},
		{Kind: Kind("unknown")},
		{Kind: KindEveryNMinutes, Interval: 0},
		{Kind: KindEveryNMinutes, Interval: 60},
		{Kind: KindHourly, Minute: -1},
		{Kind: KindHourly, Minute: 60},
		{Kind: KindDaily, Hour: 24, Minute: 0},
		{Kind: KindDaily, Hour: -1, Minute: 0},
		{Kind: KindDaily, Hour: 9, Minute: 60},
		{Kind: KindWeekly, Hour: 9, Minute: 0},
		{Kind: KindWeekly, Hour: 9, Minute: 0, Weekdays: []time.Weekday{time.Weekday(7)}},
		{Kind: KindMonthly, Day: 0, Hour: 0, Minute: 0},
		{Kind: KindMonthly, Day: 32, Hour: 0, Minute: 0},
		{Kind: KindCustom},
		{Kind: KindCustom, Expr: "   "},
		{Kind: KindCustom, Expr: "不是 cron"},
		{Kind: KindCustom, Expr: "0 0 0 30 2 *"},
	}
	for _, rule := range invalid {
		if err := rule.Validate(); err == nil {
			t.Fatalf("%+v 应当校验失败", rule)
		}
		if _, err := rule.Cron(); err == nil {
			t.Fatalf("%+v 的 Cron() 应当报错", rule)
		}
		if got := rule.Describe(); got != "" {
			t.Fatalf("%+v 的 Describe() = %q，期望空串", rule, got)
		}
	}
}

func TestRuleDescribe(t *testing.T) {
	cases := []struct {
		rule Rule
		want string
	}{
		{Rule{Kind: KindEveryMinute}, "每分钟"},
		{Rule{Kind: KindEveryNMinutes, Interval: 5}, "每 5 分钟"},
		{Rule{Kind: KindHourly, Minute: 30}, "每小时第 30 分"},
		{Rule{Kind: KindHourly, Minute: 0}, "每小时第 0 分"},
		{Rule{Kind: KindDaily, Hour: 9, Minute: 0}, "每天 09:00"},
		{Rule{Kind: KindDaily, Hour: 18, Minute: 5}, "每天 18:05"},
		{Rule{Kind: KindWeekly, Hour: 9, Minute: 0, Weekdays: []time.Weekday{time.Monday, time.Wednesday}}, "每周一、三 09:00"},
		{Rule{Kind: KindWeekly, Hour: 8, Minute: 30, Weekdays: []time.Weekday{time.Sunday}}, "每周日 08:30"},
		{Rule{Kind: KindMonthly, Day: 15, Hour: 9, Minute: 0}, "每月 15 日 09:00"},
		{Rule{Kind: KindMonthly, Day: 31, Hour: 0, Minute: 0}, "每月 31 日 00:00"},
		{Rule{Kind: KindCustom, Expr: " 0 */5 * * * * "}, "自定义 cron：0 */5 * * * *"},
	}
	for _, c := range cases {
		if got := c.rule.Describe(); got != c.want {
			t.Fatalf("%+v 的 Describe() = %q，期望 %q", c.rule, got, c.want)
		}
	}
}

func TestRuleNext(t *testing.T) {
	cases := []struct {
		name  string
		rule  Rule
		after string
		want  string
	}{
		{"每分钟", Rule{Kind: KindEveryMinute}, "2026-12-09 13:45:10", "2026-12-09 13:46:00"},
		{"每 5 分钟", Rule{Kind: KindEveryNMinutes, Interval: 5}, "2026-12-09 13:45:30", "2026-12-09 13:50:00"},
		{"每小时", Rule{Kind: KindHourly, Minute: 30}, "2026-12-09 13:45:00", "2026-12-09 14:30:00"},
		{"每天", Rule{Kind: KindDaily, Hour: 9, Minute: 0}, "2026-12-09 13:45:00", "2026-12-10 09:00:00"},
		{"每周一", Rule{Kind: KindWeekly, Hour: 8, Minute: 0, Weekdays: []time.Weekday{time.Monday}}, "2026-12-09 13:45:00", "2026-12-14 08:00:00"},
		{"每周一三当天命中", Rule{Kind: KindWeekly, Hour: 9, Minute: 0, Weekdays: []time.Weekday{time.Monday, time.Wednesday}}, "2026-12-09 08:00:00", "2026-12-09 09:00:00"},
		{"每月 31 号跳过小月", Rule{Kind: KindMonthly, Day: 31, Hour: 0, Minute: 0}, "2026-04-01 00:00:00", "2026-05-31 00:00:00"},
		{"自定义 6 段", Rule{Kind: KindCustom, Expr: "0 1 0 * * *"}, "2026-12-09 13:45:10", "2026-12-10 00:01:00"},
	}
	for _, c := range cases {
		got := c.rule.Next(at(t, "2006-01-02 15:04:05", c.after))
		want := at(t, "2006-01-02 15:04:05", c.want)
		if !got.Equal(want) {
			t.Fatalf("%s: Next = %v，期望 %v", c.name, got, want)
		}
		if got.Location() != time.Local {
			t.Fatalf("%s: Next 的时区 = %v，期望本机时区", c.name, got.Location())
		}
	}

	invalid := []Rule{
		{Kind: KindEveryNMinutes, Interval: 0},
		{Kind: KindWeekly, Hour: 9, Minute: 0},
		{Kind: KindCustom, Expr: "不是 cron"},
	}
	for _, rule := range invalid {
		if got := rule.Next(time.Now()); !got.IsZero() {
			t.Fatalf("%+v 的 Next = %v，期望零值", rule, got)
		}
	}
}

func sameRule(a, b Rule) bool {
	if a.Kind != b.Kind || a.Interval != b.Interval || a.Minute != b.Minute ||
		a.Hour != b.Hour || a.Day != b.Day || a.Expr != b.Expr {
		return false
	}
	if len(a.Weekdays) != len(b.Weekdays) {
		return false
	}
	for i := range a.Weekdays {
		if a.Weekdays[i] != b.Weekdays[i] {
			return false
		}
	}
	return true
}
