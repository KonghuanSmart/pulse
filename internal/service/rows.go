package service

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"time"

	"pulse/internal/luaexec"
	"pulse/internal/runner"
	"pulse/internal/task"
	"pulse/locales"
)

const beijingOffset = 8 * 60 * 60

var beijingZone = time.FixedZone("UTC+8", beijingOffset)

// Status 是任务与运行在界面上的状态取值。
type Status string

const (
	StatusNone     Status = ""
	StatusRunning  Status = "running"
	StatusOK       Status = "ok"
	StatusFailed   Status = "failed"
	StatusCanceled Status = "canceled"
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
	ID   string `json:"id"`
	Name string `json:"name"`
	// Script 是脚本库里的 script-id：同一个值的任务共用一份脚本（源任务与克隆体）。
	Script string `json:"script"`
	// ScriptPath 是共用脚本的路径，脚本库不在扫描目录里，界面只能从这里拿到它。
	ScriptPath string `json:"scriptPath"`
	// HasSetup 表示脚本头部声明了 -- @setup，任务支持配置阶段。
	HasSetup      bool       `json:"hasSetup"`
	Cron          string     `json:"cron"`
	Enabled       bool       `json:"enabled"`
	NotifySummary bool       `json:"notifySummary"`
	Running       bool       `json:"running"`
	Next          string     `json:"next"`
	NextAtMs      int64      `json:"nextAtMs"`
	CountdownSec  int        `json:"countdownSec"`
	Status        Status     `json:"status"`
	StatusText    string     `json:"statusText"`
	SkewMs        *float64   `json:"skewMs"`
	Duration      string     `json:"duration"`
	Unavailable   string     `json:"unavailable"`
	Path          string     `json:"path"`
	Params        []ParamRow `json:"params"`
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
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Cron          string            `json:"cron"`
	Values        map[string]string `json:"values"`
	Enabled       *bool             `json:"enabled,omitempty"`
	NotifySummary *bool             `json:"notifySummary,omitempty"`
}

// RunQRRow 是运行中二维码的界面数据：Status 取 pending / scanned / confirmed / expired，
// Waiting 表示这次运行还在等用户扫码或确认，ExpiresAtMs 是倒计时的终点（UTC 毫秒，
// 0 表示不展示倒计时）。运行结束后整条状态消失。
type RunQRRow struct {
	Value       string `json:"value"`
	Title       string `json:"title,omitempty"`
	Hint        string `json:"hint,omitempty"`
	Status      string `json:"status"`
	ExpiresIn   int    `json:"expiresIn,omitempty"`
	ExpiresAtMs int64  `json:"expiresAtMs,omitempty"`
	Waiting     bool   `json:"waiting"`
}

// RunInputButtonRow 是表单字段旁的内嵌动作按钮：Sending 表示回调执行中，
// CooldownEndsMs 是冷却截止时刻（UTC 毫秒，0 表示不在冷却中）。
type RunInputButtonRow struct {
	Label          string `json:"label"`
	CooldownSec    int    `json:"cooldownSec,omitempty"`
	CooldownEndsMs int64  `json:"cooldownEndsMs,omitempty"`
	Sending        bool   `json:"sending,omitempty"`
}

// RunInputFieldRow 是运行中表单的一个字段声明。
type RunInputFieldRow struct {
	Key         string             `json:"key"`
	Label       string             `json:"label"`
	Type        string             `json:"type"`
	Placeholder string             `json:"placeholder,omitempty"`
	MaxLength   int                `json:"maxLength"`
	Required    bool               `json:"required"`
	Button      *RunInputButtonRow `json:"button,omitempty"`
}

// RunInputRow 是运行中待用户提交的表单：只包含请求 id 与字段声明，
// 不包含用户已输入的值。提交时用 RequestID 校验请求是否仍然有效。
type RunInputRow struct {
	RequestID   string             `json:"requestId"`
	Title       string             `json:"title"`
	Hint        string             `json:"hint,omitempty"`
	SubmitLabel string             `json:"submitLabel,omitempty"`
	Fields      []RunInputFieldRow `json:"fields"`
}

type RunRow struct {
	ID     string `json:"id"`
	TaskID string `json:"taskId"`
	// TaskName 是这条运行所属任务的显示名；任务已被删除时退回任务 id，
	// 保证历史记录仍然读得懂。
	TaskName string `json:"taskName"`
	Mode     string `json:"mode"`
	// Phase 只在配置阶段运行时为 "setup"，普通运行留空。
	Phase       string       `json:"phase,omitempty"`
	Status      Status       `json:"status"`
	StatusText  string       `json:"statusText"`
	Time        string       `json:"time"`
	FiredMs     int64        `json:"firedMs"`
	FinishedMs  int64        `json:"finishedMs"`
	ScheduledMs int64        `json:"scheduledMs"`
	Duration    string       `json:"duration"`
	Code        string       `json:"code"`
	Manual      bool         `json:"manual"`
	SkewMs      *float64     `json:"skew"`
	TaskSkewMs  *float64     `json:"taskSkew"`
	Error       string       `json:"error,omitempty"`
	Active      bool         `json:"active"`
	QR          *RunQRRow    `json:"qr,omitempty"`
	Input       *RunInputRow `json:"input,omitempty"`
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
	QR      *RunQRRow     `json:"qr,omitempty"`
}

