package luaexec

import (
	"net/http"
	"strings"
	"time"

	lua "github.com/yuin/gopher-lua"
)

// installPulse 把一个任务的全部 Lua API 装进 pulse 表。
func (rt *taskRuntime) installPulse() {
	l := rt.l
	pulse := rt.pulse

	pulse.RawSetString("run_id", lua.LString(""))
	pulse.RawSetString("target_ms", lua.LNumber(0))
	pulse.RawSetString("args", l.NewTable())

	pulse.RawSetString("log", l.NewFunction(rt.luaLog("out")))
	pulse.RawSetString("info", l.NewFunction(rt.luaLog("out")))
	pulse.RawSetString("warn", l.NewFunction(rt.luaLog("err")))
	pulse.RawSetString("error", l.NewFunction(rt.luaLog("err")))
	pulse.RawSetString("emit", l.NewFunction(rt.luaEmit))
	pulse.RawSetString("input", l.NewFunction(rt.luaInput))
	pulse.RawSetString("setup", l.NewFunction(rt.luaSetup))
	pulse.RawSetString("run", l.NewFunction(rt.luaRun))
	pulse.RawSetString("phase", l.NewFunction(rt.luaPhase))
	pulse.RawSetString("event", readOnlyTable(l, "pulse.event", eventConstants))
	pulse.RawSetString("qr_status", readOnlyTable(l, "pulse.qr_status", qrStatusConstants))
	pulse.RawSetString("now_ms", l.NewFunction(rt.luaNowMs))
	pulse.RawSetString("sleep", l.NewFunction(rt.luaSleep))
	pulse.RawSetString("wait_until", l.NewFunction(rt.luaWaitUntil))

	httpTable := l.NewTable()
	httpTable.RawSetString("get", l.NewFunction(func(l *lua.LState) int { return rt.luaHTTP(l, http.MethodGet) }))
	httpTable.RawSetString("post", l.NewFunction(func(l *lua.LState) int { return rt.luaHTTP(l, http.MethodPost) }))
	httpTable.RawSetString("put", l.NewFunction(func(l *lua.LState) int { return rt.luaHTTP(l, http.MethodPut) }))
	httpTable.RawSetString("delete", l.NewFunction(func(l *lua.LState) int { return rt.luaHTTP(l, http.MethodDelete) }))
	httpTable.RawSetString("request", l.NewFunction(rt.luaHTTPRequest))
	httpTable.RawSetString("batch", l.NewFunction(rt.luaHTTPBatch))
	pulse.RawSetString("http", httpTable)

	jsonTable := l.NewTable()
	jsonTable.RawSetString("encode", l.NewFunction(rt.luaJSONEncode))
	jsonTable.RawSetString("decode", l.NewFunction(rt.luaJSONDecode))
	pulse.RawSetString("json", jsonTable)

	regexTable := l.NewTable()
	regexTable.RawSetString("find", l.NewFunction(luaRegexFind))
	regexTable.RawSetString("match", l.NewFunction(luaRegexMatch))
	regexTable.RawSetString("replace", l.NewFunction(luaRegexReplace))
	pulse.RawSetString("regex", regexTable)

	encodeTable := l.NewTable()
	encodeTable.RawSetString("base64_enc", l.NewFunction(luaBase64Enc))
	encodeTable.RawSetString("base64_dec", l.NewFunction(luaBase64Dec))
	encodeTable.RawSetString("hex_enc", l.NewFunction(luaHexEnc))
	encodeTable.RawSetString("hex_dec", l.NewFunction(luaHexDec))
	encodeTable.RawSetString("url_encode", l.NewFunction(luaURLEnc))
	encodeTable.RawSetString("url_decode", l.NewFunction(luaURLDec))
	encodeTable.RawSetString("gzip", l.NewFunction(luaGzip))
	encodeTable.RawSetString("iconv", l.NewFunction(luaIconv))
	pulse.RawSetString("encode", encodeTable)

	cryptoTable := l.NewTable()
	cryptoTable.RawSetString("md5", l.NewFunction(rt.luaMD5))
	cryptoTable.RawSetString("sha1", l.NewFunction(rt.luaSHA1))
	cryptoTable.RawSetString("sha256", l.NewFunction(rt.luaSHA256))
	cryptoTable.RawSetString("sha512", l.NewFunction(rt.luaSHA512))
	cryptoTable.RawSetString("hmac_sha256", l.NewFunction(rt.luaHMACSHA256))
	cryptoTable.RawSetString("hmac_sha512", l.NewFunction(rt.luaHMACSHA512))
	cryptoTable.RawSetString("aes_encrypt", l.NewFunction(rt.luaAESEncrypt))
	cryptoTable.RawSetString("aes_decrypt", l.NewFunction(rt.luaAESDecrypt))
	cryptoTable.RawSetString("rsa_encrypt", l.NewFunction(rt.luaRSAEncrypt))
	cryptoTable.RawSetString("crc32", l.NewFunction(rt.luaCRC32))
	pulse.RawSetString("crypto", cryptoTable)

	randomTable := l.NewTable()
	randomTable.RawSetString("bytes", l.NewFunction(rt.luaRandomBytes))
	randomTable.RawSetString("int", l.NewFunction(rt.luaRandomInt))
	pulse.RawSetString("random", randomTable)

	timeTable := l.NewTable()
	timeTable.RawSetString("format", l.NewFunction(rt.luaTimeFormat))
	timeTable.RawSetString("parse", l.NewFunction(rt.luaTimeParse))
	pulse.RawSetString("time", timeTable)

	storeTable := l.NewTable()
	storeTable.RawSetString("get", l.NewFunction(rt.luaStoreGet))
	storeTable.RawSetString("set", l.NewFunction(rt.luaStoreSet))
	storeTable.RawSetString("del", l.NewFunction(rt.luaStoreDel))
	pulse.RawSetString("store", storeTable)

	secretTable := l.NewTable()
	secretTable.RawSetString("get", l.NewFunction(rt.luaSecretGet))
	secretTable.RawSetString("set", l.NewFunction(rt.luaSecretSet))
	secretTable.RawSetString("del", l.NewFunction(rt.luaSecretDel))
	pulse.RawSetString("secret", secretTable)

	fsTable := l.NewTable()
	fsTable.RawSetString("read", l.NewFunction(rt.luaFSRead))
	fsTable.RawSetString("write", l.NewFunction(rt.luaFSWrite))
	fsTable.RawSetString("exists", l.NewFunction(rt.luaFSExists))
	fsTable.RawSetString("remove", l.NewFunction(rt.luaFSRemove))
	pulse.RawSetString("fs", fsTable)

	execTable := l.NewTable()
	execTable.RawSetString("run", l.NewFunction(rt.luaExecRun))
	pulse.RawSetString("exec", execTable)
}

