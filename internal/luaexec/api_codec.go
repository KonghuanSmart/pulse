package luaexec

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"math/big"
	"net/url"
	"slices"
	"strings"
	"time"

	lua "github.com/yuin/gopher-lua"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

// luaJSONEncode 实现 pulse.json.encode(v [, pretty])。
func (rt *taskRuntime) luaJSONEncode(l *lua.LState) int {
	value := luaToGo(l.Get(1))
	pretty := false
	if l.GetTop() >= 2 {
		pretty = lua.LVAsBool(l.Get(2))
	}
	var (
		raw []byte
		err error
	)
	if pretty {
		raw, err = json.MarshalIndent(value, "", "  ")
	} else {
		raw, err = json.Marshal(value)
	}
	if err != nil {
		l.RaiseError("JSON 编码失败: %s", err)
		return 0
	}
	l.Push(lua.LString(string(raw)))
	return 1
}

// luaJSONDecode 实现 pulse.json.decode(s)。
func (rt *taskRuntime) luaJSONDecode(l *lua.LState) int {
	text := l.CheckString(1)
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		l.RaiseError("JSON 解析失败: %s", err)
		return 0
	}
	l.Push(goToLua(l, value))
	return 1
}

// luaToGo 把 Lua 值转成 json.Marshal 能处理的值。
// 键为 1..n 连续整数的表按数组编码，其余按对象编码；空表编码成 {}。
func luaToGo(v lua.LValue) any {
	switch val := v.(type) {
	case *lua.LNilType:
		return nil
	case lua.LBool:
		return bool(val)
	case lua.LNumber:
		return float64(val)
	case lua.LString:
		return string(val)
	case *lua.LTable:
		if isArrayTable(val) {
			items := make([]any, val.Len())
			for i := range items {
				items[i] = luaToGo(val.RawGetInt(i + 1))
			}
			return items
		}
		obj := make(map[string]any, val.Len())
		val.ForEach(func(k, item lua.LValue) {
			obj[k.String()] = luaToGo(item)
		})
		return obj
	default:
		return v.String()
	}
}

func isArrayTable(t *lua.LTable) bool {
	count := 0
	arrayLike := true
	t.ForEach(func(k, _ lua.LValue) {
		number, ok := k.(lua.LNumber)
		if !ok || float64(number) != math.Trunc(float64(number)) || number < 1 {
			arrayLike = false
			return
		}
		count++
	})
	return arrayLike && count > 0 && count == t.Len()
}

// goToLua 把 JSON 解析结果转成 Lua 值。
func goToLua(l *lua.LState, v any) lua.LValue {
	switch val := v.(type) {
	case nil:
		return lua.LNil
	case bool:
		return lua.LBool(val)
	case float64:
		return lua.LNumber(val)
	case json.Number:
		number, err := val.Float64()
		if err != nil {
			return lua.LString(string(val))
		}
		return lua.LNumber(number)
	case string:
		return lua.LString(val)
	case []any:
		tbl := l.NewTable()
		for i, item := range val {
			tbl.RawSetInt(i+1, goToLua(l, item))
		}
		return tbl
	case map[string]any:
		tbl := l.NewTable()
		for key, item := range val {
			tbl.RawSetString(key, goToLua(l, item))
		}
		return tbl
	default:
		return lua.LString(fmt.Sprint(val))
	}
}

// luaBase64Enc 实现 pulse.encode.base64_enc(s)。
func luaBase64Enc(l *lua.LState) int {
	l.Push(lua.LString(base64.StdEncoding.EncodeToString([]byte(l.CheckString(1)))))
	return 1
}

// luaBase64Dec 实现 pulse.encode.base64_dec(s)。
func luaBase64Dec(l *lua.LState) int {
	raw, err := base64.StdEncoding.DecodeString(l.CheckString(1))
	if err != nil {
		l.RaiseError("base64 解码失败: %s", err)
		return 0
	}
	l.Push(lua.LString(string(raw)))
	return 1
}

// luaHexEnc 实现 pulse.encode.hex_enc(s)。
func luaHexEnc(l *lua.LState) int {
	l.Push(lua.LString(hex.EncodeToString([]byte(l.CheckString(1)))))
	return 1
}

// luaHexDec 实现 pulse.encode.hex_dec(s)。
func luaHexDec(l *lua.LState) int {
	raw, err := hex.DecodeString(l.CheckString(1))
	if err != nil {
		l.RaiseError("hex 解码失败: %s", err)
		return 0
	}
	l.Push(lua.LString(string(raw)))
	return 1
}

// luaURLEnc 实现 pulse.encode.url_encode(s)。
func luaURLEnc(l *lua.LState) int {
	l.Push(lua.LString(url.QueryEscape(l.CheckString(1))))
	return 1
}

