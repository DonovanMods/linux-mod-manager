package core_test

// unreal_switch_test.go covers a game switched to the unreal adapter with
// mods already installed (#697 review): verify --fix never takes a file out of
// the game that belongs somewhere else now, and a deploy moves it.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter/unreal"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUnreal_VerifyFixKeepsAFileThatBelongsElsewhereAfterTheSwitch(t *testing.T) {
	ctx := context.Background()
	const member = "SurrounDead/Content/Paks/~mods/x_P.pak"
	for _, method := range rootMethods {
		t.Run(method.String(), func(t *testing.T) {
			svc, _ := newOriginalsService(t)
			game := newUnrealGame(t, svc, method)
			game.Adapter = adapter.GenericID
			require.NoError(t, svc.SaveGame(ctx, game))
			seedNamedInstalledMod(t, svc, game, "src", "x", "X", "1.0", true, map[string][]byte{member: []byte("pak")})
			seedProfileWithMod(t, svc, game.ID, "default", "src", "x", "1.0")
			_, err := svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
			require.NoError(t, err)
			before := filepath.Join(game.ModPath, filepath.FromSlash(member))
			after := filepath.Join(game.InstallPath, filepath.FromSlash(member))
			require.Equal(t, "pak", readFileString(t, before))

			game.Adapter = unreal.ID
			require.NoError(t, svc.SaveGame(ctx, game))
			for _, fix := range []bool{false, true, true} {
				report, err := svc.VerifyReport(ctx, game, "default", core.VerifyOptions{Fix: fix, Force: true}, nil)
				require.NoError(t, err)
				assert.Equal(t, "pak", readFileString(t, before), "fix=%v: the only deployed copy stays", fix)
				stale := findingsWithStatus(report.Result, "stale_deployment")
				require.Len(t, stale, 1, "fix=%v: %+v", fix, report.Result.Findings)
				assert.False(t, stale[0].Fixable)
				assert.Contains(t, stale[0].Note, "<game root>/"+member)
				assert.Contains(t, stale[0].FixableReason, "lmm deploy")
				assert.Positive(t, report.Result.Warnings, "it is not reported as fine")
			}

			_, err = svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
			require.NoError(t, err)
			assert.Equal(t, "pak", readFileString(t, after), "deploy moves it")
			_, err = os.Lstat(before)
			assert.ErrorIs(t, err, os.ErrNotExist)
			report, err := svc.VerifyReport(ctx, game, "default", core.VerifyOptions{Fix: true, Force: true}, nil)
			require.NoError(t, err)
			assert.Empty(t, findingsWithStatus(report.Result, "stale_deployment"))
		})
	}
}

// The other way a mod's files move: the cache lost the pak, and --fix
// downloads it again, laid out by the new adapter. The deployed copy is not
// removed before a deploy has put the new one in place.
func TestUnreal_VerifyFixKeepsAFileItsRedownloadLaysOutElsewhere(t *testing.T) {
	ctx := context.Background()
	for _, method := range rootMethods {
		t.Run(method.String(), func(t *testing.T) {
			svc, _ := newOriginalsService(t)
			game := newUnrealGame(t, svc, method)
			game.Adapter = adapter.GenericID
			require.NoError(t, svc.SaveGame(ctx, game))
			src := &sameVersionSwapSource{mockSourceWithDownloads: newMockSourceWithDownloads("src")}
			t.Cleanup(src.Close)
			src.AddDownload("20", createTestZipBytes(t, map[string]string{"SD/enabled.txt": "", "SD/Scripts/main.lua": "lua", "SD_P.pak": "pak"}))
			src.AddMod(game.ID, &domain.Mod{ID: "mod1", SourceID: "src", Name: "SD", Version: "1.0", GameID: game.ID})
			svc.RegisterSource(src)
			require.NoError(t, svc.NewProfileManager().AddMod(ctx, game.ID, "default",
				domain.ModReference{SourceID: "src", ModID: "mod1", Version: "1.0", FileIDs: []string{"20"}}))
			applyProfile(t, svc, game, "default")
			before := filepath.Join(game.ModPath, "SD_P.pak")
			after := filepath.Join(game.InstallPath, filepath.FromSlash(unrealPaks), "SD_P.pak")
			require.Equal(t, "pak", readFileString(t, before))

			loseMember(t, svc.GetGameCache(game), cache.Key{GameID: game.ID, SourceID: "src", ModID: "mod1", Version: "1.0"}, "SD_P.pak", "20")
			game.Adapter = unreal.ID
			require.NoError(t, svc.SaveGame(ctx, game))
			verifyFix := func() *core.VerifyResult {
				t.Helper()
				report, err := svc.VerifyReport(ctx, game, "default", core.VerifyOptions{Fix: true, Force: true}, nil)
				require.NoError(t, err)
				return report.Result
			}

			result := verifyFix()
			_, err := os.Lstat(before)
			require.NoError(t, err, "still deployed: %+v", result.Findings)
			require.Len(t, findingsWithStatus(result, "stale_deployment"), 1, "%+v", result.Findings)

			_, err = svc.DeployProfile(ctx, game, "default", core.DeployOptions{}, nil)
			require.NoError(t, err)
			assert.Equal(t, "pak", readFileString(t, after))
			assertAbsent(t, before, "deploy moves it")
			assert.Equal(t, "lua", readFileString(t, filepath.Join(game.ModPath, "SD", "Scripts", "main.lua")))

			result = verifyFix()
			assert.Equal(t, "pak", readFileString(t, after))
			assert.Zero(t, result.Warnings+result.Issues, "%+v", result.Findings)
		})
	}
}
