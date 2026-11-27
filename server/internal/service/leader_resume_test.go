package service

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"atolla/server/internal/store"
)

func TestLeaderResumeKeepsOriginalUserQuestionAndUsesSystemContext(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "resume.db"))
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st}
	id, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "worker", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: id, Status: store.TaskExecuting, Question: "原始目标", Position: 1})
	if err := st.BeginLeaderPreempt(ctx, id, a); err != nil {
		t.Fatal(err)
	}
	b, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: id, Status: store.TaskQueued, Question: "紧急任务", Position: 2})
	if err := st.CommitLeaderPreempt(ctx, id, a, b); err != nil {
		t.Fatal(err)
	}
	if err := st.CompleteLeaderProgress(ctx, a, "已完成且有记录：一条输出；其余待核对"); err != nil {
		t.Fatal(err)
	}
	if next, err := st.ClaimPausedAgentTask(ctx, id); err != nil || next == nil || next.ID != b {
		t.Fatalf("urgent claim: %+v %v", next, err)
	}
	if ok, err := st.CompleteAgentTaskRunning(ctx, b, store.TaskDone, ""); err != nil || !ok {
		t.Fatalf("urgent completion: %v %v", ok, err)
	}
	if next, err := st.ClaimPausedAgentTask(ctx, id); err != nil || next == nil || next.ID != a {
		t.Fatal(err)
	}
	q, system := svc.prepareTaskQueueAsk(ctx, &store.AgentTaskQueueItem{ID: a, Question: "原始目标", ResumeHint: true}, true)
	if q != "原始目标" {
		t.Fatalf("original changed: %q", q)
	}
	if !strings.Contains(system, "执行到一半") || !strings.Contains(system, "已完成且有记录") || !strings.Contains(system, "不要重复提交") {
		t.Fatalf("system context missing: %q", system)
	}
	if !strings.Contains(system, "第 1 次续做") {
		t.Fatalf("resume count not in system context: %q", system)
	}
}
