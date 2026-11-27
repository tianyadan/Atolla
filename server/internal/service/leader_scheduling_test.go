package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"atolla/server/internal/agent"
	"atolla/server/internal/store"
)

func TestLeaderAutoWorkerPrerequisites(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "mock-codex")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	a := store.LeaderAutoInitialization{Engine: "codex", BinPath: bin, WorkDir: dir}
	if got := checkLeaderAutoWorkerPrerequisites(context.Background(), a); got != "" {
		t.Fatalf("available: %s", got)
	}
	a.BinPath = filepath.Join(dir, "missing")
	if got := checkLeaderAutoWorkerPrerequisites(context.Background(), a); got != "执行引擎不可用" {
		t.Fatalf("missing binary: %s", got)
	}
	a.WorkDir = filepath.Join(dir, "missing-dir")
	if got := checkLeaderAutoWorkerPrerequisites(context.Background(), a); got != "工作目录不可用" {
		t.Fatalf("missing cwd: %s", got)
	}
	a.WorkDir = dir
	a.BinPath = filepath.Join(dir, "broken-cli")
	if err := os.WriteFile(a.BinPath, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if got := checkLeaderAutoWorkerPrerequisites(context.Background(), a); got != "执行引擎启动检查失败" {
		t.Fatalf("broken CLI: %s", got)
	}
}

