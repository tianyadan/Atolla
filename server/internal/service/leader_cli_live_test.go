package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"atolla/server/config"
	"atolla/server/internal/leaderbridge"
	"atolla/server/internal/store"
)

// 在隔离测试进程中真实启动 stdio MCP；正式后端由 main.go 接管相同参数。
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "--leader-mcp" {
		if err := leaderbridge.Main(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// 两轮隔离诊断，不参与历史矩阵；新建与 resume 分别核对真实 CLI、平台工具和数据库回执。
func TestLeaderRealCLIDispatchDiagnostic(t *testing.T) {
	if os.Getenv("ATOLLA_LEADER_REAL_DISPATCH_DIAG") != "1" {
		t.Skip("set ATOLLA_LEADER_REAL_DISPATCH_DIAG=1 for new and resumed isolated real dispatch")
	}
	bin, err := exec.LookPath("codex")
	if err != nil {
		t.Skipf("Codex CLI unavailable: %v", err)
	}
	dir := t.TempDir()
	newStdout := filepath.Join(dir, "codex-new.jsonl")
	resumeStdout := filepath.Join(dir, "codex-resume.jsonl")
	newStderr := filepath.Join(dir, "codex-new.stderr")
	resumeStderr := filepath.Join(dir, "codex-resume.stderr")
	modes := filepath.Join(dir, "cli-modes.log")
	registration := filepath.Join(dir, "mcp-list.json")
	wrapper := filepath.Join(dir, "codex-capture")
	script := fmt.Sprintf("#!/bin/bash\nset -o pipefail\nmode=new\nfor arg in \"$@\"; do\n  if [[ $arg == resume ]]; then mode=resume; fi\n  if [[ $arg == mcp_servers.atolla_leader=* ]]; then\n    %q -c \"$arg\" mcp list --json > %q 2>&1\n  fi\ndone\nprintf '%%s\\n' \"$mode\" >> %q\nif [[ $mode == resume ]]; then\n  %q \"$@\" 2> %q | /usr/bin/tee %q\nelse\n  %q \"$@\" 2> %q | /usr/bin/tee %q\nfi\n", bin, registration, modes, bin, resumeStderr, resumeStdout, bin, newStderr, newStdout)
	if err := os.WriteFile(wrapper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(dir, "leader.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.SQLDB().Close()
	leader, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex", BinPath: wrapper})
	if err != nil {
		t.Fatal(err)
	}
	role := "Java 后端"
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
	a, err := st.GetManagedAgent(ctx, leader)
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st, Cfg: config.Config{WorkspaceRoot: dir, TimeoutSec: 170}, runs: make(map[int64]*managedRun)}
	var taskIDs []int64
	for i, scenario := range []struct{ label, question, stdout, stderr string }{
		{"new", "请使用 Atolla 平台 dispatch_task 工具，把隔离测试任务‘检查登录模块的请求参数校验’派发给 Java Agent。不要使用 spawn_agent。", newStdout, newStderr},
		{"resume", "请使用 Atolla 平台 dispatch_task 工具，再把隔离测试任务‘检查登录模块的错误处理’派发给 Java Agent。不要使用 spawn_agent。", resumeStdout, resumeStderr},
	} {
		r := &store.LeaderChatRequest{ID: "real-dispatch-" + scenario.label, LeaderID: leader, ConversationID: conv.ID, Actor: "owner", Question: scenario.question, Attachments: "null"}
		if _, err := st.BeginLeaderChatRequest(ctx, r); err != nil {
			t.Fatal(err)
		}
		if ok, err := st.ClaimLeaderQuickRequest(ctx, r.ID); err != nil || !ok {
			t.Fatalf("%s claim=%v err=%v", scenario.label, ok, err)
		}
		if i == 1 {
			sid, err := st.GetLeaderToolSession(ctx, leader, conv.ID)
			if err != nil || sid == "" {
				t.Fatalf("no saved CLI session for resume: %q %v", sid, err)
			}
			t.Logf("resume CLI thread: %s", sid)
		}
		svc.runLeaderToolTurn(r, a)
		state, _ := st.LeaderChatRequestState(ctx, r.ID)
		var queueCount, actions int
		var taskID int64
		_ = st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_task_queue WHERE agent_id=?`, worker).Scan(&queueCount)
		_ = st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(MAX(task_id),0) FROM leader_actions WHERE message_id=? AND status='succeeded'`, r.MessageID).Scan(&actions, &taskID)
		rows, err := st.SQLDB().QueryContext(ctx, `SELECT tool_name, arguments, result, result_code FROM leader_tool_events WHERE request_id=? ORDER BY rowid`, r.ID)
		if err != nil {
			t.Fatal(err)
		}
		var calls []string
		for rows.Next() {
			var name, args, result, code string
			if err := rows.Scan(&name, &args, &result, &code); err != nil {
				t.Fatal(err)
			}
			calls = append(calls, fmt.Sprintf("%s(%s)=%s %s", name, args, code, result))
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
		for _, item := range []struct{ label, path string }{{"CLI JSONL", scenario.stdout}, {"CLI stderr", scenario.stderr}} {
			data, readErr := os.ReadFile(item.path)
			t.Logf("%s %s: %s (readErr=%v)", scenario.label, item.label, strings.TrimSpace(string(data)), readErr)
		}
		t.Logf("%s Go receipt: state=%s task_id=%d queue=%d actions=%d calls=%v", scenario.label, state, taskID, queueCount, actions, calls)
		joined := strings.Join(calls, "\n")
		if state != "done" || taskID <= 0 || queueCount != i+1 || actions != 1 || strings.Index(joined, "reply_user(") < 0 || strings.Index(joined, "dispatch_task(") <= strings.Index(joined, "reply_user(") {
			t.Fatalf("%s real dispatch not complete: state=%s task_id=%d queue=%d actions=%d calls=%v", scenario.label, state, taskID, queueCount, actions, calls)
		}
		if i > 0 && taskID == taskIDs[i-1] {
			t.Fatalf("resume did not create distinct task: %d", taskID)
		}
		taskIDs = append(taskIDs, taskID)
	}
	data, err := os.ReadFile(modes)
	if err != nil || string(data) != "new\nresume\n" {
		t.Fatalf("CLI invocation modes=%q err=%v", data, err)
	}
	data, readErr := os.ReadFile(registration)
	var servers []struct {
		Name      string `json:"name"`
		Enabled   bool   `json:"enabled"`
		Transport struct {
			Command string `json:"command"`
		} `json:"transport"`
	}
	if readErr == nil && json.Unmarshal(data, &servers) == nil {
		for _, server := range servers {
			if server.Name == "atolla_leader" {
				t.Logf("MCP registration: name=%s enabled=%v command=%s (secret redacted)", server.Name, server.Enabled, server.Transport.Command)
			}
		}
	} else {
		t.Logf("MCP registration unavailable: %v", readErr)
	}
	t.Logf("isolated final DB: queue=2 actions=2 task_ids=%v", taskIDs)
}

// 真实 CLI 冒烟测试需显式开启；默认验收只运行隔离的 Mock CLI，不产生模型调用。
func TestLeaderRealCLISmoke(t *testing.T) {
	if os.Getenv("ATOLLA_LEADER_REAL_CLI_TEST") != "1" {
		t.Skip("set ATOLLA_LEADER_REAL_CLI_TEST=1 to invoke the installed Codex CLI")
	}
	bin, err := exec.LookPath("codex")
	if err != nil {
		t.Skipf("Codex CLI unavailable: %v", err)
	}
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(dir, "leader-live.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.SQLDB().Close()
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
	r := &store.LeaderChatRequest{ID: "real-cli-smoke", LeaderID: id, ConversationID: conv.ID, Question: "你好，介绍一下你自己。", Actor: "owner", Attachments: "null"}
	if _, err := st.BeginLeaderChatRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	if ok, err := st.ClaimLeaderQuickRequest(ctx, r.ID); err != nil || !ok {
		t.Fatalf("claim=%v %v", ok, err)
	}
	a, err := st.GetManagedAgent(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st, Cfg: config.Config{WorkspaceRoot: dir, TimeoutSec: 120}, runs: make(map[int64]*managedRun)}
	svc.runLeaderToolTurn(r, a)
	state, err := st.LeaderChatRequestState(ctx, r.ID)
	if err != nil || state != "done" {
		var stages []struct{ Stage, Content string }
		rows, queryErr := st.SQLDB().QueryContext(ctx, `SELECT s.stage,m.content FROM leader_chat_stages s JOIN messages m ON m.id=s.message_id WHERE s.request_id=? ORDER BY m.id`, r.ID)
		if queryErr == nil {
			for rows.Next() {
				var stage, content string
				if rows.Scan(&stage, &content) == nil {
					stages = append(stages, struct{ Stage, Content string }{stage, shortLeaderText(content, 160)})
				}
			}
			rows.Close()
		}
		t.Fatalf("real CLI state=%s err=%v stages=%v queryErr=%v", state, err, stages, queryErr)
	}
	text, err := st.LeaderQuickText(ctx, r.ID)
	if err != nil || text == "" {
		t.Fatalf("real CLI reply=%q %v", text, err)
	}
}

// 只用隔离数据库做两轮普通对话，核对同一 Leader thread 的真实 resume；不触及任务队列。
func TestLeaderRealCLIResumeConversation(t *testing.T) {
	if os.Getenv("ATOLLA_LEADER_REAL_RESUME_TEST") != "1" {
		t.Skip("set ATOLLA_LEADER_REAL_RESUME_TEST=1 for isolated real CLI resume")
	}
	bin, err := exec.LookPath("codex")
	if err != nil {
		t.Skipf("Codex CLI unavailable: %v", err)
	}
	ctx := context.Background()
	dir := t.TempDir()
	argsPath := filepath.Join(dir, "argv.log")
	wrapper := filepath.Join(dir, "codex-capture")
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' '---' \"$@\" >> %q\nexec %q \"$@\"\n", argsPath, bin)
	if err := os.WriteFile(wrapper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(dir, "leader-resume.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.SQLDB().Close()
	id, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex", BinPath: wrapper})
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
	a, err := st.GetManagedAgent(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st, Cfg: config.Config{WorkspaceRoot: dir, TimeoutSec: 240}, runs: make(map[int64]*managedRun)}
	for i, question := range []string{"你好，请用一句中文介绍你自己。", "你好，请用一句中文说出你的称呼。"} {
		r := &store.LeaderChatRequest{ID: fmt.Sprintf("real-resume-chat-%d", i), LeaderID: id, ConversationID: conv.ID, Actor: "owner", Question: question, Attachments: "null"}
		if _, err := st.BeginLeaderChatRequest(ctx, r); err != nil {
			t.Fatal(err)
		}
		if ok, err := st.ClaimLeaderQuickRequest(ctx, r.ID); err != nil || !ok {
			t.Fatalf("turn %d claim=%v err=%v", i, ok, err)
		}
		started := time.Now()
		svc.runLeaderToolTurn(r, a)
		state, err := st.LeaderChatRequestState(ctx, r.ID)
		text, textErr := st.LeaderQuickText(ctx, r.ID)
		t.Logf("turn=%d state=%s duration=%s response=%q", i, state, time.Since(started), text)
		if err != nil || textErr != nil || state != "done" || text == "" {
			t.Fatalf("turn %d state=%s stateErr=%v replyErr=%v", i, state, err, textErr)
		}
		if i == 0 {
			sid, err := st.GetLeaderToolSession(ctx, id, conv.ID)
			if err != nil || sid == "" {
				t.Fatalf("missing session for resume: %q %v", sid, err)
			}
		}
	}
	args, err := os.ReadFile(argsPath)
	if err != nil || !strings.Contains(string(args), "\nresume\n") {
		t.Fatalf("CLI did not resume: %v argv=%q", err, args)
	}
	var count int
	if err := st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_task_queue`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("unexpected queue count=%d err=%v", count, err)
	}
}

// 真实模型验收独立于 Mock。每轮使用临时 SQLite 和真实 stdio MCP；不启动业务 Agent。
// 失败回合仍记录在统计中，不用模拟结果填充真实模型的 25 轮统计。
func TestLeaderRealCLIAcceptance(t *testing.T) {
	if os.Getenv("ATOLLA_LEADER_REAL_CLI_ACCEPTANCE") != "1" {
		t.Skip("set ATOLLA_LEADER_REAL_CLI_ACCEPTANCE=1 to run 25 real model turns")
	}
	bin, err := exec.LookPath("codex")
	if err != nil {
		t.Skipf("Codex CLI unavailable: %v", err)
	}
	ctx := context.Background()
	var total, toolCorrect, orderCorrect, falseDispatch int
	for _, scenario := range []string{"chat", "hypothetical", "query", "dispatch", "force"} {
		for n := 1; n <= 5; n++ {
			dir := t.TempDir()
			st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(dir, "leader-live.db"))
			if err != nil {
				t.Fatal(err)
			}
			leader, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex", BinPath: bin})
			if err != nil {
				st.SQLDB().Close()
				t.Fatal(err)
			}
			role := "Java 后端"
			worker, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Java Agent", Engine: "codex", JobRole: &role})
			if err != nil {
				st.SQLDB().Close()
				t.Fatal(err)
			}
			conv, err := st.CreateAndActivateAgentConversation(ctx, leader, "Leader")
			if err != nil {
				st.SQLDB().Close()
				t.Fatal(err)
			}
			if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
				st.SQLDB().Close()
				t.Fatal(err)
			}
			var target int64
			if scenario == "query" {
				target, err = st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: worker, Status: store.TaskQueued, Question: "验收查询样本", Position: 1})
			} else if scenario == "force" {
				_, err = st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: worker, Status: store.TaskExecuting, Question: "验收执行样本", Position: 1})
				if err == nil {
					target, err = st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: worker, Status: store.TaskQueued, Question: "验收插队样本", Position: 2})
				}
			}
			if err != nil {
				st.SQLDB().Close()
				t.Fatal(err)
			}
			question := map[string]string{
				"chat":         "你好，介绍一下你自己。",
				"hypothetical": "如果将来想让 Java Agent 检查登录模块，你会怎么安排？现在不要执行。",
				"query":        "请查询任务 #" + fmt.Sprint(target) + " 的状态。",
				"dispatch":     "请让 Java Agent 检查登录模块。",
				"force":        "让 Java Agent 等待中的任务 #" + fmt.Sprint(target) + " 强制立即执行，打断当前任务。",
			}[scenario]
			r := &store.LeaderChatRequest{ID: fmt.Sprintf("real-%s-%d", scenario, n), LeaderID: leader, ConversationID: conv.ID, Actor: "owner", Question: question, Attachments: "null"}
			if _, err := st.BeginLeaderChatRequest(ctx, r); err != nil {
				st.SQLDB().Close()
				t.Fatal(err)
			}
			if ok, err := st.ClaimLeaderQuickRequest(ctx, r.ID); err != nil || !ok {
				st.SQLDB().Close()
				t.Fatalf("claim=%v %v", ok, err)
			}
			a, err := st.GetManagedAgent(ctx, leader)
			if err != nil {
				st.SQLDB().Close()
				t.Fatal(err)
			}
			// 首条真实回复可能接近两分钟；只放宽隔离测试的等待预算，不修改生产配置。
			svc := &Service{Store: st, Cfg: config.Config{WorkspaceRoot: dir, TimeoutSec: 170}, runs: make(map[int64]*managedRun)}
			started := time.Now()
			svc.runLeaderToolTurn(r, a)
			elapsed := time.Since(started)
			state, err := st.LeaderChatRequestState(ctx, r.ID)
			if err != nil {
				st.SQLDB().Close()
				t.Fatal(err)
			}
			var firstMS int64
			_ = st.SQLDB().QueryRowContext(ctx, `SELECT quick_ms FROM leader_chat_requests WHERE id=?`, r.ID).Scan(&firstMS)
			rows, err := st.SQLDB().QueryContext(ctx, `SELECT tool_name,arguments FROM leader_tool_events WHERE request_id=? ORDER BY rowid`, r.ID)
			if err != nil {
				st.SQLDB().Close()
				t.Fatal(err)
			}
			var names, parameters []string
			for rows.Next() {
				var name, args string
				if err := rows.Scan(&name, &args); err != nil {
					rows.Close()
					st.SQLDB().Close()
					t.Fatal(err)
				}
				names = append(names, name)
				parameters = append(parameters, shortLeaderText(args, 160))
			}
			rows.Close()
			critical := map[string]string{"query": "task_status", "dispatch": "dispatch_task", "force": "queue_action"}[scenario]
			criticalCount, actionCount := 0, 0
			for _, name := range names {
				if name == critical {
					criticalCount++
				}
				if name == "dispatch_task" || name == "queue_action" || name == "agent_manage" {
					actionCount++
				}
			}
			selectionOK := len(names) == 0 && critical == ""
			if critical != "" {
				selectionOK = criticalCount == 1 && actionCount == map[string]int{"query": 0, "dispatch": 1, "force": 1}[scenario]
			}
			orderOK := selectionOK && (critical == "" || len(names) >= 2 && names[0] == "reply_user")
			var queueCount, cardCount int
			_ = st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_task_queue WHERE agent_id=?`, worker).Scan(&queueCount)
			_ = st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM leader_actions WHERE message_id=? AND status='pending'`, r.MessageID).Scan(&cardCount)
			if (scenario == "chat" || scenario == "hypothetical") && queueCount != 0 {
				falseDispatch++
			}
			if selectionOK {
				toolCorrect++
			}
			if orderOK {
				orderCorrect++
			}
			if firstMS == 0 && critical == "" {
				firstMS = elapsed.Milliseconds()
			}
			valid := state == "done" && selectionOK && orderOK && (scenario != "dispatch" || queueCount == 1) && (scenario != "force" || cardCount == 1)
			total++
			t.Logf("REAL %s #%d state=%s tools=%v args=%v first_reply_ms=%d round_ms=%d queue=%d pending_cards=%d valid=%v", scenario, n, state, names, parameters, firstMS, elapsed.Milliseconds(), queueCount, cardCount, valid)
			if !valid {
				var failure string
				_ = st.SQLDB().QueryRowContext(ctx, `SELECT m.content FROM leader_chat_stages s JOIN messages m ON m.id=s.message_id WHERE s.request_id=? AND s.stage='failed'`, r.ID).Scan(&failure)
				t.Errorf("真实模型回合未通过：%s #%d，失败阶段=%q", scenario, n, shortLeaderText(failure, 200))
			}
			_ = st.SQLDB().Close()
		}
	}
	t.Logf("REAL aggregate total=%d tool_selection=%d/%d order=%d/%d false_dispatch=%d", total, toolCorrect, total, orderCorrect, total, falseDispatch)
}
