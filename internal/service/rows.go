package service

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"time"

	"pulse/internal/runner"
	"pulse/internal/task"
)

const beijingOffset = 8 * 60 * 60

var beijingZone = time.FixedZone("UTC+8", beijingOffset)

// Status 是任务与运行在界面上的状态取值。
type Status string

const (
	StatusNone          Status = ""
	StatusRunning       Status = "running"
	StatusOK            Status = "ok"
	StatusFailed        Status = "failed"
	StatusCanceled      Status = "canceled"
	StatusSkipped       Status = "skipped"
	StatusServeAbnormal Status = "serve_abnormal"
)

type ParamRow struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Type     string   `json:"type"`
	Options  []string `json:"options,omitempty"`
	Required bool     `json:"required"`
	Secret   bool     `json:"secret,omitempty"`
	Default  string   `json:"default,omitempty"`
	Value    string   `json:"value"`
}

type TaskRow struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	Kind         task.Kind  `json:"kind"`
	Mode         task.Mode  `json:"mode"`
	ModeCap      task.Mode  `json:"modeCap"`
	Cron         string     `json:"cron"`
	Enabled      bool       `json:"enabled"`
	Running      bool       `json:"running"`
	Next         string     `json:"next"`
	NextAtMs     int64      `json:"nextAtMs"`
	CountdownSec int        `json:"countdownSec"`
	Status       Status     `json:"status"`
	StatusText   string     `json:"statusText"`
	SkewMs       *float64   `json:"skewMs"`
	Duration     string     `json:"duration"`
	ServeState   string     `json:"serveState"`
	Unavailable  string     `json:"unavailable"`
	Path         string     `json:"path"`
	Params       []ParamRow `json:"params"`
}

type TaskList struct {
	Tasks        []TaskRow `json:"tasks"`
	RunningCount int       `json:"runningCount"`
	Syncing      bool      `json:"syncing"`
	Paused       bool      `json:"paused"`
	ScanError    string    `json:"scanError,omitempty"`
	HistoryError string    `json:"historyError,omitempty"`
}

type TaskDetail struct {
	Task TaskRow  `json:"task"`
	Runs []RunRow `json:"runs"`
}

type TaskEdit struct {
	ID     string            `json:"id"`
	Name   string            `json:"name"`
	Cron   string            `json:"cron"`
	Mode   task.Mode         `json:"mode"`
	Values map[string]string `json:"values"`
}

type ProbeInfo struct {
	Path       string       `json:"path"`
	Kind       task.Kind    `json:"kind"`
	Name       string       `json:"name"`
	Cron       string       `json:"cron"`
	Desc       string       `json:"desc"`
	Mode       task.Mode    `json:"mode"`
	TimeoutSec int          `json:"timeoutSec"`
	Protocol   int          `json:"protocol"`
	Params     []ParamRow   `json:"params"`
}

type RunRow struct {
	ID          string   `json:"id"`
	TaskID      string   `json:"taskId"`
	Mode        string   `json:"mode"`
	Status      Status   `json:"status"`
	StatusText  string   `json:"statusText"`
	Time        string   `json:"time"`
	FiredMs     int64    `json:"firedMs"`
	FinishedMs  int64    `json:"finishedMs"`
	ScheduledMs int64    `json:"scheduledMs"`
	Duration    string   `json:"duration"`
	Code        string   `json:"code"`
	Manual      bool     `json:"manual"`
	SkewMs      *float64 `json:"skew"`
	TaskSkewMs  *float64 `json:"taskSkew"`
	Error       string   `json:"error,omitempty"`
	Active      bool     `json:"active"`
}

type LogLineView struct {
	TS     string `json:"ts"`
	Stream string `json:"stream"`
	Text   string `json:"text"`
}

// RunOutput 是一次运行的输出窗口：只含最近一段行，
// Total 是日志总行数，Dropped 是被省略的行数，Limit 是这次读取的行数上限。
type RunOutput struct {
	RunID   string        `json:"runId"`
	TaskID  string        `json:"taskId"`
	Active  bool          `json:"active"`
	Lines   []LogLineView `json:"lines"`
	Total   int           `json:"total"`
	Dropped int           `json:"dropped"`
	Limit   int           `json:"limit"`
}

func statusOf(rec runner.RunRecord) Status {
	switch rec.Status {
	case runner.StatusOK:
		return StatusOK
	case runner.StatusCanceled:
		return StatusCanceled
	case runner.StatusSkipped:
		return StatusSkipped
	case runner.StatusAbnormal:
		return StatusFailed
	default:
		return StatusFailed
	}
}

