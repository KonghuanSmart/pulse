package luaexec

import (
	"regexp"

	lua "github.com/yuin/gopher-lua"
)

// mustCompileRegex 编译 RE2 正则，失败时把 pattern 一起写进错误，方便脚本作者定位。
func mustCompileRegex(l *lua.LState, pattern string) *regexp.Regexp {
	re, err := regexp.Compile(pattern)
	if err != nil {
		l.RaiseError("正则编译失败 %q: %s", pattern, err)
		return nil
	}
	return re
}

// luaRegexFind 实现 pulse.regex.find(s, pat)，返回所有非重叠匹配的整串（不含捕获组）。
func luaRegexFind(l *lua.LState) int {
	text := l.CheckString(1)
	re := mustCompileRegex(l, l.CheckString(2))
	result := l.NewTable()
	for i, match := range re.FindAllString(text, -1) {
		result.RawSetInt(i+1, lua.LString(match))
	}
	l.Push(result)
	return 1
}

// luaRegexMatch 实现 pulse.regex.match(s, pat)，返回 { 整体, 捕获1, ... }，无匹配返回 nil。
func luaRegexMatch(l *lua.LState) int {
	text := l.CheckString(1)
	re := mustCompileRegex(l, l.CheckString(2))
	groups := re.FindStringSubmatch(text)
	if groups == nil {
		l.Push(lua.LNil)
		return 1
	}
	result := l.NewTable()
	for i, group := range groups {
		result.RawSetInt(i+1, lua.LString(group))
	}
	l.Push(result)
	return 1
}

// luaRegexReplace 实现 pulse.regex.replace(s, pat, repl)，repl 中的 $1、$2 引用捕获组。
func luaRegexReplace(l *lua.LState) int {
	text := l.CheckString(1)
	re := mustCompileRegex(l, l.CheckString(2))
	l.Push(lua.LString(re.ReplaceAllString(text, l.CheckString(3))))
	return 1
}
