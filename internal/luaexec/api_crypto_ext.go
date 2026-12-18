package luaexec

import (
	"bytes"
	"compress/gzip"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"slices"
	"strings"
	"unicode"

	lua "github.com/yuin/gopher-lua"
)

// sha512Shift 是一组 σ/Σ 里的一次移位或循环右移。
type sha512Shift struct {
	rotate bool
	n      uint
}

// sha512Opts 是可参数化 SHA-512 的配置，custom 为 false 时直接走 Go 标准库。
type sha512Opts struct {
	custom    bool
	chAlt     bool
	padIn     byte
	padOut    byte
	sigma0    [3]sha512Shift
	sigma1    [3]sha512Shift
	bigSigma0 [3]sha512Shift
	bigSigma1 [3]sha512Shift
	iv        [8]uint64
	k         [80]uint64
}

var defaultSHA512Opts = sha512Opts{
	padIn:     0x36,
	padOut:    0x5c,
	sigma0:    [3]sha512Shift{{rotate: false, n: 7}, {rotate: true, n: 1}, {rotate: true, n: 8}},
	sigma1:    [3]sha512Shift{{rotate: false, n: 6}, {rotate: true, n: 19}, {rotate: true, n: 61}},
	bigSigma0: [3]sha512Shift{{rotate: true, n: 28}, {rotate: true, n: 34}, {rotate: true, n: 39}},
	bigSigma1: [3]sha512Shift{{rotate: true, n: 14}, {rotate: true, n: 18}, {rotate: true, n: 41}},
	iv: [8]uint64{
		0x6a09e667f3bcc908, 0xbb67ae8584caa73b, 0x3c6ef372fe94f82b, 0xa54ff53a5f1d36f1,
		0x510e527fade682d1, 0x9b05688c2b3e6c1f, 0x1f83d9abfb41bd6b, 0x5be0cd19137e2179,
	},
	k: [80]uint64{
		0x428a2f98d728ae22, 0x7137449123ef65cd, 0xb5c0fbcfec4d3b2f, 0xe9b5dba58189dbbc,
		0x3956c25bf348b538, 0x59f111f1b605d019, 0x923f82a4af194f9b, 0xab1c5ed5da6d8118,
		0xd807aa98a3030242, 0x12835b0145706fbe, 0x243185be4ee4b28c, 0x550c7dc3d5ffb4e2,
		0x72be5d74f27b896f, 0x80deb1fe3b1696b1, 0x9bdc06a725c71235, 0xc19bf174cf692694,
		0xe49b69c19ef14ad2, 0xefbe4786384f25e3, 0x0fc19dc68b8cd5b5, 0x240ca1cc77ac9c65,
		0x2de92c6f592b0275, 0x4a7484aa6ea6e483, 0x5cb0a9dcbd41fbd4, 0x76f988da831153b5,
		0x983e5152ee66dfab, 0xa831c66d2db43210, 0xb00327c898fb213f, 0xbf597fc7beef0ee4,
		0xc6e00bf33da88fc2, 0xd5a79147930aa725, 0x06ca6351e003826f, 0x142929670a0e6e70,
		0x27b70a8546d22ffc, 0x2e1b21385c26c926, 0x4d2c6dfc5ac42aed, 0x53380d139d95b3df,
		0x650a73548baf63de, 0x766a0abb3c77b2a8, 0x81c2c92e47edaee6, 0x92722c851482353b,
		0xa2bfe8a14cf10364, 0xa81a664bbc423001, 0xc24b8b70d0f89791, 0xc76c51a30654be30,
		0xd192e819d6ef5218, 0xd69906245565a910, 0xf40e35855771202a, 0x106aa07032bbd1b8,
		0x19a4c116b8d2d0c8, 0x1e376c085141ab53, 0x2748774cdf8eeb99, 0x34b0bcb5e19b48a8,
		0x391c0cb3c5c95a63, 0x4ed8aa4ae3418acb, 0x5b9cca4f7763e373, 0x682e6ff3d6b2b8a3,
		0x748f82ee5defb2fc, 0x78a5636f43172f60, 0x84c87814a1f0ab72, 0x8cc702081a6439ec,
		0x90befffa23631e28, 0xa4506cebde82bde9, 0xbef9a3f7b2c67915, 0xc67178f2e372532b,
		0xca273eceea26619c, 0xd186b8c721c0c207, 0xeada7dd6cde0eb1e, 0xf57d4f7fee6ed178,
		0x06f067aa72176fba, 0x0a637dc5a2c898a6, 0x113f9804bef90dae, 0x1b710b35131c471b,
		0x28db77f523047d84, 0x32caab7b40c72493, 0x3c9ebe0a15c9bebc, 0x431d67c49c100d4c,
		0x4cc5d4becb3e42b6, 0x597f299cfc657e2a, 0x5fcb6fab3ad6faec, 0x6c44198c4a475817,
	},
}

