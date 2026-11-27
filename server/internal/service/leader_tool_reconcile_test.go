package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"atolla/server/internal/store"
)

func TestLeaderToolCommittedDispatchSurvivesCLIFailureAndReportsTaskProgress(t *testing.T) {
	ctx := context.Background()
	s, leaderID, leaderConv := leaderChatFixture(t)
	workerID, err := s.Store.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "小X", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	workerConv, err := s.Store.CreateAndActivateAgentConversation(ctx, workerID, "任务")
	if err != nil {
		t.Fatal(err)
	}
	r := &store.LeaderChatRequest{ID: "committed-dispatch", LeaderID: leaderID, ConversationID: leaderConv, Actor: "owner", Question: "做任务", Attachments: "null"}
	if _, err := s.Store.BeginLeaderChatRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.FinishLeaderToolReply(ctx, r.ID, "我来处理。", 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	a := store.LeaderActionRequest{ID: "committed-action", MessageID: r.MessageID, ConversationID: leaderConv, LeaderID: leaderID,
		Actor: "owner", Action: "dispatch_task", Payload: "{}", Summary: "派发", ExpiresAt: time.Now().Add(time.Minute)}
	taskID, err := s.Store.CreateLeaderDispatch(ctx, a, workerID, workerConv.ID, r.Question, "小X")
	if err != nil {
		t.Fatal(err)
	}
	// 模拟 CLI 在事务提交后退出；也覆盖服务端重启时同一请求的补偿。
	for i := 0; i < 2; i++ {
		found, err := s.reconcileLeaderCommittedAction(r)
		if err != nil || !found {
			t.Fatalf("reconcile=%v err=%v", found, err)
		}
	}
	state, err := s.Store.LeaderChatRequestState(ctx, r.ID)
	if err != nil || state != "done" {
		t.Fatalf("state=%q err=%v", state, err)
	}
	var queued int
	if err := s.Store.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM leader_chat_stages WHERE request_id=? AND stage='queued'`, r.ID).Scan(&queued); err != nil || queued != 1 {
		t.Fatalf("queued=%d err=%v", queued, err)
	}
	if _, err := s.Store.ClaimQueuedAgentTask(ctx, workerID); err != nil {
		t.Fatal(err)
	}
	if started, err := s.Store.BeginAgentTaskExecution(ctx, taskID); err != nil || !started {
		t.Fatalf("start=%v err=%v", started, err)
	}
	if err := s.Store.FlushLeaderTaskStages(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	var executing int
	if err := s.Store.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM leader_chat_stages WHERE request_id=? AND stage='executing'`, r.ID).Scan(&executing); err != nil || executing != 1 {
		t.Fatalf("executing=%d err=%v", executing, err)
	}
	if ok, err := s.Store.CompleteAgentTaskRunning(ctx, taskID, store.TaskDone, ""); err != nil || !ok {
		t.Fatalf("complete=%v err=%v", ok, err)
	}
	if err := s.Store.FlushLeaderTaskStages(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	var done int
	if err := s.Store.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=? AND meta_json LIKE ? AND meta_json LIKE '%"leader_stage":"done"%'`, leaderConv, `%"leader_request_id":"`+r.ID+`"%`).Scan(&done); err != nil || done != 1 {
		t.Fatalf("done=%d err=%v", done, err)
	}
}

func TestLeaderPendingAssignmentKeepsQueuedAndTerminalStages(t *testing.T) {
	ctx := context.Background()
	s, leaderID, leaderConv := leaderChatFixture(t)
	workerID, err := s.Store.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "小X", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	workerConv, err := s.Store.CreateAndActivateAgentConversation(ctx, workerID, "任务")
	if err != nil {
		t.Fatal(err)
	}
	r := &store.LeaderChatRequest{ID: "pending-to-queued", LeaderID: leaderID, ConversationID: leaderConv, Actor: "owner", Question: "做任务", Attachments: "null"}
	if _, err := s.Store.BeginLeaderChatRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.FinishLeaderToolReply(ctx, r.ID, "我会处理。", 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	a := store.LeaderActionRequest{ID: "pending-action", MessageID: r.MessageID, ConversationID: leaderConv, LeaderID: leaderID, Actor: "owner", Action: "dispatch_task", Payload: "{}", ExpiresAt: time.Now().Add(time.Minute)}
	if err := s.Store.CreateLeaderPendingDispatch(ctx, a, store.LeaderPendingDispatch{Task: r.Question}); err != nil {
		t.Fatal(err)
	}
	if found, err := s.reconcileLeaderCommittedAction(r); err != nil || !found {
		t.Fatalf("pending reconcile=%v err=%v", found, err)
	}
	items, err := s.Store.ListLeaderPendingDispatch(ctx)
	if err != nil || len(items) != 1 {
		t.Fatalf("pending=%v err=%v", items, err)
	}
	taskID, err := s.Store.AssignLeaderPendingDispatch(ctx, items[0], workerID, workerConv.ID, "小X", 20, nil)
	if err != nil {
		t.Fatal(err)
	}
	var queued int
	if err := s.Store.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM leader_chat_stages WHERE request_id=? AND stage='queued'`, r.ID).Scan(&queued); err != nil || queued != 1 {
		t.Fatalf("queued=%d err=%v", queued, err)
	}
	if _, err := s.Store.ClaimQueuedAgentTask(ctx, workerID); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.Store.BeginAgentTaskExecution(ctx, taskID); err != nil || !ok {
		t.Fatalf("execute=%v err=%v", ok, err)
	}
	if ok, err := s.Store.CompleteAgentTaskRunning(ctx, taskID, store.TaskDone, ""); err != nil || !ok {
		t.Fatalf("complete=%v err=%v", ok, err)
	}
	if err := s.Store.FlushLeaderTaskStages(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	var done int
	if err := s.Store.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=? AND meta_json LIKE ? AND meta_json LIKE '%"leader_stage":"done"%'`, leaderConv, `%"leader_request_id":"`+r.ID+`"%`).Scan(&done); err != nil || done != 1 {
		t.Fatalf("done=%d err=%v", done, err)
	}
}

func TestLeaderAssignedStageRecoveryAfterRestart(t *testing.T) {
	ctx := context.Background()
	s, leaderID, leaderConv := leaderChatFixture(t)
	workerID, err := s.Store.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "小X", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	workerConv, err := s.Store.CreateAndActivateAgentConversation(ctx, workerID, "任务")
	if err != nil {
		t.Fatal(err)
	}
	r := &store.LeaderChatRequest{ID: "stage-repair", LeaderID: leaderID, ConversationID: leaderConv, Actor: "owner", Question: "做任务", Attachments: "null"}
	if _, err := s.Store.BeginLeaderChatRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	a := store.LeaderActionRequest{ID: "stage-repair-action", MessageID: r.MessageID, ConversationID: leaderConv, LeaderID: leaderID, Actor: "owner", Action: "dispatch_task", Payload: "{}", ExpiresAt: time.Now().Add(time.Minute)}
	if _, err := s.Store.CreateLeaderDispatch(ctx, a, workerID, workerConv.ID, r.Question, "小X"); err != nil {
		t.Fatal(err)
	}
	// 模拟旧版动作已提交、聊天阶段还未落库的进程恢复。
	for i := 0; i < 2; i++ {
		if err := s.reconcileLeaderAssignedStages(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var queued int
	if err := s.Store.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM leader_chat_stages WHERE request_id=? AND stage='queued'`, r.ID).Scan(&queued); err != nil || queued != 1 {
		t.Fatalf("queued=%d err=%v", queued, err)
	}
}