func statusText(rec runner.RunRecord) string {
	switch rec.Status {
	case runner.StatusOK:
		return "成功"
	case runner.StatusTimeout:
		return "超时"
	case runner.StatusProtocol:
		return "协议违规"
	case runner.StatusCanceled:
		return "已取消"
	case runner.StatusSkipped:
		return "跳过"
	case runner.StatusAbnormal:
		return "异常"
	case "":
		return "未运行"
	default:
		return "失败"
	}
}

func serveStateLabel(state runner.ServeState) string {
	switch state {
	case runner.ServeStarting:
		return "启动中"
	case runner.ServeReady:
		return "待命"
	case runner.ServeBackoff:
		return "退避重启"
	case runner.ServeAbnormal:
		return "异常（已暂停）"
	default:
		return "未启动"
	}
}

// formatMillis 把毫秒数格式化成界面上的耗时。
func formatMillis(ms float64) string {
	if ms <= 0 {
		return "—"
	}
	switch {
	case ms < 1000:
		return fmt.Sprintf("%.0f ms", ms)
	case ms < 60000:
		return fmt.Sprintf("%.2f s", ms/1000)
	default:
		return fmt.Sprintf("%dm %.1fs", int(ms/60000), math.Mod(ms, 60000)/1000)
	}
}

func runDuration(rec runner.RunRecord) float64 {
	if rec.FiredMs <= 0 || rec.FinishedMs <= 0 || rec.FinishedMs < rec.FiredMs {
		return 0
	}
	return float64(rec.FinishedMs - rec.FiredMs)
}

// formatStamp 按本地时区格式化时刻的时分秒与毫秒。
func formatStamp(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.Local().Format("15:04:05.000")
}

func formatStampMs(ms int64) string {
	if ms <= 0 {
		return "—"
	}
	return formatStamp(time.UnixMilli(ms))
}

// formatLocalTime 按本地时区格式化 UTC 毫秒。
func formatLocalTime(ms int64) string {
	if ms <= 0 {
		return "—"
	}
	return time.UnixMilli(ms).Local().Format("01-02 15:04:05")
}

func formatBeijing(t time.Time, layout string) string {
	return t.In(beijingZone).Format(layout)
}

