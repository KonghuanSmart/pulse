package nativeui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/motion"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"pulse/internal/cron"
	"pulse/locales"
)

const nextTriggerLayout = "2006-01-02 15:04:05"

var (
	scheduleRuleKinds = []cron.Kind{
		cron.KindEveryMinute,
		cron.KindEveryNMinutes,
		cron.KindHourly,
		cron.KindDaily,
		cron.KindWeekly,
		cron.KindMonthly,
		cron.KindCustom,
	}
	// 周选项按周一到周日排布，贴合中文日常习惯；底层 Rule.Weekdays 会自行归序。
	scheduleWeekdayOrder = []time.Weekday{
		time.Monday,
		time.Tuesday,
		time.Wednesday,
		time.Thursday,
		time.Friday,
		time.Saturday,
		time.Sunday,
	}
	intervalPresets = []int{5, 10, 15, 30}
	hourlyPresets   = []int{0, 15, 30, 45}
	hourOptions     = twoDigitOptions(0, 23)
	minuteOptions   = twoDigitOptions(0, 59)
	pillTransition  = ui.ElementTransition{Duration: 140 * time.Millisecond, Ease: motion.EaseOut, Colors: true}
)

func twoDigitOptions(min, max int) []field.SelectOption {
	opts := make([]field.SelectOption, 0, max-min+1)
	for v := min; v <= max; v++ {
		s := fmt.Sprintf("%02d", v)
		opts = append(opts, field.SelectOption{Value: s, Label: s})
	}
	return opts
}

func dayOfMonthOptions() []field.SelectOption {
	opts := make([]field.SelectOption, 0, 31)
	for d := 1; d <= 31; d++ {
		opts = append(opts, field.SelectOption{
			Value: strconv.Itoa(d),
			Label: locales.CronDayOfMonth(d),
		})
	}
	return opts
}

// scheduleEditor 保存可视化调度编辑器的持久状态；所有控件直接绑定其中的字段，
// 避免重建帧期间丢失编辑值。
type scheduleEditor struct {
	ready    bool
	kind     cron.Kind
	lastKind cron.Kind

	intervalText string
	hourText     string
	minuteText   string
	dayText      string
	weekdays     [7]bool
	custom       string
}

type scheduleEditorProps struct {
	key          string
	allowEmpty   bool
	fallbackCron string
	now          time.Time
}

func newScheduleEditor(expr string) scheduleEditor {
	e := scheduleEditor{
		ready:        true,
		intervalText: "5",
		hourText:     "09",
		minuteText:   "00",
		dayText:      "1",
	}
	e.weekdays[time.Monday] = true

	r := cron.ParseRule(expr)
	e.kind = r.Kind
	e.lastKind = r.Kind
	e.applyRule(r)
	return e
}

func (e *scheduleEditor) applyRule(r cron.Rule) {
	switch r.Kind {
	case cron.KindEveryNMinutes:
		e.intervalText = strconv.Itoa(r.Interval)
	case cron.KindHourly:
		e.minuteText = fmt.Sprintf("%02d", r.Minute)
	case cron.KindDaily:
		e.hourText = fmt.Sprintf("%02d", r.Hour)
		e.minuteText = fmt.Sprintf("%02d", r.Minute)
	case cron.KindWeekly:
		e.hourText = fmt.Sprintf("%02d", r.Hour)
		e.minuteText = fmt.Sprintf("%02d", r.Minute)
		e.weekdays = [7]bool{}
		for _, d := range r.Weekdays {
			if d >= time.Sunday && d <= time.Saturday {
				e.weekdays[d] = true
			}
		}
	case cron.KindMonthly:
		e.dayText = strconv.Itoa(r.Day)
		e.hourText = fmt.Sprintf("%02d", r.Hour)
		e.minuteText = fmt.Sprintf("%02d", r.Minute)
	case cron.KindCustom:
		e.custom = r.Expr
	}
}

// syncKindTransition 在切换规则类型时衔接已有值：从可视化切入自定义时带入生成的表达式，
// 从自定义切回可视化且表达式恰好匹配目标类型时带入解析后的参数。
func (e *scheduleEditor) syncKindTransition() {
	if e.kind == e.lastKind {
		return
	}
	prev := e.lastKind
	if e.kind == cron.KindCustom && prev != cron.KindCustom {
		if r, err := e.buildRule(prev); err == nil {
			if expr, err := r.Cron(); err == nil {
				e.custom = expr
			}
		}
	} else if prev == cron.KindCustom && e.kind != cron.KindCustom {
		if parsed := cron.ParseRule(e.custom); parsed.Kind == e.kind {
			e.applyRule(parsed)
		}
	}
	e.lastKind = e.kind
}

