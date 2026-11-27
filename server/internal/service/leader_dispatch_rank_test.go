package service

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"atolla/server/internal/store"
)

func TestLeaderRankUsesCompletedWorkAndRecency(t *testing.T) {
	now := time.Now()
	candidates := []leaderDispatchCandidate{
		{Agent: store.ManagedAgent{ID: 2}, Completed: []store.LeaderWorkEvidence{{Question: "修复 atlas 前端", Result: "completed", FinishedAt: now.Add(-90 * 24 * time.Hour)}}},
		{Agent: store.ManagedAgent{ID: 3}, Completed: []store.LeaderWorkEvidence{{Question: "修复 atlas 前端", Result: "completed", FinishedAt: now.Add(-24 * time.Hour)}}},
	}
	if got := rankLeaderDispatch(candidates, "修复 atlas 前端", "atlas", "", "frontend", ""); got.ID != 3 {
		t.Fatalf("fresh completed work should win: %d", got.ID)
	}
}

func TestLeaderRankUsesConfirmedChangeEvenWhenTaskTextIsGeneric(t *testing.T) {
	now := time.Now()
	candidates := []leaderDispatchCandidate{
		{Agent: store.ManagedAgent{ID: 2}, Completed: []store.LeaderWorkEvidence{{TaskID: 11, Source: "queue", Question: "处理页面问题", Result: "completed", ChangedPaths: []string{"/work/atlas/web/src/App.tsx"}, FinishedAt: now}}},
		{Agent: store.ManagedAgent{ID: 3}},
	}
	winner, scores := explainLeaderDispatch(candidates, "修复 atlas 登录", "atlas", "", "", "")
	if winner.ID != 2 || len(scores) != 2 || scores[0].Score <= scores[1].Score {
		t.Fatalf("confirmed file evidence should decide: winner=%d scores=%+v", winner.ID, scores)
	}
	if !strings.Contains(strings.Join(scores[0].Reasons, " "), "已确认修改路径") {
		t.Fatalf("audit should explain confirmed path: %+v", scores[0])
	}
	if !strings.Contains(strings.Join(scores[1].Reasons, " "), "未选") {
		t.Fatalf("audit should explain why another candidate lost: %+v", scores[1])
	}
}

func TestLeaderRankUsesHistoryThenLoadAndStableID(t *testing.T) {
	front, back := "前端", "后端"
	agents := []leaderDispatchCandidate{
		{Agent: store.ManagedAgent{ID: 2, JobRole: back}, History: []string{"处理 atlas 前端页面", "修复 atlas web 组件"}},
		{Agent: store.ManagedAgent{ID: 3, JobRole: front}, Active: 1},
	}
	got := rankLeaderDispatch(agents, "atlas 前端界面", "atlas", "", "frontend", "")
	if got.ID != 2 {
		t.Fatalf("history should win: %d", got.ID)
	}
	agents[0].History = nil
	got = rankLeaderDispatch(agents, "前端界面", "", "", "frontend", "")
	if got.ID != 3 {
		t.Fatalf("configured role should win: %d", got.ID)
	}
	agents[0].Agent.JobRole = front
	agents[1].Active = 0
	agents[0].Active = 2
	got = rankLeaderDispatch(agents, "没有明确类型", "", "", "", "")
	if got.ID != 3 {
		t.Fatalf("less loaded should win: %d", got.ID)
	}
	agents[0].Active = 0
	got = rankLeaderDispatch(agents, "没有明确类型", "", "", "", "")
	if got.ID != 2 {
		t.Fatalf("stable ID tie break: %d", got.ID)
	}
	agents[0].Busy = true
	got = rankLeaderDispatch(agents, "没有明确类型", "", "", "", "")
	if got.ID != 3 {
		t.Fatalf("idle worker should win: %d", got.ID)
	}
}

func TestLeaderAutoDispatchWithoutEvidenceUsesQueueLoad(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "auto.db"))
	if err != nil {
		t.Fatal(err)
	}
	leader, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex"})
	busy, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "忙碌", Engine: "codex"})
	idle, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "空闲", Engine: "codex"})
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SQLDB().ExecContext(ctx, `INSERT INTO agent_task_queue (agent_id,conversation_id,status,question,position,created_at) VALUES (?,0,'queued','旧任务',1,CURRENT_TIMESTAMP)`, busy); err != nil {
		t.Fatal(err)
	}
	conv, err := st.CreateAndActivateAgentConversation(ctx, leader, "Leader")
	if err != nil {
		t.Fatal(err)
	}
	msg, err := st.InsertMessage(ctx, &store.Message{ConversationID: conv.ID, Role: "user", Content: "请处理一个新问题"})
	if err != nil {
		t.Fatal(err)
	}
	result, err := (&Service{Store: st}).ProcessLeaderProposal(ctx, leader, conv.ID, msg, "owner", `{"leader_action":{"action":"dispatch_task","task":"处理一个新问题"}}`)
	if err != nil || result == nil || result.AgentID != idle || result.TaskID <= 0 {
		t.Fatalf("fallback: %+v %v", result, err)
	}
}

func TestLeaderAutoDispatchLearnsFromPastUserRequests(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	leader, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex"})
	worker, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "长期负责", Engine: "codex"})
	other, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "空闲候选", Engine: "codex"})
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	previous, err := st.CreateAndActivateAgentConversation(ctx, worker, "旧项目")
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"修复 atlas 的登录页", "优化 atlas 的列表页"} {
		if _, err := st.InsertMessage(ctx, &store.Message{ConversationID: previous.ID, Role: "user", Content: text}); err != nil {
			t.Fatal(err)
		}
	}
	// 指令历史来自数字人的会话，而不是岗位或工作区权限。
	conv, err := st.CreateAndActivateAgentConversation(ctx, leader, "Leader")
	if err != nil {
		t.Fatal(err)
	}
	msg, err := st.InsertMessage(ctx, &store.Message{ConversationID: conv.ID, Role: "user", Content: "处理 atlas 的注册页"})
	if err != nil {
		t.Fatal(err)
	}
	result, err := (&Service{Store: st}).ProcessLeaderProposal(ctx, leader, conv.ID, msg, "owner", `{"leader_action":{"action":"dispatch_task","task":"处理 atlas 的注册页","project":"atlas"}}`)
	if err != nil || result == nil || result.AgentID != worker || result.AgentID == other || result.TaskID <= 0 {
		t.Fatalf("history dispatch: %+v %v", result, err)
	}
}
