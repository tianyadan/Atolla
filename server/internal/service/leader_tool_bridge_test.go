package service

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"atolla/server/internal/leaderbridge"
	"atolla/server/internal/store"
	"github.com/pelletier/go-toml/v2"
)

func TestLeaderToolTurnAllowsToolFirstAndAuditsCalls(t *testing.T) {
	ctx := context.Background()
	s, leaderID, convID := leaderChatFixture(t)
	r := &store.LeaderChatRequest{ID: "tool-turn-1", LeaderID: leaderID, ConversationID: convID, Actor: "owner", Question: "创建一个数字人叫小芽，岗位前端", Attachments: "null"}
	if _, err := s.Store.BeginLeaderChatRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.Store.ClaimLeaderQuickRequest(ctx, r.ID); err != nil || !ok {
		t.Fatalf("claim=%v err=%v", ok, err)
	}
	turn := &leaderToolTurn{svc: s, req: r}
	cfg, closeBridge, err := turn.start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer closeBridge()
	if !cfg.LeaderTools || len(cfg.CodexOverrides) != 1 || !strings.Contains(cfg.ClaudeConfig, "atolla_leader") {
		t.Fatalf("invalid runtime: %+v", cfg)
	}
	// CLI 的 never 审批策略下，平台工具必须显式免交互审批；仅允许本桥实际公开的工具。
	var codexConfig struct {
		MCPServers map[string]struct {
			DefaultToolsApprovalMode string   `toml:"default_tools_approval_mode"`
			EnabledTools             []string `toml:"enabled_tools"`
		} `toml:"mcp_servers"`
	}
	if err := toml.Unmarshal([]byte(cfg.CodexOverrides[0]), &codexConfig); err != nil {
		t.Fatalf("invalid CLI config: %v", err)
	}
	bridgeConfig := codexConfig.MCPServers["atolla_leader"]
	if bridgeConfig.DefaultToolsApprovalMode != "approve" {
		t.Fatalf("leader tools still require CLI approval: %+v", bridgeConfig)
	}
	if len(bridgeConfig.EnabledTools) != len(leaderbridge.Tools) {
		t.Fatalf("leader tool allowlist mismatch: %v", bridgeConfig.EnabledTools)
	}
	for i, tool := range leaderbridge.Tools {
		if bridgeConfig.EnabledTools[i] != tool.Name {
			t.Fatalf("leader tool allowlist mismatch: %v", bridgeConfig.EnabledTools)
		}
	}
	if _, err := turn.call(ctx, "agent_info", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("tool-first read: %v", err)
	}
	state, _ := s.Store.LeaderChatRequestState(ctx, r.ID)
	if state != "tool_active" {
		t.Fatalf("tool-first state=%s", state)
	}
	if _, err := turn.call(ctx, "reply_user", json.RawMessage(`{"text":"我已创建小芽。"}`)); err == nil {
		t.Fatal("unverified quick claim")
	}
	if _, err := turn.call(ctx, "reply_user", json.RawMessage(`{"text":"我先看看现有数字人的分工。"}`)); err != nil {
		t.Fatal(err)
	}
	state, _ = s.Store.LeaderChatRequestState(ctx, r.ID)
	if state != "tool_replied" {
		t.Fatalf("state=%s", state)
	}
	if queued, err := s.Store.ClaimLeaderChatRequest(ctx); err != nil || queued != nil {
		t.Fatalf("old worker claimed tool turn: %+v %v", queued, err)
	}
	result, err := turn.call(ctx, "agent_manage", json.RawMessage(`{"action":"create_agent","name":"小芽","role":"前端","engine":"codex"}`))
	if err != nil || result.(*LeaderProposalResult).AgentID <= 0 {
		t.Fatalf("create=%+v err=%v", result, err)
	}
	if _, err := turn.call(ctx, "agent_manage", json.RawMessage(`{"action":"create_agent","name":"小芽2","role":"测试"}`)); err == nil {
		t.Fatal("second action should be denied")
	}
	var count int
	if err := s.Store.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM leader_tool_events WHERE request_id=?`, r.ID).Scan(&count); err != nil || count != 5 {
		t.Fatalf("audit count=%d err=%v", count, err)
	}
	if err := s.Store.FinishLeaderToolRequest(ctx, r.ID, "done"); err != nil {
		t.Fatal(err)
	}
}

func TestLeaderToolCapabilityRequiresToken(t *testing.T) {
	ctx := context.Background()
	s, leaderID, convID := leaderChatFixture(t)
	r := &store.LeaderChatRequest{ID: "tool-turn-2", LeaderID: leaderID, ConversationID: convID, Actor: "owner", Question: "查任务", Attachments: "null"}
	if _, err := s.Store.BeginLeaderChatRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	turn := &leaderToolTurn{svc: s, req: r}
	cfg, closeBridge, err := turn.start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer closeBridge()
	// MCP 门面可以初始化，直接越过能力令牌调用服务端必须失败。
	var config struct {
		MCP map[string]struct {
			Env map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(cfg.ClaudeConfig), &config); err != nil {
		t.Fatal(err)
	}
	addr := config.MCP["atolla_leader"].Env["ATOLLA_LEADER_ADDR"]
	req, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/call", bytes.NewBufferString(`{"name":"agent_info","arguments":{}}`))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthorized status=%d", resp.StatusCode)
	}
	if !leaderbridge.KnownTool("reply_user") || leaderbridge.KnownTool("shell") {
		t.Fatal("tool allowlist is wrong")
	}
}

func TestLeaderCanPersistMultipleUserMessagesInOneTurn(t *testing.T) {
	ctx := context.Background()
	s, leaderID, convID := leaderChatFixture(t)
	worker, err := s.Store.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "后端小 A", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	taskID, err := s.Store.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: worker, Status: store.TaskExecuting, Question: "检查登录模块", Position: 1})
	if err != nil {
		t.Fatal(err)
	}
	r := &store.LeaderChatRequest{ID: "multi-message", LeaderID: leaderID, ConversationID: convID, Actor: "owner", Question: "检查登录模块", Attachments: "null"}
	if _, err := s.Store.BeginLeaderChatRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.Store.ClaimLeaderQuickRequest(ctx, r.ID); err != nil || !ok {
		t.Fatalf("claim=%v err=%v", ok, err)
	}
	turn := &leaderToolTurn{svc: s, req: r}
	first, err := turn.call(ctx, "send_user_message", json.RawMessage(`{"content":"我先核对可用数字人。","message_type":"progress"}`))
	if err != nil {
		t.Fatal(err)
	}
	second, err := turn.call(ctx, "send_user_message", json.RawMessage(`{"content":"任务已经开始执行。","message_type":"notification","related_task_id":`+strconv.FormatInt(taskID, 10)+`}`))
	if err != nil {
		t.Fatal(err)
	}
	firstResult := first.(map[string]any)
	secondResult := second.(map[string]any)
	if firstResult["status"] != "sent" || secondResult["status"] != "sent" || firstResult["message_id"] == secondResult["message_id"] {
		t.Fatalf("first=%#v second=%#v", first, second)
	}
	if err := s.finishLeaderToolTurn(r, turn, nil, "我会继续跟进两个检查步骤的结果。"); err != nil {
		t.Fatal(err)
	}
	stages, err := s.Store.ListLeaderVisibleStages(ctx, convID, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stages) != 3 || stages[0].Content != "我先核对可用数字人。" || stages[1].Content != "任务已经开始执行。" || stages[2].Content != "我会继续跟进两个检查步骤的结果。" || stages[2].Stage != "done" {
		t.Fatalf("stages=%#v", stages)
	}
	var firstMeta, secondMeta map[string]any
	if err := json.Unmarshal([]byte(stages[0].MetaJSON), &firstMeta); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(stages[1].MetaJSON), &secondMeta); err != nil {
		t.Fatal(err)
	}
	if firstMeta["sender_type"] != "leader" || firstMeta["sender_id"] != float64(leaderID) || firstMeta["message_type"] != "progress" {
		t.Fatalf("first meta=%#v", firstMeta)
	}
	if secondMeta["related_task_id"] != float64(taskID) || secondMeta["message_type"] != "notification" {
		t.Fatalf("second meta=%#v", secondMeta)
	}
}

func TestLeaderUserMessageValidationDoesNotPersist(t *testing.T) {
	ctx := context.Background()
	s, leaderID, convID := leaderChatFixture(t)
	r := &store.LeaderChatRequest{ID: "invalid-message", LeaderID: leaderID, ConversationID: convID, Actor: "owner", Question: "汇报进度", Attachments: "null"}
	if _, err := s.Store.BeginLeaderChatRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.Store.ClaimLeaderQuickRequest(ctx, r.ID); err != nil || !ok {
		t.Fatalf("claim=%v err=%v", ok, err)
	}
	turn := &leaderToolTurn{svc: s, req: r}
	for _, args := range []string{
		`{"content":"无效类型","message_type":"debug"}`,
		`{"content":"不存在的任务","message_type":"result","related_task_id":999999}`,
	} {
		if _, err := turn.call(ctx, "send_user_message", json.RawMessage(args)); err == nil {
			t.Fatalf("invalid message accepted: %s", args)
		}
	}
	stages, err := s.Store.ListLeaderVisibleStages(ctx, convID, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stages) != 0 {
		t.Fatalf("invalid messages persisted: %#v", stages)
	}
}

func TestLeaderCanCorrectRejectedUserMessageInSameTurn(t *testing.T) {
	ctx := context.Background()
	s, leaderID, convID := leaderChatFixture(t)
	r := &store.LeaderChatRequest{ID: "message-retry", LeaderID: leaderID, ConversationID: convID, Actor: "owner", Question: "介绍你的工作方式", Attachments: "null"}
	if _, err := s.Store.BeginLeaderChatRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.Store.ClaimLeaderQuickRequest(ctx, r.ID); err != nil || !ok {
		t.Fatalf("claim=%v err=%v", ok, err)
	}
	turn := &leaderToolTurn{svc: s, req: r}
	if _, err := turn.call(ctx, "send_user_message", json.RawMessage(`{"content":"无效类型","message_type":"debug"}`)); err == nil {
		t.Fatal("invalid message accepted")
	}
	if _, err := turn.call(ctx, "send_user_message", json.RawMessage(`{"content":"我负责协调数字人与任务。","message_type":"notification"}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.finishLeaderToolTurn(r, turn, nil, "需要时我会继续向你汇报进展。"); err != nil {
		t.Fatal(err)
	}
	if state, err := s.Store.LeaderChatRequestState(ctx, r.ID); err != nil || state != "done" {
		t.Fatalf("state=%q err=%v", state, err)
	}
}

