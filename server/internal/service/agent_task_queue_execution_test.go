package service

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"atolla/server/internal/store"
)

func newLeaderQueueTerminalFixture(t *testing.T, actionID string) (*Service, *store.Store, int64, int64, int64) {
	t.Helper()
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "leader-queue-terminal.db"))
	if err != nil {
		t.Fatal(err)
	}
	leaderID, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	workerID, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Worker", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetLeaderAgentID(ctx, 0, leaderID); err != nil {
		t.Fatal(err)
	}
	leaderConv, err := st.CreateAndActivateAgentConversation(ctx, leaderID, "Leader")
	if err != nil {
		t.Fatal(err)
	}
	workerConv, err := st.CreateAndActivateAgentConversation(ctx, workerID, "Worker")
	if err != nil {
		t.Fatal(err)
	}
	action := store.LeaderActionRequest{
		ID: actionID, MessageID: time.Now().UnixNano(), ConversationID: leaderConv.ID, LeaderID: leaderID,
		Actor: "owner", Action: "dispatch_task", Payload: "{}", Summary: "派发", ExpiresAt: time.Now().Add(time.Minute),
	}
	taskID, err := st.CreateLeaderDispatch(ctx, action, workerID, workerConv.ID, "检查登录模块", "Worker")
	if err != nil {
		t.Fatal(err)
	}
	return &Service{Store: st}, st, leaderConv.ID, workerID, taskID
}

func assertLeaderCancellationReported(t *testing.T, st *store.Store, leaderConv, taskID int64) {
	t.Helper()
	var count int
	var content, meta string
	if err := st.SQLDB().QueryRow(`SELECT COUNT(*) FROM messages WHERE conversation_id=? AND role='assistant'`, leaderConv).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("terminal notifications=%d want=1", count)
	}
	if err := st.SQLDB().QueryRow(`SELECT content,meta_json FROM messages WHERE conversation_id=? AND role='assistant'`, leaderConv).Scan(&content, &meta); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, "已取消") || !strings.Contains(meta, `"sender_type":"platform"`) || !strings.Contains(meta, `"related_task_id":`+fmt.Sprint(taskID)) {
		t.Fatalf("cancel notification content=%q meta=%s", content, meta)
	}
}

func TestBeginTaskQueueExecutionRejectsDuplicateAndCompletedTask(t *testing.T) {
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "queue-service.db"))
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st}
	ctx := context.Background()
	id, err := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{
		AgentID: 12, Status: store.TaskRunning, Question: "只执行一次", Position: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	item, err := svc.beginTaskQueueExecution(ctx, 12, id)
	if err != nil || item == nil || item.Status != store.TaskExecuting {
		t.Fatalf("first dispatch item=%+v err=%v", item, err)
	}
	if _, err = svc.beginTaskQueueExecution(ctx, 12, id); !errors.Is(err, ErrTaskQueueDispatched) {
		t.Fatalf("duplicate dispatch err=%v", err)
	}
	if ok, err := st.CompleteAgentTaskRunning(ctx, id, store.TaskDone, ""); err != nil || !ok {
		t.Fatalf("complete ok=%v err=%v", ok, err)
	}
	if _, err = svc.beginTaskQueueExecution(ctx, 12, id); !errors.Is(err, ErrTaskQueueDispatched) {
		t.Fatalf("completed dispatch err=%v", err)
	}
}

func TestInterruptPreferCancelsRunningWithoutEnqueue(t *testing.T) {
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "queue-interrupt.db"))
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st}
	ctx := context.Background()
	agentID, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "tq", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	runningID, err := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{
		AgentID: agentID, Status: store.TaskRunning, Question: "旧任务", Position: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	item, err := svc.InterruptPreferAgentTask(ctx, agentID, "插话立刻执行", nil)
	if err != nil || item != nil {
		t.Fatalf("interrupt should not enqueue, item=%+v err=%v", item, err)
	}
	got, err := st.GetAgentTaskQueueItem(ctx, runningID)
	if err != nil || got == nil || got.Status != store.TaskCancelled {
		t.Fatalf("running should be cancelled, got=%+v err=%v", got, err)
	}
	active, err := st.CountAgentTaskActive(ctx, agentID)
	if err != nil || active != 0 {
		t.Fatalf("active=%d err=%v, want 0", active, err)
	}
}

