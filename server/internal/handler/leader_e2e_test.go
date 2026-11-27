package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"atolla/server/config"
	"atolla/server/internal/auth"
	"atolla/server/internal/leaderbridge"
	"atolla/server/internal/service"
	"atolla/server/internal/store"
	"github.com/gin-gonic/gin"
	"github.com/pelletier/go-toml/v2"
)

// 子进程模拟模型的工具选择，但工具请求仍走实际 MCP stdio 和 HTTP 平台桥。
func TestLeaderHTTPMockCLIProcess(t *testing.T) {
	scenario := os.Getenv("ATOLLA_HTTP_E2E_SCENARIO")
	if scenario == "" {
		return
	}
	var override string
	for i, arg := range os.Args {
		if arg == "-c" && i+1 < len(os.Args) && strings.Contains(os.Args[i+1], "mcp_servers.atolla_leader") {
			override = os.Args[i+1]
		}
	}
	var cfg struct {
		MCP map[string]struct {
			Env map[string]string `toml:"env"`
		} `toml:"mcp_servers"`
	}
	if override == "" || toml.Unmarshal([]byte(override), &cfg) != nil || cfg.MCP["atolla_leader"].Env["ATOLLA_LEADER_ADDR"] == "" {
		fmt.Fprintln(os.Stderr, "missing MCP configuration")
		os.Exit(2)
	}
	env := cfg.MCP["atolla_leader"].Env
	call := func(name string, args any) (string, bool) {
		payload, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
		var out bytes.Buffer
		if err := leaderbridge.RunStdio(bytes.NewReader(append(payload, '\n')), &out, env["ATOLLA_LEADER_ADDR"], env["ATOLLA_LEADER_TOKEN"]); err != nil {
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
		if json.Unmarshal(out.Bytes(), &response) != nil || len(response.Result.Content) != 1 {
			fmt.Fprintln(os.Stderr, "invalid MCP response")
			os.Exit(2)
		}
		return response.Result.Content[0].Text, response.Result.IsError
	}
	fmt.Println(`{"type":"thread.started","thread_id":"http-e2e-thread"}`)
	if scenario == "multi_message" {
		target, _ := strconv.ParseInt(os.Getenv("ATOLLA_HTTP_E2E_TARGET"), 10, 64)
		if text, bad := call("send_user_message", map[string]any{"content": "我先核对可用数字人。", "message_type": "progress"}); bad || !strings.Contains(text, "sent") {
			fmt.Fprintln(os.Stderr, "first message rejected:", text)
			os.Exit(2)
		}
		if text, bad := call("send_user_message", map[string]any{"content": "任务正在后台执行。", "message_type": "notification", "related_task_id": target}); bad || !strings.Contains(text, "sent") {
			fmt.Fprintln(os.Stderr, "second message rejected:", text)
			os.Exit(2)
		}
		message, _ := json.Marshal(map[string]any{"type": "item.completed", "item": map[string]string{"type": "agent_message", "text": "我会继续跟进执行结果。"}})
		fmt.Println(string(message))
		fmt.Println(`{"type":"turn.completed"}`)
		return
	}
	if text, bad := call("reply_user", map[string]any{"text": "我先核对一下。"}); bad || !strings.Contains(text, "replied") {
		fmt.Fprintln(os.Stderr, "reply rejected:", text)
		os.Exit(2)
	}
	worker, _ := strconv.ParseInt(os.Getenv("ATOLLA_HTTP_E2E_WORKER"), 10, 64)
	target, _ := strconv.ParseInt(os.Getenv("ATOLLA_HTTP_E2E_TARGET"), 10, 64)
	var name string
	var params any
	switch scenario {
	case "query":
		name, params = "task_status", map[string]any{"task_id": target}
	case "dispatch", "dispatch_error":
		name, params = "dispatch_task", map[string]any{"agent_id": worker, "task": "检查登录模块"}
	case "force":
		name, params = "queue_action", map[string]any{"action": "force_run", "agent_id": worker, "task_id": target}
	default:
		os.Exit(2)
	}
	result, bad := call(name, params)
	if bad {
		if scenario == "dispatch_error" {
			message, _ := json.Marshal(map[string]any{"type": "item.completed", "item": map[string]string{"type": "agent_message", "text": "任务未能安排。"}})
			fmt.Println(string(message))
			fmt.Println(`{"type":"turn.completed"}`)
			return
		}
		fmt.Fprintln(os.Stderr, "platform tool rejected:", result)
		os.Exit(2)
	}
	final := "已核对平台记录。"
	if scenario == "query" {
		var fact struct {
			TaskID int64  `json:"task_id"`
			Status string `json:"status"`
		}
		if json.Unmarshal([]byte(result), &fact) != nil || fact.TaskID != target || fact.Status == "" {
			fmt.Fprintln(os.Stderr, "query result did not contain matching task")
			os.Exit(2)
		}
		final = fmt.Sprintf("任务 #%d 当前状态：%s。", fact.TaskID, fact.Status)
	}
	if scenario == "dispatch" {
		var receipt struct {
			TaskID int64 `json:"task_id"`
		}
		_ = json.Unmarshal([]byte(result), &receipt)
		if receipt.TaskID <= 0 {
			fmt.Fprintln(os.Stderr, "dispatch missing real task ID")
			os.Exit(2)
		}
		final = fmt.Sprintf("任务编号 #%d。", receipt.TaskID)
	}
	if scenario == "force" && !strings.Contains(result, `"pending"`) {
		fmt.Fprintln(os.Stderr, "force did not create pending confirmation")
		os.Exit(2)
	}
	message, _ := json.Marshal(map[string]any{"type": "item.completed", "item": map[string]string{"type": "agent_message", "text": final}})
	fmt.Println(string(message))
	fmt.Println(`{"type":"turn.completed"}`)
}

func TestLeaderAskSSEAndPersistedResult(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(dir, "sse.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.SQLDB().Close() })
	cfg := config.Config{AdminUser: "admin", AdminPass: "12345678", JWTSecret: "leader-sse-e2e", JWTTTLHours: 24, WorkspaceRoot: dir, TimeoutSec: 12}
	svc := service.New(cfg, st)
	router := gin.New()
	New(svc).Register(router)
	login := httptest.NewRecorder()
	loginReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"username":"admin","password":"12345678"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(login, loginReq)
	var session struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(login.Body.Bytes(), &session); err != nil || session.Token == "" {
		t.Fatalf("login=%d %s %v", login.Code, login.Body.String(), err)
	}
	token := session.Token
	ctx := context.Background()
	bin := filepath.Join(t.TempDir(), "mock-codex")
	// HTTP/SSE 层仅使用无工具的受控 CLI，不连接真实模型或业务队列。
	script := "#!/bin/sh\nprintf '%s\n' '{\"type\":\"thread.started\",\"thread_id\":\"sse-thread\"}' '{\"type\":\"item.completed\",\"item\":{\"type\":\"agent_message\",\"text\":\"我是 Leader，可以帮你管理任务。\"}}' '{\"type\":\"turn.completed\"}'\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	leader, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex", BinPath: bin})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	requestID := "sse-e2e-chat"
	url := fmt.Sprintf("/api/admin/agents/%d/ask", leader)
	req := httptest.NewRequest(http.MethodPost, url, bytes.NewBufferString(`{"question":"你好，介绍一下你自己。","request_id":"sse-e2e-chat"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	reqCtx, cancel := context.WithTimeout(req.Context(), 5*time.Second)
	defer cancel()
	req = req.WithContext(reqCtx)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("SSE status=%d body=%s", w.Code, w.Body.String())
	}
	var types []string
	for _, line := range strings.Split(w.Body.String(), "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var event struct {
			Type      string `json:"type"`
			Content   string `json:"content"`
			RequestID string `json:"request_id"`
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event); err != nil {
			t.Fatal(err)
		}
		if event.RequestID != requestID {
			t.Fatalf("event=%+v", event)
		}
		types = append(types, event.Type)
		if event.Type == "leader_fast" && !strings.Contains(event.Content, "我是 Leader") {
			t.Fatalf("quick=%+v", event)
		}
	}
	if strings.Join(types, ",") != "leader_pending,leader_fast,done" {
		t.Fatalf("SSE order=%v body=%s", types, w.Body.String())
	}
	state, err := st.LeaderChatRequestState(ctx, requestID)
	if err != nil || state != "done" {
		t.Fatalf("persisted state=%q err=%v", state, err)
	}
	// SSE 的 done 只结束流；实际任务状态仍应以持久化进度接口为准。
	progress := httptest.NewRecorder()
	get := httptest.NewRequest(http.MethodGet, "/api/admin/leader/requests/"+requestID, nil)
	get.Header.Set("Authorization", "Bearer "+token)
	router.ServeHTTP(progress, get)
	if progress.Code != http.StatusOK || !strings.Contains(progress.Body.String(), `"request_id":"sse-e2e-chat"`) {
		t.Fatalf("progress=%d %s", progress.Code, progress.Body.String())
	}
	t.Logf("SSE 顺序=%v；请求持久状态=%s", types, state)
}

func TestLeaderHTTPToolConversations(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, scenario := range []string{"multi_message", "query", "dispatch", "dispatch_error", "force_reject", "force_approve", "force_expired"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(dir, "leader-http.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.SQLDB().Close() })
			cfg := config.Config{AdminUser: "admin", AdminPass: "12345678", JWTSecret: "leader-http-e2e", JWTTTLHours: 24, WorkspaceRoot: dir, TimeoutSec: 12}
			// 启动时队列为空，避免启动恢复把隔离测试中的 running 样本降级。
			svc := service.New(cfg, st)
			svc.Agent = nil // 阻止派发/插队回执后启动真实业务 Agent。
			role := "Java 后端"
			worker, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Java Agent", Engine: "codex", JobRole: &role})
			if err != nil {
				t.Fatal(err)
			}
			var running, target int64
			if scenario == "multi_message" {
				target, err = st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: worker, Status: store.TaskQueued, Question: "近期任务", Position: 1})
			} else if strings.HasPrefix(scenario, "force") {
				running, err = st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: worker, Status: store.TaskRunning, Question: "当前任务", Position: 1})
				if err == nil {
					target, err = st.InsertAgentTaskQueue(ctx, store.AgentTaskQueueItem{AgentID: worker, Status: store.TaskQueued, Question: "插队任务", Position: 2})
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			bin := filepath.Join(dir, "mock-codex")
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			kind := scenario
			if strings.HasPrefix(kind, "force") {
				kind = "force"
			}
			script := fmt.Sprintf("#!/bin/sh\nATOLLA_HTTP_E2E_SCENARIO=%s ATOLLA_HTTP_E2E_WORKER=%d ATOLLA_HTTP_E2E_TARGET=%d exec %s -test.run=^TestLeaderHTTPMockCLIProcess$ -- \"$@\"\n", kind, worker, target, strconv.Quote(exe))
			if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			leader, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex", BinPath: bin})
			if err != nil {
				t.Fatal(err)
			}
			if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
				t.Fatal(err)
			}
			if scenario == "query" {
				leaderConversation, err := st.CreateAndActivateAgentConversation(ctx, leader, "Leader query")
				if err != nil {
					t.Fatal(err)
				}
				action := store.LeaderActionRequest{
					ID:             "http-e2e-query-dispatch",
					MessageID:      9001,
					ConversationID: leaderConversation.ID,
					LeaderID:       leader,
					Actor:          "admin",
					Action:         "dispatch_task",
					Payload:        "{}",
					Summary:        "派发查询样本",
					ExpiresAt:      time.Now().Add(time.Minute),
				}
				target, err = st.CreateLeaderDispatch(ctx, action, worker, 0, "近期任务", "Java Agent")
				if err != nil {
					t.Fatal(err)
				}
				script = fmt.Sprintf("#!/bin/sh\nATOLLA_HTTP_E2E_SCENARIO=query ATOLLA_HTTP_E2E_WORKER=%d ATOLLA_HTTP_E2E_TARGET=%d exec %s -test.run=^TestLeaderHTTPMockCLIProcess$ -- \"$@\"\n", worker, target, strconv.Quote(exe))
				if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "dispatch_error" {
				// 让模型选择 Leader 本人作为目标，平台必须拒绝且不能产生业务任务。
				script = fmt.Sprintf("#!/bin/sh\nATOLLA_HTTP_E2E_SCENARIO=dispatch_error ATOLLA_HTTP_E2E_WORKER=%d exec %s -test.run=^TestLeaderHTTPMockCLIProcess$ -- \"$@\"\n", leader, strconv.Quote(exe))
				if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			router := gin.New()
			New(svc).Register(router)
			token, err := auth.IssueToken(cfg.JWTSecret, "admin", time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			request := func(method, path, body, bearer string) *httptest.ResponseRecorder {
				w := httptest.NewRecorder()
				req := httptest.NewRequest(method, path, strings.NewReader(body))
				if body != "" {
					req.Header.Set("Content-Type", "application/json")
				}
				if bearer != "" {
					req.Header.Set("Authorization", "Bearer "+bearer)
				}
				router.ServeHTTP(w, req)
				return w
			}
			question := "帮我查一下最近的任务。"
			if kind == "multi_message" {
				question = "请用多条消息向我说明你的工作方式"
			}
			if kind == "dispatch" || kind == "dispatch_error" {
				question = "帮我安排一个 Java Agent 检查登录模块"
			}
			if kind == "force" {
				question = fmt.Sprintf("让 Java Agent 等待中的任务 #%d 强制立即执行，打断当前任务", target)
			}
			requestID := "http-e2e-" + scenario
			payload, _ := json.Marshal(map[string]any{"question": question, "request_id": requestID})
			w := request(http.MethodPost, fmt.Sprintf("/api/admin/agents/%d/ask", leader), string(payload), token)
			if w.Code != http.StatusOK {
				t.Fatalf("SSE status=%d body=%s", w.Code, w.Body.String())
			}
			var types []string
			var messages []struct {
				ID             int64
				Stage, Content string
			}
			for _, line := range strings.Split(w.Body.String(), "\n") {
				if !strings.HasPrefix(line, "data: ") {
					continue
				}
				var ev struct {
					Type      string `json:"type"`
					RequestID string `json:"request_id"`
					MessageID int64  `json:"message_id"`
					Stage     string `json:"stage"`
					Content   string `json:"content"`
				}
				if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err != nil {
					t.Fatal(err)
				}
				if ev.RequestID != requestID {
					t.Fatalf("SSE request mismatch: %+v", ev)
				}
				types = append(types, ev.Type)
				if ev.Type == "leader_fast" || ev.Type == "leader_message" {
					if ev.MessageID <= 0 || strings.TrimSpace(ev.Content) == "" {
						t.Fatalf("invalid bubble: %+v", ev)
					}
					messages = append(messages, struct {
						ID             int64
						Stage, Content string
					}{ev.MessageID, ev.Stage, ev.Content})
				}
			}
			if len(types) < 4 || types[0] != "leader_pending" || types[len(types)-1] != "done" {
				t.Fatalf("SSE order=%v body=%s", types, w.Body.String())
			}
			if kind == "multi_message" {
				if strings.Join(types, ",") != "leader_pending,leader_message,leader_message,leader_message,done" {
					t.Fatalf("multi-message SSE order=%v body=%s", types, w.Body.String())
				}
			} else if types[1] != "leader_fast" {
				t.Fatalf("first persisted reply=%v", types)
			}
			seenContent := map[string]bool{}
			for i, message := range messages {
				if i > 0 && message.ID <= messages[i-1].ID {
					t.Fatalf("bubble order=%+v", messages)
				}
				if seenContent[message.Content] {
					t.Fatalf("duplicate bubble=%+v", messages)
				}
				seenContent[message.Content] = true
			}
			wantStage := map[string]string{"query": "done", "dispatch": "queued", "dispatch_error": "failed", "force_reject": "needs_confirmation", "force_approve": "needs_confirmation", "force_expired": "needs_confirmation"}[scenario]
			if kind == "multi_message" {
				if len(messages) != 3 || !strings.HasPrefix(messages[0].Stage, "msg_") || !strings.HasPrefix(messages[1].Stage, "msg_") || messages[2].Stage != "done" {
					t.Fatalf("multi-message bubbles=%+v", messages)
				}
			} else if len(messages) < 2 || messages[1].Stage != wantStage {
				t.Fatalf("bubble stages=%+v want=%s", messages, wantStage)
			}
			deadline := time.Now().Add(10 * time.Second)
			var state string
			for time.Now().Before(deadline) {
				state, err = st.LeaderChatRequestState(ctx, requestID)
				if err != nil {
					t.Fatal(err)
				}
				if state == "done" || state == "failed" {
					break
				}
				time.Sleep(25 * time.Millisecond)
			}
			wantState := "done"
			if kind == "dispatch_error" {
				wantState = "failed"
			}
			if state != wantState {
				t.Fatalf("tool turn state=%s, SSE=%v", state, types)
			}
			var names []string
			rows, err := st.SQLDB().QueryContext(ctx, `SELECT tool_name FROM leader_tool_events WHERE request_id=? ORDER BY rowid`, requestID)
			if err != nil {
				t.Fatal(err)
			}
			for rows.Next() {
				var name string
				if err := rows.Scan(&name); err != nil {
					t.Fatal(err)
				}
				names = append(names, name)
			}
			rows.Close()
			expected := "reply_user,task_status"
			if kind == "multi_message" {
				expected = "send_user_message,send_user_message"
			}
			if kind == "dispatch" || kind == "dispatch_error" {
				expected = "reply_user,dispatch_task"
			}
			if kind == "force" {
				expected = "reply_user,queue_action"
			}
			if strings.Join(names, ",") != expected {
				t.Fatalf("tools=%v want=%s", names, expected)
			}
			progress := request(http.MethodGet, "/api/admin/leader/requests/"+requestID, "", token)
			if progress.Code != http.StatusOK || !strings.Contains(progress.Body.String(), `"request_status":"`+wantState+`"`) {
				t.Fatalf("progress=%d %s", progress.Code, progress.Body.String())
			}
			if kind == "multi_message" {
				leaderAgent, getErr := st.GetManagedAgent(ctx, leader)
				if getErr != nil || leaderAgent == nil {
					t.Fatalf("leader=%+v err=%v", leaderAgent, getErr)
				}
				items, _, _, err := st.MessagesPage(ctx, leaderAgent.ConversationID, 0, 20)
				if err != nil || len(items) < 4 {
					t.Fatalf("persisted messages=%d err=%v", len(items), err)
				}
			} else if kind == "query" {
				item, err := st.GetAgentTaskQueueItem(ctx, target)
				if err != nil || item == nil || item.Status != store.TaskQueued {
					t.Fatalf("query mutated task=%+v %v", item, err)
				}
				var answer string
				if err := st.SQLDB().QueryRowContext(ctx, `SELECT m.content FROM leader_chat_stages s JOIN messages m ON m.id=s.message_id WHERE s.request_id=? AND s.stage='done'`, requestID).Scan(&answer); err != nil || !strings.Contains(answer, fmt.Sprintf("#%d", target)) || !strings.Contains(answer, item.Status) {
					t.Fatalf("final query answer=%q task=%+v err=%v", answer, item, err)
				}
			} else if kind == "dispatch_error" {
				var count int
				if err := st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_task_queue WHERE agent_id=?`, worker).Scan(&count); err != nil || count != 0 {
					t.Fatalf("rejected dispatch created tasks=%d err=%v", count, err)
				}
				var code string
				if err := st.SQLDB().QueryRowContext(ctx, `SELECT result_code FROM leader_tool_events WHERE request_id=? AND tool_name='dispatch_task'`, requestID).Scan(&code); err != nil || code != "rejected" {
					t.Fatalf("tool rejection code=%q err=%v", code, err)
				}
			} else if kind == "dispatch" {
				var count, taskID int64
				if err := st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*),MAX(id) FROM agent_task_queue WHERE agent_id=?`, worker).Scan(&count, &taskID); err != nil || count != 1 || taskID <= 0 {
					t.Fatalf("queue count=%d task=%d err=%v", count, taskID, err)
				}
				// 相同 request_id 重试不能二次入队。
				w2 := request(http.MethodPost, fmt.Sprintf("/api/admin/agents/%d/ask", leader), string(payload), token)
				if w2.Code != http.StatusOK {
					t.Fatalf("retry=%d %s", w2.Code, w2.Body.String())
				}
				if err := st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_task_queue WHERE agent_id=?`, worker).Scan(&count); err != nil || count != 1 {
					t.Fatalf("duplicate task count=%d err=%v", count, err)
				}
				outsider, err := auth.IssueToken(cfg.JWTSecret, "other-user", time.Hour)
				if err != nil {
					t.Fatal(err)
				}
				crossUser := request(http.MethodPost, fmt.Sprintf("/api/admin/agents/%d/ask", leader), string(payload), outsider)
				if !strings.Contains(crossUser.Body.String(), `"type":"leader_error"`) {
					t.Fatalf("cross-user request ID reused: %s", crossUser.Body.String())
				}
				if err := st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_task_queue WHERE agent_id=?`, worker).Scan(&count); err != nil || count != 1 {
					t.Fatalf("cross-user duplicate count=%d err=%v", count, err)
				}
				var receipt string
				if err := st.SQLDB().QueryRowContext(ctx, `SELECT m.content FROM leader_chat_stages s JOIN messages m ON m.id=s.message_id WHERE s.request_id=? AND s.stage='queued'`, requestID).Scan(&receipt); err != nil || !strings.Contains(receipt, fmt.Sprintf("#%d", taskID)) {
					t.Fatalf("dispatch receipt=%q task=%d err=%v", receipt, taskID, err)
				}
				claimed, err := st.GetAgentTaskQueueItem(ctx, taskID)
				if err != nil || claimed == nil || claimed.ID != taskID || claimed.Status != store.TaskRunning {
					t.Fatalf("dispatched task=%+v err=%v", claimed, err)
				}
				if started, err := st.BeginAgentTaskExecution(ctx, taskID); err != nil || !started {
					t.Fatalf("start=%v err=%v", started, err)
				}
				userMessageID, err := st.InsertMessage(ctx, &store.Message{ConversationID: claimed.ConversationID, Role: "user", Status: "ok", Content: claimed.Question})
				if err != nil {
					t.Fatal(err)
				}
				taskLogID, err := st.BeginAgentAskLog(ctx, worker, claimed.ConversationID, userMessageID, store.AgentAskSourceAdmin, "codex", taskID)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := st.InsertMessage(ctx, &store.Message{ConversationID: claimed.ConversationID, Role: "assistant", Status: "ok", Content: "发现登录模块存在两个状态同步问题。"}); err != nil {
					t.Fatal(err)
				}
				if err := st.FinishAgentAskLog(ctx, taskLogID, 0, 0, 0, 1, store.AgentAskStatusCompleted, "", ""); err != nil {
					t.Fatal(err)
				}
				if _, err := svc.FinishAgentTaskAndPeekNext(ctx, worker, taskID, true, ""); err != nil {
					t.Fatal(err)
				}
				// 原 Leader SSE 已结束；平台通知仍须从历史接口恢复，且不能启动第二次 Leader CLI。
				history := request(http.MethodGet, fmt.Sprintf("/api/admin/agents/%d/messages?limit=50", leader), "", token)
				if history.Code != http.StatusOK {
					t.Fatalf("history=%d %s", history.Code, history.Body.String())
				}
				var page struct {
					Items []store.Message `json:"items"`
				}
				if err := json.Unmarshal(history.Body.Bytes(), &page); err != nil {
					t.Fatal(err)
				}
				terminalCount := 0
				for _, message := range page.Items {
					if strings.Contains(message.MetaJSON, `"platform_event":"worker_task_terminal"`) {
						terminalCount++
						if !strings.Contains(message.Content, "Java Agent") || !strings.Contains(message.Content, "检查登录模块") || !strings.Contains(message.Content, "两个状态同步问题") {
							t.Fatalf("terminal message=%+v", message)
						}
					}
				}
				if terminalCount != 1 {
					t.Fatalf("terminal messages=%d page=%+v", terminalCount, page.Items)
				}
				if reported, err := st.ReportLeaderTaskTerminal(ctx, taskID); err != nil || reported {
					t.Fatalf("duplicate report=%v err=%v", reported, err)
				}
			} else {
				leaderAgent, err := st.GetManagedAgent(ctx, leader)
				if err != nil {
					t.Fatal(err)
				}
				cards, err := st.ListLeaderActions(ctx, leaderAgent.ConversationID)
				if err != nil || len(cards) != 1 || cards[0].Status != "pending" {
					t.Fatalf("cards=%+v err=%v", cards, err)
				}
				card := cards[0]
				url := "/api/admin/leader/confirmations/" + card.ID
				outsider, err := auth.IssueToken(cfg.JWTSecret, "other-user", time.Hour)
				if err != nil {
					t.Fatal(err)
				}
				if w := request(http.MethodPost, url+"/decision", `{"decision":"approve"}`, outsider); w.Code == http.StatusOK {
					t.Fatalf("cross-user approval succeeded: %s", w.Body.String())
				}
				if w := request(http.MethodPost, url+"/decision", `{"decision":"approve"}`, ""); w.Code == http.StatusOK {
					t.Fatal("unauthorized approval succeeded")
				}
				before, _ := st.GetAgentTaskQueueItem(ctx, running)
				if before == nil || before.Status != store.TaskRunning {
					t.Fatalf("pre-confirm task=%+v", before)
				}
				if scenario == "force_expired" {
					if _, err := st.SQLDB().ExecContext(ctx, `UPDATE leader_actions SET expires_at=? WHERE id=?`, time.Now().Add(-time.Minute), card.ID); err != nil {
						t.Fatal(err)
					}
				}
				decision := "reject"
				if scenario != "force_reject" {
					decision = "approve"
				}
				// 批准路径只模拟“已领取、尚未启动”的原任务。
				out := request(http.MethodPost, url+"/decision", `{"decision":"`+decision+`"}`, token)
				wantCode := http.StatusOK
				if scenario == "force_expired" {
					wantCode = http.StatusGone
				}
				if out.Code != wantCode {
					t.Fatalf("decision=%d body=%s", out.Code, out.Body.String())
				}
				after, _ := st.GetAgentTaskQueueItem(ctx, running)
				next, _ := st.GetAgentTaskQueueItem(ctx, target)
				if scenario == "force_approve" {
					// 原任务尚未进入引擎，平台应还回 queued（而非伪造已执行进度）。
					if after.Status != store.TaskQueued || next.Status != store.TaskRunning {
						t.Fatalf("approved old=%+v next=%+v", after, next)
					}
				} else if after.Status != store.TaskRunning || next.Status != store.TaskQueued {
					t.Fatalf("unapproved old=%+v next=%+v", after, next)
				}
				t.Logf("confirmation=%s old=%s target=%s", decision, after.Status, next.Status)
			}
			t.Logf("SSE=%v tools=%v request=%s", types, names, state)
		})
	}
}
