package agent

import (
	"context"
	"strings"
)

// MCPRuntimeConfig 是单次 Agent 运行的进程级配置，不进入系统提示词。
type MCPRuntimeConfig struct {
	CodexOverrides []string
	ClaudeConfig   string
	Fingerprint    string
	LeaderTools    bool
}

type mcpRuntimeContextKey struct{}

func WithMCPRuntime(ctx context.Context, cfg MCPRuntimeConfig) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, mcpRuntimeContextKey{}, cfg)
}

func MCPRuntimeFromContext(ctx context.Context) MCPRuntimeConfig {
	if ctx == nil {
		return MCPRuntimeConfig{}
	}
	cfg, _ := ctx.Value(mcpRuntimeContextKey{}).(MCPRuntimeConfig)
	return cfg
}

func appendCodexMCPArgs(ctx context.Context, args []string) []string {
	cfg := MCPRuntimeFromContext(ctx)
	if len(cfg.CodexOverrides) == 0 || len(args) == 0 {
		return args
	}
	// Codex 的全局参数必须放在 prompt 或 resume 子命令之前。
	insertAt := len(args) - 1
	for i, arg := range args {
		if arg == "resume" {
			insertAt = i
			break
		}
	}
	extra := make([]string, 0, len(cfg.CodexOverrides)*2)
	for _, override := range cfg.CodexOverrides {
		if strings.TrimSpace(override) != "" {
			extra = append(extra, "-c", override)
		}
	}
	out := make([]string, 0, len(args)+len(extra))
	out = append(out, args[:insertAt]...)
	out = append(out, extra...)
	out = append(out, args[insertAt:]...)
	return out
}

func appendClaudeMCPArgs(ctx context.Context, args []string) []string {
	path := strings.TrimSpace(MCPRuntimeFromContext(ctx).ClaudeConfig)
	if path == "" {
		return args
	}
	return append(args, "--mcp-config", path, "--strict-mcp-config")
}
