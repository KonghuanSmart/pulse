package clockpage

import (
	"fmt"
	"math"
	"time"
)

func signed(v float64) string {
	return fmt.Sprintf("%+.2f", v)
}

func msOrDash(v *float64) string {
	if v == nil {
		return "—"
	}
	return fmt.Sprintf("%.2f ms", *v)
}

func offsetNote(v float64) string {
	switch {
	case v > 0:
		return "本机时钟慢于标准时间"
	case v < 0:
		return "本机时钟快于标准时间"
	}
	return "与标准时间一致"
}

func offsetPill(v float64) string {
	switch {
	case v > 0:
		return "比标准时间慢 " + fmt.Sprintf("%.2f", v) + " ms"
	case v < 0:
		return "比标准时间快 " + fmt.Sprintf("%.2f", math.Abs(v)) + " ms"
	}
	return "与标准时间一致"
}

func targetStamp(ms int64) string {
	if ms <= 0 {
		return "—"
	}
	return time.UnixMilli(ms).Format("01-02 15:04:05")
}

type grade int

const (
	gradeMicro grade = iota
	gradeGood
	gradeWarn
)

func gradeOf(v float64) grade {
	switch a := math.Abs(v); {
	case a <= 1:
		return gradeMicro
	case a <= 5:
		return gradeGood
	}
	return gradeWarn
}

func gradeLabel(g grade) string {
	switch g {
	case gradeMicro:
		return "极致 (<1ms)"
	case gradeGood:
		return "良好 (<5ms)"
	}
	return "漂移超标"
}
