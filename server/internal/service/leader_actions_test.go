package service

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"atolla/server/internal/store"
)

func TestLeaderProposalRequiresUniqueEvidenceAndNeverDispatchesLeader(t *testing.T) {
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "leader.db"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	leader, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex"})
	path := "/work/atolla"
	role := "前端"
	worker, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "前端小X", Engine: "codex", JobRole: &role, PreferredWorkDir: &path})
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st}
	conv, _ := st.CreateAndActivateAgentConversation(ctx, leader, "Leader")
	msg := func(text string) int64 {
		id, err := st.InsertMessage(ctx, &store.Message{ConversationID: conv.ID, Role: "user", Content: text})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	firstMessage := msg("请前端优化聊天气泡，项目 atolla")
	result, err := svc.ProcessLeaderProposal(ctx, leader, conv.ID, firstMessage, "owner", `{"leader_action":{"action":"dispatch_task","task":"优化聊天气泡","project":"atolla","direction":"frontend"}}`)
	if err != nil || result == nil || result.TaskID <= 0 || result.AgentID != worker {
		t.Fatalf("dispatch %+v, %v", result, err)
	}
	again, err := svc.ProcessLeaderProposal(ctx, leader, conv.ID, firstMessage, "owner", `{"leader_action":{"action":"dispatch_task","task":"优化聊天气泡","project":"atolla","direction":"frontend"}}`)
	if err != nil || again.TaskID != result.TaskID {
		t.Fatalf("duplicate %+v, %v", again, err)
	}
	_, err = svc.ProcessLeaderProposal(ctx, leader, conv.ID, msg("让 Leader 自己做"), "owner", `{"leader_action":{"action":"dispatch_task","agent_id":`+strconv.FormatInt(leader, 10)+`,"task":"run"}}`)
	if err == nil {
		t.Fatal("Leader assigned a task to itself")
	}
	other, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "另一个前端", Engine: "codex", JobRole: &role, PreferredWorkDir: &path})
	ambiguous, err := svc.ProcessLeaderProposal(ctx, leader, conv.ID, msg("前端改页面，项目 atolla"), "owner", `{"leader_action":{"action":"dispatch_task","task":"改页面","project":"atolla","direction":"frontend"}}`)
	if err != nil || ambiguous == nil || ambiguous.AgentID != other || ambiguous.TaskID <= 0 {
		t.Fatalf("ambiguous %+v, %v", ambiguous, err)
	}
}

func TestLeaderPauseCurrentRequiresUserIntentAndConfirmation(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "pause-card.db"))
	if err != nil {
		t.Fatal(err)
	}
	leader, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex"})
	worker, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "小X", Engine: "codex"})
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	conv, _ := st.CreateAndActivateAgentConversation(ctx, leader, "Leader")
	running, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: worker, Status: store.TaskRunning, Question: "A", Position: 1})
	svc := &Service{Store: st}
	proposal := `{"leader_action":{"action":"pause_current","agent_id":` + strconv.FormatInt(worker, 10) + `}}`
	notAsked, _ := st.InsertMessage(ctx, &store.Message{ConversationID: conv.ID, Role: "user", Content: "小X 进度怎样"})
	if _, err := svc.ProcessLeaderProposal(ctx, leader, conv.ID, notAsked, "owner", proposal); err == nil {
		t.Fatal("model invented an interruption")
	}
	msg, _ := st.InsertMessage(ctx, &store.Message{ConversationID: conv.ID, Role: "user", Content: "打断小X当前任务并保留待续"})
	card, err := svc.ProcessLeaderProposal(ctx, leader, conv.ID, msg, "owner", proposal)
	if err != nil || card == nil || card.Action == nil || card.Action.Status != "pending" {
		t.Fatalf("card: %+v %v", card, err)
	}
	item, _ := st.GetAgentTaskQueueItem(ctx, running)
	if item.Status != store.TaskRunning {
		t.Fatalf("changed before confirmation: %+v", item)
	}
	result, err := svc.DecideLeaderAction(ctx, card.Action.ID, "owner", true)
	if err != nil || result.Status != "succeeded" {
		t.Fatalf("decision: %+v %v", result, err)
	}
	item, _ = st.GetAgentTaskQueueItem(ctx, running)
	if item.Status != store.TaskQueued {
		t.Fatalf("unstarted task not returned: %+v", item)
	}
}