var hashBaseOptFields = []string{"sigma0", "sigma1", "big_sigma0", "big_sigma1", "ch", "iv", "k"}

func hashOptFields(allowPads bool) []string {
	if allowPads {
		return append(append([]string{}, hashBaseOptFields...), "ipad", "opad")
	}
	return hashBaseOptFields
}

// luaSHA512 实现 pulse.crypto.sha512(s [, opts])，返回 64 字节摘要的小写十六进制。
func (rt *taskRuntime) luaSHA512(l *lua.LState) int {
	message := l.CheckString(1)
	opts, err := parseSHA512Opts("pulse.crypto.sha512", false, l.Get(2))
	if err != nil {
		l.RaiseError("%s", err)
		return 0
	}
	if !opts.custom {
		sum := sha512.Sum512([]byte(message))
		l.Push(lua.LString(hex.EncodeToString(sum[:])))
		return 1
	}
	variant := &sha512Variant{
		chAlt:     opts.chAlt,
		sigma0:    opts.sigma0,
		sigma1:    opts.sigma1,
		bigSigma0: opts.bigSigma0,
		bigSigma1: opts.bigSigma1,
		iv:        opts.iv,
		k:         opts.k,
	}
	sum := variant.sum([]byte(message))
	l.Push(lua.LString(hex.EncodeToString(sum[:])))
	return 1
}

// luaHMACSHA512 实现 pulse.crypto.hmac_sha512(s, key [, opts])，返回小写十六进制。
func (rt *taskRuntime) luaHMACSHA512(l *lua.LState) int {
	message := l.CheckString(1)
	key := l.CheckString(2)
	opts, err := parseSHA512Opts("pulse.crypto.hmac_sha512", true, l.Get(3))
	if err != nil {
		l.RaiseError("%s", err)
		return 0
	}
	if !opts.custom {
		mac := hmac.New(sha512.New, []byte(key))
		mac.Write([]byte(message))
		l.Push(lua.LString(hex.EncodeToString(mac.Sum(nil))))
		return 1
	}
	variant := &sha512Variant{
		chAlt:     opts.chAlt,
		sigma0:    opts.sigma0,
		sigma1:    opts.sigma1,
		bigSigma0: opts.bigSigma0,
		bigSigma1: opts.bigSigma1,
		iv:        opts.iv,
		k:         opts.k,
	}
	sum := hmacSHA512Variant([]byte(key), []byte(message), variant, opts.padIn, opts.padOut)
	l.Push(lua.LString(hex.EncodeToString(sum[:])))
	return 1
}

// luaRSAEncrypt 实现 pulse.crypto.rsa_encrypt(pubkey_b64, plain)，返回标准 base64 密文。
func (rt *taskRuntime) luaRSAEncrypt(l *lua.LState) int {
	encodedKey := l.CheckString(1)
	plain := l.CheckString(2)
	compact := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, encodedKey)
	der, err := base64.StdEncoding.DecodeString(compact)
	if err != nil {
		l.RaiseError("rsa_encrypt 的公钥不是合法的 base64（需要 X.509 SubjectPublicKeyInfo DER 的标准 base64）: %s", err)
		return 0
	}
	parsed, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		l.RaiseError("rsa_encrypt 的公钥不是合法的 X.509 SubjectPublicKeyInfo DER: %s", err)
		return 0
	}
	pub, ok := parsed.(*rsa.PublicKey)
	if !ok {
		l.RaiseError("rsa_encrypt 的公钥不是 RSA 公钥，实际类型 %T", parsed)
		return 0
	}
	ciphertext, err := rsa.EncryptPKCS1v15(rand.Reader, pub, []byte(plain))
	if err != nil {
		if errors.Is(err, rsa.ErrMessageTooLong) {
			l.RaiseError("rsa_encrypt 的明文 %d 字节超过该 %d 位 RSA 公钥 PKCS#1 v1.5 的上限 %d 字节", len(plain), pub.N.BitLen(), pub.Size()-11)
			return 0
		}
		l.RaiseError("rsa_encrypt 加密失败: %s", err)
		return 0
	}
	l.Push(lua.LString(base64.StdEncoding.EncodeToString(ciphertext)))
	return 1
}

