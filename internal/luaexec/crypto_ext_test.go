package luaexec

import (
	"bytes"
	"compress/gzip"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"testing"
)

const cryptoLongMessage = "The quick brown fox jumps over the lazy dog. 0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ!@#$%^&*()_+-=[]{}|;:',.<>?/~`"

const cryptoVariantOptsLua = `{
  sigma1 = { { op = "shr", n = 6 }, { op = "rot", n = 38 }, { op = "rot", n = 55 } },
  big_sigma0 = { { op = "rot", n = 39 }, { op = "rot", n = 21 }, { op = "rot", n = 31 } },
  ch = "alt",
  k = {
    [61] = "7ba0ea2d98160007", [62] = "7eabf2d0c21f964a", [63] = "8dbe8d038b409545", [64] = "90bb1721582e8285",
    [65] = "99a2ad45936d4e61", [66] = "9f86e289fe03e73a", [67] = "a84c4472faa9a82f", [68] = "b3df34fce89e0532",
    [69] = "b99bb8d7b173534f", [70] = "bc76cbab1aea1f9c", [71] = "c226a69a780f3cc3", [72] = "d304f19aa233957d",
    [73] = "de1be20a212129dd", [74] = "e39bb43755141950", [75] = "ee84927cea48ddd2", [76] = "f3edd2773c523b67",
    [77] = "fbfdfe53a8d32f2a", [78] = "0bee2c7ab77e9e25", [79] = "0e90181cf1b09e56", [80] = "25f57204c725bed8",
  },
}`

func runCryptoScript(t *testing.T, taskID, source string) (Result, []string) {
	t.Helper()
	dir := t.TempDir()
	path := writeScript(t, dir, taskID+".lua", source)
	manager := NewManager(dir, nil)
	return runLua(t, manager, path, taskID, 0)
}

func cryptoLogLines(t *testing.T, source string, want ...string) {
	t.Helper()
	res, lines := runCryptoScript(t, "crypto", source)
	if res.Status != StatusOK {
		t.Fatalf("状态 %s，错误 %s", res.Status, res.Error)
	}
	if len(lines) != len(want) {
		t.Fatalf("日志行 = %v，期望 %v", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Errorf("第 %d 行 = %q，期望 %q", i+1, lines[i], want[i])
		}
	}
}

func cryptoError(t *testing.T, source, wantSubstring string) {
	t.Helper()
	res, _ := runCryptoScript(t, "crypto-err", source)
	if res.Status != StatusFailed {
		t.Fatalf("状态 = %s，期望失败（错误 %q）", res.Status, res.Error)
	}
	if !strings.Contains(res.Error, wantSubstring) {
		t.Errorf("错误信息 %q 未包含 %q", res.Error, wantSubstring)
	}
}

func TestSHA512MatchesStdlib(t *testing.T) {
	messages := []string{"", "abc", cryptoLongMessage}
	for _, message := range messages {
		sum := sha512.Sum512([]byte(message))
		source := fmt.Sprintf(`
pulse.log(pulse.crypto.sha512(%q))
pulse.log(pulse.crypto.sha512(%q, {}))
`, message, message)
		cryptoLogLines(t, source,
			"out "+hex.EncodeToString(sum[:]),
			"out "+hex.EncodeToString(sum[:]),
		)
	}
	cryptoLogLines(t, `
pulse.log(pulse.crypto.sha512("abc"))
pulse.log(pulse.crypto.sha512(""))
`,
		"out ddaf35a193617abacc417349ae20413112e6fa4e89a97ea20a9eeee64b55d39a2192992a274fc1a836ba3c23a3feebbd454d4423643ce80e2a9ac94fa54ca49f",
		"out cf83e1357eefb8bdf1542850d66d8007d620e4050b5715dc83f4a921d36ce9ce47d0d13c5d85f2b0ff8318d2877eec2f63b931bd47417a81a538327af927da3e",
	)
}

