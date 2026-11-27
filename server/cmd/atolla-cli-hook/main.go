// atolla-cli-hook 把不同 Agent CLI 的完成 Hook 标准化后送回本机 Atolla。
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"atolla/server/internal/clihooks"
)

func main() {
	provider := flag.String("provider", "", "CLI provider")
	eventName := flag.String("event", "stop", "hook event")
	backend := flag.String("backend", "http://127.0.0.1:8080", "Atolla local backend")
	tokenFile := flag.String("token-file", "", "local token file")
	flag.Parse()

	if !isLoopbackURL(*backend) || strings.TrimSpace(*provider) == "" || strings.TrimSpace(*tokenFile) == "" {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, 1024*1024))
	if err != nil {
		return
	}
	token, err := os.ReadFile(*tokenFile)
	if err != nil || strings.TrimSpace(string(token)) == "" {
		return
	}
	event := normalizeEvent(*provider, *eventName, raw)
	body, err := json.Marshal(event)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(*backend, "/")+"/api/internal/cli-hooks/events", bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	resp, err := http.DefaultClient.Do(req)
	if err == nil {
		_ = resp.Body.Close()
	}
}

func normalizeEvent(provider, eventName string, raw []byte) clihooks.Event {
	var input map[string]interface{}
	_ = json.Unmarshal(raw, &input)
	now := time.Now()
	sessionID := firstString(input, "session_id", "sessionId", "thread_id", "conversation_id")
	cwd := firstString(input, "cwd", "workspace", "workspace_path")
	status := strings.ToLower(firstString(input, "status", "result_status", "outcome"))
	if status != "failed" && status != "error" && status != "cancelled" {
		status = "success"
	} else if status == "error" {
		status = "failed"
	}
	summary := firstString(input, "last_assistant_message", "summary", "result", "message")
	summary = sanitizeSummary(summary)
	duration := firstInt64(input, "duration_ms", "durationMs")
	// 10 秒窗口兼顾 Hook 的短时重试去重，并避免同一会话后续相同短回复被永久误判重复。
	bucket := strconv.FormatInt(now.Unix()/10, 10)
	sum := sha256.Sum256(append([]byte(provider+"\x00"+sessionID+"\x00"+eventName+"\x00"+bucket+"\x00"), raw...))
	return clihooks.Event{
		EventID: provider + ":" + hex.EncodeToString(sum[:16]), Provider: provider,
		Event: "run.completed", SessionID: sessionID, RunID: strings.TrimSpace(os.Getenv("ATOLLA_RUN_ID")),
		CWD: cwd, Status: status, Summary: summary, DurationMS: duration, OccurredAt: now,
		ManagedByAtolla: os.Getenv("ATOLLA_MANAGED_RUN") == "1",
		SchemaVersion:   provider + "-" + strings.ToLower(eventName) + "-v1",
	}
}

func firstString(input map[string]interface{}, keys ...string) string {
	for _, key := range keys {
		if value, ok := input[key]; ok {
			switch v := value.(type) {
			case string:
				if strings.TrimSpace(v) != "" {
					return strings.TrimSpace(v)
				}
			case map[string]interface{}:
				if encoded, err := json.Marshal(v); err == nil {
					return string(encoded)
				}
			}
		}
	}
	return ""
}

func firstInt64(input map[string]interface{}, keys ...string) int64 {
	for _, key := range keys {
		switch value := input[key].(type) {
		case float64:
			return int64(value)
		case string:
			n, _ := strconv.ParseInt(value, 10, 64)
			return n
		}
	}
	return 0
}

func sanitizeSummary(s string) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if len([]rune(s)) > 180 {
		s = string([]rune(s)[:180]) + "…"
	}
	return s
}

func isLoopbackURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "http" {
		return false
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// 保留 filepath 引用，避免将来 token 默认路径改回 Bridge 时遗漏跨平台路径处理。
var _ = filepath.Separator
