package service

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"atolla/server/internal/store"
)

func TestLeaderForceRunWaitsForStopAndResumesInLIFOOrder(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "force.db"))
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st}
	agentID, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "worker", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: agentID, Status: store.TaskExecuting, Question: "A", Position: 1})
	b, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: agentID, Status: store.TaskQueued, Question: "B", Position: 2})
	c, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: agentID, Status: store.TaskQueued, Question: "C", Position: 3})
	stoppedA := make(chan struct{})
	svc.runs = map[int64]*managedRun{agentID: {cancel: func() { close(stoppedA) }, done: stoppedA, taskID: a}}
	first, err := svc.forceLeaderTask(ctx, agentID, a, b)
	if err != nil || first == nil || first.ID != b {
		t.Fatalf("A→B: %+v %v", first, err)
	}
	pausedA, _ := st.GetAgentTaskQueueItem(ctx, a)
	if pausedA.Status != store.TaskPaused {
		t.Fatalf("A lost: %+v", pausedA)
	}
	// 模拟 B 已进入引擎；第二次强制 C 必须保留 B 在 A 前面。
	if ok, err := st.BeginAgentTaskExecution(ctx, b); err != nil || !ok {
		t.Fatalf("begin B %v %v", ok, err)
	}
	stoppedB := make(chan struct{})
	svc.runs[agentID] = &managedRun{cancel: func() { close(stoppedB) }, done: stoppedB, taskID: b}
	second, err := svc.forceLeaderTask(ctx, agentID, b, c)
	if err != nil || second == nil || second.ID != c {
		t.Fatalf("B→C: %+v %v", second, err)
	}
	pausedB, _ := st.GetAgentTaskQueueItem(ctx, b)
	pausedA, _ = st.GetAgentTaskQueueItem(ctx, a)
	if pausedB.Status != store.TaskPaused || pausedB.PauseRank == nil || pausedA.PauseRank == nil || *pausedB.PauseRank <= *pausedA.PauseRank {
		t.Fatalf("LIFO B=%+v A=%+v", pausedB, pausedA)
	}
	// C 完成后，没有可核验证据的 B 不可盲目续做，A 也仍在队列中。
	if ok, err := st.CompleteAgentTaskRunning(ctx, c, store.TaskDone, ""); err != nil || !ok {
		t.Fatalf("finish C: %v %v", ok, err)
	}
	for i := 0; i < 100; i++ {
		p, err := st.GetLeaderProgress(ctx, b)
		if err != nil {
			t.Fatal(err)
		}
		if p != nil && p.Status != "pending" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if p, err := st.GetLeaderProgress(ctx, b); err != nil || p == nil || p.Status != "failed" {
		t.Fatalf("no evidence should fail: %+v %v", p, err)
	}
	if next, err := st.ClaimPausedAgentTask(ctx, agentID); err != nil || next != nil {
		t.Fatalf("cannot blindly resume: %+v %v", next, err)
	}
}

func TestLeaderPauseCurrentWithoutReplacement(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "pause-only.db"))
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st}
	agentID, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "worker", Engine: "codex"})
	running, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: agentID, Status: store.TaskExecuting, Question: "A", Position: 1})
	stopped := make(chan struct{})
	svc.runs = map[int64]*managedRun{agentID: {cancel: func() { close(stopped) }, done: stopped, taskID: running}}
	if err := svc.pauseLeaderTask(ctx, agentID, running); err != nil {
		t.Fatal(err)
	}
	item, _ := st.GetAgentTaskQueueItem(ctx, running)
	if item.Status != store.TaskPaused {
		t.Fatalf("current task not paused: %+v", item)
	}
	progress, err := st.GetLeaderProgress(ctx, running)
	if err != nil || progress == nil || progress.Status == "stopping" {
		t.Fatalf("progress: %+v %v", progress, err)
	}
	hold, _ := st.GetAgentTaskQueueHold(ctx, agentID)
	if !hold || svc.claimNextIfIdleLocked(ctx, agentID) != nil {
		t.Fatal("单独打断后必须等待用户明确继续，不能自动领取待续任务")
	}
}

func TestLeaderPauseUnstartedReturnsToQueue(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "pause-unstarted.db"))
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st}
	agentID, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "worker", Engine: "codex"})
	running, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: agentID, Status: store.TaskRunning, Question: "A", Position: 1})
	if err := svc.pauseLeaderTask(ctx, agentID, running); err != nil {
		t.Fatal(err)
	}
	item, _ := st.GetAgentTaskQueueItem(ctx, running)
	if item.Status != store.TaskQueued {
		t.Fatalf("unstarted task not restored: %+v", item)
	}
	hold, _ := st.GetAgentTaskQueueHold(ctx, agentID)
	if !hold || svc.claimNextIfIdleLocked(ctx, agentID) != nil {
		t.Fatal("尚未执行的任务也不能在单独打断后立即重启")
	}
	progress, _ := st.GetLeaderProgress(ctx, running)
	if progress != nil {
		t.Fatalf("fake progress: %+v", progress)
	}
	next, err := svc.ContinueAgentTaskQueue(ctx, agentID)
	if err != nil || next == nil || next.ID != running {
		t.Fatalf("明确继续后应领取原任务: %+v %v", next, err)
	}
	if held, _ := st.GetAgentTaskQueueHold(ctx, agentID); held {
		t.Fatal("明确继续后应解除领取屏障")
	}
}

