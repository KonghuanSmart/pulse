package luaexec

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	lua "github.com/yuin/gopher-lua"
)

// 凭据存储的落盘布局：主密钥是 <dataDir>/app.key（32 字节随机密钥），
// 每个任务一份 <dataDir>/secrets/<task-id>.json，外层是 { "<key>": "<base64(nonce|密文|tag)>" }。
const (
	masterKeyFileName   = "app.key"
	secretDirName       = "secrets"
	masterKeyBytes      = 32
	maxSecretKeyBytes   = 256
	maxSecretValueBytes = 64 * 1024
)

// secretMu 串行化进程内的凭据读写：多个任务可能同时运行，主密钥只生成一次，
// 任务自己的凭据文件也不需要并发写。跨进程不做协调。
var secretMu sync.Mutex

// secretFilePath 返回任务的凭据文件路径。
func (rt *taskRuntime) secretFilePath() string {
	return filepath.Join(rt.mgr.dataDir, secretDirName, safeSegment(rt.taskID)+".json")
}

// masterKey 读取主密钥，不存在时生成 32 字节随机密钥并以 0600 落盘。
func masterKey(dataDir string) ([]byte, error) {
	path := filepath.Join(dataDir, masterKeyFileName)
	raw, err := os.ReadFile(path)
	if err == nil {
		if len(raw) != masterKeyBytes {
			return nil, fmt.Errorf("主密钥 %s 长度不对：期望 %d 字节，实际 %d 字节（不要手工改这个文件，否则已保存的凭据全部无法解密）", path, masterKeyBytes, len(raw))
		}
		return raw, nil
	}
	if !os.IsNotExist(err) {
		return nil, fmt.Errorf("读取主密钥 %s 失败: %w", path, err)
	}
	key := make([]byte, masterKeyBytes)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("生成主密钥失败: %w", err)
	}
	if err := os.WriteFile(path, key, 0o600); err != nil {
		return nil, fmt.Errorf("写入主密钥 %s 失败: %w", path, err)
	}
	return key, nil
}

// secretGCM 用主密钥建立 AES-256-GCM。
func secretGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("初始化 AES 失败: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("初始化 GCM 失败: %w", err)
	}
	return gcm, nil
}

// sealSecret 把明文加密成 base64(nonce|密文|tag)。
func sealSecret(key []byte, plaintext []byte) (string, error) {
	gcm, err := secretGCM(key)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("生成 GCM nonce 失败: %w", err)
	}
	return base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, plaintext, nil)), nil
}

// SealWithMasterKey 用数据目录的主密钥加密明文，返回 base64(nonce|密文|tag)。
// 与 pulse.secret 使用同一把 app.key，供面板自身的敏感配置复用。
func SealWithMasterKey(dataDir string, plaintext []byte) (string, error) {
	secretMu.Lock()
	defer secretMu.Unlock()
	key, err := masterKey(dataDir)
	if err != nil {
		return "", err
	}
	return sealSecret(key, plaintext)
}

// OpenWithMasterKey 用数据目录的主密钥解开 SealWithMasterKey 的产物。
func OpenWithMasterKey(dataDir, encoded string) (string, error) {
	secretMu.Lock()
	defer secretMu.Unlock()
	key, err := masterKey(dataDir)
	if err != nil {
		return "", err
	}
	return openSecret(key, encoded)
}

// openSecret 解出明文；密钥换了或文件内容被改动都会失败。
func openSecret(key []byte, encoded string) (string, error) {
	gcm, err := secretGCM(key)
	if err != nil {
		return "", err
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("密文不是合法的 base64: %w", err)
	}
	nonceSize := gcm.NonceSize()
	if len(raw) < nonceSize {
		return "", fmt.Errorf("密文只有 %d 字节，短于 nonce 的 %d 字节", len(raw), nonceSize)
	}
	plain, err := gcm.Open(nil, raw[:nonceSize], raw[nonceSize:], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// loadSecrets 读任务的凭据文件；文件不存在时返回空表。
func loadSecrets(path string) (map[string]string, error) {
	values := make(map[string]string, 8)
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return values, nil
		}
		return nil, fmt.Errorf("读取凭据文件 %s 失败: %w", path, err)
	}
	if len(raw) == 0 {
		return values, nil
	}
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, fmt.Errorf("解析凭据文件 %s 失败: %w", path, err)
	}
	return values, nil
}

