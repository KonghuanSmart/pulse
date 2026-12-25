---
name: pulse-script-author
description: 给 Pulse 面板写可直接放进面板运行的 Lua 任务时使用。任务由脚本库里的 `scripts/<script-id>/app.lua`（执行逻辑）与任务目录里的 `tasks/<id>/task.json`（元数据真源，含 script/name/desc/cron/超时/参数声明）组成。覆盖 task.json 字段、cron 调度写法与边界、`-- @setup` 两阶段生命周期（配置阶段 pulse.setup / 运行阶段 pulse.run / pulse.phase，新建与克隆保存后自动跑一次配置阶段、任务详情「重新配置」）、pulse.* API 全表（http/store/secret/fs/exec/json/regex/encode/crypto/random/time/emit/input/setup/run/phase/log）、`pulse.input` 表单内嵌按钮（submit_label / 字段 button.on_click 发验证码、冷却与错误文案）、超时与日志排查、红线与坑，并附 5 个可直接抄的模板（扫码登录存凭据、手机号验证码登录（配置阶段一次收手机号+验证码，验证码字段带获取验证码按钮）、定时拉接口落盘、带参数任务、业务重试+脱敏结构化日志）。触发词：给 pulse 面板写脚本、写 pulse 任务、pulse 定时脚本、扫码登录脚本、手机号验证码登录、pulse.input、pulse.input 按钮、获取验证码按钮、pulse.setup、pulse.run、@setup、重新配置、pulse.lua、pulse.http、pulse.secret、pulse.emit、pulse 的 cron、参数声明、task.json、pulse 脚本报错 / 超时 / 不跑。
---

# Pulse Lua 任务脚本

只在写/改 Pulse 的 Lua 任务时用。

## 1. 三步交付

| 步骤 | 做什么 | 怎么算成了 |
|---|---|---|
| 1 建目录 | 脚本放 `<数据目录>/scripts/<script-id>/app.lua`（入口，名字固定），声明放 `<数据目录>/tasks/<id>/task.json`，`task.json` 的 `script` 指向那个脚本；通常直接用面板「新建任务」生成两份，右键「克隆任务」可复用同一份脚本 | 数据目录 = 环境变量 `PULSE_HOME`，未设置时 `os.UserConfigDir()/pulse`（Windows 为 `%AppData%\pulse`） |
| 2 等注册 | 面板每秒轮询任务目录，新增/改动后约 1–2 秒重新解析 | `task.json` 非法、`script` 指向的脚本不存在、任务目录里多出 `.lua` → 任务进列表但标「不可用」，原因写在不可用提示里 |
| 3 看运行 | 面板里手动「运行」一次，或等 cron 触发；日志在 `<数据目录>/logs/<task-id>/<run-id>.log` | 运行记录 `status` 为 `ok` / `failed` / `timeout` / `canceled` |

**注意**：新任务解析成功后默认启用，装进去就会按 `task.json` 的 `cron` 自动开跑。想先试跑，先写一个很久才触发的表达式（例如 `0 0 4 1 1 *`），或者落地后在面板里先停用。

**要用户亲自配一次的（手机验证码、扫码登录）**：在 `app.lua` 头部加一行 `-- @setup`，把代码分成 `pulse.setup(function() ... end)`（配置阶段）与 `pulse.run(function() ... end)`（运行阶段），见 §4.1。新建任务或克隆任务保存后面板自动启动一次配置阶段（不阻塞保存；需要输入时等待输入弹窗自动弹出），之后在任务详情页点「重新配置」可再来一次。定时/手动运行只跑运行阶段，**不会自动弹登录**：缺凭据就直接 `error()` 提示到任务详情点「重新配置」。配置阶段那次运行也进运行历史（带 `phase="setup"` 字段），执行历史里显示「配置」标识。

## 2. 我要做什么 → 看哪一节 → 抄哪个模板

| 我要… | 看 | 抄 |
|---|---|---|
| 写第一个能跑的脚本 | §3 任务声明、§4 骨架 | 骨架 |
| 每天/每 N 分钟定时跑 | §5.1 cron 速查 | — |
| 调 HTTP 接口（带 header、token、超时、重试） | §6 + [references/pulse-api.md](references/pulse-api.md) 的 HTTP 节 | 模板 B |
| 扫码登录、之后定时复用登录态 | API 的 emit + secret 节 | 模板 A |
| 手机号/验证码登录（配置阶段登一次，运行只用凭据） | §4.1 两阶段 + API 的 input/setup 节 + [references/pulse-api.md](references/pulse-api.md) 第 13、15 节 | 模板 E |
| 脚本要先让用户配一次（发码/扫码/填一次存 `pulse.secret`） | §4.1 两阶段 + §7 红线 | 模板 E |
| 在面板里配参数（文本/数字/开关/下拉） | §5.2 + [references/schedule-and-params.md](references/schedule-and-params.md) | 模板 C |
| 失败要重试、日志里不能出现令牌 | §7 红线 | 模板 D |
| 脚本不跑 / 跑失败 / 超时 / 点了运行没反应 | §8 排查 | — |
| 想确认某个函数到底存不存在 | [references/pulse-api.md](references/pulse-api.md)（表里没有的函数就是没注册） | — |

## 3. 任务声明：`task.json` 是真源

```
<数据目录>/
  scripts/t-1a2b3c/
    app.lua      执行逻辑（同一脚本可被多个任务共用）
  tasks/t-1a2b3c/
    task.json    元数据（真源），script 指向脚本库
```

```json
{
  "id": "t-1a2b3c",
  "script": "t-1a2b3c",
  "name": "每日签到",
  "desc": "请求示例站点领取奖励",
  "cron": "0 8 * * *",
  "timeout_sec": 120,
  "enabled": true,
  "params": [
    { "key": "token", "label": "令牌", "type": "text", "required": true, "secret": true }
  ],
  "values": { "token": "" }
}
```

