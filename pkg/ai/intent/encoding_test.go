package intent

// DD-09 ①：入口编码校验。
//
// S1 百轮预跑实测：PowerShell 5 按 GBK 读无 BOM 脚本，UTF-8 中文 description
// 变成「合法 UTF-8 的乱码」发到服务端，规则匹配落到 default → custom，
// 整轮在 Stage 3 报「only expression-type strategies are supported」。
// 这里守的是：这类输入必须在进入意图解析前被点名拒绝，而不是被当成
// 一条「看不懂的中文」静默走默认分支。

import (
	"context"
	"net/http"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

// gbkMisdecoded 构造「UTF-8 字节被按 GBK 解码」的乱码形态。
//
// 与 S1 预跑现场同源：PowerShell 5 读无 BOM 脚本时按本地代码页解释 UTF-8
// 字节，得到的字符串再以 UTF-8 发给我们 —— 所以它是**合法 UTF-8**，
// 只是内容被错误转码。只判 utf8.Valid 是拦不住的。
func gbkMisdecoded(t *testing.T, s string) string {
	t.Helper()
	out, _, err := transform.Bytes(simplifiedchinese.GBK.NewDecoder(), []byte(s))
	require.NoError(t, err, "夹具构造失败：%q 的 UTF-8 字节不能被完整按 GBK 解码", s)
	require.True(t, utf8.ValidString(string(out)))
	require.NotEqual(t, s, string(out))
	return string(out)
}

func TestValidateDescriptionEncoding_RejectsGBKMisdecodedChinese(t *testing.T) {
	mojibake := gbkMisdecoded(t, "动量策略")
	require.NotContains(t, mojibake, "动量", "夹具必须真的面目全非，否则证明不了识别规则")

	err := ValidateDescriptionEncoding(mojibake)
	require.Error(t, err, "GBK 误解码的产物必须被拒绝")
	assert.ErrorIs(t, err, ErrDescriptionEncoding)
	assert.Contains(t, err.Error(), "疑似非 UTF-8 编码或已被错误转码",
		"错误必须点名这是编码问题，调用方才知道该改输入而不是改策略")
}

func TestValidateDescriptionEncoding_AcceptsNormalChinese(t *testing.T) {
	cases := []string{
		"做一个动量策略",
		"20日动量策略，在沪深300中选出最强10只股票",
		"mean reversion on CSI500 with RSI 30/70",
		"多因子：动量 + 低波，5 日调仓",
	}
	for _, s := range cases {
		assert.NoError(t, ValidateDescriptionEncoding(s), "正常中文/英文不得被误伤：%q", s)
	}
}

func TestValidateDescriptionEncoding_RejectsInvalidUTF8Bytes(t *testing.T) {
	// 「动量」的 GBK 字节原样发上来：不是合法 UTF-8，无法解码。
	raw := string([]byte{0xB6, 0xAF, 0xC1, 0xBF})
	err := ValidateDescriptionEncoding(raw)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrDescriptionEncoding)
	assert.Contains(t, err.Error(), "疑似非 UTF-8 编码或已被错误转码")
}

func TestValidateDescriptionEncoding_RejectsReplacementChar(t *testing.T) {
	// json.Unmarshal 会把非法字节替换成 U+FFFD —— 字节已经丢了，不能当作
	// 一段「看不懂的中文」继续往下走。
	err := ValidateDescriptionEncoding("动量\ufffd策略")
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrDescriptionEncoding)
	assert.Contains(t, err.Error(), "U+FFFD")
}

func TestValidateDescriptionEncoding_AcceptsNonGBKExpandableText(t *testing.T) {
	// GBK 编不出来的字符（emoji）恰恰证明「这不是 GBK 误解码的产物」，
	// 不能因为含非 ASCII 就拒绝。
	assert.NoError(t, ValidateDescriptionEncoding("动量策略 🚀"))
}

func TestValidateDescriptionEncoding_EmptyIsNotAnEncodingProblem(t *testing.T) {
	// 空串由「description 必填」那条规则处理；这里不该越权报编码错。
	assert.NoError(t, ValidateDescriptionEncoding(""))
	assert.NoError(t, ValidateDescriptionEncoding("   "))
}

// TestLooksLikeChineseText 直接钉判据的边界：中文标点算正常文本，
// 其他脚本/符号不算 —— 它是「还原结果是否像一段中文」的唯一尺子。
func TestLooksLikeChineseText(t *testing.T) {
	assert.True(t, looksLikeChineseText("动量策略，低波20日"))
	assert.True(t, looksLikeChineseText("动量策略\n第二行"))
	assert.False(t, looksLikeChineseText("动量策略🚀"), "emoji 不是正常中文文本的组成部分")
	assert.False(t, looksLikeChineseText("abc"), "至少要有 2 个汉字才算「像中文」")
}

func TestParseDetailed_RejectsMisdecodedDescription(t *testing.T) {
	p := NewParserWithClient(nil)
	mojibake := gbkMisdecoded(t, "动量策略")

	intent, _, err := p.ParseDetailed(context.Background(), mojibake)
	require.Error(t, err, "乱码必须在进入规则解析前被拒绝")
	assert.Nil(t, intent)
	assert.ErrorIs(t, err, ErrDescriptionEncoding)
}

// TestParseDetailed_MalformedLLMJSONIsRecordedAsFailed 守第三类缺口：
// LLM 返回坏 JSON 时，意图增强必须降级留痕（failed + 可判定原因），
// 而不是让坏回包把规则结果一起带走。
func TestParseDetailed_MalformedLLMJSONIsRecordedAsFailed(t *testing.T) {
	p := newParserAgainst(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// S1 现场同款坏回包：键值对之后多了一个裸 token。
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"{\"strategy_type\":\"momentum\" 2}"}}]}`))
	})

	it, enhancement, err := p.ParseDetailed(context.Background(), "动量策略")
	require.NoError(t, err, "降级不等于失败：规则结果仍可用")
	require.NotNil(t, it)
	assert.Equal(t, StrategyTypeMomentum, it.StrategyType)
	assert.Equal(t, "failed", enhancement.State)
	assert.Contains(t, enhancement.Reason, "failed to parse LLM response",
		"原因要可判定，而不是一句「增强失败」")
}
