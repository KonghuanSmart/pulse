package luaexec

import (
	lua "github.com/yuin/gopher-lua"
)

// sandboxLibs 是脚本可用的标准库。base 必须先于其他库加载，其余库之间没有相互依赖。
// io、debug、channel、package 不加载：文件与命令统一走 pulse.fs / pulse.exec.run，
// 模块化这一轮不做。
var sandboxLibs = []struct {
	name string
	open lua.LGFunction
}{
	{lua.BaseLibName, lua.OpenBase},
	{lua.TabLibName, lua.OpenTable},
	{lua.StringLibName, lua.OpenString},
	{lua.MathLibName, lua.OpenMath},
	{lua.CoroutineLibName, lua.OpenCoroutine},
	{lua.OsLibName, lua.OpenOs},
}

// blockedBaseFuncs 是 base 库中能读写任意文件、或绕过白名单取到未加载库的函数，
// 置空后只能靠 pulse.fs 访问文件。
var blockedBaseFuncs = []string{"dofile", "loadfile", "require", "module"}

// blockedOsFuncs 是 os 库中会执行命令、读写文件、操作环境变量或改变进程全局状态的函数。
// 保留 time、date、difftime、clock 四个纯查询函数。
var blockedOsFuncs = []string{
	"execute",
	"exit",
	"getenv",
	"remove",
	"rename",
	"setenv",
	"setlocale",
	"tmpname",
}

// openSandboxLibs 按白名单加载标准库，再把白名单内的危险函数置空。
// 先整体加载再置空，是为了复用 gopher-lua 内置实现（例如 os.date 的格式化、os.time 的时区处理）。
func openSandboxLibs(l *lua.LState) {
	for _, lib := range sandboxLibs {
		l.Push(l.NewFunction(lib.open))
		l.Push(lua.LString(lib.name))
		l.Call(1, 0)
	}
	for _, name := range blockedBaseFuncs {
		l.SetGlobal(name, lua.LNil)
	}
	osTable := l.GetGlobal(lua.OsLibName).(*lua.LTable)
	for _, name := range blockedOsFuncs {
		osTable.RawSetString(name, lua.LNil)
	}
}
