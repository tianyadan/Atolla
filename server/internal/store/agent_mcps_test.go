package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestAgentMCPPolicyIsScopedToAgent(t *testing.T) {
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "agent-mcp.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.SQLDB().Close()
	ctx := context.Background()
	first, err := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "甲", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "乙", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetAgentMCPPolicy(ctx, first, "codex", "filesystem", AgentMCPStateDisabled); err != nil {
		t.Fatal(err)
	}
	firstPolicies, err := st.ListAgentMCPPolicies(ctx, first, "codex")
	if err != nil {
		t.Fatal(err)
	}
	secondPolicies, err := st.ListAgentMCPPolicies(ctx, second, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if len(firstPolicies) != 1 || firstPolicies[0].State != AgentMCPStateDisabled {
		t.Fatalf("first policies=%+v", firstPolicies)
	}
	if len(secondPolicies) != 0 {
		t.Fatalf("second agent inherited another agent policy: %+v", secondPolicies)
	}
}