// luaCRC32 实现 pulse.crypto.crc32(s [, poly])，返回 0..4294967295 的无符号整数。
func (rt *taskRuntime) luaCRC32(l *lua.LState) int {
	raw := l.CheckString(1)
	poly, err := crc32Poly(l.Get(2))
	if err != nil {
		l.RaiseError("%s", err)
		return 0
	}
	crc := ^uint32(0)
	for i := 0; i < len(raw); i++ {
		crc ^= uint32(raw[i])
		for bit := 0; bit < 8; bit++ {
			if crc&1 != 0 {
				crc = (crc >> 1) ^ poly
			} else {
				crc >>= 1
			}
		}
	}
	l.Push(lua.LNumber(float64(^crc)))
	return 1
}

// crc32Poly 读取可选的多项式参数；负数按 32 位截断成 uint32。
func crc32Poly(value lua.LValue) (uint32, error) {
	if value == lua.LNil {
		return 0xEDB88320, nil
	}
	number, ok := value.(lua.LNumber)
	if !ok {
		return 0, fmt.Errorf("pulse.crypto.crc32 的 poly 必须是 [-2147483648, 4294967295] 范围内的整数，收到 %s", value.String())
	}
	n := float64(number)
	if n != math.Trunc(n) || n < -2147483648 || n > 4294967295 {
		return 0, fmt.Errorf("pulse.crypto.crc32 的 poly 必须是 [-2147483648, 4294967295] 范围内的整数，收到 %v", n)
	}
	return uint32(int64(n)), nil
}

// luaGzip 实现 pulse.encode.gzip(s)，返回原始 gzip 二进制字符串。
func luaGzip(l *lua.LState) int {
	text := l.CheckString(1)
	var buf bytes.Buffer
	writer := gzip.NewWriter(&buf)
	if _, err := writer.Write([]byte(text)); err != nil {
		l.RaiseError("gzip 压缩失败: %s", err)
		return 0
	}
	if err := writer.Close(); err != nil {
		l.RaiseError("gzip 压缩失败: %s", err)
		return 0
	}
	l.Push(lua.LString(buf.Bytes()))
	return 1
}