- `id`：`t-` + 6 位十六进制，首次由面板生成后不要改；**目录名必须与它一致**，日志、`pulse.store`、`pulse.secret` 也都按它定位。
- `script`：脚本库里的脚本 id（格式同 `id`）。面板新建任务时自动写上；同一值表示这些任务是同一份脚本的克隆体，只能同时维护一份 `app.lua`。缺省表示旧布局，扫描时会自动把 `app.lua` 迁进脚本库再补上。
- `name` 1–64 字符、不含控制字符；`cron` 必填，且必须是之后真的会触发的表达式（`2 月 30 日` 这类会被拒）。
- `timeout_sec` 非负；**0 或缺省 = 5 分钟默认上限**（不是不限）。
- `enabled` 不写视为启用；`values` 是面板里填的参数值，缺省用 `params[].default`。
- `notify_summary` 是面板「推送运行摘要」开关写入的字段，默认关闭、缺失视为关闭；克隆任务不继承源任务的值；只控制面板把正式运行（成功/失败/超时/取消，不含配置阶段）汇总进 QQ 通知，不暴露给 Lua 脚本，脚本里读不到也改不了。
- 界面上的编辑口径：任务详情页的任务名、调度、启动参数、「启用调度」与「推送运行摘要」开关一起随「保存配置」生效（「放弃更改」还原）；任务列表页的启停开关是即时切换。
- `params` 类型只允许 `text`（缺省）、`number`、`bool`、`select`；`select` 必须给 `options`，`default` 要在 `options` 里。
- 改调度、参数声明、超时、启停、任务显示名 → 改 `task.json`；改执行逻辑 → 改 `scripts/<script-id>/app.lua`。
- `-- @setup` 是例外：它是脚本级声明，写在 `app.lua` 头部注释块里、**不进 `task.json`**；同一脚本的克隆体都带配置阶段，但凭据按任务 id 隔离。
- 任务目录里只能有 `task.json`，脚本一律放脚本库；目录里多出任何 `.lua` 都会判不可用。
- `pulse.fs` 的相对路径与 `pulse.exec.run` 的工作目录基准是**任务目录**，不是脚本库：同一脚本的多个克隆体各写各的目录。
- 删除某个任务只删它自己的目录、日志、`pulse.store` 与 `pulse.secret`；脚本库里已无任何任务引用的脚本才会被删掉。
- 目录名与 `task.json` 的 `id` 不一致会被判不可用，改目录名为 id 即可恢复。

校验失败的呈现是「不可用」原因原文，例如：

- `<目录>/task.json 非法: name 长度 0，要求 1–64 字符` / `cron "0 0 31 2 *" 永远不会触发，请检查日期、月份与星期的组合` / `参数 "token": select 类型必须给出 options`
- `脚本 <scripts/t-1a2b3c/app.lua> 不存在…`（`script` 指向的脚本被移走）
- `任务没有入口脚本：task.json 里缺少 script 字段，任务目录里也没有 app.lua`（旧布局且脚本丢了）
- `任务目录里只放 task.json，脚本统一放在脚本库；请移走多出的文件：helper.lua`
- `目录名 quark 与 task.json 里的 id t-1a2b3c 不一致，请把目录改名为 t-1a2b3c`（目录名就是任务 id）

任务不会被丢弃，只被标记不可用且停用。

## 4. 最小骨架

`task.json`（面板新建任务时生成的就是这个结构）：

```json
{
  "id": "t-1a2b3c",
  "script": "t-1a2b3c",
  "name": "示例 · 最小骨架",
  "enabled": true,
  "desc": "打印参数、发一个请求、写一行 KV",
  "cron": "0 8 * * *",
  "timeout_sec": 60,
  "params": [{ "key": "greeting", "label": "问候语", "type": "text", "default": "hello" }]
}
```

`app.lua`：

```lua
pulse.info("run_id =", pulse.run_id, "greeting =", pulse.args.greeting)

local resp = pulse.http.get("https://httpbin.org/get", { timeout = 10, retry = 1 })
pulse.info("status =", resp.status, "bytes =", #resp.body)

pulse.store.set("last_run_ms", tostring(pulse.now_ms()))
```

第一次运行建议在面板里点「运行」，不要等 cron；日志路径与状态见 §8。

### 4.1 带 `-- @setup` 的两阶段骨架

需要在定时运行之前先让用户配一次（登录、发码、扫码）的脚本，在 `app.lua` 头部加一行 `-- @setup`，用 `pulse.setup(fn)` 包配置阶段、`pulse.run(fn)` 包运行阶段：

```lua
-- @name 示例 · 配置阶段登录，运行阶段用凭据
-- @cron 0 0 8 * * *
-- @timeout 600
-- @setup

-- 顶层只放定义与注册：顶层在配置阶段与运行阶段都会执行一遍
local function call_api(token)
	return pulse.http.get("https://example.com/api/me", {   -- 换成你的接口
		headers = { ["Authorization"] = "Bearer " .. token },
		timeout = 10,
	})
end

pulse.setup(function()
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
	pulse.info("status =", call_api(token).status)
end)
```

规则（完整口径见 `docs/lua-api.md` 第 2.1 节）：

