package aistore

// 跨进程的锁绑定台账（V-40 · 候选 A 的持久化腿）。
//
// 为什么必须持久化：进程内的绑定只在「同一个 pipeline 实例」里有效。两个进程
// （或两次重启）各自持有一份**同策略版本、不同锁值**的声明时，谁都发现不了 ——
// 那正是「锁定」退化成「碰巧一致」的路径。绑定落库后，冲突在**出网之前**就能
// 被拒，而不是等结果对不上再回头查。
//
// 语义（写死在这里，改它等于改口径）：
//   - 同一 `strategy_version` 只能有一行；同版本出现第二份指纹 ⇒
//     `ErrLockBindingConflict`，调用方必须拒跑；
//   - **只增不改**：本文件没有任何 UPDATE / DELETE。写法是
//     `INSERT ... ON CONFLICT (strategy_version) DO NOTHING` 后**回读**比对，
//     所以并发/重试都不会把已有绑定覆盖掉，也不会把冲突抹平；
//   - 读不到表（连不上、表缺、查询失败）⇒ 返回 error，**不是** nil。调用方
//     （pipeline.declareLock）按 fail-closed 处理：无法确认唯一性就不开跑。
//     把读失败当成「没有冲突」等于让台账在故障时静默失效。

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/jackc/pgx/v5"
)

// ErrLockBindingConflict 标记「同一策略版本已经绑定了另一份锁指纹」。
var ErrLockBindingConflict = errors.New("aistore: 同一策略版本已绑定另一份锁指纹")

// LockBinding 是一份锁的持久化身份。
type LockBinding struct {
	StrategyVersion string
	Fingerprint     string
	FillTiming      string
	SlippageRate    float64
	CommissionRate  float64
	// RunID 只用于溯源「哪一轮先声明的」，不参与唯一性判定。
	RunID string
}

// Validate 拒绝不完整的绑定：缺版本或指纹的「绑定」没有身份可言。
func (b LockBinding) Validate() error {
	if strings.TrimSpace(b.StrategyVersion) == "" || strings.TrimSpace(b.Fingerprint) == "" {
		return fmt.Errorf("aistore: 锁绑定缺少策略版本或指纹（version=%q fingerprint=%q）",
			b.StrategyVersion, b.Fingerprint)
	}
	if strings.TrimSpace(b.FillTiming) == "" {
		return fmt.Errorf("aistore: 锁绑定缺少 fill_timing（version=%s）", b.StrategyVersion)
	}
	if !finite(b.SlippageRate) || !finite(b.CommissionRate) {
		return fmt.Errorf("aistore: 锁绑定的费率不是有限数值（version=%s）", b.StrategyVersion)
	}
	return nil
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// BindLock 登记一份锁绑定；同版本已绑定不同指纹时返回 ErrLockBindingConflict。
//
// 任何存储层错误（连不上、表缺、权限）都原样返回 —— 调用方必须把它当成
// 「无法确认锁的唯一性」而拒跑，不能降级成放行。
func (s *Store) BindLock(ctx context.Context, b LockBinding) error {
	if err := b.Validate(); err != nil {
		return err
	}
	// 只增：已有行不动。冲突的判定交给下面这次回读，而不是覆盖写。
	if _, err := s.pool.Exec(ctx, `
INSERT INTO ai.lock_bindings
    (strategy_version, fingerprint, fill_timing, slippage_rate, commission_rate, run_id)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (strategy_version) DO NOTHING`,
		b.StrategyVersion, b.Fingerprint, b.FillTiming,
		b.SlippageRate, b.CommissionRate, b.RunID); err != nil {
		return fmt.Errorf("aistore: 写锁绑定失败（无法确认唯一性）: %w", err)
	}

	var bound string
	if err := s.pool.QueryRow(ctx,
		`SELECT fingerprint FROM ai.lock_bindings WHERE strategy_version = $1`,
		b.StrategyVersion).Scan(&bound); err != nil {
		return fmt.Errorf("aistore: 回读锁绑定失败（无法确认唯一性）: %w", err)
	}
	if bound != b.Fingerprint {
		return fmt.Errorf("%w：策略版本 %s 已绑定指纹 %s，本次声明 %s"+
			"（fill_timing=%s, slippage_rate=%g, commission_rate=%g）",
			ErrLockBindingConflict, b.StrategyVersion, bound, b.Fingerprint,
			b.FillTiming, b.SlippageRate, b.CommissionRate)
	}
	return nil
}

// LockBindingFor 读回某策略版本已绑定的指纹；没有绑定时 ok=false。
//
// 读失败返回 error（不返回 ok=false）：调用方必须能区分「确实没绑定」与
// 「读不到」。
func (s *Store) LockBindingFor(ctx context.Context, strategyVersion string) (fingerprint string, ok bool, err error) {
	err = s.pool.QueryRow(ctx,
		`SELECT fingerprint FROM ai.lock_bindings WHERE strategy_version = $1`,
		strategyVersion).Scan(&fingerprint)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("aistore: 读锁绑定失败: %w", err)
	}
	return fingerprint, true, nil
}
