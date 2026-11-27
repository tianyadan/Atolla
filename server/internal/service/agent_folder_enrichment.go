package service

import (
	"context"

	"atolla/server/internal/store"
)

// EnrichAgentsFolderNames 为列表补充分组名。
func (s *Service) EnrichAgentsFolderNames(ctx context.Context, items []store.ManagedAgent) []store.ManagedAgent {
	folders, err := s.Store.ListAgentFolders(ctx)
	if err != nil || len(folders) == 0 {
		return items
	}
	names := map[int64]string{}
	for _, folder := range folders {
		names[folder.ID] = folder.Name
	}
	for i := range items {
		if items[i].FolderID > 0 {
			items[i].FolderName = names[items[i].FolderID]
		}
	}
	return items
}
