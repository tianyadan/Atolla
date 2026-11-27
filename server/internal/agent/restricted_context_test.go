package agent

import (
	"context"
	"reflect"
	"testing"
)

func TestRestrictedToolContextAndCursorArgs(t *testing.T) {
	plain := context.Background()
	if RestrictedTools(plain) {
		t.Fatal("ordinary agent unexpectedly restricted")
	}
	if got, want := cursorArgsForContext(plain, "hello", "", "json", false, ""), CursorCLIArgs("hello", "", "json", false, ""); !reflect.DeepEqual(got, want) {
		t.Fatalf("ordinary args changed: %v", got)
	}
	ctx := WithRestrictedTools(plain)
	if !RestrictedTools(ctx) {
		t.Fatal("restriction lost")
	}
	claude := appendRestrictedClaudeArgs(ctx, []string{"-p"})
	if !reflect.DeepEqual(claude, []string{"-p", "--tools", "", "--strict-mcp-config", "--disable-slash-commands", "--setting-sources", ""}) {
		t.Fatalf("claude still has tool access: %v", claude)
	}
	withTools := appendRestrictedClaudeArgs(WithMCPRuntime(ctx, MCPRuntimeConfig{LeaderTools: true}), []string{"-p"})
	if len(withTools) < 2 || withTools[len(withTools)-2] != "--allowedTools" || withTools[len(withTools)-1] == "" {
		t.Fatalf("leader platform tools not allowlisted: %v", withTools)
	}
	for _, mode := range []string{"stream-json", "json", "text", "bare"} {
		args := cursorArgsForContext(ctx, "hello", "", mode, true, "")
		if len(args) < 3 || args[len(args)-3] != "--mode" || args[len(args)-2] != "ask" || args[len(args)-1] != "hello" {
			t.Fatalf("mode %s escaped read-only args: %v", mode, args)
		}
	}
}
