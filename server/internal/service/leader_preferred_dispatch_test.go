package service

import (
	"context"
	"path/filepath"
	"testing"

	"atolla/server/internal/store"
)

func TestLeaderDispatchUsesConfiguredDirectoryAndRoleNotPermissionBoundary(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "leader-preferred.db"))
	if err != nil {
		t.Fatal(err)
	}
	leader, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	frontend, backend, legacy := "/work/atolla/web", "/work/atolla/server/internal/store", "/work/atolla"
	frontRole, backRole := "前端", "后端"
	frontID, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "前端A", Engine: "codex", JobRole: &frontRole, PreferredWorkDir: &frontend})
	backID, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "后端B", Engine: "codex", JobRole: &backRole, PreferredWorkDir: &backend})
	_, _ = st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "仅权限绑定", Engine: "codex", JobRole: &frontRole, WorkspacePath: &legacy})
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	conv, err := st.CreateAndActivateAgentConversation(ctx, leader, "Leader")
	if err != nil {
		t.Fatal(err)
	}
	msg := func(text string) int64 {
		id, err := st.InsertMessage(ctx, &store.Message{ConversationID: conv.ID, Role: "user", Content: text})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	svc := &Service{Store: st}
	front, err := svc.ProcessLeaderProposal(ctx, leader, conv.ID, msg("请处理 atolla 前端页面"), "owner", `{"leader_action":{"action":"dispatch_task","task":"处理 atolla 前端页面","project":"atolla","direction":"frontend"}}`)
	if err != nil || front == nil || front.AgentID != frontID {
		t.Fatalf("front=%+v err=%v", front, err)
	}
	back, err := svc.ProcessLeaderProposal(ctx, leader, conv.ID, msg("修复 server/internal/store 的竞态"), "owner", `{"leader_action":{"action":"dispatch_task","task":"修复 server/internal/store 的竞态","path":"server/internal/store"}}`)
	if err != nil || back == nil || back.AgentID != backID {
		t.Fatalf("back=%+v err=%v", back, err)
	}
	unknown, err := svc.ProcessLeaderProposal(ctx, leader, conv.ID, msg("修改 server/internal/other"), "owner", `{"leader_action":{"action":"dispatch_task","task":"修改 server/internal/other","path":"server/internal/other"}}`)
	if err != nil || unknown == nil || unknown.TaskID <= 0 || unknown.AgentID == 0 {
		t.Fatalf("unknown=%+v err=%v", unknown, err)
	}
}

func TestLeaderRoleOnlyDispatchRequiresUniqueConfiguredRole(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "role-only.db"))
	if err != nil {
		t.Fatal(err)
	}
	leader, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex"})
	qa, front := "测试", "前端"
	worker, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "QA", Engine: "codex", JobRole: &qa})
	_, _ = st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Web", Engine: "codex", JobRole: &front})
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	conv, _ := st.CreateAndActivateAgentConversation(ctx, leader, "Leader")
	msg, _ := st.InsertMessage(ctx, &store.Message{ConversationID: conv.ID, Role: "user", Content: "请测试登录流程"})
	got, err := (&Service{Store: st}).ProcessLeaderProposal(ctx, leader, conv.ID, msg, "owner", `{"leader_action":{"action":"dispatch_task","task":"测试登录流程"}}`)
	if err != nil || got == nil || got.AgentID != worker {
		t.Fatalf("role=%+v err=%v", got, err)
	}
	qa2, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "QA2", Engine: "codex", JobRole: &qa})
	msg2, _ := st.InsertMessage(ctx, &store.Message{ConversationID: conv.ID, Role: "user", Content: "请测试注册流程"})
	got, err = (&Service{Store: st}).ProcessLeaderProposal(ctx, leader, conv.ID, msg2, "owner", `{"leader_action":{"action":"dispatch_task","task":"测试注册流程"}}`)
	if err != nil || got == nil || got.TaskID <= 0 || got.AgentID != qa2 {
		t.Fatalf("ambiguous role=%+v err=%v", got, err)
	}
}

func TestLeaderRelativePathRequiresCompleteDirectoryMatch(t *testing.T) {
	if leaderRelativePathMatches("/work/atolla/server/internal", "server/internal/store") {
		t.Fatal("目录前缀不足，不能自动派发给该数字人")
	}
	if !leaderRelativePathMatches("/work/atolla/server/internal/store", "server/internal/store") {
		t.Fatal("完整目录片段应当匹配")
	}
}
