package luaexec

import (
	"context"
	"strings"
	"testing"
)

func runLifecyclePhase(t *testing.T, m *Manager, path, taskID, runID, phase string) (Result, []string) {
	t.Helper()
	lines := make([]string, 0, 8)
	res := m.Run(context.Background(), Request{
		TaskID:     taskID,
		ScriptPath: path,
		RunID:      runID,
		Phase:      phase,
		OnLine: func(stream, line string) {
			lines = append(lines, stream+" "+line)
		},
	})
	return res, lines
}

func TestLifecycleSetupAndRunHooks(t *testing.T) {
	dir := t.TempDir()
	source := `-- @setup
pulse.log("top", pulse.phase())
pulse.setup(function()
  pulse.log("setup", pulse.phase())
end)
pulse.run(function()
  pulse.log("run", pulse.phase())
end)
`
	path := writeScript(t, dir, "lifecycle.lua", source)
	manager := NewManager(dir, nil)

	res, lines := runLifecyclePhase(t, manager, path, "life", "r-setup", PhaseSetup)
	if res.Status != StatusOK {
		t.Fatalf("配置阶段状态 %s，错误 %s", res.Status, res.Error)
	}
	want := []string{"out top setup", "out setup setup"}
	if len(lines) != len(want) || lines[0] != want[0] || lines[1] != want[1] {
		t.Fatalf("配置阶段日志 = %v，期望 %v", lines, want)
	}

	res, lines = runLifecyclePhase(t, manager, path, "life", "r-run", PhaseRun)
	if res.Status != StatusOK {
		t.Fatalf("运行阶段状态 %s，错误 %s", res.Status, res.Error)
	}
	want = []string{"out top run", "out run run"}
	if len(lines) != len(want) || lines[0] != want[0] || lines[1] != want[1] {
		t.Fatalf("运行阶段日志 = %v，期望 %v", lines, want)
	}

	res, lines = runLifecyclePhase(t, manager, path, "life", "r-default", "")
	if res.Status != StatusOK {
		t.Fatalf("未指定阶段状态 %s，错误 %s", res.Status, res.Error)
	}
	if len(lines) != len(want) || lines[1] != want[1] {
		t.Fatalf("未指定阶段应按运行阶段执行，日志 = %v", lines)
	}
}

func TestLifecycleMissingHookFails(t *testing.T) {
	cases := []struct {
		name   string
		source string
		phase  string
		want   string
	}{
		{
			name:   "缺少配置回调",
			source: "-- @setup\npulse.run(function() pulse.log(\"run\") end)\n",
			phase:  PhaseSetup,
			want:   "未注册配置回调",
		},
		{
			name:   "缺少运行回调",
			source: "-- @setup\npulse.setup(function() pulse.log(\"setup\") end)\n",
			phase:  PhaseRun,
			want:   "未注册运行回调",
		},
		{
			name:   "重复注册配置回调",
			source: "-- @setup\npulse.setup(function() end)\npulse.setup(function() end)\n",
			phase:  PhaseSetup,
			want:   "重复注册",
		},
		{
			name:   "重复注册运行回调",
			source: "-- @setup\npulse.run(function() end)\npulse.run(function() end)\n",
			phase:  PhaseRun,
			want:   "重复注册",
		},
		{
			name:   "回调不是函数",
			source: "-- @setup\npulse.setup(\"not function\")\n",
			phase:  PhaseSetup,
			want:   "需要传入函数",
		},
		{
			name:   "运行回调不是函数",
			source: "-- @setup\npulse.run(123)\n",
			phase:  PhaseRun,
			want:   "需要传入函数",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := writeScript(t, dir, "bad.lua", tc.source)
			res, _ := runLifecyclePhase(t, NewManager(dir, nil), path, "bad", "r-bad", tc.phase)
			if res.Status != StatusFailed {
				t.Fatalf("状态 = %s，期望 %s", res.Status, StatusFailed)
			}
			if !strings.Contains(res.Error, tc.want) {
				t.Fatalf("错误信息 %q 未包含 %q", res.Error, tc.want)
			}
		})
	}
}

func TestLifecycleOldScriptBehavior(t *testing.T) {
	dir := t.TempDir()
	manager := NewManager(dir, nil)

	plain := writeScript(t, dir, "plain.lua", `pulse.log("plain", pulse.phase())`)
	res, lines := runLifecyclePhase(t, manager, plain, "old", "r-old-run", PhaseRun)
	if res.Status != StatusOK {
		t.Fatalf("旧脚本运行阶段应正常执行，状态 %s，错误 %s", res.Status, res.Error)
	}
	if len(lines) != 1 || lines[0] != "out plain run" {
		t.Fatalf("旧脚本日志 = %v，期望运行阶段顶层执行", lines)
	}

	res, lines = runLifecyclePhase(t, manager, plain, "old", "r-old-setup", PhaseSetup)
	if res.Status != StatusFailed {
		t.Fatalf("旧脚本配置阶段应失败，状态 %s", res.Status)
	}
	if !strings.Contains(res.Error, "-- @setup") {
		t.Fatalf("错误信息 %q 应提示声明 -- @setup", res.Error)
	}
	if len(lines) != 0 {
		t.Fatalf("旧脚本配置阶段不应执行脚本，实际日志 %v", lines)
	}

	for _, call := range []string{
		"pulse.setup(function() end)\n",
		"pulse.run(function() end)\n",
	} {
		path := writeScript(t, dir, "old-hook.lua", call)
		res, _ := runLifecyclePhase(t, manager, path, "old", "r-old-hook", PhaseRun)
		if res.Status != StatusFailed {
			t.Fatalf("旧脚本调用 %q 应失败，状态 %s", call, res.Status)
		}
		if !strings.Contains(res.Error, "-- @setup") || !strings.Contains(res.Error, "双钩子") {
			t.Fatalf("错误信息 %q 应提示添加 -- @setup 并改用双钩子结构", res.Error)
		}
	}
}
