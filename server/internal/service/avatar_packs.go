package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"atolla/server/internal/avatarpack"
	"atolla/server/internal/store"
	"github.com/google/uuid"
)

const avatarPackPreviewTTL = 15 * time.Minute

type AvatarPackPreview struct {
	Token           string              `json:"token"`
	Manifest        avatarpack.Manifest `json:"manifest"`
	PackageChecksum string              `json:"package_checksum"`
	FileChecksums   map[string]string   `json:"file_checksums"`
	PreviewDataURL  string              `json:"preview_data_url"`
	Sprite48DataURL string              `json:"sprite48_data_url"`
	ExistingPackID  string              `json:"existing_pack_id,omitempty"`
	TargetPackID    string              `json:"target_pack_id,omitempty"`
	TargetVersion   int                 `json:"target_version,omitempty"`
	UpgradeAgents   bool                `json:"upgrade_agents,omitempty"`
	ExpiresAt       time.Time           `json:"expires_at"`
}

type avatarPackPendingImport struct {
	Build           avatarpack.BuildResult
	ExpiresAt       time.Time
	TargetPackID    string
	PreviousVersion int
	UpgradeAgents   bool
}

type AvatarPackView struct {
	store.AvatarPack
	LatestVersion *store.AvatarPackVersion `json:"latest_version,omitempty"`
}

func (s *Service) avatarPackRoot() string {
	if strings.TrimSpace(s.avatarPackStorageRoot) != "" {
		return s.avatarPackStorageRoot
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(s.Cfg.WorkspaceRoot, ".atolla", "avatar-packs")
	}
	return filepath.Join(home, ".atolla", "avatar-packs")
}

func (s *Service) PrepareAvatarPackImport(ctx context.Context, archive io.ReaderAt, size int64) (AvatarPackPreview, error) {
	return s.prepareAvatarPackImport(ctx, "", 0, false, archive, size)
}

// PrepareAvatarPackReplacement 校验替换素材并预留递增版本，但确认前不改正式文件和数据库。
func (s *Service) PrepareAvatarPackReplacement(ctx context.Context, packID string, archive io.ReaderAt, size int64, upgradeAgents bool) (AvatarPackPreview, error) {
	packID = strings.TrimSpace(packID)
	latest, err := s.Store.LatestAvatarPackVersion(ctx, packID)
	if err != nil {
		return AvatarPackPreview{}, err
	}
	if latest == nil {
		return AvatarPackPreview{}, store.ErrAvatarPackNotFound
	}
	return s.prepareAvatarPackImport(ctx, packID, latest.Version, upgradeAgents, archive, size)
}

func (s *Service) prepareAvatarPackImport(ctx context.Context, targetPackID string, previousVersion int, upgradeAgents bool, archive io.ReaderAt, size int64) (AvatarPackPreview, error) {
	root := s.avatarPackRoot()
	staging := filepath.Join(root, ".staging")
	s.cleanupExpiredAvatarPackPreviews(time.Now(), staging)
	if err := os.MkdirAll(staging, 0o700); err != nil {
		return AvatarPackPreview{}, err
	}
	built, err := avatarpack.ProcessZIP(ctx, archive, size, staging)
	if err != nil {
		return AvatarPackPreview{}, err
	}
	if existing, err := s.Store.FindAvatarPackVersionByChecksum(ctx, built.PackageChecksum); err != nil {
		return AvatarPackPreview{}, err
	} else if existing != nil {
		_ = removeAvatarPackStagingDir(staging, built.OutputDir)
		return AvatarPackPreview{ExistingPackID: existing.PackID, PackageChecksum: built.PackageChecksum}, store.ErrAvatarPackDuplicate
	}
	token := uuid.NewString()
	expiresAt := time.Now().Add(avatarPackPreviewTTL)
	s.avatarPackPreviewMu.Lock()
	if s.avatarPackPreviews == nil {
		s.avatarPackPreviews = map[string]avatarPackPendingImport{}
	}
	s.avatarPackPreviews[token] = avatarPackPendingImport{
		Build: built, ExpiresAt: expiresAt, TargetPackID: targetPackID,
		PreviousVersion: previousVersion, UpgradeAgents: upgradeAgents,
	}
	s.avatarPackPreviewMu.Unlock()
	previewRaw, _ := os.ReadFile(filepath.Join(built.OutputDir, "preview.png"))
	spriteRaw, _ := os.ReadFile(filepath.Join(built.OutputDir, "sprite@48.png"))
	return AvatarPackPreview{
		Token: token, Manifest: built.Manifest, PackageChecksum: built.PackageChecksum,
		FileChecksums: built.FileChecksums, ExpiresAt: expiresAt,
		TargetPackID: targetPackID, TargetVersion: previousVersion + 1, UpgradeAgents: upgradeAgents,
		PreviewDataURL:  "data:image/png;base64," + base64.StdEncoding.EncodeToString(previewRaw),
		Sprite48DataURL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(spriteRaw),
	}, nil
}

