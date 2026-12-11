# Lua 任务 API 参考

pulse 的任务全部是内嵌 Lua 脚本，由面板进程内的 Lua 解释器执行，没有进程启动开销。
脚本放在脚本库里，任务只放声明；一个脚本可以被多个任务共用（源任务与克隆体）：

```
<数据目录>/
  scripts/
    t-3f9a1c/        脚本 id，文件名固定
      app.lua        入口脚本
  tasks/
    t-3f9a1c/        目录名就是任务 id
      task.json      任务声明与界面配置，唯一真源；script 指向脚本库
    t-4b7d22/        同一脚本的克隆体，各自参数
      task.json
```

扫描只读 `tasks/` 的第一层目录；`task.json` 里的 `script` 指向的脚本不存在、`task.json`
不合法、目录名与 `id` 不一致、任务目录里出现 `.lua` 文件（脚本只放脚本库）时，该任务会以
「不可用」状态列出并给出原因。目录名是任务的唯一身份，任务名（`name`）只是显示名，改名
不动目录。旧布局（`app.lua` 与 `task.json` 同在任务目录）会在扫描时自动迁移到脚本库，
见第 7 节；`tasks/` 根下散放的 `.lua` 文件属于更旧的布局，不再识别，也不会自动迁移。

## 1. `task.json` 是任务的唯一真源

| 字段 | 必填 | 说明 |
|---|---|---|
| `id` | 是 | 任务标识，`t-` 加 6 位十六进制；必须等于所在目录名，日志与持久化数据都按它定位 |
| `script` | 否 | 脚本库里的脚本 id，格式同 `id`；同一值表示多个任务共用一份脚本，缺省表示旧布局（扫描时自动迁移） |
| `name` | 是 | 显示名，1–64 字符；只影响界面显示，不改任务目录 |
| `desc` | 否 | 任务说明 |
| `cron` | 是 | 5 段（分 时 日 月 周）或 6 段（秒 分 时 日 月 周），按本机时区解释 |
| `timeout_sec` | 否 | 单次执行超时秒数，`0` 或不写使用默认上限；超时记 `timeout` 状态 |
| `params` | 否 | 参数声明数组，见下节；同名 key 不允许重复 |
| `enabled` | 否 | 是否参与调度，不写视为启用 |
| `values` | 否 | 用户在界面上填写的参数值，缺失时用 `params` 的 `default` |

```json
{
  "id": "t-3f9a1c",
  "script": "t-3f9a1c",
  "name": "每日签到",
  "desc": "请求示例站点领取奖励",
  "cron": "0 1 0 * * *",
  "timeout_sec": 300,
  "params": [
    { "key": "token", "label": "Cookie", "type": "text", "required": true, "secret": true, "default": "" },
    { "key": "retry", "label": "重试次数", "type": "number", "default": "3" }
  ],
  "enabled": true,
  "values": { "token": "..." }
}

```

每个参数声明：

| 属性 | 取值 | 缺省 |
|---|---|---|
| `key` | 参数名，不能含空白字符 | 必填 |
| `label` | 界面显示名 | 空 |
| `type` | `text`、`number`、`bool`、`select` | `text` |
| `default` | 默认值（一律按字符串传进脚本） | 空 |
| `required` | 是否必填 | `false` |
| `secret` | 为真时界面与日志不回显 | `false` |
| `options` | 仅 `select` 使用，例如 `["a", "b"]` | 无 |

### 1.1 头部注释只用于导入

任务目录里没有 `task.json` 时，面板读 `app.lua` 开头的连续注释行作为元数据，生成 `task.json`
并立即写回；同时会补一个 id，把该目录改名为这个 id（目录名本身已是合法 id 时直接采用），
并把 `app.lua` 迁进脚本库、写上 `script` 字段。
改名失败时该任务标为不可用并给出原因。从此头部注释只是导入来源：改调度、改参数、改名字
都要改 `task.json`，改注释不再影响已生成的任务。

```
-- @name 每日签到
-- @desc 请求示例站点领取奖励
-- @cron 0 1 0 * * *
-- @timeout 300
-- @param token label="Cookie" type=text required=true secret=true
-- @param retry label="重试次数" type=number default=3
-- @param mode label="模式" type=select default=fast options=fast,slow
```