func TestHMACSHA512MatchesStdlib(t *testing.T) {
	keys := []string{"", "secret-key", strings.Repeat("k", 140)}
	messages := []string{"", "abc", cryptoLongMessage}
	for _, key := range keys {
		for _, message := range messages {
			mac := hmac.New(sha512.New, []byte(key))
			mac.Write([]byte(message))
			want := hex.EncodeToString(mac.Sum(nil))
			source := fmt.Sprintf(`
pulse.log(pulse.crypto.hmac_sha512(%q, %q))
pulse.log(pulse.crypto.hmac_sha512(%q, %q, {}))
`, message, key, message, key)
			cryptoLogLines(t, source, "out "+want, "out "+want)
		}
	}
}

func TestSHA512VariantMatchesJavaReference(t *testing.T) {
	long := cryptoLongMessage
	longKey := strings.Repeat("k", 140)
	source := fmt.Sprintf(`
local variant = %s
pulse.log(pulse.crypto.sha512("", variant))
pulse.log(pulse.crypto.sha512("abc", variant))
pulse.log(pulse.crypto.sha512(%q, variant))
pulse.log(pulse.crypto.hmac_sha512("", "secret-key", variant))
pulse.log(pulse.crypto.hmac_sha512("", %q, variant))
pulse.log(pulse.crypto.hmac_sha512("abc", "secret-key", variant))
pulse.log(pulse.crypto.hmac_sha512("abc", %q, variant))
pulse.log(pulse.crypto.hmac_sha512(%q, "secret-key", variant))
pulse.log(pulse.crypto.hmac_sha512(%q, %q, variant))
`, cryptoVariantOptsLua, long, longKey, longKey, long, long, longKey)
	cryptoLogLines(t, source,
		"out e47d7d761434845b01292f222a2a64d56b7670cb531a795eec637c9ae707e64ec7b9ab3910b90ae1262191f4b10b6424d547f4a9d30a6ec07ece62939138ed3d",
		"out cac9dcf716fc5ced4706581c2ce509ecc6412698c5dee571d6fc20227a51116aa4bf36c626fb577ab153b434c9dcb44e86915e6366059913b2a4152089bfd47d",
		"out 9701bebab652114cb8f067373b2aacca48a73f43a6fbe5b1dfbedba28eb72c811e0da8d45dee3ee99075c42b591cfe62009d4f296e6d66ea3df0d3af61e15045",
		"out 68c6bd8626be51289e4ccf038dab022dfe5cab023c0bbed12e385a86e3c04323b67d8d255976c286cafc89f281bca0a7bb76db408bb6638b9de2dd961bcdf74d",
		"out bcfa075c3a5552affdf24c744eff07558f0a27bde5f870a3babbd7ed157ff19a8b51742ad6e71bb2e08303720b79780243916b1fd20ed8b158d0f60d40e3ddea",
		"out 9d13dd87fad11abe64965f80857d1a22e4182c4fd37729712c8551ec7e293f78f304cc3fb79073e3a2da33039a5bd8bbe4ca90a51531454b038dd9f5bc7c0f84",
		"out 57de225b34d5fa88b7f8efd7fd0028df91e68512566cf40d1469e779baf5b6845422f1000ab6d80ff865f06c1f45dea2f3e7a293e9568c23d48079e30a2e31d6",
		"out 3268bafb38974f6a6ac8000a7abc8e9979442e69804011b643f32ee29a476152e84e36914998fb78e45ebfbd531417cbfb461c67b24c590b8790612b61a9c827",
		"out 413a289716cd8f3c9da9e4f620bc2a918cba5930c29cf6b4503dba53f48c11efac6b58285a4a69210d8961218826a32d8fd4d886fde5e2afc239ea1253282b1c",
	)
}

func TestSHA512VariantShrZeroAllowed(t *testing.T) {
	source := `
local opts = {
  sigma0 = { { op = "shr", n = 0 }, { op = "rot", n = 1 }, { op = "rot", n = 8 } },
}
pulse.log(#pulse.crypto.sha512("abc", opts))
`
	cryptoLogLines(t, source, "out 128")
}

