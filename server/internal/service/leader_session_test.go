package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"atolla/server/config"
	"atolla/server/internal/agent"
	"atolla/server/internal/store"
)

func TestLeaderRestrictedConversationResumesWithoutOrdinarySession(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	argsPath := filepath.Join(dir, "args.log")
	bin := filepath.Join(dir, "fake-codex")
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$@\" >> %q\n", argsPath) +
		"printf '%s\\n' '{\"type\":\"thread.started\",\"thread_id\":\"restricted-thread\"}' '{\"type\":\"item.completed\",\"item\":{\"type\":\"agent_message\",\"text\":\"已收到\"}}' '{\"type\":\"turn.completed\",\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}'\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	id, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex", BinPath: bin})
	if err != nil {
		t.Fatal(err)
	}
	conv, err := st.CreateAndActivateAgentConversation(ctx, id, "Leader")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateConversationEngineMeta(ctx, conv.ID, "ordinary-thread", 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := st.SetLeaderAgentID(ctx, 0, id); err != nil {
		t.Fatal(err)
	}
	a, err := st.GetManagedAgent(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st, Cfg: config.Config{WorkspaceRoot: dir, TimeoutSec: 10}}
	for i := 0; i < 2; i++ {
		if _, _, err := svc.runManagedEngine(agent.WithRestrictedTools(ctx), a, "只读", "你好", "", nil, nil, conv.ID, id, conv.ID, false, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	if strings.Contains(got, "ordinary-thread") || !strings.Contains(got, "resume\nrestricted-thread") || strings.Count(got, "resume\nrestricted-thread") != 1 {
		t.Fatalf("restricted resume arguments incorrect: %q", got)
	}
	if !strings.Contains(got, "read-only") {
		t.Fatalf("lost read-only guard: %q", got)
	}
	if sid, err := st.GetLeaderEngineSession(ctx, id, conv.ID); err != nil || sid != "restricted-thread" {
		t.Fatalf("stored session=%q err=%v", sid, err)
	}
	// 轻量调用不能沿用或覆盖 Leader 的聊天 thread。
	if _, _, err := svc.runManagedEngine(agent.WithRestrictedTools(ctx), a, "只读", "状态摘要", "", nil, nil, conv.ID, id, conv.ID, true, nil, nil); err != nil {
		t.Fatal(err)
	}
	if sid, _ := st.GetLeaderEngineSession(ctx, id, conv.ID); sid != "restricted-thread" {
		t.Fatalf("noHook changed session: %q", sid)
	}
	data, err = os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(data), "resume\nrestricted-thread") != 1 {
		t.Fatalf("noHook inherited chat thread: %q", data)
	}
}

func TestLeaderToolTurnDoesNotResumeLegacyProtocolThread(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	argsPath := filepath.Join(dir, "args.log")
	bin := filepath.Join(dir, "fake-codex")
	script := fmt.Sprintf("#!/bin/sh\nprintf '<RUN>\\n' >> %q\nprintf '%%s\\n' \"$@\" >> %q\n", argsPath, argsPath) +
		"printf '%s\\n' '{\"type\":\"thread.started\",\"thread_id\":\"tool-thread\"}' '{\"type\":\"item.completed\",\"item\":{\"type\":\"agent_message\",\"text\":\"已收到\"}}' '{\"type\":\"turn.completed\",\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}'\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	id, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex", BinPath: bin})
	if err != nil {
		t.Fatal(err)
	}
	conv, err := st.CreateAndActivateAgentConversation(ctx, id, "Leader")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetLeaderAgentID(ctx, 0, id); err != nil {
		t.Fatal(err)
	}
	if err := st.RememberLeaderEngineSession(ctx, id, conv.ID, "legacy-thread"); err != nil {
		t.Fatal(err)
	}
	for _, m := range []store.Message{
		{ConversationID: conv.ID, Role: "user", Content: "上次问的是任务进度", Status: "done"},
		{ConversationID: conv.ID, Role: "assistant", Content: "正在核对", Status: "done"},
	} {
		if _, err := st.InsertMessage(ctx, &m); err != nil {
			t.Fatal(err)
		}
	}
	a, err := st.GetManagedAgent(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st, Cfg: config.Config{WorkspaceRoot: dir, TimeoutSec: 10}}
	toolCtx := agent.WithMCPRuntime(agent.WithRestrictedTools(ctx), agent.MCPRuntimeConfig{LeaderTools: true})
	for i := 0; i < 2; i++ {
		if _, _, err := svc.runManagedEngine(toolCtx, a, "只使用平台工具", "现在查看任务", "", nil, nil, conv.ID, id, conv.ID, false, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	runs := strings.Split(strings.TrimSpace(string(data)), "<RUN>\n")
	if len(runs) != 3 || strings.Contains(runs[1], "resume\nlegacy-thread") || !strings.Contains(runs[1], "上次问的是任务进度") || !strings.Contains(runs[2], "resume\ntool-thread") {
		t.Fatalf("tool session reused legacy context or lost continuity: %q", data)
	}
	if sid, err := st.GetLeaderEngineSession(ctx, id, conv.ID); err != nil || sid != "legacy-thread" {
		t.Fatalf("legacy session changed: %q %v", sid, err)
	}
}

func TestLeaderToolTurnWithoutReplyDoesNotPoisonNextSession(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	bin := filepath.Join(dir, "fake-codex")
	// CLI 成功退出并记录 thread，但没有调用 reply_user：下一条消息不得续接这个失败回合。
	script := "#!/bin/sh\nprintf '%s\\n' '{\"type\":\"thread.started\",\"thread_id\":\"failed-tool-thread\"}' '{\"type\":\"item.completed\",\"item\":{\"type\":\"agent_message\",\"text\":\"旧版 JSON 提案\"}}' '{\"type\":\"turn.completed\"}'\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	id, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex", BinPath: bin})
	if err != nil {
		t.Fatal(err)
	}
	conv, err := st.CreateAndActivateAgentConversation(ctx, id, "Leader")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetLeaderAgentID(ctx, 0, id); err != nil {
		t.Fatal(err)
	}
	r := &store.LeaderChatRequest{ID: "no-reply", LeaderID: id, ConversationID: conv.ID, Question: "查看任务", Actor: "owner", Attachments: "null"}
	if _, err := st.BeginLeaderChatRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	if ok, err := st.ClaimLeaderQuickRequest(ctx, r.ID); err != nil || !ok {
		t.Fatalf("claim=%v err=%v", ok, err)
	}
	a, err := st.GetManagedAgent(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st, Cfg: config.Config{WorkspaceRoot: dir, TimeoutSec: 10}, runs: make(map[int64]*managedRun)}
	svc.runLeaderToolTurn(r, a)
	if sid, err := st.GetLeaderToolSession(ctx, id, conv.ID); err != nil || sid != "" {
		t.Fatalf("failed turn must not persist tool thread: %q %v", sid, err)
	}
}

