package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"atolla/server/internal/store"
)

func TestAdminSiriAgentSettings(t *testing.T) {
	router, st, token := newManagedAgentAPITest(t)
	ctx := t.Context()
	agentID, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "Siri 助理", Engine: "codex"})
	if err != nil {
		t.Fatalf("CreateManagedAgent: %v", err)
	}

	body, _ := json.Marshal(map[string]int64{"agent_id": agentID})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/admin/siri-agent", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT status=%d body=%s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/admin/siri-agent", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET status=%d body=%s", w.Code, w.Body.String())
	}
	var settings store.SiriAgentSettings
	if err := json.Unmarshal(w.Body.Bytes(), &settings); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	if settings.AgentID != agentID {
		t.Fatalf("agent_id=%d want=%d", settings.AgentID, agentID)
	}
}

func TestPublicReceptionistRoutesRemoved(t *testing.T) {
	router, _, _ := newManagedAgentAPITest(t)
	for _, route := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/public/receptionist"},
		{http.MethodGet, "/api/public/visitor/me"},
		{http.MethodPost, "/api/public/ask"},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(route.method, route.path, nil))
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s %s status=%d want=404", route.method, route.path, w.Code)
		}
	}
}