func (s *Service) cleanupExpiredAvatarPackPreviews(now time.Time, stagingRoot string) {
	var expired []string
	s.avatarPackPreviewMu.Lock()
	for token, pending := range s.avatarPackPreviews {
		if !now.Before(pending.ExpiresAt) {
			expired = append(expired, pending.Build.OutputDir)
			delete(s.avatarPackPreviews, token)
		}
	}
	s.avatarPackPreviewMu.Unlock()
	for _, dir := range expired {
		_ = removeAvatarPackStagingDir(stagingRoot, dir)
	}
}

func removeAvatarPackStagingDir(stagingRoot, dir string) error {
	root, err := filepath.Abs(stagingRoot)
	if err != nil {
		return err
	}
	target, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if filepath.Dir(target) != root || !strings.HasPrefix(filepath.Base(target), "avatar-pack-") {
		return fmt.Errorf("refusing to remove unmanaged avatar staging directory")
	}
	return os.RemoveAll(target)
}

func (s *Service) DiscardAvatarPackPreview(token string) error {
	token = strings.TrimSpace(token)
	s.avatarPackPreviewMu.Lock()
	pending, ok := s.avatarPackPreviews[token]
	if ok {
		delete(s.avatarPackPreviews, token)
	}
	s.avatarPackPreviewMu.Unlock()
	if !ok {
		return fmt.Errorf("avatar pack preview token expired or already used")
	}
	return removeAvatarPackStagingDir(filepath.Join(s.avatarPackRoot(), ".staging"), pending.Build.OutputDir)
}