| 指令 | 必填 | 说明 |
|---|---|---|
| `@name` | 是 | 显示名，1–64 字符 |
| `@desc` | 否 | 任务说明 |
| `@cron` | 是 | 5 段或 6 段 cron，按本机时区解释 |
| `@timeout` | 否 | 单次执行超时秒数，`0` 或不写表示不限 |
| `@param` | 否 | 一条参数声明，可重复；同名 key 不允许重复 |

`@param` 的形式是「key 属性=值 ...」，key 之后可以按任意顺序写属性（`label` / `type` /
`default` / `required` / `secret` / `options`），取值里有空格时用双引号包住，例如
`label="重试次数"`；引号内不支持转义。解析失败会在错误里给出文件与行号，该任务被标记为
「不可用」而不是被丢弃。

## 2. 运行模型

- 每个任务持有常驻的 `*lua.LState`：首次触发时创建并编译脚本，之后每次触发直接调用已编译的函数。
- 同一任务串行执行；上一次没跑完时调度器会跳过本次触发并记一条日志。
- 脚本文件内容变化后，下一次触发自动重建状态并重新编译，不需要重启面板；任务目录改名也会重建。
- 运行期由 `L.SetContext(ctx)` 接管：死循环、`pulse.sleep`、HTTP 请求、`pulse.exec.run` 都能被超时或取消打断。
- Lua 报错、`error()`、Go 侧 panic 全部被捕获成失败记录，面板不会崩。
- 日志：`pulse.log` / `pulse.info` 进正常流，`pulse.warn` / `pulse.error` 进错误流，写到 `logs/<task-id>/<run-id>.log`。
- 状态：`ok`（正常结束）、`failed`（脚本报错）、`canceled`（被取消或面板退出）、`timeout`（超过 `timeout_sec`）。

脚本是**每次触发整体重跑一遍**（包括文件顶层代码），常驻状态只保留 Lua 全局变量、cookie jar 与 `pulse.store`。
不要把上一次运行的业务结果依赖在全局变量里；需要跨运行保存的值请用 `pulse.store`。

## 3. `pulse` 表

所有 API 都挂在全局表 `pulse` 下，纯 Go 注入，不依赖任何 Lua 外部模块。

### 3.1 运行上下文

| 签名 | 说明 |
|---|---|
| `pulse.run_id` | 本次运行 ID（字符串），与运行历史、日志文件名一致 |
| `pulse.target_ms` | 本次触发对应的目标时刻（UTC 毫秒，整数） |
| `pulse.args` | 用户参数表，键是 `@param` 的 key，值一律是字符串（缺省为空串） |
| `pulse.log(msg, ...)` / `pulse.info(msg, ...)` | 写一行正常流日志，多个参数用空格连接 |
| `pulse.warn(msg, ...)` / `pulse.error(msg, ...)` | 写一行错误流日志 |
| `pulse.now_ms()` | 当前时刻（UTC 毫秒），已应用 NTP 校准偏移 |
| `pulse.sleep(ms)` | 睡眠指定毫秒；运行被取消时立即中断脚本 |
| `pulse.wait_until(ms)` | 睡到 UTC 毫秒时刻 `ms`，返回实际触发偏差（毫秒，正数表示晚于目标） |
| `pulse.emit(kind, payload)` | 向界面推一条事件，目前只有 `pulse.event.qr`（要求用户扫码），见下文 3.12 |

`pulse.wait_until` 内部是 `time.Sleep` 到目标前 3ms 再 busy-wait 收尾，与调度器使用同一套时钟口径。
偏差只反映本机时钟与负载，理论值不作承诺——请以面板记录的实测分位数为准。

### 3.2 HTTP

每个任务有独立的 cookie jar，跨请求、跨运行保留。

| 签名 | 说明 |
|---|---|
| `pulse.http.get(url [, opts])` | GET |
| `pulse.http.post(url [, opts])` | POST |
| `pulse.http.put(url [, opts])` | PUT |
| `pulse.http.delete(url [, opts])` | DELETE |
| `pulse.http.request(t)` | 通用请求，`t` 必须含 `url`，可含 `method` |
| `pulse.http.batch(list)` | 并发执行一批请求，按顺序返回结果数组 |

`opts` / `t` 的字段：