func TestSHA512DefaultVariantMatchesStdlib(t *testing.T) {
	opts := defaultSHA512Opts
	variant := &sha512Variant{
		sigma0:    opts.sigma0,
		sigma1:    opts.sigma1,
		bigSigma0: opts.bigSigma0,
		bigSigma1: opts.bigSigma1,
		iv:        opts.iv,
		k:         opts.k,
	}
	keys := []string{"", "secret-key", strings.Repeat("k", 140)}
	messages := []string{"", "abc", cryptoLongMessage}
	for _, message := range messages {
		want := sha512.Sum512([]byte(message))
		got := variant.sum([]byte(message))
		if !bytes.Equal(got[:], want[:]) {
			t.Errorf("sha512 变体实现与标准库不一致（消息长度 %d）", len(message))
		}
		for _, key := range keys {
			mac := hmac.New(sha512.New, []byte(key))
			mac.Write([]byte(message))
			wantMAC := mac.Sum(nil)
			gotMAC := hmacSHA512Variant([]byte(key), []byte(message), variant, 0x36, 0x5c)
			if !bytes.Equal(gotMAC[:], wantMAC) {
				t.Errorf("hmac 变体实现与标准库不一致（消息长度 %d，密钥长度 %d）", len(message), len(key))
			}
		}
	}
}

