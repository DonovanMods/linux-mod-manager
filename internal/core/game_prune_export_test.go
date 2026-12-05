package core

import (
	"context"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/db"
)

// RecordDeployedFileForTest records a deploy record directly, as a game
// since removed from games.yaml left it (#687).
func (s *Service) RecordDeployedFileForTest(ctx context.Context, rec db.DeployedFileRecord) error {
	return s.db.RecordDeployedFile(ctx, rec)
}
