package cron

import (
	"errors"
	"fmt"
	"math/bits"
	"strings"
	"time"

	"pulse/locales"
)

// Kind 是可视化调度规则的类型。
type Kind string

const (
	KindEveryMinute   Kind = "every_minute"
	KindEveryNMinutes Kind = "every_n_minutes"
	KindHourly        Kind = "hourly"
	KindDaily         Kind = "daily"
	KindWeekly        Kind = "weekly"
	KindMonthly       Kind = "monthly"
	KindCustom        Kind = "custom"
)

// Rule 是可视化调度规则。Kind 决定哪些字段有效，其余字段被忽略。
type Rule struct {
	Kind     Kind
	Interval int            // 每 N 分钟：1–59
	Minute   int            // 每小时/每天/每周/每月：0–59
	Hour     int            // 每天/每周/每月：0–23
	Day      int            // 每月：1–31
	Weekdays []time.Weekday // 每周：0–6（0 为周日），非空
	Expr     string         // 自定义 cron：原始表达式
}

// Validate 校验规则参数。自定义 cron 额外要求能解析且之后确实会触发。
func (r Rule) Validate() error {
	switch r.Kind {
	case KindEveryMinute:
		return nil
	case KindEveryNMinutes:
		if r.Interval < 1 || r.Interval > 59 {
			return errors.New(locales.CronIntervalInvalid())
		}
		return nil
	case KindHourly:
		return checkMinute(r.Minute)
	case KindDaily:
		if err := checkHour(r.Hour); err != nil {
			return err
		}
		return checkMinute(r.Minute)
	case KindWeekly:
		for _, d := range r.Weekdays {
			if d < time.Sunday || d > time.Saturday {
				return errors.New(locales.CronWeekdayInvalid(int(d)))
			}
		}
		if len(sortedWeekdays(r.Weekdays)) == 0 {
			return errors.New(locales.CronWeekdaysEmpty())
		}
		if err := checkHour(r.Hour); err != nil {
			return err
		}
		return checkMinute(r.Minute)
	case KindMonthly:
		if r.Day < 1 || r.Day > 31 {
			return errors.New(locales.CronDayInvalid(r.Day))
		}
		if err := checkHour(r.Hour); err != nil {
			return err
		}
		return checkMinute(r.Minute)
	case KindCustom:
		expr := strings.TrimSpace(r.Expr)
		if expr == "" {
			return errors.New(locales.CronExprEmpty())
		}
		sched, err := Parse(expr)
		if err != nil {
			return err
		}
		if !sched.Satisfiable(time.Now()) {
			return errors.New(locales.CronNeverFires(expr))
		}
		return nil
	}
	return errors.New(locales.CronUnknownKind(string(r.Kind)))
}

// Cron 返回规则对应的 5 段 cron 表达式；自定义规则返回其原始文本。
func (r Rule) Cron() (string, error) {
	if err := r.Validate(); err != nil {
		return "", err
	}
	switch r.Kind {
	case KindEveryMinute:
		return "* * * * *", nil
	case KindEveryNMinutes:
		return fmt.Sprintf("*/%d * * * *", r.Interval), nil
	case KindHourly:
		return fmt.Sprintf("%d * * * *", r.Minute), nil
	case KindDaily:
		return fmt.Sprintf("%d %d * * *", r.Minute, r.Hour), nil
	case KindWeekly:
		days := sortedWeekdays(r.Weekdays)
		nums := make([]string, 0, len(days))
		for _, d := range days {
			nums = append(nums, fmt.Sprint(int(d)))
		}
		return fmt.Sprintf("%d %d * * %s", r.Minute, r.Hour, strings.Join(nums, ",")), nil
	case KindMonthly:
		return fmt.Sprintf("%d %d %d * *", r.Minute, r.Hour, r.Day), nil
	}
	return strings.TrimSpace(r.Expr), nil
}