| 字段 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `method` | string | `GET` | 仅 `request` 使用（`get` 等方法已固定动词） |
| `url` | string | 无 | 仅 `request` / `batch` 需要显式写 |
| `headers` | table | 无 | 请求头，键值都是字符串 |
| `body` | string | 空 | 请求体。非空且未指定 `Content-Type` 时默认 `application/json` |
| `timeout` | number | `30` | 单次请求超时秒数，`0` 表示只受任务超时约束 |
| `retry` | number | `0` | 重试次数（总尝试次数 = `retry + 1`）。网络错误与 5xx 会重试，间隔为 200ms 的倍数 |

返回值（成功时）：

```lua
{ status = 200, body = "...", headers = { ["content-type"] = "application/json" } }
```

响应头键名统一小写，同名多值用 `", "` 连接。请求失败（连接失败、超时、重试用尽后仍 5xx）会 `error()` 抛出，脚本里可用 `pcall` 捕获。

`pulse.http.batch(list)` 的每一项是一个请求表（同 `request` 的字段）；返回值是与入参等长的数组，成功项是响应表，失败项是 `{ error = "..." }`，单项失败不影响其他项：

```lua
local results = pulse.http.batch({
  { url = "https://a.example.com/1" },
  { url = "https://b.example.com/2", retry = 1 },
})
for i, item in ipairs(results) do
  if item.error then
    pulse.warn(i, "失败:", item.error)
  else
    pulse.info(i, item.status, item.body)
  end
end
```

### 3.3 JSON

| 签名 | 说明 |
|---|---|
| `pulse.json.encode(v [, pretty])` | 编码成 JSON 字符串；`pretty` 为真时缩进两空格 |
| `pulse.json.decode(s)` | 解析 JSON 字符串，失败时 `error()` |

键为 1..n 连续整数的表编码成数组，其余表编码成对象，空表编码成 `{}`。数字按双精度处理。

### 3.4 编码

| 签名 | 说明 |
|---|---|
| `pulse.encode.base64_enc(s)` / `base64_dec(s)` | 标准 base64 |
| `pulse.encode.hex_enc(s)` / `hex_dec(s)` | 十六进制 |
| `pulse.encode.url_encode(s)` / `url_decode(s)` | URL query 转义 / 还原 |
| `pulse.encode.iconv(s, from, to)` | 字符集转换，返回转换后的字符串 |

`pulse.encode.iconv` 支持的编码名（大小写不敏感）：`utf-8`、`gbk`、`gb18030`、`big5`。
`from` 与 `to` 相同时原样返回。编码名不认识时 `error()`，错误信息里列出支持的编码；目标编码无法表示某个字符时也 `error()`。
非法源字节不会报错：会被替换成 U+FFFD（一个不可见的占位字符）并继续转换。抓 GBK 网页时个别坏字节不该让整个任务失败，所以这里不报错；如果替换字符会干扰后续处理，请在上游修正源数据。

```lua
local gbk = pulse.encode.iconv("中文", "utf-8", "gbk")
pulse.info(pulse.encode.iconv(gbk, "GBK", "UTF-8") == "中文")
```

### 3.5 正则

底层是 Go 的 `regexp`（RE2 语法）：没有反向引用，也没有 lookahead / lookbehind。

| 签名 | 说明 |
|---|---|
| `pulse.regex.find(s, pat)` | 返回所有非重叠匹配的整串组成的数组（不含捕获组）；无匹配返回空表 |
| `pulse.regex.match(s, pat)` | 返回 `{ 整体, 捕获1, 捕获2, ... }`，只取第一个匹配；无匹配返回 `nil` |
| `pulse.regex.replace(s, pat, repl)` | 全局替换，`repl` 里用 `$1`、`$2` 引用捕获组、`$$` 表示字面 `$`，返回新字符串 |

- `s` 与 `pat` 必须是字符串，否则走 Lua 的类型错误。
- `pat` 编译失败时 `error()`，错误信息里带上报错的正则本身。
- `match` 没有可选捕获组参与匹配时，对应位置是空串。

```lua
local nums = pulse.regex.find("a1 b22 c333", "[0-9]+")
local m = pulse.regex.match("2026-01-02", "(%d+)-(%d+)-(%d+)")
if m then
	pulse.info(m[1], m[2], m[3], m[4])
end
pulse.info(pulse.regex.replace("a1 b22", "([a-z])([0-9]+)", "$2$1"))
```

