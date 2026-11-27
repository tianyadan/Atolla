package store

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLeaderAutoAgentQuotaAndPending(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "leader.db"))
	if err != nil {
		t.Fatal(err)
	}
	leader, err := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "Leader", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	conv, err := st.CreateAndActivateAgentConversation(ctx, leader, "Leader")
	if err != nil {
		t.Fatal(err)
	}
	var firstAgent, availableAgent int64
	for i := 0; i < 3; i++ {
		id, err := st.InsertMessage(ctx, &Message{ConversationID: conv.ID, Role: "user", Content: fmt.Sprintf("任务%d", i)})
		if err != nil {
			t.Fatal(err)
		}
		a := LeaderActionRequest{ID: fmt.Sprintf("action-%d", i), MessageID: id, ConversationID: conv.ID, LeaderID: leader, Actor: "owner", Action: "dispatch_task", Payload: "{}", ExpiresAt: time.Now().Add(time.Minute)}
		agent, err := st.CreateLeaderAutoAgentPending(ctx, a, fmt.Sprintf("自动-%d", i), "前端", "codex", "/work", LeaderPendingDispatch{Task: fmt.Sprintf("任务%d", i), Reason: "全员忙且最短待办超过 2"})
		if err != nil || agent <= 0 {
			t.Fatalf("create %d: %d %v", i, agent, err)
		}
		created, err := st.GetManagedAgent(ctx, agent)
		if err != nil || created.Status != "initializing" {
			t.Fatalf("initialization gate: %+v %v", created, err)
		}
		queue, err := st.ListAgentTaskQueue(ctx, agent, 0)
		if err != nil || len(queue) != 0 {
			t.Fatalf("task entered queue before initialization: %+v %v", queue, err)
		}
		if i == 0 {
			firstAgent = agent
		}
		if i == 1 {
			availableAgent = agent
		}
	}
	initializing, err := st.ListLeaderAutoInitializations(ctx)
	if err != nil || len(initializing) != 3 {
		t.Fatalf("initialization list: %+v %v", initializing, err)
	}
	audits, err := st.ListLeaderAutoCreationAudits(ctx, 10)
	if err != nil || len(audits) != 3 || audits[0].Status != "initializing" || audits[0].Reason == "" {
		t.Fatalf("creation audit: %+v %v", audits, err)
	}
	if ok, err := st.FinishLeaderAutoInitialization(ctx, firstAgent, "执行引擎不可用"); err != nil || !ok {
		t.Fatalf("initialization failure: %v %v", ok, err)
	}
	audits, err = st.ListLeaderAutoCreationAudits(ctx, 10)
	if err != nil || audits[2].Status != "failed" {
		t.Fatalf("failure audit: %+v %v", audits, err)
	}
	if ok, err := st.FinishLeaderAutoInitialization(ctx, firstAgent, "执行引擎不可用"); err != nil || ok {
		t.Fatalf("duplicate failure must not emit twice: %v %v", ok, err)
	}
	if pending, err := st.ListLeaderPendingDispatch(ctx); err != nil || len(pending) != 3 || !strings.Contains(pending[0].Reason, "初始化失败") {
		t.Fatalf("failed init lost pending task: %+v %v", pending, err)
	}
	if ok, err := st.FinishLeaderAutoInitialization(ctx, firstAgent, ""); err != nil || !ok {
		t.Fatalf("recovered prerequisites: %v %v", ok, err)
	}
	audits, err = st.ListLeaderAutoCreationAudits(ctx, 10)
	if err != nil || audits[2].Status != "ready" {
		t.Fatalf("recovery audit: %+v %v", audits, err)
	}
	count, err := st.CountExistingLeaderAutoAgents(ctx)
	if err != nil || count != 3 {
		t.Fatalf("count %d %v", count, err)
	}
	id, _ := st.InsertMessage(ctx, &Message{ConversationID: conv.ID, Role: "user", Content: "任务3"})
	a := LeaderActionRequest{ID: "action-3", MessageID: id, ConversationID: conv.ID, LeaderID: leader, Actor: "owner", Action: "dispatch_task", Payload: "{}", ExpiresAt: time.Now().Add(time.Minute)}
	if _, err = st.CreateLeaderAutoAgentPending(ctx, a, "自动-3", "前端", "codex", "/work", LeaderPendingDispatch{Task: "任务3"}); err == nil {
		t.Fatal("fourth auto agent created")
	}
	if err = st.CreateLeaderPendingDispatch(ctx, a, LeaderPendingDispatch{Task: "任务3", Reason: "配额满"}); err != nil {
		t.Fatal(err)
	}
	items, err := st.ListLeaderPendingDispatch(ctx)
	if err != nil || len(items) != 4 || items[3].Task != "任务3" {
		t.Fatalf("pending %+v %v", items, err)
	}
	if err = st.CreateLeaderPendingDispatch(ctx, a, LeaderPendingDispatch{Task: "任务3"}); err == nil {
		t.Fatal("duplicate message accepted")
	}
	// 删除后只释放现存自建额度，不反写动作来源记录。
	if err = st.DeleteManagedAgent(ctx, firstAgent); err != nil {
		t.Fatal(err)
	}
	if count, err = st.CountExistingLeaderAutoAgents(ctx); err != nil || count != 2 {
		t.Fatalf("quota after deletion: %d %v", count, err)
	}
	worker, err := st.GetManagedAgent(ctx, availableAgent)
	if err != nil || worker == nil {
		t.Fatalf("available worker: %+v %v", worker, err)
	}
	if _, err = st.AssignLeaderPendingDispatch(ctx, items[3], availableAgent, worker.ConversationID, worker.Name, 20, nil); err == nil {
		t.Fatal("initializing agent accepted task")
	}
	if ok, err := st.FinishLeaderAutoInitialization(ctx, availableAgent, ""); err != nil || !ok {
		t.Fatalf("finish init: %v %v", ok, err)
	}
	taskID, err := st.AssignLeaderPendingDispatch(ctx, items[3], availableAgent, worker.ConversationID, worker.Name, 20, nil, LeaderEstimateEvidence{Source: "default", Project: "项目甲"})
	if err != nil || taskID <= 0 {
		t.Fatalf("reassign: %d %v", taskID, err)
	}
	if _, err := st.AssignLeaderPendingDispatch(ctx, items[3], availableAgent, worker.ConversationID, worker.Name, 20, nil); err == nil {
		t.Fatal("pending task assigned twice")
	}
	if e, err := st.GetLeaderEstimateEvidence(ctx, taskID); err != nil || e.Project != "项目甲" {
		t.Fatalf("reassigned estimate: %+v %v", e, err)
	}
}