- 带 `-- @setup` 的脚本：配置阶段只执行 `pulse.setup` 回调，运行阶段只执行 `pulse.run` 回调；缺哪个注册该阶段就报错（记 `failed`；缺注册的检查在顶层之后，顶层也已经跑过了）。
- 不带 `-- @setup` 的脚本调 `pulse.setup` / `pulse.run` 报错：`pulse.setup 需要在脚本头部声明 -- @setup 并改用双钩子结构...`；对这种脚本调 `SetupTask`（「重新配置」）报 `脚本未声明 -- @setup，不能运行配置阶段...`。
- 不带 `-- @setup` 的老脚本照旧（运行阶段整个 `app.lua` 从头跑到尾）；这种脚本里调 `pulse.setup` / `pulse.run` 会报错提示补 `-- @setup`。
- 两个阶段都能用 `pulse.input` / `pulse.secret` / `pulse.http` 等 API，`pulse.phase()` 返回 `"setup"` 或 `"run"`。
- 配置阶段超时沿用 `task.json` 的 `timeout_sec`，同样占该任务的运行串行位（该任务上一次没跑完时再点「重新配置」/「运行」会被拒），也同样落运行历史/日志（带 `phase="setup"`）；配置阶段由自动配置或手动入口启动，**不占**调度器的全局并发名额（那 8 个名额只给 cron 触发的运行，见 §5.1）。
- 配置阶段的凭据口径（只针对重新配置流程）：总是执行登录，但旧**登录**凭据（如 `pkey` / `heybox_id` / `nickname`）只在新登录成功并校验通过后才覆盖；点「重新配置」后取消、终止、超时或失败都不删除也不覆盖旧登录凭据。缺失的设备/辅助字段（如 `device_id` / `x_xhh_tokenid`）仍可能在登录前初始化（已有值不写）。运行阶段接口返回凭据失效（如 `relogin` / `lack_token`）时，脚本仍可能清空失效凭据并报错提示重新配置。

## 5. 调度与参数

### 5.1 cron 速查

| 写法 | 含义 |
|---|---|
| `*` | 该字段全取 |
| `?` | 等同 `*` |
| `a` | 固定值，如 `30` |
| `a-b` | 区间，如 `1-5` |
| `*/n` | 从下界起按步长 n |
| `a-b/n` | 区间内按步长 n |
| `a/n` | **从 a 起按步长 n 一直到字段上界**（不是"第 n 个 a"） |
| `a,b,c` | 列表 |

- 字段范围：秒 0–59、分 0–59、时 0–23、日 1–31、月 1–12、周 0–7（`0` 与 `7` 都是周日）；5 段表达式等于秒位补 `0`，即「每分钟第 0 秒」。
- 日字段和周字段**同时**受限时按 Vixie 语义取「任一匹配」。
- 按**本机时区**解释，不要按 UTC 算。
- 没有 `@interval` / `@every` / `@daily` 这类简写：间隔一律用 `*/n`。
- 永不匹配的表达式（如 2 月 30 日）在保存改写时被拦：`任务 X 的 cron "..." 永远不会触发，请检查日期、月份与星期的组合`。扫描注册时不一定拦，但调度会跳过并告警。

| 想要 | 写 |
|---|---|
| 每天 08:00 | `0 8 * * *` |
| 每天 08:00:00（6 段） | `0 0 8 * * *` |
| 每 10 分钟 | `*/10 * * * *` |
| 每 30 秒（6 段） | `*/30 * * * * *` |
| 工作日 09:30 | `30 9 * * 1-5` |
| 每月 1 日 00:00 | `0 0 1 * *` |
| 几乎不触发（用于先试跑） | `0 0 4 1 1 *` |

触发时的并发规则：**cron 触发**全局最多 8 个运行同时执行（手动「运行」、自动配置与「重新配置」不占这 8 个名额、也不受它限制），超出名额的到点触发延后补跑、不丢弃；**同一任务正在跑时，第二次触发直接跳过**（手动/重新配置则被拒：`任务 X 上一次运行还没结束，等它结束后再运行`），等待输入/扫码也算正在跑。没有运行级重试：失败就是这一条失败记录，下一次等下一个 cron。

### 5.2 参数怎么进脚本

- 面板里填的值 → `pulse.args`，**所有值都是字符串**（缺省是空串）：数字用 `tonumber(pulse.args.pages) or 1`，布尔用 `pulse.args.dry_run == "true"`。
- 校验发生在触发那一刻，不合法就跳过本次触发并记日志：`参数 "pages"（页数）要求数字，实际为 "abc"`、`要求布尔值`、`不在可选项 [fast slow] 中`、`参数 "target"（目标）必填`。
- 想在不改脚本的情况下换地址/开关：在 `task.json` 的 `params` 里声明，别写死在代码里。

细节（属性、边界、更多表达式）见 [references/schedule-and-params.md](references/schedule-and-params.md)。

## 6. API 速览

完整签名、参数、返回值、错误行为、最小调用行见 [references/pulse-api.md](references/pulse-api.md)。下表只用来定位模块。