### 3.6 摘要与加密

| 签名 | 说明 |
|---|---|
| `pulse.crypto.md5(s)` / `sha1(s)` / `sha256(s)` | 返回小写十六进制 |
| `pulse.crypto.hmac_sha256(s, key)` | 返回小写十六进制 |
| `pulse.crypto.aes_encrypt(plain, key_hex, iv_hex)` | AES-CBC + PKCS7，返回 base64 密文 |
| `pulse.crypto.aes_decrypt(cipher_b64, key_hex, iv_hex)` | 上述过程的逆运算，返回明文 |

`key_hex` 必须是 16、24 或 32 字节的十六进制（AES-128/192/256），`iv_hex` 必须是 16 字节的十六进制。

### 3.7 随机

| 签名 | 说明 |
|---|---|
| `pulse.random.bytes(n)` | `n` 字节密码学随机数，返回十六进制字符串 |
| `pulse.random.int(n)` | `[0, n)` 内的随机整数 |

### 3.8 时间

| 签名 | 说明 |
|---|---|
| `pulse.time.format(ms, layout)` | 把 UTC 毫秒按本地时区格式化，`layout` 是 Go 布局串 |
| `pulse.time.parse(s, layout)` | 按本地时区解析，返回 UTC 毫秒 |

布局串示例：`"2006-01-02 15:04:05"`、`"2006-01-02T15:04:05Z07:00"`、`"15:04:05.000"`。

### 3.9 持久化 KV

每个任务一份独立的 JSON 文件（数据目录下 `lua-store/<task-id>.json`），`set` / `del` 立即落盘，面板重启后仍可读。

| 签名 | 说明 |
|---|---|
| `pulse.store.get(key)` | 返回值字符串；键不存在返回 `nil` |
| `pulse.store.set(key, value)` | 写入字符串（数字会转成字符串）并落盘 |
| `pulse.store.del(key)` | 删除键并落盘 |

### 3.10 文件

相对路径以脚本所在目录（即任务目录）为基准，绝对路径原样使用。

| 签名 | 说明 |
|---|---|
| `pulse.fs.read(path)` | 读取文件内容，失败时 `error()` |
| `pulse.fs.write(path, content)` | 覆盖写入，父目录不存在时自动创建 |
| `pulse.fs.exists(path)` | 文件存在且不是目录时返回 `true` |
| `pulse.fs.remove(path)` | 删除文件；本来不存在视为成功 |

### 3.11 外部命令

| 签名 | 说明 |
|---|---|
| `pulse.exec.run(cmd [, args_table [, timeout_sec]])` | 执行外部命令，返回 `{ code, stdout, stderr, timed_out }` |

- 工作目录是脚本所在目录。
- `timeout_sec` 大于 0 时超时强杀进程，返回 `code = -1`、`timed_out = true`；不写则只受任务超时约束。
- 命令启动失败（如程序不存在）同样返回 `code = -1`，原因写在 `stderr` 里。

### 3.12 事件通道与扫码登录

`pulse.emit(kind, payload)` 把一条结构化事件推给界面，没有返回值。`kind` 必须是非空字符串，写常量 `pulse.event.qr`；`payload` 可选（不是表时按空表处理）。

事件只在面板界面上显示，不影响运行结果：等待用户扫码时脚本继续跑，落盘的运行状态仍由脚本最终结果决定（`ok`/`failed`/`timeout`），面板只是把这次运行另外显示成「等待扫码」或「等待确认」。`expires_in` 仅供界面倒计时，到点不会替你终止运行。

未知 `kind` 不报错：写一行 `pulse.warn` 级别的日志说明该事件类型不被支持并忽略，脚本继续跑。这样以后新增的事件类型在旧面板上不会把任务打挂。

目前只有一种事件类型：`pulse.event.qr`，用于任务运行中要求用户扫码（登录确认、二次验证等）。

#### 常量表

事件类型与二维码状态都有常量表，写在 `pulse` 下，只能读不能改：

| 常量表 | 取值 |
|---|---|
| `pulse.event` | `qr` |
| `pulse.qr_status` | `pending` / `scanned` / `confirmed` / `expired` |