func TestLeaderNotificationGate(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "gate.db"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, tc := range []struct {
		key  string
		at   time.Time
		want bool
	}{{"a", now, true}, {"b", now.Add(30 * time.Minute), false}, {"c", now.Add(time.Hour), true}} {
		got, err := st.ClaimLeaderNotification(ctx, tc.key, tc.at)
		if err != nil || got != tc.want {
			t.Fatalf("%s got %v want %v: %v", tc.key, got, tc.want, err)
		}
	}
}

func TestLeaderEstimateUsesCompletedRoleProjectRuntime(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "estimate.db"))
	if err != nil {
		t.Fatal(err)
	}
	role := "前端"
	agentID, err := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "前端工", Engine: "codex", JobRole: &role})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for i, duration := range []int{10, 20, 30, 40, 50} {
		started, finished := now.Add(-time.Duration(duration+1)*time.Minute), now.Add(-time.Minute)
		_, err = st.InsertAgentTaskQueue(ctx, AgentTaskQueueItem{AgentID: agentID, Status: TaskDone, Question: fmt.Sprintf("修复项目甲页面%d", i), StartedAt: &started, FinishedAt: &finished})
		if err != nil {
			t.Fatal(err)
		}
	}
	minutes, samples, err := st.EstimateLeaderTaskMinutes(ctx, "前端", "项目甲")
	if err != nil || samples != 5 || minutes != 40 {
		t.Fatalf("project P75: minutes=%d samples=%d err=%v", minutes, samples, err)
	}
	_, samples, err = st.EstimateLeaderTaskMinutes(ctx, "前端", "项目乙")
	if err != nil || samples != 0 {
		t.Fatalf("project isolation: %d %v", samples, err)
	}
}

func TestLeaderNotificationCandidatePriorityAndRetry(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "notify.db"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, c := range []LeaderNotificationCandidate{{Key: "done:1", AgentID: 1, Priority: 50, Title: "完成"}, {Key: "health:2", AgentID: 2, Priority: 80, Title: "需关注"}} {
		if inserted, queueErr := st.QueueLeaderNotification(ctx, c, now.Add(-10*time.Second)); queueErr != nil || !inserted {
			t.Fatalf("first queue: %v %v", inserted, queueErr)
		}
		if inserted, queueErr := st.QueueLeaderNotification(ctx, c, now.Add(-10*time.Second)); queueErr != nil || inserted {
			t.Fatalf("duplicate queue: %v %v", inserted, queueErr)
		}
	}
	c, err := st.ClaimLeaderNotificationCandidate(ctx, now)
	if err != nil || c == nil || c.Key != "health:2" {
		t.Fatalf("priority: %+v %v", c, err)
	}
	if err = st.FinishLeaderNotificationCandidate(ctx, c.Key, false, now); err != nil {
		t.Fatal(err)
	}
	c, err = st.ClaimLeaderNotificationCandidate(ctx, now)
	if err != nil || c == nil || c.Key != "done:1" {
		t.Fatalf("retry should back off: %+v %v", c, err)
	}
	if err = st.FinishLeaderNotificationCandidate(ctx, c.Key, true, now); err != nil {
		t.Fatal(err)
	}
	c, err = st.ClaimLeaderNotificationCandidate(ctx, now.Add(time.Minute))
	if err != nil || c != nil {
		t.Fatalf("obsolete candidate should not be replayed: %+v %v", c, err)
	}
	audit, err := st.ListLeaderNotificationAudits(ctx, 10)
	if err != nil || len(audit) != 2 || audit[0].State == "" {
		t.Fatalf("notification audit: %+v %v", audit, err)
	}
	states := map[string]string{}
	for _, item := range audit {
		states[item.Key] = item.State
		if item.Reason == "" {
			t.Fatalf("missing decision reason: %+v", item)
		}
	}
	if states["done:1"] != "sent" || states["health:2"] != "superseded" {
		t.Fatalf("wrong notification decisions: %+v", states)
	}
}