// parseSHA512Opts 校验 opts 表并合并到默认配置；空表等同于省略。
func parseSHA512Opts(apiName string, allowPads bool, value lua.LValue) (sha512Opts, error) {
	opts := defaultSHA512Opts
	if value == nil || value == lua.LNil {
		return opts, nil
	}
	table, ok := value.(*lua.LTable)
	if !ok {
		return sha512Opts{}, fmt.Errorf("%s 的 opts 必须是表，例如 { sigma1 = { { op = \"shr\", n = 6 }, { op = \"rot\", n = 19 }, { op = \"rot\", n = 61 } } }", apiName)
	}
	allowed := hashOptFields(allowPads)
	fields := make(map[string]lua.LValue, len(allowed))
	var firstErr error
	table.ForEach(func(k, v lua.LValue) {
		if firstErr != nil {
			return
		}
		name, ok := k.(lua.LString)
		if !ok {
			firstErr = fmt.Errorf("%s 的 opts 字段名必须是字符串，支持: %s", apiName, strings.Join(allowed, "、"))
			return
		}
		if !slices.Contains(allowed, string(name)) {
			firstErr = fmt.Errorf("%s 的 opts 包含未知字段 %q，支持: %s", apiName, string(name), strings.Join(allowed, "、"))
			return
		}
		fields[string(name)] = v
	})
	if firstErr != nil {
		return sha512Opts{}, firstErr
	}
	if len(fields) == 0 {
		return opts, nil
	}
	for name, fieldValue := range fields {
		label := fmt.Sprintf("%s 的 opts.%s", apiName, name)
		switch name {
		case "sigma0":
			shifts, err := parseShiftTriplet(label, fieldValue)
			if err != nil {
				return sha512Opts{}, err
			}
			opts.sigma0 = shifts
		case "sigma1":
			shifts, err := parseShiftTriplet(label, fieldValue)
			if err != nil {
				return sha512Opts{}, err
			}
			opts.sigma1 = shifts
		case "big_sigma0":
			shifts, err := parseShiftTriplet(label, fieldValue)
			if err != nil {
				return sha512Opts{}, err
			}
			opts.bigSigma0 = shifts
		case "big_sigma1":
			shifts, err := parseShiftTriplet(label, fieldValue)
			if err != nil {
				return sha512Opts{}, err
			}
			opts.bigSigma1 = shifts
		case "ch":
			chAlt, err := parseChAlt(label, fieldValue)
			if err != nil {
				return sha512Opts{}, err
			}
			opts.chAlt = chAlt
		case "iv":
			words, err := parseHexUint64Words(label, fieldValue, 8)
			if err != nil {
				return sha512Opts{}, err
			}
			copy(opts.iv[:], words)
		case "k":
			if err := parseKSparse(label, fieldValue, &opts.k); err != nil {
				return sha512Opts{}, err
			}
		case "ipad":
			pad, err := parsePadByte(label, fieldValue)
			if err != nil {
				return sha512Opts{}, err
			}
			opts.padIn = pad
		case "opad":
			pad, err := parsePadByte(label, fieldValue)
			if err != nil {
				return sha512Opts{}, err
			}
			opts.padOut = pad
		}
	}
	opts.custom = true
	return opts, nil
}

func parseChAlt(label string, value lua.LValue) (bool, error) {
	text, ok := value.(lua.LString)
	if !ok {
		return false, fmt.Errorf("%s 必须是字符串 \"std\" 或 \"alt\"，收到 %s", label, value.String())
	}
	switch string(text) {
	case "std":
		return false, nil
	case "alt":
		return true, nil
	}
	return false, fmt.Errorf("%s 只能是 \"std\" 或 \"alt\"，收到 %q", label, string(text))
}

func parsePadByte(label string, value lua.LValue) (byte, error) {
	number, ok := value.(lua.LNumber)
	if !ok {
		return 0, fmt.Errorf("%s 必须是 0–255 的整数，收到 %s", label, value.String())
	}
	n := float64(number)
	if n != math.Trunc(n) || n < 0 || n > 255 {
		return 0, fmt.Errorf("%s 必须是 0–255 的整数，收到 %v", label, n)
	}
	return byte(n), nil
}