func TestLeaderToolCommittedManagementActionIsNotFailedByCLI(t *testing.T) {
	ctx := context.Background()
	s, leaderID, convID := leaderChatFixture(t)
	r := &store.LeaderChatRequest{ID: "committed-management", LeaderID: leaderID, ConversationID: convID, Actor: "owner", Question: "创建一个数字人叫小芽，岗位前端", Attachments: "null"}
	if _, err := s.Store.BeginLeaderChatRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.FinishLeaderToolReply(ctx, r.ID, "我先核对。", 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	turn := &leaderToolTurn{svc: s, req: r}
	if _, err := turn.invoke(ctx, "agent_manage", []byte(`{"action":"create_agent","name":"小芽","role":"前端","engine":"codex"}`)); err != nil {
		t.Fatal(err)
	}
	// 首条回复后的 CLI 错误不应改变已经提交的管理动作结果。
	if err := s.finishLeaderToolTurn(r, turn, errors.New("CLI 连接中断"), ""); err != nil {
		t.Fatal(err)
	}
	state, err := s.Store.LeaderChatRequestState(ctx, r.ID)
	if err != nil || state != "done" {
		t.Fatalf("state=%q err=%v", state, err)
	}
	var content string
	if err := s.Store.SQLDB().QueryRowContext(ctx, `SELECT m.content FROM messages m JOIN leader_chat_stages st ON st.message_id=m.id WHERE st.request_id=? AND st.stage='done'`, r.ID).Scan(&content); err != nil || !strings.Contains(content, "小芽") {
		t.Fatalf("content=%q err=%v", content, err)
	}
}