// ParseRule 把已有的 cron 表达式识别回规则。5 段表达式能对应某条可视化规则时返回该规则，
// 其余（6 段、带秒、多值列表、月份或日与周同时受限等）归为自定义规则并保留原文。
func ParseRule(expr string) Rule {
	trimmed := strings.TrimSpace(expr)
	custom := Rule{Kind: KindCustom, Expr: trimmed}
	if len(strings.Fields(trimmed)) != 5 {
		return custom
	}
	sched, err := Parse(trimmed)
	if err != nil {
		return custom
	}
	allMinutes, allHours := mask(0, 59), mask(0, 23)
	allDays, allMonths, allWeeks := mask(1, 31), mask(1, 12), mask(0, 6)
	if sched.month != allMonths {
		return custom
	}

	minute, hour, day, week := sched.minute, sched.hour, sched.day, sched.week
	if hour == allHours && day == allDays && week == allWeeks {
		if minute == allMinutes {
			return Rule{Kind: KindEveryMinute}
		}
		if n, ok := stepInterval(minute); ok {
			return Rule{Kind: KindEveryNMinutes, Interval: n}
		}
		if m, ok := singleIndex(minute); ok {
			return Rule{Kind: KindHourly, Minute: m}
		}
		return custom
	}

	hourValue, hourOK := singleIndex(hour)
	minuteValue, minuteOK := singleIndex(minute)
	if !hourOK || !minuteOK {
		return custom
	}
	switch {
	case day == allDays && week == allWeeks:
		return Rule{Kind: KindDaily, Hour: hourValue, Minute: minuteValue}
	case day == allDays:
		return Rule{Kind: KindWeekly, Hour: hourValue, Minute: minuteValue, Weekdays: weekdaysOf(week)}
	case week == allWeeks:
		if d, ok := singleIndex(day); ok {
			return Rule{Kind: KindMonthly, Day: d, Hour: hourValue, Minute: minuteValue}
		}
	}
	return custom
}

// Describe 返回规则的中文描述，例如「每天 09:00」。规则参数不合法时返回空串。
func (r Rule) Describe() string {
	if err := r.Validate(); err != nil {
		return ""
	}
	switch r.Kind {
	case KindEveryMinute:
		return locales.CronEveryMinute()
	case KindEveryNMinutes:
		return locales.CronEveryNMinutes(r.Interval)
	case KindHourly:
		return locales.CronHourlyAt(r.Minute)
	case KindDaily:
		return locales.CronDailyAt(clockText(r.Hour, r.Minute))
	case KindWeekly:
		return locales.CronWeeklyAt(r.weekdayText(), clockText(r.Hour, r.Minute))
	case KindMonthly:
		return locales.CronMonthlyAt(r.Day, clockText(r.Hour, r.Minute))
	}
	return locales.CronCustomDesc(strings.TrimSpace(r.Expr))
}

// Next 返回严格晚于 after 的下一次触发时刻，按 after 的时区解释 cron 字段。
// 规则不合法时返回零值。
func (r Rule) Next(after time.Time) time.Time {
	expr, err := r.Cron()
	if err != nil {
		return time.Time{}
	}
	sched, err := Parse(expr)
	if err != nil {
		return time.Time{}
	}
	return sched.Next(after)
}

func (r Rule) weekdayText() string {
	days := sortedWeekdays(r.Weekdays)
	names := make([]string, 0, len(days))
	for _, d := range days {
		names = append(names, weekdayName(d))
	}
	return strings.Join(names, locales.CronWeekdaySeparator())
}

func weekdayName(d time.Weekday) string {
	switch d {
	case time.Sunday:
		return locales.CronWeekdaySun()
	case time.Monday:
		return locales.CronWeekdayMon()
	case time.Tuesday:
		return locales.CronWeekdayTue()
	case time.Wednesday:
		return locales.CronWeekdayWed()
	case time.Thursday:
		return locales.CronWeekdayThu()
	case time.Friday:
		return locales.CronWeekdayFri()
	case time.Saturday:
		return locales.CronWeekdaySat()
	}
	return ""
}

func clockText(hour, minute int) string {
	return fmt.Sprintf("%02d:%02d", hour, minute)
}

func checkMinute(minute int) error {
	if minute < 0 || minute > 59 {
		return errors.New(locales.CronMinuteInvalid(minute))
	}
	return nil
}

func checkHour(hour int) error {
	if hour < 0 || hour > 23 {
		return errors.New(locales.CronHourInvalid(hour))
	}
	return nil
}

func sortedWeekdays(days []time.Weekday) []time.Weekday {
	var seen [7]bool
	for _, d := range days {
		if d >= time.Sunday && d <= time.Saturday {
			seen[d] = true
		}
	}
	out := make([]time.Weekday, 0, 7)
	for d := time.Sunday; d <= time.Saturday; d++ {
		if seen[d] {
			out = append(out, d)
		}
	}
	return out
}

func weekdaysOf(week uint64) []time.Weekday {
	out := make([]time.Weekday, 0, 7)
	for d := time.Sunday; d <= time.Saturday; d++ {
		if week&bit(uint(d)) != 0 {
			out = append(out, d)
		}
	}
	return out
}

func singleIndex(field uint64) (int, bool) {
	if bits.OnesCount64(field) != 1 {
		return 0, false
	}
	return bits.TrailingZeros64(field), true
}

func stepInterval(minute uint64) (int, bool) {
	for n := 2; n <= 59; n++ {
		var m uint64
		for v := 0; v <= 59; v += n {
			m |= bit(uint(v))
		}
		if m == minute {
			return n, true
		}
	}
	return 0, false
}
