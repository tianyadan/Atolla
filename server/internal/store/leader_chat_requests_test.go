package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLeaderChatRequestAtomicRetryOrderAndRecovery(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "leader-chat.db"))
	if err != nil {
		t.Fatal(err)
	}
	conv, err := st.CreateConversation(ctx, "local", "chat")
	if err != nil {
		t.Fatal(err)
	}
	first := &LeaderChatRequest{ID: "first", LeaderID: 1, ConversationID: conv, Actor: "owner", Question: "任务一", Attachments: "null"}
	created, err := st.BeginLeaderChatRequest(ctx, first)
	if err != nil || !created || first.MessageID <= 0 {
		t.Fatalf("begin: %+v %v %v", first, created, err)
	}
	retry := *first
	retry.MessageID = 0
	created, err = st.BeginLeaderChatRequest(ctx, &retry)
	if err != nil || created || retry.MessageID != first.MessageID {
		t.Fatalf("retry: %+v %v %v", retry, created, err)
	}
	conflict := *first
	conflict.Attachments = `{"attachments":[{"id":"other"}]}`
	if _, err := st.BeginLeaderChatRequest(ctx, &conflict); err == nil {
		t.Fatal("id accepted changed attachments")
	}
	var users int
	if err := st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=? AND role='user'`, conv).Scan(&users); err != nil || users != 1 {
		t.Fatalf("users=%d err=%v", users, err)
	}
	if claimed, err := st.ClaimLeaderChatRequest(ctx); err != nil || claimed != nil {
		t.Fatalf("quick claimed: %+v %v", claimed, err)
	}
	if claimed, err := st.ClaimLeaderQuickRequest(ctx, first.ID); err != nil || !claimed {
		t.Fatalf("quick claim=%v %v", claimed, err)
	}
	if claimed, err := st.ClaimLeaderQuickRequest(ctx, first.ID); err != nil || claimed {
		t.Fatalf("duplicate quick claim=%v %v", claimed, err)
	}
	if _, err := st.FinishLeaderQuick(ctx, first.ID, "收到", 10, 2, 30); err != nil {
		t.Fatal(err)
	}
	if _, err := st.FinishLeaderQuick(ctx, first.ID, "重复", 10, 2, 30); err != nil {
		t.Fatal(err)
	}
	second := &LeaderChatRequest{ID: "second", LeaderID: 1, ConversationID: conv, Actor: "owner", Question: "任务二", Attachments: "null"}
	if _, err := st.BeginLeaderChatRequest(ctx, second); err != nil {
		t.Fatal(err)
	}
	if _, err := st.FinishLeaderQuick(ctx, second.ID, "收到二", 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	claimed, err := st.ClaimLeaderChatRequest(ctx)
	if err != nil || claimed == nil || claimed.ID != first.ID {
		t.Fatalf("first claim: %+v %v", claimed, err)
	}
	if err := st.RecoverLeaderChatRequests(ctx); err != nil {
		t.Fatal(err)
	}
	claimed, err = st.ClaimLeaderChatRequest(ctx)
	if err != nil || claimed == nil || claimed.ID != first.ID {
		t.Fatalf("recovered claim: %+v %v", claimed, err)
	}
	if err := st.FinishLeaderChatRequest(ctx, first.ID, "done"); err != nil {
		t.Fatal(err)
	}
	claimed, err = st.ClaimLeaderChatRequest(ctx)
	if err != nil || claimed == nil || claimed.ID != second.ID {
		t.Fatalf("second claim: %+v %v", claimed, err)
	}
	var quicks int
	if err := st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=? AND content='收到'`, conv).Scan(&quicks); err != nil || quicks != 1 {
		t.Fatalf("quicks=%d err=%v", quicks, err)
	}
}