```lua
pulse.emit(pulse.event.qr, {
	value = "https://example.com/device?code=...",
	status = pulse.qr_status.pending,
})
```

- 两个表都是只读的：往里写值（包括新增键与改写已有键）直接 `error()`，避免运行中改掉常量后界面收到不认识的事件类型或状态。
- 它们是代理表，**不能用 `pairs()` 枚举**；请按名字取值，写错名字会 `error()` 并列出可用取值。
- 裸字符串仍然可用（常量值就是字符串）：`pulse.emit("qr", { status = "scanned" })` 与用常量完全等价，线上 JSON 与界面契约不变。新脚本建议统一用常量。

#### `qr` 事件的字段

| 字段 | 类型 | 说明 |
|---|---|---|
| `value` | string | 二维码内容。必填，但只更新状态（见下）时可省略；非空、UTF-8、不超过 2048 字节 |
| `title` | string? | 二维码上方的标题 |
| `hint` | string? | 二维码下方的提示文案 |
| `status` | string? | `pulse.qr_status.pending`（缺省，等扫码）/ `.scanned`（已扫码，待手机确认）/ `.confirmed`（已确认）/ `.expired`（已过期）；也可以直接写这些字符串 |
| `expires_in` | number? | 有效期秒数，供界面倒计时；不写表示不展示倒计时 |
| `close` | bool? | `true` 收起二维码，此时忽略 `value` 与其余字段 |

字段值违反约定时直接 `error()`：内容超过 2048 字节不会被截断（截断后的二维码扫出来是另一个东西），非法 UTF-8、不认识的状态取值、非正整数秒的 `expires_in` 同样报错；状态写错时错误信息会列出 `pulse.qr_status.*` 的全部取值，可以直接照抄。

#### 多次 emit 即更新

同一次运行里可以 emit 多次，界面只显示最新的一份，不需要先收起再重发：

- **带 `value` 的 emit 是新的一轮二维码**：`title` / `hint` / `expires_in` 以这一次为准（没写就按空处理）。二维码过期后重新生成就是这种用法。
- **只带 `status`（不带 `value`）的 emit 是就地更新**：沿用上一次的 `value` / `title` / `hint`，只改状态，可以顺带改 `expires_in`。脚本轮询登录结果、状态变化时补一次即可。
- `{ close = true }` 收起二维码。另外，运行结束时（成功、失败、超时、取消都算）界面会自动清空，脚本不用自己收尾。

#### 与 OAuth 2.0 设备授权（RFC 8628）的对应

扫码事件沿用 RFC 8628 的角色分工，但本项目只负责「把二维码和状态显示出来」，不实现协议本身：

| RFC 8628 概念 | 本项目对应 |
|---|---|
| `verification_uri` / `verification_uri_complete` | `value`（通常用 `verification_uri_complete`，把 `user_code` 直接编进二维码） |
| `expires_in`（秒） | `expires_in` |
| 等待用户访问 URI 并输入 `user_code` | `status = pulse.qr_status.pending` |
| 用户已扫码，待手机端确认 | `status = pulse.qr_status.scanned` |
| 用户确认 | `status = pulse.qr_status.confirmed` |
| 二维码 / `user_code` 失效 | `status = pulse.qr_status.expired` |
| 重新申请 `device_code` + `user_code` | 带新 `value` 的又一轮 emit |

留在脚本里、平台不接管的部分：

- **申请 `device_code` / `user_code` / 二维码内容**：由脚本按服务方接口自己发起，平台不解析也不转发。
- **轮询与 `interval` 节流**：`pulse.emit` 只负责显示。「多久查一次令牌」「`slow_down` 时把间隔加 5 秒」「`authorization_pending` 继续等」都在脚本里用 `pulse.sleep` + `pulse.http` 自己写，平台不提供隐式轮询或退避。
- **`expired` 的判定**：平台不知道二维码何时失效。要么脚本按 `expires_in` 自己判断后 emit `pulse.qr_status.expired`，要么只靠界面倒计时显示，平台不会自动改状态。
- **登录凭据的保存**：令牌等凭据由脚本用 `pulse.secret`（见 3.13）自己存。事件内容只用于显示，落盘日志里的 `value` 会被换成 `<已隐藏 N 字节>`，`title` / `hint` / `status` / `expires_in` / `close` 原样保留。

