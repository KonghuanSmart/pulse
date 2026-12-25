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
| `notify_summary` | 否 | 是否把该任务的正式运行（成功/失败/超时/取消，不含配置阶段）汇总进 QQ 通知；面板「推送运行摘要」开关写入，默认关闭，缺失视为关闭；克隆任务不继承源任务的值；不暴露给 Lua 脚本 |
| `values` | 否 | 用户在界面上填写的参数值，缺失时用 `params` 的 `default` |

界面上的编辑口径：任务详情页的任务名、调度（`cron`）、启动参数、「启用调度」开关与「推送运行摘要」开关一起随「保存配置」生效，「放弃更改」还原到已保存的状态；任务列表页的启停开关是即时切换，点了立刻写回 `task.json`。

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
  "notify_summary": false,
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

### 1.1 头部注释（导入元数据与 `@setup`）

任务目录里没有 `task.json` 时，面板读 `app.lua` 开头的连续注释行作为元数据，生成 `task.json`
并立即写回；同时会补一个 id，把该目录改名为这个 id（目录名本身已是合法 id 时直接采用），
并把 `app.lua` 迁进脚本库、写上 `script` 字段。
改名失败时该任务标为不可用并给出原因。从此这些指令只是导入来源：改调度、改参数、改名字
都要改 `task.json`，改注释不再影响已生成的任务。唯一例外是 `@setup`，见本节末尾。

```
-- @name 每日签到
-- @desc 请求示例站点领取奖励
-- @cron 0 1 0 * * *
-- @timeout 300
-- @param token label="Cookie" type=text required=true secret=true
-- @param retry label="重试次数" type=number default=3
-- @param mode label="模式" type=select default=fast options=fast,slow
-- @setup
```

| 指令 | 必填 | 说明 |
|---|---|---|
| `@name` | 是 | 显示名，1–64 字符 |
| `@desc` | 否 | 任务说明 |
| `@cron` | 是 | 5 段或 6 段 cron，按本机时区解释 |
| `@timeout` | 否 | 单次执行超时秒数，`0` 或不写使用默认上限（5 分钟） |
| `@param` | 否 | 一条参数声明，可重复；同名 key 不允许重复 |
| `@setup` | 否 | 无取值；声明该脚本提供配置阶段，见 2.1 |

`@param` 的形式是「key 属性=值 ...」，key 之后可以按任意顺序写属性（`label` / `type` /
`default` / `required` / `secret` / `options`），取值里有空格时用双引号包住，例如
`label="重试次数"`；引号内不支持转义。解析失败会在错误里给出文件与行号，该任务被标记为
「不可用」而不是被丢弃。

`@setup` 与其余指令不同：它声明的是**脚本自身**的行为，导入生成 `task.json` 之后仍然生效——
有没有配置阶段始终按 `app.lua` 头部注释块里有没有 `-- @setup` 判断，不写进 `task.json`。
没写这一行就是不带配置阶段的老脚本；克隆体共用同一份 `app.lua`，所以都带配置阶段。

## 2. 运行模型

- 每个任务持有常驻的 `*lua.LState`：首次触发时创建并编译脚本，之后每次触发直接调用已编译的函数。
- 同一任务串行执行；上一次没跑完时调度器会跳过本次触发并记一条日志。
- 全局并发上限 8（`maxConcurrentRuns`）只约束 **cron 触发的运行**：名额满时其它任务的到点触发延后补跑、不丢弃。手动「运行」、「重新配置」与新建/克隆任务后的自动配置阶段走的是手动入口，不占这 8 个名额，也不受它限制。
- 脚本文件内容变化后，下一次触发自动重建状态并重新编译，不需要重启面板；任务目录改名也会重建。
- 运行期由 `L.SetContext(ctx)` 接管：死循环、`pulse.sleep`、HTTP 请求、`pulse.exec.run`、`pulse.input` 都能被超时或取消打断。
- 等待用户输入（`pulse.input`）与等待扫码期间任务仍算正在运行，会占住该任务的运行串行位：同任务的下一次定时触发被跳过，手动「运行」与「重新配置」被拒（`任务 X 上一次运行还没结束，等它结束后再运行`）；如果这次是 cron 触发的，它还占着一个全局并发名额，手动与配置运行不占。等不到提交就一直到 `timeout_sec` 到点（缺省 5 分钟）才失败，需要等待输入的脚本要把 `task.json` 的 `timeout_sec` 调大（头部注释里的 `@timeout` 只在导入时使用）。登录这类一次性输入请放配置阶段（见 2.1），不要留给定时运行去等。
- Lua 报错、`error()`、Go 侧 panic 全部被捕获成失败记录，面板不会崩。
- 日志：`pulse.log` / `pulse.info` 进正常流，`pulse.warn` / `pulse.error` 进错误流，写到 `logs/<task-id>/<run-id>.log`。
- 状态：`ok`（正常结束）、`failed`（脚本报错）、`canceled`（被取消或面板退出）、`timeout`（超过 `timeout_sec`）。

脚本是**每次触发整体重跑一遍**（包括文件顶层代码），常驻状态只保留 Lua 全局变量、cookie jar 与 `pulse.store`。
不要把上一次运行的业务结果依赖在全局变量里；需要跨运行保存的值请用 `pulse.store`。
带 `-- @setup` 的脚本顶层同样每次触发都会执行一遍，所以顶层只放定义与注册，见 2.1。

### 2.1 两阶段生命周期（`-- @setup`）

