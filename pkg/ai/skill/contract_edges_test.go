package skill

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-agent/pkg/ai/tools"
	"tellurion-agent/pkg/aistore"
)

// 本文件补契约里的**边界语义**：产物字段类型、摘要退化、时钟注入，以及
// 「拒绝路径上审计同时失败」这种双错误的合成。它们不是凑覆盖率的分支，
// 而是排障时最先被问到的那几条口径。

func TestSkillOutputTypes(t *testing.T) {
	cases := []struct {
		name      string
		fieldType string
		value     interface{}
		wantOK    bool
	}{
		{"string", "string", "x", true},
		{"string 收到数字", "string", 1.0, false},
		{"bool", "bool", true, true},
		{"float 收到字符串", "float", "1", false},
		{"number 收 int32", "number", int32(3), true},
		{"int 收 int64", "int", int64(7), true},
		{"int 收小数", "int", 1.5, false},
		{"int 收 json.Number", "int", json.Number("9"), true},
		{"[]string", "[]string", []string{"a"}, true},
		{"[]string 收 []interface{}", "[]string", []interface{}{"a", "b"}, true},
		{"[]string 收混型", "[]string", []interface{}{"a", 1}, false},
		{"array 收切片", "array", []interface{}{1, 2}, true},
		{"array 收字符串", "array", "x", false},
		{"object", "object", map[string]interface{}{"a": 1}, true},
		{"object 收标量", "object", 1.0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			spec := baseSpec()
			spec.Output = tools.OutputSchema{
				Type:   "object",
				Fields: []tools.OutputField{{Name: "v", Type: c.fieldType}},
			}
			require.NoError(t, spec.Validate())

			err := spec.validateOutput(map[string]interface{}{"v": c.value})
			if c.wantOK {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrOutputSchema))
			assert.Contains(t, err.Error(), "v", "违规记录要点名字段")
		})
	}

	t.Run("字段缺失与 null 同义", func(t *testing.T) {
		spec := baseSpec()
		err := spec.validateOutput(map[string]interface{}{"total_return": nil, "total_trades": 1})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "total_return")
	})

	t.Run("锁定参数空键 ⇒ 声明不合法", func(t *testing.T) {
		spec := baseSpec()
		spec.LockedParams["  "] = 1
		err := spec.Validate()
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrInvalidSpec))
	})
}

func TestSkillHostClock(t *testing.T) {
	reg, _ := newRegistry(t)
	sink := &fakeSink{}
	started := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	host, err := NewHost(reg, sink)
	require.NoError(t, err)
	host.WithClock(func() time.Time { return started })

	res, err := host.Invoke(context.Background(), baseSpec(), baseRun())
	require.NoError(t, err)
	assert.Zero(t, res.Duration, "注入固定时钟后耗时必须为 0，不能读墙钟")
	require.Len(t, sink.records, 1)
	assert.True(t, sink.records[0].StartedAt.Equal(started), "started_at 必须取注入时钟")
}

func TestSkillNormalizeOutput(t *testing.T) {
	t.Run("结构体产物按 JSON 形状规整", func(t *testing.T) {
		type report struct {
			TotalReturn float64 `json:"total_return"`
			TotalTrades int     `json:"total_trades"`
		}
		output, err := normalizeOutput(report{TotalReturn: 0.1, TotalTrades: 3})
		require.NoError(t, err)
		assert.Equal(t, 0.1, output["total_return"])
		assert.Equal(t, 3.0, output["total_trades"])
	})

	t.Run("不可序列化 ⇒ ErrOutputSchema", func(t *testing.T) {
		_, err := normalizeOutput(make(chan int))
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrOutputSchema))
	})

	t.Run("null 不是产物", func(t *testing.T) {
		_, err := normalizeOutput(nil)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrOutputSchema))
	})
}

func TestSkillDigestEdges(t *testing.T) {
	t.Run("nil 记空摘要", func(t *testing.T) {
		assert.Empty(t, digestOf(nil))
	})

	t.Run("不可 JSON 化如实标注", func(t *testing.T) {
		assert.Equal(t, "<unhashable>", digestOf(map[string]interface{}{"f": func() {}}))
	})

	t.Run("规范化失败返回错误而不是凑一个哈希", func(t *testing.T) {
		_, err := canonicalHash(map[string]interface{}{"f": func() {}})
		require.Error(t, err)
	})
}

func TestSkillComposeArgs_Collision(t *testing.T) {
	_, err := baseSpec().composeArgs(map[string]interface{}{"commission_rate": 0.0})
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrLockedParamOverride))
}

func TestSkillRepro_UnhashableArgs(t *testing.T) {
	_, err := BuildRepro(baseSpec(), baseRun(), map[string]interface{}{"f": func() {}})
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrNotReproducible))
}

func TestSkillReject_AuditFailureKeepsBothErrors(t *testing.T) {
	reg, _ := newRegistry(t)
	sink := &fakeSink{err: errors.New("db down")}
	host, err := NewHost(reg, sink)
	require.NoError(t, err)

	spec := baseSpec()
	spec.Tool = ""
	_, err = host.Invoke(context.Background(), spec, baseRun())
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrInvalidSpec), "拒绝原因不能被审计故障吞掉：%v", err)
	assert.True(t, errors.Is(err, ErrSkillAuditUnavailable), "审计故障也要带出：%v", err)
	assert.Equal(t, 1, sink.attempts)
}

// TestSkillAuditRecordShape 钉住审计行的取值口径：没有产物就不伪造产物摘要。
func TestSkillAuditRecordShape(t *testing.T) {
	reg, tool := newRegistry(t)
	tool.err = errors.New("core 502")
	sink := &fakeSink{}
	host, err := NewHost(reg, sink)
	require.NoError(t, err)

	_, err = host.Invoke(context.Background(), baseSpec(), baseRun())
	require.Error(t, err)
	require.Len(t, sink.records, 1)
	rec := sink.records[0]
	assert.Equal(t, aistore.SkillOutcomeError, rec.Outcome)
	assert.Empty(t, rec.OutputDigest, "没有产物就没有产物摘要")
	assert.Equal(t, "run-1", rec.RunID)
	assert.Equal(t, "1.0.0", rec.SkillVersion)
	assert.Equal(t, "bt-2026.12", rec.ModelVersion)
}