func TestSHA512OptsValidation(t *testing.T) {
	cases := []struct {
		name string
		call string
		want string
	}{
		{"opts 非表", `pulse.crypto.sha512("a", "x")`, "opts 必须是表"},
		{"unknown field", `pulse.crypto.sha512("a", { nope = 1 })`, "未知字段"},
		{"非字符串字段名", `pulse.crypto.sha512("a", { [1] = 1 })`, "字段名必须是字符串"},
		{"sigma 非数组", `pulse.crypto.sha512("a", { sigma0 = "x" })`, "必须是包含 3 项的数组"},
		{"sigma 项数不足", `pulse.crypto.sha512("a", { sigma0 = { { op = "rot", n = 1 }, { op = "rot", n = 2 } } })`, "需要恰 3 项"},
		{"sigma 项数过多", `pulse.crypto.sha512("a", { sigma0 = { { op = "rot", n = 1 }, { op = "rot", n = 2 }, { op = "rot", n = 3 }, { op = "rot", n = 4 } } })`, "需要恰 3 项"},
		{"sigma 项非表", `pulse.crypto.sha512("a", { sigma0 = { 1, 2, 3 } })`, "第 1 项必须是表"},
		{"sigma 项未知字段", `pulse.crypto.sha512("a", { sigma0 = { { op = "rot", n = 1, x = 2 }, { op = "rot", n = 2 }, { op = "rot", n = 3 } } })`, "只支持 op 和 n"},
		{"op 缺失", `pulse.crypto.sha512("a", { sigma0 = { { n = 1 }, { op = "rot", n = 2 }, { op = "rot", n = 3 } } })`, "缺少 op"},
		{"op 非法", `pulse.crypto.sha512("a", { sigma0 = { { op = "rol", n = 1 }, { op = "rot", n = 2 }, { op = "rot", n = 3 } } })`, "op 只能是"},
		{"n 缺失", `pulse.crypto.sha512("a", { sigma0 = { { op = "rot" }, { op = "rot", n = 2 }, { op = "rot", n = 3 } } })`, "缺少 n"},
		{"n 非整数", `pulse.crypto.sha512("a", { sigma0 = { { op = "rot", n = 1.5 }, { op = "rot", n = 2 }, { op = "rot", n = 3 } } })`, "必须是整数"},
		{"rot 0 越界", `pulse.crypto.sha512("a", { sigma0 = { { op = "rot", n = 0 }, { op = "rot", n = 2 }, { op = "rot", n = 3 } } })`, "超出范围"},
		{"rot 64 越界", `pulse.crypto.sha512("a", { sigma0 = { { op = "rot", n = 64 }, { op = "rot", n = 2 }, { op = "rot", n = 3 } } })`, "超出范围"},
		{"shr 64 越界", `pulse.crypto.sha512("a", { sigma0 = { { op = "shr", n = 64 }, { op = "rot", n = 2 }, { op = "rot", n = 3 } } })`, "超出范围"},
		{"shr 负数越界", `pulse.crypto.sha512("a", { sigma0 = { { op = "shr", n = -1 }, { op = "rot", n = 2 }, { op = "rot", n = 3 } } })`, "超出范围"},
		{"iv 项数不对", `pulse.crypto.sha512("a", { iv = { "0000000000000000" } })`, "需要恰 8 项"},
		{"iv 非字符串", `pulse.crypto.sha512("a", { iv = { 1, 2, 3, 4, 5, 6, 7, 8 } })`, "第 1 项必须是 16 个十六进制字符的字符串"},
		{"iv 长度不对", `pulse.crypto.sha512("a", { iv = { "1234", "2", "3", "4", "5", "6", "7", "8" } })`, "第 1 项必须是 16 个十六进制字符"},
		{"iv hex 非法", `pulse.crypto.sha512("a", { iv = { "zzzzzzzzzzzzzzzz", "2", "3", "4", "5", "6", "7", "8" } })`, "第 1 项必须是 16 个十六进制字符"},
		{"hmac opts 错误", `pulse.crypto.hmac_sha512("a", "k", { nope = 1 })`, "pulse.crypto.hmac_sha512 的 opts 包含未知字段"},
		{"ch 非法", `pulse.crypto.sha512("a", { ch = "x" })`, "只能是 \"std\" 或 \"alt\""},
		{"ch 非字符串", `pulse.crypto.sha512("a", { ch = 1 })`, "必须是字符串 \"std\" 或 \"alt\""},
		{"sha512 拒绝 ipad", `pulse.crypto.sha512("a", { ipad = 54 })`, "包含未知字段 \"ipad\""},
		{"sha512 拒绝 opad", `pulse.crypto.sha512("a", { opad = 92 })`, "包含未知字段 \"opad\""},
		{"ipad 越界", `pulse.crypto.hmac_sha512("a", "k", { ipad = 256 })`, "必须是 0–255 的整数"},
		{"ipad 负数", `pulse.crypto.hmac_sha512("a", "k", { ipad = -1 })`, "必须是 0–255 的整数"},
		{"ipad 小数", `pulse.crypto.hmac_sha512("a", "k", { ipad = 1.5 })`, "必须是 0–255 的整数"},
		{"opad 非数字", `pulse.crypto.hmac_sha512("a", "k", { opad = "x" })`, "必须是 0–255 的整数"},
		{"k 非表", `pulse.crypto.sha512("a", { k = "x" })`, "opts.k 必须是表"},
		{"k 键 0 越界", `pulse.crypto.sha512("a", { k = { [0] = "0000000000000000" } })`, "键必须是 1–80 的整数轮次"},
		{"k 键 81 越界", `pulse.crypto.sha512("a", { k = { [81] = "0000000000000000" } })`, "键必须是 1–80 的整数轮次"},
		{"k 键非整数", `pulse.crypto.sha512("a", { k = { [1.5] = "0000000000000000" } })`, "键必须是 1–80 的整数轮次"},
		{"k 键字符串", `pulse.crypto.sha512("a", { k = { ["1"] = "0000000000000000" } })`, "键必须是 1–80 的整数轮次"},
		{"k 值非字符串", `pulse.crypto.sha512("a", { k = { [1] = 1 } })`, "第 1 轮必须是 16 个十六进制字符的字符串"},
		{"k 值长度不对", `pulse.crypto.sha512("a", { k = { [1] = "1234" } })`, "第 1 轮必须是 16 个十六进制字符"},
		{"k 值 hex 非法", `pulse.crypto.sha512("a", { k = { [1] = "zzzzzzzzzzzzzzzz" } })`, "第 1 轮必须是 16 个十六进制字符"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cryptoError(t, tc.call+"\n", tc.want)
		})
	}
}

func TestSHA512OptsAdditionalBehavior(t *testing.T) {
	source := `
local std = pulse.crypto.sha512("abc")
pulse.log(#pulse.crypto.sha512("abc", { k = {} }))
pulse.log(tostring(pulse.crypto.sha512("abc", { ch = "std" }) == std))
pulse.log(#pulse.crypto.hmac_sha512("abc", "key", { ipad = 0, opad = 255 }))
pulse.log(#pulse.crypto.hmac_sha512("abc", "key", { ipad = 255, opad = 0 }))
`
	cryptoLogLines(t, source, "out 128", "out true", "out 128", "out 128")
}

