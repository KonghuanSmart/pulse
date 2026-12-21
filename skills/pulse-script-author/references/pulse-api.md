# `pulse.*` API 全表

表里没有的函数就是没注册，写了会 `attempt to call a nil value`。

约定：Lua 侧 `error()` = 本次运行 `status=failed`、`code=-1`，错误文本进运行记录的 `Error` 与日志。想自己处理就用 `pcall`。

## 0. 上下文与日志

| 签名 | 说明 | 最小调用 |
|---|---|---|
| `pulse.run_id` | 本次运行 ID 字符串，与日志文件名一致 | `pulse.info(pulse.run_id)` |
| `pulse.target_ms` | 本次触发对应的目标时刻（UTC 毫秒） | `local skew = pulse.wait_until(pulse.target_ms + 100)` |
| `pulse.args` | 参数表，键是 `task.json` 里 `params[].key`，值**一律字符串**（未填时为空串） | `local n = tonumber(pulse.args.pages) or 1` |
| `pulse.phase()` | 当前阶段：`"setup"`（配置阶段）/ `"run"`（运行阶段），见第 15 节 | `if pulse.phase() == "setup" then ... end` |
| `pulse.log(msg, ...)` / `pulse.info(msg, ...)` | 写一行正常流日志（`out`）；多参数用空格连接；不传参数写空行 | `pulse.info("status =", 200)` |
| `pulse.warn(msg, ...)` / `pulse.error(msg, ...)` | 写一行错误流日志（`err`），**不会**让运行失败 | `pulse.warn("第", page, "页失败")` |

`print` 仍在标准库里，但输出不进运行日志，一律用 `pulse.info`。

## 1. HTTP

| 签名 | 参数 | 返回 | 错误行为 |
|---|---|---|---|
| `pulse.http.get(url [, opts])` | `url` 字符串 | 响应表 | 失败 `error()` |
| `pulse.http.post/put/delete(url [, opts])` | 同上 | 响应表 | 同上 |
| `pulse.http.request(t)` | `t` 必须含 `url`，可含 `method`（缺省 GET） | 响应表 | 缺 `url` 或失败 `error()` |
| `pulse.http.batch(list)` | 请求表数组，**并发**执行 | 与入参等长数组 | 单条失败不抛错，该位置是 `{ error = "..." }` |

`opts` / `t` 字段：

| 字段 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `method` | string | `GET` | 只对 `request` / `batch` 有意义；空串报错 |
| `url` | string | 无 | 只对 `request` / `batch` 需显式写 |
| `headers` | table | 无 | 键必须是字符串，值按字符串处理 |
| `body` | string | 空 | 非空且没写 `Content-Type` 时自动补 `application/json` |
| `timeout` | number（秒） | `30` | 单次请求超时；`0` = 不设单请求超时，只受任务 `@timeout` 约束；负数报错 |
| `retry` | number（整数） | `0` | 总尝试次数 = `retry + 1`；网络错误与 5xx 才重试，第 n 次重试前等 `200ms * n`；负数报错 |

成功返回：`{ status = 200, body = "...", headers = { ["content-type"] = "application/json" } }`。响应头键名统一小写，同名多值用 `", "` 连接。

失败：`error("<METHOD> <URL> 失败（已尝试 N 次）: <原因>"`，脚本里可 `pcall` 兜住。

```lua
local resp = pulse.http.get("https://httpbin.org/json", { headers = { ["Accept"] = "application/json" }, timeout = 10, retry = 2 })
if resp.status ~= 200 then error("HTTP " .. resp.status) end
local data = pulse.json.decode(resp.body)
```

```lua
local results = pulse.http.batch({ { url = "https://httpbin.org/get" }, { url = "https://httpbin.org/delay/10", timeout = 5 } })
for i, item in ipairs(results) do
	if item.error then pulse.warn(i, "失败:", item.error) else pulse.info(i, item.status) end
end
```

cookie jar：每个任务一份，**只在内存**，跨请求与跨运行保留；改脚本不会清 cookie；面板重启后丢失。

## 2. JSON

| 签名 | 返回 | 错误行为 | 最小调用 |
|---|---|---|---|
| `pulse.json.encode(v [, pretty])` | JSON 字符串；`pretty` 为真时缩进两空格 | 编码失败 `error()` | `pulse.fs.write("out/a.json", pulse.json.encode(data, true))` |
| `pulse.json.decode(s)` | Lua 值 | 解析失败 `error("JSON 解析失败: ...")` | `local t = pulse.json.decode(resp.body)` |

