// Package clock 维护「本地时钟相对 UTC 的偏移」，提供应用偏移后的 Now()
// 与毫秒级 WaitUntil，并记录每次校准的单调时钟读数用于漂移估算。
package clock

import (
	"context"
	"sync"
	"time"
)

// busyWaitLead 是 sleep 的收尾余量：sleep 到目标前 3ms，再用 busy-wait 收尾。
// Windows 上 Go 的 time.Sleep 精度约 0.5–1ms，留 3ms 足以吸收一次调度抖动。
const busyWaitLead = 3 * time.Millisecond

// Calibration 是一次校准记录。Monotonic 是以本 Clock 创建时刻为原点的单调时钟读数，
// 用于在不信任系统墙钟的情况下估算漂移。
type Calibration struct {
	Wall      time.Time
	Monotonic time.Duration
	Offset    time.Duration
	RTT       time.Duration
}

// Drift 是两个校准点之间估算出的漂移。
type Drift struct {
	// RatePPM 是本地时钟相对 UTC 的漂移速率（百万分之一）。
	RatePPM float64
	Span    time.Duration
	From    time.Time
	To      time.Time
}

// Clock 是带 NTP 偏移的时钟。零值不可用，请用 New 构造。
type Clock struct {
	mu         sync.RWMutex
	origin     time.Time
	offset     time.Duration
	rtt        time.Duration
	calibrated time.Time
	history    []Calibration
}

// historyLimit 是保留的校准记录条数上限，够估算漂移又不至于无界增长。
const historyLimit = 240

// New 创建尚未校准的时钟（偏移为 0）。
func New() *Clock {
	return &Clock{origin: time.Now()}
}

// Apply 应用一次校准结果并记录到历史。
func (c *Clock) Apply(offset, rtt time.Duration) {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.offset = offset
	c.rtt = rtt
	c.calibrated = now
	c.history = append(c.history, Calibration{
		Wall:      now,
		Monotonic: c.monotonic(now),
		Offset:    offset,
		RTT:       rtt,
	})
	if len(c.history) > historyLimit {
		c.history = append(c.history[:0], c.history[len(c.history)-historyLimit:]...)
	}
}

// Offset 返回当前偏移。
func (c *Clock) Offset() time.Duration {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.offset
}

// RTT 返回当前偏移所依据的往返时延。
func (c *Clock) RTT() time.Duration {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.rtt
}

// LastCalibration 返回最近一次校准的本地墙钟时刻，零值表示从未校准。
func (c *Clock) LastCalibration() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.calibrated
}

// Now 返回应用偏移后的 UTC 时刻。
func (c *Clock) Now() time.Time {
	c.mu.RLock()
	offset := c.offset
	c.mu.RUnlock()
	return time.Now().Add(offset).UTC()
}

// NowMs 返回应用偏移后的 UTC 毫秒，作为跨模块边界的统一时间表示。
func (c *Clock) NowMs() int64 {
	return c.Now().UnixMilli()
}

// WaitUntil 睡到 target（UTC 时刻，已含校准偏移），返回实际触发时刻。
func (c *Clock) WaitUntil(target time.Time) time.Time {
	fired, _ := c.WaitUntilContext(context.Background(), target)
	return fired
}

// WaitUntilContext 与 WaitUntil 相同，但中途可以取消。
// 取消时返回错误，收尾的 busy-wait 只有 3ms，不再检查 ctx。
//
// deadline 用进入等待时的偏移算出；返回的触发时刻用返回那一刻的偏移换算，
// 是对「实际发射时刻」的最佳估计。因此调用方用 fired.Sub(target) 得到的就是
// 这次触发的真实误差（包括等待期间新完成的校准带来的偏移变化），
// 而不是「旧 deadline 与此刻时钟」两者混用的伪差值。
func (c *Clock) WaitUntilContext(ctx context.Context, target time.Time) (time.Time, error) {
	c.mu.RLock()
	offset := c.offset
	c.mu.RUnlock()

	now := time.Now()
	// deadline 带上 time.Now 的单调时钟读数，避免等待期间系统墙钟被改动影响。
	deadline := now.Add(target.Sub(now.Add(offset)))

	if remain := time.Until(deadline) - busyWaitLead; remain > 0 {
		timer := time.NewTimer(remain)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return time.Time{}, ctx.Err()
		}
	}

	for time.Now().Before(deadline) {
	}
	return c.Now(), nil
}

// Drift 用最早与最近的校准记录估算漂移。少于两次记录时返回 false。
func (c *Clock) Drift() (Drift, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.history) < 2 {
		return Drift{}, false
	}
	first := c.history[0]
	last := c.history[len(c.history)-1]
	span := last.Monotonic - first.Monotonic
	if span <= 0 {
		return Drift{}, false
	}
	return Drift{
		RatePPM: float64(last.Offset-first.Offset) / float64(span) * 1e6,
		Span:    span,
		From:    first.Wall,
		To:      last.Wall,
	}, true
}

// History 返回校准记录的副本。
func (c *Clock) History() []Calibration {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]Calibration, len(c.history))
	copy(out, c.history)
	return out
}

func (c *Clock) monotonic(now time.Time) time.Duration {
	// 两个 time.Now() 都带单调读数，Sub 会使用单调时钟。
	return now.Sub(c.origin)
}
