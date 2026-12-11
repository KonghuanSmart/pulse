package nativeui

import (
	"fmt"
	"strconv"

	"pulse/internal/service"
)

// tasksModel 是任务页每帧都要用的派生数据：筛选结果、分组、计数、按钮文案与
// KPI 卡片文案。它只在数据（a.dataGen）或筛选条件变化时重算一次，
// 避免每帧重新过滤、分组、扫描计数并重新拼字符串。
type tasksModel struct {
	key    tasksModelKey
	rows   []service.TaskRow
	groups []scriptGroup
	counts [5]int
	labels []string
	total  string
	kpi    kpiModel
}

type tasksModelKey struct {
	gen    uint64
	search string
	status int
}

// kpiModel 是任务页 KPI 卡片里不随秒变化的部分；倒计时仍按秒现算。
type kpiModel struct {
	activeBadge string
	activeValue string
	activeSub   string
	soonest     *service.TaskRow
	nextSub     string
	p95Value    string
	p95Sub      string
	baseValue   string
	baseSub     string
	baseBadge   string
	baseTone    tone
}

func (a *App) tasksModel() *tasksModel {
	key := tasksModelKey{gen: a.dataGen, search: a.search, status: a.status}
	if a.model != nil && a.model.key == key {
		return a.model
	}
	m := &tasksModel{key: key}
	m.rows = a.filterTasks()
	m.counts = a.statusCounts()
	m.groups = groupTasksByScript(m.rows)
	m.total = fmt.Sprintf("共 %d / %d 项", len(m.rows), len(a.tasks.Tasks))
	m.labels = make([]string, len(statusFilters))
	for i, label := range statusFilters {
		m.labels[i] = label + " " + strconv.Itoa(m.counts[i])
	}
	m.kpi = a.kpiModel(len(a.tasks.Tasks))
	a.model = m
	return m
}

func (a *App) kpiModel(total int) kpiModel {
	enabled, running := 0, 0
	var soonest *service.TaskRow
	for i := range a.tasks.Tasks {
		t := &a.tasks.Tasks[i]
		if t.Enabled {
			enabled++
		}
		if t.Running {
			running++
		}
		if t.Enabled && t.NextAtMs > 0 && (soonest == nil || t.NextAtMs < soonest.NextAtMs) {
			soonest = t
		}
	}

	k := kpiModel{
		activeBadge: strconv.Itoa(running) + " 运行中",
		activeValue: strconv.Itoa(enabled) + " / " + strconv.Itoa(total) + " 项",
		activeSub:   strconv.Itoa(enabled) + " 启用调度 · " + strconv.Itoa(total-enabled) + " 暂停守护",
		soonest:     soonest,
		nextSub:     "暂无启用中的任务",
		p95Value:    "—",
		p95Sub:      "还没有触发偏差样本",
		baseValue:   "—",
		baseSub:     "还没有可用的授时基准源",
		baseBadge:   "未锁定",
		baseTone:    toneMuted,
	}
	if soonest != nil {
		k.nextSub = soonest.Name
	} else if a.tasks.Paused {
		k.nextSub = "调度已暂停"
	}

	if a.clock.P95Ms != nil {
		k.p95Value = fmt.Sprintf("±%.2f ms", absFloat(*a.clock.P95Ms))
		k.p95Sub = fmt.Sprintf("采样 %d 次 · P50 %.2f ms", a.clock.SkewCount, valueOr(a.clock.P50Ms, 0))
	}

	for i := range a.clock.Servers {
		base := &a.clock.Servers[i]
		if base.State != service.ServerBase {
			continue
		}
		k.baseValue = base.Addr
		k.baseSub = fmt.Sprintf("RTT %.1f ms · 抖动 %.2f ms", base.RTTMs, base.JitterMs)
		k.baseBadge = fmt.Sprintf("Stratum %d", base.Stratum)
		k.baseTone = toneBrand
		break
	}
	return k
}

// countdownEntry 缓存一张任务卡的倒计时文案：文案只由 nextAtMs 与当前秒决定，
// 因此记下算出文案时的秒值，秒值不变就直接复用。
type countdownEntry struct {
	nextAt int64
	sec    int
	text   string
}

func (a *App) countdownText(t service.TaskRow) string {
	if !t.Enabled {
		return "调度已暂停"
	}
	if t.NextAtMs <= 0 {
		return "—"
	}
	sec := remainingSec(t.NextAtMs, a.now)
	if entry, ok := a.countdowns[t.ID]; ok && entry.nextAt == t.NextAtMs && entry.sec == sec {
		return entry.text
	}
	text := fmtCountdown(sec)
	a.countdowns[t.ID] = countdownEntry{nextAt: t.NextAtMs, sec: sec, text: text}
	return text
}
