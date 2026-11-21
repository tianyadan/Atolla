package handler

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAdminFileOpenersRejectsUnknownApplication(t *testing.T) {
	router, _, token := newManagedAgentAPITest(t)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/admin/file-openers", bytes.NewBufferString(`{"app_id":"terminal"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}
