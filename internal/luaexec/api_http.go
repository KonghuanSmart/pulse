package luaexec

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"sync"
	"time"

	lua "github.com/yuin/gopher-lua"
)

const (
	// defaultHTTPTimeoutSec 是未声明 timeout 时的单次请求超时。
	defaultHTTPTimeoutSec = 30
	// httpRetryBackoff 是重试间隔的基数，第 n 次重试等 n 倍。
	httpRetryBackoff = 200 * time.Millisecond
)

// httpRequestOptions 是一次 HTTP 请求的参数，对应 Lua 侧传的表。
type httpRequestOptions struct {
	Method     string
	URL        string
	Headers    map[string]string
	Body       string
	TimeoutSec float64
	Retry      int
}

// httpResponse 是返回给 Lua 的响应。
type httpResponse struct {
	Status  int
	Headers map[string]string
	Body    string
}

func (r *httpResponse) toLua(l *lua.LState) *lua.LTable {
	tbl := l.NewTable()
	tbl.RawSetString("status", lua.LNumber(r.Status))
	tbl.RawSetString("body", lua.LString(r.Body))
	headers := l.NewTable()
	for key, value := range r.Headers {
		headers.RawSetString(key, lua.LString(value))
	}
	tbl.RawSetString("headers", headers)
	return tbl
}

// httpClient 返回任务的 HTTP 客户端，带任务独占的 cookie jar。
func (rt *taskRuntime) httpClient() *http.Client {
	if rt.client == nil {
		jar, _ := cookiejar.New(nil)
		rt.client = &http.Client{Jar: jar}
	}
	return rt.client
}

// readHTTPOptions 把 Lua 表读成请求参数；tbl 为 nil 时全部用默认值。
func (rt *taskRuntime) readHTTPOptions(tbl *lua.LTable, defaultMethod string) (httpRequestOptions, error) {
	opts := httpRequestOptions{Method: defaultMethod, TimeoutSec: defaultHTTPTimeoutSec}
	if tbl == nil {
		return opts, nil
	}

	if v := tbl.RawGetString("method"); v != lua.LNil {
		method := strings.ToUpper(strings.TrimSpace(v.String()))
		if method == "" {
			return opts, fmt.Errorf("method 不能为空")
		}
		opts.Method = method
	}
	if v := tbl.RawGetString("url"); v != lua.LNil {
		opts.URL = v.String()
	}
	if v := tbl.RawGetString("headers"); v != lua.LNil {
		headers, ok := v.(*lua.LTable)
		if !ok {
			return opts, fmt.Errorf("headers 必须是表")
		}
		out := make(map[string]string, headers.Len())
		var keyErr error
		headers.ForEach(func(k, value lua.LValue) {
			key, ok := k.(lua.LString)
			if !ok {
				keyErr = fmt.Errorf("headers 的键必须是字符串")
				return
			}
			out[string(key)] = value.String()
		})
		if keyErr != nil {
			return opts, keyErr
		}
		opts.Headers = out
	}
	if v := tbl.RawGetString("body"); v != lua.LNil {
		opts.Body = v.String()
	}
	if v := tbl.RawGetString("timeout"); v != lua.LNil {
		seconds, ok := v.(lua.LNumber)
		if !ok {
			return opts, fmt.Errorf("timeout 必须是秒数")
		}
		if seconds < 0 {
			return opts, fmt.Errorf("timeout 不能为负数")
		}
		opts.TimeoutSec = float64(seconds)
	}
	if v := tbl.RawGetString("retry"); v != lua.LNil {
		retry, ok := v.(lua.LNumber)
		if !ok {
			return opts, fmt.Errorf("retry 必须是整数")
		}
		if retry < 0 {
			return opts, fmt.Errorf("retry 不能为负数")
		}
		opts.Retry = int(retry)
	}
	return opts, nil
}

// luaHTTP 实现 pulse.http.get/post/put/delete(url [, opts])。
func (rt *taskRuntime) luaHTTP(l *lua.LState, method string) int {
	url := l.CheckString(1)
	var optsTable *lua.LTable
	if l.GetTop() >= 2 && l.Get(2) != lua.LNil {
		optsTable = l.CheckTable(2)
	}
	opts, err := rt.readHTTPOptions(optsTable, method)
	if err != nil {
		l.RaiseError("%s", err)
		return 0
	}
	opts.URL = url
	resp, err := rt.doHTTP(stateContext(l), opts)
	if err != nil {
		l.RaiseError("%s", err)
		return 0
	}
	l.Push(resp.toLua(l))
	return 1
}

