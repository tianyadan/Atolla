package agent

import (
	"context"
	"reflect"
	"testing"
)

func TestMCPRuntimeStaysOutOfPromptAndConfiguresProcesses(t *testing.T) {
	ctx := WithMCPRuntime(context.Background(), MCPRuntimeConfig{
		CodexOverrides: []string{`mcp_servers."files".enabled=false`},
		ClaudeConfig:   "/tmp/agent-mcp.json",
	})
	codex := appendCodexMCPArgs(ctx, []string{"exec", "--json", "hello"})
	wantCodex := []string{"exec", "--json", "-c", `mcp_servers."files".enabled=false`, "hello"}
	if !reflect.DeepEqual(codex, wantCodex) {
		t.Fatalf("codex args=%q", codex)
	}
	claude := appendClaudeMCPArgs(ctx, []string{"-p"})
	if !reflect.DeepEqual(claude, []string{"-p", "--mcp-config", "/tmp/agent-mcp.json", "--strict-mcp-config"}) {
		t.Fatalf("claude args=%q", claude)
	}
}
