package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"atolla/server/config"
	"atolla/server/internal/leaderbridge"
	"atolla/server/internal/store"
	"github.com/pelletier/go-toml/v2"
)

// 子测试进程充当 Codex CLI，但 MCP 调用仍穿过真实 stdio 门面、本机桥和 SQLite 服务。
func TestLeaderE2EMockCLIProcess(t *testing.T) {
	if os.Getenv("ATOLLA_E2E_CLI") == "" {
		return
	}
	args := os.Args
	var override string
	for i := range args {
		if args[i] == "-c" && i+1 < len(args) && strings.Contains(args[i+1], "mcp_servers.atolla_leader") {
			override = args[i+1]
		}
	}
	var cfg struct {
		MCP map[string]struct {
			Env map[string]string `toml:"env"`
		} `toml:"mcp_servers"`
	}
	if override == "" || toml.Unmarshal([]byte(override), &cfg) != nil || cfg.MCP["atolla_leader"].Env["ATOLLA_LEADER_ADDR"] == "" {
		fmt.Fprintln(os.Stderr, "mock CLI did not receive Leader MCP configuration")
		os.Exit(2)
	}
	bridge := cfg.MCP["atolla_leader"].Env
	call := func(name string, args any) (string, bool) {
		payload, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
		var output bytes.Buffer
		if err := leaderbridge.RunStdio(bytes.NewReader(append(payload, '\n')), &output, bridge["ATOLLA_LEADER_ADDR"], bridge["ATOLLA_LEADER_TOKEN"]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		var response struct {
			Result struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		if json.Unmarshal(output.Bytes(), &response) != nil || len(response.Result.Content) != 1 {
			fmt.Fprintf(os.Stderr, "invalid MCP response: %s\n", output.String())
			os.Exit(2)
		}
		return response.Result.Content[0].Text, response.Result.IsError
	}
	// Codex 的 JSONL 输出只承担模型消息；工具事实由真实工具结果生成，不能写死任务 ID。
	fmt.Println(`{"type":"thread.started","thread_id":"leader-e2e-thread"}`)
	scenario := os.Getenv("ATOLLA_E2E_CLI")
	final := "我是 Leader，可以帮你管理任务。"
	if scenario != "conversation" {
		// 单轮工具优先路径：模型不必先生成占位气泡。
		if scenario != "dispatch_tool_first" {
			if text, bad := call("reply_user", map[string]any{"text": "我先核对这件事。"}); bad || !strings.Contains(text, "replied") {
				fmt.Fprintf(os.Stderr, "reply_user: %s\n", text)
				os.Exit(2)
			}
		}
		switch scenario {
		case "query":
			text, bad := call("task_status", map[string]any{})
			if bad {
				fmt.Fprintln(os.Stderr, text)
				os.Exit(2)
			}
			var facts []struct {
				TaskID int64  `json:"task_id"`
				Status string `json:"status"`
			}
			if json.Unmarshal([]byte(text), &facts) != nil || len(facts) == 0 || facts[0].TaskID != e2eEnvID("ATOLLA_E2E_TARGET") {
				fmt.Fprintln(os.Stderr, text)
				os.Exit(2)
			}
			final = fmt.Sprintf("最近任务 #%d 当前状态：%s。", facts[0].TaskID, facts[0].Status)
		case "dispatch", "dispatch_tool_first", "dispatch_error", "dispatch_error_after_read":
			task := "检查登录模块"
			if scenario == "dispatch_error" || scenario == "dispatch_error_after_read" {
				task = "检查不存在的模块"
			}
			if scenario == "dispatch_error_after_read" {
				if text, bad := call("agent_info", map[string]any{}); bad {
					fmt.Fprintln(os.Stderr, text)
					os.Exit(2)
				}
			}
			text, bad := call("dispatch_task", map[string]any{"task": task, "agent_id": e2eEnvID("ATOLLA_E2E_WORKER")})
			if bad {
				if scenario != "dispatch_error" && scenario != "dispatch_error_after_read" {
					fmt.Fprintln(os.Stderr, text)
					os.Exit(2)
				}
				final = "派发未成功。"
			} else {
				var result struct {
					TaskID int64 `json:"task_id"`
				}
				if json.Unmarshal([]byte(text), &result) != nil || result.TaskID <= 0 {
					fmt.Fprintln(os.Stderr, text)
					os.Exit(2)
				}
				final = fmt.Sprintf("已安排，任务编号 #%d。", result.TaskID)
				// 模型重复调用动作不能造成第二次入队。
				if again, rejected := call("dispatch_task", map[string]any{"task": task, "agent_id": e2eEnvID("ATOLLA_E2E_WORKER")}); !rejected || !strings.Contains(again, "本轮已执行过一个动作") {
					fmt.Fprintf(os.Stderr, "duplicate mutation accepted: %s\n", again)
					os.Exit(2)
				}
			}
		case "force":
			text, bad := call("queue_action", map[string]any{"action": "force_run", "agent_id": e2eEnvID("ATOLLA_E2E_WORKER"), "task_id": e2eEnvID("ATOLLA_E2E_TARGET")})
			if bad || !strings.Contains(text, `"pending"`) {
				fmt.Fprintln(os.Stderr, text)
				os.Exit(2)
			}
			final = "已发起确认，批准前不会打断当前任务。"
		default:
			fmt.Fprintln(os.Stderr, "unknown scenario", scenario)
			os.Exit(2)
		}
	}
	message, _ := json.Marshal(map[string]any{"type": "item.completed", "item": map[string]string{"type": "agent_message", "text": final}})
	fmt.Println(string(message))
	fmt.Println(`{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":1}}`)
}

func e2eEnvID(name string) int64 {
	id, _ := strconv.ParseInt(os.Getenv(name), 10, 64)
	return id
}

func TestLeaderE2EFourConversations(t *testing.T) {
	for _, scenario := range []string{"conversation", "query", "dispatch", "dispatch_tool_first", "dispatch_error", "dispatch_error_after_read", "force_reject", "force_approve"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(dir, "leader.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.SQLDB().Close() })
			bin := filepath.Join(dir, "mock-codex")
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			kind := scenario
			if strings.HasPrefix(scenario, "force_") {
				kind = "force"
			}
			role := "Java 后端"
			// 测试 CLI 不连接模型、不启动业务 Agent；参数仍由真实 runManagedEngine 构造。
			leader, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex", BinPath: bin})
			if err != nil {
				t.Fatal(err)
			}
			worker, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Java Agent", Engine: "codex", JobRole: &role})
			if err != nil {
				t.Fatal(err)
			}
			conv, err := st.CreateAndActivateAgentConversation(ctx, leader, "Leader")
			if err != nil {
				t.Fatal(err)
			}
			if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
				t.Fatal(err)
			}
			var running, target int64
			if kind == "query" {
				target, err = st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: worker, Status: store.TaskQueued, Question: "近期任务", Position: 1})
				if err != nil {
					t.Fatal(err)
				}
			}
			if kind == "force" {
				running, err = st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: worker, Status: store.TaskExecuting, Question: "当前任务", Position: 1})
				if err != nil {
					t.Fatal(err)
				}
				target, err = st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: worker, Status: store.TaskQueued, Question: "插队任务", Position: 2})
				if err != nil {
					t.Fatal(err)
				}
			}
			requestedWorker := worker
			if scenario == "dispatch_error" || scenario == "dispatch_error_after_read" {
				requestedWorker = leader // 平台不能把业务任务派发给 Leader 本人。
			}
			argsPath := filepath.Join(dir, "cli-args.log")
			script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$@\" >> %s\nATOLLA_E2E_CLI=%s ATOLLA_E2E_WORKER=%d ATOLLA_E2E_TARGET=%d exec %s -test.run=^TestLeaderE2EMockCLIProcess$ -- \"$@\"\n", strconv.Quote(argsPath), kind, requestedWorker, target, strconv.Quote(exe))
			if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			question := map[string]string{"conversation": "你好，介绍一下你自己。", "query": "帮我查一下最近的任务。", "dispatch": "帮我安排一个 Java Agent 检查登录模块", "dispatch_tool_first": "帮我安排一个 Java Agent 检查登录模块", "dispatch_error": "帮我安排一个 Java Agent 检查登录模块", "dispatch_error_after_read": "帮我安排一个 Java Agent 检查登录模块"}[scenario]
			if kind == "force" {
				question = fmt.Sprintf("让 Java Agent 等待中的任务 #%d 强制立即执行，打断当前任务", target)
			}
			r := &store.LeaderChatRequest{ID: "leader-e2e-" + scenario, LeaderID: leader, ConversationID: conv.ID, Actor: "owner", Question: question, Attachments: "null"}
			if _, err := st.BeginLeaderChatRequest(ctx, r); err != nil {
				t.Fatal(err)
			}
			if claimed, err := st.ClaimLeaderQuickRequest(ctx, r.ID); err != nil || !claimed {
				t.Fatalf("claim %v %v", claimed, err)
			}
			svc := &Service{Store: st, Cfg: config.Config{WorkspaceRoot: dir, TimeoutSec: 12}, runs: make(map[int64]*managedRun)}
			if kind == "force" {
				stopped := make(chan struct{})
				svc.runs[worker] = &managedRun{cancel: func() { close(stopped) }, done: stopped, taskID: running}
			}
			a, err := st.GetManagedAgent(ctx, leader)
			if err != nil {
				t.Fatal(err)
			}
			svc.runLeaderToolTurn(r, a)
			state, err := st.LeaderChatRequestState(ctx, r.ID)
			if err != nil {
				t.Fatal(err)
			}
			var events []struct{ Name, Code, Result string }
			rows, err := st.SQLDB().QueryContext(ctx, `SELECT tool_name,result_code,result FROM leader_tool_events WHERE request_id=? ORDER BY rowid`, r.ID)
			if err != nil {
				t.Fatal(err)
			}
			for rows.Next() {
				var e struct{ Name, Code, Result string }
				if err := rows.Scan(&e.Name, &e.Code, &e.Result); err != nil {
					t.Fatal(err)
				}
				events = append(events, e)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			rows.Close()
			var names []string
			for _, e := range events {
				names = append(names, e.Name)
			}
			var stages []string
			stageRows, err := st.SQLDB().QueryContext(ctx, `SELECT stage FROM leader_chat_stages WHERE request_id=? ORDER BY message_id`, r.ID)
			if err != nil {
				t.Fatal(err)
			}
			for stageRows.Next() {
				var stage string
				if err := stageRows.Scan(&stage); err != nil {
					t.Fatal(err)
				}
				stages = append(stages, stage)
			}
			stageRows.Close()
			t.Logf("工具顺序=%v 阶段=%v 请求=%s", names, stages, state)
			switch scenario {
			case "dispatch_tool_first":
				if state != "done" || strings.Join(names, ",") != "dispatch_task,dispatch_task" || events[1].Code != "rejected" {
					t.Fatalf("tool-first dispatch state=%s events=%v", state, events)
				}
				var count, taskID, auditCount int64
				_ = st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_task_queue WHERE agent_id=?`, worker).Scan(&count)
				_ = st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(MAX(task_id),0) FROM leader_actions WHERE message_id=? AND status='succeeded'`, r.MessageID).Scan(&auditCount, &taskID)
				if count != 1 || auditCount != 1 || taskID <= 0 {
					t.Fatalf("tool-first count=%d audit=%d task=%d", count, auditCount, taskID)
				}
			case "conversation":
				if state != "done" || len(events) != 0 {
					t.Fatalf("conversation state=%s events=%v", state, names)
				}
				text, _ := st.LeaderQuickText(ctx, r.ID)
				if !strings.Contains(text, "我是 Leader") {
					t.Fatalf("reply=%q", text)
				}
			case "query":
				if state != "done" || strings.Join(names, ",") != "reply_user,task_status" {
					t.Fatalf("query state=%s events=%v", state, names)
				}
				var answer string
				if err := st.SQLDB().QueryRowContext(ctx, `SELECT m.content FROM leader_chat_stages s JOIN messages m ON m.id=s.message_id WHERE s.request_id=? AND s.stage='done'`, r.ID).Scan(&answer); err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(answer, fmt.Sprintf("#%d", target)) || !strings.Contains(answer, string(store.TaskQueued)) {
					t.Fatalf("answer not grounded: %q", answer)
				}
				// 第二轮在同一平台会话里复用已持久化的 CLI thread。
				r2 := &store.LeaderChatRequest{ID: r.ID + "-resume", LeaderID: leader, ConversationID: conv.ID, Actor: "owner", Question: question, Attachments: "null"}
				if _, err := st.BeginLeaderChatRequest(ctx, r2); err != nil {
					t.Fatal(err)
				}
				if ok, err := st.ClaimLeaderQuickRequest(ctx, r2.ID); err != nil || !ok {
					t.Fatalf("second claim=%v %v", ok, err)
				}
				svc.runLeaderToolTurn(r2, a)
				if state2, err := st.LeaderChatRequestState(ctx, r2.ID); err != nil || state2 != "done" {
					t.Fatalf("resume state=%s %v", state2, err)
				}
				argv, err := os.ReadFile(argsPath)
				if err != nil || !strings.Contains(string(argv), "resume\nleader-e2e-thread") {
					t.Fatalf("CLI did not resume thread: %q %v", argv, err)
				}
			case "dispatch":
				if state != "done" || strings.Join(names, ",") != "reply_user,dispatch_task,dispatch_task" || events[2].Code != "rejected" {
					t.Fatalf("dispatch state=%s events=%v", state, events)
				}
				var taskID, count int64
				if err := st.SQLDB().QueryRowContext(ctx, `SELECT task_id FROM leader_actions WHERE message_id=?`, r.MessageID).Scan(&taskID); err != nil {
					t.Fatal(err)
				}
				if taskID <= 0 {
					t.Fatalf("no real task id: %d", taskID)
				}
				if err := st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_task_queue WHERE agent_id=?`, worker).Scan(&count); err != nil || count != 1 {
					t.Fatalf("queue count=%d %v", count, err)
				}
				var receipt string
				if err := st.SQLDB().QueryRowContext(ctx, `SELECT m.content FROM leader_chat_stages s JOIN messages m ON m.id=s.message_id WHERE s.request_id=? AND s.stage='queued'`, r.ID).Scan(&receipt); err != nil || !strings.Contains(receipt, fmt.Sprintf("#%d", taskID)) {
					t.Fatalf("task receipt=%q id=%d err=%v", receipt, taskID, err)
				}
			case "dispatch_error", "dispatch_error_after_read":
				expected := "reply_user,dispatch_task"
				if scenario == "dispatch_error_after_read" {
					expected = "reply_user,agent_info,dispatch_task"
				}
				if state != "failed" || strings.Join(names, ",") != expected || events[len(events)-1].Code != "rejected" {
					t.Fatalf("failed dispatch state=%s events=%v", state, events)
				}
				var count int
				if err := st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_task_queue WHERE agent_id=?`, worker).Scan(&count); err != nil || count != 0 {
					t.Fatalf("rejected dispatch created %d tasks: %v", count, err)
				}
				if !strings.Contains(strings.Join(stages, ","), "failed") {
					t.Fatalf("missing failure bubble: %v", stages)
				}
			case "force_reject", "force_approve":
				if state != "done" || strings.Join(names, ",") != "reply_user,queue_action" {
					t.Fatalf("force state=%s events=%v", state, names)
				}
				cards, err := st.ListLeaderActions(ctx, conv.ID)
				if err != nil || len(cards) != 1 || cards[0].Status != "pending" {
					t.Fatalf("cards=%+v %v", cards, err)
				}
				before, _ := st.GetAgentTaskQueueItem(ctx, running)
				waiting, _ := st.GetAgentTaskQueueItem(ctx, target)
				if before.Status != store.TaskExecuting || waiting.Status != store.TaskQueued {
					t.Fatalf("changed before approval: %+v %+v", before, waiting)
				}
				if _, err := svc.DecideLeaderAction(ctx, cards[0].ID, "other", true); err == nil {
					t.Fatal("foreign approval accepted")
				}
				approve := scenario == "force_approve"
				decision, err := svc.DecideLeaderAction(ctx, cards[0].ID, "owner", approve)
				if err != nil {
					t.Fatal(err)
				}
				if approve && decision.Status != "succeeded" || !approve && decision.Status != "rejected" {
					t.Fatalf("decision=%+v", decision)
				}
				if _, err := svc.DecideLeaderAction(ctx, cards[0].ID, "owner", approve); err != nil {
					t.Fatalf("idempotent decision: %v", err)
				}
				before, _ = st.GetAgentTaskQueueItem(ctx, running)
				waiting, _ = st.GetAgentTaskQueueItem(ctx, target)
				if approve && (before.Status != store.TaskPaused || waiting.Status != store.TaskRunning) || !approve && (before.Status != store.TaskExecuting || waiting.Status != store.TaskQueued) {
					t.Fatalf("after decision: %+v %+v", before, waiting)
				}
			}
		})
	}
}

