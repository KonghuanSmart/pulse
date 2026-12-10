# pulse 任务协议 v1

pulse 面板不执行脚本，只调度「任务二进制」。任何语言只要能编译出可执行文件并实现下面的子命令，就能被面板发现、调度与展示。

协议走 stdin/stdout，不监听端口，不依赖动态库。

## 1. 子命令总览

| 子命令 | 用途 | 调用频率 |
|---|---|---|
| `describe` | 声明任务元数据 | 扫描任务目录时、用户刷新时 |
| `exec` | 执行一次后退出 | 每次触发（exec 模式） |
| `serve` | 常驻待命，接收触发信号 | 面板启动时拉起（serve 模式） |

未知子命令必须以退出码 `2` 退出并在 stderr 输出一行用途说明。

## 2. `describe`

无参数。stdout 必须恰好输出一行 JSON；其余诊断信息写 stderr。

```jsonc
{
  "protocol": 1,
  "name": "京东签到",
  "desc": "每日签到并领取京豆",
  "cron": "0 1 0 * * *",
  "timeout_sec": 300,
  "mode": "both",
  "params": [
    {
      "key": "cookie",
      "label": "Cookie",
      "type": "text",
      "required": true,
      "default": "",
      "secret": true
    },
    {
      "key": "retry",
      "label": "重试次数",
      "type": "number",
      "required": false,
      "default": "3"
    }
  ]
}
```

字段约束：

- `protocol`：协议版本，当前为 `1`。面板遇到更高版本时拒绝接入并提示升级。
- `name`：显示名，必填，1–64 字符。
- `cron`：必填。6 段（秒 分 时 日 月 周）或 5 段（分 时 日 月 周，等价于秒位补 `0`）。周字段 `0` 与 `7` 都表示周日，`1` 表示周一。字段按**本机时区**解释：`0 30 9 * * *` 表示本机时间 09:30 触发（面板内部的时刻换算统一用 NTP 校准后的 UTC 毫秒，两者是同一时刻的两种表示）。
- `timeout_sec`：单次执行超时，对本节描述的 exec/serve 任务生效：仅正数才限时，`0` 表示不限。
- `mode`：`exec` | `serve` | `both`。面板按用户设置选择模式；`both` 时默认 `serve`，用户可在任务详情里切回 `exec`。
- `params`：可空。用户填写的值通过 `--param key=value`（exec）或 `params` 对象（serve）传入。`type` 取 `text` | `number` | `bool` | `select`；`select` 额外需要 `options: ["a","b"]`。`secret: true` 的参数值在界面上默认遮蔽，面板提供手动显示；面板不把参数值写进运行日志。

`describe` 必须满足：

- 在 5 秒内返回，否则面板标记该任务「不可用」。
- 不产生副作用，不发起网络请求。
- 同一二进制在元数据不变时输出稳定，面板以输出哈希判断是否需要更新注册信息。

上面的 `timeout_sec` 只描述 exec/serve 任务。Lua 任务不经过 `describe`，它的超时取自脚本头部的 `@timeout` 指令：未声明或声明为 `0` 时按 runner 包内置的默认上限计超时。

## 3. `exec`

```
task.exe exec --run-id <id> --target-ms <unix-ms> --param k=v [--param k=v ...]
```

- `--run-id`：本次运行 ID，面板生成的字符串，任务可写入自己的日志，便于对账。
- `--target-ms`：本次触发对应的目标时刻（UTC 毫秒）。面板按 NTP 校准值精确等待后启动进程，进程启动本身的开销由面板记录为 `startup_ms`。
- `--param`：用户填写的参数，重复出现。值缺失时用 `describe` 的 `default`。

输出约定：

- stdout 每行一条日志，正常结束以退出码 `0`。
- stderr 同样逐行收进日志，界面标为错误流。
- 非 `0` 退出码记为失败，失败原因取退出码与最后一行 stderr。
- 超时由面板强杀：先 `SIGTERM`/`TerminateProcess`，5 秒后仍在运行则强杀，记录为「超时」。

## 4. `serve`

```
task.exe serve --ipc stdio
```

启动后必须尽快（`describe` 的 5 秒预算内）向 stdout 输出一行：

```json
{"ready":true}
```

之后双方按行交换 JSON，一行一个对象。

面板 → 任务：

