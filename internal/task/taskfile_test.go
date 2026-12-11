package task

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTaskFileRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), SpecFileName)
	enabled := false
	want := File{
		ID: "t-1a2b3c",
		Spec: Spec{
			Name:       "每日签到",
			Desc:       "请求示例站点",
			Cron:       "0 1 0 * * *",
			TimeoutSec: 300,
			Params: []Param{
				{Key: "token", Label: "Cookie", Type: ParamText, Required: true, Secret: true},
				{Key: "retry", Label: "重试次数", Type: ParamNumber, Default: "3"},
				{Key: "mode", Label: "模式", Type: ParamSelect, Default: "fast", Options: []string{"fast", "slow"}},
			},
		},
		Enabled: &enabled,
		Values:  map[string]string{"token": "abc"},
	}
	if err := WriteTaskFile(path, want); err != nil {
		t.Fatalf("写入 task.json 失败: %v", err)
	}
	got, err := ReadTaskFile(path)
	if err != nil {
		t.Fatalf("读取 task.json 失败: %v", err)
	}
	if got.ID != want.ID || got.Spec.Name != want.Spec.Name || got.Spec.Cron != want.Spec.Cron {
		t.Fatalf("读回的内容不一致: %+v", got)
	}
	if got.Spec.TimeoutSec != want.Spec.TimeoutSec || len(got.Spec.Params) != len(want.Spec.Params) {
		t.Fatalf("读回的任务声明不一致: %+v", got.Spec)
	}
	if got.EnabledValue() {
		t.Errorf("enabled=false 读回后不应是启用状态")
	}
	if got.Values["token"] != "abc" {
		t.Errorf("参数值丢失: %+v", got.Values)
	}
}

func TestTaskFileEnabledDefaultsTrue(t *testing.T) {
	raw := []byte(`{"id":"t-1a2b3c","name":"x","cron":"0 1 0 * * *"}`)
	file, err := ParseTaskFile(SpecFileName, raw)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if !file.EnabledValue() {
		t.Errorf("未声明 enabled 时应视为启用")
	}
}

func TestTaskFileValidate(t *testing.T) {
	valid := func() File {
		enabled := true
		return File{
			ID:      "t-1a2b3c",
			Spec:    Spec{Name: "签到", Cron: "0 1 0 * * *"},
			Enabled: &enabled,
		}
	}

	cases := []struct {
		name string
		file File
		want string
	}{
		{"合法", valid(), ""},
		{"缺少 id", func() File { f := valid(); f.ID = ""; return f }(), "缺少 id"},
		{"id 格式不对", func() File { f := valid(); f.ID = "abc"; return f }(), "格式"},
		{"id 含非十六进制", func() File { f := valid(); f.ID = "t-xyzwvu"; return f }(), "格式"},
		{"缺少 name", func() File { f := valid(); f.Name = ""; return f }(), "name 长度"},
		{"name 过长", func() File { f := valid(); f.Name = strings.Repeat("名", 65); return f }(), "name 长度"},
		{"缺少 cron", func() File { f := valid(); f.Cron = ""; return f }(), "cron"},
		{"非法 cron", func() File { f := valid(); f.Cron = "每分钟"; return f }(), "cron"},
		{"永不触发的 cron", func() File { f := valid(); f.Cron = "0 0 0 30 2 *"; return f }(), "永远不会触发"},
		{"timeout 为负", func() File { f := valid(); f.TimeoutSec = -1; return f }(), "timeout_sec"},
		{"select 缺 options", func() File {
			f := valid()
			f.Params = []Param{{Key: "mode", Type: ParamSelect}}
			return f
		}(), "options"},
		{"参数类型非法", func() File {
			f := valid()
			f.Params = []Param{{Key: "n", Type: "date"}}
			return f
		}(), "只允许"},
		{"参数 key 重复", func() File {
			f := valid()
			f.Params = []Param{{Key: "a", Type: ParamText}, {Key: "a", Type: ParamText}}
			return f
		}(), "重复声明"},
		{"text 带 options", func() File {
			f := valid()
			f.Params = []Param{{Key: "a", Type: ParamText, Options: []string{"x"}}}
			return f
		}(), "不支持 options"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.file.Validate()
			if c.want == "" {
				if err != nil {
					t.Fatalf("期望通过，实际报错: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("期望报错包含 %q，实际通过", c.want)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("错误 %q 不含 %q", err.Error(), c.want)
			}
		})
	}
}

func TestValidateValues(t *testing.T) {
	spec := Spec{Params: []Param{
		{Key: "token", Label: "Cookie", Type: ParamText, Required: true},
		{Key: "retry", Label: "重试次数", Type: ParamNumber, Default: "3"},
		{Key: "flaky", Label: "开关", Type: ParamBool},
		{Key: "mode", Label: "模式", Type: ParamSelect, Default: "fast", Options: []string{"fast", "slow"}},
	}}

	got, err := ValidateValues(spec, map[string]string{"token": "abc"})
	if err != nil {
		t.Fatalf("校验失败: %v", err)
	}
	if got["retry"] != "3" || got["mode"] != "fast" || got["token"] != "abc" {
		t.Fatalf("默认值没有填上: %+v", got)
	}

	if _, err := ValidateValues(spec, nil); err == nil || !strings.Contains(err.Error(), "必填") {
		t.Fatalf("必填参数缺失时应报错，实际 %v", err)
	}
	if _, err := ValidateValues(spec, map[string]string{"token": "a", "retry": "很多"}); err == nil {
		t.Fatalf("数字参数非法时应报错")
	}
	if _, err := ValidateValues(spec, map[string]string{"token": "a", "flaky": "maybe"}); err == nil {
		t.Fatalf("布尔参数非法时应报错")
	}
	if _, err := ValidateValues(spec, map[string]string{"token": "a", "mode": "turbo"}); err == nil {
		t.Fatalf("选项外取值时应报错")
	}
}

func TestNewID(t *testing.T) {
	taken := map[string]bool{}
	id, err := NewID(func(v string) bool { return taken[v] })
	if err != nil {
		t.Fatalf("生成 ID 失败: %v", err)
	}
	if err := ValidateID(id); err != nil {
		t.Fatalf("生成的 ID 不合规: %v", err)
	}
	taken[id] = true
	next, err := NewID(func(v string) bool { return taken[v] })
	if err != nil {
		t.Fatalf("生成第二个 ID 失败: %v", err)
	}
	if next == id {
		t.Fatalf("与已有 ID 冲突时应该换一个")
	}
}

func TestReadTaskFileMissing(t *testing.T) {
	_, err := ReadTaskFile(filepath.Join(t.TempDir(), SpecFileName))
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("文件不存在时应返回 NotExist，实际 %v", err)
	}
}
