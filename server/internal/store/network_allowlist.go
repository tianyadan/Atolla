package store

import "context"

// dropDeprecatedNetworkAllowlistSchema 清理已下线功能遗留的数据表。
func (s *Store) dropDeprecatedNetworkAllowlistSchema(ctx context.Context) error {
	return s.execDDL(ctx, `DROP TABLE IF EXISTS network_allowlist`)
}
