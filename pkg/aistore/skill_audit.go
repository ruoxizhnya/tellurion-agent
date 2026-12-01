package aistore

import (
	"context"
	"fmt"
	"time"
)

// 技能调用审计（V-40.P6 / E-V40-4）。
//
// 一行 = 一次技能调用尝试。口径：
//   - **成败都记**：ok / error / rejected（调用不合契约，含覆盖锁定参数）/
//     spec_invalid（声明本身不合法）/ output_invalid（产物不合 schema）各有一行。
//     被拒绝的调用正是最需要留证的一类；
//   - 只落摘要（inputs_digest / output_digest）与版本坐标，不落原始入参与产物：
//     审计要能追溯，不承担回放；
//   - `tool` 是技能**绑定**的执行体（不是「这次成功调用过哪些工具」的流水）：
//     被拒绝的调用也照记，否则排障时看不出它想跑什么；
//   - data_version 允许为空 = 「未登记」；不填 0、不冒充某个版本。
//   - fingerprint 是版本指纹（skill/版本/工具/模型/参数），空 = 拒绝发生在
//     复现坐标算出之前。
//   - 迁移：core 式迁移全量重跑，因此升级时用幂等 ALTER 补列（见 schema.go
//     的 v40_skill_run_tool）。

// SkillRunRecord 是一次技能调用的审计行。
type SkillRunRecord struct {
	// SkillName / SkillVersion 是技能身份与版本坐标。
	SkillName    string
	SkillVersion string
	// RunID 是调用方给的运行坐标（一次调用一行）。
	RunID string
	// Fingerprint 是版本指纹（见 pkg/ai/skill.BuildRepro）。
	Fingerprint string
	// InputsDigest / OutputDigest 是入参与产物的 SHA-256 摘要。
	InputsDigest string
	OutputDigest string
	// Tool 是技能绑定（尝试执行）的工具名。
	Tool string
	// DataVersion 为空表示未登记。
	DataVersion string
	// ModelVersion 是产出依赖的模型/策略制品版本。
	ModelVersion string
	// Outcome 见下面 SkillOutcome* 常量。
	Outcome string
	// ErrorText 是失败原因原文（成功时为空）。
	ErrorText string
	// DurationMS 是调用耗时（毫秒）。
	DurationMS int64
	// StartedAt 是调用开始时刻；零值取当前 UTC 时间。
	StartedAt time.Time
}

// 技能调用的 outcome 枚举。与 pkg/ai/skill 的判定一一对应，漂移由
// pkg/ai/skill 的 TestSkillRunHost 用 ValidSkillOutcome 断言。
const (
	SkillOutcomeOK            = "ok"
	SkillOutcomeError         = "error"
	SkillOutcomeRejected      = "rejected"
	SkillOutcomeSpecInvalid   = "spec_invalid"
	SkillOutcomeOutputInvalid = "output_invalid"
)

// ValidSkillOutcome 判定 outcome 是否在枚举内。
func ValidSkillOutcome(outcome string) bool {
	switch outcome {
	case SkillOutcomeOK, SkillOutcomeError, SkillOutcomeRejected,
		SkillOutcomeSpecInvalid, SkillOutcomeOutputInvalid:
		return true
	default:
		return false
	}
}

// RecordSkillRun 落一条技能调用审计。
//
// 这是本仓唯一写 ai.skill_runs 的入口。返回错误时调用方**不得**把这次调用
// 当成已审计的成功（审计缺失等于没有留证）。
func (s *Store) RecordSkillRun(ctx context.Context, record SkillRunRecord) error {
	if record.SkillName == "" {
		return fmt.Errorf("aistore: 技能调用审计缺少 skill_name")
	}
	if record.RunID == "" {
		return fmt.Errorf("aistore: 技能调用审计缺少 run_id")
	}
	if !ValidSkillOutcome(record.Outcome) {
		return fmt.Errorf("aistore: 技能调用审计的 outcome %q 不在枚举内", record.Outcome)
	}
	startedAt := record.StartedAt
	if startedAt.IsZero() {
		startedAt = time.Now().UTC()
	}
	// tool 允许为空（声明不合法时连绑定工具都没定下来）；写空串而不是 NULL，
	// 让读面不必区分「没有」与「空串」两种空。
	_, err := s.pool.Exec(ctx, `
		INSERT INTO ai.skill_runs
			(skill_name, skill_version, run_id, fingerprint, inputs_digest, output_digest,
			 tool, data_version, model_version, outcome, error_text, duration_ms, started_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
	`, record.SkillName, record.SkillVersion, record.RunID, record.Fingerprint,
		record.InputsDigest, record.OutputDigest, record.Tool, record.DataVersion,
		record.ModelVersion, record.Outcome, record.ErrorText, record.DurationMS, startedAt.UTC())
	if err != nil {
		return fmt.Errorf("aistore: 写入技能调用审计（%s/%s, outcome=%s）: %w",
			record.SkillName, record.RunID, record.Outcome, err)
	}
	return nil
}