func TestLeaderAutoInitializationRestartFailureAndRecovery(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(dir, "init.db"))
	if err != nil {
		t.Fatal(err)
	}
	leader, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if err = st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	conv, err := st.CreateAndActivateAgentConversation(ctx, leader, "Leader")
	if err != nil {
		t.Fatal(err)
	}
	message, err := st.InsertMessage(ctx, &store.Message{ConversationID: conv.ID, Role: "user", Content: "修复前端"})
	if err != nil {
		t.Fatal(err)
	}
	action := store.LeaderActionRequest{ID: "initializing-action", MessageID: message, ConversationID: conv.ID, LeaderID: leader, Actor: "owner", Action: "dispatch_task", Payload: "{}", ExpiresAt: time.Now().Add(time.Minute)}
	id, err := st.CreateLeaderAutoAgentPending(ctx, action, "Leader-前端", "前端", "codex", dir, store.LeaderPendingDispatch{Task: "修复前端", Role: "前端", Direction: "frontend"})
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st, Agent: agent.NewRunner("unused")}
	svc.ResetStuckManagedAgentsOnBoot(ctx)
	created, _ := st.GetManagedAgent(ctx, id)
	if created.Status != AgentStatusInitializing {
		t.Fatalf("restart bypassed initialization gate: %s", created.Status)
	}
	binDir := t.TempDir()
	t.Setenv("PATH", binDir)
	if err := svc.reconcileLeaderAutoInitializations(ctx); err != nil {
		t.Fatal(err)
	}
	created, _ = st.GetManagedAgent(ctx, id)
	if created.Status != "error" {
		t.Fatalf("missing CLI did not fail initialization: %s", created.Status)
	}
	if pending, err := st.ListLeaderPendingDispatch(ctx); err != nil || len(pending) != 1 {
		t.Fatalf("pending after failure: %+v %v", pending, err)
	}
	if tasks, err := st.ListAgentTaskQueue(ctx, id, 0); err != nil || len(tasks) != 0 {
		t.Fatalf("queued despite failure: %+v %v", tasks, err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "codex"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := svc.reconcileLeaderAutoInitializations(ctx); err != nil {
		t.Fatal(err)
	}
	created, _ = st.GetManagedAgent(ctx, id)
	if created.Status != "idle" {
		t.Fatalf("healthy CLI not recovered: %s", created.Status)
	}
	// 这里只验证重评入队；不启动真实引擎或派发 goroutine。
	svc.Agent = nil
	if err := svc.reconcileLeaderPendingDispatch(ctx); err != nil {
		t.Fatal(err)
	}
	if pending, err := st.ListLeaderPendingDispatch(ctx); err != nil || len(pending) != 0 {
		t.Fatalf("still pending after recovery: %+v %v", pending, err)
	}
	if tasks, err := st.ListAgentTaskQueue(ctx, id, 0); err != nil || len(tasks) != 1 || tasks[0].Status != store.TaskQueued {
		t.Fatalf("not queued after recovery: %+v %v", tasks, err)
	}
}

func TestLeaderAutoCreationCapacityThreshold(t *testing.T) {
	for _, tc := range []struct {
		busy                                  bool
		waiting, eligible, unavailable, total int
		want                                  bool
	}{
		{true, 2, 2, 0, 2, false}, {true, 3, 2, 0, 2, true}, {false, 3, 2, 0, 2, false},
		{false, 0, 1, 3, 4, false}, {false, 0, 0, 3, 4, true},
	} {
		if got := leaderShouldAutoCreate(tc.total, tc.unavailable, tc.eligible, tc.busy, tc.waiting); got != tc.want {
			t.Fatalf("threshold %+v got %v", tc, got)
		}
	}
}

func TestLeaderHealthBoundedWithoutHeartbeatProgress(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "health.db"))
	if err != nil {
		t.Fatal(err)
	}
	worker, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "worker", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now().UTC().Add(-time.Hour)
	id, err := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: worker, Status: store.TaskRunning, Question: "long", Position: 1, StartedAt: &started})
	if err != nil {
		t.Fatal(err)
	}
	if err = st.SetLeaderTaskEstimate(ctx, id, worker, 10); err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st}
	for i := 0; i < 4; i++ {
		if err = svc.reconcileLeaderTaskHealth(ctx, started.Add(time.Hour+time.Duration(i)*15*time.Minute)); err != nil {
			t.Fatal(err)
		}
		h, err := st.GetLeaderTaskHealth(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if i < 3 && (h.Rounds != i+1 || h.State != "stale") {
			t.Fatalf("round %d: %+v", i, h)
		}
		if i == 3 && (h.State != "attention" || h.Rounds != 3) {
			t.Fatalf("unbounded: %+v", h)
		}
	}
	item, _ := st.GetAgentTaskQueueItem(ctx, id)
	if item.Status != store.TaskRunning {
		t.Fatal("health checker interrupted running task")
	}
	if ok, err := st.CompleteAgentTaskRunning(ctx, id, store.TaskDone, ""); err != nil || !ok {
		t.Fatalf("complete after attention: %v %v", ok, err)
	}
	if err = svc.reconcileLeaderTaskHealth(ctx, started.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	h, err := st.GetLeaderTaskHealth(ctx, id)
	if err != nil || h.State != store.TaskDone {
		t.Fatalf("terminal state after attention: %+v %v", h, err)
	}
}

func TestLeaderHealthDetectsWorkerErrorWithoutStoppingTask(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "health-error.db"))
	if err != nil {
		t.Fatal(err)
	}
	worker, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "worker", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now().UTC().Add(-time.Hour)
	id, err := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: worker, Status: store.TaskRunning, Question: "long", Position: 1, StartedAt: &started})
	if err != nil {
		t.Fatal(err)
	}
	if err = st.SetLeaderTaskEstimate(ctx, id, worker, 10); err != nil {
		t.Fatal(err)
	}
	if err = st.SetManagedAgentStatus(ctx, worker, "error", "engine unavailable", 0, 0); err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st}
	if err = svc.reconcileLeaderTaskHealth(ctx, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	h, err := st.GetLeaderTaskHealth(ctx, id)
	if err != nil || h.State != "attention" || h.Reason == "" {
		t.Fatalf("health: %+v %v", h, err)
	}
	item, err := st.GetAgentTaskQueueItem(ctx, id)
	if err != nil || item.Status != store.TaskRunning {
		t.Fatalf("task was interrupted: %+v %v", item, err)
	}
}

