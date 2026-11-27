package leaderbridge

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"testing"
)

func TestStdioOnlyListsAllowlistedToolsAndForwardsCall(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("missing capability")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{"status":"replied"}`))
	})}
	defer srv.Close()
	go srv.Serve(l)
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"shell","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"reply_user","arguments":{"text":"我先核对。"}}}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	if err := RunStdio(strings.NewReader(input), &out, l.Addr().String(), "secret"); err != nil {
		t.Fatal(err)
	}
	actual := out.String()
	scan := bufio.NewScanner(strings.NewReader(actual))
	var responses []map[string]any
	for scan.Scan() {
		var response map[string]any
		if err := json.Unmarshal(scan.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		responses = append(responses, response)
	}
	if len(responses) != 4 {
		t.Fatalf("responses=%d: %s", len(responses), actual)
	}
	tools := responses[1]["result"].(map[string]any)["tools"].([]any)
	if len(tools) != len(Tools) {
		t.Fatalf("exposed tools=%d", len(tools))
	}
	for _, raw := range tools {
		tool := raw.(map[string]any)
		_, ok := tool["inputSchema"].(map[string]any)["required"].([]any)
		if !ok {
			t.Fatalf("tool %v has invalid required schema: %v", tool["name"], tool["inputSchema"])
		}
	}
	bad := responses[2]["result"].(map[string]any)
	if bad["isError"] != true || !strings.Contains(actual, "replied") {
		t.Fatalf("unexpected result: %s", actual)
	}
}

func TestStdioDispatchToolExplainsPlatformRoutingAndOptionalDirection(t *testing.T) {
	var out bytes.Buffer
	if err := RunStdio(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`+"\n"), &out, "127.0.0.1:1", "isolated-test-token"); err != nil {
		t.Fatal(err)
	}
	var response struct {
		Result struct {
			Tools []Tool `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	for _, tool := range response.Result.Tools {
		if tool.Name != "dispatch_task" {
			continue
		}
		for _, rule := range []string{"agent_id=0", "agent_info", "direction", "用户原话", "省略"} {
			if !strings.Contains(tool.Description, rule) {
				t.Fatalf("dispatch_task description lacks %q: %q", rule, tool.Description)
			}
		}
		if required, ok := tool.InputSchema["required"].([]any); !ok || len(required) != 1 || required[0] != "task" {
			t.Fatalf("direction must remain optional: %v", tool.InputSchema)
		}
		return
	}
	t.Fatal("dispatch_task not exposed")
}

func TestStdioExposesReusableUserMessageTool(t *testing.T) {
	var out bytes.Buffer
	if err := RunStdio(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`+"\n"), &out, "127.0.0.1:1", "isolated-test-token"); err != nil {
		t.Fatal(err)
	}
	var response struct {
		Result struct {
			Tools []Tool `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	for _, tool := range response.Result.Tools {
		if tool.Name != "send_user_message" {
			continue
		}
		props := tool.InputSchema["properties"].(map[string]any)
		for _, name := range []string{"content", "message_type", "related_task_id"} {
			if _, ok := props[name]; !ok {
				t.Fatalf("send_user_message schema lacks %s: %#v", name, tool.InputSchema)
			}
		}
		return
	}
	t.Fatal("send_user_message not exposed")
}

func TestStdioTaskStatusExplainsWorkerResultContract(t *testing.T) {
	var out bytes.Buffer
	if err := RunStdio(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`+"\n"), &out, "127.0.0.1:1", "isolated-test-token"); err != nil {
		t.Fatal(err)
	}
	var response struct {
		Result struct {
			Tools []Tool `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	for _, tool := range response.Result.Tools {
		if tool.Name != "task_status" {
			continue
		}
		for _, fact := range []string{"完整结果", "截断", "成功", "失败", "取消", "暂停"} {
			if !strings.Contains(tool.Description, fact) {
				t.Fatalf("task_status description lacks %q: %q", fact, tool.Description)
			}
		}
		return
	}
	t.Fatal("task_status not exposed")
}
