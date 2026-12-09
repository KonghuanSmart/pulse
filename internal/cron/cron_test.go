package cron

import (
	"testing"
	"time"
)

func mustParse(t *testing.T, expr string) *Schedule {
	t.Helper()
	s, err := Parse(expr)
	if err != nil {
		t.Fatalf("Parse(%q) 返回错误: %v", expr, err)
	}
	return s
}

func at(t *testing.T, layout, value string) time.Time {
	t.Helper()
	ts, err := time.ParseInLocation(layout, value, time.Local)
	if err != nil {
		t.Fatalf("构造时间 %q 失败: %v", value, err)
	}
	return ts
}

func TestNextBasic6Field(t *testing.T) {
	s := mustParse(t, "0 1 0 * * *")
	got := s.Next(at(t, "2006-01-02 15:04:05", "2026-12-09 13:45:10"))
	want := at(t, "2006-01-02 15:04:05", "2026-12-10 00:01:00")
	if !got.Equal(want) {
		t.Fatalf("Next = %v，期望 %v", got, want)
	}
}

func TestNext5FieldEqualsZeroSecond(t *testing.T) {
	got := mustParse(t, "30 2 * * *").Next(at(t, "2006-01-02 15:04:05", "2026-12-09 13:45:10"))
	want := at(t, "2006-01-02 15:04:05", "2026-12-10 02:30:00")
	if !got.Equal(want) {
		t.Fatalf("Next = %v，期望 %v", got, want)
	}
}

func TestNextIsStrictlyAfter(t *testing.T) {
	s := mustParse(t, "0 * * * * *")
	base := at(t, "2006-01-02 15:04:05", "2026-12-09 13:45:00")
	if got := s.Next(base); !got.Equal(base.Add(time.Minute)) {
		t.Fatalf("Next 没有严格取之后的值: %v", got)
	}
}

func TestNextCrossMonth(t *testing.T) {
	s := mustParse(t, "0 0 0 1 * *")
	got := s.Next(at(t, "2006-01-02 15:04:05", "2026-01-31 23:59:59"))
	want := at(t, "2006-01-02 15:04:05", "2026-02-01 00:00:00")
	if !got.Equal(want) {
		t.Fatalf("跨月 Next = %v，期望 %v", got, want)
	}
}

func TestNextCoversYearBoundary(t *testing.T) {
	s := mustParse(t, "0 0 0 1 1 *")
	got := s.Next(at(t, "2006-01-02 15:04:05", "2026-12-31 23:59:59"))
	want := at(t, "2006-01-02 15:04:05", "2027-01-01 00:00:00")
	if !got.Equal(want) {
		t.Fatalf("跨年 Next = %v，期望 %v", got, want)
	}
}

func TestNextLeapDay(t *testing.T) {
	s := mustParse(t, "0 0 0 29 2 *")
	from := at(t, "2006-01-02 15:04:05", "2024-03-01 00:00:00")
	got := s.Next(from)
	want := at(t, "2006-01-02 15:04:05", "2028-02-29 00:00:00")
	if !got.Equal(want) {
		t.Fatalf("闰年 Next = %v，期望 %v", got, want)
	}

	// 跨过 2100 这个非闰年，下一次闰日是 2104-02-29。
	got = s.Next(at(t, "2006-01-02 15:04:05", "2096-03-01 00:00:00"))
	want = at(t, "2006-01-02 15:04:05", "2104-02-29 00:00:00")
	if !got.Equal(want) {
		t.Fatalf("跨 2100 非闰年 Next = %v，期望 %v", got, want)
	}
}

func TestNextMonthEnd(t *testing.T) {
	s := mustParse(t, "0 0 0 31 * *")
	// 4 月没有 31 日，应跳到 5 月 31 日。
	got := s.Next(at(t, "2006-01-02 15:04:05", "2026-04-01 00:00:00"))
	want := at(t, "2006-01-02 15:04:05", "2026-05-31 00:00:00")
	if !got.Equal(want) {
		t.Fatalf("月末 Next = %v，期望 %v", got, want)
	}
}

func TestNextStepValues(t *testing.T) {
	s := mustParse(t, "*/15 * * * * *")
	base := at(t, "2006-01-02 15:04:05", "2026-12-09 13:45:00")
	want := at(t, "2006-01-02 15:04:05", "2026-12-09 13:45:15")
	if got := s.Next(base); !got.Equal(want) {
		t.Fatalf("秒位 */15 Next = %v，期望 %v", got, want)
	}

	// 分钟位每 15 分钟，13:45:30 之后落到 14:00:00。
	s = mustParse(t, "*/15 * * * *")
	base = at(t, "2006-01-02 15:04:05", "2026-12-09 13:45:30")
	want = at(t, "2006-01-02 15:04:05", "2026-12-09 14:00:00")
	if got := s.Next(base); !got.Equal(want) {
		t.Fatalf("分钟 */15 Next = %v，期望 %v", got, want)
	}

	// a/n：从 5 秒起每 20 秒。
	s = mustParse(t, "5/20 * * * * *")
	base = at(t, "2006-01-02 15:04:05", "2026-12-09 13:45:05")
	want = at(t, "2006-01-02 15:04:05", "2026-12-09 13:45:25")
	if got := s.Next(base); !got.Equal(want) {
		t.Fatalf("a/n Next = %v，期望 %v", got, want)
	}
}