// parseShiftTriplet 校验长度恰为 3 的移位数组，每项形如 { op = "rot"|"shr", n = 整数 }。
func parseShiftTriplet(label string, value lua.LValue) ([3]sha512Shift, error) {
	var shifts [3]sha512Shift
	items, err := hashFixedArray(label, value, 3)
	if err != nil {
		return shifts, err
	}
	for i, item := range items {
		entry, ok := item.(*lua.LTable)
		if !ok {
			return shifts, fmt.Errorf("%s 第 %d 项必须是表，例如 { op = \"rot\", n = 1 }", label, i+1)
		}
		var entryErr error
		entry.ForEach(func(k, _ lua.LValue) {
			if entryErr != nil {
				return
			}
			name, ok := k.(lua.LString)
			if !ok || (string(name) != "op" && string(name) != "n") {
				entryErr = fmt.Errorf("%s 第 %d 项包含未知字段 %q，只支持 op 和 n", label, i+1, k.String())
			}
		})
		if entryErr != nil {
			return shifts, entryErr
		}
		opValue := entry.RawGetString("op")
		if opValue == lua.LNil {
			return shifts, fmt.Errorf("%s 第 %d 项缺少 op，只能是 \"rot\" 或 \"shr\"", label, i+1)
		}
		opText, ok := opValue.(lua.LString)
		if !ok {
			return shifts, fmt.Errorf("%s 第 %d 项的 op 必须是字符串 \"rot\" 或 \"shr\"，收到 %s", label, i+1, opValue.String())
		}
		var rotate bool
		switch string(opText) {
		case "rot":
			rotate = true
		case "shr":
			rotate = false
		default:
			return shifts, fmt.Errorf("%s 第 %d 项的 op 只能是 \"rot\" 或 \"shr\"，收到 %q", label, i+1, string(opText))
		}
		nValue := entry.RawGetString("n")
		if nValue == lua.LNil {
			return shifts, fmt.Errorf("%s 第 %d 项缺少 n，必须是整数", label, i+1)
		}
		nNumber, ok := nValue.(lua.LNumber)
		if !ok {
			return shifts, fmt.Errorf("%s 第 %d 项的 n 必须是整数，收到 %s", label, i+1, nValue.String())
		}
		n := float64(nNumber)
		if n != math.Trunc(n) {
			return shifts, fmt.Errorf("%s 第 %d 项的 n 必须是整数，收到 %v", label, i+1, n)
		}
		low, high := 0.0, 63.0
		if rotate {
			low = 1.0
		}
		if n < low || n > high {
			return shifts, fmt.Errorf("%s 第 %d 项的 n 超出范围：op=%q 时 n 必须是 %d–%d 的整数，收到 %v", label, i+1, string(opText), int(low), int(high), n)
		}
		shifts[i] = sha512Shift{rotate: rotate, n: uint(n)}
	}
	return shifts, nil
}

// hashFixedArray 校验 Lua 表是键为 1..want 的定长数组。
func hashFixedArray(label string, value lua.LValue, want int) ([]lua.LValue, error) {
	table, ok := value.(*lua.LTable)
	if !ok {
		return nil, fmt.Errorf("%s 必须是包含 %d 项的数组", label, want)
	}
	items := make([]lua.LValue, want)
	filled := make([]bool, want)
	count := 0
	var keyErr error
	table.ForEach(func(k, v lua.LValue) {
		count++
		if keyErr != nil {
			return
		}
		number, ok := k.(lua.LNumber)
		if !ok || float64(number) != math.Trunc(float64(number)) || number < 1 || number > lua.LNumber(want) {
			keyErr = fmt.Errorf("%s 的键必须是 1–%d 的整数，收到键 %s", label, want, k.String())
			return
		}
		index := int(number)
		filled[index-1] = true
		items[index-1] = v
	})
	if count != want {
		return nil, fmt.Errorf("%s 需要恰 %d 项，收到 %d 项", label, want, count)
	}
	if keyErr != nil {
		return nil, keyErr
	}
	return items, nil
}

func parseKSparse(label string, value lua.LValue, k *[80]uint64) error {
	table, ok := value.(*lua.LTable)
	if !ok {
		return fmt.Errorf("%s 必须是表，键为 1–80 的轮次整数，值为 16 个十六进制字符的字符串", label)
	}
	var firstErr error
	table.ForEach(func(row, v lua.LValue) {
		if firstErr != nil {
			return
		}
		number, ok := row.(lua.LNumber)
		if !ok || float64(number) != math.Trunc(float64(number)) || number < 1 || number > 80 {
			firstErr = fmt.Errorf("%s 的键必须是 1–80 的整数轮次，收到键 %s", label, row.String())
			return
		}
		index := int(number)
		word, err := parseHexWord(fmt.Sprintf("%s 第 %d 轮", label, index), v)
		if err != nil {
			firstErr = err
			return
		}
		k[index-1] = word
	})
	return firstErr
}

func parseHexUint64Words(label string, value lua.LValue, want int) ([]uint64, error) {
	items, err := hashFixedArray(label, value, want)
	if err != nil {
		return nil, err
	}
	words := make([]uint64, want)
	for i, item := range items {
		word, err := parseHexWord(fmt.Sprintf("%s 第 %d 项", label, i+1), item)
		if err != nil {
			return nil, err
		}
		words[i] = word
	}
	return words, nil
}

