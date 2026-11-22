package store

import (
	"context"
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