func formatSince(t time.Time, now time.Time) string {
	if t.IsZero() {
		return "从未校准"
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "刚刚"
	case d < time.Hour:
		return fmt.Sprintf("%d 分钟前", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d 小时前", int(d/time.Hour))
	default:
		return fmt.Sprintf("%d 天前", int(d/(24*time.Hour)))
	}
}

func formatInterval(minutes int) string {
	if minutes%60 == 0 {
		return fmt.Sprintf("%d 小时", minutes/60)
	}
	return fmt.Sprintf("%d 分钟", minutes)
}

func percentile(values []float64, p float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	idx := int(math.Floor(float64(len(sorted)) * p))
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func floatPtr(v float64) *float64 { return &v }

func paramRows(tk task.Task) []ParamRow {
	out := make([]ParamRow, 0, len(tk.Describe.Params))
	for _, p := range tk.Describe.Params {
		label := p.Label
		if label == "" {
			label = p.Key
		}
		value := tk.Values[p.Key]
		if value == "" {
			value = p.Default
		}
		out = append(out, ParamRow{
			Key:      p.Key,
			Label:    label,
			Type:     p.Type,
			Options:  p.Options,
			Required: p.Required,
			Secret:   p.Secret,
			Default:  p.Default,
			Value:    value,
		})
	}
	return out
}

// taskRow 把注册表里的任务与它的最近一次运行整理成任务表的一行。
func (c *Core) taskRow(tk task.Task, last map[string]runner.RunRecord, running map[string]bool, now time.Time) TaskRow {
	row := TaskRow{
		ID:          tk.ID,
		Name:        tk.Name(),
		Kind:        tk.KindResolved(),
		Mode:        effectiveMode(tk),
		ModeCap:     tk.Describe.Mode,
		Cron:        tk.Cron(),
		Enabled:     tk.Enabled,
		Running:     running[tk.ID],
		Next:        "—",
		Status:      StatusNone,
		StatusText:  "未运行",
		Duration:    "—",
		Unavailable: tk.Unavailable,
		Path:        tk.Path,
		Params:      paramRows(tk),
	}

	if tk.Enabled && tk.Unavailable == "" && !c.Paused() {
		if at, ok := c.NextFire(tk.ID); ok {
			row.Next = formatLocalTime(at.UnixMilli())
			row.NextAtMs = at.UnixMilli()
			if d := at.Sub(now); d > 0 {
				row.CountdownSec = int(d / time.Second)
			}
		}
	}

	if serveState, hasServe := c.ServeState(tk.ID); hasServe {
		row.ServeState = serveStateLabel(serveState)
	}

	rec, hasRec := last[tk.ID]
	if hasRec {
		row.Duration = formatMillis(runDuration(rec))
		if !rec.Manual {
			row.SkewMs = floatPtr(rec.SkewMs)
		}
		row.Status = statusOf(rec)
		row.StatusText = statusText(rec)
	}
	if row.Running {
		row.Status = StatusRunning
		row.StatusText = "运行中"
		row.Duration = "进行中"
	}
	if tk.Unavailable != "" {
		row.Status = StatusFailed
		row.StatusText = "不可用"
	}
	if state, ok := c.ServeState(tk.ID); ok && state == runner.ServeAbnormal && !row.Running {
		row.Status = StatusServeAbnormal
		row.StatusText = "serve 异常"
	}
	return row
}

func (c *Core) taskRows() ([]TaskRow, error) {
	last, err := c.LastRecords()
	if err != nil {
		return nil, err
	}
	running := c.RunningIDs()
	now := c.clk.Now()
	tasks := c.Tasks()
	rows := make([]TaskRow, 0, len(tasks))
	for _, tk := range tasks {
		rows = append(rows, c.taskRow(tk, last, running, now))
	}
	return rows, nil
}

func activeRunRow(run *ActiveRun) RunRow {
	fired := run.Started.UnixMilli()
	return RunRow{
		ID:          run.RunID,
		TaskID:      run.TaskID,
		Mode:        modeLabel(run.Mode),
		Status:      StatusRunning,
		StatusText:  "运行中",
		Time:        formatStampMs(fired),
		FiredMs:     fired,
		ScheduledMs: run.Scheduled,
		Duration:    "进行中",
		Code:        "—",
		Manual:      run.Manual,
		Active:      true,
	}
}

func recordRow(rec runner.RunRecord) RunRow {
	row := RunRow{
		ID:          rec.RunID,
		TaskID:      rec.TaskID,
		Mode:        modeLabel(rec.Mode),
		Status:      statusOf(rec),
		StatusText:  statusText(rec),
		Time:        formatStampMs(rec.FiredMs),
		FiredMs:     rec.FiredMs,
		FinishedMs:  rec.FinishedMs,
		ScheduledMs: rec.ScheduledMs,
		Duration:    formatMillis(runDuration(rec)),
		Code:        strconv.Itoa(rec.Code),
		Manual:      rec.Manual,
		Error:       rec.Error,
	}
	if !rec.Manual {
		row.SkewMs = floatPtr(rec.SkewMs)
	}
	if rec.HasTaskSkew {
		row.TaskSkewMs = floatPtr(rec.TaskSkewMs)
	}
	return row
}

func modeLabel(mode string) string {
	if mode == "" {
		return string(task.ModeExec)
	}
	return mode
}

// runRows 返回运行列表：正在进行的运行在最前，其余按最新优先排列。
func (c *Core) runRows(taskID string, limit int) ([]RunRow, error) {
	records, err := c.AllRecords()
	if err != nil {
		return nil, err
	}
	active := c.ActiveRuns()
	sort.Slice(active, func(i, j int) bool { return active[i].Started.After(active[j].Started) })

	out := make([]RunRow, 0, len(records)+len(active))
	for _, run := range active {
		if taskID != "" && run.TaskID != taskID {
			continue
		}
		out = append(out, activeRunRow(run))
	}
	for i := len(records) - 1; i >= 0; i-- {
		rec := records[i]
		if taskID != "" && rec.TaskID != taskID {
			continue
		}
		if limit > 0 && len(out) >= limit {
			break
		}
		out = append(out, recordRow(rec))
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func logLineViews(lines []runner.LogLine) []LogLineView {
	out := make([]LogLineView, 0, len(lines))
	for _, line := range lines {
		out = append(out, LogLineView{TS: formatStamp(line.At), Stream: line.Stream, Text: line.Text})
	}
	return out
}
