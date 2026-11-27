// Package leaderbridge 提供只含平台动作的 MCP stdio 门面；业务与鉴权始终留在 Go 服务端。
package leaderbridge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func schema(props map[string]any, required ...string) map[string]any {
	if required == nil {
		required = []string{}
	}
	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}

var Tools = []Tool{
	{"send_user_message", "向当前用户会话发送一条已持久化消息；一轮可多次调用。仅发送真实进度、结果或通知，不得宣称尚未发生的操作。", schema(map[string]any{
		"content":         map[string]any{"type": "string"},
		"message_type":    map[string]any{"type": "string", "enum": []string{"progress", "result", "notification"}},
		"related_task_id": map[string]any{"type": "integer"},
	}, "content", "message_type")},
	{"tool_details", "按需获取一个平台动作的参数与边界。", schema(map[string]any{"name": map[string]any{"type": "string"}}, "name")},
	{"task_status", "查询任务真实状态；指定 task_id 时按需返回 Worker 完整结果，并明确成功、失败、取消、暂停及大型结果截断；省略编号时列出近期任务。", schema(map[string]any{"task_id": map[string]any{"type": "integer"}})},
	{"estimate_duration", "根据岗位和任务估算执行分钟数。", schema(map[string]any{"task": map[string]any{"type": "string"}, "role": map[string]any{"type": "string"}, "project": map[string]any{"type": "string"}}, "task")},
	{"dispatch_task", "派发给 Atolla 平台数字员工。agent_id=0 表示平台自动匹配；指定员工须先用 agent_info 查询真实 ID。direction 仅在用户原话明确前端/后端时填写 frontend/backend，不得编造；未提供则省略。", schema(map[string]any{"task": map[string]any{"type": "string"}, "agent_id": map[string]any{"type": "integer"}, "project": map[string]any{"type": "string"}, "direction": map[string]any{"type": "string"}, "path": map[string]any{"type": "string"}}, "task")},
	{"queue_action", "查询队列时可省略 agent_id 获取全局活跃任务；指定数字人须使用 agent_info 返回的真实 ID。调整、打断或清理队列须确认。", schema(map[string]any{"action": map[string]any{"type": "string"}, "agent_id": map[string]any{"type": "integer"}, "task_id": map[string]any{"type": "integer"}}, "action")},
	{"agent_info", "读取数字人的岗位、目录和可用状态。", schema(map[string]any{"agent_id": map[string]any{"type": "integer"}})},
	{"agent_manage", "创建、删除数字人或改提示词；删除须确认。", schema(map[string]any{"action": map[string]any{"type": "string"}, "agent_id": map[string]any{"type": "integer"}, "name": map[string]any{"type": "string"}, "role": map[string]any{"type": "string"}, "engine": map[string]any{"type": "string"}, "prompt": map[string]any{"type": "string"}}, "action")},
}

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// RunStdio 不拥有数据库，也不读取其它 Agent 文件；只向本轮 loopback 端口转发白名单调用。
func RunStdio(in io.Reader, out io.Writer, addr, token string) error {
	if addr == "" || token == "" {
		return fmt.Errorf("leader capability missing")
	}
	client := &http.Client{Timeout: 35 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	}}}
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	w := bufio.NewWriter(out)
	for scanner.Scan() {
		var r request
		if json.Unmarshal(scanner.Bytes(), &r) != nil || r.Method == "" {
			continue
		}
		if len(r.ID) == 0 { // notifications/initialized 不需要回执。
			continue
		}
		result := map[string]any{}
		switch r.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "atolla-leader", "version": "1.0"}}
		case "ping":
		case "tools/list":
			result = map[string]any{"tools": Tools}
		case "tools/call":
			var p struct {
				Name string          `json:"name"`
				Args json.RawMessage `json:"arguments"`
			}
			if json.Unmarshal(r.Params, &p) != nil || !KnownTool(p.Name) {
				result = content("unknown tool", true)
				break
			}
			body, _ := json.Marshal(map[string]any{"name": p.Name, "arguments": json.RawMessage(p.Args)})
			req, _ := http.NewRequest(http.MethodPost, "http://leader.invalid/call", bytes.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			resp, err := client.Do(req)
			if err != nil {
				result = content("tool bridge unavailable", true)
				break
			}
			data, e := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
			resp.Body.Close()
			if e != nil {
				result = content("tool bridge read failed", true)
			} else {
				result = content(strings.TrimSpace(string(data)), resp.StatusCode != http.StatusOK)
			}
		default:
			response, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": r.ID, "error": map[string]any{"code": -32601, "message": "method not found"}})
			fmt.Fprintln(w, string(response))
			if err := w.Flush(); err != nil {
				return err
			}
			continue
		}
		response, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": r.ID, "result": result})
		fmt.Fprintln(w, string(response))
		if err := w.Flush(); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func content(text string, bad bool) map[string]any {
	return map[string]any{"content": []map[string]string{{"type": "text", "text": text}}, "isError": bad}
}

func KnownTool(name string) bool {
	// 旧 thread 可能仍记得 reply_user；仅保留服务端兼容入口，不再向新回合公开。
	if name == "reply_user" {
		return true
	}
	for _, t := range Tools {
		if t.Name == name {
			return true
		}
	}
	return false
}

func Main() error {
	return RunStdio(os.Stdin, os.Stdout, os.Getenv("ATOLLA_LEADER_ADDR"), os.Getenv("ATOLLA_LEADER_TOKEN"))
}
