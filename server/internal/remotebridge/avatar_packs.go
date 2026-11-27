package remotebridge

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"atolla/server/internal/store"
)

func avatarPackRoot(override string) string {
	if strings.TrimSpace(override) != "" {
		return override
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".atolla", "avatar-packs")
	}
	return filepath.Join(home, ".atolla", "avatar-packs")
}

// SyncPendingAvatarPacks 保证素材先于员工引用进入中继。
func SyncPendingAvatarPacks(ec *ExecContext) error {
	if ec == nil || ec.Store == nil || ec.Client == nil {
		return nil
	}
	// 本机离线删除时先持久化墓碑；连接恢复后在常规快照周期内补发。
	tombstones, err := ec.Store.ListPendingAvatarPackTombstones(ec.Context)
	if err != nil {
		return err
	}
	for _, tombstone := range tombstones {
		if err := ec.Client.DeleteAvatarPack(ec.Context, tombstone.PackID); err != nil {
			_ = ec.Store.MarkAvatarPackTombstoneSyncState(ec.Context, tombstone.PackID, store.AvatarPackSyncError, err.Error())
			continue
		}
		if err := ec.Store.MarkAvatarPackTombstoneSyncState(ec.Context, tombstone.PackID, store.AvatarPackSyncSynced, ""); err != nil {
			return err
		}
	}
	packs, err := ec.Store.ListAvatarPacks(ec.Context)
	if err != nil {
		return err
	}
	for _, pack := range packs {
		if pack.SyncStatus == store.AvatarPackSyncSynced {
			continue
		}
		if err := syncAvatarPack(ec.Context, ec.Store, ec.Client, avatarPackRoot(ec.AvatarPackRoot), pack.PackID); err != nil {
			_ = ec.Store.MarkAvatarPackSyncState(ec.Context, pack.PackID, store.AvatarPackSyncError, err.Error())
			// 单个素材失败不阻断 jelly_color 镜像，远程端仍保持可用。
			continue
		}
	}
	return nil
}

func syncAvatarPack(ctx context.Context, st *store.Store, client *RelayClient, root, packID string) error {
	if err := st.MarkAvatarPackSyncState(ctx, packID, store.AvatarPackSyncing, ""); err != nil {
		return err
	}
	versions, err := st.ListAvatarPackVersions(ctx, packID)
	if err != nil || len(versions) == 0 {
		return fmt.Errorf("avatar pack version missing: %w", err)
	}
	// 逐版本幂等上传，确保选择“不升级员工”后旧引用仍可在远程读取。
	for _, version := range versions {
		var checksums map[string]string
		if err := json.Unmarshal([]byte(version.FileChecksumsJSON), &checksums); err != nil {
			return fmt.Errorf("invalid avatar checksums for version %d: %w", version.Version, err)
		}
		files := make(map[string]string, 5)
		for _, name := range []string{"manifest.json", "preview.png", "sprite@16.png", "sprite@32.png", "sprite@48.png"} {
			files[name] = filepath.Join(root, version.StoragePath, name)
		}
		if err := client.PutAvatarPackVersion(ctx, AvatarPackUpload{PackID: packID, Version: version.Version, PackageChecksum: version.PackageChecksum, FileChecksums: checksums, Files: files}); err != nil {
			return err
		}
	}
	return st.MarkAvatarPackSyncState(ctx, packID, store.AvatarPackSyncSynced, "")
}

func applyAvatarPackMirror(ctx context.Context, st *store.Store, agent store.ManagedAgent, payload map[string]any) {
	if agent.AvatarPackID == "" || agent.AvatarPackVersion < 1 {
		return
	}
	packs, err := st.ListAvatarPacks(ctx)
	if err != nil {
		return
	}
	for _, pack := range packs {
		if pack.PackID != agent.AvatarPackID || pack.SyncStatus != store.AvatarPackSyncSynced {
			continue
		}
		version, err := st.GetAvatarPackVersion(ctx, agent.AvatarPackID, agent.AvatarPackVersion)
		if err == nil && version != nil {
			payload["avatar_pack_id"] = agent.AvatarPackID
			payload["avatar_pack_version"] = agent.AvatarPackVersion
			payload["avatar_pack_checksum"] = version.PackageChecksum
		}
		return
	}
}