func (s *Service) ConfirmAvatarPackImport(ctx context.Context, token string) (*AvatarPackView, error) {
	token = strings.TrimSpace(token)
	s.avatarPackPreviewMu.Lock()
	pending, ok := s.avatarPackPreviews[token]
	if ok {
		delete(s.avatarPackPreviews, token)
	}
	s.avatarPackPreviewMu.Unlock()
	if !ok || time.Now().After(pending.ExpiresAt) {
		if ok {
			_ = removeAvatarPackStagingDir(filepath.Join(s.avatarPackRoot(), ".staging"), pending.Build.OutputDir)
		}
		return nil, fmt.Errorf("avatar pack preview token expired or already used")
	}
	packID := pending.TargetPackID
	version := pending.PreviousVersion + 1
	if packID == "" {
		packID = uuid.NewString()
		version = 1
	}
	finalDir := filepath.Join(s.avatarPackRoot(), packID, fmt.Sprintf("%d", version))
	if err := os.MkdirAll(filepath.Dir(finalDir), 0o700); err != nil {
		return nil, err
	}
	if err := os.Rename(pending.Build.OutputDir, finalDir); err != nil {
		return nil, err
	}
	checksumsJSON, _ := json.Marshal(pending.Build.FileChecksums)
	pack := store.AvatarPack{PackID: packID, Name: pending.Build.Manifest.Name, Author: pending.Build.Manifest.Author, License: pending.Build.Manifest.License, SyncStatus: store.AvatarPackSyncPending}
	packVersion := store.AvatarPackVersion{PackID: packID, Version: version, SourceVersion: pending.Build.Manifest.Version, PackageChecksum: pending.Build.PackageChecksum, FileChecksumsJSON: string(checksumsJSON), FrameSize: pending.Build.Manifest.FrameSize, StoragePath: filepath.Join(packID, "1"), SizeBytes: pending.Build.SizeBytes}
	packVersion.StoragePath = filepath.Join(packID, fmt.Sprintf("%d", version))
	var err error
	if pending.TargetPackID == "" {
		err = s.Store.CreateAvatarPack(ctx, pack, packVersion)
	} else {
		err = s.Store.AddAvatarPackVersion(ctx, packVersion, pending.PreviousVersion, pending.UpgradeAgents)
	}
	if err != nil {
		_ = os.RemoveAll(finalDir)
		return nil, err
	}
	if pending.TargetPackID != "" {
		stored, getErr := s.Store.GetAvatarPack(ctx, packID)
		if getErr != nil {
			return nil, getErr
		}
		if stored == nil {
			return nil, store.ErrAvatarPackNotFound
		}
		pack = *stored
	}
	if s.RemoteBridge != nil {
		go s.RemoteBridge.PushAgentsSnapshotNow()
	}
	return &AvatarPackView{AvatarPack: pack, LatestVersion: &packVersion}, nil
}

func (s *Service) ListAvatarPackViews(ctx context.Context) ([]AvatarPackView, error) {
	packs, err := s.Store.ListAvatarPacks(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]AvatarPackView, 0, len(packs))
	for _, pack := range packs {
		version, err := s.Store.LatestAvatarPackVersion(ctx, pack.PackID)
		if err != nil {
			return nil, err
		}
		out = append(out, AvatarPackView{AvatarPack: pack, LatestVersion: version})
	}
	return out, nil
}

func (s *Service) UpdateAvatarPackMetadata(ctx context.Context, packID, name, author, license string) error {
	return s.Store.UpdateAvatarPackMetadata(ctx, packID, name, author, license)
}

func (s *Service) DeleteAvatarPack(ctx context.Context, packID string) error {
	if err := s.Store.DeleteUnreferencedAvatarPack(ctx, packID); err != nil {
		return err
	}
	if s.RemoteBridge != nil {
		// 只有引用保护检查通过后才创建墓碑，避免仍在使用的头像被远程隐藏。
		_ = s.RemoteBridge.DeleteAvatarPackNow(packID)
	}
	root := filepath.Join(s.avatarPackRoot(), filepath.Base(packID))
	if filepath.Base(packID) != packID || packID == "." || packID == "" {
		return errors.New("invalid avatar pack id")
	}
	return os.RemoveAll(root)
}

func (s *Service) RetryAvatarPackSync(ctx context.Context, packID string) error {
	if err := s.Store.MarkAvatarPackSyncState(ctx, packID, store.AvatarPackSyncPending, ""); err != nil {
		return err
	}
	if s.RemoteBridge != nil {
		go s.RemoteBridge.PushAgentsSnapshotNow()
	}
	return nil
}

func (s *Service) OpenAvatarPackFile(ctx context.Context, packID string, version, scale int) (string, string, error) {
	if scale != 16 && scale != 32 && scale != 48 {
		return "", "", fmt.Errorf("invalid avatar scale")
	}
	v, err := s.Store.GetAvatarPackVersion(ctx, packID, version)
	if err != nil || v == nil {
		return "", "", store.ErrAvatarPackNotFound
	}
	var checksums map[string]string
	_ = json.Unmarshal([]byte(v.FileChecksumsJSON), &checksums)
	name := fmt.Sprintf("sprite@%d.png", scale)
	return filepath.Join(s.avatarPackRoot(), v.StoragePath, name), checksums[name], nil
}
