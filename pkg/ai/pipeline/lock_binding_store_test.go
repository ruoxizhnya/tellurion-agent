package pipeline

// 跨进程锁绑定台账的闸门判据（V-40 · 候选 A 的持久化腿）：
//
//  1. 台账报冲突 ⇒ 按 locked_params_drift 在**出网前**拒，零请求；
//  2. 台账读不到 / 写不进 ⇒ 同样拒跑（不把「读失败」当成「没有冲突」）；
//  3. 台账正常 ⇒ 绑定内容与本次派生出的锁逐项一致。
//
// 这三条一起把「把冲突检测改成覆盖写」「把读不到当无冲突」「把执行前拒改成
// 事后记日志」三种改坏都钉成红色。

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-agent/pkg/ai/client"
	"tellurion-agent/pkg/aistore"
)

// fakeLockStore 是可编程的绑定台账：只记录调用与返回预设错误。
type fakeLockStore struct {
	mu   sync.Mutex
	err  error
	seen []aistore.LockBinding
}

func (f *fakeLockStore) BindLock(_ context.Context, b aistore.LockBinding) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen = append(f.seen, b)
	return f.err
}

func (f *fakeLockStore) bindings() []aistore.LockBinding {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]aistore.LockBinding(nil), f.seen...)
}

func TestPipeline_LockStoreConflictRejectsBeforeDispatch(t *testing.T) {
	store := &fakeLockStore{err: aistore.ErrLockBindingConflict}
	p := NewPipeline(WithLockBindingStore(store))
	runner := &lockRecordingRunner{}

	result, err := p.ExecuteFromYAML(context.Background(),
		lockYAMLForPipeline("lock_store_conflict", pipelineFullLockBlock), runner)
	require.Error(t, err)
	assert.True(t, errors.Is(err, client.ErrLockedParamsDrift),
		"台账冲突必须按 locked_params_drift 分类：%v", err)
	assert.Empty(t, runner.requests(), "台账冲突必须在出网前拒，一个请求都不许发")
	require.NotNil(t, result)
	assert.Nil(t, result.Lock, "被拒的锁不许记成一次有效声明")
	require.Len(t, store.bindings(), 1, "先查台账再决定是否开跑")
}

func TestPipeline_LockStoreUnavailableFailsClosed(t *testing.T) {
	// 「读不到绑定表」不是「没有冲突」：连不上 / 表缺时必须拒跑。
	store := &fakeLockStore{err: errors.New(`relation "ai.lock_bindings" does not exist`)}
	p := NewPipeline(WithLockBindingStore(store))
	runner := &lockRecordingRunner{}

	result, err := p.ExecuteFromYAML(context.Background(),
		lockYAMLForPipeline("lock_store_unavailable", pipelineFullLockBlock), runner)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ai.lock_bindings", "错误必须点名读不到的台账")
	assert.Empty(t, runner.requests(), "台账不可用时拒绝开跑")
	require.NotNil(t, result)
	assert.Nil(t, result.Lock)
}

func TestPipeline_LockStoreRecordsDerivedBinding(t *testing.T) {
	store := &fakeLockStore{}
	p := NewPipeline(WithLockBindingStore(store))
	runner := &lockRecordingRunner{}

	yamlStr := lockYAMLForPipeline("lock_store_ok",
		"  fill_timing: same_close\n  slippage_rate: 0.0005\n  commission_rate: 0.0002\n")
	result, err := p.ExecuteFromYAML(context.Background(), yamlStr, runner)
	require.NoError(t, err)
	require.NotNil(t, result.Lock)

	bindings := store.bindings()
	require.Len(t, bindings, 1)
	assert.Equal(t, result.Lock.StrategyVersion, bindings[0].StrategyVersion)
	assert.Equal(t, result.Lock.Fingerprint, bindings[0].Fingerprint)
	assert.Equal(t, "same_close", bindings[0].FillTiming)
	assert.Equal(t, 0.0005, bindings[0].SlippageRate)
	assert.Equal(t, 0.0002, bindings[0].CommissionRate)

	// 台账记下的是「同一份锁」，而出网体也是同一份。
	require.Len(t, runner.requests(), 1)
	assert.Equal(t, bindings[0].FillTiming, runner.requests()[0].FillTiming)
}
