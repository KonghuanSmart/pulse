package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"pulse/internal/luaexec"
	"pulse/internal/runner"
)

const (
	notifyTargetTimeout          = 10 * time.Second
	maxNotifyMessageRunes        = 2000
	maxNotifyErrorRunes          = 200
	maxNotifyFailureSummaryRunes = 300
)

// NotifyResult 是最近一次批量摘要发送的结果，供界面展示，不含令牌。
type NotifyResult struct {
	AtMs    int64  `json:"atMs"`
	OK      bool   `json:"ok"`
	Summary string `json:"summary"`
}

type notifyTaskStat struct {
	name       string
	ok         int
	failed     int
	timeout    int
	canceled   int
	durationMs int64
	lastError  string
}

type notifier struct {
	core *Core

	mu    sync.Mutex
	batch map[string]*notifyTaskStat
	last  *NotifyResult
	wake  chan struct{}
}

func newNotifier(core *Core) *notifier {
	return &notifier{core: core, wake: make(chan struct{}, 1)}
}

func (n *notifier) run(ctx context.Context) {
	timer := time.NewTimer(n.interval())
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-n.wake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(n.interval())
		case <-timer.C:
			n.flush(ctx)
			timer.Reset(n.interval())
		}
	}
}

func (n *notifier) interval() time.Duration {
	if n.core == nil {
		return DefaultNotifyIntervalSec * time.Second
	}
	return time.Duration(n.core.Settings().notifyIntervalSec()) * time.Second
}

func (n *notifier) settingsChanged() {
	select {
	case n.wake <- struct{}{}:
	default:
	}
}

func (n *notifier) observe(rec runner.RunRecord, taskName string) {
	if !isNotifyRunStatus(rec.Status) {
		return
	}
	durationMs := int64(0)
	if rec.FiredMs > 0 && rec.FinishedMs > rec.FiredMs {
		durationMs = rec.FinishedMs - rec.FiredMs
	}
	name := strings.TrimSpace(taskName)
	if name == "" {
		name = rec.TaskID
	}
	errText := truncateRunes(singleLineText(rec.Error), maxNotifyErrorRunes)

	n.mu.Lock()
	defer n.mu.Unlock()
	if n.batch == nil {
		n.batch = make(map[string]*notifyTaskStat)
	}
	stat := n.batch[rec.TaskID]
	if stat == nil {
		stat = &notifyTaskStat{}
		n.batch[rec.TaskID] = stat
	}
	stat.name = name
	switch rec.Status {
	case runner.StatusOK:
		stat.ok++
	case runner.StatusFailed:
		stat.failed++
	case runner.StatusTimeout:
		stat.timeout++
	case runner.StatusCanceled:
		stat.canceled++
	}
	stat.durationMs += durationMs
	if errText != "" {
		stat.lastError = errText
	}
}

func isNotifyRunStatus(status string) bool {
	switch status {
	case runner.StatusOK, runner.StatusFailed, runner.StatusTimeout, runner.StatusCanceled:
		return true
	default:
		return false
	}
}

func (n *notifier) takeBatch() map[string]*notifyTaskStat {
	n.mu.Lock()
	defer n.mu.Unlock()
	batch := n.batch
	n.batch = nil
	return batch
}

func (n *notifier) clearBatch() {
	n.mu.Lock()
	n.batch = nil
	n.mu.Unlock()
}

func (n *notifier) recordResult(result NotifyResult) {
	n.mu.Lock()
	n.last = &result
	n.mu.Unlock()
}

func (n *notifier) lastResult() *NotifyResult {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.last == nil {
		return nil
	}
	copied := *n.last
	return &copied
}

func (c *Core) notifyResult() *NotifyResult {
	if c.notify == nil {
		return nil
	}
	return c.notify.lastResult()
}

// observeRunRecord 把一次已完成的正式运行计入 QQ 通知批次；配置阶段与未开启推送的任务不计入。
func (c *Core) observeRunRecord(rec runner.RunRecord) {
	if c.notify == nil || rec.Phase == luaexec.PhaseSetup {
		return
	}
	cfg := c.Settings()
	if !cfg.NotifyEnabled || !hasEnabledNotifyTarget(cfg.NotifyTargets) {
		return
	}
	tk, ok := c.Task(rec.TaskID)
	if !ok || !tk.NotifySummary {
		return
	}
	c.notify.observe(rec, tk.Name())
}