// luaHTTPRequest 实现 pulse.http.request(t)，t 必须含 url，其余字段可选。
func (rt *taskRuntime) luaHTTPRequest(l *lua.LState) int {
	opts, err := rt.readHTTPOptions(l.CheckTable(1), http.MethodGet)
	if err != nil {
		l.RaiseError("%s", err)
		return 0
	}
	if opts.URL == "" {
		l.RaiseError("request 缺少 url")
		return 0
	}
	resp, err := rt.doHTTP(stateContext(l), opts)
	if err != nil {
		l.RaiseError("%s", err)
		return 0
	}
	l.Push(resp.toLua(l))
	return 1
}

// luaHTTPBatch 实现 pulse.http.batch(list)：并发跑一批请求，按顺序返回结果表；
// 单项失败时该位置返回 {error = "..."}，不影响其他项。
func (rt *taskRuntime) luaHTTPBatch(l *lua.LState) int {
	list := l.CheckTable(1)
	count := list.Len()

	options := make([]httpRequestOptions, count)
	parseErrs := make([]error, count)
	for i := 1; i <= count; i++ {
		entry, ok := list.RawGetInt(i).(*lua.LTable)
		if !ok {
			parseErrs[i-1] = fmt.Errorf("第 %d 项不是表", i)
			continue
		}
		opts, err := rt.readHTTPOptions(entry, http.MethodGet)
		if err != nil {
			parseErrs[i-1] = fmt.Errorf("第 %d 项: %w", i, err)
			continue
		}
		if opts.URL == "" {
			parseErrs[i-1] = fmt.Errorf("第 %d 项缺少 url", i)
			continue
		}
		options[i-1] = opts
	}

	ctx := stateContext(l)
	// 先把 HTTP 客户端建好，避免并发请求时抢着初始化。
	rt.httpClient()
	responses := make([]*httpResponse, count)
	errs := make([]error, count)
	var wg sync.WaitGroup
	for i := range options {
		if parseErrs[i] != nil {
			continue
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			responses[i], errs[i] = rt.doHTTP(ctx, options[i])
		}(i)
	}
	wg.Wait()

	result := l.NewTable()
	for i := 0; i < count; i++ {
		switch {
		case parseErrs[i] != nil:
			result.RawSetInt(i+1, errorTable(l, parseErrs[i]))
		case errs[i] != nil:
			result.RawSetInt(i+1, errorTable(l, errs[i]))
		default:
			result.RawSetInt(i+1, responses[i].toLua(l))
		}
	}
	l.Push(result)
	return 1
}

func errorTable(l *lua.LState, err error) *lua.LTable {
	tbl := l.NewTable()
	tbl.RawSetString("error", lua.LString(err.Error()))
	return tbl
}

// doHTTP 按 retry 次数重试：网络错误与 5xx 视为可重试。
func (rt *taskRuntime) doHTTP(ctx context.Context, opts httpRequestOptions) (*httpResponse, error) {
	method := opts.Method
	if method == "" {
		method = http.MethodGet
	}
	attempts := opts.Retry + 1
	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		if attempt > 1 {
			select {
			case <-time.After(httpRetryBackoff * time.Duration(attempt-1)):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		resp, err := rt.doOnce(ctx, method, opts)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			lastErr = err
			continue
		}
		if resp.Status >= 500 && attempt < attempts {
			lastErr = fmt.Errorf("HTTP %d", resp.Status)
			continue
		}
		return resp, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("未知错误")
	}
	return nil, fmt.Errorf("%s %s 失败（已尝试 %d 次）: %w", method, opts.URL, attempts, lastErr)
}

func (rt *taskRuntime) doOnce(ctx context.Context, method string, opts httpRequestOptions) (*httpResponse, error) {
	if opts.TimeoutSec > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(opts.TimeoutSec*float64(time.Second)))
		defer cancel()
	}

	var body io.Reader
	if opts.Body != "" {
		body = strings.NewReader(opts.Body)
	}
	req, err := http.NewRequestWithContext(ctx, method, opts.URL, body)
	if err != nil {
		return nil, fmt.Errorf("构造请求失败: %w", err)
	}
	for key, value := range opts.Headers {
		req.Header.Set(key, value)
	}
	if opts.Body != "" && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := rt.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取响应体失败: %w", err)
	}
	headers := make(map[string]string, len(resp.Header))
	for key, values := range resp.Header {
		headers[strings.ToLower(key)] = strings.Join(values, ", ")
	}
	return &httpResponse{Status: resp.StatusCode, Headers: headers, Body: string(raw)}, nil
}
