package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func newAvatarPackTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := NewWithDriver(DriverSQLite, filepath.Join(t.TempDir(), "avatar-pack.db"))
	if err != nil {
		t.Fatalf("NewWithDriver: %v", err)
	}
	t.Cleanup(func() { _ = st.SQLDB().Close() })
	return st
}

func TestAvatarPackCRUDAndDuplicateChecksum(t *testing.T) {
	st := newAvatarPackTestStore(t)
	ctx := context.Background()
	pack := AvatarPack{PackID: "11111111-1111-4111-8111-111111111111", Name: "机械水母", Author: "tester", License: "personal-use", SyncStatus: AvatarPackSyncPending}
	version := AvatarPackVersion{PackID: pack.PackID, Version: 1, SourceVersion: "1.0.0", PackageChecksum: "sum-a", FileChecksumsJSON: `{"sprite@48.png":"file-a"}`, FrameSize: 48, StoragePath: "111/1", SizeBytes: 123}
	if err := st.CreateAvatarPack(ctx, pack, version); err != nil {
		t.Fatalf("CreateAvatarPack: %v", err)
	}
	got, err := st.GetAvatarPackVersion(ctx, pack.PackID, 1)
	if err != nil || got == nil || got.PackageChecksum != "sum-a" {
		t.Fatalf("GetAvatarPackVersion got=%+v err=%v", got, err)
	}
	if err := st.CreateAvatarPack(ctx, AvatarPack{PackID: "22222222-2222-4222-8222-222222222222", Name: "dup"}, AvatarPackVersion{PackID: "22222222-2222-4222-8222-222222222222", Version: 1, PackageChecksum: "sum-a"}); !errors.Is(err, ErrAvatarPackDuplicate) {
		t.Fatalf("duplicate err=%v want ErrAvatarPackDuplicate", err)
	}
	if err := st.UpdateAvatarPackMetadata(ctx, pack.PackID, "新名称", "新作者", "MIT"); err != nil {
		t.Fatalf("UpdateAvatarPackMetadata: %v", err)
	}
	if err := st.MarkAvatarPackSyncState(ctx, pack.PackID, AvatarPackSyncSynced, ""); err != nil {
		t.Fatalf("MarkAvatarPackSyncState: %v", err)
	}
	items, err := st.ListAvatarPacks(ctx)
	if err != nil || len(items) != 1 || items[0].Name != "新名称" || items[0].SyncStatus != AvatarPackSyncSynced {
		t.Fatalf("ListAvatarPacks items=%+v err=%v", items, err)
	}
}

func TestAvatarPackDeleteProtectsManagedAgentReference(t *testing.T) {
	st := newAvatarPackTestStore(t)
	ctx := context.Background()
	packID := "33333333-3333-4333-8333-333333333333"
	if err := st.CreateAvatarPack(ctx, AvatarPack{PackID: packID, Name: "被引用"}, AvatarPackVersion{PackID: packID, Version: 1, PackageChecksum: "sum-b"}); err != nil {
		t.Fatalf("CreateAvatarPack: %v", err)
	}
	agentID, err := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "A", Engine: "codex", AvatarPackID: &packID, AvatarPackVersion: intPtr(1)})
	if err != nil {
		t.Fatalf("CreateManagedAgent: %v", err)
	}
	agent, err := st.GetManagedAgent(ctx, agentID)
	if err != nil || agent == nil || agent.AvatarPackID != packID || agent.AvatarPackVersion != 1 {
		t.Fatalf("agent=%+v err=%v", agent, err)
	}
	if err := st.DeleteUnreferencedAvatarPack(ctx, packID); !errors.Is(err, ErrAvatarPackInUse) {
		t.Fatalf("delete referenced err=%v", err)
	}
	if err := st.SetManagedAgentAvatarPack(ctx, agentID, "", 0); err != nil {
		t.Fatalf("clear ref: %v", err)
	}
	if err := st.DeleteUnreferencedAvatarPack(ctx, packID); err != nil {
		t.Fatalf("delete unreferenced: %v", err)
	}
	items, err := st.ListAvatarPacks(ctx)
	if err != nil || len(items) != 0 {
		t.Fatalf("items=%+v err=%v", items, err)
	}
	tombstones, err := st.ListPendingAvatarPackTombstones(ctx)
	if err != nil || len(tombstones) != 1 || tombstones[0].PackID != packID {
		t.Fatalf("tombstones=%+v err=%v", tombstones, err)
	}
	if err := st.MarkAvatarPackTombstoneSyncState(ctx, packID, AvatarPackSyncSynced, ""); err != nil {
		t.Fatal(err)
	}
	tombstones, err = st.ListPendingAvatarPackTombstones(ctx)
	if err != nil || len(tombstones) != 0 {
		t.Fatalf("synced tombstone should leave pending queue: %+v err=%v", tombstones, err)
	}
}

func TestAddAvatarPackVersionKeepsOldVersionAndUpgradesMatchingAgents(t *testing.T) {
	st := newAvatarPackTestStore(t)
	ctx := context.Background()
	packID := "44444444-4444-4444-8444-444444444444"
	if err := st.CreateAvatarPack(ctx, AvatarPack{PackID: packID, Name: "可替换头像", SyncStatus: AvatarPackSyncSynced}, AvatarPackVersion{PackID: packID, Version: 1, PackageChecksum: "sum-v1"}); err != nil {
		t.Fatal(err)
	}
	v1 := 1
	agentID, err := st.CreateManagedAgent(ctx, ManagedAgentInput{Name: "A", Engine: "codex", AvatarPackID: &packID, AvatarPackVersion: &v1})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddAvatarPackVersion(ctx, AvatarPackVersion{PackID: packID, Version: 2, SourceVersion: "2.0.0", PackageChecksum: "sum-v2", StoragePath: packID + "/2"}, 1, true); err != nil {
		t.Fatalf("AddAvatarPackVersion: %v", err)
	}
	if old, _ := st.GetAvatarPackVersion(ctx, packID, 1); old == nil {
		t.Fatal("旧版本不应被覆盖")
	}
	agent, err := st.GetManagedAgent(ctx, agentID)
	if err != nil || agent == nil || agent.AvatarPackVersion != 2 {
		t.Fatalf("agent=%+v err=%v", agent, err)
	}
	pack, err := st.GetAvatarPack(ctx, packID)
	if err != nil || pack == nil || pack.SyncStatus != AvatarPackSyncPending {
		t.Fatalf("pack=%+v err=%v", pack, err)
	}
	if err := st.AddAvatarPackVersion(ctx, AvatarPackVersion{PackID: packID, Version: 3, PackageChecksum: "sum-v3", StoragePath: packID + "/3"}, 1, true); err == nil {
		t.Fatal("过期 previousVersion 必须拒绝")
	}
	if err := st.SetManagedAgentAvatarPack(ctx, agentID, packID, 1); err != nil {
		t.Fatal(err)
	}
	if err := st.AddAvatarPackVersion(ctx, AvatarPackVersion{PackID: packID, Version: 3, PackageChecksum: "sum-v3", StoragePath: packID + "/3"}, 2, true); err != nil {
		t.Fatal(err)
	}
	agent, err = st.GetManagedAgent(ctx, agentID)
	if err != nil || agent == nil || agent.AvatarPackVersion != 3 {
		t.Fatalf("选择升级时应覆盖该素材包的全部旧版本引用: agent=%+v err=%v", agent, err)
	}
}

func intPtr(v int) *int { return &v }