// saveSecrets 写任务的凭据文件：临时文件 + rename，与其他落盘方式一致。
func saveSecrets(path string, values map[string]string) error {
	raw, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化凭据失败: %w", err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建目录 %s 失败: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("创建临时文件失败: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("写入临时文件 %s 失败: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("关闭临时文件 %s 失败: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("替换 %s 失败: %w", path, err)
	}
	return nil
}

// checkSecretKey 校验凭据的键：非空且不超过上限。
func checkSecretKey(call, key string) error {
	if key == "" {
		return fmt.Errorf("%s 的 key 不能为空", call)
	}
	if len(key) > maxSecretKeyBytes {
		return fmt.Errorf("%s 的 key 超过 %d 字节（实际 %d 字节）", call, maxSecretKeyBytes, len(key))
	}
	return nil
}

// luaSecretSet 实现 pulse.secret.set(key, value)，写入即落盘。
func (rt *taskRuntime) luaSecretSet(l *lua.LState) int {
	key := l.CheckString(1)
	value := l.CheckString(2)
	if err := checkSecretKey("pulse.secret.set", key); err != nil {
		l.RaiseError("%s", err)
		return 0
	}
	if len(value) > maxSecretValueBytes {
		l.RaiseError("pulse.secret.set 的 value 超过 %d 字节（实际 %d 字节）", maxSecretValueBytes, len(value))
		return 0
	}

	secretMu.Lock()
	defer secretMu.Unlock()

	master, err := masterKey(rt.mgr.dataDir)
	if err != nil {
		l.RaiseError("保存凭据 %q 失败: %s", key, err)
		return 0
	}
	encoded, err := sealSecret(master, []byte(value))
	if err != nil {
		l.RaiseError("保存凭据 %q 失败: %s", key, err)
		return 0
	}
	path := rt.secretFilePath()
	values, err := loadSecrets(path)
	if err != nil {
		l.RaiseError("保存凭据 %q 失败: %s", key, err)
		return 0
	}
	values[key] = encoded
	if err := saveSecrets(path, values); err != nil {
		l.RaiseError("保存凭据 %q 失败: %s", key, err)
		return 0
	}
	return 0
}

// luaSecretGet 实现 pulse.secret.get(key)，键不存在时返回 nil，解不开时 error()。
func (rt *taskRuntime) luaSecretGet(l *lua.LState) int {
	key := l.CheckString(1)
	if err := checkSecretKey("pulse.secret.get", key); err != nil {
		l.RaiseError("%s", err)
		return 0
	}

	secretMu.Lock()
	defer secretMu.Unlock()

	master, err := masterKey(rt.mgr.dataDir)
	if err != nil {
		l.RaiseError("读取凭据 %q 失败: %s", key, err)
		return 0
	}
	values, err := loadSecrets(rt.secretFilePath())
	if err != nil {
		l.RaiseError("读取凭据 %q 失败: %s", key, err)
		return 0
	}
	encoded, ok := values[key]
	if !ok {
		l.Push(lua.LNil)
		return 1
	}
	plain, err := openSecret(master, encoded)
	if err != nil {
		l.RaiseError("凭据 %q 无法解密，请重新登录或删除后重新保存（pulse.secret.del(%q)；原因: %s）", key, key, err)
		return 0
	}
	l.Push(lua.LString(plain))
	return 1
}

// luaSecretDel 实现 pulse.secret.del(key)，键本来不存在时视为成功。
func (rt *taskRuntime) luaSecretDel(l *lua.LState) int {
	key := l.CheckString(1)
	if err := checkSecretKey("pulse.secret.del", key); err != nil {
		l.RaiseError("%s", err)
		return 0
	}

	secretMu.Lock()
	defer secretMu.Unlock()

	path := rt.secretFilePath()
	values, err := loadSecrets(path)
	if err != nil {
		l.RaiseError("删除凭据 %q 失败: %s", key, err)
		return 0
	}
	if _, ok := values[key]; !ok {
		return 0
	}
	delete(values, key)
	if err := saveSecrets(path, values); err != nil {
		l.RaiseError("删除凭据 %q 失败: %s", key, err)
		return 0
	}
	return 0
}
