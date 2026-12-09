package scheduler

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"pulse/internal/clock"
	"pulse/internal/ntp"
)

// NTPCalibrator 用 SNTP 采样结果更新时钟偏移。
type NTPCalibrator struct {
	clk     *clock.Clock
	servers []string
	opts    ntp.Options

	mu sync.Mutex
}

// NewNTPCalibrator 创建校准器。servers 为空时使用 ntp.DefaultServers。
func NewNTPCalibrator(clk *clock.Clock, servers []string, opts ntp.Options) *NTPCalibrator {
	if len(servers) == 0 {
		servers = ntp.DefaultServers
	}
	return &NTPCalibrator{clk: clk, servers: servers, opts: opts}
}

// Calibrate 采样全部服务器并把加权偏移应用到时钟。
func (c *NTPCalibrator) Calibrate(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	agg, err := ntp.MeasureServers(ctx, c.servers, c.opts)
	if err != nil {
		return fmt.Errorf("NTP 校准失败: %w", err)
	}
	for _, failure := range agg.Failures {
		log.Printf("NTP 校准警告（部分服务器不可用）: %v", failure)
	}
	c.clk.Apply(agg.Offset, agg.RTT)
	log.Printf("NTP 校准完成: offset=%.2fms rtt=%.2fms stratum=%d 服务器数=%d", millis(agg.Offset), millis(agg.RTT), agg.Stratum, len(agg.Results))
	return nil
}

// LastCalibration 返回最近一次校准的本地墙钟时刻。
func (c *NTPCalibrator) LastCalibration() time.Time {
	return c.clk.LastCalibration()
}
