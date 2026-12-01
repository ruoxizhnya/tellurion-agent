package tools

// LockedParamKeysProvider 是「必须由技能声明锁定参数」的工具实现面。
//
// 有的工具带**测量口径**入参（回测的成交时点、滑点、佣金）：它们不是调用方
// 可调的旋钮，一旦随调用变化，「锁定」就只是请求里的一句自述。实现本接口的
// 工具声明这些键，`pkg/ai/skill` 的宿主据此要求技能把它们写进
// `SkillSpec.LockedParams`（而不是 `Inputs`），并在执行之前拒绝未锁定的调用。
//
// 只声明、不取值：锁值由技能声明给出，工具层不代填默认值。
type LockedParamKeysProvider interface {
	LockedParamKeys() []string
}