表的映射：键为 1..n 连续整数的表 → 数组；其余表 → 对象；空表 → `{}`。数字按双精度。

## 3. 正则

底层 Go RE2：**没有反向引用，没有 lookahead / lookbehind**。

| 签名 | 返回 | 错误行为 | 最小调用 |
|---|---|---|---|
| `pulse.regex.find(s, pat)` | 所有非重叠匹配的整串数组（不含捕获组），无匹配返回空表 | `pat` 编译失败 `error("正则编译失败 \"...\": ...")` | `local nums = pulse.regex.find(body, "[0-9]+")` |
| `pulse.regex.match(s, pat)` | `{ 整体, 捕获1, ... }`，只取第一个匹配；无匹配返回 `nil` | 同上 | `local m = pulse.regex.match(html, "<title>(.*?)</title>")` |
| `pulse.regex.replace(s, pat, repl)` | 新字符串，全局替换；`repl` 用 `$1`、`$$` 表示字面 `$` | 同上 | `pulse.regex.replace(s, "([a-z])([0-9]+)", "$2$1")` |

注意 `pulse.regex.match` 用的是 Go 正则语法：`<title>(.*?)</title>` 里的 `.*?` 可用，但 Lua 模式的 `%d`、`%-` 不行，要用 `[0-9]`。

## 4. 编码

| 签名 | 返回 | 错误行为 | 最小调用 |
|---|---|---|---|
| `pulse.encode.base64_enc(s)` / `base64_dec(s)` | 字符串 | 解码失败 `error("base64 解码失败: ...")` | `pulse.encode.base64_enc("hi")` |
| `pulse.encode.hex_enc(s)` / `hex_dec(s)` | 字符串 | 解码失败 `error("hex 解码失败: ...")` | `pulse.encode.hex_enc("hi")` |
| `pulse.encode.url_encode(s)` / `url_decode(s)` | 字符串（query 转义） | 解码失败 `error("url 解码失败: ...")` | `pulse.encode.url_encode("a b&c")` |
| `pulse.encode.iconv(s, from, to)` | 字符串 | 编码名不认识 / 目标编码表示不了该字符时 `error()` | `pulse.encode.iconv(gbk, "gbk", "utf-8")` |
| `pulse.encode.gzip(s)` | 字符串（**原始 gzip 二进制**，`1f 8b` 开头） | — | `pulse.fs.write("out/a.json.gz", pulse.encode.gzip(body))` |

`iconv` 支持的名字（大小写不敏感）：`utf-8`、`gbk`、`gb18030`、`big5`。`from == to` 原样返回。非法源字节不报错，替换成 U+FFFD 后继续。

`gzip` 的输出不是 base64：可直接当请求体或 `pulse.fs.write` 落盘，塞进 JSON / 文本字段前先 `pulse.encode.base64_enc`。没有解压 API（没有 `gunzip`）。

## 5. 摘要与加密

| 签名 | 返回 | 错误行为 | 最小调用 |
|---|---|---|---|
| `pulse.crypto.md5(s)` / `sha1(s)` / `sha256(s)` | 小写 hex | — | `pulse.crypto.sha256("abc")` |
| `pulse.crypto.sha512(s [, opts])` | 小写 hex（64 字节摘要，128 个 hex 字符） | `opts` 违反约定（未知字段/类型错/项数不对/op 或 n 越界/hex 非法）→ `error()` | `pulse.crypto.sha512("abc")` |
| `pulse.crypto.hmac_sha256(s, key)` | 小写 hex | — | `pulse.crypto.hmac_sha256(body, secret)` |
| `pulse.crypto.hmac_sha512(s, key [, opts])` | 小写 hex | 同 `sha512` 的 `opts` | `pulse.crypto.hmac_sha512(msg, key)` |
| `pulse.crypto.rsa_encrypt(pubkey_b64, plain)` | **标准** base64 密文（无换行，PKCS#1 v1.5） | 公钥不是 X.509 SPKI DER 的合法 base64 / 不是 RSA 公钥 → `error()`；明文超过「模数字节数 − 11」→ `error()`（不截断） | `pulse.crypto.rsa_encrypt(pubkey_b64, plain)` |
| `pulse.crypto.aes_encrypt(plain, key_hex, iv_hex)` | base64 密文（AES-CBC + PKCS7） | key 不是 hex / 长度不是 16/24/32 字节、iv 不是 16 字节 → `error()` | `pulse.crypto.aes_encrypt("x", string.rep("0123456789abcdef", 2), string.rep("abcdef0123456789", 2))` |
| `pulse.crypto.aes_decrypt(cipher_b64, key_hex, iv_hex)` | 明文 | 密文非 base64、长度不对、去填充失败 → `error()` | 同上取密文解回 |
| `pulse.crypto.crc32(s [, poly])` | 无符号整数（`number`，0–4294967295） | `s` 不是字符串走 Lua 类型错；`poly` 不是整数或超出 32 位可表示范围 → `error()` | `pulse.crypto.crc32("123456789")` |

