package skill

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// 版本与复现（V-40.P5 / E-V40-3）。
//
// 一条硬约束：**版本坐标缺一项，这次结果就不可复现**。缺 Skill 版本、执行
// 工具或模型版本时返回值不是「一个凑出来的哈希」，而是 ErrNotReproducible ——
// 一份没有坐标的哈希看起来像证据，实际谁也无法据此重跑。

// Repro 是一次调用的复现坐标。
//
// Fingerprint 覆盖 Skill / 版本 / 工具 / 模型 / 参数摘要；ParamsHash 单独给出
// 「锁定参数 ⊕ 允许输入」的摘要，便于把「参数变了」与「版本变了」分开归因。
type Repro struct {
	SkillName    string
	SkillVersion string
	Tool         string
	ModelVersion string
	ParamsHash   string
	Fingerprint  string
}

// reproCanonical 是指纹的规范化输入。
//
// 它是**内部规范化形状**，不是 wire 契约：字段名只服务于「同一输入得到同一
// 字节序列」。调整它等于改指纹口径（历史结果将失去可复现性），必须被显式看见。
type reproCanonical struct {
	Skill   string `json:"skill"`
	Version string `json:"version"`
	Tool    string `json:"tool"`
	Model   string `json:"model"`
	Params  string `json:"params"`
}

// BuildRepro 计算一次调用的复现坐标。args 是合成后的实际入参
// （锁定参数 ⊕ 允许输入），由宿主在调用工具前传入。
func BuildRepro(spec SkillSpec, run SkillRun, args map[string]interface{}) (Repro, error) {
	if strings.TrimSpace(spec.Name) == "" {
		return Repro{}, fmt.Errorf("%w：缺少技能名", ErrNotReproducible)
	}
	if strings.TrimSpace(spec.Version) == "" {
		return Repro{}, fmt.Errorf("%w：技能 %q 缺少版本", ErrNotReproducible, spec.Name)
	}
	if strings.TrimSpace(spec.Tool) == "" {
		return Repro{}, fmt.Errorf("%w：技能 %q 缺少执行工具", ErrNotReproducible, spec.Name)
	}
	if strings.TrimSpace(run.ModelVersion) == "" {
		return Repro{}, fmt.Errorf("%w：技能 %q 的调用缺少模型版本", ErrNotReproducible, spec.Name)
	}

	paramsHash, err := canonicalHash(args)
	if err != nil {
		return Repro{}, fmt.Errorf("%w：技能 %q 的入参无法规范化（%v）", ErrNotReproducible, spec.Name, err)
	}
	fingerprint, err := canonicalHash(reproCanonical{
		Skill:   spec.Name,
		Version: spec.Version,
		Tool:    spec.Tool,
		Model:   run.ModelVersion,
		Params:  paramsHash,
	})
	if err != nil {
		return Repro{}, fmt.Errorf("%w：技能 %q 的版本坐标无法规范化（%v）", ErrNotReproducible, spec.Name, err)
	}

	return Repro{
		SkillName:    spec.Name,
		SkillVersion: spec.Version,
		Tool:         spec.Tool,
		ModelVersion: run.ModelVersion,
		ParamsHash:   paramsHash,
		Fingerprint:  fingerprint,
	}, nil
}

// canonicalHash 返回 v 的规范化 JSON 的 SHA-256（encoding/json 对 map 键排序，
// 因此同一份内容必然得到同一摘要）。不可 JSON 化的值返回错误——指纹不接受
// 「差不多」的输入。
func canonicalHash(v interface{}) (string, error) {
	payload, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}

// digestOf 返回审计用的摘要：nil 记空（没有东西可摘），不可 JSON 化时如实
// 标 "<unhashable>" 而不是伪造一个看起来正常的哈希（与 pkg/ai.DigestArgs 同口径）。
func digestOf(v interface{}) string {
	if v == nil {
		return ""
	}
	digest, err := canonicalHash(v)
	if err != nil {
		return "<unhashable>"
	}
	return digest
}

// digestMap 是 digestOf 的 map 版本：**空 map 与 nil map 都记空摘要**。
//
// 直接调 digestOf 会把 typed-nil map 序列化成 "null" 再摘要，读面就会看到
// 一个「有产物摘要但根本没有产物」的行 —— 那是伪造证据。
func digestMap(m map[string]interface{}) string {
	if len(m) == 0 {
		return ""
	}
	return digestOf(m)
}