func TestHMACSHA512VariantPadsMatchJavaReference(t *testing.T) {
	long := cryptoLongMessage
	longKey := strings.Repeat("k", 140)
	source := fmt.Sprintf(`
local variant = %s
local opts = { sigma1 = variant.sigma1, big_sigma0 = variant.big_sigma0, ch = variant.ch, k = variant.k, ipad = 82, opad = 108 }
pulse.log(pulse.crypto.hmac_sha512("", "secret-key", opts))
pulse.log(pulse.crypto.hmac_sha512("", %q, opts))
pulse.log(pulse.crypto.hmac_sha512("abc", "secret-key", opts))
pulse.log(pulse.crypto.hmac_sha512("abc", %q, opts))
pulse.log(pulse.crypto.hmac_sha512(%q, "secret-key", opts))
pulse.log(pulse.crypto.hmac_sha512(%q, %q, opts))
`, cryptoVariantOptsLua, longKey, longKey, long, long, longKey)
	cryptoLogLines(t, source,
		"out eceaef612f1217321ab7375e8f09e5d5fc40f442a211bceffd0fb9b6527533123f31489753bc95017e41c7da4e664b1a0708c22d78084d868db29f6c53ed63e1",
		"out 4fcdd36cd75f4146e452f7253d7b986aad115f37574f520fcc6c8cb6f44c92310d68486a9acb629c8359d3ddf3f249343b20918df1e2ce046ff5afacf40fe72a",
		"out 49a6ead92059477aa529522e7fabde8dfd70c57a6fed44c93094241c2334f28ed36cc06c6104dee3d87689f3e3d8d15d9fcac2621c891827ad194629a1e0b207",
		"out 0ef43b8a7cfd4645783276a52474f05e95368d79657a846a3c756b21b99e08f5166c1f0346630b67deadca51d295d6e7c6e30fc16746b18cdfeed6001148c1a4",
		"out 05be640340ab65fa51325e1c58ac701499e15ae2088c964d04afc79c35b87c024825bdf79e1e461ef45b89230b74f95c9abed1b9236258a880cf27f17c8a652c",
		"out 6aa29b821e4a7448c8be6a682be301b05a0cf9fa6b4f49cfab49e7c26e193678be778e9e2e5a91d61f5198815a25cecf84e32519baf6c83c09ce67dc5181ce2c",
	)
}

func cryptoEE2(text string) []byte {
	raw := []byte(text)
	cut := len(raw)
	for i, b := range raw {
		if b == 0 {
			cut = i
			break
		}
	}
	if cut > 127 {
		cut = 127
	}
	out := make([]byte, cut)
	copy(out, raw[:cut])
	for i := 0; i < cut; i++ {
		b := out[i]
		v := (b & 127) ^ 55
		if v == 0 || (i+1)%3 == 0 {
			v = ((b & 7) << 4) ^ 55
		}
		out[i] = v
	}
	return out
}

func cryptoEE3(text string) []byte {
	out := cryptoEE2(text)
	for i := 0; i < len(out); i++ {
		b := out[i]
		v := (b & 127) ^ 70
		if v == 0 || (i+1)%5 == 0 {
			v = ((b & 31) << 2) ^ 70
		}
		out[i] = v
	}
	return out
}