func TestLeaderProposalRejectsDirectionContradictingUser(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "direction.db"))
	if err != nil {
		t.Fatal(err)
	}
	leader, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex"})
	path, role := "/work/atolla", "后端"
	_, _ = st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "后端小X", Engine: "codex", JobRole: &role, PreferredWorkDir: &path})
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	conv, _ := st.CreateAndActivateAgentConversation(ctx, leader, "Leader")
	msg, _ := st.InsertMessage(ctx, &store.Message{ConversationID: conv.ID, Role: "user", Content: "把 atolla 前端页面优化一下"})
	svc := &Service{Store: st}
	result, err := svc.ProcessLeaderProposal(ctx, leader, conv.ID, msg, "owner", `{"leader_action":{"action":"dispatch_task","task":"前端页面优化","project":"atolla","direction":"backend"}}`)
	if err == nil && result != nil && result.TaskID > 0 {
		t.Fatalf("contradictory direction dispatched: %+v", result)
	}
}

func TestLeaderPathAloneCannotInventUniqueOwnership(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "path.db"))
	if err != nil {
		t.Fatal(err)
	}
	leader, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex"})
	path, role := "/work/atolla", "后端"
	_, _ = st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "小X", Engine: "codex", JobRole: &role, PreferredWorkDir: &path})
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	conv, _ := st.CreateAndActivateAgentConversation(ctx, leader, "Leader")
	msg, _ := st.InsertMessage(ctx, &store.Message{ConversationID: conv.ID, Role: "user", Content: "修复 server/internal/store 的竞态"})
	result, err := (&Service{Store: st}).ProcessLeaderProposal(ctx, leader, conv.ID, msg, "owner", `{"leader_action":{"action":"dispatch_task","task":"修复 server/internal/store 的竞态","path":"server/internal/store"}}`)
	if err != nil || result == nil || result.TaskID <= 0 || result.AgentID == 0 {
		t.Fatalf("path-only auto dispatch: %+v %v", result, err)
	}
}

func TestLeaderProjectOnlyCanMatchUniqueAgent(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "project.db"))
	if err != nil {
		t.Fatal(err)
	}
	leader, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex"})
	path := "/work/atolla"
	worker, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "小X", Engine: "codex", PreferredWorkDir: &path})
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	conv, _ := st.CreateAndActivateAgentConversation(ctx, leader, "Leader")
	msg, _ := st.InsertMessage(ctx, &store.Message{ConversationID: conv.ID, Role: "user", Content: "请处理 atolla 的页面问题"})
	result, err := (&Service{Store: st}).ProcessLeaderProposal(ctx, leader, conv.ID, msg, "owner", `{"leader_action":{"action":"dispatch_task","task":"处理 atolla 的页面问题","project":"atolla"}}`)
	if err != nil || result == nil || result.AgentID != worker || result.TaskID <= 0 {
		t.Fatalf("project-only match: %+v %v", result, err)
	}
}

func TestLeaderDoesNotMatchInitializingAgent(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "initializing.db"))
	if err != nil {
		t.Fatal(err)
	}
	leader, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex"})
	path := "/work/atolla"
	worker, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "小X", Engine: "codex", WorkspacePath: &path})
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SQLDB().ExecContext(ctx, `UPDATE managed_agents SET status='initializing' WHERE id=?`, worker); err != nil {
		t.Fatal(err)
	}
	conv, err := st.CreateAndActivateAgentConversation(ctx, leader, "Leader")
	if err != nil {
		t.Fatal(err)
	}
	msg, err := st.InsertMessage(ctx, &store.Message{ConversationID: conv.ID, Role: "user", Content: "请小X处理 atolla 的页面问题"})
	if err != nil {
		t.Fatal(err)
	}
	result, err := (&Service{Store: st}).ProcessLeaderProposal(ctx, leader, conv.ID, msg, "owner", `{"leader_action":{"action":"dispatch_task","agent_id":`+strconv.FormatInt(worker, 10)+`,"task":"处理 atolla 的页面问题"}}`)
	if err == nil && result != nil && result.TaskID > 0 {
		t.Fatalf("initializing agent received task: %+v", result)
	}
}

