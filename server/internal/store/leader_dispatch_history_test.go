package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestLeaderCompletedQueueWorkCountsOnceAndIncludesConfirmedPaths(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "work.db"))
	if err != nil {
		t.Fatal(err)
	}
	agentID, _ := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "worker", Engine: "codex"})
	conv, _ := st.CreateAndActivateAgentConversation(ctx, agentID, "worker")
	taskID, err := st.InsertAgentTaskQueue(ctx, AgentTaskQueueItem{AgentID: agentID, ConversationID: conv.ID, Status: TaskQueued, Question: "修复前端", Position: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ClaimQueuedAgentTask(ctx, agentID); err != nil {
		t.Fatal(err)
	}
	userID, _ := st.InsertMessage(ctx, &Message{ConversationID: conv.ID, Role: "user", Status: "ok", Content: "修复前端", WorkspacePath: "/work/project"})
	logID, err := st.BeginAgentAskLog(ctx, agentID, conv.ID, userID, AgentAskSourceMobile, "codex", taskID)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RecordLeaderFileChanges(ctx, logID, []string{"/work/project/web/src/App.tsx"}); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishAgentAskLog(ctx, logID, 0, 0, 0, 1, AgentAskStatusCompleted, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CompleteAgentTaskRunning(ctx, taskID, TaskDone, ""); err != nil {
		t.Fatal(err)
	}
	work, err := st.RecentCompletedLeaderWork(ctx, agentID)
	if err != nil || len(work) != 1 || work[0].Source != "queue" || work[0].WorkspacePath != "/work/project" || len(work[0].ChangedPaths) != 1 || work[0].ChangedPaths[0] != "/work/project/web/src/App.tsx" {
		t.Fatalf("completed work=%+v err=%v", work, err)
	}
}

func TestLeaderCompletedWorkMergesQueueAndDirectAsksByRecency(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "recency.db"))
	if err != nil {
		t.Fatal(err)
	}
	agentID, _ := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "worker", Engine: "codex"})
	conv, _ := st.CreateAndActivateAgentConversation(ctx, agentID, "worker")
	queueID, _ := st.InsertAgentTaskQueue(ctx, AgentTaskQueueItem{AgentID: agentID, ConversationID: conv.ID, Status: TaskQueued, Question: "旧队列任务", Position: 1})
	_, _ = st.ClaimQueuedAgentTask(ctx, agentID)
	_, _ = st.CompleteAgentTaskRunning(ctx, queueID, TaskDone, "")
	if _, err := st.SQLDB().ExecContext(ctx, `UPDATE agent_task_queue SET finished_at=? WHERE id=?`, time.Now().Add(-30*24*time.Hour), queueID); err != nil {
		t.Fatal(err)
	}
	userID, _ := st.InsertMessage(ctx, &Message{ConversationID: conv.ID, Role: "user", Status: "ok", Content: "最近直发任务"})
	logID, err := st.BeginAgentAskLog(ctx, agentID, conv.ID, userID, AgentAskSourceAdmin, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.FinishAgentAskLog(ctx, logID, 0, 0, 0, 1, AgentAskStatusCompleted, "", ""); err != nil {
		t.Fatal(err)
	}
	work, err := st.RecentCompletedLeaderWork(ctx, agentID)
	if err != nil || len(work) != 2 || work[0].Source != "ask" || work[1].Source != "queue" {
		t.Fatalf("combined recency=%+v err=%v", work, err)
	}
}
