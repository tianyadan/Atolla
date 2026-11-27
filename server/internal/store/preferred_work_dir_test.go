package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestPreferredWorkDirIsIndependentOfWorkspacePolicy(t *testing.T) {
	ctx := context.Background()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "preferred.db"))
	if err != nil {
		t.Fatal(err)
	}
	preferred, bound, role := "/work/project/frontend/../web", "/restricted", "前端"
	id, err := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "worker", Engine: "codex", JobRole: &role, PreferredWorkDir: &preferred, WorkspacePath: &bound})
	if err != nil {
		t.Fatal(err)
	}
	a, err := st.GetManagedAgent(ctx, id)
	if err != nil || a == nil || a.PreferredWorkDir != "/work/project/web" || a.WorkspacePath != bound {
		t.Fatalf("agent=%+v err=%v", a, err)
	}
	changed := "/work/another"
	if err := st.UpdateManagedAgent(ctx, id, ManagedAgentInput{PreferredWorkDir: &changed}); err != nil {
		t.Fatal(err)
	}
	a, err = st.GetManagedAgent(ctx, id)
	if err != nil || a.PreferredWorkDir != changed || a.WorkspacePath != bound {
		t.Fatalf("updated=%+v err=%v", a, err)
	}
	cloned, err := st.InsertClonedManagedAgent(ctx, *a)
	if err != nil {
		t.Fatal(err)
	}
	copy, err := st.GetManagedAgent(ctx, cloned)
	if err != nil || copy.PreferredWorkDir != changed {
		t.Fatalf("clone=%+v err=%v", copy, err)
	}
	invalid := "relative/path"
	if err := st.UpdateManagedAgent(ctx, id, ManagedAgentInput{PreferredWorkDir: &invalid}); err == nil {
		t.Fatal("accepted relative path")
	}
}