func parseHexWord(label string, value lua.LValue) (uint64, error) {
	text, ok := value.(lua.LString)
	if !ok {
		return 0, fmt.Errorf("%s必须是 16 个十六进制字符的字符串，收到 %s", label, value.String())
	}
	raw := string(text)
	if len(raw) != 16 {
		return 0, fmt.Errorf("%s必须是 16 个十六进制字符（64 位无符号整数），收到 %q", label, raw)
	}
	decoded, err := hex.DecodeString(raw)
	if err != nil {
		return 0, fmt.Errorf("%s必须是 16 个十六进制字符（64 位无符号整数），收到 %q", label, raw)
	}
	return binary.BigEndian.Uint64(decoded), nil
}

type sha512Variant struct {
	chAlt     bool
	sigma0    [3]sha512Shift
	sigma1    [3]sha512Shift
	bigSigma0 [3]sha512Shift
	bigSigma1 [3]sha512Shift
	iv        [8]uint64
	k         [80]uint64
}

func applyShift(x uint64, shift sha512Shift) uint64 {
	if shift.rotate {
		return bits.RotateLeft64(x, -int(shift.n))
	}
	return x >> shift.n
}

func (v *sha512Variant) mix(x uint64, shifts [3]sha512Shift) uint64 {
	return applyShift(x, shifts[0]) ^ applyShift(x, shifts[1]) ^ applyShift(x, shifts[2])
}

func ch64(x, y, z uint64) uint64 {
	return (x & (y ^ z)) ^ z
}

func (v *sha512Variant) ch(x, y, z uint64) uint64 {
	if v.chAlt {
		return (x & (y ^ z)) ^ y
	}
	return ch64(x, y, z)
}

func maj64(x, y, z uint64) uint64 {
	return (x & (y | z)) | (y & z)
}

// sum 按配置的 σ/Σ、IV 和轮常量计算 64 字节摘要。
func (v *sha512Variant) sum(message []byte) [64]byte {
	blockLen := (len(message) + 17 + 127) / 128 * 128
	padded := make([]byte, blockLen)
	copy(padded, message)
	padded[len(message)] = 0x80
	binary.BigEndian.PutUint64(padded[blockLen-8:], uint64(len(message))*8)

	h := v.iv
	var w [80]uint64
	for offset := 0; offset < blockLen; offset += 128 {
		block := padded[offset : offset+128]
		for i := 0; i < 16; i++ {
			w[i] = binary.BigEndian.Uint64(block[i*8:])
		}
		for i := 16; i < 80; i++ {
			w[i] = v.mix(w[i-2], v.sigma1) + w[i-7] + v.mix(w[i-15], v.sigma0) + w[i-16]
		}
		a, b, c, d, e, f, g, hh := h[0], h[1], h[2], h[3], h[4], h[5], h[6], h[7]
		for i := 0; i < 80; i++ {
			t1 := hh + v.mix(e, v.bigSigma1) + v.ch(e, f, g) + v.k[i] + w[i]
			t2 := v.mix(a, v.bigSigma0) + maj64(a, b, c)
			hh = g
			g = f
			f = e
			e = d + t1
			d = c
			c = b
			b = a
			a = t1 + t2
		}
		h[0] += a
		h[1] += b
		h[2] += c
		h[3] += d
		h[4] += e
		h[5] += f
		h[6] += g
		h[7] += hh
	}
	var out [64]byte
	for i := 0; i < 8; i++ {
		binary.BigEndian.PutUint64(out[i*8:], h[i])
	}
	return out
}

// hmacSHA512Variant 用 128 字节块的 HMAC 结构和自定义哈希计算摘要，padIn/padOut 为 ipad/opad 字节。
func hmacSHA512Variant(key, message []byte, v *sha512Variant, padIn, padOut byte) [64]byte {
	if len(key) > sha512.BlockSize {
		sum := v.sum(key)
		key = sum[:]
	}
	var ipad, opad [sha512.BlockSize]byte
	for i := range ipad {
		ipad[i] = padIn
		opad[i] = padOut
	}
	for i, b := range key {
		ipad[i] ^= b
		opad[i] ^= b
	}
	inner := v.sum(append(ipad[:], message...))
	return v.sum(append(opad[:], inner[:]...))
}