```lua
-- @name 扫码登录并签到
-- @cron 0 0 8 * * *
-- @timeout 300

-- 1) 申请一次性登录会话，把二维码内容交给界面
local qr = "https://example.com/device?code=" .. pulse.random.bytes(8)
pulse.emit(pulse.event.qr, {
	value = qr,
	title = "扫码登录",
	hint = "用手机扫一扫，5 分钟内有效",
	expires_in = 300,
})

-- 2) 脚本自己轮询结果，状态变化时再 emit 一次（不带 value，沿用上一份二维码）
local deadline = pulse.now_ms() + 300 * 1000
while pulse.now_ms() < deadline do
	pulse.sleep(3000)
	local poll = pulse.json.decode(pulse.http.get("https://example.com/api/poll", { timeout = 10 }).body)
	if poll.state == "scanned" then
		pulse.emit(pulse.event.qr, { status = pulse.qr_status.scanned })
	elseif poll.state == "confirmed" then
		pulse.emit(pulse.event.qr, { status = pulse.qr_status.confirmed })
		pulse.secret.set("token", poll.token)
		return
	end
end

-- 3) 超时：标记过期，并让这次运行失败，原因进运行记录
pulse.emit(pulse.event.qr, { status = pulse.qr_status.expired })
error("二维码已过期，没有完成登录")
```

### 3.13 加密凭据

登录令牌这类不该明文落盘的值放这里：键是明文，值加密后落盘。

| 签名 | 说明 |
|---|---|
| `pulse.secret.get(key)` | 返回解密后的字符串；键不存在返回 `nil`，解不开时 `error()` |
| `pulse.secret.set(key, value)` | 写入或覆盖，立即落盘 |
| `pulse.secret.del(key)` | 删除键；本来不存在视为成功 |

限制：`key` 非空且不超过 256 字节，`value` 不超过 64 KiB（65536 字节）。超限直接 `error()`，错误信息带上限与实际字节数；不截断——截断后的令牌是另一个令牌。

#### 落盘位置与权限

- 主密钥：数据目录下 `app.key`，32 字节随机密钥，权限 `0600`。面板启动不需要输入任何口令，首次读/写凭据时自动生成。
- 密文：数据目录下 `secrets/<task-id>.json`，目录 `0700`、文件 `0600`，外层是 `{ "<key>": "<base64(nonce|密文|tag)>" }`，每个任务一份、互不影响。
- 加密用 AES-256-GCM，每次写入取新的随机 nonce；写入走「临时文件 + rename」，中途退出不会留下半个文件。
- 主密钥不绑机器：整个数据目录拷到另一台机器上照样能解密。
- 进程内加锁，不做跨进程锁：同一个数据目录请只由一个面板进程使用。

#### 解密失败

`app.key` 被换掉、或凭据文件被手工改过时，`pulse.secret.get` 直接 `error()`：

```
凭据 "token" 无法解密，请重新登录或删除后重新保存（pulse.secret.del("token")；原因: cipher: message authentication failed）
```

不会静默返回 `nil`：脚本分不清「从没登录过」和「登录过但解不开」，就会带着坏令牌继续跑。恢复方式只有重新登录后再 `set` 一次——旧密文只能被旧密钥解开。

读到的主密钥长度不是 32 字节时同样直接报错并给出实际字节数，不要手工改这个文件。

#### 风险说明

这层加密防的是备份、同步盘、误传，以及有人随手打开数据目录：只拿到 `secrets/*.json` 而没有 `app.key` 时，值解不开。它**不防本机恶意进程**：没有口令输入，同机同用户的进程既能读 `app.key`，也就能解开全部凭据。这是「启动不问口令」的必然代价。

所以凭据该轮换还是要轮换，不要把 `pulse.secret` 当成对抗本机攻击者的手段。

## 4. 标准库可用范围

Lua 状态以 `lua.NewState(lua.Options{SkipOpenLibs: true})` 创建，标准库按白名单加载：
目标是防止脚本作者写错（误删文件、误执行命令、误读任意路径），不是隔离恶意代码。

