# Lua 任务 API 参考

pulse 有两条执行路径：

| 任务类型 | 来源 | 执行方式 |
|---|---|---|
| `lua` | `tasks/*.lua` 或手动添加的 `.lua` 文件 | 面板进程内用内嵌 Lua 解释器执行，无进程启动开销 |
| `exe` | `tasks/*.exe` 或手动添加的 exe | 按 [任务二进制协议](protocol.md) 的 `describe` / `exec` / `serve` 执行 |

两种任务在同一个任务列表里被扫描、启停、调度、手动运行；调度器不区分类型，只按 cron 触发。
本文只讲 Lua 任务。

## 1. 元数据写在文件头注释里

扫描时面板只读 `.lua` 文件的头部注释（文件开头的连续注释行，遇到第一行非注释内容即结束，行首允许空行与 UTF-8 BOM），不执行脚本。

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
| `@cron` | 是 | 5 段（分 时 日 月 周）或 6 段（秒 分 时 日 月 周），按本机时区解释，与协议文档一致 |
| `@timeout` | 否 | 单次执行超时秒数，`0` 或不写表示不限；超时记 `timeout` 状态 |
| `@param` | 否 | 一条参数声明，可重复；同名 key 不允许重复 |

`@param` 的形式是「key 属性=值 ...」，key 之后可以按任意顺序写属性：

| 属性 | 取值 | 缺省 |
|---|---|---|
| `label` | 界面显示名 | 空 |
| `type` | `text`、`number`、`bool`、`select` | `text` |
| `default` | 默认值（一律按字符串传进脚本） | 空 |
| `required` | `true` / `false`，裸写 `required` 等价于 `true` | `false` |
| `secret` | 同上，为真时界面与日志不回显 | `false` |
| `options` | 仅 `select` 使用，逗号分隔，例如 `options=a,b,c` | 无 |

取值里有空格时用双引号包住，例如 `label="重试次数"`；引号内不支持转义。解析失败会在错误里给出文件与行号，该任务被标记为「不可用」而不是被丢弃。

## 2. 运行模型

- 每个任务持有常驻的 `*lua.LState`：首次触发时创建并编译脚本，之后每次触发直接调用已编译的函数。
- 同一任务串行执行；上一次没跑完时调度器会跳过本次触发并记一条日志。
- 脚本文件内容变化后，下一次触发自动重建状态并重新编译，不需要重启面板。
- 运行期由 `L.SetContext(ctx)` 接管：死循环、`pulse.sleep`、HTTP 请求、`pulse.exec.run` 都能被超时或取消打断。
- Lua 报错、`error()`、Go 侧 panic 全部被捕获成失败记录，面板不会崩。
- 日志：`pulse.log` / `pulse.info` 进正常流，`pulse.warn` / `pulse.error` 进错误流，和 exe 任务一样写到 `logs/<task-id>/<run-id>.log`。
- 状态：`ok`（正常结束）、`failed`（脚本报错或运行被取消）、`timeout`（超过 `@timeout`）。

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

相对路径以脚本所在目录为基准，绝对路径原样使用。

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
- 解释执行比 Go 慢数十倍，CPU 密集逻辑请改用 exe 任务；IO 等待型任务不受影响。
- `pulse.exec.run` 超时只强杀直接子进程，孙进程可能残留；请在命令里自行保证不留下后台进程。