func TestLeaderQueueQueryWithoutAgentReturnsActiveTasks(t *testing.T) {
	ctx := context.Background()
	s, leaderID, convID := leaderChatFixture(t)
	worker, err := s.Store.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "后端小 A", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	runningID, err := s.Store.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: worker, Status: store.TaskExecuting, Question: "修复登录模块", Position: 1})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Store.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: worker, Status: store.TaskDone, Question: "已完成任务", Position: 2})
	if err != nil {
		t.Fatal(err)
	}
	r := &store.LeaderChatRequest{ID: "queue-all", LeaderID: leaderID, ConversationID: convID, Actor: "owner", Question: "当前有哪些任务正在忙碌？", Attachments: "null"}
	if _, err := s.Store.BeginLeaderChatRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.Store.ClaimLeaderQuickRequest(ctx, r.ID); err != nil || !ok {
		t.Fatalf("claim=%v err=%v", ok, err)
	}
	turn := &leaderToolTurn{svc: s, req: r}
	got, err := turn.call(ctx, "queue_action", json.RawMessage(`{"action":"query"}`))
	if err != nil {
		t.Fatal(err)
	}
	items, ok := got.([]map[string]any)
	if !ok || len(items) != 1 || items[0]["id"] != runningID || items[0]["agent"] != "后端小 A" || items[0]["status"] != store.TaskExecuting {
		t.Fatalf("query active tasks = %#v", got)
	}
	if err := s.finishLeaderToolTurn(r, turn, nil, "后端小 A 正在修复登录模块。"); err != nil {
		t.Fatal(err)
	}
	if state, err := s.Store.LeaderChatRequestState(ctx, r.ID); err != nil || state != "done" {
		t.Fatalf("request state=%q err=%v", state, err)
	}
}