func (e *scheduleEditor) buildRule(kind cron.Kind) (cron.Rule, error) {
	switch kind {
	case cron.KindEveryMinute:
		return cron.Rule{Kind: cron.KindEveryMinute}, nil
	case cron.KindEveryNMinutes:
		raw := strings.TrimSpace(e.intervalText)
		n, err := strconv.Atoi(raw)
		if err != nil {
			return cron.Rule{}, fmt.Errorf("%s", locales.CronIntervalInvalid())
		}
		return cron.Rule{Kind: cron.KindEveryNMinutes, Interval: n}, nil
	case cron.KindHourly:
		m, _ := strconv.Atoi(e.minuteText)
		return cron.Rule{Kind: cron.KindHourly, Minute: m}, nil
	case cron.KindDaily:
		h, _ := strconv.Atoi(e.hourText)
		m, _ := strconv.Atoi(e.minuteText)
		return cron.Rule{Kind: cron.KindDaily, Hour: h, Minute: m}, nil
	case cron.KindWeekly:
		h, _ := strconv.Atoi(e.hourText)
		m, _ := strconv.Atoi(e.minuteText)
		days := make([]time.Weekday, 0, 7)
		for d := time.Sunday; d <= time.Saturday; d++ {
			if e.weekdays[d] {
				days = append(days, d)
			}
		}
		return cron.Rule{Kind: cron.KindWeekly, Hour: h, Minute: m, Weekdays: days}, nil
	case cron.KindMonthly:
		d, _ := strconv.Atoi(e.dayText)
		h, _ := strconv.Atoi(e.hourText)
		m, _ := strconv.Atoi(e.minuteText)
		return cron.Rule{Kind: cron.KindMonthly, Day: d, Hour: h, Minute: m}, nil
	default:
		return cron.Rule{Kind: cron.KindCustom, Expr: e.custom}, nil
	}
}

func (e *scheduleEditor) resolve(allowEmpty bool) (rule cron.Rule, expr, errText string, keepOriginal bool) {
	if !e.ready {
		return cron.Rule{}, "", "", false
	}
	e.syncKindTransition()
	if e.kind == cron.KindCustom && allowEmpty && strings.TrimSpace(e.custom) == "" {
		return cron.Rule{Kind: cron.KindCustom}, "", "", true
	}
	r, err := e.buildRule(e.kind)
	if err != nil {
		return r, "", err.Error(), false
	}
	generated, err := r.Cron()
	if err != nil {
		return r, "", err.Error(), false
	}
	return r, generated, "", false
}

func (e *scheduleEditor) cronForSave(allowEmpty bool) (string, bool) {
	if !e.ready {
		return "", false
	}
	_, expr, errText, keepOriginal := e.resolve(allowEmpty)
	if errText != "" {
		return "", false
	}
	if keepOriginal {
		return "", true
	}
	return expr, true
}

func (e *scheduleEditor) validateErr(allowEmpty bool) string {
	if !e.ready {
		return ""
	}
	_, _, errText, _ := e.resolve(allowEmpty)
	return errText
}

func (e *scheduleEditor) changedFrom(baseCron string, allowEmpty bool) bool {
	if !e.ready {
		return false
	}
	_, expr, errText, keepOriginal := e.resolve(allowEmpty)
	base := strings.TrimSpace(baseCron)
	if keepOriginal {
		return base != ""
	}
	if errText != "" {
		if e.kind == cron.KindCustom {
			return strings.TrimSpace(e.custom) != base
		}
		return true
	}
	if expr == base {
		return false
	}
	// 原 cron 可回填到可视化规则时，与规范化后的表达式比较（如 "0 9 * * 1-5" 与 "0 9 * * 1,2,3,4,5"），
	// 避免打开未修改的既有任务就误判为有未保存更改。
	if baseRule := cron.ParseRule(base); baseRule.Kind != cron.KindCustom {
		if canonical, err := baseRule.Cron(); err == nil && expr == canonical {
			return false
		}
	}
	return true
}

func (e *scheduleEditor) view(c *ui.Context, tk *theme.Tokens, p scheduleEditorProps) {
	e.syncKindTransition()
	rule, expr, errText, keepOriginal := e.resolve(p.allowEmpty)
	now := p.now
	if now.IsZero() {
		now = time.Now()
	}

	ui.Column(c.Key(p.key)).Gap(10).Children(func() {
		ui.Column(c).Gap(6).Children(func() {
			ui.Text(c, locales.CronScheduleLabel()).FontSize(13).FontWeight(500).
				TextColor(tk.TextLabel).SingleLine()
			e.kindSelector(c, tk)
		})
		e.paramSection(c, tk, p.allowEmpty, errText)
		e.previewSection(c, tk, rule, expr, errText, keepOriginal, p.fallbackCron, now)
	})
}