func statusOf(rec runner.RunRecord) Status {
	switch rec.Status {
	case runner.StatusOK:
		return StatusOK
	case runner.StatusCanceled:
		return StatusCanceled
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
	case runner.StatusCanceled:
		return "已取消"
	case "":
		return "未运行"
	default:
		return "失败"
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

// formatStamp 按本地时区格式化时刻的月日、时分秒与毫秒。
func formatStamp(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.Local().Format("01-02 15:04:05.000")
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
	out := make([]ParamRow, 0, len(tk.Spec.Params))
	for _, p := range tk.Spec.Params {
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

// taskRow 把任务表里的任务与它的最近一次运行整理成任务表的一行。
func (c *Core) taskRow(tk task.Task, last map[string]runner.RunRecord, running map[string]bool, now time.Time) TaskRow {
	row := TaskRow{
		ID:            tk.ID,
		Name:          tk.Name(),
		Script:        tk.Script,
		ScriptPath:    tk.Path,
		HasSetup:      tk.HasSetup,
		Cron:          tk.Cron(),
		Enabled:       tk.Enabled,
		NotifySummary: tk.NotifySummary,
		Running:       running[tk.ID],
		Next:          "—",
		Status:        StatusNone,
		StatusText:    "未运行",
		Duration:      "—",
		Unavailable:   tk.Unavailable,
		Path:          tk.Dir,
		Params:        paramRows(tk),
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

// waitingStatusText 把等待阶段的运行状态写成列表里的文案：等待输入优先，
// 其次按二维码阶段；已确认或没有任何等待时仍是正常的「运行中」。
func waitingStatusText(qr *RunQRRow, input *RunInputRow) string {
	if input != nil {
		return locales.InputWaiting()
	}
	if qr == nil {
		return "运行中"
	}
	switch qr.Status {
	case luaexec.QRPending:
		return "等待扫码"
	case luaexec.QRScanned:
		return "已扫码待确认"
	case luaexec.QRExpired:
		return "扫码已过期"
	}
	return "运行中"
}

// activeRunRow 把一次活动运行整理成运行列表的一行：等待输入或扫码的运行按等待阶段改文案，
// 但仍是活动运行，Status、Active 与计时口径都不变。
func activeRunRow(run *ActiveRun, taskName string) RunRow {
	fired := run.Started.UnixMilli()
	qr := run.QR()
	input := run.Input()
	return RunRow{
		ID:          run.RunID,
		TaskID:      run.TaskID,
		TaskName:    taskName,
		Mode:        modeLabel(runner.ModeLua),
		Phase:       run.Phase,
		Status:      StatusRunning,
		StatusText:  waitingStatusText(qr, input),
		Time:        formatStampMs(fired),
		FiredMs:     fired,
		ScheduledMs: run.Scheduled,
		Duration:    "进行中",
		Code:        "—",
		Manual:      run.Manual,
		Active:      true,
		QR:          qr,
		Input:       input,
	}
}

func recordRow(rec runner.RunRecord, taskName string) RunRow {
	row := RunRow{
		ID:          rec.RunID,
		TaskID:      rec.TaskID,
		TaskName:    taskName,
		Mode:        modeLabel(rec.Mode),
		Phase:       rec.Phase,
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
		return runner.ModeLua
	}
	return mode
}

// taskNames 返回任务 ID → 显示名，用于给运行记录补任务名。
func (c *Core) taskNames() map[string]string {
	tasks := c.Tasks()
	names := make(map[string]string, len(tasks))
	for _, tk := range tasks {
		names[tk.ID] = tk.Name()
	}
	return names
}

// runTaskName 返回运行所属的任务名；任务已被删除时退回 taskID。
func runTaskName(names map[string]string, taskID string) string {
	if name := names[taskID]; name != "" {
		return name
	}
	return taskID
}

// runRows 返回运行列表：正在进行的运行在最前，其余按最新优先排列。
// 每条运行都带上任务名：日志与运行记录按 taskID 分目录，同一脚本的多个任务靠它区分。
func (c *Core) runRows(taskID string, limit int) ([]RunRow, error) {
	records, err := c.AllRecords()
	if err != nil {
		return nil, err
	}
	names := c.taskNames()
	active := c.ActiveRuns()
	sort.Slice(active, func(i, j int) bool { return active[i].Started.After(active[j].Started) })

	out := make([]RunRow, 0, len(records)+len(active))
	for _, run := range active {
		if taskID != "" && run.TaskID != taskID {
			continue
		}
		out = append(out, activeRunRow(run, runTaskName(names, run.TaskID)))
	}
	for i := len(records) - 1; i >= 0; i-- {
		rec := records[i]
		if taskID != "" && rec.TaskID != taskID {
			continue
		}
		if limit > 0 && len(out) >= limit {
			break
		}
		out = append(out, recordRow(rec, runTaskName(names, rec.TaskID)))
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