func TestLeaderQueryTaskUsesExactUserNumberAndOriginalConversation(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "query.db"))
	if err != nil {
		t.Fatal(err)
	}
	leader, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex"})
	worker, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "小X", Engine: "codex"})
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	conv, _ := st.CreateAndActivateAgentConversation(ctx, leader, "Leader")
	workerConv, _ := st.CreateAndActivateAgentConversation(ctx, worker, "原对话")
	taskID, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: worker, ConversationID: workerConv.ID, Status: store.TaskDone, Question: "检查", Position: 1})
	svc := &Service{Store: st}
	message, _ := st.InsertMessage(ctx, &store.Message{ConversationID: conv.ID, Role: "user", Content: "查询任务 #" + strconv.FormatInt(taskID, 10) + " 的进度"})
	proposal := `{"leader_action":{"action":"query_task","task_id":` + strconv.FormatInt(taskID, 10) + `}}`
	result, err := svc.ProcessLeaderProposal(ctx, leader, conv.ID, message, "owner", proposal)
	if err != nil || result == nil || result.AgentID != worker || result.ConversationID != workerConv.ID || !strings.Contains(result.Text, "已完成") {
		t.Fatalf("query: %+v %v", result, err)
	}
	other, _ := st.InsertMessage(ctx, &store.Message{ConversationID: conv.ID, Role: "user", Content: "查询任务 #" + strconv.FormatInt(taskID*10, 10)})
	if _, err := svc.ProcessLeaderProposal(ctx, leader, conv.ID, other, "owner", proposal); err == nil {
		t.Fatal("prefix of another task ID must not grant lookup")
	}
}

func TestLeaderCannotDropExplicitFrontendDirection(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "omitted-direction.db"))
	if err != nil {
		t.Fatal(err)
	}
	leader, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex"})
	path, role := "/work/atolla", "后端"
	backend, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "小X", Engine: "codex", WorkspacePath: &path, JobRole: &role})
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	conv, _ := st.CreateAndActivateAgentConversation(ctx, leader, "Leader")
	msg, _ := st.InsertMessage(ctx, &store.Message{ConversationID: conv.ID, Role: "user", Content: "修复 atolla 的前端按钮"})
	result, err := (&Service{Store: st}).ProcessLeaderProposal(ctx, leader, conv.ID, msg, "owner", `{"leader_action":{"action":"dispatch_task","task":"修复 atolla 的前端按钮","project":"atolla"}}`)
	if err != nil || result == nil || result.AgentID == backend || result.TaskID != 0 {
		t.Fatalf("misrouted frontend task: %+v %v", result, err)
	}
	created, _ := st.GetManagedAgent(ctx, result.AgentID)
	if created == nil || created.JobRole != "前端" || created.Status != "initializing" {
		t.Fatalf("auto-created wrong role: %+v", created)
	}
	pending, err := st.ListLeaderPendingDispatch(ctx)
	if err != nil || len(pending) != 1 || pending[0].Task != "修复 atolla 的前端按钮" {
		t.Fatalf("missing pending task: %+v %v", pending, err)
	}
}

func TestLeaderCapacityIgnoresIdleUnrelatedRole(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "capacity-role.db"))
	if err != nil {
		t.Fatal(err)
	}
	leader, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex"})
	frontendRole, backendRole := "前端", "后端"
	front, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "前端员工", Engine: "codex", JobRole: &frontendRole})
	_, _ = st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "后端员工", Engine: "codex", JobRole: &backendRole})
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	if err := st.SetManagedAgentStatus(ctx, front, "running", "", 0, 0); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: front, Status: store.TaskQueued, Question: "前端待办", Position: i + 1}); err != nil {
			t.Fatal(err)
		}
	}
	conv, _ := st.CreateAndActivateAgentConversation(ctx, leader, "Leader")
	msg, _ := st.InsertMessage(ctx, &store.Message{ConversationID: conv.ID, Role: "user", Content: "修复前端按钮"})
	result, err := (&Service{Store: st}).ProcessLeaderProposal(ctx, leader, conv.ID, msg, "owner", `{"leader_action":{"action":"dispatch_task","task":"修复前端按钮","direction":"frontend"}}`)
	if err != nil || result == nil || result.AgentID == front || result.TaskID != 0 {
		t.Fatalf("unrelated idle worker blocked creation: %+v %v", result, err)
	}
	created, err := st.GetManagedAgent(ctx, result.AgentID)
	if err != nil || created == nil || created.Status != "initializing" || created.JobRole != "前端" {
		t.Fatalf("missing frontend capacity: %+v %v", created, err)
	}
}