`rsa_encrypt` 的 `pubkey_b64` 是 X.509 SubjectPublicKeyInfo DER 的 base64，内里的换行与空白会被忽略（可以把 PEM 里那一整段原样贴进来）。PKCS#1 v1.5 带随机填充，同一明文每次密文不同，不做等值比较。

`crc32` 是反射式 CRC-32：初值 `0xFFFFFFFF`、算完取反，`poly` 默认 `0xEDB88320`（即 `hash/crc32.IEEE`）；`poly` 可传 0–4294967295 的无符号整数，也可传负数按 32 位截断（`-2002471520` 与 `0x88A4B5A0` 等价）。标准检出值：`pulse.crypto.crc32("123456789") == 3421780262`。

### SHA-512 变体 `opts`

`sha512(s [, opts])` 与 `hmac_sha512(s, key [, opts])` 的可选表可覆盖 SHA-512 内部函数；不传或空表 `{}` 等同标准 SHA-512，`hmac_sha512` 省略 `opts` 时等同标准 HMAC-SHA512（block size 128）。

| 字段 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `sigma0` | 3 项数组 | `shr 7` / `rot 1` / `rot 8` | 消息扩展小 σ0 |
| `sigma1` | 3 项数组 | `shr 6` / `rot 19` / `rot 61` | 消息扩展小 σ1 |
| `big_sigma0` | 3 项数组 | `rot 28` / `rot 34` / `rot 39` | 压缩函数大 Σ0 |
| `big_sigma1` | 3 项数组 | `rot 14` / `rot 18` / `rot 41` | 压缩函数大 Σ1 |
| `ch` | 字符串 | `"std"` | 选择函数：`"std"` = `(x & (y ^ z)) ^ z`，`"alt"` = `(x & (y ^ z)) ^ y` |
| `iv` | 8 项数组 | 标准 SHA-512 IV | 每项一个 64 位 hex 字符串（16 个 hex 字符），8 项都要写 |
| `k` | 轮次 → hex 的表 | 标准轮常量 | 稀疏覆盖：键是 1–80 的轮次整数、值是 64 位 hex；未给的轮次沿用标准，写满 80 项也行 |
| `ipad` / `opad` | 0–255 的整数 | `54`（0x36）/ `92`（0x5c） | **仅 `hmac_sha512`**：内层 / 外层填充字节；`sha512` 传这两项 `error()` |

元素形如 `{ op = "rot"|"shr", n = 整数 }`：`rot` 右循环移位、`shr` 右移高位补 0，三项结果异或；元素只认 `op` 与 `n`，两个都必填。没写的字段取默认值。`opts` 不是表、未知字段、类型错、σ 不是 3 项、`iv` 不是 8 项、`k` 的键不是 1–80 的轮次、`ch` 不是 `std`/`alt`、`ipad`/`opad` 不是 0–255 的整数或传给了 `sha512`、`op` 不是 `rot`/`shr`、`n` 不是整数或越界（`shr` 0–63、`rot` 1–63）、`iv`/`k` 元素不是 16 个 hex 字符，全部直接 `error()`。

```lua
-- 小黑盒签名：sigma1 / big_sigma0 / ch / 轮常量 61–80 / ipad / opad，其余留默认
local opts = {
	sigma1 = { { op = "shr", n = 6 }, { op = "rot", n = 38 }, { op = "rot", n = 55 } },
	big_sigma0 = { { op = "rot", n = 39 }, { op = "rot", n = 21 }, { op = "rot", n = 31 } },
	ch = "alt",
	k = {      -- 稀疏覆盖：键是轮次（1–80），值是 16 个 hex 字符
		-- 把对方实现第 61–80 轮的常量逐条填进来：[61] = "xxxxxxxxxxxxxxxx", ...[80] = "xxxxxxxxxxxxxxxx"
	},
	ipad = 82,
	opad = 108,
}
local sig = pulse.crypto.hmac_sha512(msg, key, opts)
```