func (e *scheduleEditor) kindSelector(c *ui.Context, tk *theme.Tokens) {
	g := ui.RadioGroup(c.Key("kind-group"), func() {
		for _, kind := range scheduleRuleKinds {
			label := scheduleKindLabel(kind)
			selected := e.kind == kind
			pill := ui.RadioBase(c.Key(kind), &e.kind, kind).Label(label).
				Height(28).PaddingX(10).Radius(tk.BorderRadiusSM).
				AlignItems(ui.Center).Justify(ui.Center).Shrink(0).
				Cursor(ui.CursorPointer).Unselectable().Transition(pillTransition)
			styleChoicePill(pill, tk, selected, pill.Hovered(), false)
			pill.Children(func() {
				ui.Text(c, label).FontSize(12).FontWeight(500).SingleLine()
			})
		}
	})
	g.Row().Wrap().Gap(6).AlignItems(ui.Center)
}

func (e *scheduleEditor) paramSection(c *ui.Context, tk *theme.Tokens, allowEmpty bool, errText string) {
	switch e.kind {
	case cron.KindEveryMinute:
		return
	case cron.KindEveryNMinutes:
		e.intervalParams(c, tk, errText != "")
	case cron.KindHourly:
		e.hourlyParams(c, tk)
	case cron.KindDaily:
		e.timeRow(c, tk)
	case cron.KindWeekly:
		e.weeklyParams(c, tk, errText != "")
	case cron.KindMonthly:
		e.monthlyParams(c, tk)
	case cron.KindCustom:
		e.customParams(c, tk, allowEmpty, errText != "")
	}
}

func (e *scheduleEditor) intervalParams(c *ui.Context, tk *theme.Tokens, invalid bool) {
	ui.Row(c.Key("params-interval")).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
		ui.Text(c, locales.CronEveryPrefix()).FontSize(13).TextColor(tk.TextSecondary).SingleLine()
		ui.Box(c).Width(72).Children(func() {
			in := field.Input(c.Key("interval"), &e.intervalText, field.InputProps{
				Size:    theme.Middle,
				Invalid: invalid,
			})
			in.Font("monospace").FontFeatures("tnum")
		})
		ui.Text(c, locales.CronMinuteUnit()).FontSize(13).TextColor(tk.TextSecondary).SingleLine()
		ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Margin(0, 0, 0, 4).Children(func() {
			current, err := strconv.Atoi(strings.TrimSpace(e.intervalText))
			for _, n := range intervalPresets {
				label := strconv.Itoa(n)
				chip := ui.ButtonBase(c.Key(fmt.Sprintf("iv:%d", n))).Label(label).
					Height(24).MinWidth(32).PaddingX(8).Radius(tk.BorderRadiusSM).
					AlignItems(ui.Center).Justify(ui.Center).Shrink(0).
					Cursor(ui.CursorPointer).Unselectable().Transition(pillTransition)
				styleChoicePill(chip, tk, err == nil && current == n, chip.Hovered(), false)
				chip.Children(func() {
					ui.Text(c, label).Font("monospace").FontFeatures("tnum").
						FontSize(12).FontWeight(500).SingleLine()
				})
				if chip.Clicked() {
					e.intervalText = label
				}
			}
		})
	})
}

func (e *scheduleEditor) hourlyParams(c *ui.Context, tk *theme.Tokens) {
	ui.Row(c.Key("params-hourly")).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
		ui.Text(c, locales.CronHourlyPrefix()).FontSize(13).TextColor(tk.TextSecondary).SingleLine()
		ui.Box(c).Width(80).Children(func() {
			field.Select(c.Key("minute"), &e.minuteText, field.SelectProps{
				Options: minuteOptions,
				Size:    theme.Middle,
			}).Font("monospace").FontFeatures("tnum")
		})
		ui.Text(c, locales.CronMinuteSuffix()).FontSize(13).TextColor(tk.TextSecondary).SingleLine()
		ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Margin(0, 0, 0, 4).Children(func() {
			for _, m := range hourlyPresets {
				val := fmt.Sprintf("%02d", m)
				chip := ui.ButtonBase(c.Key("hm:"+val)).Label(val).
					Height(24).MinWidth(34).PaddingX(8).Radius(tk.BorderRadiusSM).
					AlignItems(ui.Center).Justify(ui.Center).Shrink(0).
					Cursor(ui.CursorPointer).Unselectable().Transition(pillTransition)
				styleChoicePill(chip, tk, e.minuteText == val, chip.Hovered(), false)
				chip.Children(func() {
					ui.Text(c, val).Font("monospace").FontFeatures("tnum").
						FontSize(12).FontWeight(500).SingleLine()
				})
				if chip.Clicked() {
					e.minuteText = val
				}
			}
		})
	})
}