// luaURLDec 实现 pulse.encode.url_decode(s)。
func luaURLDec(l *lua.LState) int {
	decoded, err := url.QueryUnescape(l.CheckString(1))
	if err != nil {
		l.RaiseError("url 解码失败: %s", err)
		return 0
	}
	l.Push(lua.LString(decoded))
	return 1
}

// charsetUTF8 是转换的中间态编码名，不需要 charset 表里的解码器/编码器。
const charsetUTF8 = "utf-8"

// charsets 是 pulse.encode.iconv 支持的字符集，utf-8 映射为 nil 表示原样传递。
var charsets = map[string]encoding.Encoding{
	charsetUTF8: nil,
	"gbk":       simplifiedchinese.GBK,
	"gb18030":   simplifiedchinese.GB18030,
	"big5":      traditionalchinese.Big5,
}

// charsetFor 按名字查字符集，编码名大小写不敏感；未知编码报错时列出支持的名字。
func charsetFor(name string) (encoding.Encoding, error) {
	charset, ok := charsets[name]
	if !ok {
		return nil, fmt.Errorf("不支持的编码 %q，可用: %s", name, strings.Join(slices.Sorted(maps.Keys(charsets)), "、"))
	}
	return charset, nil
}

// luaIconv 实现 pulse.encode.iconv(s, from, to)，两端相同时原样返回。
func luaIconv(l *lua.LState) int {
	text := l.CheckString(1)
	from := strings.ToLower(l.CheckString(2))
	to := strings.ToLower(l.CheckString(3))

	source, err := charsetFor(from)
	if err != nil {
		l.RaiseError("%s", err)
		return 0
	}
	target, err := charsetFor(to)
	if err != nil {
		l.RaiseError("%s", err)
		return 0
	}
	if from == to {
		l.Push(lua.LString(text))
		return 1
	}

	raw := []byte(text)
	if source != nil {
		decoded, err := source.NewDecoder().Bytes(raw)
		if err != nil {
			l.RaiseError("按 %s 解码失败: %s", from, err)
			return 0
		}
		raw = decoded
	}
	if target != nil {
		encoded, err := target.NewEncoder().Bytes(raw)
		if err != nil {
			l.RaiseError("按 %s 编码失败: %s", to, err)
			return 0
		}
		raw = encoded
	}
	l.Push(lua.LString(string(raw)))
	return 1
}

// luaMD5 实现 pulse.crypto.md5(s)，返回小写十六进制。
func (rt *taskRuntime) luaMD5(l *lua.LState) int {
	sum := md5.Sum([]byte(l.CheckString(1)))
	l.Push(lua.LString(hex.EncodeToString(sum[:])))
	return 1
}

// luaSHA1 实现 pulse.crypto.sha1(s)，返回小写十六进制。
func (rt *taskRuntime) luaSHA1(l *lua.LState) int {
	sum := sha1.Sum([]byte(l.CheckString(1)))
	l.Push(lua.LString(hex.EncodeToString(sum[:])))
	return 1
}

// luaSHA256 实现 pulse.crypto.sha256(s)，返回小写十六进制。
func (rt *taskRuntime) luaSHA256(l *lua.LState) int {
	sum := sha256.Sum256([]byte(l.CheckString(1)))
	l.Push(lua.LString(hex.EncodeToString(sum[:])))
	return 1
}

// luaHMACSHA256 实现 pulse.crypto.hmac_sha256(s, key)，返回小写十六进制。
func (rt *taskRuntime) luaHMACSHA256(l *lua.LState) int {
	message := l.CheckString(1)
	key := l.CheckString(2)
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(message))
	l.Push(lua.LString(hex.EncodeToString(mac.Sum(nil))))
	return 1
}

// luaAESEncrypt 实现 pulse.crypto.aes_encrypt(plain, key_hex, iv_hex)，返回 base64 密文。
func (rt *taskRuntime) luaAESEncrypt(l *lua.LState) int {
	plain := l.CheckString(1)
	block, err := aesBlock(l, 2)
	if err != nil {
		l.RaiseError("%s", err)
		return 0
	}
	padded := pkcs7Pad([]byte(plain), block.BlockSize())
	ciphertext := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, aesIV(l, 3)).CryptBlocks(ciphertext, padded)
	l.Push(lua.LString(base64.StdEncoding.EncodeToString(ciphertext)))
	return 1
}