警告：这些参数是给特定协议复刻用的。只有确实按对方实现传参的那一处才带 `opts`；它算的是变体摘要，不是标准 SHA-512（标准值要对不上）。参数写错不报错——项数类型都对但 `n` 抄错、`rot`/`shr` 或 `ch` 写反、`k` 少填一轮、`ipad`/`opad` 抄错时，只是得到另一套摘要，签名被服务端拒。先用一组已知输入/期望输出对过再上线。

## 6. 随机

| 签名 | 返回 | 错误行为 | 最小调用 |
|---|---|---|---|
| `pulse.random.bytes(n)` | `n` 字节密码学随机数的 hex 串 | `n` 为负 `error()` | `pulse.random.bytes(16)` |
| `pulse.random.int(n)` | `[0, n)` 的整数 | `n <= 0` → `error()` | `pulse.random.int(1000)` |

## 7. 时间

| 签名 | 返回 | 错误行为 | 最小调用 |
|---|---|---|---|
| `pulse.time.format(ms, layout)` | 按**本地时区**格式化的字符串 | — | `pulse.time.format(pulse.now_ms(), "2006-01-02 15:04:05")` |
| `pulse.time.parse(s, layout)` | UTC 毫秒（number） | 解析失败 `error("时间解析失败: ...")` | `pulse.time.parse("2026-01-02 08:00:00", "2006-01-02 15:04:05")` |

`layout` 是 **Go 布局串**，不是 strftime：`"2006-01-02 15:04:05"`、`"20060102-150405"`、`"15:04:05.000"`、`"2006-01-02T15:04:05Z07:00"`。

| 签名 | 返回 | 说明 | 最小调用 |
|---|---|---|---|
| `pulse.now_ms()` | UTC 毫秒（已应用 NTP 偏移） | 与调度器同一时间口径 | `if pulse.now_ms() > deadline then ... end` |
| `pulse.sleep(ms)` | 无 | `ms <= 0` 立即返回；运行被取消/超时时抛错中断脚本 | `pulse.sleep(3000)` |
| `pulse.wait_until(ms)` | 实际触发偏差（毫秒，正数=晚于目标） | 睡到指定 UTC 毫秒；可被取消 | `local skew = pulse.wait_until(pulse.target_ms + 100)` |

## 8. 持久 KV

按任务隔离落盘：`set` / `del` 立即写入，面板重启后仍在。**明文**，别放令牌。

| 签名 | 返回 | 错误行为 | 最小调用 |
|---|---|---|---|
| `pulse.store.get(key)` | 字符串；键不存在返回 `nil` | 读盘/解析失败 `error()` | `local last = pulse.store.get("last_ok_ms")` |
| `pulse.store.set(key, value)` | 无 | 写盘失败 `error()` | `pulse.store.set("last_ok_ms", tostring(pulse.now_ms()))` |
| `pulse.store.del(key)` | 无 | 写盘失败 `error()`；键不存在视为成功 | `pulse.store.del("token")` |

数字会自动转成字符串（`pulse.store.set("n", 5)` 存 `"5"`），但回读永远是字符串，比较前先 `tonumber`。没有 `keys()` / 列键能力。

## 9. 加密凭据

加密后落盘，按任务隔离，面板重启后仍在；换数据目录或删掉密钥文件后，已存凭据解不开，需重新登录。凭据一般在配置阶段（`pulse.setup` 回调，见第 15 节）写入，运行阶段只读。重新配置时旧**登录**凭据（如 `pkey` / `heybox_id` / `nickname`）只在新登录成功并校验通过后才覆盖：取消、终止、超时、失败都不删除也不覆盖旧登录凭据；缺失的设备/辅助字段（如 `device_id` / `x_xhh_tokenid`）仍可能在登录前初始化（已有值不写）。运行阶段接口返回凭据失效（如 `relogin` / `lack_token`）时，脚本仍可能清空失效凭据并报错提示重新配置。

