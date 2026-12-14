package core

import (
	"context"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/db"
)

// RecordDeployedFileForTest records a deploy record directly, as a game
// since removed from games.yaml left it (#687).
func (s *Service) RecordDeployedFileForTest(ctx context.Context, rec db.DeployedFileRecord) error {
	return s.db.RecordDeployedFile(ctx, rec)
}

// RecordModFileListForTest records an empty file list under gameID.
func (s *Service) RecordModFileListForTest(ctx context.Context, gameID, sourceID, modID string) error {
	now := time.Now()
	return s.db.SaveModFileList(ctx, db.ModFileList{SourceID: sourceID, GameID: gameID, ModID: modID, Files: "[]", FetchedAt: now, CheckedAt: now})
}

// SaveManagedElsewhereModForTest saves mod as managed by another program,
// its files held at paths under modPath (#688).
func (s *Service) SaveManagedElsewhereModForTest(ctx context.Context, mod *domain.InstalledMod, modPath string, paths []domain.DeployPath) error {
	_, err := s.db.SaveManagedElsewhereMod(ctx, mod, modPath, paths)
	return err
}
