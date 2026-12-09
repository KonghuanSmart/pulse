// 示例任务：exec 模式，每次触发打印参数与目标时刻。
package main

import (
	"context"
	"fmt"

	"pulse/sdk/pulsetask"
)

func main() {
	pulsetask.Main(pulsetask.Task{
		Name: "示例 · 参数输出",
		Desc: "每 30 秒打印一次运行信息与参数",
		Cron: "*/30 * * * * *",
		Mode: "exec",
		Params: []pulsetask.Param{
			{Key: "greeting", Label: "问候语", Type: "text", Default: "你好"},
		},
		Exec: func(ctx context.Context, r pulsetask.Run) error {
			fmt.Printf("run_id=%s target_ms=%d\n", r.RunID, r.TargetMs)
			fmt.Printf("greeting=%s skew_ms=%.2f\n", r.Params["greeting"], r.SkewMs())
			return nil
		},
	})
}
