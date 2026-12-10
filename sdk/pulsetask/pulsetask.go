// Package pulsetask 是 pulse 面板的任务侧 SDK。
//
// 任务只需实现 describe 的元数据与 Exec / Serve 回调，调用 Main 后 SDK 会按
// docs/protocol.md 自动实现 describe、exec、serve 三个子命令。
//
//	func main() {
//		pulsetask.Main(pulsetask.Task{
//			Name: "示例任务",
//			Cron: "*/10 * * * * *",
//			Mode: "both",
//			Exec: func(ctx context.Context, r pulsetask.Run) error {
//				fmt.Println("hello from", r.RunID)
//				return nil
//			},
//		})
//	}
package pulsetask

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

// Param 是任务声明的参数。
type Param struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Type     string   `json:"type"`
	Required bool     `json:"required"`
	Default  string   `json:"default"`
	Secret   bool     `json:"secret"`
	Options  []string `json:"options,omitempty"`
}

// Task 描述一个任务。
type Task struct {
	// Protocol 是协议版本，0 表示当前版本 1。
	Protocol int
	Name     string
	Desc     string
	// Cron 支持 6 段（秒 分 时 日 月 周）或 5 段（分 时 日 月 周）。
	Cron string
	// TimeoutSec 是单次执行超时。exec、serve 模式下 0 表示不限；
	// Lua 任务未声明或声明为 0 时使用 runner 包内置的默认上限。
	TimeoutSec int
	// Mode 取 exec、serve、both，空表示 exec。
	Mode   string
	Params []Param

	// Exec 在 exec 模式下被调用。
	Exec func(ctx context.Context, r Run) error
	// Serve 在 serve 模式下被调用；为 nil 时 serve 触发的运行都以失败结束。
	Serve func(ctx context.Context, r Run) error
}

// Run 是一次运行。
type Run struct {
	RunID string
	// TargetMs 是面板给出的目标时刻（UTC 毫秒）。任务不应再自行向 NTP 校时。
	TargetMs int64
	Params   map[string]string

	timing *timing
}

// SkewMs 返回当前时刻相对 TargetMs 的偏差，正数表示晚于目标。
func (r Run) SkewMs() float64 {
	return nowMs() - float64(r.TargetMs)
}

// WaitTarget 睡到 TargetMs：先 sleep 到目标前 3ms，再 busy-wait 收尾，返回结束时的偏差。
// 面板已经做过时钟校准，任务只负责本地收尾等待。
func (r Run) WaitTarget() float64 {
	target := time.UnixMilli(r.TargetMs)
	const lead = 3 * time.Millisecond
	if d := time.Until(target) - lead; d > 0 {
		time.Sleep(d)
	}
	for time.Now().Before(target) {
	}
	skew := r.SkewMs()
	if r.timing != nil {
		r.timing.setSkew(skew)
	}
	return skew
}

// timing 记录任务自报的起始偏差。
type timing struct {
	mu   sync.Mutex
	skew float64
}

func newTiming(targetMs int64) *timing {
	return &timing{skew: nowMs() - float64(targetMs)}
}

func (t *timing) setSkew(skew float64) {
	t.mu.Lock()
	t.skew = skew
	t.mu.Unlock()
}

func (t *timing) get() float64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.skew
}

// errUsage 表示调用方用错了子命令或参数，对应退出码 2。
var errUsage = errors.New("usage")

// Main 解析子命令并运行任务，出错时以对应退出码结束进程。
func Main(t Task) {
	if err := run(t, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		if errors.Is(err, errUsage) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}

func run(t Task, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("%w: 需要子命令 describe、exec 或 serve", errUsage)
	}
	switch args[0] {
	case "describe":
		return runDescribe(t)
	case "exec":
		return runExec(t, args[1:])
	case "serve":
		return runServe(t, args[1:])
	default:
		return fmt.Errorf("%w: 未知子命令 %q，可用 describe、exec、serve", errUsage, args[0])
	}
}

type describeDoc struct {
	Protocol   int     `json:"protocol"`
	Name       string  `json:"name"`
	Desc       string  `json:"desc"`
	Cron       string  `json:"cron"`
	TimeoutSec int     `json:"timeout_sec"`
	Mode       string  `json:"mode"`
	Params     []Param `json:"params"`
}

func (t Task) doc() (describeDoc, error) {
	doc := describeDoc{
		Protocol:   t.Protocol,
		Name:       t.Name,
		Desc:       t.Desc,
		Cron:       t.Cron,
		TimeoutSec: t.TimeoutSec,
		Mode:       t.Mode,
		Params:     t.Params,
	}
	if doc.Protocol == 0 {
		doc.Protocol = 1
	}
	if doc.Mode == "" {
		doc.Mode = "exec"
	}
	if strings.TrimSpace(doc.Name) == "" {
		return doc, fmt.Errorf("任务的 Name 不能为空")
	}
	if strings.TrimSpace(doc.Cron) == "" {
		return doc, fmt.Errorf("任务的 Cron 不能为空")
	}
	switch doc.Mode {
	case "exec", "serve", "both":
	default:
		return doc, fmt.Errorf("任务的 Mode 为 %q，只允许 exec、serve 或 both", doc.Mode)
	}
	if doc.Params == nil {
		doc.Params = []Param{}
	}
	return doc, nil
}

func runDescribe(t Task) error {
	doc, err := t.doc()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("describe 序列化失败: %w", err)
	}
	fmt.Fprintln(os.Stdout, string(raw))
	return nil
}

func runExec(t Task, args []string) error {
	fs := flag.NewFlagSet("exec", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	runID := fs.String("run-id", "", "本次运行 ID")
	targetMs := fs.Int64("target-ms", 0, "本次触发的目标时刻（UTC 毫秒）")
	var params paramFlags
	fs.Var(&params, "param", "用户参数，可重复")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w: exec 参数解析失败: %v", errUsage, err)
	}

	ctx, stop := signalContext()
	defer stop()

	r := Run{RunID: *runID, TargetMs: *targetMs, Params: params.values(), timing: newTiming(*targetMs)}
	if t.Exec == nil {
		return fmt.Errorf("任务没有实现 Exec")
	}
	if err := t.Exec(ctx, r); err != nil {
		return err
	}
	return nil
}

// paramFlags 解析重复出现的 --param k=v。
type paramFlags struct {
	items []string
}

func (p *paramFlags) String() string { return strings.Join(p.items, ",") }

func (p *paramFlags) Set(v string) error {
	p.items = append(p.items, v)
	return nil
}

func (p *paramFlags) values() map[string]string {
	out := make(map[string]string, len(p.items))
	for _, item := range p.items {
		key, value, ok := strings.Cut(item, "=")
		if !ok {
			out[item] = ""
			continue
		}
		out[key] = value
	}
	return out
}

// nowMs 返回带小数毫秒的当前 UTC 时间。
func nowMs() float64 {
	return float64(time.Now().UnixNano()) / 1e6
}
