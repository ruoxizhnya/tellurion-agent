package skill

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ─── I-V40.P5 · 版本与复现（E-V40-3）─────────────────────────────────

func TestSkillRepro(t *testing.T) {
	t.Run("同输入重复调用 ⇒ 同一指纹", func(t *testing.T) {
		args1, err := baseSpec().composeArgs(baseRun().Inputs)
		require.NoError(t, err)
		args2, err := baseSpec().composeArgs(baseRun().Inputs)
		require.NoError(t, err)

		first, err := BuildRepro(baseSpec(), baseRun(), args1)
		require.NoError(t, err)
		second, err := BuildRepro(baseSpec(), baseRun(), args2)
		require.NoError(t, err)

		assert.Equal(t, first.Fingerprint, second.Fingerprint)
		assert.Len(t, first.Fingerprint, 64)
		assert.Len(t, first.ParamsHash, 64)
	})

	t.Run("参数字典序无关：插入顺序不同不改变指纹", func(t *testing.T) {
		spec := baseSpec()
		spec.LockedParams = map[string]interface{}{"slippage_rate": 0.001, "commission_rate": 0.0003}
		args, err := spec.composeArgs(baseRun().Inputs)
		require.NoError(t, err)

		reference, err := BuildRepro(baseSpec(), baseRun(), args)
		require.NoError(t, err)
		got, err := BuildRepro(spec, baseRun(), args)
		require.NoError(t, err)
		assert.Equal(t, reference.Fingerprint, got.Fingerprint)
	})

	t.Run("输入变化 ⇒ 指纹变化", func(t *testing.T) {
		base, err := baseSpec().composeArgs(baseRun().Inputs)
		require.NoError(t, err)
		reference, err := BuildRepro(baseSpec(), baseRun(), base)
		require.NoError(t, err)

		run := baseRun()
		run.Inputs["stock_pool"] = []string{"600000.SH"}
		args, err := baseSpec().composeArgs(run.Inputs)
		require.NoError(t, err)
		changed, err := BuildRepro(baseSpec(), run, args)
		require.NoError(t, err)

		assert.NotEqual(t, reference.ParamsHash, changed.ParamsHash)
		assert.NotEqual(t, reference.Fingerprint, changed.Fingerprint)
	})

	t.Run("锁定参数变化 ⇒ 指纹变化（版本未变也一样）", func(t *testing.T) {
		run := baseRun()
		args, err := baseSpec().composeArgs(run.Inputs)
		require.NoError(t, err)
		reference, err := BuildRepro(baseSpec(), run, args)
		require.NoError(t, err)

		spec := baseSpec()
		spec.LockedParams["slippage_rate"] = 0.002
		args, err = spec.composeArgs(run.Inputs)
		require.NoError(t, err)
		changed, err := BuildRepro(spec, run, args)
		require.NoError(t, err)

		assert.NotEqual(t, reference.Fingerprint, changed.Fingerprint)
	})

	t.Run("模型版本变化 ⇒ 指纹变化", func(t *testing.T) {
		args, err := baseSpec().composeArgs(baseRun().Inputs)
		require.NoError(t, err)
		reference, err := BuildRepro(baseSpec(), baseRun(), args)
		require.NoError(t, err)

		run := baseRun()
		run.ModelVersion = "bt-2026.13"
		changed, err := BuildRepro(baseSpec(), run, args)
		require.NoError(t, err)
		assert.NotEqual(t, reference.Fingerprint, changed.Fingerprint)
	})

	t.Run("版本坐标缺失 ⇒ 不可复现", func(t *testing.T) {
		args, err := baseSpec().composeArgs(baseRun().Inputs)
		require.NoError(t, err)

		spec := baseSpec()
		spec.Version = ""
		_, err = BuildRepro(spec, baseRun(), args)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrNotReproducible))

		spec = baseSpec()
		spec.Tool = ""
		_, err = BuildRepro(spec, baseRun(), args)
		require.Error(t, err)

		spec = baseSpec()
		spec.Name = ""
		_, err = BuildRepro(spec, baseRun(), args)
		require.Error(t, err)

		run := baseRun()
		run.ModelVersion = ""
		_, err = BuildRepro(baseSpec(), run, args)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrNotReproducible))
	})

	t.Run("金标向量：同一份声明与输入的指纹固定", func(t *testing.T) {
		args, err := baseSpec().composeArgs(baseRun().Inputs)
		require.NoError(t, err)
		repro, err := BuildRepro(baseSpec(), baseRun(), args)
		require.NoError(t, err)

		// 改这里等于改指纹口径：任何会让历史结果失去可复现性的调整都必须
		// 被显式看见（技能版本升号是其中一条）。
		assert.Equal(t, reproGoldenFingerprint, repro.Fingerprint)
		assert.Equal(t, reproGoldenParamsHash, repro.ParamsHash)
	})
}

// 金标向量（2026-12-01 由同一份夹具实跑得到）。
const (
	reproGoldenFingerprint = "2b355763a231ca361e2498ac8cad492ed9bbb0a8e190c832573dae0db937cefa"
	reproGoldenParamsHash  = "1e20eec84a9caad85f3660437c1e107121ba9ef159d9b5538b149e535d98ffad"
)
