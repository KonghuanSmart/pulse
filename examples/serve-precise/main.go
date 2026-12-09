// 示例任务：serve 模式，常驻待命，收到 trigger 后在 target_ms 附近自行收尾等待。
package main

import (
	"context"
	"fmt"
	"time"

	"pulse/sdk/pulsetask"
)

func main() {
	pulsetask.Main(pulsetask.Task{
		Name: "示例 · 精确收尾",
		Desc: "常驻待命，收到 trigger 后等到 target_ms 并回报 skew_ms",
		Cron: "*/20 * * * * *",
		Mode: "serve",
		Serve: func(ctx context.Context, r pulsetask.Run) error {
			// 面板已完成时钟校准，任务只做本地收尾等待；返回值是实际开始时刻的偏差。
			skew := r.WaitTarget()
			fmt.Printf("run_id=%s target_ms=%d start_skew_ms=%.2f\n", r.RunID, r.TargetMs, skew)

			select {
			case <-time.After(200 * time.Millisecond):
			case <-ctx.Done():
				return ctx.Err()
			}
			fmt.Println("工作完成")
			return nil
		},
	})
}