func TestLeaderE2ETimeoutAndInterruptedToolTurn(t *testing.T) {
	for _, tc := range []struct {
		name   string
		expire bool
	}{
		{"deadline", true},
		{"interrupt", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			svc, leader, conv := leaderChatFixture(t)
			r := &store.LeaderChatRequest{ID: "e2e-" + tc.name, LeaderID: leader, ConversationID: conv, Actor: "owner", Question: "修复登录模块", Attachments: "null"}
			if _, err := svc.Store.BeginLeaderChatRequest(ctx, r); err != nil {
				t.Fatal(err)
			}
			if ok, err := svc.Store.ClaimLeaderQuickRequest(ctx, r.ID); err != nil || !ok {
				t.Fatalf("claim=%v %v", ok, err)
			}
			var turnCtx context.Context
			var cancel context.CancelFunc
			if tc.expire {
				turnCtx, cancel = context.WithDeadline(ctx, time.Now().Add(-time.Second))
			} else {
				turnCtx, cancel = context.WithCancel(ctx)
			}
			defer cancel()
			turn := &leaderToolTurn{svc: svc, req: r}
			cfg, closeBridge, err := turn.start(turnCtx)
			if err != nil {
				t.Fatal(err)
			}
			defer closeBridge()
			var mcp struct {
				MCP map[string]struct {
					Env map[string]string `json:"env"`
				} `json:"mcpServers"`
			}
			if err := json.Unmarshal([]byte(cfg.ClaudeConfig), &mcp); err != nil {
				t.Fatal(err)
			}
			env := mcp.MCP["atolla_leader"].Env
			call := func(name string, args any) bool {
				payload, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
				var output bytes.Buffer
				if err := leaderbridge.RunStdio(bytes.NewReader(append(payload, '\n')), &output, env["ATOLLA_LEADER_ADDR"], env["ATOLLA_LEADER_TOKEN"]); err != nil {
					t.Fatal(err)
				}
				var result struct {
					Result struct {
						IsError bool `json:"isError"`
					} `json:"result"`
				}
				if err := json.Unmarshal(output.Bytes(), &result); err != nil {
					t.Fatal(err)
				}
				return result.Result.IsError
			}
			if !tc.expire {
				if call("reply_user", map[string]string{"text": "我先核对一下。"}) {
					t.Fatal("initial reply failed")
				}
				cancel()
			}
			if !call("dispatch_task", map[string]any{"task": "修复登录模块"}) {
				t.Fatal("canceled turn dispatched")
			}
			if tc.expire {
				if err := svc.Store.FailLeaderQuick(ctx, r.ID, "工具回合超时"); err != nil {
					t.Fatal(err)
				}
			} else {
				stranded, err := svc.Store.RecoverLeaderToolRequests(ctx)
				if err != nil || len(stranded) != 1 || stranded[0].ID != r.ID {
					t.Fatalf("recovery=%+v %v", stranded, err)
				}
				if _, err := svc.Store.InsertLeaderStage(ctx, conv, r.ID, "failed", "工具回合中断，未发现已提交动作"); err != nil {
					t.Fatal(err)
				}
				if err := svc.Store.FinishLeaderToolRequest(ctx, r.ID, "failed"); err != nil {
					t.Fatal(err)
				}
			}
			state, err := svc.Store.LeaderChatRequestState(ctx, r.ID)
			if err != nil || state != "failed" {
				t.Fatalf("state=%s %v", state, err)
			}
			var count int
			if err := svc.Store.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM leader_actions WHERE message_id=?`, r.MessageID).Scan(&count); err != nil || count != 0 {
				t.Fatalf("unexpected action=%d %v", count, err)
			}
		})
	}
}
