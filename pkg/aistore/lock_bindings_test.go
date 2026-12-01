package aistore

// 锁绑定台账的库侧判据（V-40 · 候选 A 的持久化腿）：
//
//  1. 同版本同指纹幂等；同版本异指纹 ⇒ ErrLockBindingConflict；
//  2. 冲突之后回读，绑定仍是**第一份**（只增不改，覆盖写必须红）；
//  3. 换一条连接（等价于换进程）仍能看见第一份 —— 跨进程不是进程内缓存；
//  4. 连不上时必须返回 error：读失败不得伪装成「没有绑定」。

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	kitdb "github.com/ruoxizhnya/tellurion-kit/db"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func requireTestDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_DSN")
	if strings.TrimSpace(dsn) == "" {
		t.Skip("TEST_DATABASE_DSN 未设置：跳过真库腿（本地 docker compose 起库后指定 DSN 可跑）")
	}
	return dsn
}

func TestLockBindings_ConflictAndAppendOnly(t *testing.T) {
	ctx := context.Background()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	version := "itest-lock|" + suffix

	pool1 := connectExperiencePool(t)
	defer pool1.Close()
	store1 := NewStoreWithPool(pool1)
	defer func() {
		_, _ = pool1.Exec(ctx, `DELETE FROM ai.lock_bindings WHERE strategy_version = $1`, version)
	}()

	first := LockBinding{
		StrategyVersion: version,
		Fingerprint:     "fp-first",
		FillTiming:      "next_open",
		SlippageRate:    0.001,
		CommissionRate:  0.0003,
		RunID:           "itest-run-a",
	}
	require.NoError(t, store1.BindLock(ctx, first))
	assert.NoError(t, store1.BindLock(ctx, first), "同版本同指纹必须幂等")

	second := first
	second.Fingerprint = "fp-second"
	second.FillTiming = "same_close"
	err := store1.BindLock(ctx, second)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrLockBindingConflict),
		"同版本异指纹必须按冲突分类：%v", err)

	// 只增不改：冲突之后回读，仍是第一份。
	fp, ok, err := store1.LockBindingFor(ctx, version)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "fp-first", fp, "绑定被覆盖了 —— 覆盖写就是把冲突抹平")

	// 换一条连接（等价于另一个进程）仍看得见第一份，冲突照样成立。
	pool2 := connectExperiencePool(t)
	defer pool2.Close()
	store2 := NewStoreWithPool(pool2)
	err = store2.BindLock(ctx, second)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrLockBindingConflict), "跨连接（跨进程）也必须发现冲突")

	fp2, ok, err := store2.LockBindingFor(ctx, version)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "fp-first", fp2)

	// 没绑定过的版本：ok=false 且不是错误（「确实没有」与「读不到」要能分开）。
	_, ok, err = store2.LockBindingFor(ctx, "itest-lock|absent|"+suffix)
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestLockBindings_UnreadableIsError(t *testing.T) {
	dsn := requireTestDSN(t)
	ctx := context.Background()

	pool, err := kitdb.Connect(ctx, dsn, kitdb.DefaultPoolOptions())
	require.NoError(t, err)
	pool.Close() // 连不上 = 台账读不到

	store := NewStoreWithPool(pool)
	err = store.BindLock(ctx, LockBinding{
		StrategyVersion: "itest-lock|closed-pool",
		Fingerprint:     "fp",
		FillTiming:      "next_open",
		SlippageRate:    0.001,
		CommissionRate:  0.0003,
	})
	require.Error(t, err, "读不到台账必须报错，不能当成「没有冲突」而返回 nil")
	assert.False(t, errors.Is(err, ErrLockBindingConflict),
		"存储层故障不是冲突：调用方需要按「无法确认唯一性」处理")
}