func TestSignVectorHkeyAndVariantDigest(t *testing.T) {
	path := "/task/sign_v4/get_sign_state"
	time := "1700000000"
	device := "abc123-1"
	osVersion := "17"
	version := "1.3.398"
	norm := path + "/"
	hkeyMessage := norm + time + device
	e2 := cryptoEE2(norm + time)
	e3 := cryptoEE3(device + osVersion + version)
	if got := hex.EncodeToString(e2); got != "184327445c47445e47596857031847524347445e47596807435677521827470737070737070737" {
		t.Fatalf("eE2 = %s", got)
	}
	if got := hex.EncodeToString(e3); got != "1013414052415c40615a4011425f5a4849" {
		t.Fatalf("eE3 = %s", got)
	}
	source := fmt.Sprintf(`
local hkey = "LFEJGJJOKCEHODNMNFIKKONFBKIHJFKB"
local mac = pulse.crypto.hmac_sha512(%q, hkey)
pulse.log(string.format("%%X", pulse.crypto.crc32(pulse.encode.hex_dec(mac), 2292495776)))
pulse.log(string.format("%%X", pulse.crypto.crc32(pulse.encode.hex_dec(mac), -2002471520)))
local variant = %s
local opts = { sigma1 = variant.sigma1, big_sigma0 = variant.big_sigma0, ch = variant.ch, k = variant.k, ipad = 82, opad = 108 }
local digest = pulse.crypto.hmac_sha512(pulse.encode.hex_dec(%q), pulse.encode.hex_dec(%q), opts)
pulse.log(digest)
pulse.log(string.format("%%X", pulse.crypto.crc32(digest, 2905932432)))
`, hkeyMessage, cryptoVariantOptsLua, hex.EncodeToString(e3), hex.EncodeToString(e2))
	cryptoLogLines(t, source,
		"out 457D4D8E",
		"out 457D4D8E",
		"out bac22d3ebdd186490f791bb16525bc4a30c4f17873da4217d92d4de06fa4794ac8eefd5eb2d984fd71d6df4f9be2125632c0b422b1901f4d1d85af194b3a3e97",
		"out B5526F03",
	)
}

func TestCRC32Vectors(t *testing.T) {
	long := cryptoLongMessage
	source := fmt.Sprintf(`
pulse.log(string.format("%%.0f", pulse.crypto.crc32("123456789")))
pulse.log(string.format("%%.0f", pulse.crypto.crc32("")))
pulse.log(string.format("%%.0f", pulse.crypto.crc32("abc")))
pulse.log(string.format("%%.0f", pulse.crypto.crc32(%q)))
pulse.log(string.format("%%.0f", pulse.crypto.crc32("abc", -2002471520)))
pulse.log(string.format("%%.0f", pulse.crypto.crc32("abc", 2292495776)))
pulse.log(string.format("%%.0f", pulse.crypto.crc32(%q, -2002471520)))
pulse.log(string.format("%%.0f", pulse.crypto.crc32("abc", -1389034864)))
pulse.log(string.format("%%.0f", pulse.crypto.crc32(%q, -1389034864)))
pulse.log(string.format("%%.0f", pulse.crypto.crc32("123456789", 3988292384)))
pulse.log(string.format("%%.0f", pulse.crypto.crc32("123456789", -306674912)))
`, long, long, long)
	cryptoLogLines(t, source,
		"out 3421780262",
		"out 0",
		"out 891568578",
		"out 443331522",
		"out 1505074317",
		"out 1505074317",
		"out 630880566",
		"out 3964524953",
		"out 605013882",
		"out 3421780262",
		"out 3421780262",
	)
}

func TestCRC32PolyValidation(t *testing.T) {
	cases := []struct {
		name string
		call string
		want string
	}{
		{"小数", `pulse.crypto.crc32("a", 1.5)`, "必须是 [-2147483648, 4294967295] 范围内的整数"},
		{"超上界", `pulse.crypto.crc32("a", 4294967296)`, "必须是 [-2147483648, 4294967295] 范围内的整数"},
		{"超下界", `pulse.crypto.crc32("a", -2147483649)`, "必须是 [-2147483648, 4294967295] 范围内的整数"},
		{"非数字", `pulse.crypto.crc32("a", "x")`, "必须是 [-2147483648, 4294967295] 范围内的整数"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cryptoError(t, tc.call+"\n", tc.want)
		})
	}
}

