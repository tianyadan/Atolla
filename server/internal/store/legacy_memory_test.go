package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestEnsureLegacyMemorySchemaRepairsReadyRowsWithGenerationErrors(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "legacy-memory.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.db.Close() })

	id, err := st.InsertLegacyMemory(ctx, &LegacyMemory{
		AgentName:     "历史员工",
		Sections:      []string{LegacySecProfile},
		BodyMarkdown:  "旧的失败兜底正文",
		Status:        "ready",
		ErrorMessage:  "signal: killed",
		MaterialsJSON: `{}`,
	})
	if err != nil {
		t.Fatalf("insert legacy memory: %v", err)
	}
	if err := st.EnsureLegacyMemorySchema(ctx); err != nil {
		t.Fatalf("repair legacy memory schema: %v", err)
	}
	got, err := st.GetLegacyMemory(ctx, id)
	if err != nil {
		t.Fatalf("get legacy memory: %v", err)
	}
	if got.Status != "failed" {
		t.Fatalf("ready row with generation error should be repaired to failed, got %q", got.Status)
	}
}

func TestDeleteUnclaimedLegacyMemoryRemovesReadyBook(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "delete-ready-memory.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.db.Close() })

	id, err := st.InsertLegacyMemory(ctx, &LegacyMemory{
		AgentName: "待删除员工", Sections: []string{LegacySecProfile}, BodyMarkdown: "正文", Status: "ready",
	})
	if err != nil {
		t.Fatalf("insert legacy memory: %v", err)
	}
	if err := st.DeleteUnclaimedLegacyMemory(ctx, id); err != nil {
		t.Fatalf("delete unclaimed memory: %v", err)
	}
	got, err := st.GetLegacyMemory(ctx, id)
	if err != nil {
		t.Fatalf("get deleted memory: %v", err)
	}
	if got != nil {
		t.Fatalf("deleted memory still exists: %+v", got)
	}
}

func TestDeleteUnclaimedLegacyMemoryRejectsClaimedOrMountedBook(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "protect-claimed-memory.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.db.Close() })

	claimedID, err := st.InsertLegacyMemory(ctx, &LegacyMemory{
		AgentName: "已认领员工", Sections: []string{LegacySecProfile}, BodyMarkdown: "正文", Status: "ready",
	})
	if err != nil {
		t.Fatalf("insert claimed memory: %v", err)
	}
	if _, err := st.db.ExecContext(ctx, `UPDATE legacy_memories SET status='claimed', claimed_by_agent_id=? WHERE id=?`, 42, claimedID); err != nil {
		t.Fatalf("mark memory claimed: %v", err)
	}
	if err := st.DeleteUnclaimedLegacyMemory(ctx, claimedID); !errors.Is(err, ErrLegacyMemoryNotDeletable) {
		t.Fatalf("delete claimed memory error = %v, want ErrLegacyMemoryNotDeletable", err)
	}

	mountedID, err := st.InsertLegacyMemory(ctx, &LegacyMemory{
		AgentName: "异常挂载员工", Sections: []string{LegacySecProfile}, BodyMarkdown: "正文", Status: "ready",
	})
	if err != nil {
		t.Fatalf("insert mounted memory: %v", err)
	}
	agentID, err := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "继承者", Engine: "claude"})
	if err != nil {
		t.Fatalf("create managed agent: %v", err)
	}
	if _, err := st.InsertAgentLegacyMemoryMount(ctx, AgentLegacyMemoryMount{AgentID: agentID, LegacyMemoryID: mountedID}); err != nil {
		t.Fatalf("insert memory mount: %v", err)
	}
	if err := st.DeleteUnclaimedLegacyMemory(ctx, mountedID); !errors.Is(err, ErrLegacyMemoryNotDeletable) {
		t.Fatalf("delete mounted memory error = %v, want ErrLegacyMemoryNotDeletable", err)
	}
}
