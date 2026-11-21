package service

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"atolla/server/internal/store"
)

func newFileOpenerTestService(t *testing.T) *Service {
	t.Helper()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "file-opener.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.SQLDB().Close() })
	return &Service{Store: st, fileOpenerGOOS: "darwin"}
}

func TestFileOpenerOptionsMarkDetectedApps(t *testing.T) {
	svc := newFileOpenerTestService(t)
	svc.fileOpenerAvailable = func(_ context.Context, appName string) bool { return appName == "Cursor" }

	settings, err := svc.GetFileOpenerSettings(context.Background())
	if err != nil {
		t.Fatalf("get settings: %v", err)
	}
	if settings.Selected != "system" || len(settings.Options) != 3 {
		t.Fatalf("settings=%+v", settings)
	}
	if !settings.Options[0].Available || !settings.Options[1].Available || settings.Options[2].Available {
		t.Fatalf("availability=%+v", settings.Options)
	}
}

func TestOpenLocalFileUsesSavedWhitelistedApplication(t *testing.T) {
	svc := newFileOpenerTestService(t)
	filePath := filepath.Join(t.TempDir(), "说明 文档.md")
	if err := os.WriteFile(filePath, []byte("content"), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	if err := svc.Store.SaveFileOpener(context.Background(), "cursor"); err != nil {
		t.Fatalf("save opener: %v", err)
	}
	var command string
	var args []string
	svc.fileOpenerRun = func(_ context.Context, name string, values ...string) error {
		command, args = name, append([]string(nil), values...)
		return nil
	}

	if err := svc.OpenLocalFile(context.Background(), LocalFileOpenRequest{Path: filePath, Line: 18}); err != nil {
		t.Fatalf("open file: %v", err)
	}
	if command != "open" || !reflect.DeepEqual(args, []string{"-a", "Cursor", filePath}) {
		t.Fatalf("command=%q args=%q", command, args)
	}
}

func TestOpenLocalFileRejectsRelativeAndUnknownApplication(t *testing.T) {
	svc := newFileOpenerTestService(t)
	if err := svc.OpenLocalFile(context.Background(), LocalFileOpenRequest{Path: "README.md"}); err == nil {
		t.Fatal("relative path must be rejected")
	}
	if _, err := svc.SaveFileOpenerSettings(context.Background(), "Terminal; touch /tmp/nope"); err == nil {
		t.Fatal("unknown application must be rejected")
	}
}
