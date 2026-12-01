package skill

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"tellurion-agent/pkg/ai/diag"
	"tellurion-agent/pkg/ai/tools"
	"tellurion-agent/pkg/aistore"
)

// 技能宿主执行入口（V-40 · I-V40.P1/P3 的 agent 侧实现面）。
//
// 三条边界写死在装配与调用顺序里：
//  1. **执行不绕过既有闸门**：宿主只持有 *tools.Registry，调用一律走
//     Registry.Execute —— 可执行载荷检测、入参 schema 校验、未知工具拒绝都是
//     那条入口的既有行为，这里不复制、也不旁路。队列宿主（重试/告警）在
//     tellurion-orchestration，不在本仓（I-V40.P3 挂起）。
//  2. **审计不可省**：没有 sink 不装配；每次调用（含被拒绝的那些）都写一行；
//     审计写不进去时结果不算交付（与 MCP 审计同一条 fail-closed 纪律）。
//  3. **产物必须过 schema**：缺字段 / 类型不符 / 不是对象都判失败，不把
//     「跑完了但产物残缺」当成功。

// ErrSkillAuditUnavailable 表示这次调用的审计行没能写下去。调用方据此把它
// 当成一次失败的调用处理（不要重试成「成功且无审计」）。
var ErrSkillAuditUnavailable = errors.New("skill: 技能调用审计写入失败")

// ErrSkillUnlocked 表示技能没有把执行体要求的锁定参数写进 SkillSpec.LockedParams。
//
// 这类调用在**执行之前**就被拒绝：没有锁定的回测请求发出去也只会被 core 以
// 400 params_unlocked 打回，白白多一次出网与一行失败审计。
var ErrSkillUnlocked = errors.New("skill: 技能未声明执行体要求的锁定参数")

// AuditSink 是技能审计的落地端（生产为 *aistore.Store）。
type AuditSink interface {
	RecordSkillRun(ctx context.Context, record aistore.SkillRunRecord) error
}

// SkillResult 是一次成功调用的结果。Output 是规整后的产物对象（已过 schema）。
type SkillResult struct {
	RunID        string
	SkillName    string
	SkillVersion string
	Fingerprint  string
	Output       map[string]interface{}
	Duration     time.Duration
}

// Host 是技能宿主。并发安全：Registry 自身并发安全，sink 由装配方保证线程安全，
// 其余为只读状态（now 仅在 WithClock 装配期写入）。
type Host struct {
	reg  *tools.Registry
	sink AuditSink
	now  func() time.Time
}

// NewHost 装配宿主。reg 与 sink 都必填：没有注册表就没有受闸门的执行面，
// 没有审计面就没有留证 —— 两者缺一都不装配，不留「跑了但没留证」的口子。
func NewHost(reg *tools.Registry, sink AuditSink) (*Host, error) {
	if reg == nil {
		return nil, errors.New("skill: 装配宿主需要 tools.Registry（执行必须过注册表闸门）")
	}
	if sink == nil {
		return nil, errors.New("skill: 装配宿主需要审计 sink（无审计面不装配）")
	}
	return &Host{reg: reg, sink: sink, now: time.Now}, nil
}

// WithClock 替换时钟（测试用）。
func (h *Host) WithClock(now func() time.Time) *Host {
	if now != nil {
		h.now = now
	}
	return h
}

// Invoke 执行一次技能调用。
//
// 顺序（每一步的拒绝都留一行审计）：
//  1. 声明校验（spec.Validate）⇒ 不合格记 spec_invalid；
//  2. 调用校验（名字/版本/运行坐标/复现坐标/锁定参数/输入白名单）⇒ rejected；
//  3. 合成入参（锁定 ⊕ 输入）并算复现坐标 ⇒ 缺版本坐标时 rejected；
//  4. 经 tools.Registry 执行（载荷 / schema / 未知工具闸门都在这里）；
//  5. 产物规整 + schema 校验 ⇒ 不合格记 output_invalid；
//  6. 写审计；审计失败则结果不交付。
func (h *Host) Invoke(ctx context.Context, spec SkillSpec, run SkillRun) (*SkillResult, error) {
	start := h.now()

	if err := spec.Validate(); err != nil {
		return nil, h.reject(ctx, start, spec, run, aistore.SkillOutcomeSpecInvalid, Repro{}, nil, err)
	}
	if err := h.enforceToolLock(spec); err != nil {
		return nil, h.reject(ctx, start, spec, run, aistore.SkillOutcomeSpecInvalid, Repro{}, nil, err)
	}
	if err := run.validateAgainst(spec); err != nil {
		return nil, h.reject(ctx, start, spec, run, aistore.SkillOutcomeRejected, Repro{}, nil, err)
	}

	args, err := spec.composeArgs(run.Inputs)
	if err != nil {
		return nil, h.reject(ctx, start, spec, run, aistore.SkillOutcomeRejected, Repro{}, nil, err)
	}
	repro, err := BuildRepro(spec, run, args)
	if err != nil {
		return nil, h.reject(ctx, start, spec, run, aistore.SkillOutcomeRejected, Repro{}, nil, err)
	}

	raw, callErr := h.reg.Execute(ctx, spec.Tool, args)
	if callErr != nil {
		return nil, h.reject(ctx, start, spec, run, aistore.SkillOutcomeError, repro, nil, callErr)
	}

	output, err := normalizeOutput(raw)
	if err != nil {
		return nil, h.reject(ctx, start, spec, run, aistore.SkillOutcomeOutputInvalid, repro, nil, err)
	}
	if err := spec.validateOutput(output); err != nil {
		return nil, h.reject(ctx, start, spec, run, aistore.SkillOutcomeOutputInvalid, repro, output, err)
	}

	if auditErr := h.writeRecord(ctx, start, spec, run, aistore.SkillOutcomeOK, repro, output, nil); auditErr != nil {
		return nil, auditErr
	}
	return &SkillResult{
		RunID:        run.RunID,
		SkillName:    spec.Name,
		SkillVersion: spec.Version,
		Fingerprint:  repro.Fingerprint,
		Output:       output,
		Duration:     h.now().Sub(start),
	}, nil
}