func TestLeaderQuickRecoveryPreservesPendingAndFailed(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatal(err)
	}
	conv, err := st.CreateConversation(ctx, "local", "chat")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"replying", "failed"} {
		r := &LeaderChatRequest{ID: id, LeaderID: 1, ConversationID: conv, Actor: "owner", Question: id, Attachments: "null"}
		if _, err := st.BeginLeaderChatRequest(ctx, r); err != nil {
			t.Fatal(err)
		}
		if ok, err := st.ClaimLeaderQuickRequest(ctx, id); err != nil || !ok {
			t.Fatalf("claim=%v %v", ok, err)
		}
	}
	if err := st.FailLeaderQuick(ctx, "failed", "处理未开始：CLI 异常"); err != nil {
		t.Fatal(err)
	}
	if err := st.RecoverLeaderChatRequests(ctx); err != nil {
		t.Fatal(err)
	}
	r, err := st.ClaimPendingLeaderQuick(ctx)
	if err != nil || r == nil || r.ID != "replying" {
		t.Fatalf("recovered=%+v %v", r, err)
	}
	if next, err := st.ClaimPendingLeaderQuick(ctx); err != nil || next != nil {
		t.Fatalf("failed reclaimed=%+v %v", next, err)
	}
	if dispatch, err := st.ClaimLeaderChatRequest(ctx); err != nil || dispatch != nil {
		t.Fatalf("dispatched prematurely=%+v %v", dispatch, err)
	}
}

func TestLeaderToolFirstRecoveryDoesNotReplayAction(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "tool-first.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.SQLDB().Close()
	conv, err := st.CreateConversation(ctx, "local", "chat")
	if err != nil {
		t.Fatal(err)
	}
	r := &LeaderChatRequest{ID: "tool-first", LeaderID: 1, ConversationID: conv, Actor: "owner", Question: "安排任务", Attachments: "null"}
	if _, err := st.BeginLeaderChatRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	if ok, err := st.ClaimLeaderQuickRequest(ctx, r.ID); err != nil || !ok {
		t.Fatalf("claim=%v err=%v", ok, err)
	}
	if err := st.MarkLeaderToolActive(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.RecoverLeaderChatRequests(ctx); err != nil {
		t.Fatal(err)
	}
	if pending, err := st.ClaimPendingLeaderQuick(ctx); err != nil || pending != nil {
		t.Fatalf("tool-first replayed: %+v %v", pending, err)
	}
	stranded, err := st.RecoverLeaderToolRequests(ctx)
	if err != nil || len(stranded) != 1 || stranded[0].ID != r.ID {
		t.Fatalf("stranded=%+v err=%v", stranded, err)
	}
	if _, err := st.FinishLeaderToolReply(ctx, r.ID, "任务正在处理。", 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	if state, err := st.LeaderChatRequestState(ctx, r.ID); err != nil || state != "tool_replied" {
		t.Fatalf("state=%s err=%v", state, err)
	}
	if err := st.FinishLeaderToolRequest(ctx, r.ID, "done"); err != nil {
		t.Fatal(err)
	}
}

func TestLeaderDecisionStagePersistsOnceAndNeverAnnouncesPending(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "decision-stage.db"))
	if err != nil {
		t.Fatal(err)
	}
	conv, err := st.CreateConversation(ctx, "local", "chat")
	if err != nil {
		t.Fatal(err)
	}
	r := &LeaderChatRequest{ID: "decision-request", LeaderID: 1, ConversationID: conv, Actor: "owner", Question: "清空队列", Attachments: "null"}
	if _, err := st.BeginLeaderChatRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	a := LeaderActionRequest{ID: "decision-action", MessageID: r.MessageID, ConversationID: conv, LeaderID: 1,
		Actor: "owner", Action: "clear_queue", Payload: "{}", Status: "pending", ExpiresAt: time.Now().Add(time.Minute)}
	if err := st.CreateLeaderAction(ctx, a); err != nil {
		t.Fatal(err)
	}
	if id, err := st.InsertLeaderDecisionStage(ctx, a.ID); err != nil || id != 0 {
		t.Fatalf("pending stage=%d err=%v", id, err)
	}
	if ok, err := st.RecordLeaderDecision(ctx, a.ID, "owner", "rejected"); err != nil || !ok {
		t.Fatalf("reject=%v err=%v", ok, err)
	}
	first, err := st.InsertLeaderDecisionStage(ctx, a.ID)
	if err != nil || first <= 0 {
		t.Fatalf("decision stage=%d err=%v", first, err)
	}
	second, err := st.InsertLeaderDecisionStage(ctx, a.ID)
	if err != nil || second != first {
		t.Fatalf("duplicate stage=%d err=%v", second, err)
	}
	var content, meta string
	if err := st.SQLDB().QueryRowContext(ctx, `SELECT content,meta_json FROM messages WHERE id=?`, first).Scan(&content, &meta); err != nil {
		t.Fatal(err)
	}
	if content != "已拒绝，本次操作未执行。" || !strings.Contains(meta, `"leader_request_id":"decision-request"`) {
		t.Fatalf("content=%q meta=%q", content, meta)
	}
}
