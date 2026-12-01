// Package intent 的入口编码闸（DD-09 ①）。
//
// 为什么不是「含非 ASCII 就拒」：正常中文描述本来就全是非 ASCII，那会把
// 半分输入面直接砍掉。真正要识别的是**一种特定事故**——UTF-8 字节被按
// GBK 解释后，又当作 UTF-8 文本发上来（PowerShell 5 读无 BOM 脚本的默认
// 行为）。这种乱码是合法 UTF-8，utf8.Valid 拦不住，但在字节层可逆：
//
//	乱码 M --GBK 编码--> 原 UTF-8 字节 B --UTF-8 解码--> 通顺中文 S
//
// 判据因此是「可逆性」而不是「字符集」：
//  1. 输入的字节流必须先是合法 UTF-8，且不含 U+FFFD（字节已丢就无从还原）；
//  2. M 能按 GBK 完整编码（含 emoji 等 GBK 表外字符 ⇒ 不是 GBK 误解码）；
//  3. 编码得到的字节 B 恰好是合法 UTF-8（正常中文的 GBK 字节几乎不可能满足，
//     GBK 双字节里 0x81–0xBF 的落点与 UTF-8 续字节要求大量冲突）；
//  4. B 解出的 S 像一段正常中文（Han 为主、允许 ASCII 与中文标点、至少 2 个汉字），
//     且与 M 不同。
//
// 残留风险如实登记：极短输入（约 3 个汉字）的 GBK 字节理论上可能恰好构成
// 两段合法 UTF-8 汉字序列，从而被误判。这个概率远低于「误放行整段乱码」的
// 代价，按 fail-closed 取舍；错误信息明确要求以 UTF-8 重发，用户可立即自救。
package intent

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"

	"tellurion-agent/pkg/ai/diag"
)

// ErrDescriptionEncoding 表示 description 在入口就不可用：不是合法 UTF-8，
// 或已被错误转码。调用方据此返回 400（重试无意义，必须改输入）。
var ErrDescriptionEncoding = errors.New("描述疑似非 UTF-8 编码或已被错误转码")

// ValidateDescriptionEncoding 在进入意图解析前校验 description 的字符集与
// 可解码性。返回的错误包装 ErrDescriptionEncoding，可用 errors.Is 判定。
func ValidateDescriptionEncoding(text string) error {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	if !utf8.ValidString(text) {
		return encodingError("字节序列不是合法 UTF-8（疑似本地代码页的原始字节被直接发送）")
	}
	if strings.ContainsRune(text, utf8.RuneError) {
		return encodingError("含 U+FFFD 替换字符（转码过程中字节已丢失）")
	}
	if isASCII(text) {
		return nil
	}

	// 反向还原：M --GBK 编码--> B。编不出来（如 emoji）就说明它不是
	// 「UTF-8 被当成 GBK」的产物。
	gbkBytes, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(text))
	if err != nil || !utf8.Valid(gbkBytes) {
		return nil
	}
	decoded := string(gbkBytes)
	if decoded == text || !looksLikeChineseText(decoded) {
		return nil
	}
	return encodingError("按 GBK 重新编码后再以 UTF-8 解码可还原出一段通顺中文，说明字节曾被按 GBK 解释")
}

func encodingError(reason string) error {
	return diag.WithCause(diag.OwnerUserInput, "intent.parse",
		"字段 description",
		"描述疑似非 UTF-8 编码或已被错误转码："+reason,
		"把脚本/请求体保存为 UTF-8（无 BOM 时显式按 UTF-8 读取）后重试",
		ErrDescriptionEncoding)
}

func isASCII(s string) bool {
	for _, r := range s {
		if r >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// looksLikeChineseText 判断一段文本是否像正常中文描述：
// 只允许汉字、ASCII 可打印字符/空白、中文标点，且至少 2 个汉字。
func looksLikeChineseText(s string) bool {
	han := 0
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Han, r):
			han++
		case r == '\n' || r == '\r' || r == '\t':
		case r >= 0x20 && r < 0x7f:
		case isCJKPunctuation(r):
		default:
			return false
		}
	}
	return han >= 2
}

func isCJKPunctuation(r rune) bool {
	return strings.ContainsRune("，。、；：！？（）《》“”‘’【】「」—…·～￥", r)
}
