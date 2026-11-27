package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"atolla/server/internal/store"
)

func TestAdminLeaderAgentUniqueAndCompareAndSwap(t *testing.T) {
	router, st, token := newManagedAgentAPITest(t)
	first, err := st.CreateManagedAgent(t.Context(), store.ManagedAgentInput{Name: "前端", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.CreateManagedAgent(t.Context(), store.ManagedAgentInput{Name: "后端", Engine: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	put := func(next, expected int64) int {
		t.Helper()
		payload, _ := json.Marshal(map[string]int64{"agent_id": next, "expected_agent_id": expected})
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/admin/leader-agent", bytes.NewReader(payload))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)
		return w.Code
	}
	if code := put(first, 0); code != http.StatusOK {
		t.Fatalf("first designation: %d", code)
	}
	if code := put(second, 0); code != http.StatusConflict {
		t.Fatalf("stale replacement: %d", code)
	}
	if code := put(second, first); code != http.StatusOK {
		t.Fatalf("confirmed replacement: %d", code)
	}
	if got, err := st.GetLeaderAgentID(t.Context()); err != nil || got != second {
		t.Fatalf("leader=%d, err=%v", got, err)
	}
	if err := st.DeleteManagedAgent(t.Context(), second); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetLeaderAgentID(t.Context()); err != nil || got != 0 {
		t.Fatalf("leader after dismissal=%d, err=%v", got, err)
	}
}

func TestAdminLeaderAgentRejectsMissingAndUnauthorized(t *testing.T) {
	router, _, token := newManagedAgentAPITest(t)
	payload := []byte(`{"agent_id":99999,"expected_agent_id":0}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/admin/leader-agent", bytes.NewReader(payload))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing agent: %d", w.Code)
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/admin/leader-agent", nil)
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized: %d", w.Code)
	}
}
