package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"atolla/server/internal/notify"
	"atolla/server/internal/store"
)

func TestLeaderSummarizesCompletedTaskWithoutInventingDelivery(t *testing.T) {
	ctx := context.Background()
	st := openNotifyPrefsTestStore(t)
	leaderID, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetLeaderAgentID(ctx, 0, leaderID); err != nil {
		t.Fatal(err)
	}
	called := 0
	s := &Service{Store: st, leaderTaskSummaryEngine: func(ctx context.Context, leader *store.ManagedAgent, system, prompt string) (string, error) {
		called++
		if leader.ID != leaderID || !strings.Contains(prompt, "测试通过") || !strings.Contains(prompt, "修复登录") || !strings.Contains(system, "不得执行工具") {
			t.Fatalf("leader=%+v system=%q prompt=%q", leader, system, prompt)
		}
		return strings.Repeat("已", 110) + "\n", nil
	}}
	if got := s.summarizeLeaderTaskDone(ctx, leaderID+1, "修复登录", "测试通过"); len([]rune(got)) != 100 || called != 1 {
		t.Fatalf("summary=%q, called=%d", got, called)
	}
	if got := s.summarizeLeaderTaskDone(ctx, leaderID, "Leader 自己回复", "ok"); got != "" || called != 1 {
		t.Fatalf("self-summary=%q, called=%d", got, called)
	}
	s.leaderTaskSummaryEngine = func(context.Context, *store.ManagedAgent, string, string) (string, error) {
		return "", errors.New("engine unavailable")
	}
	if got := s.summarizeLeaderTaskDone(ctx, leaderID+1, "修复登录", "测试通过"); strings.Contains(got, "测试通过") || !strings.Contains(got, "查看任务会话") {
		t.Fatalf("failure should not repeat unverified delivery: %q", got)
	}
}

func TestLeaderTaskDoneSummaryIsAsyncAndRespectsNotificationPrefs(t *testing.T) {
	ctx := context.Background()
	st := openNotifyPrefsTestStore(t)
	leaderID, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	workerID, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "worker", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetLeaderAgentID(ctx, 0, leaderID); err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}, 1), make(chan struct{})
	s := &Service{Store: st, Notify: notify.New("/usr/bin/true", true), leaderTaskSummaryEngine: func(context.Context, *store.ManagedAgent, string, string) (string, error) {
		started <- struct{}{}
		<-release
		return "已修复登录并通过测试", nil
	}}
	if !s.scheduleLeaderTaskDone(workerID, "done-off", "修复登录", "测试通过") {
		t.Fatal("configured Leader should own this notification")
	}
	select {
	case <-started:
		t.Fatal("disabled notification must not start model")
	default:
	}
	if err := st.SetBarkVerified(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveNotifyPrefs(ctx, store.NotifyPrefs{TaskDone: true}); err != nil {
		t.Fatal(err)
	}
	if !s.scheduleLeaderTaskDone(workerID, "done-on", "修复登录", "测试通过") {
		t.Fatal("expected async summary")
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("model summary did not start")
	}
	// 模型仍在运行时调度调用已返回，队列无需等待通知。
	close(release)
}
