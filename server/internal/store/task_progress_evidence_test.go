package store

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestLeaderEvidenceIncludesStopWindowButNotLaterTask(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "evidence.db"))
	if err != nil {
		t.Fatal(err)
	}
	agentID, _ := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "worker", Engine: "codex"})
	conv, _ := st.CreateAndActivateAgentConversation(ctx, agentID, "worker")
	a, _ := st.InsertAgentTaskQueue(ctx, AgentTaskQueueItem{AgentID: agentID, ConversationID: conv.ID, Status: TaskExecuting, Question: "A", Position: 1})
	b, _ := st.InsertAgentTaskQueue(ctx, AgentTaskQueueItem{AgentID: agentID, ConversationID: conv.ID, Status: TaskQueued, Question: "B", Position: 2})
	if _, err := st.SQLDB().ExecContext(ctx, `UPDATE agent_task_queue SET started_at=? WHERE id=?`, time.Now().Add(-time.Minute).UTC(), a); err != nil {
		t.Fatal(err)
	}
	if err := st.BeginLeaderPreempt(ctx, agentID, a); err != nil {
		t.Fatal(err)
	}
	// 模拟取消信号之后、停稳之前最后写入的助手输出。
	time.Sleep(10 * time.Millisecond)
	oldID, err := st.InsertMessage(ctx, &Message{ConversationID: conv.ID, Role: "assistant", Content: "PRIVATE_TOKEN=secret", Status: "ok"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CommitLeaderPreempt(ctx, agentID, a, b); err != nil {
		t.Fatal(err)
	}
	_, err = st.SQLDB().ExecContext(ctx, `INSERT INTO messages(conversation_id,role,content,status,created_at) VALUES (?, 'assistant', 'later task B', 'ok', ?)`, conv.ID, time.Now().Add(time.Minute).UTC())
	if err != nil {
		t.Fatal(err)
	}
	evidence, err := st.ReadLeaderProgressEvidence(ctx, a)
	if err != nil || len(evidence) != 1 || evidence[0] != fmt.Sprintf("#%d", oldID) {
		t.Fatalf("sources=%v err=%v", evidence, err)
	}
}
