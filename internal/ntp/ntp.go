// Package ntp 实现 RFC 5905 的 SNTP 客户端（48 字节 UDP 报文），
// 计算本地时钟相对服务器的偏移与往返时延，并做单机多次采样与多机 RTT 加权合并。
package ntp

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net"
	"strings"
	"time"
)

const (
	packetSize = 48

	// ntpEpochOffset 是 NTP 纪元（1900-01-01）到 Unix 纪元的秒数。
	ntpEpochOffset = 2208988800

	// maxOutlierFactor 是离群样本的判定倍数：RTT 超过最小 RTT 该倍数的样本被剔除。
	maxOutlierFactor = 3

	defaultPort = "123"
)

// Options 是采样参数，零值字段由默认值补齐。
type Options struct {
	// Samples 是单台服务器的采样次数。
	Samples int
	// Interval 是相邻两次采样的间隔。
	Interval time.Duration
	// Timeout 是单次采样的读写超时。
	Timeout time.Duration
}

func (o Options) withDefaults() Options {
	if o.Samples <= 0 {
		o.Samples = 8
	}
	if o.Interval <= 0 {
		o.Interval = 200 * time.Millisecond
	}
	if o.Timeout <= 0 {
		o.Timeout = 2 * time.Second
	}
	return o
}

// Sample 是一次 SNTP 交换的结果。t1/t4 是本地时钟，t2/t3 是服务器回包中的时间戳。
type Sample struct {
	T1      time.Time
	T2      time.Time
	T3      time.Time
	T4      time.Time
	Offset  time.Duration
	RTT     time.Duration
	Stratum uint8
}

// Result 是一台服务器一轮采样的结果。
type Result struct {
	Server string
	Offset time.Duration
	RTT    time.Duration
	// Jitter 是参与决策的样本偏移相对选中值的标准差。
	Jitter  time.Duration
	Stratum uint8
	// Samples 是成功完成的采样次数，Kept 是剔除离群后参与决策的次数。
	Samples int
	Kept    int
}

// Aggregate 是多台服务器合并后的结果。
type Aggregate struct {
	Offset time.Duration
	RTT    time.Duration
	// Stratum 是参与合并的服务器里最好的层数。
	Stratum uint8
	// Results 是每台服务器各自的成功结果。
	Results []Result
	// Failures 是失败服务器的原因，成功至少一台时也返回便于诊断。
	Failures []error
}

// computeSample 按 RFC 5905 计算偏移与往返时延：
//
//	offset = ((t2-t1) + (t3-t4)) / 2
//	rtt    = (t4-t1) - (t3-t2)
func computeSample(t1, t2, t3, t4 time.Time, stratum uint8) Sample {
	return Sample{
		T1:      t1,
		T2:      t2,
		T3:      t3,
		T4:      t4,
		Offset:  (t2.Sub(t1) + t3.Sub(t4)) / 2,
		RTT:     t4.Sub(t1) - t3.Sub(t2),
		Stratum: stratum,
	}
}