| 签名 | 返回 | 错误行为 | 最小调用 |
|---|---|---|---|
| `pulse.secret.get(key)` | 明文；键不存在返回 `nil` | 解不开时 `error("凭据 \"k\" 无法解密，请重新登录或删除后重新保存（pulse.secret.del(\"k\")；原因: ...）")`；主密钥长度不对也报错 | `local token = pulse.secret.get("token")` |
| `pulse.secret.set(key, value)` | 无 | `key` 为空或 >256 字节 `error()`；`value` >65536 字节 `error()`（不截断） | `pulse.secret.set("token", poll.token)` |
| `pulse.secret.del(key)` | 无 | 写盘失败 `error()`；键不存在视为成功 | `pulse.secret.del("token")` |

权限说明：加密只防备份/同步盘/误传，**不防同机同用户的其他进程**。同一数据目录只该跑一个面板进程。

## 10. 文件

相对路径以**任务目录**为基准，绝对路径原样使用。**没有目录白名单**，可读写任意路径。

| 签名 | 返回 | 错误行为 | 最小调用 |
|---|---|---|---|
| `pulse.fs.read(path)` | 文件内容字符串 | 读不到 `error("读取文件 <绝对路径> 失败: ...")` | `local s = pulse.fs.read("config.json")` |
| `pulse.fs.write(path, content)` | 无 | 父目录自动创建；失败 `error()` | `pulse.fs.write("out/report.json", body)` |
| `pulse.fs.exists(path)` | bool：存在且不是目录 | — | `if pulse.fs.exists("out/a.json") then ... end` |
| `pulse.fs.remove(path)` | 无 | 本来不存在视为成功；其他错误 `error()` | `pulse.fs.remove("out/a.json")` |

没有列目录、没有 glob、没有重命名。要管理多份文件，用 `pulse.store` 记录写过的路径。

## 11. 外部命令

`pulse.exec.run(cmd [, args_table [, timeout_sec]])` → `{ code, stdout, stderr, timed_out }`

| 行为 | 说明 |
|---|---|
| 参数 | `cmd` 程序名；`args_table` 是参数数组；`timeout_sec` 秒，负数报错 |
| 工作目录 | 任务目录 |
| shell | 不走 shell，重定向/管道/通配符不生效，要 `sh -c` / `cmd /c` 得自己写 |
| 超时 | `timed_out = true`、`code = -1`，进程被强杀；孙进程可能残留 |
| 启动失败 | `code = -1`，原因在 `stderr` |

```lua
local r = pulse.exec.run("cmd", { "/c", "echo hello" }, 10)
if r.code ~= 0 or r.timed_out then error("命令失败: " .. r.stderr) end
```

## 12. 事件：`pulse.emit` 与扫码

`pulse.emit(kind, payload)`，无返回值。`kind` 非空；目前唯一事件是 `pulse.event.qr`（值就是 `"qr"`）。

| payload 字段 | 类型 | 规则 |
|---|---|---|
| `value` | string | 二维码内容。非空、合法 UTF-8、≤2048 字节；超长不截断直接 `error()`。省略时本次必须是"只更新状态" |
| `title` | string? | 二维码上方标题 |
| `hint` | string? | 二维码下方提示 |
| `status` | string? | 只能是 `pulse.qr_status.pending` / `.scanned` / `.confirmed` / `.expired`；默认 `pending`；写错 `error()` 并列出全部可用值 |
| `expires_in` | number? | 正整数秒，供界面倒计时；非正整数 `error()` |
| `close` | bool? | `true` 收起二维码，忽略 `value` 与其他字段 |

- 带 `value` → 新的一轮二维码：`title` / `hint` / `expires_in` 以这次为准（没写就是空）。
- 只带 `status` → 就地更新：`value` 沿用；`title` / `hint` 只在非空时覆盖，`expires_in` 只在大于 0 时覆盖。
- 既没 `value` 也没 `status`（且不是 `close`）→ `error()`；未出过带 `value` 的码时只带 `status` 的事件被**静默忽略**。
- 未知 `kind`（例如 `pulse.emit("toast", {})`）**不报错**：写一行 `pulse.warn` 说明不支持并忽略，脚本继续跑。
- `close = true` 直接清掉当前二维码；运行结束后二维码行也随之消失，不需要脚本自己收尾。

常量表：`pulse.event.qr`、`pulse.qr_status.pending/scanned/confirmed/expired`。它们是只读代理表，**不能 `pairs()` 枚举**，写名字错了会 `error()` 并提示可用值；裸字符串等价（`pulse.emit("qr", { status = "scanned" })`）。

