package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestManualResumeRequiresFailedSnapshotAndPausedTask(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "manual.db"))
	if err != nil {
		t.Fatal(err)
	}
	a, _ := st.InsertAgentTaskQueue(ctx, AgentTaskQueueItem{AgentID: 7, Status: TaskExecuting, Question: "A", Position: 1})
	if err := st.BeginLeaderPreempt(ctx, 7, a); err != nil {
		t.Fatal(err)
	}
	b, _ := st.InsertAgentTaskQueue(ctx, AgentTaskQueueItem{AgentID: 7, Status: TaskQueued, Question: "B", Position: 2})
	if err := st.CommitLeaderPreempt(ctx, 7, a, b); err != nil {
		t.Fatal(err)
	}
	if err := st.FailLeaderProgress(ctx, a, "没有可靠摘要"); err != nil {
		t.Fatal(err)
	}
	if next, err := st.ClaimPausedAgentTask(ctx, 7); err != nil || next == nil || next.ID != b {
		t.Fatalf("unsafe claim: %+v %v", next, err)
	}
	if ok, err := st.ConfirmLeaderResumeFromHistory(ctx, 8, a); err == nil || ok {
		t.Fatalf("cross agent confirmed: %v %v", ok, err)
	}
	if ok, err := st.ConfirmLeaderResumeFromHistory(ctx, 7, a); err != nil || !ok {
		t.Fatalf("manual confirmation: %v %v", ok, err)
	}
	if ok, err := st.ConfirmLeaderResumeFromHistory(ctx, 7, a); err == nil || ok {
		t.Fatalf("replayed confirmation: %v %v", ok, err)
	}
	p, _ := st.GetLeaderProgress(ctx, a)
	if p == nil || p.Status != "manual_ready" || p.Summary != "" || p.Error != "没有可靠摘要" {
		t.Fatalf("forged evidence: %+v", p)
	}
	if ok, _ := st.CompleteAgentTaskRunning(ctx, b, TaskDone, ""); !ok {
		t.Fatal("complete B")
	}
	if next, err := st.ClaimPausedAgentTask(ctx, 7); err != nil || next == nil || next.ID != a || !next.ResumeHint {
		t.Fatalf("manual resume: %+v %v", next, err)
	}
	resumed, err := st.GetAgentTaskQueueItem(ctx, a)
	if err != nil || resumed.ResumeCount != 1 {
		t.Fatalf("resume count %+v %v", resumed, err)
	}
}
