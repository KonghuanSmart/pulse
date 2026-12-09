package ntp

import (
	"encoding/binary"
	"testing"
	"time"
)

func base() time.Time {
	return time.Date(2026, 12, 9, 1, 0, 0, 0, time.UTC)
}

func ms(v int) time.Duration { return time.Duration(v) * time.Millisecond }

func TestComputeSampleSymmetricDelay(t *testing.T) {
	// 上下行各 10ms，服务器与本地时钟一致：offset 0，RTT 20ms。
	t1 := base()
	s := computeSample(t1, t1.Add(ms(10)), t1.Add(ms(11)), t1.Add(ms(21)), 2)

	if s.Offset != 0 {
		t.Fatalf("offset = %v，期望 0", s.Offset)
	}
	if s.RTT != ms(20) {
		t.Fatalf("rtt = %v，期望 20ms", s.RTT)
	}
	if s.Stratum != 2 {
		t.Fatalf("stratum = %d，期望 2", s.Stratum)
	}
}

func TestComputeSampleServerAhead(t *testing.T) {
	// 服务器比本地快 100ms，上下行各 10ms。
	t1 := base()
	s := computeSample(t1, t1.Add(ms(110)), t1.Add(ms(111)), t1.Add(ms(21)), 1)

	if s.Offset != ms(100) {
		t.Fatalf("offset = %v，期望 +100ms", s.Offset)
	}
	if s.RTT != ms(20) {
		t.Fatalf("rtt = %v，期望 20ms", s.RTT)
	}
}

func TestComputeSampleServerBehind(t *testing.T) {
	// 服务器比本地慢 50ms，上下行各 10ms。
	t1 := base()
	s := computeSample(t1, t1.Add(ms(-40)), t1.Add(ms(-39)), t1.Add(ms(21)), 3)

	if s.Offset != ms(-50) {
		t.Fatalf("offset = %v，期望 -50ms", s.Offset)
	}
	if s.RTT != ms(20) {
		t.Fatalf("rtt = %v，期望 20ms", s.RTT)
	}
}

func TestComputeSampleAsymmetricDelay(t *testing.T) {
	// 上行 30ms、下行 10ms、服务器时钟一致：offset 为上下游差值的一半（+10ms）。
	t1 := base()
	s := computeSample(t1, t1.Add(ms(30)), t1.Add(ms(31)), t1.Add(ms(41)), 2)

	if s.Offset != ms(10) {
		t.Fatalf("offset = %v，期望 +10ms", s.Offset)
	}
	if s.RTT != ms(40) {
		t.Fatalf("rtt = %v，期望 40ms", s.RTT)
	}
}

func TestSelectBestDropsOutliers(t *testing.T) {
	t1 := base()
	samples := []Sample{
		computeSample(t1, t1.Add(ms(10)), t1.Add(ms(11)), t1.Add(ms(21)), 2),     // RTT 20ms
		computeSample(t1, t1.Add(ms(30)), t1.Add(ms(31)), t1.Add(ms(61)), 2),     // RTT 60ms
		computeSample(t1, t1.Add(ms(500)), t1.Add(ms(501)), t1.Add(ms(1001)), 2), // RTT 1000ms，离群
	}
	best, kept := selectBest(samples)

	if kept != 2 {
		t.Fatalf("参与决策的样本数 = %d，期望 2（剔除 1 个离群）", kept)
	}
	if best.RTT != ms(20) {
		t.Fatalf("选中样本 rtt = %v，期望 20ms（最小 RTT）", best.RTT)
	}
}

func TestNormalizeServer(t *testing.T) {
	cases := map[string]string{
		"ntp.aliyun.com":      "ntp.aliyun.com:123",
		"ntp.aliyun.com:1123": "ntp.aliyun.com:1123",
		"  time.windows.com ": "time.windows.com:123",
	}
	for in, want := range cases {
		got, err := normalizeServer(in)
		if err != nil {
			t.Fatalf("normalizeServer(%q) 报错: %v", in, err)
		}
		if got != want {
			t.Fatalf("normalizeServer(%q) = %q，期望 %q", in, got, want)
		}
	}
	if _, err := normalizeServer("   "); err == nil {
		t.Fatal("空服务器地址应当报错")
	}
}

func TestTimestampRoundTrip(t *testing.T) {
	want := time.Date(2026, 12, 9, 1, 2, 3, 500_000_000, time.UTC)
	buf := make([]byte, 8)
	encodeTimestamp(buf, want)

	got := decodeTimestamp(buf)
	if diff := got.Sub(want); diff > time.Microsecond || diff < -time.Microsecond {
		t.Fatalf("时间戳往返偏差 %v，期望不超过 1µs", diff)
	}
}

func TestDecodeTimestampZero(t *testing.T) {
	if !decodeTimestamp(make([]byte, 8)).IsZero() {
		t.Fatal("全零时间戳应解码为零值")
	}
}

func TestDecodeTimestampAfterWrap(t *testing.T) {
	// 2036 年之后 NTP 秒数回绕到小值，解码应补上 2^32 周期。
	want := time.Date(2040, 1, 1, 0, 0, 0, 0, time.UTC)
	sec := uint32(want.Unix() + ntpEpochOffset - (1 << 32))
	buf := make([]byte, 8)
	binary.BigEndian.PutUint32(buf[0:4], sec)

	if got := decodeTimestamp(buf); !got.Equal(want) {
		t.Fatalf("回绕后解码 = %v，期望 %v", got, want)
	}
}
