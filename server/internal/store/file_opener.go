package store

import (
	"context"
	"database/sql"
)

const fileOpenerSettingKey = "file_opener_default_app"

// GetFileOpener 返回 PC 本地文件默认打开应用；未配置时跟随系统默认。
func (s *Store) GetFileOpener(ctx context.Context) (string, error) {
	var appID string
	err := s.db.QueryRowContext(ctx, `SELECT v FROM app_settings WHERE k=?`, fileOpenerSettingKey).Scan(&appID)
	if err == sql.ErrNoRows {
		return "system", nil
	}
	if err != nil {
		return "", err
	}
	if appID == "" {
		return "system", nil
	}
	return appID, nil
}

// SaveFileOpener 保存 PC 本地文件默认打开应用。
func (s *Store) SaveFileOpener(ctx context.Context, appID string) error {
	q := s.insertOnConflictUpdate(
		`app_settings (k, v)`,
		`(?, ?)`,
		`k`,
		`v = VALUES(v)`,
		`v = excluded.v`,
	)
	_, err := s.db.ExecContext(ctx, q, fileOpenerSettingKey, appID)
	return err
}