func TestNextRangeAndList(t *testing.T) {
	// 9 点到 17 点之间每小时的 0/30 分。
	s := mustParse(t, "0 0,30 9-17 * * *")
	got := s.Next(at(t, "2006-01-02 15:04:05", "2026-12-09 08:10:00"))
	want := at(t, "2006-01-02 15:04:05", "2026-12-09 09:00:00")
	if !got.Equal(want) {
		t.Fatalf("区间+列表 Next = %v，期望 %v", got, want)
	}

	got = s.Next(at(t, "2006-01-02 15:04:05", "2026-12-09 09:00:00"))
	want = at(t, "2006-01-02 15:04:05", "2026-12-09 09:30:00")
	if !got.Equal(want) {
		t.Fatalf("区间+列表 Next = %v，期望 %v", got, want)
	}

	got = s.Next(at(t, "2006-01-02 15:04:05", "2026-12-09 18:00:00"))
	want = at(t, "2006-01-02 15:04:05", "2026-12-10 09:00:00")
	if !got.Equal(want) {
		t.Fatalf("越过区间后 Next = %v，期望 %v", got, want)
	}
}

func TestNextRangeWithStep(t *testing.T) {
	// 0-30 分之间每 10 分钟。
	s := mustParse(t, "0 0-30/10 * * * *")
	base := at(t, "2006-01-02 15:04:05", "2026-12-09 13:10:00")
	want := at(t, "2006-01-02 15:04:05", "2026-12-09 13:20:00")
	if got := s.Next(base); !got.Equal(want) {
		t.Fatalf("a-b/n Next = %v，期望 %v", got, want)
	}

	base = at(t, "2006-01-02 15:04:05", "2026-12-09 13:30:00")
	want = at(t, "2006-01-02 15:04:05", "2026-12-09 14:00:00")
	if got := s.Next(base); !got.Equal(want) {
		t.Fatalf("a-b/n 边界 Next = %v，期望 %v", got, want)
	}
}

func TestNextWeekday(t *testing.T) {
	// 2026-12-09 是周三，周一 8 点下一次是 2026-12-14。
	s := mustParse(t, "0 0 8 * * 1")
	got := s.Next(at(t, "2006-01-02 15:04:05", "2026-12-09 13:45:00"))
	want := at(t, "2006-01-02 15:04:05", "2026-12-14 08:00:00")
	if !got.Equal(want) {
		t.Fatalf("周一 Next = %v，期望 %v", got, want)
	}

	// 周字段 7 与 0 都表示周日，2026-12-13 是周日。
	for _, dow := range []string{"0", "7"} {
		s := mustParse(t, "0 0 8 * * "+dow)
		got := s.Next(at(t, "2006-01-02 15:04:05", "2026-12-09 13:45:00"))
		want := at(t, "2006-01-02 15:04:05", "2026-12-13 08:00:00")
		if !got.Equal(want) {
			t.Fatalf("周字段 %s Next = %v，期望 %v", dow, got, want)
		}
	}
}

func TestDayOfMonthOrDayOfWeek(t *testing.T) {
	// 13 号或周五都触发。2026-12-09 是周三，下一个匹配是 12-11（周五）。
	s := mustParse(t, "0 0 12 13 * 5")
	got := s.Next(at(t, "2006-01-02 15:04:05", "2026-12-09 13:45:00"))
	want := at(t, "2006-01-02 15:04:05", "2026-12-11 12:00:00")
	if !got.Equal(want) {
		t.Fatalf("DOM/DOW 任一匹配 Next = %v，期望 %v（任一匹配语义）", got, want)
	}

	// 只有周字段受限时，日字段必须是任一日期。
	s = mustParse(t, "0 0 12 * * 5")
	got = s.Next(at(t, "2006-01-02 15:04:05", "2026-12-09 13:45:00"))
	want = at(t, "2006-01-02 15:04:05", "2026-12-11 12:00:00")
	if !got.Equal(want) {
		t.Fatalf("仅周字段受限 Next = %v，期望 %v", got, want)
	}
}

func TestQuestionMarkEqualsStar(t *testing.T) {
	a := mustParse(t, "0 0 12 ? * ?")
	b := mustParse(t, "0 0 12 * * *")
	base := at(t, "2006-01-02 15:04:05", "2026-12-09 13:45:00")
	if !a.Next(base).Equal(b.Next(base)) {
		t.Fatalf("? 未等同 *: %v vs %v", a.Next(base), b.Next(base))
	}
}

func TestParseRejectsInvalid(t *testing.T) {
	cases := []string{
		"",
		"* * *",
		"* * * * * * *",
		"60 * * * * *",
		"* 60 * * * *",
		"* * 24 * * *",
		"* * * 0 * *",
		"* * * 32 * *",
		"* * * * 13 *",
		"* * * * * 8",
		"*/0 * * * * *",
		"*/a * * * * *",
		"5-1 * * * * *",
		"1,,2 * * * * *",
		"a * * * * *",
		"1- * * * * *",
		"-3 * * * * *",
	}
	for _, expr := range cases {
		if _, err := Parse(expr); err == nil {
			t.Fatalf("Parse(%q) 应当报错", expr)
		}
	}
}
