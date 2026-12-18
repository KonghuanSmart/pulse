package luaexec

import lua "github.com/yuin/gopher-lua"

// 运行阶段取值：普通运行是 run，配置阶段是 setup。
const (
	PhaseSetup = "setup"
	PhaseRun   = "run"
)

// normalizePhase 把未指定的阶段归到 run，其余未知值也按 run 处理。
func normalizePhase(phase string) string {
	if phase == PhaseSetup {
		return PhaseSetup
	}
	return PhaseRun
}

// luaSetup 实现 pulse.setup(fn)：注册配置阶段回调。
func (rt *taskRuntime) luaSetup(l *lua.LState) int {
	rt.registerHook(l, PhaseSetup)
	return 0
}

// luaRun 实现 pulse.run(fn)：注册运行阶段回调。
func (rt *taskRuntime) luaRun(l *lua.LState) int {
	rt.registerHook(l, PhaseRun)
	return 0
}

// registerHook 校验并登记阶段回调：必须是函数、不能重复注册，
// 旧脚本（头部没有 -- @setup）调用时提示改用双钩子结构。
func (rt *taskRuntime) registerHook(l *lua.LState, phase string) {
	name := "pulse.setup"
	if phase == PhaseRun {
		name = "pulse.run"
	}
	if !rt.hasSetup {
		l.RaiseError("%s 需要在脚本头部声明 -- @setup 并改用双钩子结构：顶层定义函数，再用 pulse.setup 注册配置回调、pulse.run 注册运行回调", name)
		return
	}
	fn, ok := l.Get(1).(*lua.LFunction)
	if !ok {
		l.RaiseError("%s 需要传入函数，例如 %s(function() ... end)", name, name)
		return
	}
	var target **lua.LFunction
	var label string
	if phase == PhaseSetup {
		target, label = &rt.setupFn, "配置"
	} else {
		target, label = &rt.runFn, "运行"
	}
	if *target != nil {
		l.RaiseError("%s 重复注册：每个脚本只能注册一个%s回调", name, label)
		return
	}
	*target = fn
}

// luaPhase 实现 pulse.phase()：返回当前阶段 "setup" 或 "run"。
func (rt *taskRuntime) luaPhase(l *lua.LState) int {
	phase := PhaseRun
	if rt.current != nil && rt.current.phase != "" {
		phase = rt.current.phase
	}
	l.Push(lua.LString(phase))
	return 1
}
