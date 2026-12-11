package luaexec

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// secretFileOf 读回任务凭据文件并解析成「键 → base64 密文」。
func secretFileOf(t *testing.T, dir, taskID string) (string, map[string]string) {
	t.Helper()
	path := filepath.Join(dir, secretDirName, taskID+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取凭据文件 %s 失败: %v", path, err)
	}
	values := make(map[string]string, 4)
	if err := json.Unmarshal(raw, &values); err != nil {
		t.Fatalf("凭据文件 %s 不是合法 JSON: %v（内容 %s）", path, err, raw)
	}
	return string(raw), values
}

func TestSecretRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := writeScript(t, dir, "secret_set.lua", `
pulse.secret.set("token", "plain-token-value")
pulse.log(tostring(pulse.secret.get("token")))
pulse.log(tostring(pulse.secret.get("missing")))
`)
	res, lines := runLua(t, NewManager(dir, nil), path, "secret-task", 0)
	if res.Status != StatusOK {
		t.Fatalf("写入状态 %s，错误 %s", res.Status, res.Error)
	}
	want := []string{"out plain-token-value", "out nil"}
	if len(lines) != len(want) {
		t.Fatalf("日志行 = %v，期望 %v", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Errorf("第 %d 行 = %q，期望 %q", i+1, lines[i], want[i])
		}
	}

	raw, values := secretFileOf(t, dir, "secret-task")
	if strings.Contains(raw, "plain-token-value") {
		t.Errorf("凭据文件里不应出现明文 value，实际 %s", raw)
	}
	if encoded, ok := values["token"]; !ok || encoded == "" {
		t.Fatalf("凭据文件里应有一个 token 键，实际 %v", values)
	}
	if _, ok := values["missing"]; ok {
		t.Errorf("只读缺失键不应写进文件，实际 %v", values)
	}

	key, err := os.ReadFile(filepath.Join(dir, masterKeyFileName))
	if err != nil {
		t.Fatalf("读取主密钥失败: %v", err)
	}
	if len(key) != masterKeyBytes {
		t.Errorf("主密钥长度 = %d，期望 %d", len(key), masterKeyBytes)
	}

	// 新的 Manager 等价于面板重启后重新加载：主密钥从磁盘读回。
	getPath := writeScript(t, dir, "secret_get.lua", `pulse.log(tostring(pulse.secret.get("token")))`)
	res, lines = runLua(t, NewManager(dir, nil), getPath, "secret-task", 0)
	if res.Status != StatusOK {
		t.Fatalf("重读状态 %s，错误 %s", res.Status, res.Error)
	}
	if len(lines) != 1 || lines[0] != "out plain-token-value" {
		t.Fatalf("重启后日志行 = %v，期望读回原值", lines)
	}
}

func TestSecretOverwrite(t *testing.T) {
	dir := t.TempDir()
	path := writeScript(t, dir, "secret_overwrite.lua", `
pulse.secret.set("token", "v1")
pulse.secret.set("token", "v2")
pulse.log(pulse.secret.get("token"))
`)
	res, lines := runLua(t, NewManager(dir, nil), path, "secret-task", 0)
	if res.Status != StatusOK {
		t.Fatalf("状态 %s，错误 %s", res.Status, res.Error)
	}
	if len(lines) != 1 || lines[0] != "out v2" {
		t.Fatalf("覆盖写后日志行 = %v，期望 v2", lines)
	}
	raw, values := secretFileOf(t, dir, "secret-task")
	if len(values) != 1 {
		t.Errorf("覆盖写不应留下多份记录，实际 %v", values)
	}
	if strings.Contains(raw, "v1") || strings.Contains(raw, "v2") {
		t.Errorf("凭据文件里不应出现明文 value，实际 %s", raw)
	}
}

func TestSecretDel(t *testing.T) {
	dir := t.TempDir()
	path := writeScript(t, dir, "secret_del.lua", `
pulse.secret.set("token", "v1")
pulse.secret.set("other", "v2")
pulse.secret.del("token")
pulse.log(tostring(pulse.secret.get("token")))
pulse.secret.del("token")
pulse.secret.del("never")
pulse.log(tostring(pulse.secret.get("other")))
`)
	res, lines := runLua(t, NewManager(dir, nil), path, "secret-task", 0)
	if res.Status != StatusOK {
		t.Fatalf("状态 %s，错误 %s", res.Status, res.Error)
	}
	want := []string{"out nil", "out v2"}
	if len(lines) != len(want) {
		t.Fatalf("日志行 = %v，期望 %v", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Errorf("第 %d 行 = %q，期望 %q", i+1, lines[i], want[i])
		}
	}
	_, values := secretFileOf(t, dir, "secret-task")
	if _, ok := values["token"]; ok {
		t.Errorf("删除后文件里不应还有 token，实际 %v", values)
	}
}