```lua
pulse.emit(pulse.event.qr, { value = "https://example.com/device?code=" .. pulse.random.bytes(8), title = "扫码登录", hint = "5 分钟内有效", expires_in = 300 })
pulse.emit(pulse.event.qr, { status = pulse.qr_status.scanned })   -- 就地改状态
pulse.emit(pulse.event.qr, { close = true })                        -- 收起
```

落盘脱敏：`ctl` 事件行写日志时 `value` 换成 `<已隐藏 N 字节>`，`title` / `hint` / `status` / `expires_in` / `close` 原样；解析失败整行写成 `{"type":"ctl","redacted":true}`。所以**不要从日志回读二维码内容**。

## 13. 输入表单：`pulse.input`

`pulse.input(spec)` 是**阻塞式**：调用后脚本挂起，界面弹出表单；用户提交后返回 `{ [key] = value }` 表。与 `pulse.emit` 不同，它会把值回传脚本，并一直等到提交、终止运行或任务超时；没有输入级超时，也不返回 `nil`。

`spec` 字段：

| 字段 | 必填 | 默认 | 规则 |
|---|---|---|---|
| `title` | 是 | — | 非空字符串，弹窗标题 |
| `hint` | 否 | 空 | 可选说明文案（字符串） |
| `submit_label` | 否 | `"提交"` | 弹窗提交按钮文案（非空白字符串） |
| `fields` | 是 | — | 1–8 个字段的表 |

每个字段：

| 字段 | 必填 | 默认 | 规则 |
|---|---|---|---|
| `key` | 是 | — | 字母、数字、下划线，≤64 字节；表单内唯一 |
| `label` | 是 | — | 字段显示名（字符串） |
| `type` | 否 | `"text"` | `"text"` 或 `"password"`（界面掩码） |
| `placeholder` | 否 | 空 | 输入框占位文案（字符串） |
| `max_length` | 否 | `64` | 按字符（rune）计，上限 `1024` |
| `required` | 否 | `true` | 是否必填 |
| `button` | 否 | 无 | 字段旁的内嵌按钮，见下表 |

`button` 必须是表（点一下在等待中的运行上执行回调，常用于「获取验证码」）：

| 字段 | 必填 | 默认 | 规则 |
|---|---|---|---|
| `label` | 是 | — | 按钮文案（非空白字符串） |
| `on_click` | 是 | — | `function(values)`，点击时执行 |
| `cooldown_sec` | 否 | `0` | 成功后的冷却秒数，`0–3600` 的整数；`0` 表示不冷却 |

违反字段名、数量、类型或取值约定直接 `error()`，错误信息说明期望值；不截断声明或输入。spec 表、字段表与 `button` 表都只接受上面列出的属性名：出现未约定的属性名（如把 `max_length` 拼成 `max_len`）直接 `error()` 并列出该层允许的属性名，不会静默忽略或退回默认值。

| 行为 | 说明 |
|---|---|
| 返回 | 成功返回 `{ [key] = value }`，值为字符串；`required = false` 且未填的字段是空串 `""` |
| 等待 | 不设输入级超时，也不返回 `nil`；等待到用户提交、运行被终止（`Stop`）或任务 `timeout_sec` 到点。终止/超时走运行上下文报错，运行记录分别为 `canceled` / `timeout` |
| 提交校验 | 服务层按 `spec` 校验：必填为空或超过 `max_length` 时拒绝提交并返回错误给界面，弹窗不关闭 |
| 按钮点击 | 不关闭弹窗、不清空已填值。`on_click(values)` 的 `values` 是**所有**字段当前原始字符串（未填为空串），不做 `required` / `max_length` 校验，脚本自己判；回调里可调 `pulse.http` / `pulse.log` / `pulse.info` / `pulse.warn` 等，**不能再调 `pulse.input`** |
| 按钮返回 | 返回 `nil` 或字符串 = 成功（字符串作为成功提示显示在表单内）；`cooldown_sec > 0` 时成功后进入冷却，按钮显示剩余秒数（如 `获取验证码 (59s)`），轮询与重开弹窗保持 |
| 按钮失败 | `on_click` 里 `error("…")`、运行时错误或返回非 `nil`/字符串 → 错误文案显示在表单内，按钮立即恢复可点、**不冷却**，等待继续（`pulse.input` 不返回，运行不失败） |
| 执行期间 | 按钮显示 `发送中…` 并禁用，同时禁用提交与其它字段按钮；重复点击、冷却中点击、回调执行期间提交都直接报错，不会并行进入同一个 Lua 状态 |
| 业务校验 | 由脚本判断（如验证码必须是 6 位数字）：点击时能做的放 `button.on_click` 用 `error()` 报给用户，其余在拿到提交值后判（不通过再调一次 `pulse.input`） |
| 并发与请求 id | 同一次运行同时只有一个待提交表单；每次调用带请求 id，提交时校验 id，过期或不匹配的提交被拒绝 |
| 输入值与界面 | 等待输入与扫码共用展示位（侧栏状态、跨页提示条、任务详情卡、聚焦弹窗）；输入值只返回给脚本：不写运行日志、不进运行历史、不进 `RunRow`，也不走 `ctl` 事件流；`password` 字段在界面掩码。弹窗只能「先放后台」（收起后提示条、详情卡、侧栏状态仍在）或「终止运行」，没有「关闭即取消」 |

