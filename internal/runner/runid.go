package runner

import (
	"fmt"
	"math/rand/v2"
	"time"
)

// NewRunID 生成运行 ID：r-<UTC 年月日>-<UTC 时分秒>-<4 位随机十六进制>。
func NewRunID(t time.Time) string {
	return fmt.Sprintf("r-%s-%04x", t.UTC().Format("20060102-150405"), runIDSeq())
}

// runIDSeq 返回 16 位随机数，用于同一秒内多次触发的运行 ID 去重。
func runIDSeq() uint32 { return rand.Uint32N(1 << 16) }