func TestLeaderReadRetryDoesNotPoisonAnswerButMutationRejectionDoes(t *testing.T) {
	for _, tc := range []struct {
		name       string
		firstTool  string
		firstArgs  string
		wantStatus string
	}{
		{"read query retried", "queue_action", `{"action":"query","agent_id":-1}`, "done"},
		{"mutation rejected", "queue_action", `{"action":"not_allowed"}`, "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			s, leaderID, convID := leaderChatFixture(t)
			worker, err := s.Store.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "后端小 A", Engine: "codex"})
			if err != nil {
				t.Fatal(err)
			}
			_, err = s.Store.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: worker, Status: store.TaskExecuting, Question: "检查登录模块", Position: 1})
			if err != nil {
				t.Fatal(err)
			}
			r := &store.LeaderChatRequest{ID: "read-retry", LeaderID: leaderID, ConversationID: convID, Actor: "owner", Question: "当前有哪些任务正在忙碌？", Attachments: "null"}
			if _, err := s.Store.BeginLeaderChatRequest(ctx, r); err != nil {
				t.Fatal(err)
			}
			if ok, err := s.Store.ClaimLeaderQuickRequest(ctx, r.ID); err != nil || !ok {
				t.Fatalf("claim=%v err=%v", ok, err)
			}
			turn := &leaderToolTurn{svc: s, req: r}
			if _, err := turn.call(ctx, tc.firstTool, json.RawMessage(tc.firstArgs)); err == nil {
				t.Fatal("invalid tool call accepted")
			}
			if _, err := turn.call(ctx, "queue_action", json.RawMessage(`{"action":"query","agent_id":`+strconv.FormatInt(worker, 10)+`}`)); err != nil {
				t.Fatal(err)
			}
			if err := s.finishLeaderToolTurn(r, turn, nil, "后端小 A 正在检查登录模块。"); err != nil {
				t.Fatal(err)
			}
			if state, err := s.Store.LeaderChatRequestState(ctx, r.ID); err != nil || state != tc.wantStatus {
				t.Fatalf("request state=%q want=%q err=%v", state, tc.wantStatus, err)
			}
		})
	}
}