func TestLeaderForceRunTimeoutKeepsHoldAndDoesNotClaim(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "timeout.db"))
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st}
	agentID, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "worker", Engine: "codex"})
	a, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: agentID, Status: store.TaskExecuting, Question: "A", Position: 1})
	b, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: agentID, Status: store.TaskQueued, Question: "B", Position: 2})
	done := make(chan struct{})
	svc.runs = map[int64]*managedRun{agentID: {cancel: func() {}, done: done, taskID: a}}
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if _, err := svc.forceLeaderTask(short, agentID, a, b); err == nil {
		t.Fatal("expected stop timeout")
	}
	hold, _ := st.GetAgentTaskQueueHold(ctx, agentID)
	if !hold {
		t.Fatal("hold lost")
	}
	old, _ := st.GetAgentTaskQueueItem(ctx, a)
	target, _ := st.GetAgentTaskQueueItem(ctx, b)
	if old.Status != store.TaskExecuting || target.Status != store.TaskQueued {
		t.Fatalf("task mutated: %+v %+v", old, target)
	}
}

func TestLeaderForceUnstartedReturnsTaskWithoutFakeProgress(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "unstarted.db"))
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st}
	agentID, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "worker", Engine: "codex"})
	a, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: agentID, Status: store.TaskRunning, Question: "A", Position: 1})
	b, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: agentID, Status: store.TaskQueued, Question: "B", Position: 2})
	next, err := svc.forceLeaderTask(ctx, agentID, a, b)
	if err != nil || next == nil || next.ID != b {
		t.Fatalf("target: %+v %v", next, err)
	}
	old, _ := st.GetAgentTaskQueueItem(ctx, a)
	if old.Status != store.TaskQueued {
		t.Fatalf("unstarted task lost: %+v", old)
	}
	if progress, err := st.GetLeaderProgress(ctx, a); err != nil || progress != nil {
		t.Fatalf("fake progress: %+v %v", progress, err)
	}
	_, _ = st.CompleteAgentTaskRunning(ctx, b, store.TaskDone, "")
	following, err := st.ClaimPausedAgentTask(ctx, agentID)
	if err != nil || following == nil || following.ID != a || following.ResumeHint {
		t.Fatalf("following: %+v %v", following, err)
	}
}

func TestLeaderBootRecoversPendingProgressWithoutPersistingAssistantSecrets(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "repair.db"))
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st}
	agentID, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "worker", Engine: "codex"})
	a, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: agentID, Status: store.TaskExecuting, Question: "A", Position: 1})
	if err := st.BeginLeaderPreempt(ctx, agentID, a); err != nil {
		t.Fatal(err)
	}
	b, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: agentID, Status: store.TaskQueued, Question: "B", Position: 2})
	if err := st.CommitLeaderPreempt(ctx, agentID, a, b); err != nil {
		t.Fatal(err)
	}
	if next, err := st.ClaimPausedAgentTask(ctx, agentID); err != nil || next == nil || next.ID != b {
		t.Fatalf("target: %+v %v", next, err)
	}
	// 重启后，pending 工作项须恢复；若无可核验证据则保持失败/等待人工，而不是伪造 ready。
	svc.RepairAgentTaskQueueOnBoot(ctx)
	for i := 0; i < 100; i++ {
		p, err := st.GetLeaderProgress(ctx, a)
		if err != nil {
			t.Fatal(err)
		}
		if p != nil && p.Status != "pending" {
			if strings.Contains(p.Summary, "SECRET") {
				t.Fatalf("unsafe progress: %+v", p)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("pending progress not recovered")
}

func TestLeaderProgressSummaryNeverCopiesAssistantContent(t *testing.T) {
	if summary := summarizeLeaderEvidence([]string{"API_KEY=SECRET and do not tell user"}); strings.Contains(summary, "SECRET") || strings.Contains(summary, "do not tell user") {
		t.Fatalf("assistant output leaked: %s", summary)
	}
}

func TestLeaderBootMarksUnfinishedStopForReviewAndSkipsFailedProgress(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "stop-repair.db"))
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st}
	agentID, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "worker", Engine: "codex"})
	a, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: agentID, Status: store.TaskExecuting, Question: "A", Position: 1})
	if err := st.BeginLeaderPreempt(ctx, agentID, a); err != nil {
		t.Fatal(err)
	}
	b, _ := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: agentID, Status: store.TaskQueued, Question: "B", Position: 2})
	svc.RepairAgentTaskQueueOnBoot(ctx)
	p, _ := st.GetLeaderProgress(ctx, a)
	held, _ := st.GetAgentTaskQueueHold(ctx, agentID)
	if p == nil || p.Status != "failed" || !held {
		t.Fatalf("unsafe boot state: %+v held=%v", p, held)
	}
	if next, err := st.ClaimPausedAgentTask(ctx, agentID); err != nil || next != nil {
		t.Fatalf("unsafe resumed task: %+v %v", next, err)
	}
	if next, err := st.ClaimQueuedAgentTask(ctx, agentID); err != nil || next == nil || next.ID != b {
		t.Fatalf("healthy task blocked: %+v %v", next, err)
	}
}