func (n *notifier) flush(ctx context.Context) {
	batch := n.takeBatch()
	if len(batch) == 0 {
		return
	}
	cfg := n.core.Settings()
	if !cfg.NotifyEnabled {
		return
	}
	targets := enabledNotifyTargets(cfg.NotifyTargets)
	if len(targets) == 0 {
		return
	}
	atMs := time.Now().UnixMilli()
	if cfg.NotifyTokenEnc != "" && cfg.NotifyToken == "" {
		summary := "已保存的访问令牌无法解密，请重新填写后再保存"
		n.recordResult(NotifyResult{AtMs: atMs, OK: false, Summary: summary})
		log.Printf("QQ 通知未发送：%s", summary)
		return
	}
	if err := ValidateNotifyToken(cfg.NotifyToken); err != nil {
		summary := "访问令牌含换行或控制字符，请重新保存"
		n.recordResult(NotifyResult{AtMs: atMs, OK: false, Summary: summary})
		log.Printf("QQ 通知未发送：%s", summary)
		return
	}
	n.sendMessage(ctx, cfg, targets, buildNotifyMessage(batch), atMs)
}

func (n *notifier) sendMessage(ctx context.Context, cfg Settings, targets []NotifyTarget, message string, atMs int64) {
	client := &http.Client{Timeout: notifyTargetTimeout}
	baseURL := cfg.notifyURL()
	token := cfg.NotifyToken
	results := make([]error, len(targets))
	var wg sync.WaitGroup
	for i, target := range targets {
		wg.Add(1)
		go func(i int, target NotifyTarget) {
			defer wg.Done()
			results[i] = sendNotifyTarget(ctx, client, baseURL, token, message, target)
		}(i, target)
	}
	wg.Wait()

	failed := 0
	parts := make([]string, 0, len(targets))
	for i, err := range results {
		if err != nil {
			failed++
			parts = append(parts, fmt.Sprintf("%s %s（%s）", notifyTargetTypeText(targets[i].Type), targets[i].ID, err.Error()))
		}
	}
	result := NotifyResult{AtMs: atMs, OK: failed == 0}
	if failed == 0 {
		result.Summary = fmt.Sprintf("已发送到 %d 个目标", len(targets))
	} else {
		result.Summary = fmt.Sprintf("成功 %d/%d 个目标，失败：%s",
			len(targets)-failed, len(targets),
			truncateRunes(singleLineText(strings.Join(parts, "；")), maxNotifyFailureSummaryRunes))
		log.Printf("QQ 通知批量摘要发送失败：%s", result.Summary)
	}
	n.recordResult(result)
}

