package runner

import (
	"fmt"
	"math/rand/v2"
	"sync/atomic"
	"time"
)

// runIDSeq 是进程内自增的运行序号，保证同一任务同一秒的多次运行不碰撞。
var runIDSeq atomic.Uint64

func init() {
	// 起始值随机错开，避免进程重启后同一秒的序号与重启前的记录重复。
	runIDSeq.Store(uint64(rand.Uint32N(1 << 12)))
}

// NewRunID 生成运行 ID：r-<UTC 年月日>-<UTC 时分秒>-<自增序号，4 位以上十六进制>。
// 序号只在同一进程内单调递增，长度随溢出自然增长，仍是文件名与 data-run 键可用的小写串。
func NewRunID(t time.Time) string {
	return fmt.Sprintf("r-%s-%04x", t.UTC().Format("20060102-150405"), runIDSeq.Add(1))
}