// luaLog 生成一个写日志的 API，stream 决定进正常流还是错误流。
func (rt *taskRuntime) luaLog(stream string) lua.LGFunction {
	return func(l *lua.LState) int {
		top := l.GetTop()
		if top == 0 {
			rt.emit(stream, "")
			return 0
		}
		parts := make([]string, 0, top)
		for i := 1; i <= top; i++ {
			parts = append(parts, l.Get(i).String())
		}
		rt.emit(stream, strings.Join(parts, " "))
		return 0
	}
}

// luaNowMs 返回应用 NTP 偏移后的 UTC 毫秒。
func (rt *taskRuntime) luaNowMs(l *lua.LState) int {
	l.Push(lua.LNumber(rt.mgr.clock().NowMs()))
	return 1
}

// luaSleep 睡眠指定的毫秒数，运行被取消时立即中断脚本。
func (rt *taskRuntime) luaSleep(l *lua.LState) int {
	ms := l.CheckNumber(1)
	if ms <= 0 {
		return 0
	}
	timer := time.NewTimer(time.Duration(float64(ms) * float64(time.Millisecond)))
	defer timer.Stop()
	ctx := stateContext(l)
	select {
	case <-timer.C:
	case <-ctx.Done():
		l.RaiseError("%s", ctx.Err())
	}
	return 0
}

// luaWaitUntil 睡到指定的 UTC 毫秒时刻，返回实际触发相对目标时刻的偏差（正数表示晚于目标）。
func (rt *taskRuntime) luaWaitUntil(l *lua.LState) int {
	targetMs := int64(l.CheckNumber(1))
	target := time.UnixMilli(targetMs).UTC()
	fired, err := rt.mgr.clock().WaitUntilContext(stateContext(l), target)
	if err != nil {
		l.RaiseError("%s", err)
		return 0
	}
	l.Push(lua.LNumber(float64(fired.Sub(target)) / float64(time.Millisecond)))
	return 1
}