func TestLeaderNotificationRecoversUnknownSendWithoutReplay(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "unknown-notify.db"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := st.QueueLeaderNotification(ctx, LeaderNotificationCandidate{Key: "uncertain", Title: "健康", Body: "持续异常", Priority: 90}, now.Add(-3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if c, err := st.ClaimLeaderNotificationCandidate(ctx, now.Add(-3*time.Hour+10*time.Second)); err != nil || c == nil {
		t.Fatalf("claim: %+v %v", c, err)
	}
	if n, err := st.RecoverUncertainLeaderNotifications(ctx, now); err != nil || n != 1 {
		t.Fatalf("recover: %d %v", n, err)
	}
	if n, err := st.RecoverUncertainLeaderNotifications(ctx, now); err != nil || n != 0 {
		t.Fatalf("idempotent recovery: %d %v", n, err)
	}
	if c, err := st.ClaimLeaderNotificationCandidate(ctx, now); err != nil || c != nil {
		t.Fatalf("uncertain send replayed: %+v %v", c, err)
	}
	audit, err := st.ListLeaderNotificationAudits(ctx, 10)
	if err != nil || len(audit) != 1 || audit[0].State != "unknown" || audit[0].Reason == "" {
		t.Fatalf("audit: %+v %v", audit, err)
	}
}

func TestLeaderNotificationCapsAllCandidateKinds(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "limit-notify.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.QueueLeaderNotification(ctx, LeaderNotificationCandidate{Key: "health:long", Title: "执行进展", Body: strings.Repeat("状态", 100) + "更多内容"}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	audit, err := st.ListLeaderNotificationAudits(ctx, 10)
	if err != nil || len(audit) != 1 || len([]rune(audit[0].Title+audit[0].Body)) != 100 {
		t.Fatalf("length limit: %+v %v", audit, err)
	}
	if _, err := st.QueueLeaderNotification(ctx, LeaderNotificationCandidate{Key: "health:empty", Title: strings.Repeat("标题", 100)}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	audit, err = st.ListLeaderNotificationAudits(ctx, 10)
	if err != nil || len(audit) != 2 || audit[0].Body == "" || len([]rune(audit[0].Title+audit[0].Body)) > 100 {
		t.Fatalf("empty body fallback: %+v %v", audit, err)
	}
}

func TestLeaderQueuedRecoverySelectsOnlyQueuedTasks(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "queued-recovery.db"))
	if err != nil {
		t.Fatal(err)
	}
	worker, err := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "worker", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	queued, err := st.InsertAgentTaskQueue(ctx, AgentTaskQueueItem{AgentID: worker, Status: TaskQueued, Question: "queued", Position: 1})
	if err != nil {
		t.Fatal(err)
	}
	finished, err := st.InsertAgentTaskQueue(ctx, AgentTaskQueueItem{AgentID: worker, Status: TaskDone, Question: "done", Position: 2})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{queued, finished} {
		if err := st.SetLeaderTaskEstimate(ctx, id, worker, 15); err != nil {
			t.Fatal(err)
		}
	}
	ids, err := st.ListLeaderQueuedAgentIDs(ctx)
	if err != nil || len(ids) != 1 || ids[0] != worker {
		t.Fatalf("queued recovery candidates: %v %v", ids, err)
	}
}

func TestLeaderNotificationSuppressedAndExpiredAudited(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "notify-audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err = st.QueueLeaderNotification(ctx, LeaderNotificationCandidate{Key: "old", Title: "旧消息"}, now.Add(-3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err = st.QueueLeaderNotification(ctx, LeaderNotificationCandidate{Key: "chat-open", Title: "已查看"}, now.Add(-10*time.Second)); err != nil {
		t.Fatal(err)
	}
	c, err := st.ClaimLeaderNotificationCandidate(ctx, now)
	if err != nil || c == nil || c.Key != "chat-open" {
		t.Fatalf("candidate: %+v %v", c, err)
	}
	if err = st.SuppressLeaderNotificationCandidate(ctx, c.Key, "用户正在查看数字人会话"); err != nil {
		t.Fatal(err)
	}
	audit, err := st.ListLeaderNotificationAudits(ctx, 10)
	if err != nil || len(audit) != 2 {
		t.Fatalf("audit: %+v %v", audit, err)
	}
	states := map[string]string{}
	for _, item := range audit {
		states[item.Key] = item.State
	}
	if states["old"] != "expired" || states["chat-open"] != "suppressed" {
		t.Fatalf("states: %+v", states)
	}
}
