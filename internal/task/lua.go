package task

import (
	"fmt"
	"time"

	"pulse/internal/luaexec"
)

// ProbeLua 解析 .lua 任务头部注释里的元数据，产出与 Probe 对齐的探测结果。
// 与 exe 一样，解析失败只标记任务不可用，不丢弃注册记录。
func ProbeLua(path string) (ProbeResult, error) {
	if !PathExists(path) {
		return ProbeResult{}, fmt.Errorf("任务 %s 不存在或不是文件", path)
	}

	start := time.Now()
	meta, err := luaexec.ParseMetaFile(path)
	if err != nil {
		return ProbeResult{}, err
	}
	describe, err := describeFromLuaMeta(path, meta)
	if err != nil {
		return ProbeResult{}, err
	}
	return ProbeResult{Describe: describe, Hash: describe.Hash(), Duration: time.Since(start)}, nil
}

// describeFromLuaMeta 把 Lua 头部元数据转成注册表使用的 describe。
// Lua 任务在面板进程内一次跑完，没有 exec/serve 之分，因此固定为 exec。
func describeFromLuaMeta(path string, meta luaexec.Meta) (Describe, error) {
	describe := Describe{
		Protocol:   ProtocolVersion,
		Name:       meta.Name,
		Desc:       meta.Desc,
		Cron:       meta.Cron,
		TimeoutSec: meta.TimeoutSec,
		Mode:       ModeExec,
		Params:     make([]Param, 0, len(meta.Params)),
	}
	for _, param := range meta.Params {
		describe.Params = append(describe.Params, Param{
			Key:      param.Key,
			Label:    param.Label,
			Type:     param.Type,
			Required: param.Required,
			Default:  param.Default,
			Secret:   param.Secret,
			Options:  param.Options,
		})
	}
	if err := describe.Validate(); err != nil {
		return Describe{}, fmt.Errorf("Lua 任务 %s 的元数据不合规: %w", path, err)
	}
	return describe, nil
}
