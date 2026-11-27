package service

import (
	"testing"

	"atolla/server/internal/store"
)

func TestEffectiveMCPStateIsAgentPolicyFirst(t *testing.T) {
	item := discoveredMCP{Name: "files", SourceEnabled: true}
	if got := effectiveMCPState(item, map[string]string{"files": store.AgentMCPStateDisabled}); got != store.AgentMCPStateDisabled {
		t.Fatalf("disabled override=%q", got)
	}
	if got := effectiveMCPState(item, map[string]string{"files": store.AgentMCPStateRemoved}); got != store.AgentMCPStateRemoved {
		t.Fatalf("removed override=%q", got)
	}
	if got := effectiveMCPState(item, nil); got != store.AgentMCPStateEnabled {
		t.Fatalf("source default=%q", got)
	}
}

func TestAgentMCPKeySeparatesEngines(t *testing.T) {
	if agentMCPKey("codex", "files") == agentMCPKey("claude", "files") {
		t.Fatal("same MCP name in different engines must not share a key")
	}
}

func TestRunnableMCPDefinitionRemovesPlatformStateFields(t *testing.T) {
	got := runnableMCPDefinition(map[string]any{
		"command":  "npx",
		"args":     []any{"server"},
		"enabled":  false,
		"disabled": true,
	})
	if got["command"] != "npx" || len(got) != 2 {
		t.Fatalf("definition=%v", got)
	}
}
