package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestFileOpenerSettingDefaultsAndPersists(t *testing.T) {
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "file-opener.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.SQLDB().Close() })
	ctx := context.Background()

	got, err := st.GetFileOpener(ctx)
	if err != nil || got != "system" {
		t.Fatalf("default opener=%q err=%v", got, err)
	}
	if err := st.SaveFileOpener(ctx, "cursor"); err != nil {
		t.Fatalf("save opener: %v", err)
	}
	got, err = st.GetFileOpener(ctx)
	if err != nil || got != "cursor" {
		t.Fatalf("saved opener=%q err=%v", got, err)
	}
}
