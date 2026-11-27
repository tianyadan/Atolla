package service

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"atolla/server/internal/leaderbridge"
	"atolla/server/internal/store"
	"github.com/pelletier/go-toml/v2"
)

func TestLeaderToolTurnAllowsToolFirstAndAuditsCalls(t *testing.T) {
	ctx := context.Background()
	s, leaderID, convID := leaderChatFixture(t)
	r := &store.LeaderChatRequest{ID: "tool-turn-1", LeaderID: leaderID, ConversationID: convID, Actor: "owner", Question: "创建一个数字人叫小芽，岗位前端", Attachments: "null"}
	if _, err := s.Store.BeginLeaderChatRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.Store.ClaimLeaderQuickRequest(ctx, r.ID); err != nil || !ok {
		t.Fatalf("claim=%v err=%v", ok, err)
	}
	turn := &leaderToolTurn{svc: s, req: r}
	cfg, closeBridge, err := turn.start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer closeBridge()
	if !cfg.LeaderTools || len(cfg.CodexOverrides) != 1 || !strings.Contains(cfg.ClaudeConfig, "atolla_leader") {
		t.Fatalf("invalid runtime: %+v", cfg)
	}
	// CLI 的 never 审批策略下，平台工具必须显式免交互审批；仅允许本桥实际公开的工具。
	var codexConfig struct {
		MCPServers map[string]struct {
			DefaultToolsApprovalMode string   `toml:"default_tools_approval_mode"`
			EnabledTools             []string `toml:"enabled_tools"`
		} `toml:"mcp_servers"`
	}
	if err := toml.Unmarshal([]byte(cfg.CodexOverrides[0]), &codexConfig); err != nil {
		t.Fatalf("invalid CLI config: %v", err)
	}
	bridgeConfig := codexConfig.MCPServers["atolla_leader"]
	if bridgeConfig.DefaultToolsApprovalMode != "approve" {
		t.Fatalf("leader tools still require CLI approval: %+v", bridgeConfig)
	}
	if len(bridgeConfig.EnabledTools) != len(leaderbridge.Tools) {
		t.Fatalf("leader tool allowlist mismatch: %v", bridgeConfig.EnabledTools)
	}
	for i, tool := range leaderbridge.Tools {
		if bridgeConfig.EnabledTools[i] != tool.Name {
			t.Fatalf("leader tool allowlist mismatch: %v", bridgeConfig.EnabledTools)
		}
	}
	if _, err := turn.call(ctx, "agent_info", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("tool-first read: %v", err)
	}
	state, _ := s.Store.LeaderChatRequestState(ctx, r.ID)
	if state != "tool_active" {
		t.Fatalf("tool-first state=%s", state)
	}
	if _, err := turn.call(ctx, "reply_user", json.RawMessage(`{"text":"我已创建小芽。"}`)); err == nil {
		t.Fatal("unverified quick claim")
	}
	if _, err := turn.call(ctx, "reply_user", json.RawMessage(`{"text":"我先看看现有数字人的分工。"}`)); err != nil {
		t.Fatal(err)
	}
	state, _ = s.Store.LeaderChatRequestState(ctx, r.ID)
	if state != "tool_replied" {
		t.Fatalf("state=%s", state)
	}
	if queued, err := s.Store.ClaimLeaderChatRequest(ctx); err != nil || queued != nil {
		t.Fatalf("old worker claimed tool turn: %+v %v", queued, err)
	}
	result, err := turn.call(ctx, "agent_manage", json.RawMessage(`{"action":"create_agent","name":"小芽","role":"前端","engine":"codex"}`))
	if err != nil || result.(*LeaderProposalResult).AgentID <= 0 {
		t.Fatalf("create=%+v err=%v", result, err)
	}
	if _, err := turn.call(ctx, "agent_manage", json.RawMessage(`{"action":"create_agent","name":"小芽2","role":"测试"}`)); err == nil {
		t.Fatal("second action should be denied")
	}
	var count int
	if err := s.Store.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM leader_tool_events WHERE request_id=?`, r.ID).Scan(&count); err != nil || count != 5 {
		t.Fatalf("audit count=%d err=%v", count, err)
	}
	if err := s.Store.FinishLeaderToolRequest(ctx, r.ID, "done"); err != nil {
		t.Fatal(err)
	}
}

func TestLeaderToolCapabilityRequiresToken(t *testing.T) {
	ctx := context.Background()
	s, leaderID, convID := leaderChatFixture(t)
	r := &store.LeaderChatRequest{ID: "tool-turn-2", LeaderID: leaderID, ConversationID: convID, Actor: "owner", Question: "查任务", Attachments: "null"}
	if _, err := s.Store.BeginLeaderChatRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	turn := &leaderToolTurn{svc: s, req: r}
	cfg, closeBridge, err := turn.start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer closeBridge()
	// MCP 门面可以初始化，直接越过能力令牌调用服务端必须失败。
	var config struct {
		MCP map[string]struct {
			Env map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(cfg.ClaudeConfig), &config); err != nil {
		t.Fatal(err)
	}
	addr := config.MCP["atolla_leader"].Env["ATOLLA_LEADER_ADDR"]
	req, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/call", bytes.NewBufferString(`{"name":"agent_info","arguments":{}}`))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthorized status=%d", resp.StatusCode)
	}
	if !leaderbridge.KnownTool("reply_user") || leaderbridge.KnownTool("shell") {
		t.Fatal("tool allowlist is wrong")
	}
}

func TestLeaderToolDoesNotTreatBusinessRejectionAsSuccess(t *testing.T) {
	for _, tc := range []struct {
		result *LeaderProposalResult
		want   bool
	}{
		{nil, true},
		{&LeaderProposalResult{Text: "未派发：队列不可用"}, true},
		{&LeaderProposalResult{Text: "未执行：创建失败"}, true},
		{&LeaderProposalResult{Text: "操作结果待人工核验，请勿重试"}, true},
		{&LeaderProposalResult{Text: "需要确认", Action: &store.LeaderActionRequest{Status: "pending"}}, false},
		{&LeaderProposalResult{Text: "已入队", TaskID: 12}, false},
	} {
		if got := leaderProposalRejected(tc.result); got != tc.want {
			t.Fatalf("result=%+v rejected=%v want=%v", tc.result, got, tc.want)
		}
	}
}

func TestLeaderReadIntentRequiresPlatformFact(t *testing.T) {
	for _, question := range []string{"查任务进度", "看看任务状态", "数字人状态怎么样", "预计多久"} {
		if !leaderNeedsRead(question) {
			t.Fatalf("should require platform read: %q", question)
		}
	}
	for _, question := range []string{"你好", "帮我修复这个按钮", "今天有什么想法"} {
		if leaderNeedsRead(question) {
			t.Fatalf("ordinary chat or mutation misclassified: %q", question)
		}
	}
}