| 模块 | 函数 | 一句话 |
|---|---|---|
| 上下文 | `pulse.run_id` / `pulse.target_ms` / `pulse.args` | 本次运行的 ID、目标时刻（UTC 毫秒）、参数表 |
| 生命周期 | `pulse.setup(fn)` / `pulse.run(fn)` / `pulse.phase()` | 只在 `-- @setup` 脚本里有效：注册配置阶段/运行阶段回调（`fn` 必须是函数、每阶段只能注册一次）；`pulse.phase()` 返回 `"setup"` / `"run"`；老脚本调 `setup`/`run` 报错提示补 `-- @setup` |
| 日志 | `pulse.log` `pulse.info`（out 流）、`pulse.warn` `pulse.error`（err 流） | 多参数用空格连接，进运行日志 |
| 事件 | `pulse.emit(kind, payload)` + 常量 `pulse.event.qr` / `pulse.qr_status.*` | 目前只有扫码事件；发射后脚本继续跑，不阻塞 |
| 输入表单 | `pulse.input(spec)` | 阻塞等用户提交表单，返回字段键值表；无输入级超时；输入值不写日志、不走 `ctl` 事件流；`submit_label` 改提交按钮文案；字段 `button = { label, cooldown_sec?, on_click = fn }` 点击时不关弹窗执行回调（发码用），成功返回提示并冷却，失败 `error()` 只显示在表单内、不冷却；spec / 字段 / `button` 只认表里列出的属性名，拼错（如 `max_len`）直接 `error()` 并列出允许的字段 |
| 时钟 | `pulse.now_ms()` `pulse.sleep(ms)` `pulse.wait_until(ms)` | 已应用 NTP 偏移 |
| HTTP | `pulse.http.get/post/put/delete(url[,opts])`、`request(t)`、`batch(list)` | 每任务独立 cookie jar（内存） |
| JSON | `pulse.json.encode(v[,pretty])` / `decode(s)` | 1..n 连续整数键当数组 |
| 正则/编码 | `pulse.regex.find/match/replace`；`pulse.encode.base64_enc/base64_dec/hex_enc/hex_dec/url_encode/url_decode/iconv/gzip` | RE2（无反向引用/lookaround）；`iconv` 支持 utf-8/gbk/gb18030/big5；`gzip` 返回原始 gzip 二进制串（非 base64） |
| 摘要加密/随机 | `pulse.crypto.md5/sha1/sha256/sha512/hmac_sha256/hmac_sha512/crc32`、`aes_encrypt/aes_decrypt`、`rsa_encrypt`；`pulse.random.bytes(n)` / `int(n)` | AES-CBC + PKCS7，key/iv 都是 hex；`sha512` 输出 64 字节 hex；`crc32` 返回无符号整数；`rsa_encrypt(pubkey_b64, plain)` 吃 X.509 SPKI 公钥 base64，PKCS#1 v1.5，返回标准 base64 |
| SHA-512 变体 | `sha512(s[,opts])` / `hmac_sha512(s,key[,opts])` 的 `opts` | 可覆盖 `sigma0`/`sigma1`/`big_sigma0`/`big_sigma1`/`ch`（`std`/`alt`）/`iv`/`k`（按轮次稀疏覆盖）、`hmac_sha512` 额外支持 `ipad`/`opad`；不传就是标准 SHA-512（HMAC block size 128）；这些参数是给特定协议复刻用的，只有对方实现真的改了才传 |
| 时间 | `pulse.time.format(ms, layout)` / `parse(s, layout)` | **Go 布局串**，不是 strftime |
| 持久 KV | `pulse.store.get/set/del` | 明文，落 `<数据目录>/lua-store/<task-id>.json` |
| 加密凭据 | `pulse.secret.get/set/del` | 加密落盘、按任务隔离，面板重启后仍在 |
| 文件 | `pulse.fs.read/write/exists/remove` | 相对路径以任务目录为基准，**无白名单** |
| 命令 | `pulse.exec.run(cmd[, args[, timeout_sec]])` | 不走 shell，工作目录是任务目录 |

标准库白名单：`string`/`table`/`math`/`coroutine` 全保留；`os` 只剩 `time`/`date`/`difftime`/`clock`；base 里 `dofile`/`loadfile`/`require`/`module` 被置空；`io`/`debug`/`channel`/`package` 不加载。`print` 还在，但输出不进运行日志——一律用 `pulse.info`。

## 7. 红线与坑