| 库 | 处理 | 原因 |
|---|---|---|
| `string` / `table` / `math` | 全保留 | 纯计算，没有副作用 |
| `coroutine` | 保留 | 只影响脚本自身的调度 |
| base | 保留，`dofile` / `loadfile` / `require` / `module` 置空 | 前两个能读任意文件并执行；`require` 能取到未加载库的表（如 `require("os")`），`module` 依赖未加载的 `package` |
| `os` | 只保留 `time` / `date` / `difftime` / `clock` | `execute`、`exit`、`remove`、`rename`、`setenv`、`getenv`、`setlocale`、`tmpname` 置空：执行命令、退出进程、操作文件、环境变量与国际化设置都不该由标准库代劳 |
| `io` | 不加载 | 文件访问统一走 `pulse.fs` |
| `debug` | 不加载 | 调试内省不属于任务脚本的需求 |
| `channel` | 不加载 | gopher-lua 特有的 channel / goroutine 接口 |
| `package` | 不加载 | 这一轮不做模块化，脚本就是单文件 |

`os` 与 base 是「先整体加载、再把指定函数置空」，所以 `os.date` 的格式化和 `os.time` 的本地时区处理仍是 gopher-lua 的内置实现。被置空的函数在脚本里就是 `nil`，调用会得到 `attempt to call a nil value`。

### 4.1 从标准库迁移

| 原来写法 | 改成 |
|---|---|
| `io.write(...)` | `pulse.info(...)`；写进任务运行日志，不是 stdout |
| `os.time()` | `pulse.now_ms()`；`os.time()` 返回秒、`pulse.now_ms()` 返回毫秒，需要乘 1000 |
| `os.date(fmt, ts)` | `pulse.time.format(ms, layout)`；`ts` 是秒、`ms` 是毫秒（`os.time()` 的结果要先乘 1000）；`layout` 是 Go 布局串，不是 `strftime` 格式 |
| `os.remove(path)` | `pulse.fs.remove(path)`；相对路径基准是脚本所在目录（不是进程工作目录），无返回值，失败时 `error()` |
| `os.execute(cmd)` | `pulse.exec.run(cmd, args, timeout_sec)`；参数是程序名 + 参数数组，不是 shell 字符串、不走 shell；返回 table |

## 5. 可运行片段

### 片段 1：HTTP 请求 + JSON 解析 + 持久化

```lua
-- @name 接口巡检
-- @desc 请求接口并检查业务码，失败时把错误码写进 KV
-- @cron */10 * * * * *
-- @timeout 120
-- @param base_url label="接口地址" type=text default="https://httpbin.org"
-- @param retry label="重试次数" type=number default=2

local resp = pulse.http.get(pulse.args.base_url .. "/json", {
	headers = { ["Accept"] = "application/json" },
	timeout = 10,
	retry = tonumber(pulse.args.retry) or 0,
})

if resp.status ~= 200 then
	pulse.error("接口返回", resp.status, string.sub(resp.body, 1, 200))
	error("HTTP " .. resp.status)
end

local data = pulse.json.decode(resp.body)
pulse.info("url =", data.url, "title =", tostring((data.slideshow or {}).title))

pulse.store.set("last_ok_ms", tostring(pulse.now_ms()))
pulse.info("上次成功:", pulse.time.format(tonumber(pulse.store.get("last_ok_ms")), "2006-01-02 15:04:05"))
```

### 片段 2：精确触发

```lua
-- @name 准点抢购
-- @desc 在目标时刻后 100ms 精确执行，并打印实测偏差
-- @cron 0 0 10 * * *
-- @timeout 0

local target = pulse.target_ms + 100
local skew = pulse.wait_until(target)
pulse.info(string.format("目标 %d，实际偏差 %.3f ms", target, skew))

if skew > 5 then
	pulse.warn("偏差过大，检查系统负载或 NTP 校准")
end
```

### 片段 3：签名、加密、命令与文件