func TestSecretDecryptFailureAfterKeyRotation(t *testing.T) {
	dir := t.TempDir()
	setPath := writeScript(t, dir, "secret_set.lua", `pulse.secret.set("token", "v1")`)
	res, _ := runLua(t, NewManager(dir, nil), setPath, "secret-task", 0)
	if res.Status != StatusOK {
		t.Fatalf("写入状态 %s，错误 %s", res.Status, res.Error)
	}

	keyPath := filepath.Join(dir, masterKeyFileName)
	original, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("读取主密钥失败: %v", err)
	}
	replacement := make([]byte, masterKeyBytes)
	for i := range replacement {
		replacement[i] = original[i] ^ 0xff
	}
	if err := os.WriteFile(keyPath, replacement, 0o600); err != nil {
		t.Fatalf("替换主密钥失败: %v", err)
	}

	getPath := writeScript(t, dir, "secret_get.lua", `pulse.secret.get("token")`)
	res, _ = runLua(t, NewManager(dir, nil), getPath, "secret-task", 0)
	if res.Status != StatusFailed {
		t.Fatalf("主密钥换了之后应报错，状态 = %s，错误 %q", res.Status, res.Error)
	}
	for _, want := range []string{"无法解密", "重新登录", "重新保存"} {
		if !strings.Contains(res.Error, want) {
			t.Errorf("错误信息 %q 未包含 %q", res.Error, want)
		}
	}

	// 解不开不等于文件坏了：换回原密钥后同一个凭据文件仍能读回。
	if err := os.WriteFile(keyPath, original, 0o600); err != nil {
		t.Fatalf("恢复主密钥失败: %v", err)
	}
	res, lines := runLua(t, NewManager(dir, nil), writeScript(t, dir, "secret_get_ok.lua", `pulse.log(tostring(pulse.secret.get("token")))`), "secret-task", 0)
	if res.Status != StatusOK {
		t.Fatalf("恢复主密钥后应能解密，状态 %s，错误 %s", res.Status, res.Error)
	}
	if len(lines) != 1 || lines[0] != "out v1" {
		t.Fatalf("恢复主密钥后日志行 = %v，期望读回 v1", lines)
	}
}

func TestSecretMasterKeyLengthWrong(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, masterKeyFileName), []byte("short"), 0o600); err != nil {
		t.Fatalf("写入长度不对的主密钥失败: %v", err)
	}
	path := writeScript(t, dir, "secret_get.lua", `pulse.secret.get("token")`)
	res, _ := runLua(t, NewManager(dir, nil), path, "secret-task", 0)
	if res.Status != StatusFailed {
		t.Fatalf("主密钥长度不对应报错，状态 = %s", res.Status)
	}
	if !strings.Contains(res.Error, "长度不对") || !strings.Contains(res.Error, "5") {
		t.Errorf("错误信息 %q 应说明主密钥长度不对并给出实际字节数", res.Error)
	}
}

func TestSecretLimits(t *testing.T) {
	cases := []struct {
		name   string
		source string
		want   string
	}{
		{
			name:   "key 为空",
			source: `pulse.secret.set("", "v")`,
			want:   "不能为空",
		},
		{
			name:   "key 超过 256 字节",
			source: fmt.Sprintf(`pulse.secret.set(string.rep("k", %d), "v")`, maxSecretKeyBytes+1),
			want:   fmt.Sprintf("%d 字节（实际 %d 字节）", maxSecretKeyBytes, maxSecretKeyBytes+1),
		},
		{
			name:   "value 超过 64 KiB",
			source: fmt.Sprintf(`pulse.secret.set("token", string.rep("v", %d))`, maxSecretValueBytes+1),
			want:   fmt.Sprintf("%d 字节（实际 %d 字节）", maxSecretValueBytes, maxSecretValueBytes+1),
		},
		{
			name:   "get 的 key 超过 256 字节",
			source: fmt.Sprintf(`pulse.secret.get(string.rep("k", %d))`, maxSecretKeyBytes+1),
			want:   "超过 256 字节",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := writeScript(t, dir, "secret_bad.lua", tc.source)
			res, _ := runLua(t, NewManager(dir, nil), path, "secret-task", 0)
			if res.Status != StatusFailed {
				t.Fatalf("状态 = %s，期望 %s", res.Status, StatusFailed)
			}
			if !strings.Contains(res.Error, tc.want) {
				t.Errorf("错误信息 %q 未包含 %q", res.Error, tc.want)
			}
			if _, err := os.Stat(filepath.Join(dir, secretDirName, "secret-task.json")); err == nil {
				t.Errorf("校验失败时不应写凭据文件")
			}
		})
	}
}