// Query 对一台服务器做一次 SNTP 交换。
func Query(ctx context.Context, server string, timeout time.Duration) (Sample, error) {
	addr, err := normalizeServer(server)
	if err != nil {
		return Sample{}, err
	}
	dialer := net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "udp", addr)
	if err != nil {
		return Sample{}, fmt.Errorf("NTP 服务器 %s 连接失败: %w", server, err)
	}
	defer conn.Close()

	deadline := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return Sample{}, fmt.Errorf("NTP 服务器 %s 设置超时失败: %w", server, err)
	}

	req := make([]byte, packetSize)
	// LI = 0（无闰秒警告），VN = 4，Mode = 3（客户端）。
	req[0] = 0<<6 | 4<<3 | 3

	t1 := time.Now()
	encodeTimestamp(req[40:], t1)
	if _, err := conn.Write(req); err != nil {
		return Sample{}, fmt.Errorf("NTP 服务器 %s 发送请求失败: %w", server, err)
	}

	buf := make([]byte, packetSize)
	n, err := conn.Read(buf)
	t4 := time.Now()
	if err != nil {
		return Sample{}, fmt.Errorf("NTP 服务器 %s 读取响应失败: %w", server, err)
	}
	if n < packetSize {
		return Sample{}, fmt.Errorf("NTP 服务器 %s 响应只有 %d 字节，不足 %d 字节", server, n, packetSize)
	}

	li := buf[0] >> 6
	mode := buf[0] & 0x07
	stratum := buf[1]
	if mode != 4 {
		return Sample{}, fmt.Errorf("NTP 服务器 %s 响应模式为 %d，不是服务端响应（4）", server, mode)
	}
	if li == 3 {
		return Sample{}, fmt.Errorf("NTP 服务器 %s 报告时钟未同步（LI=3）", server)
	}
	if stratum == 0 || stratum > 15 {
		return Sample{}, fmt.Errorf("NTP 服务器 %s 的 stratum 为 %d，不可用", server, stratum)
	}

	t2 := decodeTimestamp(buf[32:40])
	t3 := decodeTimestamp(buf[40:48])
	if t2.IsZero() || t3.IsZero() {
		return Sample{}, fmt.Errorf("NTP 服务器 %s 响应缺少时间戳", server)
	}

	sample := computeSample(t1, t2, t3, t4, stratum)
	if sample.RTT < 0 {
		return Sample{}, fmt.Errorf("NTP 服务器 %s 的往返时延为负（%v），响应不可信", server, sample.RTT)
	}
	return sample, nil
}

// Measure 对一台服务器连续采样，剔除 RTT 超过 3×minRTT 的离群样本后取最小 RTT 样本。
func Measure(ctx context.Context, server string, opts Options) (Result, error) {
	res, _, err := MeasureSamples(ctx, server, opts)
	return res, err
}

// MeasureSamples 与 Measure 相同，但额外返回本轮全部成功样本，供界面绘制采样曲线。
func MeasureSamples(ctx context.Context, server string, opts Options) (Result, []Sample, error) {
	opts = opts.withDefaults()
	samples := make([]Sample, 0, opts.Samples)
	var lastErr error

	for i := 0; i < opts.Samples; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return Result{}, nil, fmt.Errorf("NTP 服务器 %s 采样被取消: %w", server, ctx.Err())
			case <-time.After(opts.Interval):
			}
		}
		s, err := Query(ctx, server, opts.Timeout)
		if err != nil {
			lastErr = err
			continue
		}
		samples = append(samples, s)
	}
	if len(samples) == 0 {
		if lastErr == nil {
			lastErr = errors.New("没有完成任何采样")
		}
		return Result{}, nil, fmt.Errorf("NTP 服务器 %s 采样全部失败（%d 次）: %w", server, opts.Samples, lastErr)
	}

	best, kept := selectBest(samples)
	keptOffsets := keptSamples(samples)
	return Result{
		Server:  server,
		Offset:  best.Offset,
		RTT:     best.RTT,
		Jitter:  jitter(keptOffsets, best.Offset),
		Stratum: best.Stratum,
		Samples: len(samples),
		Kept:    kept,
	}, samples, nil
}

// selectBest 剔除离群样本，再取剩余样本中 RTT 最小的一个。
func selectBest(samples []Sample) (Sample, int) {
	kept := keptSamples(samples)
	best := Sample{}
	for _, s := range kept {
		if best.T1.IsZero() || s.RTT < best.RTT {
			best = s
		}
	}
	return best, len(kept)
}

// keptSamples 剔除 RTT 超过 3×minRTT 的离群样本。
func keptSamples(samples []Sample) []Sample {
	if len(samples) == 0 {
		return nil
	}
	minRTT := samples[0].RTT
	for _, s := range samples[1:] {
		if s.RTT < minRTT {
			minRTT = s.RTT
		}
	}
	limit := minRTT * maxOutlierFactor
	kept := make([]Sample, 0, len(samples))
	for _, s := range samples {
		if s.RTT > limit {
			continue
		}
		kept = append(kept, s)
	}
	return kept
}

