package handler

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"atolla/server/internal/store"
)

func TestAdminLegacyMemoryDeleteOnlyRemovesUnclaimedBooks(t *testing.T) {
	router, st, token := newManagedAgentAPITest(t)
	ctx := context.Background()

	readyID, err := st.InsertLegacyMemory(ctx, &store.LegacyMemory{
		AgentName: "可删除员工", Sections: []string{store.LegacySecProfile}, BodyMarkdown: "正文", Status: "ready",
	})
	if err != nil {
		t.Fatalf("insert ready memory: %v", err)
	}
	requestDelete := func(id int64) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodDelete, "/api/admin/legacy-memories/"+strconv.FormatInt(id, 10), bytes.NewReader(nil))
		req.Header.Set("Authorization", "Bearer "+token)
		router.ServeHTTP(w, req)
		return w
	}

	if w := requestDelete(readyID); w.Code != http.StatusOK {
		t.Fatalf("delete ready status=%d body=%s", w.Code, w.Body.String())
	}

	claimedID, err := st.InsertLegacyMemory(ctx, &store.LegacyMemory{
		AgentName: "已认领员工", Sections: []string{store.LegacySecProfile}, BodyMarkdown: "正文", Status: "ready",
	})
	if err != nil {
		t.Fatalf("insert claimed memory: %v", err)
	}
	if _, err := st.SQLDB().ExecContext(ctx, `UPDATE legacy_memories SET status='claimed', claimed_by_agent_id=? WHERE id=?`, 42, claimedID); err != nil {
		t.Fatalf("mark claimed: %v", err)
	}
	if w := requestDelete(claimedID); w.Code != http.StatusConflict {
		t.Fatalf("delete claimed status=%d body=%s, want 409", w.Code, w.Body.String())
	}
}
