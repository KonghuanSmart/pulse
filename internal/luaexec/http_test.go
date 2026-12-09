package luaexec

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestHTTPCookieAndRetry(t *testing.T) {
	var flakyAttempts atomic.Int32

	mux := http.NewServeMux()
	mux.HandleFunc("/set", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "sid", Value: "abc", Path: "/"})
		fmt.Fprint(w, "set")
	})
	mux.HandleFunc("/check", func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("sid")
		if err != nil || cookie.Value != "abc" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, "no-cookie")
			return
		}
		fmt.Fprint(w, "cookie="+cookie.Value)
	})
	mux.HandleFunc("/flaky", func(w http.ResponseWriter, r *http.Request) {
		if flakyAttempts.Add(1) < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, "done")
	})

	server := httptest.NewServer(mux)
	defer server.Close()

	dir := t.TempDir()
	source := fmt.Sprintf(`
local r1 = pulse.http.get("%[1]s/set")
local r2 = pulse.http.get("%[1]s/check")
local r3 = pulse.http.get("%[1]s/flaky", {retry = 2})
pulse.log(r1.status, r2.status, r2.body, r3.status, r3.body)
`, server.URL)

	path := writeScript(t, dir, "http.lua", source)
	manager := NewManager(dir, nil)

	res, lines := runLua(t, manager, path, "http", 0)
	if res.Status != StatusOK {
		t.Fatalf("状态 %s，错误 %s", res.Status, res.Error)
	}
	want := "out 200 200 cookie=abc 200 done"
	if len(lines) != 1 || lines[0] != want {
		t.Fatalf("日志行 = %v，期望 %q", lines, want)
	}
	if got := flakyAttempts.Load(); got != 3 {
		t.Errorf("/flaky 被请求 %d 次，期望 1 次失败 + 2 次重试", got)
	}
}

func TestHTTPErrorRaises(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	url := server.URL
	server.Close()

	dir := t.TempDir()
	path := writeScript(t, dir, "http_fail.lua", fmt.Sprintf(`
local ok, err = pcall(function()
	pulse.http.get(%q)
end)
pulse.log(tostring(ok), tostring(err))
`, url))
	manager := NewManager(dir, nil)

	res, lines := runLua(t, manager, path, "http-fail", 0)
	if res.Status != StatusOK {
		t.Fatalf("脚本用 pcall 捕获了错误，状态应为 ok，实际 %s（%s）", res.Status, res.Error)
	}
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "out false ") || !strings.Contains(lines[0], "失败") {
		t.Fatalf("日志行 = %v，期望请求失败被 pcall 捕获", lines)
	}
}