```lua
-- @name 报表打包
-- @desc 生成报表、计算签名、调用外部打包命令，并把结果落盘
-- @cron 0 30 23 * * *
-- @timeout 300
-- @param secret label="签名密钥" type=text required=true secret=true

local body = pulse.json.encode({
	task = pulse.run_id,
	at = pulse.time.format(pulse.now_ms(), "2006-01-02 15:04:05"),
	rows = { 1, 2, 3 },
}, true)

local sign = pulse.crypto.hmac_sha256(body, pulse.args.secret)
local encrypted = pulse.crypto.aes_encrypt(body, string.rep("0123456789abcdef", 2), string.rep("abcdef0123456789", 2))

pulse.fs.write("out/report.json", body)
pulse.fs.write("out/report.enc", encrypted)
pulse.info("sign =", sign, "enc 长度 =", #encrypted, "解密回验 =", pulse.crypto.aes_decrypt(
	encrypted, string.rep("0123456789abcdef", 2), string.rep("abcdef0123456789", 2)) == body)

local result = pulse.exec.run("cmd", { "/c", "echo hello" }, 10)
pulse.info("code =", result.code, "stdout =", result.stdout)
if result.timed_out then
	pulse.error("打包命令超时")
	error("打包超时")
end
```

## 6. 限制与注意事项

- 标准库是白名单：只剩时间查询与纯计算（`string` / `table` / `math` / `coroutine`，加 `os.date` / `os.time` / `os.difftime` / `os.clock`）；base 保留的是纯计算与错误处理函数（`print`、`tostring`、`tonumber`、`type`、`select`、`pcall`、`xpcall`、`load`、`loadstring`、`setmetatable` 等），`require` / `module` / `dofile` / `loadfile` 已置空；`io`、`debug`、`channel`、`package` 不加载。文件一律走 `pulse.fs`，命令一律走 `pulse.exec.run`。这层约束的目的是拦住误写，不是权限边界：`pulse.fs` 与 `pulse.exec.run` 本身仍可读写任意路径、执行任意命令。只运行你信任的脚本。
- 定位是单机自用：一个脚本跑太久会占住该任务的串行通道，请用 `@timeout` 兜底。
- 全局状态会被下一次运行继承；脚本作者要自己约定「不用全局状态做业务判断」。
- 常驻状态被 panic 破坏时，下一次触发会自动重建（重新编译脚本）。
- 解释执行比 Go 慢数十倍，CPU 密集逻辑不合适；IO 等待型任务不受影响。
- `pulse.exec.run` 超时只强杀直接子进程，孙进程可能残留；请在命令里自行保证不留下后台进程。
- 扫码事件是给界面看的，不是日志内容：`pulse.emit` 的 `qr` 行会写进运行日志，但 `value` 已被替换成 `<已隐藏 N 字节>`；需要二维码原文时在脚本里自己处理，不要从日志文件回读。

## 7. 脚本库与任务克隆

脚本不再放在任务目录里，而是放在数据目录的脚本库中，一个脚本可以被多个任务共用：

```
<数据目录>/
  scripts/
    t-3f9a1c/          脚本 id，复用源任务的 id
      app.lua          入口脚本，文件名固定
<任务目录>/
  t-3f9a1c/
    task.json         任务声明、参数值与 script 字段
```

- `task.json` 的 `script` 字段指向脚本库里的脚本 id。同一份脚本可以被多个任务（源任务与
  克隆体）共用，`params`、`desc`、`cron`、`timeout_sec` 与 `values` 各存一份在各自的
  `task.json` 里，改克隆体的参数不影响源任务。
- 旧布局（`app.lua` 和 `task.json` 同在任务目录）在扫描时自动迁移：`app.lua` 原子移到
  `scripts/<id>/app.lua`，`task.json` 补上 `script` 字段。迁移后任务目录里只剩 `task.json`。
- `pulse.fs` 的相对路径与 `pulse.exec.run` 的工作目录基准仍是**任务目录**，不是脚本库：
  脚本被多个任务共用，落盘位置与命令工作目录要跟着各自的任务走。
- 克隆体之间互不串行，可以同时运行；`pulse.store` 与 `pulse.secret` 按任务 id 隔离，
  日志与运行记录也按任务 id 分目录。
- 删除任务只删该任务本身（任务目录、日志、运行历史、`pulse.store` 与 `pulse.secret`）；
  脚本库里已经没有任何任务引用的脚本一并删除。这条自动清理只在扫描目录是默认的
  `<数据目录>/tasks` 时生效；扫描目录被改到别处时，删任务不会删脚本库里的脚本，
  残留脚本需要自己清理。
- 不可用判定：`task.json` 里 `script` 指向的脚本不存在、`task.json` 非法、目录名与 `id`
  不一致、任务目录里出现 `.lua` 文件时，任务标为不可用并给出原因。