需要用户亲自做一次的配置动作（发短信验证码、扫码登录、填一次就存进 `pulse.secret` 的值）放在单独
的**配置阶段**，定时与手动触发只跑**运行阶段**。是否两阶段由 `app.lua` 头部的 `-- @setup` 声明
（见 1.1），阶段回调由三个 API 注册与查询：

| 签名 | 说明 |
|---|---|
| `pulse.setup(fn)` | 注册配置阶段回调；`fn` 必须是函数，一个阶段只能注册一次 |
| `pulse.run(fn)` | 注册运行阶段回调；`fn` 必须是函数，一个阶段只能注册一次 |
| `pulse.phase()` | 当前阶段：`"setup"` 或 `"run"` |

带 `-- @setup` 的脚本：

- 顶层只放定义与注册（`local` 函数、常量、`pulse.setup` / `pulse.run` 注册）。顶层在配置阶段与
  运行阶段都会执行一遍，把业务请求、`pulse.input`、`pulse.secret.set` 留在顶层会两个阶段各跑一次；
  缺注册的检查发生在顶层跑完之后，所以即使报缺注册，顶层也已经执行过了。
- 配置阶段只执行 `pulse.setup` 注册的回调；运行阶段只执行 `pulse.run` 注册的回调；任一阶段缺少
  对应注册直接报错、该次运行记为 `failed`。
- 两个阶段都能用 `pulse.input`、`pulse.secret`、`pulse.http`、`pulse.store` 等现有 API，用
  `pulse.phase()` 区分即可。
- 超时沿用任务 `task.json` 的 `timeout_sec`（缺省 5 分钟），与普通运行同一口径；等待输入时同样占该任务的运行串行位（同任务的下一次定时触发被跳过，手动「运行」/「重新配置」被拒），配置阶段本身由自动配置或手动入口启动，不占调度器的全局并发名额（那 8 个名额只由 cron 触发持有，见第 2 节）；超时打断、日志与运行状态（`ok` / `failed` / `canceled` / `timeout`）也一致。

不带 `-- @setup` 的旧脚本照旧：运行阶段直接执行整个 `app.lua`，没有配置阶段；在这类脚本里调用
`pulse.setup` / `pulse.run` 会报错，提示在 `app.lua` 头部加 `-- @setup`。

配置阶段的触发时机：

| 时机 | 是否触发配置阶段 |
|---|---|
| 新建任务或克隆任务保存完成 | 脚本带 `-- @setup` 时自动启动一次，不阻塞保存本身；需要输入时等待输入弹窗自动弹出。不带 `-- @setup` 不触发 |
| 应用启动、扫描任务目录 | —（不触发） |
| 任务详情页点「重新配置」（服务方法 `SetupTask`） | 对带 `-- @setup` 的脚本启动一次配置阶段 |
| 定时触发、手动「运行」 | 只跑运行阶段（没有 `-- @setup` 的脚本则整个 `app.lua`） |

运行阶段不会自动弹登录：定时触发与手动运行只执行 `pulse.run` 回调。脚本在缺凭据或凭据失效时要
直接 `error()`，错误文案提示用户到任务详情点「重新配置」。`pulse.input` 在运行阶段技术上仍可用，
但不要用它做这条登录流程——无人值守的定时触发等不到人，只会占到 `timeout_sec` 超时。

配置阶段与普通运行共用运行历史与日志目录：配置阶段那次运行同样是一条运行记录，只是多带
`phase="setup"` 字段（普通运行没有这个字段），执行历史里显示「配置」标识。配置阶段走该任务同一个
串行锁，上一次没结束时再点「重新配置」或「运行」会被拒。

重新配置时的凭据口径（只针对重新配置流程）：配置阶段总是执行登录，但旧**登录**凭据（如 `pkey` /
`heybox_id` / `nickname`）只在新登录成功并校验通过之后才覆盖——脚本要在这之后才 `pulse.secret.set`。
点「重新配置」后取消、终止、超时或失败都不删除也不覆盖旧登录凭据，该任务之后的定时运行仍用旧登录
凭据。缺失的设备/辅助字段（如 `device_id` / `x_xhh_tokenid`）仍可能在登录前初始化（已有值不写），
不影响旧登录凭据。

这条保证只管重新配置流程：运行阶段（定时或手动运行）接口返回凭据失效（如 `relogin` / `lack_token`）
时，脚本仍可能清空失效凭据并报错提示重新配置。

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
| `pulse.input(spec)` | 阻塞等待用户在表单输入，返回字段键值表，见下文 3.14 |
| `pulse.setup(fn)` / `pulse.run(fn)` | 注册配置阶段 / 运行阶段回调，只对带 `-- @setup` 的脚本有意义，见 3.15 |
| `pulse.phase()` | 当前阶段：`"setup"` 或 `"run"`，见 3.15 |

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
| `pulse.encode.gzip(s)` | gzip 压缩，返回**原始 gzip 二进制字符串**（不是 base64） |

`pulse.encode.iconv` 支持的编码名（大小写不敏感）：`utf-8`、`gbk`、`gb18030`、`big5`。
`from` 与 `to` 相同时原样返回。编码名不认识时 `error()`，错误信息里列出支持的编码；目标编码无法表示某个字符时也 `error()`。
非法源字节不会报错：会被替换成 U+FFFD（一个不可见的占位字符）并继续转换。抓 GBK 网页时个别坏字节不该让整个任务失败，所以这里不报错；如果替换字符会干扰后续处理，请在上游修正源数据。

```lua
local gbk = pulse.encode.iconv("中文", "utf-8", "gbk")
pulse.info(pulse.encode.iconv(gbk, "GBK", "UTF-8") == "中文")
```

