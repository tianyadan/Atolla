package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	AvatarPackSyncPending = "pending"
	AvatarPackSyncing     = "syncing"
	AvatarPackSyncSynced  = "synced"
	AvatarPackSyncError   = "error"
)

var (
	ErrAvatarPackDuplicate = errors.New("avatar pack checksum already exists")
	ErrAvatarPackInUse     = errors.New("avatar pack is used by managed agents")
	ErrAvatarPackNotFound  = errors.New("avatar pack not found")
)

type AvatarPack struct {
	ID         int64     `json:"id"`
	PackID     string    `json:"pack_id"`
	Name       string    `json:"name"`
	Author     string    `json:"author"`
	License    string    `json:"license"`
	SyncStatus string    `json:"sync_status"`
	SyncError  string    `json:"sync_error"`
	UsageCount int       `json:"usage_count"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type AvatarPackVersion struct {
	ID                int64     `json:"id"`
	PackID            string    `json:"pack_id"`
	Version           int       `json:"version"`
	SourceVersion     string    `json:"source_version"`
	PackageChecksum   string    `json:"package_checksum"`
	FileChecksumsJSON string    `json:"file_checksums_json"`
	FrameSize         int       `json:"frame_size"`
	StoragePath       string    `json:"storage_path"`
	SizeBytes         int64     `json:"size_bytes"`
	CreatedAt         time.Time `json:"created_at"`
}

type AvatarPackRef struct {
	PackID  string `json:"avatar_pack_id"`
	Version int    `json:"avatar_pack_version"`
}

type AvatarPackTombstone struct {
	PackID     string    `json:"pack_id"`
	SyncStatus string    `json:"sync_status"`
	SyncError  string    `json:"sync_error"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (s *Store) FindAvatarPackVersionByChecksum(ctx context.Context, checksum string) (*AvatarPackVersion, error) {
	var v AvatarPackVersion
	err := s.db.QueryRowContext(ctx, `SELECT id,pack_id,version,source_version,package_checksum,file_checksums_json,frame_size,storage_path,size_bytes,created_at FROM avatar_pack_versions WHERE package_checksum=?`, strings.TrimSpace(checksum)).
		Scan(&v.ID, &v.PackID, &v.Version, &v.SourceVersion, &v.PackageChecksum, &v.FileChecksumsJSON, &v.FrameSize, &v.StoragePath, &v.SizeBytes, &v.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &v, err
}

func (s *Store) LatestAvatarPackVersion(ctx context.Context, packID string) (*AvatarPackVersion, error) {
	var version int
	err := s.db.QueryRowContext(ctx, `SELECT IFNULL(MAX(version),0) FROM avatar_pack_versions WHERE pack_id=?`, strings.TrimSpace(packID)).Scan(&version)
	if err != nil || version == 0 {
		return nil, err
	}
	return s.GetAvatarPackVersion(ctx, packID, version)
}

func (s *Store) ListAvatarPackVersions(ctx context.Context, packID string) ([]AvatarPackVersion, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,pack_id,version,source_version,package_checksum,file_checksums_json,frame_size,storage_path,size_bytes,created_at FROM avatar_pack_versions WHERE pack_id=? ORDER BY version ASC`, strings.TrimSpace(packID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AvatarPackVersion
	for rows.Next() {
		var version AvatarPackVersion
		if err := rows.Scan(&version.ID, &version.PackID, &version.Version, &version.SourceVersion, &version.PackageChecksum, &version.FileChecksumsJSON, &version.FrameSize, &version.StoragePath, &version.SizeBytes, &version.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, version)
	}
	return out, rows.Err()
}

func (s *Store) GetAvatarPack(ctx context.Context, packID string) (*AvatarPack, error) {
	var p AvatarPack
	err := s.db.QueryRowContext(ctx, `SELECT p.id,p.pack_id,p.name,p.author,p.license,p.sync_status,IFNULL(p.sync_error,''),p.created_at,p.updated_at,
		(SELECT COUNT(*) FROM managed_agents a WHERE a.avatar_pack_id=p.pack_id)
		FROM avatar_packs p WHERE p.pack_id=?`, strings.TrimSpace(packID)).
		Scan(&p.ID, &p.PackID, &p.Name, &p.Author, &p.License, &p.SyncStatus, &p.SyncError, &p.CreatedAt, &p.UpdatedAt, &p.UsageCount)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &p, err
}

func validAvatarPackSyncStatus(status string) bool {
	switch status {
	case AvatarPackSyncPending, AvatarPackSyncing, AvatarPackSyncSynced, AvatarPackSyncError:
		return true
	default:
		return false
	}
}

func (s *Store) CreateAvatarPack(ctx context.Context, pack AvatarPack, version AvatarPackVersion) error {
	pack.PackID = strings.TrimSpace(pack.PackID)
	version.PackID = strings.TrimSpace(version.PackID)
	if pack.PackID == "" || version.PackID != pack.PackID || version.Version < 1 || strings.TrimSpace(version.PackageChecksum) == "" {
		return fmt.Errorf("invalid avatar pack")
	}
	if pack.SyncStatus == "" {
		pack.SyncStatus = AvatarPackSyncPending
	}
	if !validAvatarPackSyncStatus(pack.SyncStatus) {
		return fmt.Errorf("invalid avatar pack sync status")
	}
	var duplicate int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM avatar_pack_versions WHERE package_checksum=?`, version.PackageChecksum).Scan(&duplicate); err != nil {
		return err
	}
	if duplicate > 0 {
		return ErrAvatarPackDuplicate
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `INSERT INTO avatar_packs (pack_id,name,author,license,sync_status,sync_error) VALUES (?,?,?,?,?,?)`,
		pack.PackID, strings.TrimSpace(pack.Name), strings.TrimSpace(pack.Author), strings.TrimSpace(pack.License), pack.SyncStatus, strings.TrimSpace(pack.SyncError)); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO avatar_pack_versions (pack_id,version,source_version,package_checksum,file_checksums_json,frame_size,storage_path,size_bytes) VALUES (?,?,?,?,?,?,?,?)`,
		version.PackID, version.Version, strings.TrimSpace(version.SourceVersion), strings.TrimSpace(version.PackageChecksum), version.FileChecksumsJSON, version.FrameSize, version.StoragePath, version.SizeBytes); err != nil {
		return err
	}
	return tx.Commit()
}

// AddAvatarPackVersion 追加不可变版本，并可原子升级仍引用上一版本的员工。
func (s *Store) AddAvatarPackVersion(ctx context.Context, version AvatarPackVersion, previousVersion int, upgradeAgents bool) error {
	version.PackID = strings.TrimSpace(version.PackID)
	if version.PackID == "" || version.Version < 2 || previousVersion < 1 || version.Version != previousVersion+1 || strings.TrimSpace(version.PackageChecksum) == "" {
		return fmt.Errorf("invalid avatar pack version")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var latest int
	if err := tx.QueryRowContext(ctx, `SELECT IFNULL(MAX(version),0) FROM avatar_pack_versions WHERE pack_id=?`, version.PackID).Scan(&latest); err != nil {
		return err
	}
	if latest == 0 {
		return ErrAvatarPackNotFound
	}
	if latest != previousVersion || version.Version != latest+1 {
		return fmt.Errorf("avatar pack version changed; retry replacement")
	}
	var duplicate int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM avatar_pack_versions WHERE package_checksum=?`, strings.TrimSpace(version.PackageChecksum)).Scan(&duplicate); err != nil {
		return err
	}
	if duplicate > 0 {
		return ErrAvatarPackDuplicate
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO avatar_pack_versions (pack_id,version,source_version,package_checksum,file_checksums_json,frame_size,storage_path,size_bytes) VALUES (?,?,?,?,?,?,?,?)`,
		version.PackID, version.Version, strings.TrimSpace(version.SourceVersion), strings.TrimSpace(version.PackageChecksum), version.FileChecksumsJSON, version.FrameSize, version.StoragePath, version.SizeBytes); err != nil {
		return err
	}
	if upgradeAgents {
		if _, err := tx.ExecContext(ctx, `UPDATE managed_agents SET avatar_pack_version=?,updated_at=CURRENT_TIMESTAMP WHERE avatar_pack_id=?`, version.Version, version.PackID); err != nil {
			return err
		}
	}
	res, err := tx.ExecContext(ctx, `UPDATE avatar_packs SET sync_status=?,sync_error='',updated_at=CURRENT_TIMESTAMP WHERE pack_id=?`, AvatarPackSyncPending, version.PackID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrAvatarPackNotFound
	}
	return tx.Commit()
}

func (s *Store) ListAvatarPacks(ctx context.Context) ([]AvatarPack, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id,p.pack_id,p.name,p.author,p.license,p.sync_status,IFNULL(p.sync_error,''),p.created_at,p.updated_at,
		(SELECT COUNT(*) FROM managed_agents a WHERE a.avatar_pack_id=p.pack_id)
		FROM avatar_packs p ORDER BY p.updated_at DESC,p.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AvatarPack
	for rows.Next() {
		var p AvatarPack
		if err := rows.Scan(&p.ID, &p.PackID, &p.Name, &p.Author, &p.License, &p.SyncStatus, &p.SyncError, &p.CreatedAt, &p.UpdatedAt, &p.UsageCount); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetAvatarPackVersion(ctx context.Context, packID string, version int) (*AvatarPackVersion, error) {
	var v AvatarPackVersion
	err := s.db.QueryRowContext(ctx, `SELECT id,pack_id,version,source_version,package_checksum,file_checksums_json,frame_size,storage_path,size_bytes,created_at FROM avatar_pack_versions WHERE pack_id=? AND version=?`, strings.TrimSpace(packID), version).
		Scan(&v.ID, &v.PackID, &v.Version, &v.SourceVersion, &v.PackageChecksum, &v.FileChecksumsJSON, &v.FrameSize, &v.StoragePath, &v.SizeBytes, &v.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &v, err
}

func (s *Store) UpdateAvatarPackMetadata(ctx context.Context, packID, name, author, license string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE avatar_packs SET name=?,author=?,license=?,updated_at=CURRENT_TIMESTAMP WHERE pack_id=?`, strings.TrimSpace(name), strings.TrimSpace(author), strings.TrimSpace(license), strings.TrimSpace(packID))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrAvatarPackNotFound
	}
	return nil
}

