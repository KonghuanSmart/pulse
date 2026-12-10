// Package cron 解析 5 段或 6 段 cron 表达式，并按本地时间计算下一次触发时刻。
//
// 支持语法：`*`、`*/n`、`a`、`a-b`、`a-b/n`、`a/n`、逗号列表；`?` 等同 `*`。
// 周字段的 0 与 7 都表示周日。日字段与周字段同时受限时按 Vixie cron 语义取「任一匹配」。
package cron

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// searchYears 是 Next 向后搜索的年数上限。最长的合法表达式是「2 月 29 日」，
// 闰年间隔最多 8 年（例如 2096 到 2104，1900 与 2100 不是闰年），这里留出余量。
const searchYears = 9

// Schedule 是解析后的 cron 表达式，按字段保存位掩码。
type Schedule struct {
	expr string

	second uint64
	minute uint64
	hour   uint64
	day    uint64
	month  uint64
	week   uint64

	dayRestricted  bool
	weekRestricted bool
}

var fieldSpecs = []struct {
	label    string
	min, max int
}{
	{"秒", 0, 59},
	{"分", 0, 59},
	{"时", 0, 23},
	{"日", 1, 31},
	{"月", 1, 12},
	{"周", 0, 7},
}

// Parse 解析 cron 表达式。5 段表达式等价于在秒位补 0。
func Parse(expr string) (*Schedule, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	var secField string
	switch len(fields) {
	case 5:
		secField = "0"
	case 6:
		secField = fields[0]
		fields = fields[1:]
	default:
		return nil, fmt.Errorf("cron 表达式 %q 需要 5 段（分 时 日 月 周）或 6 段（秒 分 时 日 月 周），实际 %d 段", expr, len(fields))
	}
	all := append([]string{secField}, fields...)

	bits := make([]uint64, len(all))
	for i, spec := range fieldSpecs {
		v, err := parseField(all[i], spec.min, spec.max)
		if err != nil {
			return nil, fmt.Errorf("cron 表达式 %q 的%s字段 %q: %w", expr, spec.label, all[i], err)
		}
		bits[i] = v
	}

	s := &Schedule{
		expr:   expr,
		second: bits[0],
		minute: bits[1],
		hour:   bits[2],
		day:    bits[3],
		month:  bits[4],
		week:   bits[5],
	}
	// 周字段允许 7 表示周日，统一归一到位 0。
	if s.week&(1<<7) != 0 {
		s.week &^= 1 << 7
		s.week |= 1
	}
	s.dayRestricted = s.day != mask(1, 31)
	s.weekRestricted = s.week != mask(0, 6)
	return s, nil
}

// String 返回原始表达式。
func (s *Schedule) String() string { return s.expr }

// Next 返回严格晚于 after 的下一次触发时刻，保留 after 的时区。
// 找不到时返回零值（合法表达式不会发生）。
func (s *Schedule) Next(after time.Time) time.Time {
	loc := after.Location()
	t := after.Truncate(time.Second).Add(time.Second)
	limit := t.AddDate(searchYears, 0, 0)

	for t.Before(limit) {
		if s.month&bit(uint(t.Month())) == 0 {
			// 跳到下个月 1 日 0 点。
			t = time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, loc).AddDate(0, 1, 0)
			continue
		}
		if !s.dayMatches(t) {
			t = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, 1)
			continue
		}
		if s.hour&bit(uint(t.Hour())) == 0 {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, loc).Add(time.Hour)
			continue
		}
		if s.minute&bit(uint(t.Minute())) == 0 {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, loc).Add(time.Minute)
			continue
		}
		if s.second&bit(uint(t.Second())) == 0 {
			t = t.Add(time.Second)
			continue
		}
		return t
	}
	return time.Time{}
}

// Satisfiable 报告表达式从 after 起在搜索窗口内是否存在触发时刻。
// 解析能通过但永远匹配不到的表达式（例如 2 月 30 日）在 Next 里返回零值，
// 保存这类表达式时用本方法报错，避免任务静默不触发。
func (s *Schedule) Satisfiable(after time.Time) bool {
	return !s.Next(after).IsZero()
}

func (s *Schedule) dayMatches(t time.Time) bool {
	byDay := s.day&bit(uint(t.Day())) != 0
	byWeek := s.week&bit(uint(int(t.Weekday()))) != 0
	if s.dayRestricted && s.weekRestricted {
		return byDay || byWeek
	}
	return byDay && byWeek
}

func parseField(field string, min, max int) (uint64, error) {
	var out uint64
	for _, part := range strings.Split(field, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return 0, fmt.Errorf("列表中存在空项")
		}
		if part == "?" {
			part = "*"
		}

		body, stepText, hasStep := strings.Cut(part, "/")
		step := 1
		if hasStep {
			n, err := strconv.Atoi(stepText)
			if err != nil || n <= 0 {
				return 0, fmt.Errorf("步长 %q 必须是正整数", stepText)
			}
			step = n
		}

		var lo, hi int
		switch {
		case body == "*":
			lo, hi = min, max
		case strings.Contains(body, "-"):
			loText, hiText, _ := strings.Cut(body, "-")
			var err error
			if lo, err = strconv.Atoi(loText); err != nil {
				return 0, fmt.Errorf("区间起点 %q 不是整数", loText)
			}
			if hi, err = strconv.Atoi(hiText); err != nil {
				return 0, fmt.Errorf("区间终点 %q 不是整数", hiText)
			}
			if lo < min || hi > max {
				return 0, fmt.Errorf("区间 %q 超出取值 %d–%d", body, min, max)
			}
			if lo > hi {
				return 0, fmt.Errorf("区间 %q 起点大于终点", body)
			}
		default:
			v, err := strconv.Atoi(body)
			if err != nil {
				return 0, fmt.Errorf("取值 %q 既不是 * 也不是整数", body)
			}
			lo, hi = v, v
			if hasStep {
				// a/n 表示从 a 开始按步长取到上界。
				hi = max
			}
			if lo < min || lo > max {
				return 0, fmt.Errorf("取值 %q 超出范围 %d–%d", body, min, max)
			}
		}

		for v := lo; v <= hi; v += step {
			out |= bit(uint(v))
		}
	}
	return out, nil
}

func bit(i uint) uint64 { return 1 << i }

func mask(min, max int) uint64 {
	var m uint64
	for v := min; v <= max; v++ {
		m |= bit(uint(v))
	}
	return m
}