按钮相关错误文案：`pulse.input 的 submit_label 不能为空` / `必须是字符串`、`pulse.input 字段 "code" 的 button 必须是表`、`… button 的 label 不能为空`、`… button 的 on_click 不能为空` / `必须是函数`、`… button 的 cooldown_sec 必须是 0–3600 的整数，收到 …`、`表单字段 "phone" 没有可点击的按钮`、`表单字段 "code" 的按钮没有 on_click 回调`、`pulse.input 字段 "code" 的按钮回调必须返回 nil 或字符串，收到 …`、`按钮回调还在执行中，请稍候再点击`、`按钮冷却中，请 N 秒后再试`、`按钮操作还在处理中，请稍候再提交`。

等待期间占用该任务的运行串行位：同任务的下一次定时触发被跳过，手动「运行」/「重新配置」被拒（`任务 X 上一次运行还没结束，等它结束后再运行`）；如果这次等待是 cron 触发的，它还占着调度器的全局并发名额（最多 8 个 cron 运行同时执行，名额满时其它任务的到点触发延后补跑、不丢弃），手动运行与配置阶段不占这个名额。等不到提交就一直等到 `timeout_sec`（缺省 5 分钟）超时。配置阶段与运行阶段都能调，但登录这类一次性输入放配置阶段（`-- @setup` 的 `pulse.setup` 回调，见第 15 节），并把该任务的 `task.json` 的 `timeout_sec` 调大（头部 `@timeout` 只在导入时用）。运行阶段不会自动弹登录，不要用它等用户登录。

```lua
-- @name 手机号登录配置
-- @desc 配置阶段一次收手机号+验证码并保存凭据；运行阶段只用凭据
-- @cron 0 0 8 * * *
-- @timeout 600
-- @setup

local base = "https://example.com"  -- 换成你的接口根地址

-- 顶层只放定义：on_click 出错用 error() 显示给用户，文案里不要带手机号等敏感值
local function normalize_phone(raw)
	local digits = string.gsub(raw or "", "%D", "")
	if #digits ~= 11 then
		return nil
	end
	return digits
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
						local sent = pulse.http.post(base .. "/sms/send", {   -- 换成你的发码接口
							body = pulse.json.encode({ phone = phone }),
							timeout = 10,
						})
						if sent.status ~= 200 then
							error("发送验证码失败: HTTP " .. sent.status)
						end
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
	-- 用 phone / form.code 调登录接口；成功后用 pulse.secret.set("token", token) 保存
end)

pulse.run(function()
	local token = pulse.secret.get("token")
	if not token then
		error("没有登录凭据，请到任务详情点「重新配置」完成登录")
	end
	-- 只用 token 调业务接口
end)
```

## 14. 标准库边界

| 库 | 可用范围 |
|---|---|
| `string` / `table` / `math` / `coroutine` | 全保留 |
| `os` | 只有 `time`、`date`、`difftime`、`clock`；`execute`/`exit`/`remove`/`rename`/`getenv`/`setenv`/`setlocale`/`tmpname` 是 `nil` |
| base | `dofile`/`loadfile`/`require`/`module` 是 `nil`；`print`/`pcall`/`tostring`/`tonumber`/`type`/`select` 等仍在 |
| `io` / `debug` / `channel` / `package` | 不加载 |