func (s *Store) MarkAvatarPackSyncState(ctx context.Context, packID, status, syncError string) error {
	if !validAvatarPackSyncStatus(status) {
		return fmt.Errorf("invalid avatar pack sync status")
	}
	res, err := s.db.ExecContext(ctx, `UPDATE avatar_packs SET sync_status=?,sync_error=?,updated_at=CURRENT_TIMESTAMP WHERE pack_id=?`, status, strings.TrimSpace(syncError), strings.TrimSpace(packID))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrAvatarPackNotFound
	}
	return nil
}

func (s *Store) ListPendingAvatarPackTombstones(ctx context.Context) ([]AvatarPackTombstone, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT pack_id,sync_status,IFNULL(sync_error,''),created_at,updated_at FROM avatar_pack_tombstones WHERE sync_status<>? ORDER BY created_at ASC`, AvatarPackSyncSynced)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AvatarPackTombstone
	for rows.Next() {
		var item AvatarPackTombstone
		if err := rows.Scan(&item.PackID, &item.SyncStatus, &item.SyncError, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) MarkAvatarPackTombstoneSyncState(ctx context.Context, packID, status, syncError string) error {
	if !validAvatarPackSyncStatus(status) {
		return fmt.Errorf("invalid avatar pack tombstone sync status")
	}
	res, err := s.db.ExecContext(ctx, `UPDATE avatar_pack_tombstones SET sync_status=?,sync_error=?,updated_at=CURRENT_TIMESTAMP WHERE pack_id=?`, status, strings.TrimSpace(syncError), strings.TrimSpace(packID))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrAvatarPackNotFound
	}
	return nil
}

func (s *Store) SetManagedAgentAvatarPack(ctx context.Context, agentID int64, packID string, version int) error {
	packID = strings.TrimSpace(packID)
	if (packID == "") != (version == 0) || version < 0 {
		return fmt.Errorf("avatar pack id and version must be set together")
	}
	if packID != "" {
		v, err := s.GetAvatarPackVersion(ctx, packID, version)
		if err != nil {
			return err
		}
		if v == nil {
			return ErrAvatarPackNotFound
		}
	}
	res, err := s.db.ExecContext(ctx, `UPDATE managed_agents SET avatar_pack_id=?,avatar_pack_version=?,updated_at=CURRENT_TIMESTAMP WHERE id=?`, packID, version, agentID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) DeleteUnreferencedAvatarPack(ctx context.Context, packID string) error {
	packID = strings.TrimSpace(packID)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var uses int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM managed_agents WHERE avatar_pack_id=?`, strings.TrimSpace(packID)).Scan(&uses); err != nil {
		return err
	}
	if uses > 0 {
		return ErrAvatarPackInUse
	}
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM avatar_packs WHERE pack_id=?`, packID).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return ErrAvatarPackNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM avatar_pack_versions WHERE pack_id=?`, packID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM avatar_packs WHERE pack_id=?`, packID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM avatar_pack_tombstones WHERE pack_id=?`, packID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO avatar_pack_tombstones (pack_id,sync_status,sync_error) VALUES (?,?,?)`, packID, AvatarPackSyncPending, ""); err != nil {
		return err
	}
	return tx.Commit()
}