func sendNotifyTarget(ctx context.Context, client *http.Client, baseURL, token, message string, target NotifyTarget) error {
	if err := ValidateNotifyToken(token); err != nil {
		return err
	}
	typ := strings.ToLower(strings.TrimSpace(target.Type))
	if typ != NotifyTargetGroup && typ != NotifyTargetPrivate {
		return errors.New("目标类型无效")
	}
	idText := strings.TrimSpace(target.ID)
	if err := ValidateQQID(idText); err != nil {
		return errors.New("目标 ID 无效")
	}
	id, err := strconv.ParseInt(idText, 10, 64)
	if err != nil || id <= 0 {
		return errors.New("目标 ID 无效")
	}

	action := "send_private_msg"
	payload := map[string]any{"user_id": id, "message": message}
	if typ == NotifyTargetGroup {
		action = "send_group_msg"
		payload = map[string]any{"group_id": id, "message": message}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return errors.New("构造请求失败")
	}

	reqCtx, cancel := context.WithTimeout(ctx, notifyTargetTimeout)
	defer cancel()
	endpoint := strings.TrimRight(baseURL, "/") + "/" + action
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return errors.New("OneBot 地址无效，请检查地址格式与端口")
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := client.Do(req)
	if err != nil {
		return errors.New(transportFailureReason(err, reqCtx, token))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		detail := truncateRunes(singleLineText(redactToken(err.Error(), token)), 120)
		if detail == "" {
			return errors.New("读取 OneBot 响应失败")
		}
		return errors.New("读取 OneBot 响应失败：" + detail)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if summary := responseFailureSummary(raw, token); summary != "" {
			return fmt.Errorf("HTTP %d：%s", resp.StatusCode, summary)
		}
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var reply struct {
		Status  string `json:"status"`
		Retcode *int   `json:"retcode"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		detail := truncateRunes(singleLineText(err.Error()), 80)
		if detail == "" {
			return errors.New("OneBot 响应不是合法 JSON")
		}
		return errors.New("OneBot 响应不是合法 JSON：" + detail)
	}
	if reply.Status != "ok" {
		if summary := responseFailureSummary(raw, token); summary != "" {
			return errors.New("接口返回失败：" + summary)
		}
		code := 0
		if reply.Retcode != nil {
			code = *reply.Retcode
		}
		return fmt.Errorf("接口返回失败（status=%q retcode=%d）", truncateRunes(singleLineText(redactToken(reply.Status, token)), 24), code)
	}
	if reply.Retcode != nil && *reply.Retcode != 0 {
		return fmt.Errorf("接口返回失败（retcode=%d）", *reply.Retcode)
	}
	return nil
}

func transportFailureReason(err error, requestCtx context.Context, token string) string {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(requestCtx.Err(), context.DeadlineExceeded) {
		return "请求超时"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "请求超时"
	}
	if errors.Is(err, context.Canceled) || errors.Is(requestCtx.Err(), context.Canceled) {
		return "请求已取消"
	}
	cause := err
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		cause = urlErr.Err
	}
	var dnsErr *net.DNSError
	if errors.As(cause, &dnsErr) {
		return "域名解析失败"
	}
	text := strings.ToLower(cause.Error())
	switch {
	case strings.Contains(text, "invalid header"), strings.Contains(text, "header field"), strings.Contains(text, "header value"):
		return "请求头含非法字符，请检查访问令牌"
	case strings.Contains(text, "tls"), strings.Contains(text, "x509"), strings.Contains(text, "certificate"):
		return "TLS 握手失败，请检查地址协议与证书"
	case strings.Contains(text, "connection refused"), strings.Contains(text, "no connection could be made"),
		strings.Contains(text, "actively refused"), strings.Contains(text, "connectex"):
		return "连接被拒绝（OneBot 服务未启动或端口不对）"
	case strings.Contains(text, "no such host"):
		return "域名解析失败"
	default:
		detail := truncateRunes(singleLineText(redactToken(cause.Error(), token)), 120)
		if detail == "" {
			return "网络请求失败"
		}
		return "网络请求失败：" + detail
	}
}

func responseFailureSummary(raw []byte, token string) string {
	var reply struct {
		Status  string `json:"status"`
		Retcode *int   `json:"retcode"`
		Message string `json:"message"`
		Wording string `json:"wording"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return ""
	}
	parts := make([]string, 0, 3)
	if status := truncateRunes(singleLineText(redactToken(reply.Status, token)), 24); status != "" {
		parts = append(parts, "status="+status)
	}
	if reply.Retcode != nil {
		parts = append(parts, fmt.Sprintf("retcode=%d", *reply.Retcode))
	}
	msg := reply.Wording
	if msg == "" {
		msg = reply.Message
	}
	if msg = truncateRunes(singleLineText(redactToken(msg, token)), 120); msg != "" {
		parts = append(parts, msg)
	}
	return strings.Join(parts, " ")
}

func redactToken(text, token string) string {
	if token == "" {
		return text
	}
	return strings.ReplaceAll(text, token, "<已隐藏>")
}

func enabledNotifyTargets(list []NotifyTarget) []NotifyTarget {
	out := make([]NotifyTarget, 0, len(list))
	for _, target := range list {
		if !target.Enabled {
			continue
		}
		out = append(out, NotifyTarget{
			Type:    strings.ToLower(strings.TrimSpace(target.Type)),
			ID:      strings.TrimSpace(target.ID),
			Enabled: true,
		})
	}
	return out
}

func hasEnabledNotifyTarget(list []NotifyTarget) bool {
	for _, target := range list {
		if target.Enabled {
			return true
		}
	}
	return false
}

func buildNotifyMessage(batch map[string]*notifyTaskStat) string {
	ids := make([]string, 0, len(batch))
	for id := range batch {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := batch[ids[i]], batch[ids[j]]
		if a.name != b.name {
			return a.name < b.name
		}
		return ids[i] < ids[j]
	})

	header := "Pulse 运行摘要"
	budget := maxNotifyMessageRunes - utf8.RuneCountInString(header) - 1
	lines := make([]string, 0, len(ids))
	omitted := 0
	for idx, id := range ids {
		stat := batch[id]
		line := fmt.Sprintf("- %s：成功 %d，失败 %d，超时 %d，已取消 %d，耗时 %s",
			stat.name, stat.ok, stat.failed, stat.timeout, stat.canceled, formatNotifyDuration(stat.durationMs))
		if stat.lastError != "" {
			line += "\n  最近错误：" + stat.lastError
		}
		cost := utf8.RuneCountInString(line) + 1
		if cost > budget {
			omitted = len(ids) - idx
			break
		}
		lines = append(lines, line)
		budget -= cost
	}
	if omitted > 0 {
		lines = append(lines, fmt.Sprintf("（内容过长，其余 %d 个任务未列出）", omitted))
	}
	return truncateRunes(strings.Join(append([]string{header}, lines...), "\n"), maxNotifyMessageRunes)
}

func formatNotifyDuration(ms int64) string {
	if ms <= 0 {
		return "0 ms"
	}
	return formatMillis(float64(ms))
}

func singleLineText(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func truncateRunes(text string, limit int) string {
	if limit <= 0 {
		return ""
	}
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	if limit == 1 {
		return "…"
	}
	return string(runes[:limit-1]) + "…"
}