func TestLeaderHealthDetectsIdleExecutorWithRunningTask(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "health-idle.db"))
	if err != nil {
		t.Fatal(err)
	}
	worker, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "worker", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now().UTC().Add(-time.Hour)
	id, err := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: worker, Status: store.TaskRunning, Question: "long", Position: 1, StartedAt: &started})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetLeaderTaskEstimate(ctx, id, worker, 10); err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st, Agent: agent.NewRunner("unused")}
	if err := svc.reconcileLeaderTaskHealth(ctx, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	h, err := st.GetLeaderTaskHealth(ctx, id)
	if err != nil || h.State != "attention" || h.Reason == "" {
		t.Fatalf("idle executor not detected: %+v %v", h, err)
	}
	if task, err := st.GetAgentTaskQueueItem(ctx, id); err != nil || task.Status != store.TaskRunning {
		t.Fatalf("unexpected interruption: %+v %v", task, err)
	}
}

func TestLeaderHealthProgressQueuesLowPriorityUpdate(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "health-progress.db"))
	if err != nil {
		t.Fatal(err)
	}
	worker, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "worker", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now().UTC().Add(-time.Hour)
	id, err := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: worker, Status: store.TaskRunning, Question: "长任务", Position: 1, StartedAt: &started})
	if err != nil {
		t.Fatal(err)
	}
	if err = st.SetLeaderTaskEstimate(ctx, id, worker, 15); err != nil {
		t.Fatal(err)
	}
	logID, err := st.BeginAgentAskLog(ctx, worker, 0, 0, "admin", "codex", id)
	if err != nil {
		t.Fatal(err)
	}
	if err = st.InsertAgentAskToolCall(ctx, logID, worker, "read_file", "ok", 1); err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st}
	if err = svc.reconcileLeaderTaskHealth(ctx, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	audit, err := st.ListLeaderNotificationAudits(ctx, 10)
	if err != nil || len(audit) != 1 || audit[0].Priority != 10 || audit[0].State != "pending" {
		t.Fatalf("progress candidate: %+v %v", audit, err)
	}
}

func TestLeaderQueuedRecoveryHonorsManualHold(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "queued-hold.db"))
	if err != nil {
		t.Fatal(err)
	}
	worker, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "worker", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	id, err := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: worker, Status: store.TaskQueued, Question: "待续任务", Position: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetLeaderTaskEstimate(ctx, id, worker, 15); err != nil {
		t.Fatal(err)
	}
	if err := st.SetAgentTaskQueueHold(ctx, worker, true); err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st, Agent: agent.NewRunner("unused")}
	if err := svc.reconcileLeaderQueuedDispatch(ctx); err != nil {
		t.Fatal(err)
	}
	item, err := st.GetAgentTaskQueueItem(ctx, id)
	if err != nil || item.Status != store.TaskQueued {
		t.Fatalf("manually held task was resumed: %+v %v", item, err)
	}
}

func TestLeaderNotificationDropsOutdatedHealthAfterCompletion(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "outdated-notify.db"))
	if err != nil {
		t.Fatal(err)
	}
	worker, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "worker", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now().UTC().Add(-time.Minute)
	id, err := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: worker, Status: store.TaskRunning, Question: "task", Position: 1, StartedAt: &started})
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st}
	key := fmt.Sprintf("health-progress:%d:1", id)
	if stale, err := svc.leaderNotificationSuperseded(ctx, key); err != nil || stale {
		t.Fatalf("running progress dropped: %v %v", stale, err)
	}
	if ok, err := st.CompleteAgentTaskRunning(ctx, id, store.TaskDone, ""); err != nil || !ok {
		t.Fatalf("finish: %v %v", ok, err)
	}
	for _, prefix := range []string{"health-progress", "health", "health-failed"} {
		key := fmt.Sprintf("%s:%d", prefix, id)
		if stale, err := svc.leaderNotificationSuperseded(ctx, key); err != nil || !stale {
			t.Fatalf("outdated %s not dropped: %v %v", key, stale, err)
		}
	}
}