| 坑 | 事实 | 正确做法 |
|---|---|---|
| 拿 `pulse.store` 存令牌 | `lua-store/*.json` 是明文 JSON | 用 `pulse.secret`（加密落盘、按任务隔离） |
| 带 `-- @setup` 的脚本把业务代码留在顶层 | 顶层在配置阶段与运行阶段都会执行一遍（每次触发都跑） | 顶层只放 `local` 函数、常量与 `pulse.setup`/`pulse.run` 注册；业务全写进回调 |
| 带 `-- @setup` 却漏注册 `pulse.setup` 或 `pulse.run` | 对应阶段直接报错、记 `failed`；老的没 `-- @setup` 的脚本里调 `pulse.setup`/`pulse.run` 也报错 | 两个回调都注册；要两阶段就先在 `app.lua` 头部加 `-- @setup` |
| 在运行阶段用 `pulse.input` 等用户登录 | 定时触发与手动运行只跑运行阶段，不会自动弹登录；等待占串行位直到 `timeout_sec` 超时 | 登录写进 `pulse.setup` 回调；运行阶段缺凭据/失效直接 `error("…请到任务详情点「重新配置」…")` |
| 配置阶段里「已有凭据就 return」 | 「重新配置」按钮跑的就是配置阶段，直接 return 等于点了没反应 | 配置阶段的语义是重新建立凭据：总是执行登录，但旧**登录**凭据（如 `pkey` / `heybox_id` / `nickname`）只在新登录成功并校验通过后才覆盖，取消/终止/超时/失败都不删除也不覆盖旧登录凭据；缺失的设备/辅助字段仍可能在登录前初始化（已有值不写） |
| 指望克隆任务共享登录态 / 以为扫描目录或重启面板会触发配置 | `pulse.secret` 按任务 id 隔离；克隆体共用带 `-- @setup` 的脚本，保存后各自触发一次配置阶段；应用启动与扫描不触发 | 每个克隆体各自配一次；之后缺凭据点任务详情「重新配置」 |
| 登录拿到 token 后只放全局变量/`pulse.store` | 全局变量下次不保证；`lua-store/*.json` 明文 | 用 `pulse.secret.set("token", token)` 保存；运行阶段先 `pulse.secret.get("token")`，缺失或失效直接 `error()` 提示「重新配置」 |
| 把 `pulse.input` 拿到的验证码/密码/令牌打进日志 | 输入值本身不写运行日志，但脚本自己 `pulse.info` / `pulse.warn` 它就会落盘 | 只用于当次请求和 `pulse.secret.set`，别拼进日志；要排查只记格式错误或登录失败 |
| 定时触发后等用户输入，或把登录放运行阶段 | 运行阶段不会自动弹登录；`pulse.input` 无输入级超时，等待期间占该任务的运行串行位（同任务的定时触发被跳过、手动/重新配置被拒；cron 触发的那次运行还占着一个调度并发名额，手动与配置运行不占），会等到 `timeout_sec` 到点并记 `timeout` | 登录写进 `pulse.setup` 回调（§4.1）；配置阶段确实要等输入时把 `task.json` 的 `timeout_sec`（头部 `@timeout` 只在导入时用）调大，别依赖默认 5 分钟 |
| 在 `button.on_click` 里再调 `pulse.input` | 等待中的表单不允许嵌套，调了直接报 `上一次表单输入还没有提交`，但只算这次按钮回调失败（等待继续、不冷却） | 回调只做发码/格式校验这类不弹窗的事；要再问用户就在回调里 `error()` 提示，或等这次表单提交后再调 `pulse.input` |
| 字段按钮不写 `cooldown_sec`，或发码失败也指望冷却 | `cooldown_sec` 缺省 `0` = 不冷却；`on_click` 里 `error()`、运行时错误、返回非 `nil`/字符串都算失败，按钮立即恢复可点且不冷却 | 要限频就写 `cooldown_sec`（0–3600 的整数，成功后生效）；失败用 `error("…")` 把原因显示在表单内（不要只 `pulse.warn` 了事） |
| 在 `on_click` 的错误文案里拼手机号/验证码 | 错误文案会显示在表单内，`on_click` 里 `pulse.info`/`pulse.warn` 也会进运行日志 | 回调只校验格式与发码，文案只写原因（`请输入正确的手机号`），别把手机号、验证码拼进去 |
| 把 `pulse.input` 的属性名拼错（`max_len` / `submit_lable` / `cooldown`） | spec、字段表与 `button` 表都严格校验属性名：未约定的属性名直接 `error()` 并列出该层允许的字段，不会静默退回默认值 | 照抄名字：spec 只有 `title`/`hint`/`submit_label`/`fields`，字段只有 `key`/`label`/`type`/`placeholder`/`max_length`/`required`/`button`，`button` 只有 `label`/`on_click`/`cooldown_sec` |
| 把 `pulse.input` 和 `pulse.emit` 当同一种等待 | `pulse.emit` 只推事件、脚本继续跑；`pulse.input` 阻塞，直到提交、终止运行或任务超时 | 要用户回传值用 `pulse.input`；纯展示/扫码轮询用 `pulse.emit` |
| 以为 `params[].secret=true` 就加密 | 只遮显，值明文进任务配置 | 令牌/密码走 `pulse.secret`，参数只放非敏感项 |
| 依赖 cookie 跨重启 | cookie jar 只在内存里，同一任务跨运行保留，面板重启即失效 | 登录态存 `pulse.secret`，下次优先用它 |
| 想让同一任务并发跑 | 同任务串行；进行中的第二次触发被跳过；手动重复会被拒：`任务 X 上一次运行还没结束，等它结束后再运行` | 错开 cron，或把慢任务拆成多个任务 |
| 等失败自动重试 | 运行级没有重试，一次失败只留一条记录 | HTTP 用 `retry` 选项；业务重试用循环（模板 D） |
| `timeout_sec` 写 0 当"不限" | 0 与不写都落回 5 分钟默认上限 | 长时间任务显式写秒数，别指望无限 |
| 想在脚本里列目录、批量清理 | `pulse.fs` 只有 read/write/exists/remove，没有列目录 | 用 `pulse.store` 记已写路径，按记录的路径删 |
| `print(...)` 当日志 | 不落运行日志 | `pulse.info` / `pulse.warn` |
| 用 strftime 格式化时间 | `pulse.time.*` 吃 Go 布局串 | `"2006-01-02 15:04:05"` |
| 拿 `pulse.args.x` 当数字/布尔 | 参数值一律字符串 | `tonumber(...)` / `== "true"` |
| 用 Lua 手写 RSA 公钥加密 / SHA-512 变体 | 标准库里没有大整数与加密库，脚本里凑模幂或手推几十轮 64 位压缩既慢又易错 | 用 `pulse.crypto.rsa_encrypt(pubkey_b64, plain)` 与 `pulse.crypto.hmac_sha512(msg, key, opts)` |
| 传错 SHA-512 变体 `opts` | 项数与类型对但某个 `n` 抄错、`rot`/`shr` 或 `ch` 写反、`k` 少填一轮、`ipad`/`opad` 抄错时不报错，算出来是另一套摘要，签名只会被服务端拒 | 只写对方实现确实改过的字段（其余留默认），并先用一组已知输入/期望输出把摘要对一遍 |
| 用全局变量跨运行传状态 | 每次触发整体重跑，全局变量会被继承且不可靠 | 跨运行状态放 `pulse.store`，敏感项放 `pulse.secret` |
| 从日志回读二维码 | ctl 事件行落盘时 `value` 被换成 `<已隐藏 N 字节>` | 二维码原文只在运行内存里用 |
| 想"仅手动运行"、想靠注释里的声明控制调度 | `cron` 必填且没有仅手动模式；调度只认 `task.json` | 给一个会触发的 cron 并在面板停用 |
| 以为 `pulse.fs`/`pulse.exec` 被沙箱限制 | 无白名单、可读写任意路径、可执行任意命令 | 只跑你信得过的脚本，路径自己收敛在任务目录 |