调用被置空的函数会得到 `attempt to call a nil value`。文件访问走 `pulse.fs`，命令走 `pulse.exec.run`，时间用 `pulse.now_ms` / `pulse.time.*`。

## 15. 生命周期：`pulse.setup` / `pulse.run` / `pulse.phase`

| 签名 | 返回 | 错误行为 | 最小调用 |
|---|---|---|---|
| `pulse.setup(fn)` | 无 | `fn` 不是函数 `error()`；同一阶段重复注册 `error()`；脚本没有 `-- @setup` 时调用 `error()`（提示在 `app.lua` 头部加 `-- @setup`） | `pulse.setup(function() ... end)` |
| `pulse.run(fn)` | 无 | 同上 | `pulse.run(function() ... end)` |
| `pulse.phase()` | `"setup"` 或 `"run"` | — | `if pulse.phase() == "setup" then ... end` |

报错文案（写进运行记录的 `Error`）：`脚本未声明 -- @setup，不能运行配置阶段：请在脚本头部添加 -- @setup 并改用 pulse.setup / pulse.run 双钩子结构`、`脚本未注册配置回调：请在 app.lua 顶层调用 pulse.setup(fn) 并把配置阶段逻辑放进该函数`、`脚本未注册运行回调：请在 app.lua 顶层调用 pulse.run(fn) 并把运行阶段逻辑放进该函数`、`pulse.setup 重复注册：每个脚本只能注册一个配置回调`、`pulse.run 重复注册：每个脚本只能注册一个运行回调`、`pulse.setup 需要传入函数，例如 pulse.setup(function() ... end)`。

规则：

- 两阶段由 `app.lua` 头部注释块里的 `-- @setup` 开启（不写进 `task.json`；同一脚本的克隆体都带配置阶段）。
- 带 `-- @setup`：顶层只放定义与注册（顶层在两种阶段都会执行一遍，缺注册的检查在顶层之后，所以报了缺注册顶层也已经跑过了）；配置阶段只跑 `pulse.setup` 回调，运行阶段只跑 `pulse.run` 回调；某个阶段没有对应注册 → 该阶段报错、记 `failed`。
- 不带 `-- @setup`：运行阶段直接执行整个 `app.lua`，没有配置阶段；调 `pulse.setup` / `pulse.run` 报错。
- 两个阶段都能用 `pulse.input` / `pulse.secret` / `pulse.http` / `pulse.store` / `pulse.fs` / `pulse.exec.run` 等全部现有 API；超时沿用 `task.json` 的 `timeout_sec`（缺省 5 分钟），等待输入占该任务的运行串行位（同任务的下一次定时触发被跳过，手动/重新配置被拒），配置阶段由自动配置或手动入口启动、不占调度器的全局并发名额（那 8 个名额只由 cron 触发持有），`status` / `code` / `Error` 口径与普通运行一致。
- 触发配置阶段的时机：新建任务或克隆任务保存后（不阻塞保存，需要输入时等待输入弹窗自动弹出）、任务详情页点「重新配置」（服务方法 `SetupTask`）。应用启动与扫描目录**不**触发。定时触发与手动「运行」只跑运行阶段，不会自动弹登录。
- 运行阶段缺凭据/凭据失效时脚本应 `error()` 并提示到任务详情点「重新配置」；`pulse.input` 在运行阶段技术上仍可用，但不要用于这条登录流程。
- 重新配置时的凭据口径（只针对重新配置流程）：配置阶段总是执行登录，但旧**登录**凭据（如 `pkey` / `heybox_id` / `nickname`）只在新登录成功并校验通过之后才覆盖——脚本要在这之后才 `pulse.secret.set`；点「重新配置」后取消、终止、超时或失败都不删除也不覆盖旧登录凭据，该任务之后的定时运行仍用旧登录凭据。缺失的设备/辅助字段（如 `device_id` / `x_xhh_tokenid`）仍可能在登录前初始化（已有值不写）。运行阶段接口返回凭据失效（如 `relogin` / `lack_token`）时，脚本仍可能清空失效凭据并报错提示重新配置。
- 记录：配置阶段就是一条普通运行记录/日志，带 `phase="setup"` 字段（普通运行没有这个字段），执行历史里显示「配置」标识。

```lua
-- @setup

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
	pulse.info("token 长度 =", #token)
end)
```