// enforceToolLock 要求技能声明覆盖执行体必须锁定的键（tools.LockedParamKeysProvider）。
//
// 为什么放在宿主而不是工具里：只有宿主看得见「这次调用来自哪个技能的声明」。
// 工具只能看到合成后的入参，分不清「技能锁定值」与「调用方顺手传的值」；
// 让它自己判断，等于把「锁是不是真的锁」降级成一句无法校验的自述。
//
// 拒绝发生在执行之前：没有锁的回测请求发出去也只会换回 400 params_unlocked，
// 既多一次出网，也把「技能声明缺锁」误记成「core 拒绝了这次运行」。
func (h *Host) enforceToolLock(spec SkillSpec) error {
	tool, err := h.reg.Get(spec.Tool)
	if err != nil {
		return diag.WithCause(diag.OwnerPlatform, "skill.enforceToolLock",
			fmt.Sprintf("字段 SkillSpec.Tool（技能 %q）", spec.Name),
			fmt.Sprintf("执行体工具 %q 不在注册表里", spec.Tool),
			"先用 tools.Registry.Register 注册该工具，或改用已注册的工具名",
			ErrInvalidSpec)
	}
	provider, ok := tool.(tools.LockedParamKeysProvider)
	if !ok {
		return nil
	}
	var missing []string
	for _, key := range provider.LockedParamKeys() {
		if _, locked := spec.LockedParams[key]; !locked {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		return diag.WithCause(diag.OwnerStrategy, "skill.enforceToolLock",
			fmt.Sprintf("字段 SkillSpec.LockedParams（技能 %q 调用的工具 %q）", spec.Name, spec.Tool),
			fmt.Sprintf("缺少执行体要求的锁定参数 [%s] —— 未锁定的调用不会被执行", strings.Join(missing, ", ")),
			"在 SkillSpec.LockedParams 里为这些键给出确定取值后重试",
			ErrSkillUnlocked)
	}
	return nil
}

// reject 记录一次拒绝并返回原因；审计写不进去时把两个错误一起带出
// （errors.Join）—— 拒绝是既成事实，但不该因为审计故障而变成「看起来没发生过」。
func (h *Host) reject(
	ctx context.Context,
	start time.Time,
	spec SkillSpec,
	run SkillRun,
	outcome string,
	repro Repro,
	output map[string]interface{},
	cause error,
) error {
	if auditErr := h.writeRecord(ctx, start, spec, run, outcome, repro, output, cause); auditErr != nil {
		return errors.Join(cause, auditErr)
	}
	return cause
}

// writeRecord 落一行技能审计。
//
// 只落摘要不落原文：入参与产物可能含长文本与业务数据，审计要能追溯，不承担回放。
func (h *Host) writeRecord(
	ctx context.Context,
	start time.Time,
	spec SkillSpec,
	run SkillRun,
	outcome string,
	repro Repro,
	output map[string]interface{},
	cause error,
) error {
	if h == nil || h.sink == nil {
		return fmt.Errorf("%w：审计 sink 未装配", ErrSkillAuditUnavailable)
	}
	record := aistore.SkillRunRecord{
		SkillName:    spec.Name,
		SkillVersion: spec.Version,
		RunID:        run.RunID,
		Fingerprint:  repro.Fingerprint,
		InputsDigest: digestMap(run.Inputs),
		OutputDigest: digestMap(output),
		Tool:         spec.Tool,
		DataVersion:  run.DataVersion,
		ModelVersion: run.ModelVersion,
		Outcome:      outcome,
		DurationMS:   h.now().Sub(start).Milliseconds(),
		StartedAt:    start.UTC(),
	}
	if cause != nil {
		record.ErrorText = cause.Error()
	}
	if err := h.sink.RecordSkillRun(ctx, record); err != nil {
		return fmt.Errorf("%w（skill=%q, run=%q, outcome=%s）: %w",
			ErrSkillAuditUnavailable, spec.Name, run.RunID, outcome, err)
	}
	return nil
}