func TestLeaderSensitiveActionConfirmAndReject(t *testing.T) {
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "leader-sensitive.db"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	leader, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex"})
	worker, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Worker", Engine: "codex"})
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	first, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: worker, Status: store.TaskQueued, Question: "待做", Position: 1})
	second, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: worker, Status: store.TaskDone, Question: "已完成", Position: 2})
	svc := &Service{Store: st}
	conv, _ := st.CreateAndActivateAgentConversation(ctx, leader, "Leader")
	msg := func(text string) int64 {
		id, err := st.InsertMessage(ctx, &store.Message{ConversationID: conv.ID, Role: "user", Content: text})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	proposal := `{"leader_action":{"action":"clear_queue","agent_id":` + strconv.FormatInt(worker, 10) + `}}`
	card, err := svc.ProcessLeaderProposal(ctx, leader, conv.ID, msg("清空 Worker 待做任务"), "owner", proposal)
	if err != nil || card == nil || card.Action == nil || card.Action.Status != "pending" {
		t.Fatalf("card=%+v err=%v", card, err)
	}
	if _, err := svc.DecideLeaderAction(ctx, card.Action.ID, "other", false); err == nil {
		t.Fatal("cross-user decision")
	}
	if got, _ := st.GetAgentTaskQueueItem(ctx, first); got.Status != store.TaskQueued {
		t.Fatal("premature execution")
	}
	result, err := svc.DecideLeaderAction(ctx, card.Action.ID, "owner", false)
	if err != nil || result.Status != "rejected" {
		t.Fatalf("reject %+v %v", result, err)
	}
	if _, err := svc.DecideLeaderAction(ctx, card.Action.ID, "owner", true); err == nil {
		t.Fatal("rejected card executed")
	}
	card, err = svc.ProcessLeaderProposal(ctx, leader, conv.ID, msg("清空 Worker 待做"), "owner", proposal)
	if err != nil || card.Action == nil {
		t.Fatalf("second card %+v %v", card, err)
	}
	result, err = svc.DecideLeaderAction(ctx, card.Action.ID, "owner", true)
	if err != nil || result.Status != "succeeded" {
		t.Fatalf("approve %+v %v", result, err)
	}
	if result.ConfirmedBy != "owner" || result.ConfirmedAt == nil {
		t.Fatalf("confirmation audit missing: %+v", result)
	}
	if got, _ := st.GetAgentTaskQueueItem(ctx, first); got.Status != store.TaskCancelled {
		t.Fatalf("queued %+v", got)
	}
	if got, _ := st.GetAgentTaskQueueItem(ctx, second); got.Status != store.TaskDone {
		t.Fatalf("done %+v", got)
	}
	if _, err := svc.DecideLeaderAction(ctx, card.Action.ID, "owner", true); err != nil {
		t.Fatalf("idempotent read %v", err)
	}
}

func TestLeaderActionRejectsUnboundMessageAndUnrequestedPausedClear(t *testing.T) {
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "leader-provenance.db"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	leader, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex"})
	worker, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Worker", Engine: "codex"})
	_ = st.SetLeaderAgentID(ctx, 0, leader)
	conv, _ := st.CreateAndActivateAgentConversation(ctx, leader, "Leader")
	svc := &Service{Store: st}
	proposal := `{"leader_action":{"action":"clear_queue","agent_id":` + strconv.FormatInt(worker, 10) + `,"include_paused":true}}`
	if _, err := svc.ProcessLeaderProposal(ctx, leader, conv.ID, 999, "owner", proposal); err == nil {
		t.Fatal("unbound message accepted")
	}
	id, _ := st.InsertMessage(ctx, &store.Message{ConversationID: conv.ID, Role: "user", Content: "清空待做任务"})
	if _, err := svc.ProcessLeaderProposal(ctx, leader, conv.ID, id, "owner", proposal); err == nil {
		t.Fatal("model widened scope without user consent")
	}
}
