-- @name 示例 · 精确触发
-- @desc 用 pulse.wait_until 对齐到目标时刻之后的偏移点，并打印实测偏差
-- @cron */30 * * * * *
-- @timeout 0
-- @param offset_ms label="相对目标时刻的偏移（毫秒）" type=number default=200
--
-- 面板按 NTP 校准后的时间在 cron 时刻触发；脚本内的 wait_until 再用同一口径的时钟
-- sleep + busy-wait 收尾，把真正的执行点压到毫秒级。

local offset = tonumber(pulse.args.offset_ms) or 200
local target = pulse.target_ms + offset

pulse.info(string.format("目标时刻 %d，偏移 %d ms，当前 %d", target, offset, pulse.now_ms()))

local skew = pulse.wait_until(target)
pulse.info(string.format("实际触发偏差 %.3f ms", skew))

if skew > 5 then
	pulse.warn(string.format("偏差 %.3f ms 超过 5 ms，检查系统负载或 NTP 校准", skew))
end

pulse.info("本地时间:", pulse.time.format(pulse.now_ms(), "2006-01-02 15:04:05.000"))