`pulse.encode.gzip` 的返回值就是 gzip 字节流本身（`1f 8b` 开头），可以直接当请求体发出去，或直接 `pulse.fs.write` 落盘；要放进 JSON、放进文本字段或需要可打印时，先套一层 `pulse.encode.base64_enc`。没有对应的解压 API：压缩只用于产出（上传、落盘），别把它当中间编码在脚本里来回转。

```lua
local gz = pulse.encode.gzip('{"rows":[1,2,3]}')
pulse.fs.write("out/report.json.gz", gz)                       -- 原始二进制，直接落盘
pulse.info("gzip 字节数 =", #gz, "base64 =", pulse.encode.base64_enc(gz))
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
| `pulse.crypto.sha512(s [, opts])` | 返回 64 字节摘要的小写十六进制（128 个 hex 字符）；`opts` 可覆盖内部函数，见下 |
| `pulse.crypto.hmac_sha256(s, key)` | 返回小写十六进制 |
| `pulse.crypto.hmac_sha512(s, key [, opts])` | 返回小写十六进制；省略 `opts` 等同标准 HMAC-SHA512（block size 128） |
| `pulse.crypto.rsa_encrypt(pubkey_b64, plain)` | RSA 公钥加密，返回标准 base64 密文（无换行） |
| `pulse.crypto.aes_encrypt(plain, key_hex, iv_hex)` | AES-CBC + PKCS7，返回 base64 密文 |
| `pulse.crypto.aes_decrypt(cipher_b64, key_hex, iv_hex)` | 上述过程的逆运算，返回明文 |
| `pulse.crypto.crc32(s [, poly])` | 反射式 CRC-32，返回无符号整数（0–4294967295） |

`key_hex` 必须是 16、24 或 32 字节的十六进制（AES-128/192/256），`iv_hex` 必须是 16 字节的十六进制。

```lua
pulse.info(pulse.crypto.sha512("abc"))                    -- 128 个 hex 字符
pulse.info(pulse.crypto.hmac_sha512("abc", "secret"))     -- 省略 opts = 标准 HMAC-SHA512
pulse.info(pulse.crypto.crc32("123456789"))               -- 3421780262（0xCBF43926，CRC-32/ISO-HDLC 标准检出值）
```

#### SHA-512 变体参数 `opts`

`sha512` 与 `hmac_sha512` 都接受可选表 `opts`，用来替换 SHA-512 的四路线性函数、选择函数、初始向量、轮常量与 HMAC 的填充字节。不传，或传空表 `{}`，就是标准 SHA-512。

| 字段 | 类型 | 默认（标准值） | 说明 |
|---|---|---|---|
| `sigma0` | 3 项数组 | `shr 7` / `rot 1` / `rot 8` | 消息扩展小 σ0 |
| `sigma1` | 3 项数组 | `shr 6` / `rot 19` / `rot 61` | 消息扩展小 σ1 |
| `big_sigma0` | 3 项数组 | `rot 28` / `rot 34` / `rot 39` | 压缩函数大 Σ0 |
| `big_sigma1` | 3 项数组 | `rot 14` / `rot 18` / `rot 41` | 压缩函数大 Σ1 |
| `ch` | 字符串 | `"std"` | 压缩函数里的选择函数：`"std"` 是 `(x & (y ^ z)) ^ z`（标准 SHA-512），`"alt"` 是 `(x & (y ^ z)) ^ y` |
| `iv` | 8 项数组 | 标准 SHA-512 初始向量 | 每项一个 64 位 hex 字符串（16 个 hex 字符），8 项都要写 |
| `k` | 轮次 → hex 的表 | 标准 SHA-512 轮常量 | 稀疏覆盖：键是 1–80 的轮次整数，值是 64 位 hex 字符串（16 个 hex 字符）；没给的轮次沿用标准常量，把 80 项写全也可以 |
| `ipad` / `opad` | 0–255 的整数 | `54`（0x36）/ `92`（0x5c） | **只有 `hmac_sha512` 接受**：HMAC 内层 / 外层的填充字节；`sha512` 传这两项直接 `error()` |

四个 σ 都是长度 3 的数组，元素形如 `{ op = "rot", n = 13 }`：`rot` 是右循环移位、`shr` 是右移且高位补 0，三项的异或就是该函数的结果。元素只认 `op` 与 `n` 两个字段，两个都必填。表里没写的字段取标准值——只覆盖你确实要改的那两三个函数，其余留默认即可。

`opts` 违反约定一律 `error()`，不会退回默认值继续算：`opts` 不是表、未知字段、值的类型不对、`ch` 不是 `std` 或 `alt`、σ 不是 3 项、`iv` 不是 8 项、`k` 的键不是 1–80 的轮次整数、`ipad` / `opad` 不是 0–255 的整数、把 `ipad` / `opad` 传给 `sha512`、`op` 不是 `rot` 或 `shr`、`n` 不是整数或越界（`shr` 是 0–63、`rot` 是 1–63）、σ 的元素多写或漏写字段、`iv` / `k` 的元素不是 16 个 hex 字符，都当场报错。`opts` 只作用于这一次调用，不改默认行为；`hmac_sha512` 的 `opts` 只换掉其中的 SHA-512（与 `ipad` / `opad`），HMAC 自身的 block size 128 不变，超长密钥按同一个变体哈希再当密钥用。

#### `rsa_encrypt`

| 参数 | 说明 |
|---|---|
| `pubkey_b64` | 公钥：X.509 SubjectPublicKeyInfo DER 的 base64。中间的空白（换行、制表、空格）会被忽略，可以把 PEM 里那一整段 base64 原样贴进来 |
| `plain` | 明文字符串 |

填充用 PKCS#1 v1.5，返回**标准 base64** 密文、不含换行。公钥不是合法 base64、DER 解析失败、不是 RSA 公钥时 `error()`；明文长度超过「模数字节数 − 11」时 `error()`（PKCS#1 v1.5 的上限），不截断。填充带随机数，同一份明文每次加密得到的密文都不一样——要判定两次是否同一明文，只能解回来比对，或改比原文的摘要。

```lua
local cipher_b64 = pulse.crypto.rsa_encrypt(pubkey_b64, plain)
pulse.info("密文长度 =", #cipher_b64)
```

#### `crc32`

反射式 CRC-32：初值 `0xFFFFFFFF`、算完取反，`poly` 默认 `0xEDB88320`，也就是常见的 IEEE 802.3 CRC-32（与 Go 的 `hash/crc32.IEEE` 一致）。返回 Lua number 形式的无符号整数，取值 0–4294967295。

`poly` 可以直接传 0–4294967295 的无符号整数，也可以传负数——按 32 位截断取低位，`-2002471520` 与 `0x88A4B5A0` 是同一个多项式。`s` 不是字符串走 Lua 的 CheckString 类型错，`poly` 不是整数或数值超出 32 位可表示的范围时 `error()`（错误信息里带允许区间），不会默默取模。

```lua
pulse.info(pulse.crypto.crc32("123456789"))                        -- 3421780262
pulse.info(pulse.crypto.crc32("123456789", -2002471520) == pulse.crypto.crc32("123456789", 0x88A4B5A0))
```

#### 自定义 SHA-512 变体（示例）

有的服务端签名把 SHA-512 的四路 σ、选择函数、轮常量、HMAC 填充字节换掉（常见于魔改过的签名算法）。对方的实现改了哪几个参数，就把哪几个字段按它的常量逐项抄进来，其余留默认：

```lua
-- 小黑盒签名用的变体：sigma1 / big_sigma0 / ch / 轮常量 61–80 / ipad / opad，其余留标准值
local opts = {
	sigma1 = { { op = "shr", n = 6 }, { op = "rot", n = 38 }, { op = "rot", n = 55 } },
	big_sigma0 = { { op = "rot", n = 39 }, { op = "rot", n = 21 }, { op = "rot", n = 31 } },
	ch = "alt",
	k = {
		-- k 是稀疏覆盖：键是轮次（1–80），值是 16 个 hex 字符。
		-- 这里把对方实现里第 61–80 轮的常量逐条抄进来，没列的轮次沿用标准值：
		-- [61] = "xxxxxxxxxxxxxxxx",
		-- [62] = "xxxxxxxxxxxxxxxx",
		-- ...
		-- [80] = "xxxxxxxxxxxxxxxx",
	},
	ipad = 82,
	opad = 108,
}

local sig = pulse.crypto.hmac_sha512(msg, key, opts)
pulse.info("sig =", sig)
```

这组参数算出来的是**变体摘要**，不是标准 SHA-512：同样输入用不传 `opts` 的 `pulse.crypto.sha512` 会得到完全不同的值，别拿标准值去核对变体的结果。反过来也一样，不要给标准校验值的场景传 `opts`。

这些参数是给特定协议复刻用的：只有确实按对方实现传参的那一处才带 `opts`，`pulse.crypto.sha512` / `hmac_sha512` 的默认调用不受任何自定义影响。变体参数写错是**不报错**的——项数与类型都对、但某个 `n` 抄错、`rot` / `shr` 写反、`ch` 写错、`k` 少填一轮或 `ipad` / `opad` 抄错时，opts 照样通过校验，只是算出来的是另一套摘要，签名只会被服务端静静拒掉。所以请照源码逐项核对，并先用一组已知的输入与期望输出把摘要对上，再接到业务请求里。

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

相对路径以任务目录（`tasks/<task-id>/`）为基准，绝对路径原样使用。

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

- 工作目录是任务目录。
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

上面这份是不带 `-- @setup` 的写法，整段都在运行阶段执行，因此每一轮运行缺凭据时都会出码等扫码。
想把扫码登录做成“只配一次”：把申请二维码与轮询写进 `pulse.setup` 回调并保存凭据，运行阶段只读
`pulse.secret`（见 2.1 与 3.15）。

### 3.13 加密凭据

登录令牌这类不该明文落盘的值放这里：键是明文，值加密后落盘。凭据一般在配置阶段（`pulse.setup` 回调，见 2.1）写入，运行阶段只读。重新配置时旧**登录**凭据（如 `pkey` / `heybox_id` / `nickname`）只在新登录成功并校验通过后才覆盖：取消、终止、超时、失败都不删除也不覆盖旧登录凭据；缺失的设备/辅助字段（如 `device_id` / `x_xhh_tokenid`）仍可能在登录前初始化（已有值不写）。运行阶段接口返回凭据失效（如 `relogin` / `lack_token`）时，脚本仍可能清空失效凭据并报错提示重新配置。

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

### 3.14 等待用户输入表单

`pulse.input(spec)` 是阻塞式 API：调用后脚本挂起，界面弹出表单；用户提交后返回 `{ [key] = value }` 表。与 3.12 的 `pulse.emit` 不同，后者只把事件推给界面、脚本继续跑；`pulse.input` 会一直等到用户提交、运行被终止或任务超时。表单字段可以带一个内嵌按钮（`button`），点击时在不关闭弹窗的前提下执行脚本回调，用于「获取验证码」这类附带动作（见下文「字段按钮」）。

```lua
local form = pulse.input({
	title = "手机号登录",
	hint = "验证码已发送至 138****5678",
	fields = {
		{ key = "code", label = "验证码", placeholder = "6 位数字", max_length = 6 },
		{ key = "password", label = "密码", type = "password" },
	},
})
-- 用 form.code 调用登录接口；成功后把 token 用 pulse.secret.set 保存（登录放配置阶段，见下方示例）
```

#### `spec` 字段

| 字段 | 必填 | 默认 | 说明 |
|---|---|---|---|
| `title` | 是 | — | 非空字符串，弹窗标题 |
| `hint` | 否 | 空 | 可选说明文案（字符串） |
| `submit_label` | 否 | `"提交"` | 弹窗提交按钮文案（非空白字符串） |
| `fields` | 是 | — | 1–8 个字段的表 |

每个字段：

| 字段 | 必填 | 默认 | 说明 |
|---|---|---|---|
| `key` | 是 | — | 字母、数字、下划线，≤64 字节；表单内唯一 |
| `label` | 是 | — | 字段显示名（字符串） |
| `type` | 否 | `"text"` | `"text"` 或 `"password"`（界面掩码） |
| `placeholder` | 否 | 空 | 输入框占位文案（字符串） |
| `max_length` | 否 | `64` | 最大长度，按字符（rune）计，上限 `1024` |
| `required` | 否 | `true` | 是否必填 |
| `button` | 否 | 无 | 字段旁的内嵌按钮，见下 |

以上约定（字段名、数量、类型或取值）违反时直接 `error()`，错误信息说明期望值；不会截断声明或输入。

`spec` 表与字段表都只接受上面列出的属性名：出现未约定的属性名（比如把 `max_length` 拼成 `max_len`）直接 `error()` 并列出该层允许的属性名，不会静默忽略或退回默认值。

#### 字段按钮：`button`

字段旁的内嵌按钮：用户点击时在等待输入的这次运行上执行脚本回调，用来做「获取验证码」这类不关闭弹窗的附带动作。`button` 必须是表：

| 字段 | 必填 | 默认 | 说明 |
|---|---|---|---|
| `label` | 是 | — | 按钮文案（非空白字符串） |
| `on_click` | 是 | — | 点击时执行的函数，签名 `function(values)` |
| `cooldown_sec` | 否 | `0` | 成功后的冷却秒数，`0–3600` 的整数；`0` 表示不冷却 |

`button` 表同样只接受 `label` / `on_click` / `cooldown_sec`：多写或拼错属性名（如 `cooldown`）直接 `error()` 并列出允许的属性名（同 `spec` 与字段表的严格校验）。

- 回调参数 `values` 是表单**所有**字段当前的原始字符串值（没填过的字段是空串 `""`）。它只对当前这次点击的输入传值：服务层不做 `required` / `max_length` 校验，是否合法由 `on_click` 自己判断。
- 点击不关闭弹窗，也不清空已填内容。`on_click` 可以调用 `pulse.http`、`pulse.log` / `pulse.info` / `pulse.warn` 等既有 API；**不能再调用 `pulse.input`**（会被待填表单校验拒绝）。
- 返回 `nil` 或字符串算成功，字符串可作为成功提示显示在表单内；`cooldown_sec > 0` 时成功后该按钮在该请求上进入冷却，按钮文案显示剩余秒数（如 `获取验证码 (59s)`），界面轮询与重开弹窗都保持剩余秒数。
- `on_click` 里 `error("...")`（或运行时错误、回调返回非 `nil`/字符串）算失败：错误文案显示在表单内，按钮立即恢复可点、**不进入冷却**，运行继续等待。
- 回调执行期间按钮显示 `发送中…` 并禁用，同时禁用提交与其它字段按钮；重复点击、冷却中点击、回调执行期间提交都返回明确错误，不会并行进入同一个 Lua 状态。
- 按钮不改变 `pulse.input` 的返回语义：只有整表提交才返回字段表（带按钮的字段也照常提交），超时、取消与提交校验的规则不变。

错误文案：

| 情形 | 文案 |
|---|---|
| `submit_label` 为空白 | `pulse.input 的 submit_label 不能为空` |
| `submit_label` 不是字符串 | `pulse.input 的 submit_label 必须是字符串` |
| `button` 不是表 | `pulse.input 字段 "code" 的 button 必须是表` |
| `button.label` 缺失或空白 | `pulse.input 字段 "code" 的 button 的 label 不能为空` |
| `on_click` 缺失 | `pulse.input 字段 "code" 的 button 的 on_click 不能为空` |
| `on_click` 不是函数 | `pulse.input 字段 "code" 的 button 的 on_click 必须是函数` |
| `cooldown_sec` 不是 0–3600 的整数 | `pulse.input 字段 "code" 的 button 的 cooldown_sec 必须是 0–3600 的整数，收到 ...` |
| 点击没有按钮的字段 | `表单字段 "phone" 没有可点击的按钮` |
| 按钮没有 `on_click` 回调 | `表单字段 "code" 的按钮没有 on_click 回调` |
| 回调返回非 `nil`/字符串 | `pulse.input 字段 "code" 的按钮回调必须返回 nil 或字符串，收到 boolean` |
| 回调还在执行时再次点击 | `按钮回调还在执行中，请稍候再点击` |
| 冷却中再次点击 | `按钮冷却中，请 59 秒后再试` |
| 回调执行期间提交 | `按钮操作还在处理中，请稍候再提交` |

#### 等待与返回语义

- 不设输入级超时，也不返回 `nil`。等待持续到用户提交、运行被终止（停止）或任务 `timeout_sec` 到点；终止与超时走现有运行上下文报错，运行记录分别为 `canceled` / `timeout`。
- 成功返回 `table`，键是字段 `key`，值是字符串；`required = false` 且未填的字段是空串 `""`。
- 提交时服务层按 `spec` 校验：必填为空或超过 `max_length` 时拒绝提交，错误显示在界面，弹窗不关闭。业务校验（如验证码必须是 6 位数字）由脚本判断：点击时能做的（发码前校验手机号格式）放进 `button.on_click` 用 `error()` 报给用户，剩下的在拿到提交值后判断，不通过再调一次 `pulse.input` 重新问。
- 同一次运行同时只有一个待提交表单；每次调用带请求 id，提交时校验 id，过期或不匹配的提交会被拒绝。
- 输入值只作为返回值交给脚本：不写运行日志、不进运行历史、不进 `RunRow`，也不走 `ctl` 事件流；`password` 字段在界面掩码。需要保存凭据时用 3.13 的 `pulse.secret.set`。
- 界面等待输入与扫码共用展示位（侧栏状态、跨页提示条、任务详情卡、聚焦弹窗）。弹窗只能「先放后台」（收起后提示条、详情卡、侧栏状态仍在）或「终止运行」，不提供「关闭即取消」回传脚本；收起弹窗不会让 `pulse.input` 返回。
- 配置阶段与运行阶段都能调用 `pulse.input`；登录/一次性配置类输入放配置阶段（见 2.1），运行阶段不要用它等用户登录。

#### 示例：手机号验证码登录（配置阶段收输入，运行阶段只用凭据）

登录这类一次性输入放配置阶段：`app.lua` 头部写 `-- @setup`，配置阶段用一次 `pulse.input` 同时收手机号与验证码
（验证码字段带「获取验证码」按钮，点击时由 `on_click` 发码并进入冷却）再保存凭据，运行阶段只读凭据
（阶段规则见 2.1、3.15，带业务请求的完整版见第 5 节片段 4）。

```lua
-- @name 手机号登录配置
-- @desc 配置阶段一次收手机号与验证码并保存凭据；运行阶段只用凭据
-- @cron 0 0 8 * * *
-- @timeout 600
-- @setup

local base = "https://example.com" -- 换成你的接口根地址

-- 手机号格式校验放在这里：on_click 里出错用 error() 显示给用户，错误文案里不要带上手机号本身
local function normalize_phone(raw)
	local digits = string.gsub(raw or "", "%D", "")
	if #digits ~= 11 then
		return nil
	end
	return digits
end

local function send_login_code(phone)
	local sent = pulse.http.post(base .. "/sms/send", {
		body = pulse.json.encode({ phone = phone }),
		timeout = 10,
	})
	if sent.status ~= 200 then
		error("发送验证码失败: HTTP " .. sent.status)
	end
end

pulse.setup(function()
	local form = pulse.input({
		title = "手机号登录",
		hint = "先点「获取验证码」，再填验证码登录",
		submit_label = "登录",
		fields = {
			{ key = "phone", label = "手机号", placeholder = "11 位手机号", max_length = 20 },
			{
				key = "code",
				label = "验证码",
				placeholder = "短信验证码",
				max_length = 8,
				button = {
					label = "获取验证码",
					cooldown_sec = 60,
					on_click = function(values)
						local phone = normalize_phone(values.phone)
						if not phone then
							error("请输入正确的手机号")
						end
						send_login_code(phone)
						return "验证码已发送"
					end,
				},
			},
		},
	})

	local phone = normalize_phone(form.phone)
	if not phone then
		error("手机号格式不正确，请到任务详情点「重新配置」重新填写")
	end
	if not string.match(form.code, "^%d+$") then
		error("验证码格式不正确，请到任务详情点「重新配置」重新填写")
	end

	local login = pulse.http.post(base .. "/login/sms", {
		body = pulse.json.encode({ phone = phone, code = form.code }),
		timeout = 10,
	})
	if login.status ~= 200 then
		error("验证码登录失败: HTTP " .. login.status)
	end
	local token = pulse.json.decode(login.body).token
	if not token or token == "" then
		error("登录响应里没有 token")
	end
	pulse.secret.set("token", token)
	pulse.info("登录成功，凭据已加密保存")
end)

pulse.run(function()
	local token = pulse.secret.get("token")
	if not token then
		error("没有登录凭据，请到任务详情点「重新配置」完成登录")
	end
	local resp = pulse.http.get(base .. "/api/me", {
		headers = { ["Authorization"] = "Bearer " .. token },
		timeout = 10,
	})
	if resp.status == 401 or resp.status == 403 then
		error("登录凭据已失效，请到任务详情点「重新配置」重新登录")
	end
	if resp.status ~= 200 then
		error("业务请求失败: HTTP " .. resp.status)
	end
	pulse.info("token 可用，HTTP", resp.status)
end)
```

### 3.15 生命周期注册：`pulse.setup` / `pulse.run` / `pulse.phase`

| 签名 | 说明 |
|---|---|
| `pulse.setup(fn)` | 注册配置阶段回调。`fn` 必须是函数（否则 `error()`）；同一阶段只能注册一次，重复注册 `error()` |
| `pulse.run(fn)` | 注册运行阶段回调。`fn` 必须是函数（否则 `error()`）；同一阶段只能注册一次，重复注册 `error()` |
| `pulse.phase()` | 返回当前阶段：`"setup"` 或 `"run"` |

- 只在 `app.lua` 头部带 `-- @setup` 的脚本里有意义：`pulse.setup` / `pulse.run` 注册的回调按阶段分别执行（规则见 2.1）。不带 `-- @setup` 的老脚本调这两个函数会 `error()`，提示在 `app.lua` 头部加 `-- @setup`；老脚本的运行阶段本来就是整个文件从头跑到尾。
- 带 `-- @setup` 的脚本：配置阶段只执行 `pulse.setup` 回调，运行阶段只执行 `pulse.run` 回调；某个阶段没有对应注册时，该阶段运行直接报错、记 `failed`。
- 顶层（两个注册之外的代码）在两种阶段都会被编译执行：只放函数定义、常量与注册，不要把业务请求、`pulse.input`、`pulse.secret.set` 留在顶层。
- 两个阶段都能用现有 API（`pulse.http` / `pulse.input` / `pulse.secret` / `pulse.store` / `pulse.fs` / `pulse.exec.run` 等），用 `pulse.phase()` 区分即可；超时、串行锁与运行记录口径与普通运行一致（配置阶段记录带 `phase="setup"`）。

报错文案（写进运行记录的 `Error`）：

| 情形 | 文案 |
|---|---|
| 脚本没声明 `-- @setup` 却跑配置阶段（如对未声明的脚本调 `SetupTask`） | `脚本未声明 -- @setup，不能运行配置阶段：请在脚本头部添加 -- @setup 并改用 pulse.setup / pulse.run 双钩子结构` |
| 带 `-- @setup` 但缺配置回调 | `脚本未注册配置回调：请在 app.lua 顶层调用 pulse.setup(fn) 并把配置阶段逻辑放进该函数` |
| 带 `-- @setup` 但缺运行回调 | `脚本未注册运行回调：请在 app.lua 顶层调用 pulse.run(fn) 并把运行阶段逻辑放进该函数` |
| 旧脚本（没 `-- @setup`）调 `pulse.setup` / `pulse.run` | `pulse.setup 需要在脚本头部声明 -- @setup 并改用双钩子结构：顶层定义函数，再用 pulse.setup 注册配置回调、pulse.run 注册运行回调`（`pulse.run` 同理） |
| `fn` 不是函数 | `pulse.setup 需要传入函数，例如 pulse.setup(function() ... end)`（`pulse.run` 同理） |
| 同一阶段重复注册 | `pulse.setup 重复注册：每个脚本只能注册一个配置回调` / `pulse.run 重复注册：每个脚本只能注册一个运行回调` |

```lua
-- @name 两阶段骨架
-- @cron 0 0 8 * * *
-- @timeout 600
-- @setup

local function checkin(token)
	return pulse.http.get("https://example.com/api/me", {
		headers = { ["Authorization"] = "Bearer " .. token },
		timeout = 10,
	})
end

pulse.setup(function()
	-- 只在这里要用户输入、发验证码、保存凭据
	local form = pulse.input({
		title = "登录",
		fields = { { key = "token", label = "令牌", type = "password" } },
	})
	pulse.secret.set("token", form.token)
end)

pulse.run(function()
	local token = pulse.secret.get("token")
	if not token then
		error("没有登录凭据，请到任务详情点「重新配置」完成登录")
	end
	pulse.info("业务请求 status =", checkin(token).status)
end)
```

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
| `os.remove(path)` | `pulse.fs.remove(path)`；相对路径基准是任务目录（不是进程工作目录），无返回值，失败时 `error()` |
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

### 片段 4：`-- @setup` 两阶段（小黑盒式手机号验证码登录）

配置阶段要用户一次填完手机号与验证码并保存凭据；运行阶段只用凭据，缺凭据或失效直接报错。

```lua
-- @name 小黑盒式手机号登录
-- @desc 配置阶段短信登录并保存凭据；运行阶段只用凭据签到，缺凭据/失效时提示重新配置
-- @cron 0 0 8 * * *
-- @timeout 600
-- @setup

local base = "https://example.com" -- 换成你的接口根地址（小黑盒的请求签名见 3.6 的 hmac_sha512 变体）

-- 顶层只放定义：两个回调共用，顶层本身不发请求、不等输入
local function normalize_phone(raw)
	local digits = string.gsub(raw or "", "%D", "")
	if #digits ~= 11 then
		return nil
	end
	return digits
end

local function send_sms(phone)
	local sent = pulse.http.post(base .. "/account/sms/send", {
		body = pulse.json.encode({ area_code = 86, phone = phone }),
		timeout = 10,
	})
	if sent.status ~= 200 then
		error("发送验证码失败: HTTP " .. sent.status)
	end
end

pulse.setup(function()
	pulse.info("配置阶段, phase =", pulse.phase())
	if pulse.secret.get("token") then
		pulse.info("已有凭据，本次配置会重新登录，新登录成功后才覆盖旧登录凭据")
	end

	local form = pulse.input({
		title = "手机号登录",
		hint = "先点「获取验证码」，再填验证码登录",
		submit_label = "登录",
		fields = {
			{ key = "phone", label = "手机号", placeholder = "11 位手机号", max_length = 20 },
			{
				key = "code",
				label = "验证码",
				placeholder = "短信验证码",
				max_length = 8,
				button = {
					label = "获取验证码",
					cooldown_sec = 60,
					on_click = function(values)
						local phone = normalize_phone(values.phone)
						if not phone then
							error("请输入正确的手机号")
						end
						send_sms(phone)
						return "验证码已发送"
					end,
				},
			},
		},
	})

	local phone = normalize_phone(form.phone)
	if not phone then
		error("手机号格式不正确，请到任务详情点「重新配置」重新填写")
	end
	if not string.match(form.code, "^%d+$") then
		error("验证码格式不正确，请到任务详情点「重新配置」重新填写")
	end

	local login = pulse.http.post(base .. "/account/login/sms", {
		body = pulse.json.encode({ area_code = 86, phone = phone, code = form.code }),
		timeout = 10,
	})
	if login.status ~= 200 then
		error("验证码登录失败: HTTP " .. login.status)
	end

	local token = pulse.json.decode(login.body).token
	if not token or token == "" then
		error("登录响应里没有 token")
	end
	pulse.secret.set("token", token)
	pulse.info("登录成功，凭据已加密保存")
end)

pulse.run(function()
	local token = pulse.secret.get("token")
	if not token then
		error("没有登录凭据，请到任务详情点「重新配置」完成登录")
	end

	local resp = pulse.http.post(base .. "/api/checkin", {
		headers = { ["Authorization"] = "Bearer " .. token },
		body = "{}",
		timeout = 10,
	})

	if resp.status == 401 or resp.status == 403 then
		error("登录凭据已失效，请到任务详情点「重新配置」重新登录")
	end
	if resp.status ~= 200 then
		pulse.error("签到失败，status =", resp.status, string.sub(resp.body, 1, 200))
		error("业务请求失败: HTTP " .. resp.status)
	end
	pulse.info("签到成功，status =", resp.status)
end)
```

## 6. 限制与注意事项

- 标准库是白名单：只剩时间查询与纯计算（`string` / `table` / `math` / `coroutine`，加 `os.date` / `os.time` / `os.difftime` / `os.clock`）；base 保留的是纯计算与错误处理函数（`print`、`tostring`、`tonumber`、`type`、`select`、`pcall`、`xpcall`、`load`、`loadstring`、`setmetatable` 等），`require` / `module` / `dofile` / `loadfile` 已置空；`io`、`debug`、`channel`、`package` 不加载。文件一律走 `pulse.fs`，命令一律走 `pulse.exec.run`。这层约束的目的是拦住误写，不是权限边界：`pulse.fs` 与 `pulse.exec.run` 本身仍可读写任意路径、执行任意命令。只运行你信任的脚本。
- 定位是单机自用：一个脚本跑太久会占住该任务的串行通道，请用 `@timeout` 兜底。
- 全局状态会被下一次运行继承；脚本作者要自己约定「不用全局状态做业务判断」。
- 常驻状态被 panic 破坏时，下一次触发会自动重建（重新编译脚本）。
- 解释执行比 Go 慢数十倍，CPU 密集逻辑不合适；IO 等待型任务不受影响。
- `pulse.exec.run` 超时只强杀直接子进程，孙进程可能残留；请在命令里自行保证不留下后台进程。
- 扫码事件是给界面看的，不是日志内容：`pulse.emit` 的 `qr` 行会写进运行日志，但 `value` 已被替换成 `<已隐藏 N 字节>`；需要二维码原文时在脚本里自己处理，不要从日志文件回读。
- `pulse.input` 是阻塞式等待：等待期间占该任务的运行串行位（同任务的定时触发被跳过，手动「运行」/「重新配置」被拒；cron 触发的那次运行还占着一个调度并发名额，手动与配置运行不占，见第 2 节），等不到提交就一直到 `timeout_sec` 到点（缺省 5 分钟）并记 `timeout`；要等用户输入的脚本（配置阶段，见 2.1）要把 `task.json` 的 `timeout_sec` 调大（头部 `@timeout` 只在导入时使用）。输入值不在运行日志、运行历史与 `RunRow` 里，需要留存凭据用 `pulse.secret`，不要自己打印到日志。字段按钮的 `on_click` 也在这条运行上执行：可调用 `pulse.http` 等现有 API，不能再调 `pulse.input`；`on_click` 里的 `error()` 只把文案显示在表单内（按钮立即恢复、不冷却、等待继续），不会中止运行。
- 带 `-- @setup` 的脚本顶层只放定义与注册：顶层在配置阶段与运行阶段都会执行一遍，业务请求、`pulse.input`、`pulse.secret.set` 留在顶层会两个阶段各跑一次（见 2.1）。
- 运行阶段不会自动弹登录：定时触发与手动「运行」只执行 `pulse.run` 回调；缺凭据/凭据失效时直接 `error()` 并提示到任务详情点「重新配置」，不要在运行阶段用 `pulse.input` 等用户登录。
- `pulse.secret` 按任务 id 隔离，克隆体不共享凭据：带 `-- @setup` 的克隆体保存后各自启动一次配置阶段，每个任务要各自配一次。
- 带 `-- @setup` 但没注册 `pulse.setup` 或 `pulse.run`：对应阶段报错并记 `failed`；旧的、不带 `-- @setup` 的脚本里调 `pulse.setup` / `pulse.run` 也报错，提示加 `-- @setup`。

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
- `-- @setup` 写在脚本库里的那份 `app.lua` 头部，不进 `task.json`：同一脚本的克隆体都带配置
  阶段，但 `pulse.secret` 与运行历史按任务 id 隔离，所以每个克隆体保存后各自触发一次配置阶段、
  各自配一次凭据。