func TestLeaderDispatchedQueuedCancellationReportsPlatformMessage(t *testing.T) {
	ctx := context.Background()
	svc, st, leaderConv, workerID, taskID := newLeaderQueueTerminalFixture(t, "cancel-queued")
	if err := svc.CancelAgentTaskQueueItem(ctx, workerID, taskID); err != nil {
		t.Fatal(err)
	}
	assertLeaderCancellationReported(t, st, leaderConv, taskID)
	if err := svc.CancelAgentTaskQueueItem(ctx, workerID, taskID); err == nil {
		t.Fatal("duplicate cancellation accepted")
	}
	assertLeaderCancellationReported(t, st, leaderConv, taskID)
}

func TestLeaderDispatchedRunningInterruptionReportsPlatformMessage(t *testing.T) {
	ctx := context.Background()
	svc, st, leaderConv, workerID, taskID := newLeaderQueueTerminalFixture(t, "cancel-running")
	if claimed, err := st.ClaimQueuedAgentTask(ctx, workerID); err != nil || claimed == nil || claimed.ID != taskID {
		t.Fatalf("claim=%+v err=%v", claimed, err)
	}
	if _, err := svc.InterruptPreferAgentTask(ctx, workerID, "插话立刻执行", nil); err != nil {
		t.Fatal(err)
	}
	assertLeaderCancellationReported(t, st, leaderConv, taskID)
}

func TestContinueTaskQueueDoesNotRedispatchExecutingTask(t *testing.T) {
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "queue-continue.db"))
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st}
	ctx := context.Background()
	id, err := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{
		AgentID: 19, Status: store.TaskRunning, Question: "执行中任务", Position: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := st.BeginAgentTaskExecution(ctx, id); err != nil || !ok {
		t.Fatalf("begin ok=%v err=%v", ok, err)
	}
	item, err := svc.ContinueAgentTaskQueue(ctx, 19)
	if err != nil || item != nil {
		t.Fatalf("continue executing item=%+v err=%v", item, err)
	}
	view, err := svc.ListTaskQueue(ctx, 19)
	if err != nil || len(view.Items) != 1 || view.Items[0].Status != store.TaskRunning {
		t.Fatalf("normalized view=%+v err=%v", view, err)
	}
}

func TestPrioritizeAgentTaskNextDoesNotInterruptRunning(t *testing.T) {
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "queue-next.db"))
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st}
	ctx := t.Context()
	a, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: 3, Status: store.TaskExecuting, Question: "正在做 A"})
	b, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: 3, Status: store.TaskQueued, Question: "待做 B", Position: 1})
	c, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: 3, Status: store.TaskQueued, Question: "待做 C", Position: 2})
	if err := svc.PrioritizeAgentTaskNext(ctx, 3, c); err != nil {
		t.Fatal(err)
	}
	if cur, err := st.GetRunningAgentTask(ctx, 3); err != nil || cur == nil || cur.ID != a || cur.Status != store.TaskExecuting {
		t.Fatalf("current execution interrupted: %+v %v", cur, err)
	}
	if err := svc.PrioritizeAgentTaskNext(ctx, 9, c); err == nil {
		t.Fatal("cross-agent task reprioritized")
	}
	if ok, err := st.CompleteAgentTaskRunning(ctx, a, store.TaskDone, ""); err != nil || !ok {
		t.Fatalf("complete A: %v %v", ok, err)
	}
	for _, id := range []int64{c, b} {
		var item *store.AgentTaskQueueItem
		if id == c {
			item, err = st.ClaimPausedAgentTask(ctx, 3)
		} else {
			item, err = st.ClaimQueuedAgentTask(ctx, 3)
		}
		if err != nil || item == nil || item.ID != id || item.ResumeHint {
			t.Fatalf("next want=%d item=%+v err=%v", id, item, err)
		}
		_, _ = st.CompleteAgentTaskRunning(ctx, id, store.TaskDone, "")
	}
}
