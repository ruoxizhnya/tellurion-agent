package diag

import (
	"errors"
	"strings"
	"testing"
)

// TestErrorValidateRejectsMissingElement 钉住三要素的「缺一即不合格」：
// 任何一个要素缺失或只有一句笼统文案，Validate 都必须返回错误。
//
// 这是 TestErrorOwnership 的反面证据：没有这组用例，「五个出口都过 Validate」
// 可能只是因为验证器根本不挑 —— 那样的绿是假绿。
func TestErrorValidateRejectsMissingElement(t *testing.T) {
	cases := []struct {
		name string
		err  *Error
		want string
	}{
		{
			name: "零值（三个要素全缺）",
			err:  &Error{},
			want: "owner",
		},
		{
			name: "owner 不在四类里",
			err:  &Error{owner: Owner("前端"), op: "x", subject: "字段 a", problem: "缺少 b", remedy: "补 b"},
			want: "owner",
		},
		{
			name: "缺 op",
			err:  &Error{owner: OwnerUserInput, subject: "字段 a", problem: "缺少 b", remedy: "补 b"},
			want: "op",
		},
		{
			name: "缺 subject（没点名）",
			err:  &Error{owner: OwnerUserInput, op: "x", problem: "缺少 b", remedy: "补 b"},
			want: "subject",
		},
		{
			name: "problem 为空",
			err:  &Error{owner: OwnerUserInput, op: "x", subject: "字段 a", remedy: "补 b"},
			want: "problem",
		},
		{
			name: "problem 笼统（参数错误）",
			err:  &Error{owner: OwnerUserInput, op: "x", subject: "字段 a", problem: "参数错误", remedy: "补 b"},
			want: "problem",
		},
		{
			name: "problem 笼统（执行失败）",
			err:  &Error{owner: OwnerUpstream, op: "x", subject: "上游 core", problem: "执行失败", remedy: "重试"},
			want: "problem",
		},
		{
			name: "remedy 为空",
			err:  &Error{owner: OwnerUserInput, op: "x", subject: "字段 a", problem: "缺少 b"},
			want: "remedy",
		},
		{
			name: "remedy 笼统（失败）",
			err:  &Error{owner: OwnerUserInput, op: "x", subject: "字段 a", problem: "缺少 b", remedy: "失败"},
			want: "remedy",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.err.Validate()
			if err == nil {
				t.Fatalf("三要素缺 %q 却判合格：%+v", c.want, c.err)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("拒绝原因应点出 %q，实际：%v", c.want, err)
			}
		})
	}
}

// TestValidateRequiresStructuredError 钉住「裸 fmt.Errorf 不合格」：
// 把底层错误原样抛给使用者，正是这条要求要消灭的形态。
func TestValidateRequiresStructuredError(t *testing.T) {
	if err := Validate(errors.New("参数错误")); err == nil {
		t.Fatal("没有三要素结构的错误必须判不合格")
	}
	if err := Validate(nil); err == nil {
		t.Fatal("nil 错误必须判不合格（用例期望 ok=false）")
	}
	if err := Validate(New(OwnerUserInput, "test", "字段 a", "缺少 b", "补 b")); err != nil {
		t.Fatalf("合格错误不应被拒：%v", err)
	}
}

// TestValidateSeesThroughWrapping 钉住包装后仍可判定：
// 出口常常再包一层（fmt.Errorf("%w")），三要素不能因此丢失。
func TestValidateSeesThroughWrapping(t *testing.T) {
	inner := New(OwnerStrategy, "test", "字段 a", "缺少 b", "补 b")
	wrapped := errors.Join(errors.New("外层"), inner)
	if err := Validate(wrapped); err != nil {
		t.Fatalf("包装后的三要素错误应仍可判定：%v", err)
	}
}
