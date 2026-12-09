package service

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"pulse/internal/clock"
	"pulse/internal/ntp"
)

// ErrSampling 表示上一轮采样还没结束。
var ErrSampling = errors.New("正在采样中，请等待本轮结束")

// samplerOptions 是一轮采样的参数：单台 5 次、间隔 100ms、单次 800ms 超时。
var samplerOptions = ntp.Options{Samples: 5, Interval: 100 * time.Millisecond, Timeout: 800 * time.Millisecond}

// ServerSample 是一台 NTP 服务器在一轮采样中的明细。
type ServerSample struct {
	Addr    string
	Result  ntp.Result
	Samples []ntp.Sample
	Err     error
}

// ErrNotSampled 表示服务器是在上一轮采样之后才加入列表的。
var ErrNotSampled = errors.New("本轮未采样")

// Calibration 是一轮 NTP 采样的结果。
type Calibration struct {
	At      time.Time
	Applied bool
	Offset  time.Duration
	RTT     time.Duration
	Stratum uint8
	Servers []ServerSample
	Err     error
}

// Base 返回 RTT 最小的成功服务器，作为采样曲线的基准源。
func (c Calibration) Base() (ServerSample, bool) {
	var best ServerSample
	found := false
	for _, s := range c.Servers {
		if s.Err != nil {
			continue
		}
		if !found || s.Result.RTT < best.Result.RTT {
			best, found = s, true
		}
	}
	return best, found
}

// NTPSampler 采样 NTP 服务器、把加权偏移应用到时钟，并保留最近一轮的明细。
type NTPSampler struct {
	clk *clock.Clock

	mu        sync.Mutex
	servers   []string
	interval  time.Duration
	last      Calibration
	busy      bool
	onChange  func()
}

func NewNTPSampler(clk *clock.Clock, servers []string, interval time.Duration) *NTPSampler {
	servers = NormalizeServers(servers)
	if len(servers) == 0 {
		servers = append([]string(nil), ntp.DefaultServers...)
	}
	if interval <= 0 {
		interval = time.Duration(DefaultCalibrateMinutes) * time.Minute
	}
	return &NTPSampler{clk: clk, servers: servers, interval: interval}
}

// SetOnChange 注册采样状态变化的回调，采样开始与结束时各调用一次。
func (s *NTPSampler) SetOnChange(fn func()) {
	s.mu.Lock()
	s.onChange = fn
	s.mu.Unlock()
}

func (s *NTPSampler) notify() {
	s.mu.Lock()
	fn := s.onChange
	s.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (s *NTPSampler) SetServers(servers []string) {
	servers = NormalizeServers(servers)
	if len(servers) == 0 {
		servers = append([]string(nil), ntp.DefaultServers...)
	}
	s.mu.Lock()
	s.servers = servers
	s.mu.Unlock()
}

func (s *NTPSampler) SetInterval(d time.Duration) {
	if d <= 0 {
		return
	}
	s.mu.Lock()
	s.interval = d
	s.mu.Unlock()
}

func (s *NTPSampler) Servers() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.servers...)
}

func (s *NTPSampler) Last() Calibration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

func (s *NTPSampler) Busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.busy
}

// Sample 采样全部服务器并把加权偏移应用到时钟；正在采样时立即返回错误。
func (s *NTPSampler) Sample(ctx context.Context) (Calibration, error) {
	s.mu.Lock()
	if s.busy {
		s.mu.Unlock()
		return Calibration{}, ErrSampling
	}
	s.busy = true
	servers := append([]string(nil), s.servers...)
	s.mu.Unlock()
	s.notify()

	cal := s.measure(ctx, servers)

	s.mu.Lock()
	s.busy = false
	s.last = cal
	s.mu.Unlock()
	s.notify()
	return cal, cal.Err
}

func (s *NTPSampler) measure(ctx context.Context, servers []string) Calibration {
	cal := Calibration{At: time.Now(), Servers: make([]ServerSample, len(servers))}
	var wg sync.WaitGroup
	for i, addr := range servers {
		index, server := i, addr
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, samples, err := ntp.MeasureSamples(ctx, server, samplerOptions)
			cal.Servers[index] = ServerSample{Addr: server, Result: res, Samples: samples, Err: err}
		}()
	}
	wg.Wait()

	var results []ntp.Result
	var failures []error
	for _, server := range cal.Servers {
		if server.Err != nil {
			failures = append(failures, server.Err)
			continue
		}
		results = append(results, server.Result)
	}

	agg, err := ntp.Combine(results, failures)
	if err != nil {
		cal.Err = err
		return cal
	}
	s.clk.Apply(agg.Offset, agg.RTT)
	cal.Applied = true
	cal.Offset = agg.Offset
	cal.RTT = agg.RTT
	cal.Stratum = agg.Stratum
	for _, failure := range failures {
		log.Printf("NTP 校准警告（部分服务器不可用）: %v", failure)
	}
	return cal
}

// Calibrate 实现调度器的校准器接口。
func (s *NTPSampler) Calibrate(ctx context.Context) error {
	_, err := s.Sample(ctx)
	return err
}

func (s *NTPSampler) LastCalibration() time.Time {
	return s.clk.LastCalibration()
}

// Run 按间隔自动校准，直到 ctx 被取消。
func (s *NTPSampler) Run(ctx context.Context) {
	for {
		if _, err := s.Sample(ctx); err != nil && ctx.Err() == nil {
			log.Printf("自动校准失败: %v", err)
		}

		s.mu.Lock()
		interval := s.interval
		s.mu.Unlock()

		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