## 8. 排查

运行状态口径：

| status | Code | Error 文案 | 含义 |
|---|---|---|---|
| `ok` | 0 | 空 | 正常跑完（含 `return`） |
| `failed` | -1 | Lua 报错原文（带脚本行号）或 `脚本运行期 panic: ...` | `error()`、类型错、nil 调用等 |
| `timeout` | -1 | `超过 N 秒被终止` | 超过 `timeout_sec`，或未声明时超过 5 分钟 |
| `canceled` | -1 | `运行被取消` | 面板点了停止 |

扫码等待不是独立状态：`status` 仍是 `ok`/`failed`/`timeout`（脚本还在跑，最终结果按脚本定），面板另外按二维码状态把这次运行显示成「等待扫码」/「等待确认」。`expires_in` 只驱动界面倒计时，到点不会替你结束运行——等不到就自己 `pulse.sleep` 到时限后报错或 `close`。

配置阶段（`-- @setup` 脚本的配置阶段运行）也落一条普通运行记录：同样有 run-id、日志文件与 `status`/`code`/`Error`，只是运行记录多带 `phase="setup"` 字段（普通运行没有这个字段），执行历史里显示「配置」标识。

日志与运行记录：

| 东西 | 位置/格式 |
|---|---|
| 运行日志 | `<数据目录>/logs/<task-id>/<run-id>.log`，目录由面板自动建 |
| 每行格式 | `<UTC 时间戳 2006-01-02T15:04:05.000Z> <stream> <内容>`，`stream` ∈ `out` / `err` / `ctl` |
| `ctl` 行 | `pulse.emit` 的事件，一行 JSON；落盘时 `value` 换成 `<已隐藏 N 字节>`，其余字段原样 |
| run-id | `r-<UTC 年月日>-<UTC 时分秒>-<4 位以上十六进制序号>`，与 `pulse.run_id`、日志文件名一致 |
| 单行上限 | 1 MiB，超出截断并追加 `…（超长部分已截断）` |
| 运行历史与保留期 | 面板保留 7 天运行历史，过期日志在运行收尾时自动清理 |

常见现象对照：

| 现象 | 查什么 |
|---|---|
| 任务列表里没有这个任务 | 是否在 `<数据目录>/tasks/<id>/task.json`，`id` 与 `script` 字段是否都写了，脚本是否在 `<数据目录>/scripts/<script>/app.lua`，目录名是否就是这个任务的 `id` |
| 任务在，但标「不可用」 | 读不可用原因：`script` 指向的脚本不存在、`task.json` 字段非法、任务目录里多出 `.lua`、`cron` 永不触发、`id` 与他人重复 |
| 到点了没跑 | 任务被停用；不可用原因非空；cron 按本机时区算出来不对；面板调度已暂停（暂停期间错过的不补跑）；该任务上一次还没跑完 |
| 点「运行」立刻报错 | `任务 X 上一次运行还没结束，等它结束后再运行`；`参数 X（Y）必填`；`任务 X 已删除、停用或不可用，不能开始运行` |
| 表单里参数填了却被忽略 | 脚本读的是 `pulse.args.<key>`，key 与 `task.json` 里 `params[].key` 必须一致 |
| 新建/克隆任务后没弹出登录表单 | 脚本头部有没有 `-- @setup`（没有就不触发）；有没有注册 `pulse.setup`；该任务上一次是不是还在跑（配置阶段走同一个串行锁） |
| 点「重新配置」没反应或报错 | 脚本没有 `-- @setup`；配置阶段回调里因已有凭据提前 return 了；或该任务上一次运行还没结束 |
| 定时任务报「请到任务详情点「重新配置」」 | 设计如此：运行阶段不会自动弹登录；到任务详情页点「重新配置」跑一次配置阶段 |
| 配置阶段跑了业务请求、或报运行阶段才有的错 | 业务代码留在 `app.lua` 顶层了（顶层两个阶段都会执行）；移进 `pulse.run` 回调 |
| 请求偶发超时 | 单请求默认 30 秒（`timeout` 选项），任务级上限是 `task.json` 的 `timeout_sec`；两个一起收紧 |

## 9. 模板（直接抄，把标注的地址/字段换掉）

每个模板给两段：`app.lua` 放脚本库 `scripts/<script-id>/`，`task.json` 放任务目录 `tasks/<id>/`，两者 `id`/`script` 对应；目录名用 `task.json` 里的 `id`。`id` 没写就由面板生成（`t-` + 6 位十六进制）并把目录改名为它。

### 模板 A：扫码登录 + `pulse.secret` 存凭据 + 之后定时复用

```json
{
  "id": "t-1a2b3c",
  "script": "t-1a2b3c",
  "name": "示例 · 扫码登录后签到",
  "desc": "有凭据直接签到；没有就让界面出二维码，扫码确认后继续并保存凭据",
  "cron": "0 0 8 * * *",
  "timeout_sec": 600,
  "params": [{ "key": "api_base", "label": "接口根地址", "type": "text", "default": "https://example.com" }]
}
```