func (e *scheduleEditor) timeRow(c *ui.Context, tk *theme.Tokens) {
	ui.Row(c.Key("params-time")).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, locales.CronTimeLabel()).FontSize(13).TextColor(tk.TextSecondary).SingleLine()
		e.clockPickers(c, tk)
	})
}

func (e *scheduleEditor) clockPickers(c *ui.Context, tk *theme.Tokens) {
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Width(76).Children(func() {
			field.Select(c.Key("hour"), &e.hourText, field.SelectProps{
				Options: hourOptions,
				Size:    theme.Middle,
			}).Font("monospace").FontFeatures("tnum")
		})
		ui.Text(c, ":").Font("monospace").FontSize(14).FontWeight(600).
			TextColor(tk.TextSecondary).SingleLine()
		ui.Box(c).Width(76).Children(func() {
			field.Select(c.Key("minute"), &e.minuteText, field.SelectProps{
				Options: minuteOptions,
				Size:    theme.Middle,
			}).Font("monospace").FontFeatures("tnum")
		})
	})
}

func (e *scheduleEditor) weeklyParams(c *ui.Context, tk *theme.Tokens, invalid bool) {
	ui.Column(c.Key("params-weekly")).Gap(10).Children(func() {
		ui.Column(c).Gap(6).Children(func() {
			ui.Text(c, locales.CronWeekdaysLabel()).FontSize(12).TextColor(tk.TextDescription).SingleLine()
			ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
				for _, d := range scheduleWeekdayOrder {
					label := weekdayLabel(d)
					active := e.weekdays[d]
					btn := ui.ToggleBase(c.Key(d), &e.weekdays[d]).Label(label).
						MinWidth(46).Height(28).PaddingX(8).Radius(tk.BorderRadiusSM).
						AlignItems(ui.Center).Justify(ui.Center).Shrink(0).
						Cursor(ui.CursorPointer).Unselectable().Transition(pillTransition)
					styleChoicePill(btn, tk, active, btn.Hovered(), invalid && !active)
					btn.Children(func() {
						ui.Text(c, label).FontSize(12).FontWeight(500).SingleLine()
					})
				}
			})
		})
		e.timeRow(c, tk)
	})
}

func (e *scheduleEditor) monthlyParams(c *ui.Context, tk *theme.Tokens) {
	ui.Row(c.Key("params-monthly")).Gap(16).AlignItems(ui.Center).Wrap().Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, locales.CronMonthlyDayLabel()).FontSize(13).TextColor(tk.TextSecondary).SingleLine()
			ui.Box(c).Width(92).Children(func() {
				field.Select(c.Key("day"), &e.dayText, field.SelectProps{
					Options: dayOfMonthOptions(),
					Size:    theme.Middle,
				}).FontFeatures("tnum")
			})
		})
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, locales.CronTimeLabel()).FontSize(13).TextColor(tk.TextSecondary).SingleLine()
			e.clockPickers(c, tk)
		})
	})
}

func (e *scheduleEditor) customParams(c *ui.Context, tk *theme.Tokens, allowEmpty, invalid bool) {
	ui.Column(c.Key("params-custom")).Gap(6).Children(func() {
		in := field.Input(c.Key("custom"), &e.custom, field.InputProps{
			Size:        theme.Middle,
			Placeholder: newTaskCronDefault,
			Invalid:     invalid,
		})
		in.Font("monospace")
		hint := locales.CronCustomHint()
		if allowEmpty {
			hint = locales.CronCustomHintDetail()
		}
		ui.Text(c, hint).FontSize(12).TextColor(tk.TextDescription)
	})
}

