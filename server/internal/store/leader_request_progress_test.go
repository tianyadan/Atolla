package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLeaderRequestProgressSeparatesReplyFromTask(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "progress.db"))
	if err != nil {
		t.Fatal(err)
	}
	leader, err := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "Leader", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	worker, err := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "小X", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	lc, err := st.CreateAndActivateAgentConversation(ctx, leader, "对话")
	if err != nil {
		t.Fatal(err)
	}
	wc, err := st.CreateAndActivateAgentConversation(ctx, worker, "任务")
	if err != nil {
		t.Fatal(err)
	}
	r := &LeaderChatRequest{ID: "status-link", LeaderID: leader, ConversationID: lc.ID, Actor: "owner", Question: "做任务", Attachments: "null"}
	if _, err := st.BeginLeaderChatRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	p, err := st.GetLeaderRequestProgress(ctx, r.ID)
	if err != nil || p == nil || p.ReplyStatus != "pending" || p.ActionID != "" {
		t.Fatalf("initial=%+v err=%v", p, err)
	}
	if _, err := st.FinishLeaderToolReply(ctx, r.ID, "我会处理。", 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	a := LeaderActionRequest{ID: "status-action", MessageID: r.MessageID, ConversationID: lc.ID, LeaderID: leader, Actor: "owner", Action: "dispatch_task", Payload: "{}", Summary: "派发", ExpiresAt: time.Now().Add(time.Minute)}
	id, err := st.CreateLeaderDispatch(ctx, a, worker, wc.ID, "做任务", "小X")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.FinishLeaderToolRequest(ctx, r.ID, "done"); err != nil {
		t.Fatal(err)
	}
	p, err = st.GetLeaderRequestProgress(ctx, r.ID)
	if err != nil || p == nil || p.ReplyStatus != "replied" || p.RequestStatus != "done" || p.ActionID != a.ID || p.ActionStatus != "succeeded" || p.TaskID != id || p.TaskStatus != TaskQueued {
		t.Fatalf("queued=%+v err=%v", p, err)
	}
	if _, err := st.ClaimQueuedAgentTask(ctx, worker); err != nil {
		t.Fatal(err)
	}
	if ok, err := st.BeginAgentTaskExecution(ctx, id); err != nil || !ok {
		t.Fatalf("start=%v err=%v", ok, err)
	}
	p, err = st.GetLeaderRequestProgress(ctx, r.ID)
	if err != nil || p.TaskStatus != TaskExecuting {
		t.Fatalf("running=%+v err=%v", p, err)
	}
	if missing, err := st.GetLeaderRequestProgress(ctx, "unknown"); err != nil || missing != nil {
		t.Fatalf("missing=%+v err=%v", missing, err)
	}
}

func TestLeaderRequestDiagnosticsIdentifyFailedNodeWithoutRawArguments(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "diagnostics.db"))
	if err != nil {
		t.Fatal(err)
	}
	leader, err := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "Leader", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	conv, err := st.CreateAndActivateAgentConversation(ctx, leader, "对话")
	if err != nil {
		t.Fatal(err)
	}
	r := &LeaderChatRequest{ID: "failed-node", LeaderID: leader, ConversationID: conv.ID, Actor: "owner", Question: "安排任务", Attachments: "null"}
	if _, err := st.BeginLeaderChatRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordLeaderToolEvent(ctx, r.ID, "call-1", "reply_user", `{"secret":"do-not-show"}`, `{"error":"bad"}`, "rejected", 18); err != nil {
		t.Fatal(err)
	}
	if err := st.FailLeaderQuick(ctx, r.ID, "处理未开始：工具回应被拒绝"); err != nil {
		t.Fatal(err)
	}
	d, err := st.GetLeaderRequestDiagnostics(ctx, r.ID)
	if err != nil || d == nil {
		t.Fatalf("diagnostics=%+v err=%v", d, err)
	}
	if d.Failure != "处理未开始：工具回应被拒绝" || len(d.Tools) != 1 || d.Tools[0].Name != "reply_user" || d.Tools[0].Status != "rejected" || d.Tools[0].DurationMS != 18 {
		t.Fatalf("wrong failure node: %+v", d)
	}
	encoded, _ := json.Marshal(d)
	if strings.Contains(string(encoded), "do-not-show") || strings.Contains(string(encoded), `"arguments"`) {
		t.Fatalf("raw tool arguments leaked: %s", encoded)
	}
}
