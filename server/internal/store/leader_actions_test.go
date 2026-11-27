package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestLeaderActionUniqueMessageAndCAS(t *testing.T) {
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "leader-actions.db"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	item := LeaderActionRequest{ID: "random-card", MessageID: 43, ConversationID: 12, LeaderID: 4,
		Actor: "owner", Action: "clear_queue", Payload: `{"agent_id":7}`, Status: "pending",
		ExpiresAt: time.Now().Add(5 * time.Minute)}
	if err := st.CreateLeaderAction(ctx, item); err != nil {
		t.Fatal(err)
	}
	item.ID = "other-card"
	if err := st.CreateLeaderAction(ctx, item); err == nil {
		t.Fatal("duplicate message generated an action")
	}
	got, err := st.GetLeaderAction(ctx, "random-card")
	if err != nil || got == nil || got.Actor != "owner" {
		t.Fatalf("get=%+v err=%v", got, err)
	}
	if ok, err := st.TransitionLeaderAction(ctx, got.ID, "pending", "executing"); err != nil || !ok {
		t.Fatalf("first transition %v %v", ok, err)
	}
	if ok, err := st.TransitionLeaderAction(ctx, got.ID, "pending", "executing"); err != nil || ok {
		t.Fatalf("replay transition %v %v", ok, err)
	}
}

func TestLeaderActionInterruptedExecutionNeedsReview(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "leader-recovery.db"))
	if err != nil {
		t.Fatal(err)
	}
	a := LeaderActionRequest{ID: "interrupted", MessageID: 101, ConversationID: 9, LeaderID: 1, Actor: "owner", Action: "clear_queue", Payload: "{}", Status: "executing", ExpiresAt: time.Now().Add(time.Minute)}
	if err := st.CreateLeaderAction(ctx, a); err != nil {
		t.Fatal(err)
	}
	if n, err := st.MarkInterruptedLeaderActions(ctx); err != nil || n != 1 {
		t.Fatalf("recovered=%d err=%v", n, err)
	}
	got, err := st.GetLeaderAction(ctx, a.ID)
	if err != nil || got.Status != "uncertain" || got.Error == "" {
		t.Fatalf("action=%+v err=%v", got, err)
	}
	if ok, err := st.TransitionLeaderAction(ctx, a.ID, "pending", "executing"); err != nil || ok {
		t.Fatalf("replayed=%v err=%v", ok, err)
	}
	if n, err := st.MarkInterruptedLeaderActions(ctx); err != nil || n != 0 {
		t.Fatalf("second recovery=%d err=%v", n, err)
	}
}

func TestLeaderDecisionAuditCAS(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "decision.db"))
	if err != nil {
		t.Fatal(err)
	}
	a := LeaderActionRequest{ID: "decision", MessageID: 11, ConversationID: 7, LeaderID: 1, Actor: "owner", Action: "clear_queue", Payload: "{}", Status: "pending", ExpiresAt: time.Now().Add(time.Minute)}
	if err := st.CreateLeaderAction(ctx, a); err != nil {
		t.Fatal(err)
	}
	if ok, err := st.RecordLeaderDecision(ctx, a.ID, "someone-else", "executing"); err != nil || ok {
		t.Fatalf("unauthorized: %v %v", ok, err)
	}
	if ok, err := st.RecordLeaderDecision(ctx, a.ID, "owner", "rejected"); err != nil || !ok {
		t.Fatalf("decision: %v %v", ok, err)
	}
	if ok, err := st.RecordLeaderDecision(ctx, a.ID, "owner", "executing"); err != nil || ok {
		t.Fatalf("replay: %v %v", ok, err)
	}
	got, err := st.GetLeaderAction(ctx, a.ID)
	if err != nil || got.ConfirmedBy != "owner" || got.ConfirmedAt == nil || got.Status != "rejected" {
		t.Fatalf("audit: %+v %v", got, err)
	}
}