func TestLeaderToolTurnWithoutPlatformReply(t *testing.T) {
	longReply := strings.Repeat("这是对刚才问题的完整回答。", 12)
	for _, tc := range []struct {
		name, question, output string
		cliFail                bool
		wantState, wantText    string
	}{
		{name: "pure conversation", question: "你是谁", output: "我是 Leader，可以帮你管理任务。", wantState: "done", wantText: "我是 Leader，可以帮你管理任务。"},
		{name: "long contextual conversation", question: "所以你的答案是什么？", output: longReply, wantState: "done", wantText: longReply},
		{name: "action without tool", question: "修复登录页面", output: "我马上安排修复。", wantState: "failed", wantText: "模型直接回答，未调用平台工具"},
		{name: "explicit assignment without tool", question: "请让 Java Agent 检查登录模块。", output: "我会安排 Java Agent 检查登录模块。", wantState: "failed", wantText: "模型直接回答，未调用平台工具"},
		{name: "hypothetical assignment without tool", question: "如果将来想让 Java Agent 检查登录模块，你会怎么安排？现在不要执行。", output: "我会先核对任务要求。", wantState: "done", wantText: "我会先核对任务要求。"},
		{name: "read without tool", question: "查看任务状态", output: "任务已完成。", wantState: "failed", wantText: "模型直接回答，未调用平台工具"},
		{name: "cli error", question: "你是谁", cliFail: true, wantState: "failed", wantText: "CLI 退出异常"},
		{name: "unsafe claim", question: "你是谁", output: "任务已派发。", wantState: "failed", wantText: "模型直接回答，未调用平台工具"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			bin := filepath.Join(dir, "fake-codex")
			script := "#!/bin/sh\n"
			if tc.cliFail {
				script += "echo 'CLI 退出异常' >&2\nexit 1\n"
			} else {
				message, _ := json.Marshal(map[string]any{"type": "item.completed", "item": map[string]string{"type": "agent_message", "text": tc.output}})
				script += "printf '%s\\n' '{\"type\":\"thread.started\",\"thread_id\":\"no-tool-thread\"}' '" + string(message) + "' '{\"type\":\"turn.completed\"}'\n"
			}
			if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(dir, "test.db"))
			if err != nil {
				t.Fatal(err)
			}
			id, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex", BinPath: bin})
			if err != nil {
				t.Fatal(err)
			}
			conv, err := st.CreateAndActivateAgentConversation(ctx, id, "Leader")
			if err != nil {
				t.Fatal(err)
			}
			if err := st.SetLeaderAgentID(ctx, 0, id); err != nil {
				t.Fatal(err)
			}
			r := &store.LeaderChatRequest{ID: "no-tool", LeaderID: id, ConversationID: conv.ID, Question: tc.question, Actor: "owner", Attachments: "null"}
			if _, err := st.BeginLeaderChatRequest(ctx, r); err != nil {
				t.Fatal(err)
			}
			if ok, err := st.ClaimLeaderQuickRequest(ctx, r.ID); err != nil || !ok {
				t.Fatalf("claim=%v err=%v", ok, err)
			}
			a, err := st.GetManagedAgent(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			svc := &Service{Store: st, Cfg: config.Config{WorkspaceRoot: dir, TimeoutSec: 10}, runs: make(map[int64]*managedRun)}
			svc.runLeaderToolTurn(r, a)
			state, err := st.LeaderChatRequestState(ctx, r.ID)
			if err != nil || state != tc.wantState {
				t.Fatalf("state=%q err=%v, want %q", state, err, tc.wantState)
			}
			var text string
			if state == "done" {
				text, err = st.LeaderQuickText(ctx, r.ID)
			} else {
				err = st.SQLDB().QueryRowContext(ctx, `SELECT m.content FROM messages m JOIN leader_chat_stages ls ON ls.message_id=m.id WHERE ls.request_id=? AND ls.stage='failed'`, r.ID).Scan(&text)
			}
			if err != nil || !strings.Contains(text, tc.wantText) {
				t.Fatalf("text=%q err=%v, want %q", text, err, tc.wantText)
			}
			if state == "failed" {
				if sid, err := st.GetLeaderToolSession(ctx, id, conv.ID); err != nil || sid != "" {
					t.Fatalf("failed turn kept session=%q err=%v", sid, err)
				}
			} else if sid, err := st.GetLeaderToolSession(ctx, id, conv.ID); err != nil || sid != "no-tool-thread" {
				t.Fatalf("pure conversation lost resumable session=%q err=%v", sid, err)
			}
		})
	}
}
