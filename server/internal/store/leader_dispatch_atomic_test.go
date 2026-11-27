package store

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLeaderDispatchAtomicRollbackAndReplay(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "dispatch.db"))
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
	action := LeaderActionRequest{ID: "dispatch-one", MessageID: 91, ConversationID: 11, LeaderID: 2, Actor: "owner", Action: "dispatch_task", Payload: "{}", Summary: "派发", ExpiresAt: time.Now().Add(time.Minute)}
	action.LeaderID = leader
	// 队列插入失败时不能留下孤立的 executing 动作。
	if _, err := st.SQLDB().ExecContext(ctx, `CREATE TRIGGER reject_dispatch BEFORE INSERT ON agent_task_queue BEGIN SELECT RAISE(ABORT, 'queue unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateLeaderDispatch(ctx, action, worker, 15, "原始任务", "小X"); err == nil {
		t.Fatal("queue insert unexpectedly succeeded")
	}
	if got, err := st.GetLeaderActionByMessage(ctx, 91); err != nil || got != nil {
		t.Fatalf("orphan action: %+v %v", got, err)
	}
	if _, err := st.SQLDB().ExecContext(ctx, `DROP TRIGGER reject_dispatch`); err != nil {
		t.Fatal(err)
	}
	id, err := st.CreateLeaderDispatch(ctx, action, worker, 15, "原始任务", "小X")
	if err != nil || id <= 0 {
		t.Fatalf("dispatch id=%d err=%v", id, err)
	}
	got, err := st.GetLeaderActionByMessage(ctx, 91)
	if err != nil || got == nil || got.Status != "succeeded" {
		t.Fatalf("action %+v %v", got, err)
	}
	if _, err := st.CreateLeaderDispatch(ctx, action, worker, 15, "原始任务", "小X"); err == nil {
		t.Fatal("duplicate action accepted")
	}
	var count int
	if err := st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_task_queue WHERE agent_id=?`, worker).Scan(&count); err != nil || count != 1 {
		t.Fatalf("queue count=%d err=%v", count, err)
	}
	other := action
	other.ID, other.MessageID = "missing-target", 92
	if _, err := st.CreateLeaderDispatch(ctx, other, worker+999, 0, "不可派发", "不存在"); err == nil {
		t.Fatal("removed target accepted")
	}
	if got, err := st.GetLeaderActionByMessage(ctx, other.MessageID); err != nil || got != nil {
		t.Fatalf("orphan action after target change: %+v %v", got, err)
	}
	// 候选读取后发生状态变化时，最终事务必须拒绝，且不留孤立动作。
	if _, err := st.SQLDB().ExecContext(ctx, `UPDATE managed_agents SET status='initializing' WHERE id=?`, worker); err != nil {
		t.Fatal(err)
	}
	other.ID, other.MessageID = "initializing-target", 93
	if _, err := st.CreateLeaderDispatch(ctx, other, worker, 15, "不可派发", "小X"); err == nil {
		t.Fatal("initializing target accepted")
	}
	if got, err := st.GetLeaderActionByMessage(ctx, other.MessageID); err != nil || got != nil {
		t.Fatalf("orphan action after initialization: %+v %v", got, err)
	}
}

func TestLeaderDispatchRejectsChangedMatchConfig(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "match-race.db"))
	if err != nil {
		t.Fatal(err)
	}
	leader, _ := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "Leader", Engine: "codex"})
	dir, role := "/work/atolla/web", "前端"
	worker, _ := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "worker", Engine: "codex", PreferredWorkDir: &dir, JobRole: &role})
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SQLDB().ExecContext(ctx, `UPDATE managed_agents SET preferred_work_dir='/work/other' WHERE id=?`, worker); err != nil {
		t.Fatal(err)
	}
	a := LeaderActionRequest{ID: "config-race", MessageID: 54, ConversationID: 10, LeaderID: leader, Actor: "owner", Action: "dispatch_task", ExpiresAt: time.Now().Add(time.Minute)}
	if _, err := st.CreateLeaderDispatch(ctx, a, worker, 0, "task", "worker", LeaderDispatchMatch{JobRole: role, PreferredWorkDir: dir}); err == nil {
		t.Fatal("stale config accepted")
	}
	if got, err := st.GetLeaderActionByMessage(ctx, a.MessageID); err != nil || got != nil {
		t.Fatalf("orphan action=%+v err=%v", got, err)
	}
}