func (e *scheduleEditor) previewSection(c *ui.Context, tk *theme.Tokens, rule cron.Rule, expr, errText string, keepOriginal bool, fallbackCron string, now time.Time) {
	if errText != "" {
		feedback.Alert(c.Key("schedule-err"), errText, feedback.AlertProps{Type: feedback.Error})
		return
	}

	box := ui.Column(c.Key("schedule-preview")).Gap(6).Padding(10, 12).
		Radius(tk.BorderRadius).Background(tk.FillTertiary).Border(1, tk.BorderSecondary)
	box.Children(func() {
		if keepOriginal {
			trimmedFallback := strings.TrimSpace(fallbackCron)
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, lucide.Info()).FontSize(14).Shrink(0).TextColor(tk.TextSecondary)
				ui.Text(c, locales.CronKeepOriginal()).FontSize(13).FontWeight(500).
					TextColor(tk.Text).SingleLine()
				ui.Box(c).Grow(1)
				if trimmedFallback != "" {
					cronExprBadge(c, tk, trimmedFallback)
				}
			})
			if trimmedFallback != "" {
				fbNext := cron.ParseRule(trimmedFallback).Next(now)
				if !fbNext.IsZero() {
					nextTriggerRow(c, tk, fbNext)
				}
			}
			return
		}

		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, lucide.Clock()).FontSize(14).Shrink(0).TextColor(tk.Primary)
			desc := ui.Text(c, rule.Describe()).FontSize(13).FontWeight(600).
				TextColor(tk.Text).Grow(1).MinWidth(0).SingleLine()
			if desc.Truncated() {
				desc.Tooltip(rule.Describe())
			}
			if e.kind != cron.KindCustom && expr != "" {
				cronExprBadge(c, tk, expr)
			}
		})
		if next := rule.Next(now); !next.IsZero() {
			nextTriggerRow(c, tk, next)
		}
	})
}

func cronExprBadge(c *ui.Context, tk *theme.Tokens, expr string) {
	badge := ui.Row(c).Height(20).PaddingX(6).Radius(tk.BorderRadiusXS).
		AlignItems(ui.Center).Shrink(0).Background(tk.BgContainer).Border(1, tk.BorderSecondary)
	badge.Children(func() {
		ui.Text(c, expr).Font("monospace").FontFeatures("tnum").FontSize(11).
			TextColor(tk.TextSecondary).SingleLine()
	})
}

func nextTriggerRow(c *ui.Context, tk *theme.Tokens, next time.Time) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, locales.CronNextTrigger()).FontSize(12).TextColor(tk.TextDescription).SingleLine()
		ui.Text(c, next.Format(nextTriggerLayout)).Font("monospace").FontFeatures("tnum").
			FontSize(12).TextColor(tk.TextSecondary).SingleLine()
		ui.Box(c).Grow(1)
		ui.Text(c, locales.CronLocalTimezone()).FontSize(11).TextColor(tk.TextTertiary).SingleLine()
	})
}

func styleChoicePill(el ui.Element, tk *theme.Tokens, active, hovered, invalid bool) {
	switch {
	case active:
		el.Background(tk.PrimaryFillTertiary).Border(1, tk.PrimaryBorder).TextColor(tk.Primary)
	case invalid:
		el.Background(tk.BgContainer).Border(1, tk.ErrorBorder).TextColor(tk.TextSecondary)
	case hovered:
		el.Background(tk.FillTertiary).Border(1, tk.Border).TextColor(tk.Text)
	default:
		el.Background(tk.BgContainer).Border(1, tk.BorderSecondary).TextColor(tk.TextSecondary)
	}
}

func scheduleKindLabel(kind cron.Kind) string {
	switch kind {
	case cron.KindEveryMinute:
		return locales.CronEveryMinute()
	case cron.KindEveryNMinutes:
		return locales.CronKindEveryNMinutes()
	case cron.KindHourly:
		return locales.CronKindHourly()
	case cron.KindDaily:
		return locales.CronKindDaily()
	case cron.KindWeekly:
		return locales.CronKindWeekly()
	case cron.KindMonthly:
		return locales.CronKindMonthly()
	default:
		return locales.CronKindCustom()
	}
}

func weekdayLabel(d time.Weekday) string {
	switch d {
	case time.Sunday:
		return locales.CronWeekdayShort(locales.CronWeekdaySun())
	case time.Monday:
		return locales.CronWeekdayShort(locales.CronWeekdayMon())
	case time.Tuesday:
		return locales.CronWeekdayShort(locales.CronWeekdayTue())
	case time.Wednesday:
		return locales.CronWeekdayShort(locales.CronWeekdayWed())
	case time.Thursday:
		return locales.CronWeekdayShort(locales.CronWeekdayThu())
	case time.Friday:
		return locales.CronWeekdayShort(locales.CronWeekdayFri())
	case time.Saturday:
		return locales.CronWeekdayShort(locales.CronWeekdaySat())
	}
	return ""
}


