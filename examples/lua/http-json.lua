-- @name 示例 · HTTP 请求与 JSON 解析
-- @desc 请求 httpbin.org 的 /json，解析响应并打印字段，再把结果写进持久化 KV
-- @cron 0 */5 * * * *
-- @timeout 60
-- @param base_url label="接口地址" type=text default="https://httpbin.org"
-- @param retry label="重试次数" type=number default=2
-- @param token label="访问令牌" type=text required=false secret=true
--
-- 这个脚本演示三件事：带超时与重试的 HTTP 请求、JSON 解析、跨运行持久化。

local base = pulse.args.base_url
local retry = tonumber(pulse.args.retry) or 0

pulse.info("运行", pulse.run_id, "请求", base)

local headers = { ["Accept"] = "application/json" }
if pulse.args.token ~= nil and pulse.args.token ~= "" then
	headers["Authorization"] = "Bearer " .. pulse.args.token
end

local resp = pulse.http.get(base .. "/json", { headers = headers, timeout = 10, retry = retry })
pulse.info("状态码", resp.status, "content-type =", tostring(resp.headers["content-type"]))

if resp.status ~= 200 then
	pulse.error("请求失败，body 前 200 字节:", string.sub(resp.body, 1, 200))
	error("HTTP 状态码 " .. resp.status)
end

local data = pulse.json.decode(resp.body)
pulse.info("请求 URL =", data.url)

local slideshow = data.slideshow or {}
pulse.info("slideshow.title =", tostring(slideshow.title))

pulse.store.set("last_ok_ms", tostring(pulse.now_ms()))
pulse.info("最近一次成功时间 =", pulse.time.format(tonumber(pulse.store.get("last_ok_ms")), "2006-01-02 15:04:05"))