func TestRSAEncryptDecrypt(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatalf("生成 RSA 密钥失败: %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatalf("编码公钥失败: %v", err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(der)
	wrapped := wrapBase64(pubB64, 64)
	plain := "hello rsa 你好"
	source := fmt.Sprintf(`
pulse.log(pulse.crypto.rsa_encrypt(%q, %q))
pulse.log(pulse.crypto.rsa_encrypt(%q, %q))
`, pubB64, plain, wrapped, plain)
	res, lines := runCryptoScript(t, "rsa-ok", source)
	if res.Status != StatusOK {
		t.Fatalf("状态 %s，错误 %s", res.Status, res.Error)
	}
	if len(lines) != 2 {
		t.Fatalf("日志行 = %v，期望 2 行", lines)
	}
	for i, line := range lines {
		encoded := strings.TrimPrefix(line, "out ")
		if strings.ContainsAny(encoded, "\r\n") {
			t.Errorf("第 %d 个密文包含换行: %q", i+1, encoded)
		}
		ciphertext, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			t.Fatalf("第 %d 个密文不是标准 base64: %v", i+1, err)
		}
		decrypted, err := rsa.DecryptPKCS1v15(rand.Reader, key, ciphertext)
		if err != nil {
			t.Fatalf("第 %d 个密文解密失败: %v", i+1, err)
		}
		if string(decrypted) != plain {
			t.Errorf("第 %d 个解密结果 = %q，期望 %q", i+1, decrypted, plain)
		}
	}
}

func wrapBase64(text string, width int) string {
	var builder strings.Builder
	for len(text) > width {
		builder.WriteString(text[:width])
		builder.WriteString("\n")
		text = text[width:]
	}
	builder.WriteString(text)
	return builder.String()
}

func TestRSAEncryptValidation(t *testing.T) {
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("生成 ECDSA 密钥失败: %v", err)
	}
	ecDER, err := x509.MarshalPKIXPublicKey(&ecKey.PublicKey)
	if err != nil {
		t.Fatalf("编码 ECDSA 公钥失败: %v", err)
	}
	ecB64 := base64.StdEncoding.EncodeToString(ecDER)

	rsaKey, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatalf("生成 RSA 密钥失败: %v", err)
	}
	rsaDER, err := x509.MarshalPKIXPublicKey(&rsaKey.PublicKey)
	if err != nil {
		t.Fatalf("编码 RSA 公钥失败: %v", err)
	}
	rsaB64 := base64.StdEncoding.EncodeToString(rsaDER)
	tooLong := strings.Repeat("a", 200)

	cases := []struct {
		name string
		call string
		want string
	}{
		{"base64 非法", fmt.Sprintf(`pulse.crypto.rsa_encrypt(%q, "x")`, "!!!notbase64"), "不是合法的 base64"},
		{"DER 非法", fmt.Sprintf(`pulse.crypto.rsa_encrypt(%q, "x")`, base64.StdEncoding.EncodeToString([]byte("not der"))), "不是合法的 X.509 SubjectPublicKeyInfo DER"},
		{"非 RSA 公钥", fmt.Sprintf(`pulse.crypto.rsa_encrypt(%q, "x")`, ecB64), "不是 RSA 公钥"},
		{"明文过长", fmt.Sprintf(`pulse.crypto.rsa_encrypt(%q, %q)`, rsaB64, tooLong), "超过该 1024 位 RSA 公钥"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cryptoError(t, tc.call+"\n", tc.want)
		})
	}
}

func TestGzipRoundTrip(t *testing.T) {
	inputs := []string{"", "hello gzip 你好"}
	for _, input := range inputs {
		source := fmt.Sprintf(`pulse.log(pulse.encode.base64_enc(pulse.encode.gzip(%q)))`+"\n", input)
		res, lines := runCryptoScript(t, "gzip", source)
		if res.Status != StatusOK {
			t.Fatalf("状态 %s，错误 %s", res.Status, res.Error)
		}
		if len(lines) != 1 {
			t.Fatalf("日志行 = %v，期望 1 行", lines)
		}
		compressed, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(lines[0], "out "))
		if err != nil {
			t.Fatalf("gzip 输出不是合法 base64: %v", err)
		}
		reader, err := gzip.NewReader(bytes.NewReader(compressed))
		if err != nil {
			t.Fatalf("gzip 解压初始化失败（输入 %q）: %v", input, err)
		}
		plain, err := io.ReadAll(reader)
		if err != nil {
			t.Fatalf("gzip 解压失败（输入 %q）: %v", input, err)
		}
		if err := reader.Close(); err != nil {
			t.Fatalf("gzip 解压收尾失败（输入 %q）: %v", input, err)
		}
		if string(plain) != input {
			t.Errorf("gzip 解压结果 = %q，期望 %q", plain, input)
		}
	}
}