```lua

local base = pulse.args.api_base  -- 换成你的接口根地址

-- 换成你的业务请求：这里是「用 token 签到」
local function checkin(token)
	return pulse.http.post(base .. "/api/checkin", {
		headers = { ["Authorization"] = "Bearer " .. token },
		body = "{}", timeout = 15, retry = 1,
	})
end

-- 1) 先复用已保存的凭据（密文落盘，重启后仍在）
local token = pulse.secret.get("token")
if token then
	local resp = checkin(token)
	if resp.status == 200 then
		pulse.info("用已保存的凭据签到成功，status =", resp.status)
		return
	end
	pulse.warn("凭据已失效，status =", resp.status, "改走扫码")
	pulse.secret.del("token")
end

-- 2) 申请一次性登录会话，把二维码内容交给界面
local created = pulse.json.decode(pulse.http.post(base .. "/api/qr", { body = "{}", timeout = 10 }).body)
pulse.emit(pulse.event.qr, {
	value = created.url,                -- 换成为你的二维码内容（≤2048 字节、UTF-8）
	title = "扫码登录",
	hint = "手机扫一扫，5 分钟内有效",
	expires_in = 300,
})

-- 3) 自己轮询登录结果；状态变了才再 emit（不带 value = 就地更新上一张码）
local deadline = pulse.now_ms() + 300 * 1000
while pulse.now_ms() < deadline do
	pulse.sleep(3000)
	local poll = pulse.json.decode(pulse.http.get(base .. "/api/qr/" .. created.id, { timeout = 10 }).body)
	if poll.state == "scanned" then
		pulse.emit(pulse.event.qr, { status = pulse.qr_status.scanned })
	elseif poll.state == "confirmed" then
		pulse.emit(pulse.event.qr, { status = pulse.qr_status.confirmed })
		pulse.secret.set("token", poll.token)   -- 加密保存，下次运行直接复用
		pulse.info("登录完成，签到 status =", checkin(poll.token).status)
		return
	elseif poll.state == "expired" then
		pulse.emit(pulse.event.qr, { close = true })
		error("二维码已过期，重新运行换一张")
	end
end

pulse.emit(pulse.event.qr, { status = pulse.qr_status.expired })
error("等待扫码超时")
```

这条是不带 `-- @setup` 的写法，整段在运行阶段执行，缺凭据时每轮运行都会出码等扫码；想做成只配一次，把申请二维码与轮询写进 `pulse.setup` 回调、运行阶段只读 `pulse.secret`（见 §4.1）。

### 模板 B：定时调接口，结果落文件 + 记进 `pulse.store`

```json
{
  "id": "t-1a2b3c",
  "script": "t-1a2b3c",
  "name": "示例 · 定时拉接口存档",
  "desc": "拉一个接口，把原始 JSON 快照写到任务目录下的 out/，并在 KV 里记最近一次结果",
  "cron": "*/10 * * * *",
  "timeout_sec": 120,
  "params": [
    { "key": "base_url", "label": "接口地址", "type": "text", "default": "https://httpbin.org" },
    { "key": "out_dir", "label": "输出目录（相对任务目录）", "type": "text", "default": "out" },
    { "key": "retry", "label": "重试次数", "type": "number", "default": "2" }
  ]
}
```

```lua

local dir = pulse.args.out_dir
local retry = tonumber(pulse.args.retry) or 0

local resp = pulse.http.get(pulse.args.base_url .. "/json", {   -- 换成你的接口
	headers = { ["Accept"] = "application/json" },
	timeout = 10,
	retry = retry,
})

if resp.status ~= 200 then
	pulse.error("接口返回", resp.status, string.sub(resp.body, 1, 200))
	error("HTTP " .. resp.status)
end

local data = pulse.json.decode(resp.body)
local stamp = pulse.time.format(pulse.now_ms(), "20060102-150405")
local path = dir .. "/snapshot-" .. stamp .. ".json"   -- 相对路径以任务目录为基准
pulse.fs.write(path, pulse.json.encode(data, true))

pulse.store.set("last_ok_ms", tostring(pulse.now_ms()))
pulse.store.set("last_file", path)
pulse.info("已写入", path, "上次成功 =", pulse.time.format(tonumber(pulse.store.get("last_ok_ms")), "2006-01-02 15:04:05"))
```

### 模板 C：带参数的定时任务（面板配参 → `pulse.args`）

```json
{
  "id": "t-1a2b3c",
  "script": "t-1a2b3c",
  "name": "示例 · 带参数的定时任务",
  "desc": "参数从面板填，脚本里一律按字符串取；数字/布尔自己转",
  "cron": "30 9 * * 1-5",
  "timeout_sec": 60,
  "params": [
    { "key": "target", "label": "目标地址", "type": "text", "required": true },
    { "key": "mode", "label": "抓取模式", "type": "select", "default": "fast", "options": ["fast", "full"] },
    { "key": "pages", "label": "页数", "type": "number", "default": "3" },
    { "key": "dry_run", "label": "只演练不落盘", "type": "bool", "default": "false" }
  ]
}
```

```lua

local a = pulse.args
pulse.info("参数 target =", a.target, "mode =", a.mode, "pages =", a.pages, "dry_run =", a.dry_run)

local pages = tonumber(a.pages) or 1        -- number 参数仍是字符串
local dry = a.dry_run == "true"             -- bool 参数仍是字符串
local mode = a.mode                         -- select 只会是 options 里的某个值

for page = 1, pages do
	local resp = pulse.http.get(a.target .. "/list", {   -- 换成你的接口
		headers = { ["Accept"] = "application/json" },
		timeout = 10,
		-- 需要传参就拼 query：a.target .. "/list?page=" .. page .. "&mode=" .. mode
	})
	if resp.status ~= 200 then
		pulse.warn("第", page, "页返回", resp.status)
	else
		local body = resp.body
		if not dry then
			pulse.store.set("cursor_" .. mode .. "_" .. page, tostring(#body))
		end
		pulse.info("第", page, "页 ok，长度 =", #body, "dry =", tostring(dry))
	end
end
```

### 模板 D：业务重试 + 关键字段脱敏 + 结构化日志

