package clock

import (
	"context"
	"testing"
	"time"
)

func TestNowAppliesOffset(t *testing.T) {
	c := New()
	local := time.Now()
	c.Apply(250*time.Millisecond, 4*time.Millisecond)

	diff := c.Now().Sub(local)
	if diff < 240*time.Millisecond || diff > 500*time.Millisecond {
		t.Fatalf("Now() 与本地时钟差 %v，期望约 +250ms", diff)
	}
	if got := c.Offset(); got != 250*time.Millisecond {
		t.Fatalf("Offset() = %v，期望 250ms", got)
	}
	if got := c.RTT(); got != 4*time.Millisecond {
		t.Fatalf("RTT() = %v，期望 4ms", got)
	}
	if got := c.LastCalibration(); got.IsZero() {
		t.Fatal("LastCalibration() 不应为零值")
	}
}

func TestWaitUntilHitWithin5ms(t *testing.T) {
	c := New()
	target := c.Now().Add(50 * time.Millisecond)

	fired := c.WaitUntil(target)

	diff := fired.Sub(target)
	if diff < 0 {
		diff = -diff
	}
	if diff > 5*time.Millisecond {
		t.Fatalf("WaitUntil 偏差 %v，期望不超过 5ms", diff)
	}
}

func TestWaitUntilWithOffset(t *testing.T) {
	c := New()
	c.Apply(-120*time.Millisecond, 3*time.Millisecond)
	// target 以校准后的时钟为基准，偏移应当被等待逻辑抵消。
	target := c.Now().Add(50 * time.Millisecond)

	fired := c.WaitUntil(target)

	diff := fired.Sub(target)
	if diff < 0 {
		diff = -diff
	}
	if diff > 5*time.Millisecond {
		t.Fatalf("带偏移时 WaitUntil 偏差 %v，期望不超过 5ms", diff)
	}
}

func TestWaitUntilContextCancel(t *testing.T) {
	c := New()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(10 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	if _, err := c.WaitUntilContext(ctx, c.Now().Add(2*time.Second)); err == nil {
		t.Fatal("取消后应当返回错误")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("取消耗时 %v，期望立即返回", elapsed)
	}
}

func TestDriftDirection(t *testing.T) {
	c := New()
	if _, ok := c.Drift(); ok {
		t.Fatal("只有一次校准记录时不应给出漂移")
	}
	c.Apply(10*time.Millisecond, time.Millisecond)
	// Windows 上 Go 的单调时钟读数按约 0.5ms 更新，这里留出一点时间让读数前进。
	time.Sleep(2 * time.Millisecond)
	c.Apply(20*time.Millisecond, time.Millisecond)

	drift, ok := c.Drift()
	if !ok {
		t.Fatal("两次校准后应当能估算漂移")
	}
	if drift.RatePPM <= 0 {
		t.Fatalf("偏移在增大，漂移速率应为正，实际 %v", drift.RatePPM)
	}
	if len(c.History()) != 2 {
		t.Fatalf("校准历史长度 = %d，期望 2", len(c.History()))
	}
}
