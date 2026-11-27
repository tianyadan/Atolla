package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestSiriAgentSettingsRoundTrip(t *testing.T) {
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "siri.db"))
	if err != nil {
		t.Fatalf("NewWithDriver: %v", err)
	}
	ctx := context.Background()
	agentID, err := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "Siri 助理", Engine: "codex"})
	if err != nil {
		t.Fatalf("CreateManagedAgent: %v", err)
	}
	if err := st.SetSiriDefaultAgent(ctx, agentID); err != nil {
		t.Fatalf("SetSiriDefaultAgent: %v", err)
	}

	settings, err := st.GetSiriAgentSettings(ctx)
	if err != nil {
		t.Fatalf("GetSiriAgentSettings: %v", err)
	}
	if settings.AgentID != agentID || settings.ConversationID != 0 {
		t.Fatalf("settings=%+v", settings)
	}

	convID, err := st.EnsureSiriConversation(ctx, agentID)
	if err != nil {
		t.Fatalf("EnsureSiriConversation: %v", err)
	}
	settings, err = st.GetSiriAgentSettings(ctx)
	if err != nil {
		t.Fatalf("GetSiriAgentSettings after conversation: %v", err)
	}
	if convID <= 0 || settings.ConversationID != convID {
		t.Fatalf("convID=%d settings=%+v", convID, settings)
	}

	if err := st.SetSiriDefaultAgent(ctx, 0); err != nil {
		t.Fatalf("clear Siri default: %v", err)
	}
	settings, err = st.GetSiriAgentSettings(ctx)
	if err != nil {
		t.Fatalf("GetSiriAgentSettings after clear: %v", err)
	}
	if settings.AgentID != 0 || settings.ConversationID != 0 {
		t.Fatalf("cleared settings=%+v", settings)
	}
}

func TestMigrateReceptionistToSiriSettings(t *testing.T) {
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "legacy-siri.db"))
	if err != nil {
		t.Fatalf("NewWithDriver: %v", err)
	}
	ctx := context.Background()
	agentID, err := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "原前台", Engine: "claude"})
	if err != nil {
		t.Fatalf("CreateManagedAgent: %v", err)
	}
	if _, err := st.db.ExecContext(ctx, `ALTER TABLE managed_agents ADD COLUMN is_receptionist INTEGER NOT NULL DEFAULT 0`); err != nil {
		t.Fatalf("add legacy receptionist column: %v", err)
	}
	if _, err := st.db.ExecContext(ctx, `UPDATE managed_agents SET is_receptionist=1 WHERE id=?`, agentID); err != nil {
		t.Fatalf("mark legacy receptionist: %v", err)
	}
	if _, err := st.db.ExecContext(ctx, `ALTER TABLE conversations ADD COLUMN visitor_id INTEGER NULL`); err != nil {
		t.Fatalf("add legacy visitor column: %v", err)
	}
	if _, err := st.db.ExecContext(ctx, `CREATE TABLE visitors (id INTEGER PRIMARY KEY AUTOINCREMENT, public_id VARCHAR(64))`); err != nil {
		t.Fatalf("create legacy visitors: %v", err)
	}

	if err := st.EnsureSiriAgentSettingsSchema(ctx); err != nil {
		t.Fatalf("EnsureSiriAgentSettingsSchema: %v", err)
	}
	settings, err := st.GetSiriAgentSettings(ctx)
	if err != nil {
		t.Fatalf("GetSiriAgentSettings: %v", err)
	}
	if settings.AgentID != agentID {
		t.Fatalf("agentID=%d want=%d", settings.AgentID, agentID)
	}
	if ok, _ := st.hasColumn(ctx, "managed_agents", "is_receptionist"); ok {
		t.Fatal("is_receptionist should be removed")
	}
	if ok, _ := st.hasColumn(ctx, "conversations", "visitor_id"); ok {
		t.Fatal("visitor_id should be removed")
	}
	if ok, _ := st.hasTable(ctx, "visitors"); ok {
		t.Fatal("visitors table should be removed")
	}
}