```jsonc
{"type":"trigger","run_id":"r-20261209-010000-a1","target_ms":1765200000000,"params":{"cookie":"...","retry":"3"}}
{"type":"cancel","run_id":"r-20261209-010000-a1"}
{"type":"ping"}
{"type":"shutdown"}
```

任务 → 面板：

```jsonc
{"type":"log","line":"...","stream":"out"}                  // run_id 为可选字段
{"type":"log","run_id":"r-...","line":"...","stream":"out"}   // 带 run_id 时按轮次过滤
{"type":"progress","run_id":"r-...","pct":40}
{"type":"done","run_id":"r-...","code":0,"skew_ms":1.2}
{"type":"pong"}
```

约束：

- `target_ms` 是任务应当开始「执行」的目标时刻。面板已经做了网络与时钟校准，任务**不应**再自行向 NTP 服务器校时；需要更精确的本地收尾等待时，用 `time.Now()` 与 `target_ms` 的差值自行 sleep + busy-wait。
- `done.skew_ms` 是任务自报的实际开始时刻相对 `target_ms` 的偏差（正数表示晚于目标）。面板同时记录自己的观测值，两者都展示，便于定位是面板唤醒还是任务内部等待的问题。
- 任务一次只能处理一个 `trigger`；收到新 `trigger` 时若上一次未 `done`，面板视为协议违规并记录告警。
- `log` 的 `run_id` 是可选的：带 `run_id` 时，面板会丢弃与当前轮次不一致的 `log`，避免上一轮滞后的输出混进下一轮日志；不带 `run_id` 时按当前轮次处理，与旧版任务兼容。
- 同一次 `serve` 生命周期内 `run_id` 唯一；面板重启后重新拉起进程。
- 收到 `shutdown` 后任务应尽量在 3 秒内退出；超时强杀。
- 进程意外退出时面板按 1s、2s、4s、8s、16s 退避重启；连续 5 次失败后暂停该任务并标记「异常」，等待用户手动恢复。

## 5. 面板侧观测字段

每次运行面板记录：

| 字段 | 含义 |
|---|---|
| `scheduled_ms` | cron 算出的目标时刻（UTC 毫秒） |
| `fired_ms` | 面板实际发出触发/启动进程的时刻（UTC 毫秒），按触发那一刻的 NTP 偏移换算 |
| `skew_ms` | `fired_ms - scheduled_ms`，面板视角的发射误差 |
| `task_skew_ms` | 任务自报偏差（仅 serve 模式） |
| `startup_ms` | exec 模式下从启动进程到首行输出的耗时 |
| `offset_ms` `/ rtt_ms` | 触发时使用的 NTP 偏移与 RTT |

精度结论以面板实际记录的 `skew_ms` 分位数（p50/p95/p99）为准，不写死理论值。

### 触发前的 NTP 补校

面板在目标时刻前 60 秒进入补校窗口：若当时的校准结果已超过 5 分钟，就在后台异步采样一次 NTP。补校不阻塞其他任务的调度，也不会让本次触发迟到。

到达目标时刻前 6 秒（settle 窗口，覆盖一轮采样的最坏耗时）时，面板用**那一刻的偏移**重新计算剩余等待。因此：

- 补校在 settle 窗口之前完成 → 它**作用于本次触发**，`fired_ms` 按新偏移换算；
- 补校未完成或失败 → 按旧偏移照常按时触发，不会因为补校而推迟；
- 若补校恰好在 settle 窗口内完成，`fired_ms` 仍按触发那一刻的偏移换算，因此 `skew_ms` 会包含这段偏移变化——它正是面板真实的发射误差。

`fired_ms` 与 `skew_ms` 始终与真实发射时刻一致，不会出现「用旧偏移瞄准、用新偏移记账」的伪偏差。

## 6. 最小接入示例（Go）

见 `sdk/pulsetask`。任务只需实现三个函数并调用 `pulsetask.Main`：

```go
func main() {
	pulsetask.Main(pulsetask.Task{
		Name: "示例任务",
		Cron: "*/10 * * * * *",
		Mode: "both",
		Exec: func(ctx context.Context, t pulsetask.Run) error {
			fmt.Println("hello from", t.RunID)
			return nil
		},
		Serve: func(ctx context.Context, t pulsetask.Run) error { // 可选
			doWork(t)
			return nil
		},
	})
}
```
