package remotebridge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"atolla/server/internal/store"
)

func newAvatarSyncTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "bridge.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.SQLDB().Close() })
	return st
}

func seedAvatarSyncTest(t *testing.T, st *store.Store, root string) (string, int64) {
	t.Helper()
	packID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	checksums := map[string]string{}
	dir := filepath.Join(root, packID, "1")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"manifest.json", "preview.png", "sprite@16.png", "sprite@32.png", "sprite@48.png"} {
		checksums[name] = "sum-" + name
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := json.Marshal(checksums)
	if err := st.CreateAvatarPack(context.Background(), store.AvatarPack{PackID: packID, Name: "同步头像"}, store.AvatarPackVersion{PackID: packID, Version: 1, PackageChecksum: "package-sum", FileChecksumsJSON: string(raw), StoragePath: filepath.Join(packID, "1")}); err != nil {
		t.Fatal(err)
	}
	version := 1
	agentID, err := st.CreateManagedAgent(context.Background(), store.ManagedAgentInput{Name: "A", Engine: "codex", AvatarPackID: &packID, AvatarPackVersion: &version, JellyColor: stringPtr("blue")})
	if err != nil {
		t.Fatal(err)
	}
	return packID, agentID
}

func stringPtr(value string) *string { return &value }

func TestAvatarPackUploadsBeforeAgentMirror(t *testing.T) {
	st := newAvatarSyncTestStore(t)
	root := t.TempDir()
	packID, _ := seedAvatarSyncTest(t, st, root)
	var mu sync.Mutex
	order := []string{}
	var mirror map[string]any
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodPut:
			order = append(order, "upload")
			if err := r.ParseMultipartForm(20 << 20); err != nil || len(r.MultipartForm.File["files"]) != 5 {
				t.Errorf("multipart err=%v files=%d", err, len(r.MultipartForm.File["files"]))
			}
		case r.URL.Path == "/api/device/snapshot/agents":
			order = append(order, "mirror")
			var body struct {
				Agents []map[string]any `json:"agents"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mirror = body.Agents[0]["payload"].(map[string]any)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer relay.Close()
	ec := &ExecContext{Context: context.Background(), Store: st, Client: &RelayClient{BaseURL: relay.URL, InstanceID: "i", Password: "p"}, AvatarPackRoot: root}
	if _, err := handleSyncAgents(ec); err != nil {
		t.Fatal(err)
	}
	if len(order) != 2 || order[0] != "upload" || order[1] != "mirror" {
		t.Fatalf("order=%v", order)
	}
	if mirror["avatar_pack_id"] != packID || mirror["avatar_pack_checksum"] != "package-sum" {
		t.Fatalf("mirror=%+v", mirror)
	}
	packs, _ := st.ListAvatarPacks(context.Background())
	if len(packs) != 1 || packs[0].SyncStatus != store.AvatarPackSyncSynced {
		t.Fatalf("packs=%+v", packs)
	}
}

func TestAvatarPackUploadFailureKeepsFallbackMirror(t *testing.T) {
	st := newAvatarSyncTestStore(t)
	root := t.TempDir()
	_, _ = seedAvatarSyncTest(t, st, root)
	var mirror map[string]any
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			http.Error(w, `{"error":"upload failed"}`, http.StatusBadGateway)
			return
		}
		var body struct {
			Agents []map[string]any `json:"agents"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mirror = body.Agents[0]["payload"].(map[string]any)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer relay.Close()
	ec := &ExecContext{Context: context.Background(), Store: st, Client: &RelayClient{BaseURL: relay.URL}, AvatarPackRoot: root}
	if _, err := handleSyncAgents(ec); err != nil {
		t.Fatal(err)
	}
	if _, exists := mirror["avatar_pack_id"]; exists || mirror["jelly_color"] != "blue" {
		t.Fatalf("失败时必须只发布回退头像: %+v", mirror)
	}
	packs, _ := st.ListAvatarPacks(context.Background())
	if packs[0].SyncStatus != store.AvatarPackSyncError {
		t.Fatalf("packs=%+v", packs)
	}
}

func TestAvatarPackTombstoneRetriesAfterRelayRecovers(t *testing.T) {
	st := newAvatarSyncTestStore(t)
	ctx := context.Background()
	packID := "dddddddd-dddd-4ddd-8ddd-dddddddddddd"
	if err := st.CreateAvatarPack(ctx, store.AvatarPack{PackID: packID, Name: "待删除"}, store.AvatarPackVersion{PackID: packID, Version: 1, PackageChecksum: "delete-sum"}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteUnreferencedAvatarPack(ctx, packID); err != nil {
		t.Fatal(err)
	}
	requests := 0
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if requests == 1 {
			http.Error(w, `{"error":"offline"}`, http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer relay.Close()
	ec := &ExecContext{Context: ctx, Store: st, Client: &RelayClient{BaseURL: relay.URL}}
	if err := SyncPendingAvatarPacks(ec); err != nil {
		t.Fatal(err)
	}
	pending, err := st.ListPendingAvatarPackTombstones(ctx)
	if err != nil || len(pending) != 1 || pending[0].SyncStatus != store.AvatarPackSyncError {
		t.Fatalf("first pending=%+v err=%v", pending, err)
	}
	if err := SyncPendingAvatarPacks(ec); err != nil {
		t.Fatal(err)
	}
	pending, err = st.ListPendingAvatarPackTombstones(ctx)
	if err != nil || len(pending) != 0 || requests != 2 {
		t.Fatalf("pending=%+v requests=%d err=%v", pending, requests, err)
	}
}

func TestAvatarPackSyncUploadsOldAndNewImmutableVersions(t *testing.T) {
	st := newAvatarSyncTestStore(t)
	root := t.TempDir()
	packID, _ := seedAvatarSyncTest(t, st, root)
	checksums := map[string]string{}
	dir := filepath.Join(root, packID, "2")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"manifest.json", "preview.png", "sprite@16.png", "sprite@32.png", "sprite@48.png"} {
		checksums[name] = "v2-" + name
		if err := os.WriteFile(filepath.Join(dir, name), []byte("v2-"+name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := json.Marshal(checksums)
	if err := st.AddAvatarPackVersion(context.Background(), store.AvatarPackVersion{PackID: packID, Version: 2, PackageChecksum: "package-sum-v2", FileChecksumsJSON: string(raw), StoragePath: filepath.Join(packID, "2")}, 1, false); err != nil {
		t.Fatal(err)
	}
	var uploaded []string
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			uploaded = append(uploaded, r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer relay.Close()
	ec := &ExecContext{Context: context.Background(), Store: st, Client: &RelayClient{BaseURL: relay.URL}, AvatarPackRoot: root}
	if err := SyncPendingAvatarPacks(ec); err != nil {
		t.Fatal(err)
	}
	if len(uploaded) != 2 || uploaded[0] == uploaded[1] {
		t.Fatalf("uploaded=%v", uploaded)
	}
}
