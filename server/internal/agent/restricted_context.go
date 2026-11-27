package agent

import "context"

type restrictedContextKey struct{}

// WithRestrictedTools 标记只能提出平台动作的 Leader 回合；CLI 不得继承普通数字人的写工具权限。
func WithRestrictedTools(ctx context.Context) context.Context {
	return context.WithValue(ctx, restrictedContextKey{}, true)
}

func RestrictedTools(ctx context.Context) bool {
	return ctx.Value(restrictedContextKey{}) == true
}