func TestLeaderTerminalReportIdempotentAndRecoverable(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "leader-report.db"))
	if err != nil {
		t.Fatal(err)
	}
	leader, _ := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "Leader", Engine: "codex"})
	worker, _ := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "小X", Engine: "codex"})
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	leaderConv, err := st.CreateAndActivateAgentConversation(ctx, leader, "Leader")
	if err != nil {
		t.Fatal(err)
	}
	workerConv, err := st.CreateAndActivateAgentConversation(ctx, worker, "任务")
	if err != nil {
		t.Fatal(err)
	}
	request := &LeaderChatRequest{ID: "report-request", LeaderID: leader, ConversationID: leaderConv.ID, Question: "做任务", Attachments: "null", Actor: "owner"}
	if created, err := st.BeginLeaderChatRequest(ctx, request); err != nil || !created {
		t.Fatalf("begin request=%v err=%v", created, err)
	}
	action := LeaderActionRequest{ID: "report-task", MessageID: request.MessageID, ConversationID: leaderConv.ID, LeaderID: leader,
		Actor: "owner", Action: "dispatch_task", Payload: "{}", Summary: "派发", ExpiresAt: time.Now().Add(time.Minute)}
	taskID, err := st.CreateLeaderDispatch(ctx, action, worker, workerConv.ID, "做任务", "小X")
	if err != nil {
		t.Fatal(err)
	}
	if reported, err := st.ReportLeaderTaskTerminal(ctx, taskID); err != nil || reported {
		t.Fatalf("non-terminal report=%v err=%v", reported, err)
	}
	if _, err := st.ClaimQueuedAgentTask(ctx, worker); err != nil {
		t.Fatal(err)
	}
	if started, err := st.BeginAgentTaskExecution(ctx, taskID); err != nil || !started {
		t.Fatalf("start=%v err=%v", started, err)
	}
	// 执行可能抢先于 Leader 的入队气泡，必须先提交入队回执才补执行中气泡。
	if err := st.ReportLeaderTaskExecuting(ctx, taskID); err != nil {
		t.Fatal(err)
	}
	var beforeQueue int
	if err := st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM leader_chat_stages WHERE request_id=? AND stage='executing'`, request.ID).Scan(&beforeQueue); err != nil || beforeQueue != 0 {
		t.Fatalf("early stage=%d err=%v", beforeQueue, err)
	}
	if ok, err := st.CompleteAgentTaskRunning(ctx, taskID, TaskDone, ""); err != nil || !ok {
		t.Fatalf("finish=%v err=%v", ok, err)
	}
	if reported, err := st.ReportLeaderTaskTerminal(ctx, taskID); err != nil || reported {
		t.Fatalf("terminal before queued=%v err=%v", reported, err)
	}
	if _, err := st.InsertLeaderStage(ctx, leaderConv.ID, request.ID, "queued", "已入队"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := st.FlushLeaderTaskStages(ctx, request.ID); err != nil {
			t.Fatal(err)
		}
	}
	var executingCount int
	if err := st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM leader_chat_stages WHERE request_id=? AND stage='executing'`, request.ID).Scan(&executingCount); err != nil || executingCount != 1 {
		t.Fatalf("executing stage=%d err=%v", executingCount, err)
	}
	ids, err := st.ListUnreportedLeaderTasks(ctx)
	if err != nil || len(ids) != 0 {
		t.Fatalf("pending=%v err=%v", ids, err)
	}
	if reported, err := st.ReportLeaderTaskTerminal(ctx, taskID); err != nil || reported {
		t.Fatalf("replayed report=%v err=%v", reported, err)
	}
	var count int
	var content, meta string
	if err := st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=? AND role='assistant'`, leaderConv.ID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if err := st.SQLDB().QueryRowContext(ctx, `SELECT content,meta_json FROM messages WHERE conversation_id=? AND role='assistant' ORDER BY id DESC LIMIT 1`, leaderConv.ID).Scan(&content, &meta); err != nil {
		t.Fatal(err)
	}
	if count != 3 || !strings.Contains(content, "小X") || !strings.Contains(content, "任务 #"+strconv.FormatInt(taskID, 10)) || !strings.Contains(content, "做任务") || !strings.Contains(content, "已完成") || !strings.Contains(content, "完成时间") || !strings.Contains(content, "暂无可核验结果") {
		t.Fatalf("report count=%d content=%q meta=%q", count, content, meta)
	}
	for _, field := range []string{
		`"sender_type":"platform"`,
		`"message_type":"worker_result"`,
		`"platform_event":"worker_task_terminal"`,
		`"related_task_id":` + strconv.FormatInt(taskID, 10),
		`"worker_id":` + strconv.FormatInt(worker, 10),
		`"worker_name":"小X"`,
		`"task_status":"done"`,
		`"task_title":"做任务"`,
		`"leader_task_conversation_id":` + strconv.FormatInt(workerConv.ID, 10),
		`"leader_request_id":"report-request"`,
		`"leader_stage":"done"`,
		`"completed_at":`,
	} {
		if !strings.Contains(meta, field) {
			t.Fatalf("terminal meta lacks %s: %s", field, meta)
		}
	}
	stages, err := st.ListLeaderVisibleStages(ctx, leaderConv.ID, request.ID)
	if err != nil {
		t.Fatal(err)
	}
	taskStage := "task_" + strconv.FormatInt(taskID, 10)
	if len(stages) != 3 || stages[2].Stage != taskStage || stages[2].Content != content {
		t.Fatalf("terminal stages=%+v want=%s", stages, taskStage)
	}
	if count != 3 {
		t.Fatalf("report count=%d content=%q meta=%q", count, content, meta)
	}
}

func TestLeaderDispatchAuditSnapshotAndCompletedEvidence(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	leader, _ := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "Leader", Engine: "codex"})
	worker, _ := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "小X", Engine: "codex"})
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	decision := []LeaderDispatchScore{{AgentID: worker, AgentName: "小X", Score: 42, Reasons: []string{"已完成历史任务"}}}
	a := LeaderActionRequest{ID: "audit-action", MessageID: 722, ConversationID: 1, LeaderID: leader, Actor: "owner", Action: "dispatch_task", ExpiresAt: time.Now().Add(time.Minute)}
	id, err := st.CreateLeaderDispatch(ctx, a, worker, 0, "修复界面", "小X", LeaderDispatchMatch{Candidates: decision})
	if err != nil {
		t.Fatal(err)
	}
	items, err := st.ListLeaderDispatchAudits(ctx, 10)
	if err != nil || len(items) != 1 || items[0].TaskID != id || items[0].Candidates[0].Score != 42 {
		t.Fatalf("audit=%+v err=%v", items, err)
	}
	if _, err := st.ClaimQueuedAgentTask(ctx, worker); err != nil {
		t.Fatal(err)
	}
	if done, err := st.CompleteAgentTaskRunning(ctx, id, TaskDone, ""); err != nil || !done {
		t.Fatalf("done=%v err=%v", done, err)
	}
	evidence, err := st.RecentCompletedLeaderWork(ctx, worker)
	if err != nil || len(evidence) != 1 || evidence[0].Question != "修复界面" {
		t.Fatalf("evidence=%+v err=%v", evidence, err)
	}
}

func TestLeaderTerminalReportIncludesTraceableWorkerSummary(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "summary.db"))
	if err != nil {
		t.Fatal(err)
	}
	leader, _ := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "Leader", Engine: "codex"})
	worker, _ := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "小X", Engine: "codex"})
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	lc, _ := st.CreateAndActivateAgentConversation(ctx, leader, "Leader")
	wc, _ := st.CreateAndActivateAgentConversation(ctx, worker, "Worker")
	a := LeaderActionRequest{ID: "summary-action", MessageID: 723, ConversationID: lc.ID, LeaderID: leader, Actor: "owner", Action: "dispatch_task", ExpiresAt: time.Now().Add(time.Minute)}
	id, err := st.CreateLeaderDispatch(ctx, a, worker, wc.ID, "帮我修复登录", "小X")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ClaimQueuedAgentTask(ctx, worker); err != nil {
		t.Fatal(err)
	}
	resultMessageID, err := st.InsertMessage(ctx, &Message{ConversationID: wc.ID, Role: "assistant", Status: "ok", Content: "已修复登录状态保持并补上测试。" + strings.Repeat("继续", 80)})
	if err != nil {
		t.Fatal(err)
	}
	if done, err := st.CompleteAgentTaskRunning(ctx, id, TaskDone, ""); err != nil || !done {
		t.Fatalf("done=%v err=%v", done, err)
	}
	if reported, err := st.ReportLeaderTaskTerminal(ctx, id); err != nil || !reported {
		t.Fatalf("report=%v err=%v", reported, err)
	}
	var summary, meta string
	if err := st.SQLDB().QueryRowContext(ctx, `SELECT content,meta_json FROM messages WHERE conversation_id=? AND role='assistant'`, lc.ID).Scan(&summary, &meta); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(summary, "小X") || !strings.Contains(summary, "帮我修复登录") || !strings.Contains(summary, "登录状态保持") || !strings.Contains(summary, "完成时间") || len([]rune(summary)) > 220 {
		t.Fatalf("summary=%q meta=%s", summary, meta)
	}
	for _, field := range []string{
		`"sender_type":"platform"`,
		`"message_type":"worker_result"`,
		`"result_reference":`,
		`"message_id":` + strconv.FormatInt(resultMessageID, 10),
	} {
		if !strings.Contains(meta, field) {
			t.Fatalf("summary meta lacks %s: %s", field, meta)
		}
	}
}

func TestLeaderTerminalReportDoesNotClaimPriorAssistantAsDelivery(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "summary-boundary.db"))
	if err != nil {
		t.Fatal(err)
	}
	leader, _ := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "Leader", Engine: "codex"})
	worker, _ := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "worker", Engine: "codex"})
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	lc, _ := st.CreateAndActivateAgentConversation(ctx, leader, "Leader")
	wc, _ := st.CreateAndActivateAgentConversation(ctx, worker, "Worker")
	_, _ = st.InsertMessage(ctx, &Message{ConversationID: wc.ID, Role: "assistant", Status: "ok", Content: "旧任务完成了登录"})
	a := LeaderActionRequest{ID: "boundary-action", MessageID: 724, ConversationID: lc.ID, LeaderID: leader, Actor: "owner", Action: "dispatch_task", ExpiresAt: time.Now().Add(time.Minute)}
	id, err := st.CreateLeaderDispatch(ctx, a, worker, wc.ID, "修复新页面", "worker")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ClaimQueuedAgentTask(ctx, worker); err != nil {
		t.Fatal(err)
	}
	userID, _ := st.InsertMessage(ctx, &Message{ConversationID: wc.ID, Role: "user", Status: "ok", Content: "修复新页面"})
	logID, err := st.BeginAgentAskLog(ctx, worker, wc.ID, userID, AgentAskSourceAdmin, "codex", id)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.FinishAgentAskLog(ctx, logID, 0, 0, 0, 1, AgentAskStatusCompleted, "", ""); err != nil {
		t.Fatal(err)
	}
	if done, err := st.CompleteAgentTaskRunning(ctx, id, TaskDone, ""); err != nil || !done {
		t.Fatalf("done %v: %v", done, err)
	}
	if reported, err := st.ReportLeaderTaskTerminal(ctx, id); err != nil || !reported {
		t.Fatalf("report %v: %v", reported, err)
	}
	var text string
	if err := st.SQLDB().QueryRowContext(ctx, `SELECT content FROM messages WHERE conversation_id=? AND role='assistant'`, lc.ID).Scan(&text); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "旧任务") {
		t.Fatalf("old result leaked into report: %q", text)
	}
}

func TestLeaderTerminalFailureReportWithoutReason(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "leader-failed-report.db"))
	if err != nil {
		t.Fatal(err)
	}
	leader, _ := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "Leader", Engine: "codex"})
	worker, _ := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "小X", Engine: "codex"})
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	leaderConv, err := st.CreateAndActivateAgentConversation(ctx, leader, "Leader")
	if err != nil {
		t.Fatal(err)
	}
	workerConv, err := st.CreateAndActivateAgentConversation(ctx, worker, "任务")
	if err != nil {
		t.Fatal(err)
	}
	action := LeaderActionRequest{ID: "failed-report", MessageID: 124, ConversationID: leaderConv.ID, LeaderID: leader,
		Actor: "owner", Action: "dispatch_task", Payload: "{}", Summary: "派发", ExpiresAt: time.Now().Add(time.Minute)}
	taskID, err := st.CreateLeaderDispatch(ctx, action, worker, workerConv.ID, "做任务", "小X")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ClaimQueuedAgentTask(ctx, worker); err != nil {
		t.Fatal(err)
	}
	if ok, err := st.CompleteAgentTaskRunning(ctx, taskID, TaskFailed, ""); err != nil || !ok {
		t.Fatalf("finish=%v err=%v", ok, err)
	}
	if reported, err := st.ReportLeaderTaskTerminal(ctx, taskID); err != nil || !reported {
		t.Fatalf("report=%v err=%v", reported, err)
	}
	var content, meta string
	if err := st.SQLDB().QueryRowContext(ctx, `SELECT content,meta_json FROM messages WHERE conversation_id=? AND role='assistant'`, leaderConv.ID).Scan(&content, &meta); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, "小X") || !strings.Contains(content, "做任务") || !strings.Contains(content, "执行失败") || !strings.Contains(content, "未记录具体原因") || !strings.Contains(content, "完成时间") || strings.Contains(content, "失败：。") {
		t.Fatalf("unhelpful failure receipt: %q meta=%s", content, meta)
	}
	for _, field := range []string{`"sender_type":"platform"`, `"message_type":"worker_error"`, `"task_status":"failed"`} {
		if !strings.Contains(meta, field) {
			t.Fatalf("failure meta lacks %s: %s", field, meta)
		}
	}
}

func TestLeaderPrioritizeAtomicRollbackAndReplay(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "prioritize.db"))
	if err != nil {
		t.Fatal(err)
	}
	leader, _ := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "Leader", Engine: "codex"})
	worker, _ := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "Worker", Engine: "codex"})
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	taskID, err := st.InsertAgentTaskQueue(ctx, AgentTaskQueueItem{AgentID: worker, Status: TaskQueued, Question: "待做", Position: 1})
	if err != nil {
		t.Fatal(err)
	}
	action := LeaderActionRequest{ID: "prioritize-one", MessageID: 92, ConversationID: 11, LeaderID: leader, Actor: "owner", Action: "prioritize_next", Payload: "{}", Summary: "下一项", ExpiresAt: time.Now().Add(time.Minute)}
	// 故意让回执写入失败，队列调整必须一起回滚。
	if _, err := st.SQLDB().ExecContext(ctx, `CREATE TRIGGER reject_priority_receipt BEFORE INSERT ON leader_actions BEGIN SELECT RAISE(ABORT, 'receipt unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateLeaderPrioritize(ctx, action, worker, taskID); err == nil {
		t.Fatal("unexpected success")
	}
	item, err := st.GetAgentTaskQueueItem(ctx, taskID)
	if err != nil || item.PauseRank != nil {
		t.Fatalf("queue changed: %+v %v", item, err)
	}
	if _, err := st.SQLDB().ExecContext(ctx, `DROP TRIGGER reject_priority_receipt`); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateLeaderPrioritize(ctx, action, worker, taskID); err != nil {
		t.Fatal(err)
	}
	item, err = st.GetAgentTaskQueueItem(ctx, taskID)
	if err != nil || item.PauseRank == nil {
		t.Fatalf("queue not prioritized: %+v %v", item, err)
	}
	got, err := st.GetLeaderActionByMessage(ctx, action.MessageID)
	if err != nil || got == nil || got.Status != "succeeded" {
		t.Fatalf("receipt: %+v %v", got, err)
	}
	if err := st.CreateLeaderPrioritize(ctx, action, worker, taskID); err == nil {
		t.Fatal("duplicate accepted")
	}
	item2, _ := st.GetAgentTaskQueueItem(ctx, taskID)
	if *item2.PauseRank != *item.PauseRank {
		t.Fatal("duplicate changed priority")
	}
}

func TestLeaderPendingProgressRecoveryIncludesMoreThanHundred(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "progress.db"))
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 105; i++ {
		if _, err := st.SQLDB().ExecContext(ctx, `INSERT INTO task_progress_snapshots(task_id,generation,status,cutoff_at,created_at) VALUES (?,1,'pending',?,?)`, i, time.Now().UTC(), time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	}
	ids, err := st.ListPendingLeaderProgress(ctx)
	if err != nil || len(ids) != 105 {
		t.Fatalf("recovered=%d err=%v", len(ids), err)
	}
}
