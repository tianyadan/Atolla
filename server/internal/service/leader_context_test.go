package service

import (
	"context"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"atolla/server/internal/store"
)

func TestLeaderReadContextUsesAllowlistedFields(t *testing.T) {
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "leader.db"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	leaderID, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	workspace := "/workspace/web"
	workerID, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{
		Name: "前端", Engine: "codex", RulesPrompt: "PRIVATE_PROMPT_SENTINEL",
		PreferredWorkDir: &workspace,
	})
	if err != nil {
		t.Fatal(err)
	}
	taskID, err := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{
		AgentID: workerID, Status: store.TaskQueued, Question: "优化布局", Position: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st}
	got, err := svc.buildLeaderReadContext(ctx, leaderID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"name":"前端"`, `"preferred_work_dir":"/workspace/web"`, `"status":"queued"`, `"title":"优化布局"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in context", want)
		}
	}
	if strings.Contains(got, `"name":"Leader"`) || strings.Contains(got, "PRIVATE_PROMPT_SENTINEL") {
		t.Fatal("leader self or private prompt leaked")
	}
	if !strings.Contains(got, `"id":`+strconv.FormatInt(taskID, 10)) {
		t.Fatal("task ID not included")
	}
}

func TestLeaderActionContextOmitsPlatformSnapshot(t *testing.T) {
	got, ok := leaderActionContext("把前端优化任务派给合适的数字人")
	if !ok || !strings.Contains(got, `"leader_action"`) || strings.Contains(got, "平台快照 JSON") {
		t.Fatalf("action context=%q ok=%v", got, ok)
	}
	for _, question := range []string{"谁正在处理前端任务？", "查看任务 #42 进度", "你好"} {
		if text, accepted := leaderActionContext(question); accepted || text != "" {
			t.Fatalf("non-action %q received proposal prompt", question)
		}
	}
}

func TestLeaderReadContextShowsActualNextTaskOrder(t *testing.T) {
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "leader-order.db"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	workerID, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "worker", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	for i, question := range []string{"A待续", "B待做", "C待做"} {
		status := store.TaskQueued
		if i == 0 {
			status = store.TaskPaused
		}
		id, insertErr := st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{
			AgentID: workerID, Status: status, Question: question, Position: i + 1,
		})
		if insertErr != nil {
			t.Fatal(insertErr)
		}
		if i > 0 {
			if ok, rankErr := st.PrioritizeAgentTask(ctx, workerID, id, i+1); !ok || rankErr != nil {
				t.Fatalf("priority ok=%v err=%v", ok, rankErr)
			}
		}
	}
	got, err := (&Service{Store: st}).buildLeaderReadContext(ctx, 999)
	if err != nil {
		t.Fatal(err)
	}
	// 连续插队应显示 C→B→A，而不是创建时间或状态分组顺序。
	pattern := regexp.MustCompile(`"title":"([ABC][^\"]+)"`)
	matches := pattern.FindAllStringSubmatch(got, -1)
	if len(matches) != 3 || matches[0][1] != "C待做" || matches[1][1] != "B待做" || matches[2][1] != "A待续" {
		t.Fatalf("wrong queue order: %v", matches)
	}
}
