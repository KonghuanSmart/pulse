package service

import (
	"context"
	"fmt"
	"os"
	"time"

	"pulse/internal/task"
)

const (
	// watchInterval 是扫描目录的轮询间隔。
	watchInterval = time.Second
	// watchSettle 是变更后的静默期，连续改动合并成一次同步。
	watchSettle = 900 * time.Millisecond
	// unavailableRetry 是重探不可用任务的间隔。
	unavailableRetry = 60 * time.Second
)

// watch 轮询扫描目录，发现任务文件新增、删除、改名或修改时自动同步。
func (c *Core) watch(ctx context.Context) {
	var (
		started  bool
		dir      string
		sig      map[string]string
		pending  bool
		settleAt time.Time
		retryAt  = time.Now().Add(unavailableRetry)
	)

	for {
		current := c.Settings().ScanDir
		now := captureDir(current)
		switch {
		case !started || current != dir:
			started, dir, sig = true, current, now
			pending = false
			c.requestSync()
		case !sameSignature(sig, now):
			sig = now
			pending = true
			settleAt = time.Now()
		case pending && time.Since(settleAt) >= watchSettle:
			pending = false
			c.requestSync()
		}

		if time.Now().After(retryAt) {
			retryAt = time.Now().Add(unavailableRetry)
			if c.hasUnavailable() {
				c.requestSync()
			}
		}

		timer := time.NewTimer(watchInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// captureDir 返回扫描目录下任务文件的签名：路径 → 大小与修改时间。
func captureDir(dir string) map[string]string {
	paths, err := task.ScanDir(dir)
	if err != nil {
		return nil
	}
	sig := make(map[string]string, len(paths))
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		sig[path] = fmt.Sprintf("%d/%d", info.Size(), info.ModTime().UnixNano())
	}
	return sig
}

func sameSignature(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for path, stamp := range a {
		if b[path] != stamp {
			return false
		}
	}
	return true
}