```json
{
  "id": "t-1a2b3c",
  "script": "t-1a2b3c",
  "name": "示例 · 业务重试与脱敏日志",
  "desc": "传输错误与业务失败都重试；日志一行一个 JSON；令牌只留前 4 位",
  "cron": "0 */15 * * * *",
  "timeout_sec": 180,
  "params": [
    { "key": "api_base", "label": "接口根地址", "type": "text", "default": "https://example.com" },
    { "key": "max_try", "label": "最大尝试次数", "type": "number", "default": "3" }
  ]
}
```

```lua

local base = pulse.args.api_base             -- 换成你的接口根地址
local maxTry = tonumber(pulse.args.max_try) or 3

-- 关键字段脱敏：只保留前 4 位与长度
local function mask(v)
	if not v or #v <= 4 then
		return "***"
	end
	return string.sub(v, 1, 4) .. "***(" .. #v .. "B)"
end

-- 一次尝试；传输错误用 pcall 兜住（pulse.http 失败会 error() 抛出）
local function attempt(n)
	local token = pulse.secret.get("token") or ""
	local resp
	local ok, err = pcall(function()
		resp = pulse.http.post(base .. "/api/task", {   -- 换成你的接口
			headers = { ["Authorization"] = "Bearer " .. token },
			body = pulse.json.encode({ attempt = n, run = pulse.run_id }),
			timeout = 20,
		})
	end)
	if not ok then
		pulse.warn(pulse.json.encode({ stage = "call", attempt = n, transport_error = tostring(err), token = mask(token) }))
		return false
	end
	pulse.info(pulse.json.encode({ stage = "call", attempt = n, status = resp.status, token = mask(token) }))
	return resp.status == 200
end

for i = 1, maxTry do
	if attempt(i) then
		pulse.store.set("last_ok_ms", tostring(pulse.now_ms()))
		pulse.info(pulse.json.encode({ stage = "done", attempt = i, run = pulse.run_id }))
		return
	end
	pulse.sleep(2000 * i)                       -- 线性退避，别把接口打崩
end

pulse.error(pulse.json.encode({ stage = "give_up", attempts = maxTry }))
error("重试 " .. maxTry .. " 次仍失败")
```

### 模板 E：手机号验证码登录（配置阶段一次收手机号+验证码，运行阶段只用凭据）

`-- @setup` 两段式（这一行写在 `app.lua` 头部注释块里）：配置阶段用**一次** `pulse.input` 同时收手机号与验证码，
验证码字段带「获取验证码」按钮（`button.on_click` 里调 `pulse.http` 发码，成功返回提示并按 `cooldown_sec` 冷却，失败 `error()`
把原因显示在表单内）；登录成功后把 token 存进 `pulse.secret`；运行阶段只读凭据，缺失或失效就报错提示到任务详情点「重新配置」。
配置阶段等输入沿用 `task.json` 的 `timeout_sec`，这里给 600 秒。

```json
{
  "id": "t-1a2b3c",
  "script": "t-1a2b3c",
  "name": "示例 · 手机号验证码登录",
  "desc": "配置阶段一次收手机号与验证码（获取验证码按钮发码）并保存凭据；运行阶段只用凭据",
  "cron": "0 0 8 * * *",
  "timeout_sec": 600,
  "params": [
    { "key": "api_base", "label": "接口根地址", "type": "text", "default": "https://example.com" }
  ]
}
```

```lua
-- @setup

local base = pulse.args.api_base    -- 换成你的接口根地址

-- 顶层只放定义：两个回调共用，顶层不发请求、不等输入
local function normalize_phone(raw)
	local digits = string.gsub(raw or "", "%D", "")
	if #digits ~= 11 then
		return nil
	end
	return digits
end

-- 发码放在按钮回调里：失败用 error()，文案会显示在表单内且按钮立即恢复可点
local function send_sms(phone)
	local sent = pulse.http.post(base .. "/sms/send", {   -- 换成你的接口
		body = pulse.json.encode({ phone = phone }),
		timeout = 10,
	})
	if sent.status ~= 200 then
		pulse.error("发送验证码失败，status =", sent.status)
		error("发送验证码失败")
	end
end

-- 配置阶段：新建/克隆任务保存后自动跑一次，之后点任务详情「重新配置」再跑
pulse.setup(function()
	if pulse.secret.get("token") then
		pulse.info("已有凭据，本次配置会重新登录，新登录成功后才覆盖旧登录凭据")
	end

	-- 一次收手机号 + 验证码：点「获取验证码」走 on_click 发码，不关闭弹窗、已填内容保留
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

	local login = pulse.http.post(base .. "/login/sms", {   -- 换成你的接口
		body = pulse.json.encode({ phone = phone, code = form.code }),
		timeout = 10,
	})
	if login.status ~= 200 then
		pulse.error("验证码登录失败，status =", login.status)
		error("验证码登录失败")
	end
	local token = pulse.json.decode(login.body).token
	if not token or token == "" then
		error("登录响应缺少 token")
	end
	pulse.secret.set("token", token)
	pulse.info("登录成功，凭据已加密保存")
end)

-- 运行阶段：定时与手动运行只走这里，不会弹登录
pulse.run(function()
	local token = pulse.secret.get("token")
	if not token then
		error("没有登录凭据，请到任务详情点「重新配置」完成登录")
	end

	local resp = pulse.http.get(base .. "/api/me", {   -- 换成你的接口
		headers = { ["Authorization"] = "Bearer " .. token },
		timeout = 10,
	})
	if resp.status == 401 or resp.status == 403 then
		error("登录凭据已失效，请到任务详情点「重新配置」重新登录")
	end
	if resp.status ~= 200 then
		pulse.error("业务请求失败，status =", resp.status)
		error("业务请求失败")
	end
	pulse.info("业务请求成功，status =", resp.status)
end)
```