// jitter 返回样本偏移相对 offset 的标准差。
func jitter(samples []Sample, offset time.Duration) time.Duration {
	if len(samples) < 2 {
		return 0
	}
	var sum float64
	for _, s := range samples {
		d := float64(s.Offset - offset)
		sum += d * d
	}
	return time.Duration(math.Sqrt(sum / float64(len(samples))))
}

// MeasureServers 采样多台服务器，按 1/RTT 加权合并偏移。
// 全部失败时返回合并的错误；部分失败时成功结果照常返回，失败原因放在 Aggregate.Failures。
func MeasureServers(ctx context.Context, servers []string, opts Options) (Aggregate, error) {
	if len(servers) == 0 {
		return Aggregate{}, ErrNoServer
	}
	var results []Result
	var failures []error
	for _, server := range servers {
		res, err := Measure(ctx, server, opts)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		results = append(results, res)
	}
	return Combine(results, failures)
}

// Combine 按 1/RTT 加权合并多台服务器的采样结果。
// 全部失败时返回合并的错误；部分失败时成功结果照常返回，失败原因放在 Aggregate.Failures。
func Combine(results []Result, failures []error) (Aggregate, error) {
	if len(results) == 0 {
		if len(failures) == 0 {
			return Aggregate{}, ErrNoServer
		}
		return Aggregate{}, fmt.Errorf("所有 NTP 服务器都采样失败: %w", errors.Join(failures...))
	}

	agg := Aggregate{Failures: failures}
	var weightedSum, weightSum float64
	for _, res := range results {
		agg.Results = append(agg.Results, res)
		if agg.Stratum == 0 || res.Stratum < agg.Stratum {
			agg.Stratum = res.Stratum
		}
		// 权重取 1/RTT：RTT 越小，单程时延的不确定性越小，结果越可信。
		rtt := res.RTT
		if rtt <= 0 {
			rtt = time.Microsecond
		}
		w := 1 / float64(rtt)
		weightedSum += float64(res.Offset) * w
		weightSum += w
	}

	agg.Offset = time.Duration(weightedSum / weightSum)
	agg.RTT = agg.Results[0].RTT
	for _, res := range agg.Results[1:] {
		if res.RTT < agg.RTT {
			agg.RTT = res.RTT
		}
	}
	return agg, nil
}

// DefaultServers 是默认的公共 NTP 源，按国内网络下的可达性与稳定性排序：
// 只用国内厂商与国内池的节点，它们在国内网络里解析到就近的服务器，响应稳定、时延低；
// 避开境外节点（如 time.windows.com 在国内网络里经常不响应）与解析结果可能落到
// 境外节点的全球池（pool.ntp.org），以免单轮采样整批超时、拖长校准并压低精度。
var DefaultServers = []string{
	"ntp.aliyun.com",
	"ntp.tencent.com",
	"cn.pool.ntp.org",
}

// ErrNoServer 表示服务器列表为空。
var ErrNoServer = errors.New("没有配置 NTP 服务器")

func normalizeServer(server string) (string, error) {
	server = strings.TrimSpace(server)
	if server == "" {
		return "", ErrNoServer
	}
	if _, _, err := net.SplitHostPort(server); err == nil {
		return server, nil
	}
	return net.JoinHostPort(server, defaultPort), nil
}

func encodeTimestamp(b []byte, t time.Time) {
	sec := t.Unix() + ntpEpochOffset
	frac := float64(t.Nanosecond()) / 1e9
	binary.BigEndian.PutUint32(b[0:4], uint32(sec))
	binary.BigEndian.PutUint32(b[4:8], uint32(frac*math.MaxUint32))
}

func decodeTimestamp(b []byte) time.Time {
	sec := int64(binary.BigEndian.Uint32(b[0:4]))
	frac := binary.BigEndian.Uint32(b[4:8])
	if sec == 0 && frac == 0 {
		return time.Time{}
	}
	// 秒数在 2036-02-07 回绕到 0，此后高位为 0，补一个 2^32 周期。
	if sec < 0x80000000 {
		sec += 1 << 32
	}
	nsec := int64(frac) * 1e9 >> 32
	return time.Unix(sec-ntpEpochOffset, nsec).UTC()
}