func TestLeaderToolDetailsDoesNotEraseUnrecoveredReadError(t *testing.T) {
	ctx := context.Background()
	s, leaderID, convID := leaderChatFixture(t)
	r := &store.LeaderChatRequest{ID: "read-not-retried", LeaderID: leaderID, ConversationID: convID, Actor: "owner", Question: "查询队列", Attachments: "null"}
	if _, err := s.Store.BeginLeaderChatRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.Store.ClaimLeaderQuickRequest(ctx, r.ID); err != nil || !ok {
		t.Fatalf("claim=%v err=%v", ok, err)
	}
	turn := &leaderToolTurn{svc: s, req: r}
	// 已有一项成功读取不能掩盖后续未纠正的查询失败。
	if _, err := turn.call(ctx, "task_status", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := turn.call(ctx, "queue_action", json.RawMessage(`{"action":"query","agent_id":-1}`)); err == nil {
		t.Fatal("invalid target accepted")
	}
	if _, err := turn.call(ctx, "tool_details", json.RawMessage(`{"name":"queue_action"}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.finishLeaderToolTurn(r, turn, nil, "队列都已核对。"); err != nil {
		t.Fatal(err)
	}
	if state, err := s.Store.LeaderChatRequestState(ctx, r.ID); err != nil || state != "failed" {
		t.Fatalf("request state=%q err=%v", state, err)
	}
}

func TestLeaderToolDoesNotTreatBusinessRejectionAsSuccess(t *testing.T) {
	for _, tc := range []struct {
		result *LeaderProposalResult
		want   bool
	}{
		{nil, true},
		{&LeaderProposalResult{Text: "未派发：队列不可用"}, true},
		{&LeaderProposalResult{Text: "未执行：创建失败"}, true},
		{&LeaderProposalResult{Text: "操作结果待人工核验，请勿重试"}, true},
		{&LeaderProposalResult{Text: "需要确认", Action: &store.LeaderActionRequest{Status: "pending"}}, false},
		{&LeaderProposalResult{Text: "已入队", TaskID: 12}, false},
	} {
		if got := leaderProposalRejected(tc.result); got != tc.want {
			t.Fatalf("result=%+v rejected=%v want=%v", tc.result, got, tc.want)
		}
	}
}

func TestLeaderReadIntentRequiresPlatformFact(t *testing.T) {
	for _, question := range []string{"查任务进度", "看看任务状态", "数字人状态怎么样", "预计多久"} {
		if !leaderNeedsRead(question) {
			t.Fatalf("should require platform read: %q", question)
		}
	}
	for _, question := range []string{"你好", "帮我修复这个按钮", "今天有什么想法"} {
		if leaderNeedsRead(question) {
			t.Fatalf("ordinary chat or mutation misclassified: %q", question)
		}
	}
}

type leaderTaskResultFixture struct {
	svc        *Service
	leaderID   int64
	leaderConv int64
	workerID   int64
	workerConv int64
	taskID     int64
	request    *store.LeaderChatRequest
}

func newLeaderTaskResultFixture(t *testing.T, status, result, failure string) leaderTaskResultFixture {
	t.Helper()
	ctx := context.Background()
	svc, leaderID, leaderConv := leaderChatFixture(t)
	workerID, err := svc.Store.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Worker", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	workerConv, err := svc.Store.CreateAndActivateAgentConversation(ctx, workerID, "Worker task")
	if err != nil {
		t.Fatal(err)
	}
	action := store.LeaderActionRequest{
		ID:             "task-result-action-" + status,
		MessageID:      time.Now().UnixNano(),
		ConversationID: leaderConv,
		LeaderID:       leaderID,
		Actor:          "owner",
		Action:         "dispatch_task",
		Payload:        "{}",
		Summary:        "派发隔离测试任务",
		ExpiresAt:      time.Now().Add(time.Minute),
	}
	taskID, err := svc.Store.CreateLeaderDispatch(ctx, action, workerID, workerConv.ID, "执行隔离测试任务", "Worker")
	if err != nil {
		t.Fatal(err)
	}
	if claimed, err := svc.Store.ClaimQueuedAgentTask(ctx, workerID); err != nil || claimed == nil || claimed.ID != taskID {
		t.Fatalf("claim=%+v err=%v", claimed, err)
	}
	if started, err := svc.Store.BeginAgentTaskExecution(ctx, taskID); err != nil || !started {
		t.Fatalf("start=%v err=%v", started, err)
	}
	userMessageID, err := svc.Store.InsertMessage(ctx, &store.Message{ConversationID: workerConv.ID, Role: "user", Status: "ok", Content: "执行隔离测试任务"})
	if err != nil {
		t.Fatal(err)
	}
	askLogID, err := svc.Store.BeginAgentAskLog(ctx, workerID, workerConv.ID, userMessageID, store.AgentAskSourceAdmin, "codex", taskID)
	if err != nil {
		t.Fatal(err)
	}
	if result != "" {
		if _, err := svc.Store.InsertMessage(ctx, &store.Message{ConversationID: workerConv.ID, Role: "assistant", Status: "ok", Content: result}); err != nil {
			t.Fatal(err)
		}
	}
	askStatus := store.AgentAskStatusCompleted
	askError := ""
	if status == store.TaskFailed {
		askStatus = store.AgentAskStatusFailed
		askError = failure
	} else if status == store.TaskCancelled {
		askStatus = store.AgentAskStatusCancelled
		askError = failure
	} else if status == store.TaskPaused {
		askStatus = store.AgentAskStatusInterrupted
		askError = failure
	}
	if err := svc.Store.FinishAgentAskLog(ctx, askLogID, 0, 0, 0, 1, askStatus, "", askError); err != nil {
		t.Fatal(err)
	}
	if status == store.TaskPaused {
		if paused, err := svc.Store.PauseAgentTaskRunning(ctx, taskID, 1); err != nil || !paused {
			t.Fatalf("pause=%v err=%v", paused, err)
		}
	} else if completed, err := svc.Store.CompleteAgentTaskRunning(ctx, taskID, status, failure); err != nil || !completed {
		t.Fatalf("complete=%v err=%v", completed, err)
	}
	request := &store.LeaderChatRequest{
		ID:             "task-result-request-" + status,
		LeaderID:       leaderID,
		ConversationID: leaderConv,
		Actor:          "owner",
		Question:       "查询任务结果",
		Attachments:    "null",
	}
	if created, err := svc.Store.BeginLeaderChatRequest(ctx, request); err != nil || !created {
		t.Fatalf("begin request=%v err=%v", created, err)
	}
	if claimed, err := svc.Store.ClaimLeaderQuickRequest(ctx, request.ID); err != nil || !claimed {
		t.Fatalf("claim request=%v err=%v", claimed, err)
	}
	return leaderTaskResultFixture{svc: svc, leaderID: leaderID, leaderConv: leaderConv, workerID: workerID, workerConv: workerConv.ID, taskID: taskID, request: request}
}

func TestLeaderTaskStatusReturnsCompleteWorkerResult(t *testing.T) {
	fullResult := "已完成登录模块检查，发现会话续期存在竞态，并补齐了覆盖并发刷新、过期令牌和退出登录的回归测试。" + strings.Repeat("完整证据", 30)
	fx := newLeaderTaskResultFixture(t, store.TaskDone, fullResult, "")
	got, err := (&leaderToolTurn{svc: fx.svc, req: fx.request}).call(context.Background(), "task_status", json.RawMessage(`{"task_id":`+strconv.FormatInt(fx.taskID, 10)+`}`))
	if err != nil {
		t.Fatal(err)
	}
	result := got.(map[string]any)
	if result["status"] != store.TaskDone || result["result"] != fullResult || result["terminal"] != true || result["result_truncated"] != false {
		t.Fatalf("task result=%#v", result)
	}
	if result["started_at"] == nil || result["finished_at"] == nil {
		t.Fatalf("missing execution time: %#v", result)
	}
	if result["completed_at"] == nil {
		t.Fatalf("missing completion time: %#v", result)
	}
	reference, ok := result["result_reference"].(map[string]any)
	if !ok || reference["task_id"] != fx.taskID || reference["conversation_id"] != fx.workerConv || reference["message_id"].(int64) <= 0 {
		t.Fatalf("invalid result reference: %#v", result["result_reference"])
	}
}

func TestLeaderTaskStatusReturnsWorkerFailureWithoutFabricatedResult(t *testing.T) {
	failure := "Worker CLI 在恢复隔离会话时返回上下文校验失败，任务未产生交付结果。" + strings.Repeat("错误详情", 24)
	fx := newLeaderTaskResultFixture(t, store.TaskFailed, "", failure)
	got, err := (&leaderToolTurn{svc: fx.svc, req: fx.request}).call(context.Background(), "task_status", json.RawMessage(`{"task_id":`+strconv.FormatInt(fx.taskID, 10)+`}`))
	if err != nil {
		t.Fatal(err)
	}
	result := got.(map[string]any)
	if result["status"] != store.TaskFailed || result["error"] != failure || result["result"] != "" || result["terminal"] != true {
		t.Fatalf("failed task result=%#v", result)
	}
}

func TestLeaderTaskStatusKeepsFullResultAfterOfflineTerminalReceipt(t *testing.T) {
	fullResult := "Worker 离线期间完成：已定位双层气泡由容器与消息组件重复背景造成，并完成样式修复与界面测试。" + strings.Repeat("离线结果", 28)
	fx := newLeaderTaskResultFixture(t, store.TaskDone, fullResult, "")
	ctx := context.Background()
	if reported, err := fx.svc.Store.ReportLeaderTaskTerminal(ctx, fx.taskID); err != nil || !reported {
		t.Fatalf("first report=%v err=%v", reported, err)
	}
	if reported, err := fx.svc.Store.ReportLeaderTaskTerminal(ctx, fx.taskID); err != nil || reported {
		t.Fatalf("duplicate report=%v err=%v", reported, err)
	}
	got, err := (&leaderToolTurn{svc: fx.svc, req: fx.request}).call(ctx, "task_status", json.RawMessage(`{"task_id":`+strconv.FormatInt(fx.taskID, 10)+`}`))
	if err != nil {
		t.Fatal(err)
	}
	result := got.(map[string]any)
	if result["result"] != fullResult || result["status"] != store.TaskDone {
		t.Fatalf("offline task result=%#v", result)
	}
	var receiptCount int
	if err := fx.svc.Store.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=? AND role='assistant' AND exclude_from_context=1`, fx.leaderConv).Scan(&receiptCount); err != nil {
		t.Fatal(err)
	}
	if receiptCount != 1 {
		t.Fatalf("terminal receipts=%d", receiptCount)
	}
}

func TestLeaderTaskStatusTruncatesOversizedResultWithExplicitMetadata(t *testing.T) {
	fullResult := strings.Repeat("长结果", 5000)
	fx := newLeaderTaskResultFixture(t, store.TaskDone, fullResult, "")
	got, err := (&leaderToolTurn{svc: fx.svc, req: fx.request}).call(context.Background(), "task_status", json.RawMessage(`{"task_id":`+strconv.FormatInt(fx.taskID, 10)+`}`))
	if err != nil {
		t.Fatal(err)
	}
	result := got.(map[string]any)
	text, _ := result["result"].(string)
	if len([]rune(text)) != 12000 || result["result_truncated"] != true || result["result_total_runes"] != len([]rune(fullResult)) {
		t.Fatalf("oversized task result length=%d meta=%#v", len([]rune(text)), result)
	}
}

func TestLeaderTaskStatusDistinguishesPausedAndCancelled(t *testing.T) {
	for _, tc := range []struct {
		status       string
		terminal     bool
		wantReported bool
	}{
		{status: store.TaskPaused, terminal: false, wantReported: false},
		{status: store.TaskCancelled, terminal: true, wantReported: true},
	} {
		t.Run(tc.status, func(t *testing.T) {
			fx := newLeaderTaskResultFixture(t, tc.status, "", "用户取消隔离任务")
			ctx := context.Background()
			got, err := (&leaderToolTurn{svc: fx.svc, req: fx.request}).call(ctx, "task_status", json.RawMessage(`{"task_id":`+strconv.FormatInt(fx.taskID, 10)+`}`))
			if err != nil {
				t.Fatal(err)
			}
			result := got.(map[string]any)
			if result["status"] != tc.status || result["terminal"] != tc.terminal {
				t.Fatalf("task state=%#v", result)
			}
			reported, err := fx.svc.Store.ReportLeaderTaskTerminal(ctx, fx.taskID)
			if err != nil || reported != tc.wantReported {
				t.Fatalf("reported=%v want=%v err=%v", reported, tc.wantReported, err)
			}
		})
	}
}

func TestLeaderTaskStatusRejectsTaskFromAnotherLeaderConversation(t *testing.T) {
	fx := newLeaderTaskResultFixture(t, store.TaskDone, "仅属于原 Leader 会话的结果", "")
	ctx := context.Background()
	otherConversation, err := fx.svc.Store.CreateAndActivateAgentConversation(ctx, fx.leaderID, "Other leader conversation")
	if err != nil {
		t.Fatal(err)
	}
	request := &store.LeaderChatRequest{
		ID:             "task-result-other-conversation",
		LeaderID:       fx.leaderID,
		ConversationID: otherConversation.ID,
		Actor:          "owner",
		Question:       "读取另一会话的任务结果",
		Attachments:    "null",
	}
	if created, err := fx.svc.Store.BeginLeaderChatRequest(ctx, request); err != nil || !created {
		t.Fatalf("begin request=%v err=%v", created, err)
	}
	if claimed, err := fx.svc.Store.ClaimLeaderQuickRequest(ctx, request.ID); err != nil || !claimed {
		t.Fatalf("claim request=%v err=%v", claimed, err)
	}
	if _, err := (&leaderToolTurn{svc: fx.svc, req: request}).call(ctx, "task_status", json.RawMessage(`{"task_id":`+strconv.FormatInt(fx.taskID, 10)+`}`)); err == nil || !strings.Contains(err.Error(), "任务不存在") {
		t.Fatalf("cross-conversation result err=%v", err)
	}
}