// luaAESDecrypt 实现 pulse.crypto.aes_decrypt(cipher_b64, key_hex, iv_hex)。
func (rt *taskRuntime) luaAESDecrypt(l *lua.LState) int {
	raw, err := base64.StdEncoding.DecodeString(l.CheckString(1))
	if err != nil {
		l.RaiseError("aes_decrypt 的密文必须 base64: %s", err)
		return 0
	}
	block, err := aesBlock(l, 2)
	if err != nil {
		l.RaiseError("%s", err)
		return 0
	}
	if len(raw) == 0 || len(raw)%block.BlockSize() != 0 {
		l.RaiseError("aes_decrypt 的密文长度 %d 不是 %d 的整数倍", len(raw), block.BlockSize())
		return 0
	}
	plain := make([]byte, len(raw))
	cipher.NewCBCDecrypter(block, aesIV(l, 3)).CryptBlocks(plain, raw)
	plain, err = pkcs7Unpad(plain, block.BlockSize())
	if err != nil {
		l.RaiseError("%s", err)
		return 0
	}
	l.Push(lua.LString(string(plain)))
	return 1
}

// aesBlock 读取十六进制 key 并构造 AES 分组密码。
func aesBlock(l *lua.LState, keyIndex int) (cipher.Block, error) {
	key, err := hex.DecodeString(l.CheckString(keyIndex))
	if err != nil {
		return nil, fmt.Errorf("AES key 必须是十六进制: %w", err)
	}
	switch len(key) {
	case 16, 24, 32:
	default:
		return nil, fmt.Errorf("AES key 长度 %d，只允许 16、24 或 32 字节", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("构造 AES 失败: %w", err)
	}
	return block, nil
}

// aesIV 读取十六进制 IV，长度必须等于分组大小。
func aesIV(l *lua.LState, index int) []byte {
	iv, err := hex.DecodeString(l.CheckString(index))
	if err != nil {
		l.RaiseError("AES iv 必须是十六进制: %s", err)
		return nil
	}
	if len(iv) != aes.BlockSize {
		l.RaiseError("AES iv 长度 %d，要求 %d 字节", len(iv), aes.BlockSize)
		return nil
	}
	return iv
}

func pkcs7Pad(data []byte, blockSize int) []byte {
	padding := blockSize - len(data)%blockSize
	return append(data, bytes.Repeat([]byte{byte(padding)}, padding)...)
}

func pkcs7Unpad(data []byte, blockSize int) ([]byte, error) {
	if len(data) == 0 || len(data)%blockSize != 0 {
		return nil, fmt.Errorf("PKCS7 去填充失败: 密文长度为 %d", len(data))
	}
	padding := int(data[len(data)-1])
	if padding == 0 || padding > blockSize || padding > len(data) {
		return nil, fmt.Errorf("PKCS7 去填充失败: 填充字节为 %d", padding)
	}
	return data[:len(data)-padding], nil
}

// luaRandomBytes 实现 pulse.random.bytes(n)，返回 n 字节随机数的十六进制串。
func (rt *taskRuntime) luaRandomBytes(l *lua.LState) int {
	size := int(l.CheckNumber(1))
	if size < 0 {
		l.RaiseError("random.bytes 的字节数不能为负数")
		return 0
	}
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err != nil {
		l.RaiseError("生成随机数失败: %s", err)
		return 0
	}
	l.Push(lua.LString(hex.EncodeToString(buf)))
	return 1
}

// luaRandomInt 实现 pulse.random.int(n)，返回 [0, n) 内的整数。
func (rt *taskRuntime) luaRandomInt(l *lua.LState) int {
	n := int64(l.CheckNumber(1))
	if n <= 0 {
		l.RaiseError("random.int 的上界必须大于 0，实际为 %d", n)
		return 0
	}
	value, err := rand.Int(rand.Reader, big.NewInt(n))
	if err != nil {
		l.RaiseError("生成随机数失败: %s", err)
		return 0
	}
	l.Push(lua.LNumber(value.Int64()))
	return 1
}

// luaTimeFormat 实现 pulse.time.format(ms, layout)，按本地时区格式化。
func (rt *taskRuntime) luaTimeFormat(l *lua.LState) int {
	ms := int64(l.CheckNumber(1))
	layout := l.CheckString(2)
	l.Push(lua.LString(time.UnixMilli(ms).Local().Format(layout)))
	return 1
}

// luaTimeParse 实现 pulse.time.parse(s, layout)，按本地时区解析成 UTC 毫秒。
func (rt *taskRuntime) luaTimeParse(l *lua.LState) int {
	text := l.CheckString(1)
	layout := l.CheckString(2)
	parsed, err := time.ParseInLocation(layout, text, time.Local)
	if err != nil {
		l.RaiseError("时间解析失败: %s", err)
		return 0
	}
	l.Push(lua.LNumber(parsed.UnixMilli()))
	return 1
}
