package handler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"atolla/server/internal/store"
)

func TestAdminLeaderConfirmationRoutes(t *testing.T) {
	router, st, token := newManagedAgentAPITest(t)
	ctx := t.Context()
	leader, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex"})
	worker, _ := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Worker", Engine: "codex"})
	if err := st.SetLeaderAgentID(ctx, 0, leader); err != nil {
		t.Fatal(err)
	}
	conv, err := st.CreateAndActivateAgentConversation(ctx, leader, "领导会话")
	if err != nil {
		t.Fatal(err)
	}
	messageID, err := st.InsertMessage(ctx, &store.Message{ConversationID: conv.ID, Role: "user", Content: "清空待做任务"})
	if err != nil {
		t.Fatal(err)
	}
	card := store.LeaderActionRequest{ID: "route-card", MessageID: messageID, ConversationID: conv.ID, LeaderID: leader, Actor: "admin", Action: "clear_queue", Payload: fmt.Sprintf(`{"agent_id":%d,"queue_ids":[]}`, worker), Summary: "清空待做？", Status: "pending", ExpiresAt: time.Now().Add(5 * time.Minute)}
	// 使用登录账号名称，而非客户端指定 actor。
	var me map[string]string
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	router.ServeHTTP(w, req)
	if err := json.Unmarshal(w.Body.Bytes(), &me); err != nil {
		t.Fatal(err)
	}
	card.Actor = me["username"]
	if err := st.CreateLeaderAction(ctx, card); err != nil {
		t.Fatal(err)
	}
	get := func(auth bool) int {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/admin/leader/confirmations/route-card", nil)
		if auth {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		router.ServeHTTP(w, req)
		return w.Code
	}
	if got := get(false); got != http.StatusUnauthorized {
		t.Fatalf("unauthorized %d", got)
	}
	if got := get(true); got != http.StatusOK {
		t.Fatalf("get %d", got)
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/admin/leader/confirmations/route-card/decision", bytes.NewBufferString(`{"decision":"reject"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("reject %d %s", w.Code, w.Body.String())
	}
}

func TestAdminLeaderRequestProgressIsOwnerScoped(t *testing.T) {
	router, st, token := newManagedAgentAPITest(t)
	ctx := t.Context()
	leader, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Leader", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	conv, err := st.CreateAndActivateAgentConversation(ctx, leader, "对话")
	if err != nil {
		t.Fatal(err)
	}
	me := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	router.ServeHTTP(me, req)
	var user map[string]string
	if err := json.Unmarshal(me.Body.Bytes(), &user); err != nil {
		t.Fatal(err)
	}
	r := &store.LeaderChatRequest{ID: "owner-progress", LeaderID: leader, ConversationID: conv.ID, Actor: user["username"], Question: "任务", Attachments: "null"}
	if _, err := st.BeginLeaderChatRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	get := func(id string, auth bool) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/admin/leader/requests/"+id, nil)
		if auth {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		router.ServeHTTP(w, req)
		return w
	}
	if got := get(r.ID, false); got.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", got.Code)
	}
	if got := get("unknown", true); got.Code != http.StatusNotFound {
		t.Fatalf("unknown: %d", got.Code)
	}
	got := get(r.ID, true)
	if got.Code != http.StatusOK || !bytes.Contains(got.Body.Bytes(), []byte(`"reply_status":"pending"`)) || !bytes.Contains(got.Body.Bytes(), []byte(`"request_id":"owner-progress"`)) {
		t.Fatalf("progress: %d %s", got.Code, got.Body.String())
	}
	debug := get(r.ID+"?diagnostics=1", true)
	if debug.Code != http.StatusOK || !bytes.Contains(debug.Body.Bytes(), []byte(`"current_node":"等待模型回应"`)) {
		t.Fatalf("diagnostics: %d %s", debug.Code, debug.Body.String())
	}
	if unauthorized := get(r.ID+"?diagnostics=1", false); unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous diagnostics: %d", unauthorized.Code)
	}
}
