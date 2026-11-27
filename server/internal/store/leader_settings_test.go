package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestLeaderSessionIsIsolatedAndResetOnRoleChange(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "leader-session.db"))
	if err != nil {
		t.Fatal(err)
	}
	first, _ := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "Leader A", Engine: "codex"})
	second, _ := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "Leader B", Engine: "codex"})
	conv, err := st.CreateAndActivateAgentConversation(ctx, first, "Leader A")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateConversationEngineMeta(ctx, conv.ID, "privileged-thread", 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := st.SetLeaderAgentID(ctx, 0, first); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetLeaderEngineSession(ctx, first, conv.ID); err != nil || got != "" {
		t.Fatalf("first turn must not inherit regular thread: %q, %v", got, err)
	}
	if err := st.RememberLeaderEngineSession(ctx, first, conv.ID, "restricted-thread"); err != nil {
		t.Fatal(err)
	}
	if err := st.RememberLeaderToolSession(ctx, first, conv.ID, "tool-thread"); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetLeaderToolSession(ctx, first, conv.ID); err != nil || got != "tool-thread" {
		t.Fatalf("tool resume=%q err=%v", got, err)
	}
	if got, err := st.GetLeaderEngineSession(ctx, first, conv.ID); err != nil || got != "restricted-thread" {
		t.Fatalf("resume=%q err=%v", got, err)
	}
	if err := st.RememberLeaderEngineSession(ctx, first, conv.ID, "unexpected-thread"); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetLeaderEngineSession(ctx, first, conv.ID); got != "restricted-thread" {
		t.Fatalf("session changed: %q", got)
	}
	if err := st.SetLeaderAgentID(ctx, first, second); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetLeaderEngineSession(ctx, first, conv.ID); got != "" {
		t.Fatalf("former leader retained session: %q", got)
	}
	if got, _ := st.GetLeaderToolSession(ctx, first, conv.ID); got != "" {
		t.Fatalf("former leader retained tool session: %q", got)
	}
	if err := st.RememberLeaderEngineSession(ctx, first, conv.ID, "late-thread"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetLeaderAgentID(ctx, second, first); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetLeaderEngineSession(ctx, first, conv.ID); got != "" {
		t.Fatalf("role switch reused session: %q", got)
	}
	if meta, _ := st.GetConversationEngineMeta(ctx, conv.ID); meta.SessionID != "privileged-thread" {
		t.Fatalf("regular thread modified: %q", meta.SessionID)
	}
	if err := st.RememberLeaderEngineSession(ctx, first, conv.ID, "fresh-thread"); err != nil {
		t.Fatal(err)
	}
	if err := st.RememberLeaderToolSession(ctx, first, conv.ID, "fresh-tool-thread"); err != nil {
		t.Fatal(err)
	}
	if err := st.ClearLeaderEngineSession(ctx, conv.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetLeaderToolSession(ctx, first, conv.ID); got != "" {
		t.Fatalf("clear retained tool thread: %q", got)
	}
	if meta, _ := st.GetConversationEngineMeta(ctx, conv.ID); meta.SessionID != "privileged-thread" {
		t.Fatalf("clearing restricted thread changed ordinary session: %q", meta.SessionID)
	}
	if err := st.RememberLeaderEngineSession(ctx, first, conv.ID, "fresh-thread"); err != nil {
		t.Fatal(err)
	}
	if err := st.RememberLeaderToolSession(ctx, first, conv.ID, "fresh-tool-thread"); err != nil {
		t.Fatal(err)
	}
	if err := st.ClearConversationEngineMeta(ctx, conv.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetLeaderEngineSession(ctx, first, conv.ID); got != "" {
		t.Fatalf("clear retained leader thread: %q", got)
	}
	if got, _ := st.GetLeaderToolSession(ctx, first, conv.ID); got != "" {
		t.Fatalf("clear retained tool thread: %q", got)
	}
}

func TestLeaderSetRejectsDismissedTargetAfterPreflight(t *testing.T) {
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "leader.db"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	id, err := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "待解聘", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteManagedAgent(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := st.SetLeaderAgentID(ctx, 0, id); !errors.Is(err, ErrLeaderChanged) {
		t.Fatalf("stale target was accepted: %v", err)
	}
	if got, err := st.GetLeaderAgentID(ctx); err != nil || got != 0 {
		t.Fatalf("leader=%d err=%v", got, err)
	}
}
