package core_test

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/app"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/fomod"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// updateJSONGoldens re-records the JSON contract goldens for every core
// result/plan type. Run ONCE:
//
//	go test ./internal/core/ -run TestJSONGoldens -update-json-goldens
//
// After that the files are frozen: they pin the exact wire shape (snake_case
// keys, enums as text names, nil slices as "[]") that Task 19's json tags
// promise, so any future field/tag change shows up as a diff here instead of
// silently reaching a future JSON frontend. Named -update-json-goldens
// rather than -update: cmd/lmm already registers package-level "-update"
// (verify_golden_test.go) and "-update-modshow" (mod_show_golden_test.go),
// and this package already registers "-update-events" (events_golden_test.go)
// - Go's flag package panics on a duplicate registration within the same
// test binary, so this name follows that established disambiguation
// convention.
var updateJSONGoldens = flag.Bool("update-json-goldens", false, "rewrite internal/core/testdata/json/*.golden")

// fixedTime is the sample timestamp every golden with a time.Time field
// uses, so a golden diff is never just "the clock moved."
var fixedTime = time.Date(2026, 8, 27, 12, 0, 0, 0, time.UTC)

// jsonGoldenMod is the domain.Mod shared across every core golden that
// merely needs a plausible mod payload nested inside it - domain's own
// json_golden_test.go already pins Mod's full shape (including its own
// nil-slice field), so goldens here only need a representative value.
var jsonGoldenMod = domain.Mod{
	ID: "42", SourceID: "nexusmods", Name: "Sample Mod", Version: "1.2.3",
	GameID: "skyrim-se", UpdatedAt: fixedTime,
}

// jsonGoldenExternal is the EXTERNAL installed mod (#269) the _external
// goldens below share: a Steam Workshop item lmm tracks but never deploys.
// Deployed is true (its files ARE where the game reads them), there are no
// file ids and no manual_download, and Version is the ACF content id.
var jsonGoldenExternal = domain.InstalledMod{
	Mod: domain.Mod{
		ID: "3617086610", SourceID: "steamworkshop", Name: "Workshop Item",
		Version: "7987119735124793734", Author: "76561198000000000",
		GameID: "space-engineers-2", UpdatedAt: fixedTime,
		SourceURL: "https://steamcommunity.com/sharedfiles/filedetails/?id=3617086610",
	},
	ProfileName:  "default",
	UpdatePolicy: domain.UpdateNotify,
	InstalledAt:  fixedTime,
	Enabled:      true,
	Deployed:     true,
	LinkMethod:   domain.LinkSymlink,
	External:     true,
	ExternalPath: "/home/user/.steam/steam/steamapps/workshop/content/1133870/3617086610",
}

// jsonGoldenGame is the domain.Game shared across the query goldens that
// carry a whole game on the wire - domain's own golden pins Game's full
// shape, so these only need a representative value.
var jsonGoldenGame = domain.Game{
	ID: "skyrim-se", Name: "Skyrim Special Edition",
	InstallPath: "/games/skyrim-se", ModPath: "/games/skyrim-se/Data",
	LinkMethod: domain.LinkSymlink,
	SourceIDs:  map[string]string{"nexusmods": "skyrimspecialedition"},
}

func boolPtr(b bool) *bool { return &b }

// The golden table's game documents, named so
// TestJSONGoldens_GameRowsAreWhatProductionEmits can hold each one against
// the row a Service with production's adapters emits for the same Game
// (#413 re-review L3: game_detail pinned a declared-BepInEx Valheim with no
// effective_adapter, which no production lmm writes).
var (
	goldenGameListEntry = core.GameListEntry{Game: jsonGoldenGame, Default: true}

	goldenGameEffectiveAdapter = core.GameListEntry{
		Game: domain.Game{
			ID: "valheim", Name: "Valheim",
			InstallPath: "/games/valheim", ModPath: "/games/valheim",
			LinkMethod: domain.LinkSymlink,
			Loader:     &domain.GameLoader{Kind: domain.LoaderKindBepInEx},
		},
		EffectiveAdapter: "bepinex",
	}

	goldenGameAdapterError = core.GameListEntry{
		Game: domain.Game{
			ID: "valheim", Name: "Valheim",
			InstallPath: "/games/valheim", ModPath: "/games/valheim",
			LinkMethod: domain.LinkSymlink,
			Adapter:    "bepinx",
		},
		AdapterError: `game "valheim": unknown adapter "bepinx" (registered: baldurs-gate-3, bepinex, bethesda, cyberpunk2077, d2r, generic-files, icarus, unreal, witcher3)`,
	}

	goldenGameDetailEntry = core.GameListEntry{
		Game: domain.Game{
			ID: "valheim", Name: "Valheim",
			InstallPath: "/home/user/.steam/steam/steamapps/common/Valheim",
			ModPath:     "/home/user/.steam/steam/steamapps/common/Valheim",
			SourceIDs:   map[string]string{"nexusmods": "valheim"},
			Loader:      &domain.GameLoader{Kind: domain.LoaderKindBepInEx, Version: "5.4.23.5"},
		},
		Default:          true,
		EffectiveAdapter: "bepinex",
	}
)

// TestJSONGoldens_GameRowsAreWhatProductionEmits builds each golden game
// row's Game into a Service carrying the adapters app.Open registers, and
// requires the row it lists to be the golden's, field for field. A golden
// whose fixture registered no adapters pinned a document production never
// emits, and stayed byte-identical through the change that made it wrong.
func TestJSONGoldens_GameRowsAreWhatProductionEmits(t *testing.T) {
	for name, want := range map[string]core.GameListEntry{
		"game_list_entry":                   goldenGameListEntry,
		"game_list_entry_effective_adapter": goldenGameEffectiveAdapter,
		"game_list_entry_adapter_error":     goldenGameAdapterError,
		"game_detail":                       goldenGameDetailEntry,
	} {
		t.Run(name, func(t *testing.T) {
			svc, err := core.NewService(core.ServiceConfig{ConfigDir: t.TempDir(), DataDir: t.TempDir(), CacheDir: t.TempDir()})
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, svc.Close()) })
			app.RegisterAdapters(svc)

			game := want.Game
			require.NoError(t, svc.SaveGame(t.Context(), &game))
			if want.Default {
				require.NoError(t, svc.SetDefaultGame(t.Context(), game.ID))
			}
			entries, err := svc.ListGameEntries(t.Context())
			require.NoError(t, err)
			require.Len(t, entries, 1)
			got := entries[0]
			// The goldens' paths are placeholders no test machine has, so
			// production flags each one as missing (#427). That flag is
			// what the row must say about THIS machine; the rest of the row
			// is what the golden pins.
			if _, statErr := os.Stat(game.ModPath); errors.Is(statErr, fs.ErrNotExist) {
				assert.Contains(t, got.ModPathError, game.ModPath+" does not exist")
				got.ModPathError = ""
			}
			require.Equal(t, want, got)
		})
	}
}

// sampleFomodQuestion is a question document with every shape a golden
// should pin: a stale recording's unmatched choice and rule violation, an
// unanswered group, option types and images.
func sampleFomodQuestion() core.FomodQuestion {
	return core.FomodQuestion{
		SourceID: "nexusmods", ModID: "12604", Name: "Sample Mod",
		ConfigSHA256: "9f2c4e1d0b8a7c6e5f4d3c2b1a0918273645546372819a0b1c2d3e4f5a6b7c8d",
		ModuleName:   "Sample Installer", InstallerRoot: "Sample Mod/", Reason: core.FomodReasonStale,
		Steps: []core.FomodQuestionStep{{Name: "Main Files", Groups: []core.FomodQuestionGroup{
			{Name: "Texture Resolution", Type: "SelectExactlyOne", Answered: true, Options: []core.FomodQuestionOption{
				{Name: "2K", Description: "Lighter on VRAM.", Image: "fomod/images/2k.png", Type: "Recommended", Selected: true},
				{Name: "4K", Type: "Optional"},
			}},
			{Name: "Patches", Type: "SelectAny", Options: []core.FomodQuestionOption{{Name: "USSEP", Type: "CouldBeUsable"}}},
		}}},
		Choices: []fomod.StepChoice{{Name: "Main Files", Groups: []fomod.GroupChoice{
			{Name: "Texture Resolution", Choices: []fomod.OptionChoice{{Name: "2K", Idx: 0}}},
		}}},
		Unanswered: []core.FomodGroupRef{{Step: "Main Files", Group: "Patches"}},
		Unmatched:  []core.FomodUnmatchedChoice{{Step: "Main Files", Group: "Texture Resolution", Option: "8K", Reason: "no such option"}},
		Violations: []core.FomodRuleViolation{{Step: "Main Files", Group: "Texture Resolution", Type: "SelectExactlyOne", Selected: 2}},
	}
}

// sampleReplacedFiles is one mod's files replaced outside lmm (#683).
func sampleReplacedFiles() []core.ReplacedFiles {
	return []core.ReplacedFiles{{
		SourceID: "curseforge", ModID: "26886", ModName: "TradeSkillMaster",
		Paths: []core.ReplacedPath{
			{Path: "Interface/AddOns/TradeSkillMaster/App/API.lua"},
			{Path: "Interface/AddOns/TradeSkillMaster/TradeSkillMaster.toc"},
		},
		Note: "TradeSkillMaster: 2 of its files were replaced outside lmm (by you or another program, such as an addon's own updater), and will be kept; the game will not get v4.15.11 until they are restored (`lmm mod restore 26886 -s curseforge`)",
	}}
}

func TestJSONGoldens(t *testing.T) {
	tests := []struct {
		name  string
		value any
	}{
		{
			"enable_result",
			core.EnableResult{
				Changed:  true,
				Notes:    []string{"forced reinstall before enabling"},
				Warnings: []string{"could not sync merged pak"},
			},
		},
		{
			"disable_result",
			core.DisableResult{
				Changed:  true,
				Notes:    []string{"could not undeploy cleanly, forced"},
				Warnings: []string{"could not sync merged pak"},
			},
		},
		{
			"uninstall_result",
			core.UninstallResult{
				Warnings: []string{"could not remove empty profile directory"},
				Notes:    []string{"removed 4 files"},
			},
		},
		{
			// Files is deliberately non-empty and Hooks nil, pinning both
			// that a nil slice marshals as "[]" (neither tag carries
			// `omitempty`) and that the plan's whole InstalledMod - not a
			// bare reference - is on the wire.
			"uninstall_plan",
			core.UninstallPlan{
				Mod: domain.InstalledMod{
					Mod:          jsonGoldenMod,
					ProfileName:  "default",
					UpdatePolicy: domain.UpdateNotify,
					InstalledAt:  fixedTime,
					LinkMethod:   domain.LinkSymlink,
					Enabled:      true,
				},
				Files:     []string{"Data/Sample.esp"},
				KeepCache: true,
				Hooks:     nil,
			},
		},
		{
			// #269: the tracking-only uninstall. Files is EMPTY - lmm
			// deployed nothing to remove - and external says so, which is
			// what a confirmation reads to reword itself.
			"uninstall_plan_external",
			core.UninstallPlan{
				Mod:       jsonGoldenExternal,
				External:  true,
				Files:     []string{},
				KeepCache: false,
			},
		},
		{
			"deploy_result",
			core.DeployResult{
				Deployed:       5,
				Skipped:        []core.InstalledRef{{SourceID: "nexusmods", ModID: "7", Name: "OptionalAddon", Version: "0.9", Reason: "no files selected"}},
				Warnings:       []string{"merge sync produced 1 raw fallback"},
				Notes:          []string{"redeployed after cache miss"},
				MergedArtifact: "merged.pak",
				MergedMods:     3,
				RawFallbacks:   1,
			},
		},
		{
			// Remove is deliberately left nil (no `omitempty` on the tag) to
			// pin that a nil slice marshals as "[]", not "null"; Skipped is
			// left empty to pin that its `omitempty` drops the key.
			// #380: the ref is LOCKED here. PlanDeploy built its refs from
			// the installed row, which carries no lock, so this golden's
			// hand-built literal (locked: false) matched a plan that could
			// never say otherwise - and every locked mod's deploy preview
			// disagreed with GET /api/v1/mods about the same mod.
			// TestPlanDeploy_StampsTheProfileRefsLock is the behaviour half.
			"deploy_plan_mod",
			core.DeployPlanMod{
				Ref:    domain.ModReference{SourceID: "nexusmods", ModID: "42", Version: "1.2.3", Locked: true},
				Name:   "Sample Mod",
				Class:  core.DeployModMerged,
				Link:   []string{"Data/Sample.esp"},
				Remove: nil,
			},
		},
		{
			"merge_plan",
			core.MergePlan{
				Artifact:     "zzz_LMM_Merged_P.pak",
				Sources:      []string{"Bear Mount"},
				RawFallbacks: []string{"Opted Out Pak"},
			},
		},
		{
			// A plan carrying one deployable mod and one skipped one, a
			// --purge set, a hook readout and a merge plan - the job here is
			// to pin every key's wire shape, not to be a plausible plan
			// (same convention as update_plan below). The unexported
			// snapshot field must not appear at all.
			"deploy_plan",
			core.DeployPlan{
				Profile: "default",
				Mods: []core.DeployPlanMod{
					{
						Ref:    domain.ModReference{SourceID: "nexusmods", ModID: "42", Version: "1.2.3"},
						Name:   "Sample Mod",
						Class:  core.DeployModIndividual,
						Link:   []string{"Data/Sample.esp"},
						Remove: []string{"Data/Stale_P.pak"},
					},
					{
						Ref:        domain.ModReference{SourceID: "curseforge", ModID: "7"},
						Name:       "Missing Mod",
						Redownload: true,
					},
				},
				Purge:  []string{"Data/Sample.esp"},
				Hooks:  []string{"install.before_all", "install.after_all"},
				Merged: &core.MergePlan{Artifact: "zzz_LMM_Merged_P.pak", Sources: []string{"Bear Mount"}, RawFallbacks: []string{}},
			},
		},
		{
			// #269: an external mod in a deploy plan - class "external",
			// nothing linked, nothing removed. The plan is a complete
			// account of the profile; the deploy itself does nothing here.
			"deploy_plan_external",
			core.DeployPlan{
				Profile: "default",
				Mods: []core.DeployPlanMod{{
					Ref:    domain.ModReference{SourceID: "steamworkshop", ModID: "3617086610", Version: "7987119735124793734"},
					Name:   "Workshop Item",
					Class:  core.DeployModExternal,
					Link:   []string{},
					Remove: nil,
				}},
				Purge:     []string{},
				Hooks:     []string{},
				NoChanges: false,
			},
		},
		{
			"purge_result",
			core.PurgeResult{
				Purged:   2,
				Skipped:  []core.InstalledRef{{SourceID: "nexusmods", ModID: "9", Name: "LockedMod", Version: "1.0", Reason: "locked"}},
				Warnings: []string{"could not remove cache directory"},
				Notes:    []string{"purged orphaned cache entry"},
			},
		},
		{
			"purge_plan",
			core.PurgePlan{
				Profile: "default",
				Mods: []domain.InstalledMod{
					{
						Mod:          jsonGoldenMod,
						ProfileName:  "default",
						UpdatePolicy: domain.UpdateNotify,
						InstalledAt:  fixedTime,
						LinkMethod:   domain.LinkSymlink,
						Enabled:      true,
					},
				},
				Uninstall: true,
				Hooks:     []string{"uninstall.before_all", "uninstall.after_all"},
				// Non-nil here and nil in uninstall_plan above, so the two
				// goldens between them pin both halves of Ruling 8's
				// optional field: the nested object and the JSON null a
				// "nothing would change" plan carries.
				MergedArtifact: &core.MergedArtifactEffect{Action: core.MergedArtifactRemove, Path: "zzz_LMM_Merged_P.pak"},
			},
		},
		{
			// #269: a purge that will not touch the profile's one Steam
			// Workshop item. Mods is EMPTY (nothing purgeable) and external
			// names what the preview is leaving alone - the count being
			// short is otherwise unexplained.
			"purge_plan_external",
			core.PurgePlan{
				Profile:  "default",
				Mods:     []domain.InstalledMod{},
				External: []string{"Workshop Item"},
				Hooks:    []string{},
			},
		},
		{
			// #445: a purge of a profile that is not active clears only the
			// paths it recorded, and says which it leaves.
			"purge_plan_recorded_only",
			core.PurgePlan{
				Profile:       "alt",
				Mods:          []domain.InstalledMod{},
				RecordedOnly:  true,
				ActiveProfile: "default",
				Remove:        []string{"Data/alt.esp"},
				Kept:          []core.PurgeKeptPath{{Path: "Data/shared.esp", Reason: core.PurgeKeptRecorded, Profiles: []string{"default"}}},
			},
		},
		{
			// #451, #466 review F2: a purge of the active profile with no
			// mod left, whose files are still under a mod_path the game no
			// longer uses - the plan names each file it removes there, and
			// the one it leaves.
			"purge_plan_stranded",
			core.PurgePlan{
				Profile:  "default",
				Mods:     []domain.InstalledMod{},
				Stranded: []core.PurgeStrandedPath{{Path: "Data/plugin.esp", ModPath: "/games/skyrim-se/OldData"}},
				Kept: []core.PurgeKeptPath{{Path: "Data/edited.esp", Reason: core.PurgeKeptUserFile,
					Note: "its content changed after lmm deployed it", ModPath: "/games/skyrim-se/OldData"}},
			},
		},
		{
			"purge_result_recorded_only",
			core.PurgeResult{
				Purged:       1,
				RemovedPaths: 1,
				Kept:         []core.PurgeKeptPath{{Path: "Data/shared.esp", Reason: core.PurgeKeptRecorded, Profiles: []string{"default"}}},
			},
		},
		{
			"purge_kept_path",
			core.PurgeKeptPath{Path: "Data/shared.esp", Reason: core.PurgeKeptRecorded, Profiles: []string{"default", "survival"}},
		},
		// #629: every document that reports a deployed file as an object
		// carries root "install_path" for one deployed under the game root,
		// beside its path relative to it; a mod_path file has no root field
		// (every golden above is that shape, unchanged).
		{
			"purge_kept_path_game_root",
			core.PurgeKeptPath{Path: "d3d11.dll", Root: domain.RootInstallPath, Reason: core.PurgeKeptUserFile, Note: "its content changed after lmm deployed it"},
		},
		{
			"purge_stranded_path_game_root",
			core.PurgeStrandedPath{Path: "skse64_loader.exe", Root: domain.RootInstallPath, ModPath: "/games/skyrim-se/OldData"},
		},
		{
			"purge_unshipped_path_game_root",
			core.PurgeUnshippedPath{Path: "enbseries/effect.fx", Root: domain.RootInstallPath, SourceID: "nexusmods", ModID: "42", Version: "2.0", Profile: "default"},
		},
		{
			"profile_conflict_game_root",
			core.ProfileConflict{
				Path:            "d3d11.dll",
				Root:            domain.RootInstallPath,
				Owner:           core.ConflictModRef{Key: "nexusmods:42", Name: "Sample ENB"},
				AlsoIn:          []core.ConflictModRef{{Key: "nexusmods:7", Name: "Other ENB"}},
				LoadOrderWinner: core.ConflictModRef{Key: "nexusmods:42", Name: "Sample ENB"},
			},
		},
		{
			"conflict_game_root",
			core.Conflict{RelativePath: "d3d11.dll", Root: domain.RootInstallPath, CurrentSourceID: "nexusmods", CurrentModID: "42"},
		},
		{
			"verify_finding_game_root",
			core.VerifyFinding{ModID: "42", ModName: "Sample ENB", FileID: "enbseries/effect.fx", Root: domain.RootInstallPath,
				Status: core.VerifyStatusDeployedModified, Note: "<game root>/enbseries/effect.fx: its content changed after lmm deployed it, so lmm leaves it as yours"},
		},
		{
			"mod_file_entry_game_root",
			core.ModFileEntry{Path: "skse64_loader.exe", Root: domain.RootInstallPath, Size: 4096, Deployed: true},
		},
		{
			"converged_file_game_root",
			core.ConvergedFile{Path: "d3d11.dll", Root: domain.RootInstallPath, Reason: "no longer provided by nexusmods/42", SourceID: "nexusmods", ModID: "42"},
		},
		{
			"snapshot_file_game_root",
			core.SnapshotFile{RelativePath: "d3d11.dll", Root: core.OriginalRootInstallPath, SourceID: "nexusmods", ModID: "42", SHA256: "ab", Size: 2},
		},
		// #636: a file deployed into the game's Wine/Proton prefix carries
		// root "prefix", its path relative to the prefix's user directory.
		{
			"verify_finding_prefix",
			core.VerifyFinding{ModID: "42", ModName: "Camera Mod", FileID: "AppData/Local/Larian Studios/Baldur's Gate 3/Mods/Camera.pak", Root: domain.RootPrefix,
				Status: core.VerifyStatusDeployedModified, Note: "<prefix>/AppData/Local/Larian Studios/Baldur's Gate 3/Mods/Camera.pak: its content changed after lmm deployed it, so lmm leaves it as yours"},
		},
		{
			"mod_file_entry_prefix",
			core.ModFileEntry{Path: "AppData/Local/Larian Studios/Baldur's Gate 3/Mods/Camera.pak", Root: domain.RootPrefix, Size: 4096, Deployed: true},
		},
		{
			"purge_kept_path_prefix",
			core.PurgeKeptPath{Path: "AppData/Local/Larian Studios/Baldur's Gate 3/Mods/Camera.pak", Root: domain.RootPrefix, Reason: core.PurgeKeptUserFile, Note: "its content changed after lmm deployed it"},
		},
		{
			"snapshot_file_prefix",
			core.SnapshotFile{RelativePath: "AppData/Local/Larian Studios/Baldur's Gate 3/Mods/Camera.pak", Root: core.OriginalRootPrefix, SourceID: "nexusmods", ModID: "42", SHA256: "ab", Size: 2},
		},
		{
			// #445 review F1, F3, F7: the other reasons a path is kept.
			"purge_kept_paths_by_reason",
			[]core.PurgeKeptPath{
				{Path: "Data/listed.esp", Reason: core.PurgeKeptListed, Profiles: []string{"survival"}},
				{Path: "Data/shared.esp", Reason: core.PurgeKeptOtherGame, Games: []string{"skyrim-vr"}},
				{Path: "BepInEx/config/m.cfg", Reason: core.PurgeKeptUserFile},
				// #466, #451: a copy the user changed, under a mod_path the
				// game no longer uses.
				{Path: "Data/edited.esp", Reason: core.PurgeKeptUserFile, Note: "its content changed after lmm deployed it", ModPath: "/games/skyrim-se/OldData"},
			},
		},
		{
			// #469: a link the user replaced with a file of their own.
			"purge_kept_path_replaced_link",
			core.PurgeKeptPath{Path: "Data/b.esp", Reason: core.PurgeKeptUserFile, Note: "you replaced lmm's link with your own file"},
		},
		{
			// #469: a path the active profile's listed version no longer ships.
			"purge_unshipped_path",
			core.PurgeUnshippedPath{Path: "Data/old.esp", SourceID: "nexusmods", ModID: "42", Version: "2.0", Profile: "default"},
		},
		{
			// #462: an uninstall from a profile that is not active.
			"uninstall_result_recorded_only",
			core.UninstallResult{
				RecordedOnly: true, ActiveProfile: "default",
				Removed: []string{"Data/alt.esp"},
				Kept:    []core.PurgeKeptPath{{Path: "Data/shared.esp", Reason: core.PurgeKeptRecorded, Profiles: []string{"default"}}},
			},
		},
		{
			// #462: a disable in a profile that is not active.
			"disable_result_recorded_only",
			core.DisableResult{
				Changed: true, RecordedOnly: true, ActiveProfile: "default",
				Kept: []core.PurgeKeptPath{{Path: "Data/shared.esp", Reason: core.PurgeKeptRecorded, Profiles: []string{"default"}}},
			},
		},
		{
			// #462: a profile import that records and deploys nothing.
			"profile_import_result_recorded_only",
			core.ProfileImportResult{ProfileName: "alt", RecordedOnly: true, ActiveProfile: "default", Recorded: 2},
		},
		{
			// #666: a recorded-only import that then switched to its
			// profile, leaving one mod it could not install.
			"profile_import_result_switched",
			core.ProfileImportResult{ProfileName: "alt", RecordedOnly: true, ActiveProfile: "default", Recorded: 2,
				Switch: &core.ImportSwitch{From: "default", To: "alt", Switched: true,
					Error: `profile "alt" is now active, but 1 mod(s) failed: src:gone (no source)`,
					Result: &core.SwitchResult{Disabled: 1, Enabled: 2,
						Failed: []core.InstalledRef{{SourceID: "src", ModID: "gone", Name: "Gone", Reason: "no source"}}}}},
		},
		{
			// #666: the switch an import ran - here an unfinished
			// collection's, which leaves its to-dos with the warning, and one
			// whose plan failed (no result).
			"import_switch",
			core.ImportSwitch{From: "default", To: "three-mods", Switched: true,
				Unresolved: &core.CollectionIncomplete{Warning: "collection incomplete: 1 item(s) unresolved (FSMP); the game may not behave as the curator intended - finish it with `lmm profile finish`",
					Items: []core.CollectionTodoItem{{SourceID: "nexusmods", ModID: "4044", Name: "FSMP", Reason: domain.TodoDownloadFailed,
						Action: core.TodoActionRetry, Remedy: "retry it with Finish collection"}}},
				Result: &core.SwitchResult{Disabled: 3, Enabled: 1, Installed: 0}},
		},
		{
			"import_switch_failed",
			core.ImportSwitch{To: "three-mods", Error: "resolving the active profile for skyrim: a profile file cannot be read"},
		},
		{
			// #465: a repair that kept the game's profiles.
			"game_detect_result_kept_profiles",
			core.GameDetectResult{Saved: []string{"skyrim-se"}, Profiles: []string{}, Warnings: []string{}, KeptProfiles: []string{"skyrim-se"}},
		},
		{
			// #528: one refused repair on its own - the finding a detect
			// result's "refused" lists.
			"game_detect_refusal",
			core.GameDetectRefusal{
				GameID: "valheim", Slug: "valheim",
				Error: "cannot change install_path for game valheim from /games/valheim to /mnt/library/valheim: ...",
				Details: &core.GameInstallPathInUseError{
					GameID: "valheim", InstallPath: "/games/valheim", NewInstallPath: "/mnt/library/valheim",
					ModPath: "/games/valheim/Mods", DeployedFiles: 1,
					Profiles: []core.ProfileDeployedFiles{{Profile: "default", DeployedFiles: 1}}, OldInstallPathExists: true,
				},
			},
		},
		{
			// #528: a repair that would change a configured game's
			// install_path and is not a valid move is a per-game finding,
			// carrying the same typed error's details; the rest applied.
			"game_detect_result_refused",
			core.GameDetectResult{
				Saved: []string{"fallout4"}, Profiles: []string{"fallout4/default"}, Warnings: []string{},
				Refused: []core.GameDetectRefusal{{
					GameID: "valheim", Slug: "valheim",
					Error: "cannot change install_path for game valheim from /games/valheim to /mnt/library/valheim: ...",
					Details: &core.GameInstallPathInUseError{
						GameID: "valheim", InstallPath: "/games/valheim", NewInstallPath: "/mnt/library/valheim",
						ModPath: "/games/valheim/BepInEx/plugins", NewModPath: "/mnt/library/valheim/BepInEx/plugins",
						DeployedFiles: 3, Profiles: []core.ProfileDeployedFiles{{Profile: "default", DeployedFiles: 3}},
						OldInstallPathExists: true,
					},
				}},
			},
		},
		{
			"merged_artifact_effect",
			core.MergedArtifactEffect{Action: core.MergedArtifactResync, Path: "zzz_LMM_Merged_P.pak"},
		},
		{
			// #445 review F2: a game with no single profile marked active
			// gets a switch that only marks its target.
			"switch_plan_flag_only",
			core.SwitchPlan{
				GameID: "skyrim-se", To: "hardcore", FlagOnly: true,
				Warnings: []string{"no single profile of skyrim-se is marked active (none of default, hardcore is), so lmm cannot tell whose mods the game directory holds: this switch only marks hardcore as the active profile - nothing is deployed or removed"},
			},
		},
		{
			// ToDisable is deliberately left nil (no `omitempty` on the tag)
			// to pin that a nil slice marshals as "[]", not "null".
			"switch_plan",
			core.SwitchPlan{
				GameID: "skyrim-se", From: "default", To: "hardcore",
				ToEnable: []domain.InstalledMod{
					{
						Mod:          domain.Mod{ID: "7", SourceID: "nexusmods", Name: "Realistic Needs", GameID: "skyrim-se", UpdatedAt: fixedTime},
						ProfileName:  "hardcore",
						UpdatePolicy: domain.UpdateNotify,
						InstalledAt:  fixedTime,
						LinkMethod:   domain.LinkSymlink,
					},
				},
				ToDisable: nil,
				ToInstall: []domain.ModReference{{SourceID: "nexusmods", ModID: "8", Version: "1.0.0"}},
				PriorVersions: map[string]domain.InstalledMod{
					"nexusmods:8": {
						Mod:          domain.Mod{ID: "8", SourceID: "nexusmods", Name: "Old Mod", GameID: "skyrim-se", Version: "0.9.0", UpdatedAt: fixedTime},
						ProfileName:  "default",
						InstalledAt:  fixedTime,
						UpdatePolicy: domain.UpdateNotify,
					},
				},
				NoChanges:     false,
				AlreadyActive: false,
			},
		},
		{
			// Task 13 review round 1, Minor 7: the install loop's UpsertMod
			// refusal is a Warning (no "Warning: " prefix baked in - the
			// caller renders one), ahead of the end-of-switch merged-pak
			// diagnostics - mirroring profile_apply_result's identical #294
			// shape below; Notes keeps only the disable/enable loops'
			// --verbose-only entries, which still carry their historical
			// prefix.
			"switch_result",
			core.SwitchResult{
				Disabled:  1,
				Enabled:   2,
				Installed: 1,
				Failed:    []core.InstalledRef{{SourceID: "local", ModID: "a", Reason: "failed to fetch mod: source not found: local"}},
				// #470's twin: what the switch did with each mod, in order.
				Outcomes: []core.ProfileApplyOutcome{
					{SourceID: "nexusmods", ModID: "7", Name: "Realistic Needs", Version: "1.0.0", Outcome: core.ProfileApplyDisabled},
					{SourceID: "nexusmods", ModID: "8", Name: "Sample Mod", Version: "2.0.0", Outcome: core.ProfileApplyEnabled, FromProfile: "survival"},
					{SourceID: "local", ModID: "a", Version: "2.0", Outcome: core.ProfileApplyFailed, Reason: "failed to fetch mod: source not found: local"},
				},
				Notes: []string{"Warning: failed to update Realistic Needs: some error"},
				Warnings: []string{
					"could not update profile: mod is locked",
					"could not sync merged pak: base pak missing",
				},
			},
		},
		{
			// Dependencies is deliberately left nil to pin that a nil slice
			// marshals as "[]", not "null" - Files (also non-omitempty)
			// carries one entry instead.
			"install_plan",
			core.InstallPlan{
				SourceID: "nexusmods", GameID: "skyrim-se", Profile: "default",
				Mod: jsonGoldenMod,
				Files: []domain.DownloadableFile{
					{ID: "file-1", Name: "Main File", FileName: "sample-mod-1.2.3.zip", Version: "1.2.3", Size: 104857600, IsPrimary: true},
				},
				// FilePool (#331): the candidate list Files' pick came FROM -
				// two versions here, so a picker has something to group.
				FilePool: []domain.DownloadableFile{
					{ID: "file-1", Name: "Main File", FileName: "sample-mod-1.2.3.zip", Version: "1.2.3", Size: 104857600, IsPrimary: true},
					{ID: "file-0", Name: "Main File", FileName: "sample-mod-1.2.2.zip", Version: "1.2.2", Size: 104857600},
				},
				Dependencies:        nil,
				MissingDependencies: []domain.ModReference{{SourceID: "nexusmods", ModID: "99"}},
				CycleDetected:       true,
				DependencyWarnings:  []core.DependencyWarning{{SourceID: "nexusmods", ModID: "99", Message: "fetch failed"}},
				// #431 fix round 2 (R8): a dependency the profile switched
				// off, which the install switches back on.
				ReenabledDependencies: []domain.ModReference{{SourceID: "nexusmods", ModID: "98"}},
				Conflicts: []core.Conflict{
					{RelativePath: "Data/textures/armor/mesh.dds", CurrentSourceID: "nexusmods", CurrentModID: "7"},
				},
				Replaces: &domain.InstalledMod{
					Mod:         domain.Mod{ID: "42", SourceID: "nexusmods", Name: "Sample Mod", Version: "1.2.2", GameID: "skyrim-se", UpdatedAt: fixedTime},
					ProfileName: "default", InstalledAt: fixedTime, UpdatePolicy: domain.UpdateNotify,
				},
				TotalDownloadBytes: 104857600,
				ShowArchived:       true,
				// A real plan is EITHER single-mod (Mod/Files/Dependencies)
				// or a PlanInstallMany batch (Batch) - never both. This row
				// populates both anyway, the same way it already populates
				// MissingDependencies, CycleDetected, Conflicts and Replaces
				// together: the golden's job is to pin every key's wire
				// shape, not to be a plausible plan.
				Batch: []*core.InstallPlanEntry{
					{Mod: &jsonGoldenMod, Version: "1.2.3", Reinstall: true},
				},
			},
		},
		{
			// Every optional key is populated, FetchError included - on a
			// real entry it never co-occurs with File/Version, but the
			// golden's job is to pin each key's wire shape, not to be a
			// plausible entry (the install_plan row above does the same).
			"install_plan_entry",
			core.InstallPlanEntry{
				Mod:       &jsonGoldenMod,
				File:      &domain.DownloadableFile{ID: "file-1", Name: "Main File", FileName: "sample-mod-1.2.3.zip", Version: "1.2.3", Size: 104857600, IsPrimary: true},
				Version:   "1.2.3",
				Reinstall: true,
				Locked:    &domain.ModReference{SourceID: "nexusmods", ModID: "42", Version: "1.2.2", Locked: true},
				Conflicts: []core.Conflict{
					{RelativePath: "Data/textures/armor/mesh.dds", CurrentSourceID: "nexusmods", CurrentModID: "7"},
				},
				FetchError: "failed to get mod files: rate limited",
			},
		},
		{
			// v2 Phase 2 Unit J (#290). ToDisable is deliberately left nil
			// to pin that a nil slice marshals as "[]", not "null".
			"profile_apply_plan",
			core.ProfileApplyPlan{
				GameID:    "skyrim-se",
				Profile:   "hardcore",
				ToDisable: nil,
				ToEnable: []domain.InstalledMod{
					{
						Mod:          domain.Mod{ID: "7", SourceID: "nexusmods", Name: "Realistic Needs", GameID: "skyrim-se", UpdatedAt: fixedTime},
						ProfileName:  "hardcore",
						UpdatePolicy: domain.UpdateNotify,
						InstalledAt:  fixedTime,
						LinkMethod:   domain.LinkSymlink,
					},
				},
				ToInstall: []core.ProfileApplyInstall{
					{
						Ref:     domain.ModReference{SourceID: "nexusmods", ModID: "42", Version: "1.2.3"},
						Mod:     &jsonGoldenMod,
						Files:   []*domain.DownloadableFile{{ID: "file-1", Name: "Main File", FileName: "sample-mod-1.2.3.zip", Version: "1.2.3", Size: 104857600, IsPrimary: true}},
						Version: "1.2.3",
						Cached:  true,
					},
				},
				NoChanges: false,
			},
		},
		{
			// #631: the override changes a switch or an apply makes - a
			// game file (root install_path) and a mod's own file (#630,
			// root absent for the mod_path, the mod named).
			"override_change",
			core.OverrideChange{Path: "Data/k.ini", Action: core.OverrideUpdate, SourceID: "nexusmods", ModID: "7"},
		},
		{
			// #638: one shared path a plan's removal hands to the next mod
			// in load order - a game-root file, so root is present.
			"hand_off",
			sampleHandOffs()[1],
		},
		{
			"hand_off_mod",
			sampleHandOffs()[0].To,
		},
		{
			"uninstall_plan_handoffs",
			core.UninstallPlan{
				Mod:      domain.InstalledMod{Mod: jsonGoldenMod, ProfileName: "default", UpdatePolicy: domain.UpdateNotify, InstalledAt: fixedTime, LinkMethod: domain.LinkSymlink, Enabled: true},
				Files:    []string{"Data/shared.esp", "<game root>/d3d11.dll"},
				Hooks:    []string{},
				Handoffs: sampleHandOffs(),
			},
		},
		{
			"profile_apply_plan_handoffs",
			core.ProfileApplyPlan{GameID: "skyrim-se", Profile: "default", Handoffs: sampleHandOffs()},
		},
		{
			"switch_plan_handoffs",
			core.SwitchPlan{GameID: "skyrim-se", From: "default", To: "hardcore", Handoffs: sampleHandOffs()},
		},
		{
			// #662: the plans that replay stored file ids name each heal and
			// each collection mod installing the curator's mixed files.
			"profile_apply_plan_heals",
			core.ProfileApplyPlan{GameID: "skyrim-se", Profile: "default", Heals: sampleHeals(), CuratorMixed: sampleCuratorMixed()},
		},
		{
			"switch_plan_heals",
			core.SwitchPlan{GameID: "skyrim-se", From: "default", To: "hardcore", Heals: sampleHeals()},
		},
		// #683: files replaced outside lmm, grouped per mod.
		{"replaced_path", core.ReplacedPath{Path: "Interface/AddOns/TradeSkillMaster/App/API.lua"}},
		{"replaced_files", sampleReplacedFiles()[0]},
		{
			"verify_finding_replaced",
			core.VerifyFinding{
				ModID: "26886", ModName: "TradeSkillMaster", SourceID: "curseforge",
				Status:        core.VerifyStatusDeployedModified,
				Note:          "TradeSkillMaster: 2 of its files were replaced outside lmm (by you or another program, such as an addon's own updater), so lmm leaves them in place: Interface/AddOns/TradeSkillMaster/App/API.lua, Interface/AddOns/TradeSkillMaster/TradeSkillMaster.toc",
				FixableReason: "--fix never writes over files lmm did not put there - `lmm mod restore 26886 -s curseforge` puts lmm's back, after asking",
				Paths:         sampleReplacedFiles()[0].Paths,
				Restorable:    true,
			},
		},
		{"deploy_plan_replaced", core.DeployPlan{Profile: "default", Mods: []core.DeployPlanMod{}, Purge: []string{}, Hooks: []string{}, ReplacedFiles: sampleReplacedFiles()}},
		{"deploy_result_replaced", core.DeployResult{Deployed: 1, Warnings: []string{sampleReplacedFiles()[0].Note}, ReplacedFiles: sampleReplacedFiles()}},
		{"update_plan_replaced", core.UpdatePlan{Mod: domain.InstalledMod{Mod: domain.Mod{ID: "26886", SourceID: "curseforge", Name: "TradeSkillMaster", Version: "4.15.9"}}, ReplacedFiles: sampleReplacedFiles()}},
		{"update_apply_result_replaced", core.UpdateApplyResult{Mod: domain.ModReference{SourceID: "curseforge", ModID: "26886", Version: "4.15.11"}, Name: "TradeSkillMaster", FromVersion: "4.15.9", ToVersion: "4.15.11", Status: core.UpdateUpdated, ReplacedFiles: sampleReplacedFiles()}},
		{"update_batch_plan_replaced", core.UpdateBatchPlan{GameID: "wow", Profile: "default", Updates: []domain.Update{}, ReplacedFiles: sampleReplacedFiles()}},
		{"switch_plan_replaced", core.SwitchPlan{GameID: "wow", From: "default", To: "raid", ReplacedFiles: sampleReplacedFiles()}},
		{"switch_result_replaced", core.SwitchResult{Enabled: 1, ReplacedFiles: sampleReplacedFiles()}},
		{"profile_apply_plan_replaced", core.ProfileApplyPlan{GameID: "wow", Profile: "default", ReplacedFiles: sampleReplacedFiles()}},
		{"profile_apply_result_replaced", core.ProfileApplyResult{Enabled: 1, ReplacedFiles: sampleReplacedFiles()}},
		{
			"uninstall_plan_kept",
			core.UninstallPlan{
				Mod:   domain.InstalledMod{Mod: domain.Mod{ID: "26886", SourceID: "curseforge", Name: "TradeSkillMaster", Version: "4.15.9"}},
				Files: []string{"Interface/AddOns/TradeSkillMaster/Core.lua"},
				Hooks: []string{},
				Kept: []core.PurgeKeptPath{{
					Path: "Interface/AddOns/TradeSkillMaster/App/API.lua", Reason: core.PurgeKeptUserFile,
					Note: "lmm's link was replaced outside lmm (by you or another program, such as an addon's own updater)",
				}},
			},
		},
		{"restore_skipped_path", core.RestoreSkippedPath{ReplacedPath: core.ReplacedPath{Path: "Interface/AddOns/TradeSkillMaster/Locale"}, Reason: "a directory is there now; lmm never removes a directory - move it aside, then restore again"}},
		{
			"restore_replaced_plan",
			core.RestoreReplacedPlan{
				Profile: "default",
				Mod:     domain.InstalledMod{Mod: domain.Mod{ID: "26886", SourceID: "curseforge", Name: "TradeSkillMaster", Version: "4.15.11"}, Enabled: true, Deployed: true},
				Restore: sampleReplacedFiles()[0].Paths,
				Skipped: []core.RestoreSkippedPath{{ReplacedPath: core.ReplacedPath{Path: "Interface/AddOns/TradeSkillMaster/Locale"}, Reason: "a directory is there now; lmm never removes a directory - move it aside, then restore again"}},
				Note:    "Restore overwrites 2 files of TradeSkillMaster that were replaced outside lmm (by you or another program, such as an addon's own updater) with the mod's own v4.15.11. What is there now is lost.",
			},
		},
		{
			"restore_replaced_result",
			core.RestoreReplacedResult{
				Mod:      domain.ModReference{SourceID: "curseforge", ModID: "26886", Version: "4.15.11"},
				Name:     "TradeSkillMaster",
				Restored: sampleReplacedFiles()[0].Paths,
			},
		},
		// #689: attribution, the set-aside store, reinstall and restore.
		{"leftover", goldenLeftovers()[0]},
		{"leftover_report", core.LeftoverReport{Files: goldenLeftovers(), TrackingSince: &fixedTime,
			Note: "lmm started tracking files this mod creates on 2026-08-27; files it created before then cannot be identified and are left in place."}},
		{"set_aside_file", goldenSetAsideFiles()[0]},
		{"set_aside_manifest", goldenSetAsideManifest()},
		{"set_aside_summary", goldenSetAsideSummary()},
		{
			"reinstall_plan",
			core.ReinstallPlan{
				GameID: "skyrim-se", Profile: "default",
				Mod:   domain.InstalledMod{Mod: domain.Mod{ID: "3863", SourceID: "nexusmods", Name: "SkyUI", Version: "5.2"}, Enabled: true, Deployed: true},
				Reset: true, Version: "5.2", AsksInstaller: true,
				SetAside: &core.LeftoverReport{Files: goldenLeftovers()},
				Note:     "Resetting the installation of SkyUI 5.2 removes every file of its installed version and sets aside 2 files it made, so it starts as if it had never been installed. Its installer asks its questions again, as on a first install. Save games are never touched.",
			},
		},
		{
			// #689 re-review 3: the cache changed outside lmm, so it downloads.
			"reinstall_plan_reacquires",
			core.ReinstallPlan{
				GameID: "skyrim-se", Profile: "default",
				Mod:   domain.InstalledMod{Mod: domain.Mod{ID: "3863", SourceID: "nexusmods", Name: "SkyUI", Version: "5.2"}, Enabled: true, Deployed: true, LinkMethod: domain.LinkHardlink},
				Reset: true, Version: "5.2", Reacquires: true,
				SetAside: &core.LeftoverReport{Files: []core.Leftover{{Path: "SkyUI_SE.esp", Size: 15, Reason: core.LeftoverEdited}}},
				Note:     "Resetting the installation of SkyUI 5.2 removes every file of its installed version and sets aside 1 file you changed, putting its own copy back; lmm found no files it made to set aside. lmm can't confirm its copy of the files is unmodified, so it downloads it again, as on a first install. Files you edited through lmm's links are kept as copies in the set-aside. Save games are never touched.",
			},
		},
		{
			// #689 ruling: not provably pristine, and not downloadable again.
			"reinstall_plan_cache_unverified",
			core.ReinstallPlan{
				GameID: "skyrim-se", Profile: "default",
				Mod:   domain.InstalledMod{Mod: domain.Mod{ID: "mine", SourceID: "local", Name: "Mine", Version: "1.0"}, Enabled: true, Deployed: true},
				Reset: true, Version: "1.0", FromCache: true,
				SetAside:        &core.LeftoverReport{Files: []core.Leftover{}},
				CacheUnverified: "lmm couldn't confirm its copy of Mine's files is unmodified, so files you edited may come back as edited. lmm can't download it again: it was imported from an archive on disk, which lmm does not keep.",
				Note:            "Resetting the installation of Mine 1.0 removes every file of its installed version; lmm found no files it made to set aside. lmm couldn't confirm its copy of Mine's files is unmodified, so files you edited may come back as edited. lmm can't download it again: it was imported from an archive on disk, which lmm does not keep. Save games are never touched.",
			},
		},
		{
			"reinstall_result_cache_unverified",
			core.ReinstallResult{
				Mod:  domain.ModReference{SourceID: "nexusmods", ModID: "3863", Version: "5.2"},
				Name: "SkyUI", FromVersion: "5.2", Version: "5.2", Reset: true, FromCache: true,
				CacheUnverified: "lmm couldn't confirm its copy of SkyUI's files is unmodified, so files you edited may come back as edited. lmm can't download it again: downloads through the API need a Premium account.",
			},
		},
		{
			"reinstall_result",
			core.ReinstallResult{
				Mod:  domain.ModReference{SourceID: "nexusmods", ModID: "3863", Version: "5.2"},
				Name: "SkyUI", FromVersion: "5.2", Version: "5.2", Reset: true,
				SetAside: func() *core.SetAsideSummary { s := goldenSetAsideSummary(); return &s }(),
			},
		},
		{
			"restore_set_aside_plan",
			core.RestoreSetAsidePlan{
				SetAside: goldenSetAsideManifest(), Dir: "/home/user/.local/share/lmm/set-aside/skyrim-se/20260827T120000Z-nexusmods-3863",
				Restore: goldenSetAsideFiles(),
				Note:    "Restoring puts 2 files set aside for SkyUI on 2026-08-27 12:00 back where they were.",
			},
		},
		{
			"restore_set_aside_result",
			core.RestoreSetAsideResult{
				Mod:  domain.ModReference{SourceID: "nexusmods", ModID: "3863", Version: "5.2"},
				Name: "SkyUI", Dir: "/home/user/.local/share/lmm/set-aside/skyrim-se/20260827T120000Z-nexusmods-3863",
				Removed: true, Restored: goldenSetAsideFiles(),
			},
		},
		{
			"import_plan_heals",
			core.ImportPlan{
				Installed:       []domain.ModReference{},
				AlreadyCached:   []domain.ModReference{},
				NeedsRedownload: []domain.ModReference{},
				Missing:         []domain.ModReference{{SourceID: "nexusmods", ModID: "42", Version: "2.0", FileIDs: []string{"11", "21", "31"}}},
				Heals:           sampleHeals(),
				HealsUnchecked:  3,
			},
		},
		{
			"rollback_plan_handoffs",
			core.RollbackPlan{
				Mod:         domain.InstalledMod{Mod: jsonGoldenMod, ProfileName: "default", InstalledAt: fixedTime, UpdatePolicy: domain.UpdateNotify},
				FromVersion: "1.2.3", ToVersion: "1.2.2",
				Handoffs: sampleHandOffs(),
			},
		},
		{
			"update_from_archive_plan_handoffs",
			core.UpdateFromArchivePlan{
				Archive: "/downloads/Sample-Mod-1.2.4.zip", ArchiveName: "Sample-Mod-1.2.4.zip",
				Mod:         domain.InstalledMod{Mod: jsonGoldenMod, ProfileName: "default", InstalledAt: fixedTime, UpdatePolicy: domain.UpdateNotify},
				FromVersion: "1.2.3", ToVersion: "1.2.4", FileIDs: []string{}, Match: core.ArchiveMatchNone,
				Files: []string{"Data/Sample.esp"}, Hooks: []string{}, Warnings: []string{},
				Handoffs: sampleHandOffs(),
			},
		},
		{
			"copy_mod_entry_handoffs",
			core.CopyModEntry{SourceID: "nexusmods", ModID: "42", Name: "Sample Mod", Version: "1.2.3",
				AlreadyListed: true, ExistingVersion: "1.2.2", Handoffs: sampleHandOffs()},
		},
		{
			// #631 (owner ruling): a deploy's override pass previews the
			// game files it changes.
			"deploy_plan_overrides",
			core.DeployPlan{
				Profile: "default",
				Mods:    []core.DeployPlanMod{{Ref: domain.ModReference{SourceID: "nexusmods", ModID: "7", Version: "1.0"}, Name: "Realistic Needs"}},
				Overrides: []core.OverrideChange{
					{Path: "SkyrimPrefs.ini", Root: domain.RootInstallPath, Action: core.OverrideRestore},
				},
			},
		},
		{
			"switch_plan_overrides",
			core.SwitchPlan{
				GameID: "skyrim-se", From: "default", To: "hardcore",
				Overrides: []core.OverrideChange{
					{Path: "Data/k.ini", Action: core.OverridePlace, SourceID: "nexusmods", ModID: "7"},
					{Path: "SkyrimPrefs.ini", Root: domain.RootInstallPath, Action: core.OverrideRestore},
				},
			},
		},
		{
			"profile_apply_plan_overrides",
			core.ProfileApplyPlan{
				GameID: "skyrim-se", Profile: "hardcore",
				Overrides: []core.OverrideChange{
					{Path: "Skyrim.ini", Root: domain.RootInstallPath, Action: core.OverrideUpdate},
				},
			},
		},
		{
			// The failure shape of a ToInstall entry: no Mod, no Files, the
			// resolution error as text (#290).
			"profile_apply_install",
			core.ProfileApplyInstall{
				Ref:   domain.ModReference{SourceID: "nexusmods", ModID: "8", Version: "0.9.0"},
				Files: nil,
				Replaces: &domain.InstalledMod{
					Mod:          domain.Mod{ID: "8", SourceID: "nexusmods", Name: "Old Mod", GameID: "skyrim-se", Version: "0.9.0", UpdatedAt: fixedTime},
					ProfileName:  "hardcore",
					InstalledAt:  fixedTime,
					UpdatePolicy: domain.UpdateNotify,
				},
				Error: "failed to fetch mod: rate limited",
			},
		},
		{
			// #639: a mod reinstalled at the version it has, because the
			// profile pins another set of its files.
			"profile_apply_install_files_changed",
			core.ProfileApplyInstall{
				Ref:     domain.ModReference{SourceID: "nexusmods", ModID: "8", Version: "1.0", FileIDs: []string{"21"}},
				Version: "1.0",
				Reason:  core.ReinstallFilesChanged,
			},
		},
		{
			// #639: the switch's reinstall reasons, keyed by mod.
			"switch_plan_reinstall_reasons",
			core.SwitchPlan{
				GameID: "skyrim-se", From: "default", To: "hardcore",
				ToInstall:        []domain.ModReference{{SourceID: "nexusmods", ModID: "8", Version: "1.0", FileIDs: []string{"21"}}},
				ReinstallReasons: map[string]string{"nexusmods:8": core.ReinstallFilesChanged},
			},
		},
		{
			// #639: the import's reinstall reasons, keyed by mod.
			"import_plan_reinstall_reasons",
			core.ImportPlan{
				Installed:        []domain.ModReference{},
				AlreadyCached:    []domain.ModReference{},
				NeedsRedownload:  []domain.ModReference{{SourceID: "nexusmods", ModID: "8", Version: "1.0", FileIDs: []string{"21"}}},
				Missing:          []domain.ModReference{},
				ReinstallReasons: map[string]string{"nexusmods:8": core.ReinstallFilesChanged},
				Exists:           true,
			},
		},
		{
			// v2 Phase 3 Ruling 15: the document `lmm profile
			// create/delete/reorder` emit. The nested domain.Profile is
			// pinned in full by domain's own golden, so this one only has
			// to pin the single-key wrapper around it.
			"profile_result",
			core.ProfileResult{
				Profile: domain.Profile{
					Name:   "default",
					GameID: "skyrim-se",
					Mods: []domain.ModReference{
						{SourceID: "nexusmods", ModID: "42", Version: "1.2.3"},
					},
					LinkMethod: domain.LinkSymlink,
					IsDefault:  true,
				},
			},
		},
		{
			// v2 Phase 3 Ruling 15: the document `lmm game
			// set-default`/`clear-default` emit. A cleared default is the
			// empty string, which is why the field carries no omitempty -
			// "cleared" must be visible on the wire, not absent.
			"settings_result",
			core.SettingsResult{DefaultGame: "skyrim-se"},
		},
		{
			// #664: which of one mod's files an event is about - embedded in
			// DownloadEvent and StepEvent (an update's download ticks and its
			// extracting steps), flat on the event's own object.
			"file_position",
			core.FilePosition{FileIndex: 2, FileTotal: 3},
		},
		{
			// #360: the read half of the local-index surface. Game is the
			// SOURCE's own game id - a Thunderstore community slug - since
			// that is what identifies the index on disk.
			"index_status",
			core.IndexStatus{
				Source: "thunderstore", Game: "lethal-company", Present: true,
				Packages: 50707, FetchedAt: fixedTime, Bytes: 239075328, Stale: true,
			},
		},
		{
			// T3 review F3: the same status while lmm is holding requests
			// off - retry_at and hold_reason appear only then.
			"index_status_held",
			core.IndexStatus{
				Source: "thunderstore", Game: "lethal-company",
				RetryAt:    fixedTime.Add(10 * time.Minute),
				HoldReason: "rate limited by Thunderstore (HTTP 429), which asked lmm to wait 10m0s",
			},
		},
		{
			// #360: and the write half. Status is what the refresh DID,
			// Changed whether the index the user searches is now different -
			// a forced rebuild producing an identical index is "built" and
			// unchanged, which is the answer to "did refreshing help?".
			"index_report",
			core.IndexReport{
				Source: "thunderstore", Game: "lethal-company",
				Status: core.IndexStatusStale, Changed: false,
				Packages: 50707, Bytes: 239075328, DurationMS: 4137,
				Warnings: []string{"source \"thunderstore\": the lethal-company index could not be built: connection refused"},
			},
		},
		{
			// #410: no index and no way to build one, as the envelope's
			// details. Reason is the cause without the sentinel's framing,
			// and retry_at is present only when the host is refusing to be
			// asked - which is what the web UI turns into "try again at".
			"index_unavailable_error",
			&core.IndexUnavailableError{
				Source: "thunderstore", Game: "lethal-company",
				Reason:  "suspended after repeated failures",
				RetryAt: fixedTime.Add(5 * time.Minute),
			},
		},
		{
			// #513: a failed download as the envelope's details. mod_url is
			// the mod's page, only ever an http(s) URL; manual_download says
			// the source will not serve the file itself, so it has to be
			// fetched from that page.
			"download_error",
			(&core.DownloadError{
				SourceID: "curseforge", ModID: "238222", ModName: "Just Enough Items",
				ModURL: "https://www.curseforge.com/minecraft/mc-mods/jei", ManualDownload: true,
				Err: errors.New("mod author has disabled third-party downloads"),
			}).Details(),
		},
		{
			// #535: a failed download names the file it was for, which the
			// web UI's "Install from file…" expects the hand-downloaded
			// archive to be.
			"download_error_with_file",
			(&core.DownloadError{
				SourceID: "curseforge", ModID: "238222", ModName: "Just Enough Items",
				ModURL: "https://www.curseforge.com/minecraft/mc-mods/jei", ManualDownload: true,
				FileID: "5001", FileName: "jei-1.20.1-15.2.0.27.jar",
				Err: errors.New("mod author has disabled third-party downloads"),
			}).Details(),
		},
		{
			// #601: a download the source refuses for the ACCOUNT (a free
			// NexusMods key) offers the manual download's remedy
			// (manual_download) and says why (account_restricted); the key
			// is omitted from every other failure.
			"download_error_account_restricted",
			(&core.DownloadError{
				SourceID: "nexusmods", ModID: "107", ModName: "Cyber Engine Tweaks",
				ModURL: "https://www.nexusmods.com/cyberpunk2077/mods/107", ManualDownload: true, AccountRestricted: true,
				FileID: "168615", FileName: "Cyber Engine Tweaks-107-1-35-0-1752669416.zip",
				Err: errors.New("NexusMods serves downloads through its API to Premium accounts only, and this API key's account is not Premium: download the file from the mod's page instead"),
			}).Details(),
		},
		{
			// #513: and with no page to send the user to - the keys that
			// have nothing to say are left out.
			"download_error_no_page",
			(&core.DownloadError{SourceID: "custom", ModID: "m1", Err: errors.New("boom")}).Details(),
		},
		{
			// #513: a Steam Workshop failure keeps the keys the web UI
			// recognises it by (published_file_id, reason, ...) and gains
			// the mod's page beside them.
			"download_error_workshop",
			(&core.DownloadError{
				SourceID: "steamworkshop", ModID: "42", ModName: "Some Item",
				ModURL: "https://steamcommunity.com/sharedfiles/filedetails/?id=42",
				Err: &core.WorkshopFetchError{
					AppID: "1133870", PublishedFileID: "42", Reason: "the publisher disallows anonymous downloads", Tool: "steamcmd",
				},
			}).Details(),
		},
		{
			// #410: a game whose identifier for a source is missing or
			// malformed. game_id and source are what the web UI needs to
			// open the sources editor on the right row; value is what
			// games.yaml says ("" for blank or absent).
			"game_identifier_error",
			&core.GameIdentifierError{GameID: "lethal", Source: "thunderstore", Value: "Lethal_Company"},
		},
		{
			// #410: one row of `lmm source index --all` - a cached index,
			// with every game that maps the source to it.
			"source_index_entry",
			core.SourceIndexEntry{
				Source: "thunderstore", Game: "lethal-company", Cached: true, Present: true,
				Packages: 50707, FetchedAt: fixedTime, Bytes: 239075328,
				MappedBy: []string{"lethal", "lethal-modded"},
			},
		},
		{
			// #410: the whole listing - a cached index no game uses, and a
			// mapped index that has never been built (cached false, no
			// fetched_at), which is how a frontend offers to build it.
			"source_index_listing",
			//
			// T3 review F7/F10: keep_reason is present only on an index a
			// prune would keep whatever its use, and holds lists when lmm
			// will next ask a host - an empty list when it is asking freely.
			core.SourceIndexListing{
				Indexes: []core.SourceIndexEntry{
					{Source: "thunderstore", Game: "content-warning", Cached: true, Present: true, Packages: 900, FetchedAt: fixedTime, Bytes: 4096000, MappedBy: []string{}},
					{Source: "thunderstore", Game: "old-mod-pack", Cached: true, Bytes: 5120, MappedBy: []string{}, KeepReason: "the old-mod-pack index directory holds notes.txt, which is not part of an index"},
					{Source: "thunderstore", Game: "repo", MappedBy: []string{"repo"}},
				},
				Holds: []core.IndexHold{
					{Source: "thunderstore", RetryAt: fixedTime.Add(10 * time.Minute), Reason: "rate limited by Thunderstore (HTTP 429), which asked lmm to wait 10m0s"},
				},
				Warnings: []string{},
			},
		},
		{
			// T3 review F10: one hold. game is present only when a single
			// index is held; a hold without it holds the whole host.
			"index_hold",
			core.IndexHold{
				Source: "thunderstore", Game: "broken-community", RetryAt: fixedTime.Add(5 * time.Minute),
				Reason: "suspended after 3 failed requests in a row; the last: Thunderstore has no package index at /c/broken-community/api/v1/package/ (HTTP 404)",
			},
		},
		{
			// #410: one index and what a prune did with it.
			"index_prune_entry",
			core.IndexPruneEntry{
				Source: "thunderstore", Game: "content-warning", Bytes: 4096000,
				FetchedAt: fixedTime, MappedBy: []string{},
				Action: core.IndexPruneRemoved, Reason: "no game uses it",
			},
		},
		{
			// #410: `lmm source index prune --json`. A dry run's entries say
			// "remove" and its counts are what the run WOULD remove; a real
			// run says "removed". A kept index always says why.
			"index_prune_report",
			core.IndexPruneReport{
				DryRun: true,
				Entries: []core.IndexPruneEntry{
					{Source: "thunderstore", Game: "content-warning", Bytes: 4096000, FetchedAt: fixedTime, MappedBy: []string{}, Action: core.IndexPruneRemove, Reason: "no game uses it"},
					{Source: "thunderstore", Game: "lethal-company", Bytes: 239075328, FetchedAt: fixedTime, MappedBy: []string{"lethal"}, Action: core.IndexPruneKeep, Reason: "used by lethal"},
				},
				Removed: 1, FreedBytes: 4096000, Warnings: []string{},
			},
		},
		{
			// #294 (Ruling 5): the install loop's UpsertMod refusal is a
			// Warning now (no "Warning: " prefix baked in - the caller
			// renders one), ahead of the end-of-apply merged-pak
			// diagnostics; Notes keeps only the disable/enable loops'
			// --verbose-only entries, which still carry their historical
			// prefix.
			"profile_apply_result",
			core.ProfileApplyResult{
				Disabled:  1,
				Enabled:   2,
				Installed: 1,
				Replaced:  1,
				Failed:    []core.InstalledRef{{SourceID: "nexusmods", ModID: "8", Reason: "failed to fetch mod: rate limited"}},
				// #470: what the apply did with each mod, in order.
				Outcomes: []core.ProfileApplyOutcome{
					{SourceID: "nexusmods", ModID: "7", Name: "Realistic Needs", Version: "1.0.0", Outcome: core.ProfileApplyDisabled},
					{SourceID: "local", ModID: "a", Name: "Mod a", Version: "unknown", Outcome: core.ProfileApplyEnabled, FromProfile: "survival"},
					{SourceID: "nexusmods", ModID: "8", Outcome: core.ProfileApplyFailed, Reason: "failed to fetch mod: rate limited"},
				},
				Notes: []string{"Warning: failed to undeploy Sample Mod: permission denied"},
				Warnings: []string{
					"could not update profile: mod is locked",
					"could not sync merged pak: base pak missing",
				},
			},
		},
		{
			// #470: one mod's outcome - a failure, with the version the
			// apply meant to install and why it could not.
			"profile_apply_outcome",
			core.ProfileApplyOutcome{
				SourceID: "local", ModID: "a", Version: "2.0",
				Outcome: core.ProfileApplyFailed, Reason: "failed to fetch mod: source not found: local",
			},
		},
		{
			// v2 Phase 2 Unit J (#290). ToRemove is deliberately left nil to
			// pin that a nil slice marshals as "[]", not "null".
			"profile_sync_plan",
			core.ProfileSyncPlan{
				GameID:   "skyrim-se",
				Profile:  "hardcore",
				ToAdd:    []domain.ModReference{{SourceID: "nexusmods", ModID: "42", Version: "1.2.3"}},
				ToRemove: nil,
				ToUpdate: []domain.ModReference{{SourceID: "nexusmods", ModID: "7", Version: "1.0.0", FileIDs: []string{"file-1"}}},
				Missing:  true,
				Names:    map[string]string{"nexusmods:42": "Sample Mod", "nexusmods:7": "Realistic Needs"},
			},
		},
		{
			// v2 Phase 2 Unit K (#291). Tracked is deliberately left nil to
			// pin that a nil slice marshals as "[]", not "null".
			"local_scan",
			core.LocalScan{
				Tracked: nil,
				Untracked: []core.ScanResult{{
					FilePath: "/games/skyrim/Data/sample-mod-1.2.3.zip", FileName: "sample-mod-1.2.3.zip",
					Mod: &jsonGoldenMod, MatchedSource: "local",
				}},
				Backfill: []domain.InstalledMod{{
					Mod:          domain.Mod{ID: "7", SourceID: "nexusmods", Name: "Realistic Needs", GameID: "skyrim-se", UpdatedAt: fixedTime},
					ProfileName:  "default",
					UpdatePolicy: domain.UpdateNotify,
					InstalledAt:  fixedTime,
				}},
				// #685 review: an entry the cache-link walk's budget ran
				// out on.
				UncheckedForLinks:  []string{"sample-mod-1.2.3.zip"},
				ExtractModeWarning: true,
			},
		},
		{
			// The matched shape: source hit, resolved file, no errors.
			// Score/ScoreClass are #27's additive confidence pair, present
			// exactly because a Mod is - a refused candidate carries
			// neither.
			"adopt_match",
			core.AdoptMatch{
				Untracked: core.ScanResult{
					FilePath: "/games/skyrim/Data/sample-mod-1.2.3.zip", FileName: "sample-mod-1.2.3.zip",
					Mod: &jsonGoldenMod, MatchedSource: "nexusmods",
					ResolvedFile: &domain.DownloadableFile{ID: "file-1", Name: "Main File", FileName: "sample-mod-1.2.3.zip", Version: "1.2.3", IsPrimary: true},
				},
				Mod:        &jsonGoldenMod,
				Score:      1,
				ScoreClass: core.AdoptMatchExact,
				File:       &domain.DownloadableFile{ID: "file-1", Name: "Main File", FileName: "sample-mod-1.2.3.zip", Version: "1.2.3", IsPrimary: true},
			},
		},
		{
			// Every optional key of a plan populated at once, across TWO
			// match entries rather than one, because AdoptMatch's own
			// invariants make some of them mutually exclusive and a golden
			// is the frozen contract a frontend reads (Track C review,
			// finding 5): Score/ScoreClass are present "only alongside a
			// Mod", so the entry that carries them carries a Mod, and the
			// entry that carries Error - set only when EVERY source failed,
			// which is not a match - carries neither.
			"adopt_plan",
			core.AdoptPlan{
				GameID:  "skyrim-se",
				Profile: "default",
				Scan: &core.LocalScan{
					Untracked: []core.ScanResult{{
						FilePath: "/games/skyrim/Data/sample-mod-1.2.3.zip", FileName: "sample-mod-1.2.3.zip",
						Mod: &jsonGoldenMod, MatchedSource: "local",
					}},
					ExtractModeWarning: false,
				},
				Matches: []core.AdoptMatch{
					{
						// Matched, but its source's file listing failed:
						// the match stands, the adoption is marker-less.
						Untracked: core.ScanResult{
							FilePath: "/games/skyrim/Data/sample-mod-1.2.3.zip", FileName: "sample-mod-1.2.3.zip",
							Mod: &jsonGoldenMod, MatchedSource: "nexusmods",
						},
						Mod:        &jsonGoldenMod,
						Score:      0.82,
						ScoreClass: core.AdoptMatchProbable,
						FileError:  "listing source files: rate limited",
					},
					{
						// Every searchable source failed, so there is no
						// match, no score and no class - only the error.
						Untracked: core.ScanResult{
							FilePath: "/games/skyrim/Data/other-mod-2.0.zip", FileName: "other-mod-2.0.zip",
							Mod: &jsonGoldenMod, MatchedSource: "local",
						},
						Error: "search failed: rate limited",
						// #685: the mod the entry duplicates - here the
						// one an earlier entry of the plan adopts.
						DuplicateOf:      "Already Installed",
						DuplicateOfEntry: "already-installed-1.0.zip",
					},
				},
				Duplicates: []string{"already-installed-1.0.zip"},
				SkipMatch:  false,
				// #685: an entry a plan that names its entries leaves alone.
				Unselected: []core.ScanResult{{
					FilePath: "/games/skyrim/Data/left-alone-1.0.zip", FileName: "left-alone-1.0.zip",
					Mod: &jsonGoldenMod, MatchedSource: "local",
				}},
			},
		},
		{
			"adopt_backfill_result",
			core.AdoptBackfillResult{Backfilled: 2},
		},
		{
			// Every optional key populated at once (a conflicting import
			// into a compile game, with an enrichment warning), to pin each
			// one's wire shape - a real plan rarely carries all of them.
			"import_archive_plan",
			core.ImportArchivePlan{
				Archive:      "/downloads/sample-mod-1.2.3.zip",
				Mod:          jsonGoldenMod,
				LinkedSource: "nexusmods",
				AutoDetected: true,
				Files:        []string{"Data/Sample.esp"},
				Conflicts: []core.Conflict{
					{RelativePath: "Data/Sample.esp", CurrentSourceID: "nexusmods", CurrentModID: "7"},
				},
				MergedArtifact: &core.MergedArtifactEffect{Action: core.MergedArtifactResync, Path: "zzz_LMM_Merged_P.pak"},
				Hooks:          []string{"install.before_all", "install.after_all"},
				EntryPreExists: true,
				Warnings:       []string{"could not resolve source file for archive: rate limited"},
			},
		},
		{
			// #535: an install from a file - the expected file, the file the
			// archive's name matched (here another flavor's: a mismatch),
			// and the dependencies it does not install, one the source
			// could not resolve (no name).
			"import_archive_plan_install_from_file",
			core.ImportArchivePlan{
				Archive:         "/downloads/Sample-Mod-Classic-1.2.3 (1).zip",
				Mod:             jsonGoldenMod,
				LinkedSource:    "curseforge",
				Files:           []string{"SampleMod/SampleMod.lua"},
				Conflicts:       []core.Conflict{},
				Hooks:           []string{},
				Match:           core.ArchiveMatchMismatch,
				Expected:        &core.ArchiveFileRef{ID: "5001", FileName: "Sample-Mod-1.2.3.zip", Version: "1.2.3"},
				MatchedFile:     &core.ArchiveFileRef{ID: "5002", FileName: "Sample-Mod-Classic-1.2.3.zip", Version: "1.2.3c"},
				MatchNormalized: true,
				UnmetDependencies: []core.UnmetDependency{
					{SourceID: "curseforge", ModID: "77", Name: "Sample Library"},
					{SourceID: "curseforge", ModID: "78"},
				},
				Warnings: []string{"Sample Mod depends on 2 mods that are not installed, and installing from a file does not install them: Sample Library, curseforge:78"},
			},
		},
		{
			// #535: one unmet dependency alone; name is omitempty - a
			// dependency the source could not resolve has none.
			"unmet_dependency",
			core.UnmetDependency{SourceID: "curseforge", ModID: "78"},
		},
		{
			// Every optional key populated at once, to pin each one's wire
			// shape - a real import rarely produces all four diagnostics.
			"import_archive_result",
			core.ImportArchiveResult{
				Mod:             &jsonGoldenMod,
				LinkedSource:    "nexusmods",
				AutoDetected:    true,
				Renamed:         true,
				FileID:          "file-1",
				FileIDs:         []string{"file-1"},
				Deployed:        7,
				MergedPakSynced: true,
				HookWarnings:    []string{"install.after_each hook failed: exit status 1"},
				Warnings:        []string{"could not mark cache entry complete: permission denied"},
				Notes:           []string{"Warning: could not update profile: mod is locked"},
			},
		},
		{
			// Backfilled is #333's additive, omitzero member: a caller that
			// ran ApplyAdoptBackfill as part of the same user-level adopt
			// folds its count in here (`lmm serve` does; the CLI reports it
			// separately and leaves this zero, in which case the document
			// is byte-identical to what it was before the field existed).
			// #308's shared per-item failure entry, goldened on its OWN
			// (the AST coverage ratchet requires it, and rightly: it is a
			// type two documents embed, so its keys are contract twice
			// over). Every member populated - an adopt failure that matched
			// no catalogue mod carries no source_id/mod_id, which the two
			// result goldens below already show.
			"item_failure",
			core.ItemFailure{SourceID: "nexusmods", ModID: "99", Name: "Sample Mod", Reason: "failed to fetch mod: upstream timeout"},
		},
		{
			"adopt_result",
			core.AdoptResult{
				Adopted: 2, Skipped: 1, Failed: 1, Backfilled: 3,
				Warnings: []string{"merge sync produced 1 raw fallback"},
				// #308: the per-item detail behind the Failed counter, so
				// --json (which suppresses the event stream by design) says
				// WHICH entry failed and why. Named by file, the way the
				// plain "✗ <file>: <reason>" line names it.
				Failures: []core.ItemFailure{{Name: "GoneMod-1.0.zip", Reason: "copying to cache: no such file or directory"}},
				// #685: the skipped entry and why.
				SkippedEntries: []core.ItemFailure{{Name: "DupMod-2.0.zip", Reason: `duplicate of "DupMod"`}},
			},
		},
		{
			// #294 (Ruling 5): the toUpdate loop's UpsertMod refusal is a
			// Warning now (no "Warning: " prefix baked in), ahead of the
			// end-of-sync merged-pak diagnostics - the add/remove loops'
			// failures remain event-only.
			"profile_sync_result",
			core.ProfileSyncResult{
				Added: 1, Removed: 1, Updated: 1,
				Warnings: []string{
					"could not update nexusmods:42: mod is locked",
					"could not sync merged pak: base pak missing",
				},
			},
		},
		{
			// Warnings is deliberately left nil to pin that a nil slice
			// marshals as "[]" - ApplyGameDetect never populates it today.
			"game_detect_result",
			core.GameDetectResult{
				Saved:    []string{"skyrim-se", "icarus"},
				Profiles: []string{"skyrim-se/default", "icarus/default"},
				Warnings: nil,
			},
		},
		{
			// Installed is deliberately left nil to pin that a nil slice
			// marshals as "[]", not "null".
			"install_result",
			core.InstallResult{
				Installed: nil,
				Skipped: []core.InstalledRef{
					{SourceID: "nexusmods", ModID: "43", Name: "OptionalAddon", Version: "1.0.0", Reason: "already installed"},
				},
				Failed: []core.InstalledRef{
					{SourceID: "nexusmods", ModID: "44", Name: "BrokenMod", Version: "1.0.0", Reason: "already installed"},
				},
				FilesDeployed:       7,
				MergedPakSyncFailed: true,
				// #312: exercised here so the golden pins the additive flag
				// rather than leaving it omitted by omitzero (review M7 -
				// the tag is omitzero, and that IS the distinction: under
				// encoding/json/v2, omitempty would keep a false bool and
				// so change every existing install document).
				ProfileWriteFailed: true,
				// #431 fix round 2 (R8): the dependency switched back on.
				ReenabledDependencies: []core.InstalledRef{
					{SourceID: "nexusmods", ModID: "98", Name: "Required Library", Version: "2.0.0"},
				},
				Warnings: []string{"merged pak sync failed"},
				Notes:    []string{"installed dependency Realistic Needs"},
			},
		},
		{
			"installed_ref",
			core.InstalledRef{SourceID: "nexusmods", ModID: "43", Name: "OptionalAddon", Version: "1.0.0", Reason: "already installed"},
		},
		{
			"dependency_warning",
			core.DependencyWarning{SourceID: "nexusmods", ModID: "99", Message: "fetch failed"},
		},
		{
			// Force is set here (#336) to pin its key's wire shape; it is
			// omitempty, so the default (memo-eligible) options document is
			// byte-identical to what it was before the field existed.
			"verify_options",
			core.VerifyOptions{Tier: core.VerifyFull, Fix: true, ModFilter: "Sample Mod", Force: true},
		},
		{
			// Fixable true here on purpose (#332): version_mismatch on an
			// unlocked, source-backed mod is exactly the case --fix acts
			// on, so this golden pins the field PRESENT. verify_report's
			// own "ok" finding below pins the other half - omitzero, so a
			// non-fixable row carries no key at all.
			// Fixable and FixableReason are populated together here so both
			// keys pin their wire shape; a real finding carries a reason
			// only when Fixable is false (#334).
			"verify_finding",
			core.VerifyFinding{
				ModID: "42", ModName: "Sample Mod", FileID: "file-1", Status: "version_mismatch",
				Note: "recorded version does not match effective", Recorded: "1.2.2", Effective: "1.2.3", Version: "1.2.3",
				Fixable:       true,
				FixableReason: "the mod was imported locally, so there is no source to re-download from",
			},
		},
		{
			// #514: a --fix re-download that failed names the mod's page,
			// so --json and the web UI can offer it. omitzero, so every
			// other row (verify_finding above) carries no key at all.
			"verify_finding_download_failed",
			core.VerifyFinding{
				ModID: "8939586", ModName: "Auctionator", FileID: "1", Status: "no_checksum",
				Note:     "getting download URL: mod author has disabled third-party downloads; visit CurseForge website to download manually",
				ModURL:   "https://www.curseforge.com/wow/addons/auctionator",
				SourceID: "curseforge",
			},
		},
		{
			// #582: a version check the source refused for want of a key
			// names that source, so a frontend can link to where its key
			// is set. omitzero, so every other row carries no key at all.
			"verify_finding_auth_required",
			core.VerifyFinding{
				ModID: "8939586", ModName: "Auctionator", Status: "skipped",
				Note:          "could not check version: getting mod files: authentication required: CurseForge API key required",
				FixableReason: "CurseForge needs an API key",
				AuthSource:    "curseforge",
			},
		},
		{
			// #590: a version check whose source's catalog no longer has
			// the mod says so, names the source and suggests the new ID.
			"verify_finding_catalog_missing",
			core.VerifyFinding{
				ModID: "dLs3nvmWj5uOPnXxezGe", ModName: "Larger Resource Stacks", Status: core.VerifyStatusCatalogMissing,
				Note:          "no longer in Icarus's catalog (removed, or republished under a new ID)",
				FixableReason: "the mod has left its source's catalog - re-link it to its new ID if it moved, or uninstall it",
				SourceID:      "icarus",
				Successors:    []core.CatalogSuccessor{{ModID: "8m1z04vNo2CCdKcD2C0H", Name: "Larger Resource Stacks", Author: "Donovan", Version: "1.2.0"}},
			},
		},
		{
			// #659: a link or special file in a mod's cache entry - FileID
			// is the path relative to the entry - and the row --fix's
			// removal resolves it to.
			"verify_finding_cache_link",
			core.VerifyFinding{
				ModID: "8939586", ModName: "Auctionator", FileID: "Interface/evil.lua", Status: core.VerifyStatusCacheLink,
				Note:    "Interface/evil.lua in the cache entry is a symbolic link; lmm keeps none in a mod's cache, never deploys or follows one, and --fix removes it",
				Fixable: true,
			},
		},
		{
			"verify_finding_fixed_cache_link",
			core.VerifyFinding{
				ModID: "8939586", ModName: "Auctionator", FileID: "Interface/evil.lua", Status: core.VerifyStatusFixedCacheLink,
				Note: "removed Interface/evil.lua, a symbolic link, from the cache entry",
			},
		},
		{
			// #517: a row a --fix run repaired to "ok" says how, so the web
			// UI can tell it from an untouched one. omitzero, so every
			// other row carries no key at all.
			"verify_finding_repaired",
			core.VerifyFinding{
				ModID: "8939586", ModName: "Auctionator", FileID: "1", Status: "ok",
				Repair: "Checksum filled from the cached files (the source won't serve this file)",
			},
		},
		{
			// Findings is deliberately left nil to pin that a nil slice
			// marshals as "[]", not "null" - a clean verify run reports it.
			// Cached (#336) is set for the same reason Force is on
			// verify_options above: this is the only golden that carries
			// the key, and a real run omits it entirely.
			"verify_result",
			core.VerifyResult{Findings: nil, Issues: 2, Warnings: 1, Checked: 10, HasFiles: true, CheckedAt: fixedTime, Cached: true},
		},
		{
			// #588: a check deferred while a mutation runs, with no last
			// check to show - nothing walked, so no checked_at either.
			"verify_result_deferred",
			core.VerifyResult{Deferred: core.VerifyDeferredJobRunning},
		},
		{
			// #588: the same, showing the last check - dated when it ran,
			// and not "cached": the installation is changing.
			"verify_result_deferred_last_check",
			core.VerifyResult{Issues: 1, Checked: 4, HasFiles: true, Mods: 2, CheckedAt: fixedTime, Deferred: core.VerifyDeferredJobRunning,
				Findings: []core.VerifyFinding{{ModID: "42", ModName: "Example", FileID: "Data/a.esp", Status: "missing", Note: "Data/a.esp: missing"}}},
		},
		{
			// #429: a profile with nothing checksummed is not empty - the
			// counts say what the run covered, and a present Workshop item
			// is named by an external "ok" row.
			"verify_result_uncheckable_mods",
			core.VerifyResult{
				Findings: []core.VerifyFinding{{
					ModID: "3617086610", ModName: "ModMenu", Status: "ok", External: true,
					Note: "tracked from Steam - present on disk; Steam owns its files, so lmm checks only that they are there",
				}},
				Mods: 2, External: 1, Unverified: 1, CheckedAt: fixedTime,
			},
		},
		{
			// #671: a collection profile's verify - the mods the
			// collection locks are left to it, counted, and a mod whose
			// source still throttled lmm says so and when to come back.
			"verify_result_collection_locked",
			core.VerifyResult{
				Findings: []core.VerifyFinding{{
					ModID: "107", ModName: "Cyber Engine Tweaks", Status: "skipped",
					Note:          "could not check version: getting mod files: NexusMods rate limit: try again in 30s (still limited after 3 attempts)",
					FixableReason: "NexusMods rate limit: try again in 30s",
				}},
				Warnings: 1, Checked: 353, HasFiles: true, Mods: 354, CollectionLocked: 352, CheckedAt: fixedTime,
			},
		},
		{
			// #672: a verify whose version pass did not ask again about the
			// mods it had already confirmed and that had not changed.
			"verify_result_version_unchanged",
			core.VerifyResult{Checked: 120, HasFiles: true, Mods: 60, VersionUnchanged: 58, CheckedAt: fixedTime},
		},
		{
			// #672: --refresh asks every mod's source again.
			"verify_options_refresh",
			core.VerifyOptions{Tier: core.VerifyFull, Force: true, Refresh: true},
		},
		{
			"converged_file",
			core.ConvergedFile{
				Path: "Data/textures/old.dds", Reason: "no longer provided by nexusmods/42",
				SourceID: "nexusmods", ModID: "42",
			},
		},
		{
			"converge_result",
			core.ConvergeResult{
				Removed: []core.ConvergedFile{
					{Path: "Data/textures/old.dds", Reason: "no longer provided by nexusmods/42", SourceID: "nexusmods", ModID: "42"},
				},
			},
		},
		{
			"download_mod_result",
			core.DownloadModResult{FilesExtracted: 12, Checksum: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b85"},
		},
		{
			// Err is deliberately non-nil (json:"-") to pin that it never
			// reaches the wire even when populated.
			"source_warning",
			core.SourceWarning{SourceID: "curseforge", ErrorMessage: "search request timed out", Err: errors.New("search request timed out")},
		},
		{
			// #582: a refusal for want of a key is marked, so a frontend
			// can link to where the key is set. omitzero, so the plain
			// warning above carries no key at all.
			"source_warning_auth_required",
			core.SourceWarning{SourceID: "curseforge", ErrorMessage: "authentication required: CurseForge API key required", AuthRequired: true},
		},
		{
			// SkippedUnauthenticated is populated (#383, F1) to pin the key
			// itself: it is omitempty, so an unpopulated sample would leave
			// the field's wire name untested.
			"aggregate_search_result",
			core.AggregateSearchResult{
				Mods:       []domain.Mod{jsonGoldenMod},
				TotalCount: 25,
				Warnings:   []core.SourceWarning{{SourceID: "curseforge", ErrorMessage: "search request timed out"}},
				Exhausted:  true, AttemptedCount: 2,
				SkippedUnauthenticated: []string{"steamworkshop"},
			},
		},
		{
			"deployed_file",
			core.DeployedFile{SourceID: "nexusmods", ModID: "42", FileID: "file-1", Checksum: "abc123"},
		},
		{
			// Notes is populated here (unlike every earlier ModDetail use in
			// this file/package) specifically to pin the "notes" key's wire
			// shape - moddetail_test.go's TestModDetail_Changelog only ever
			// asserted the Go struct field, so this golden was the only place
			// in the JSON-contract suite that ever exercised it (task-2
			// review, Important #1).
			"mod_detail",
			core.ModDetail{
				Mod: &jsonGoldenMod,
				Installed: &core.InstalledDetail{
					Version: "1.2.3", Profile: "default", UpdatePolicy: domain.UpdateAuto,
					Locked: true, LockedVersion: "1.2.3", ConvertPaks: boolPtr(true),
				},
				// #342: the plain-text sibling of the raw Mod.Description
				// above, pinned here because it is the only golden that
				// carries it - a mod with no description omits the key.
				DescriptionText: "Adds bigger backpacks.",
				Changelog:       "Fixed a crash on load.",
				Notes:           []string{"changelog unavailable: upstream timeout"},
			},
		},
		{
			// #615: a FOMOD install's recorded choices, which the full mod
			// page's "Reconfigure installer…" keys on.
			"installed_detail_fomod",
			core.InstalledDetail{
				Version: "1.2.3", Profile: "default", UpdatePolicy: domain.UpdateNotify,
				Fomod: &domain.FomodChoices{ConfigSHA256: "ab12", Steps: []fomod.StepChoice{{Name: "Main Files",
					Groups: []fomod.GroupChoice{{Name: "Texture Resolution", Choices: []fomod.OptionChoice{{Name: "2K", Idx: 0}}}}}}},
			},
		},
		{
			// #667: a lock the profile's collection holds.
			"installed_detail_locked_by_collection",
			core.InstalledDetail{
				Version: "1.2.3", Profile: "default", UpdatePolicy: domain.UpdateNotify,
				Locked: true, LockedVersion: "1.2.3", LockedByCollection: true,
			},
		},
		{
			"installed_detail",
			core.InstalledDetail{
				Version: "1.2.3", Profile: "default", UpdatePolicy: domain.UpdateAuto,
				Locked: true, LockedVersion: "1.2.3", ConvertPaks: boolPtr(true),
			},
		},
		{
			// ConvertPaks is a non-nil pointer to false, the tri-state case a
			// plain bool cannot express ("applies here, and is off"), and
			// the one that proves the outer pointer - not the embedded
			// InstalledMod.ConvertPaks bool - owns the convert_paks key.
			"mod_listing",
			core.ModListing{
				InstalledMod: domain.InstalledMod{
					Mod:          jsonGoldenMod,
					ProfileName:  "default",
					UpdatePolicy: domain.UpdateNotify,
					InstalledAt:  fixedTime,
					LinkMethod:   domain.LinkSymlink,
					Enabled:      true,
					Deployed:     true,
					ConvertPaks:  true,
				},
				Locked:        true,
				LockedVersion: "1.2.2",
				ConvertPaks:   boolPtr(false),
			},
		},
		{
			// #269: the two new InstalledMod keys riding along on a listing
			// row for free - ModListing embeds InstalledMod, so `lmm list`
			// and the web UI's library both see them with no field of their
			// own. convert_paks is absent (a non-compile game).
			"mod_listing_external",
			core.ModListing{InstalledMod: jsonGoldenExternal},
		},
		{
			// ConvertPaks left nil - pak conversion does not apply at all
			// (a non-compile game), the common shape mod_listing above does
			// NOT cover (phase-end review Minor 8 / Unit N M3): the
			// omitempty tag must drop convert_paks entirely here, not
			// emit false or null.
			"mod_listing_not_applicable",
			core.ModListing{
				InstalledMod: domain.InstalledMod{
					Mod:          jsonGoldenMod,
					ProfileName:  "default",
					UpdatePolicy: domain.UpdateNotify,
					InstalledAt:  fixedTime,
					LinkMethod:   domain.LinkSymlink,
					Enabled:      true,
					Deployed:     true,
				},
				ConvertPaks: nil,
			},
		},
		{
			// #592: the effective category beside the embedded Mod's own
			// category (the source's id) and category_name.
			"mod_listing_category",
			core.ModListing{
				InstalledMod: domain.InstalledMod{
					Mod:          domain.Mod{ID: "42", SourceID: "nexusmods", Name: "Sample Mod", Version: "1.2.3", GameID: "skyrim-se", Category: "54", CategoryName: "Armour"},
					ProfileName:  "default",
					UpdatePolicy: domain.UpdateNotify,
					InstalledAt:  fixedTime,
					LinkMethod:   domain.LinkSymlink,
					Enabled:      true,
				},
				EffectiveCategory: "Favourites",
				CategorySource:    core.CategorySourceUser,
			},
		},
		{
			// #667: a lock the profile's collection holds.
			"mod_listing_locked_by_collection",
			core.ModListing{
				InstalledMod: domain.InstalledMod{
					Mod:          domain.Mod{ID: "42", SourceID: "nexusmods", Name: "Sample Mod", Version: "1.2.3", GameID: "skyrim-se"},
					ProfileName:  "default",
					UpdatePolicy: domain.UpdateNotify,
					InstalledAt:  fixedTime,
					LinkMethod:   domain.LinkSymlink,
					Enabled:      true,
				},
				Locked:             true,
				LockedVersion:      "1.2.3",
				LockedByCollection: true,
			},
		},
		{
			// #592: GroupModListByCategory's group; Name is "" for the
			// uncategorised group.
			"mod_category_group",
			core.ModCategoryGroup{Name: "Armour", Mods: []core.ModListing{{
				InstalledMod: domain.InstalledMod{
					Mod:         domain.Mod{ID: "42", SourceID: "nexusmods", Name: "Sample Mod", Version: "1.2.3", GameID: "skyrim-se", CategoryName: "Armour"},
					ProfileName: "default", UpdatePolicy: domain.UpdateNotify, InstalledAt: fixedTime, LinkMethod: domain.LinkSymlink,
				},
				EffectiveCategory: "Armour",
				CategorySource:    core.CategorySourceSource,
			}}},
		},
		{
			// #614: a FOMOD mod installed before lmm ran installers.
			"installed_detail_fomod_not_run",
			core.InstalledDetail{Version: "1.2.3", Profile: "default", UpdatePolicy: domain.UpdateNotify, FomodNotRun: true},
		},
		{
			// #689: files a fresh install set aside are still in the store,
			// for a mod that is no longer installed too.
			"mod_detail_has_set_aside",
			core.ModDetail{Mod: &domain.Mod{ID: "m1", SourceID: "nexusmods", Name: "Gone Mod", Version: "1.0", GameID: "g1"}, HasSetAside: true},
		},
		{
			// #592: the category on the installed block of `lmm mod show`.
			"installed_detail_category",
			core.InstalledDetail{
				Version: "1.2.3", Profile: "default", UpdatePolicy: domain.UpdateNotify,
				EffectiveCategory: "Armour", CategorySource: core.CategorySourceSource,
			},
		},
		{
			// Mods is deliberately left nil (no `omitempty` on the tag) to
			// pin that an empty listing marshals as "[]", not "null".
			"mod_list",
			core.ModList{GameID: "skyrim-se", Profile: "default", Mods: nil},
		},
		{
			// #440: a disabled ref the profile lists with no installed row.
			"mod_list_disabled_not_installed",
			core.ModList{
				GameID: "skyrim-se", Profile: "default", Mods: nil,
				DisabledNotInstalled: []domain.ModReference{
					{SourceID: "nexusmods", ModID: "12345", Version: "1.2.0", Disabled: true},
				},
			},
		},
		{
			// Profiles deliberately populated: ModList above already pins a
			// nil list field encoding as "[]", and what this type adds is
			// the game_id stamp beside the names.
			"profile_names",
			core.ProfileNames{GameID: "skyrim-se", Profiles: []string{"default", "survival"}},
		},
		{
			// `lmm profile list --json`'s document (#309): the same
			// ProfileSummary rows profile_summary/game_status pin, wrapped
			// with the game_id stamp - two profiles so both the default
			// marker and a non-default row are visible.
			"profile_listing",
			core.ProfileListing{GameID: "skyrim-se", Profiles: []core.ProfileSummary{
				{Name: "default", ModCount: 3, IsDefault: true},
				{Name: "survival", ModCount: 0, IsDefault: false},
			}},
		},
		{
			// Profiles deliberately left nil (no `omitempty` on the tag,
			// task A review round 1, Minor 6) to pin that a game with no
			// profiles marshals its listing as "[]", not "null" - the
			// game_summary/mod_list precedent above, for the one new list
			// document that lacked it.
			"profile_listing_empty",
			core.ProfileListing{GameID: "skyrim-se", Profiles: nil},
		},
		{
			// Profiles is deliberately left nil (no `omitempty` on the tag) to
			// pin that a game with no profiles marshals as "[]", not "null".
			"game_summary",
			core.GameSummary{
				Game:       jsonGoldenGame,
				LinkMethod: domain.LinkSymlink,
				Profiles:   nil,
				ModCount:   3,
				IsDefault:  true,
			},
		},
		{
			"status_report",
			core.StatusReport{Games: []core.GameSummary{{
				Game:       jsonGoldenGame,
				LinkMethod: domain.LinkSymlink,
				Profiles:   []string{"default", "hardcore"},
				ModCount:   3,
				IsDefault:  true,
			}}},
		},
		{
			"profile_summary",
			core.ProfileSummary{Name: "default", ModCount: 3, IsDefault: true},
		},
		{
			// #613: a collection profile names where it updates from.
			"profile_summary_collection_origin",
			core.ProfileSummary{Name: "coll", ModCount: 2, CollectionOrigin: core.CollectionFromURL},
		},
		{
			// `lmm game show-default --json`'s document (#309): the fully
			// populated shape - a game with no default set is the
			// zero-value core.DefaultGame{}, already covered by every
			// other golden's implicit "omitzero drops the key" pattern.
			"default_game",
			core.DefaultGame{Set: true, ID: "skyrim-se", Name: "Skyrim SE"},
		},
		{
			// EffectiveLinkMethod deliberately differs from LinkMethod (the
			// profile override case, #155), and every optional key is
			// populated, so the golden pins each key's wire shape rather than
			// being a plausible status (same convention as deploy_plan above).
			"game_status",
			core.GameStatus{
				Game:                jsonGoldenGame,
				LinkMethod:          domain.LinkSymlink,
				EffectiveLinkMethod: domain.LinkHardlink,
				LinkMethodSource:    "profile",
				ResolvedCachePath:   "/home/user/.local/share/lmm",
				Profiles:            []core.ProfileSummary{{Name: "default", ModCount: 3, IsDefault: true}},
				ActiveProfile:       "default",
				InstalledModCount:   3,
				EnabledModCount:     2,
				LastDeploy:          &fixedTime,
				ConversionFailures:  1,
			},
		},
		{
			// #269: the counts that let a readout say "3 installed
			// (2 tracked from Steam)" instead of implying lmm deployed
			// three mods it never touched.
			"game_status_external",
			core.GameStatus{
				Game:                jsonGoldenGame,
				LinkMethod:          domain.LinkSymlink,
				EffectiveLinkMethod: domain.LinkSymlink,
				LinkMethodSource:    "game",
				ResolvedCachePath:   "/home/user/.local/share/lmm",
				Profiles:            []core.ProfileSummary{{Name: "default", ModCount: 3, IsDefault: true}},
				ActiveProfile:       "default",
				InstalledModCount:   3,
				EnabledModCount:     3,
				ExternalCount:       2,
			},
		},
		{
			// #501: GameStatus with the launch member a Service with a
			// Launcher stamps - the Play button's source.
			"game_status_launch",
			core.GameStatus{
				Game:                jsonGoldenGame,
				LinkMethod:          domain.LinkSymlink,
				EffectiveLinkMethod: domain.LinkSymlink,
				LinkMethodSource:    "global",
				ResolvedCachePath:   "/home/user/.local/share/lmm",
				Profiles:            []core.ProfileSummary{{Name: "default", ModCount: 0, IsDefault: true}},
				ActiveProfile:       "default",
				Launch:              core.LaunchInfo{Method: "steam"},
			},
		},
		{
			// #606: GameStatus offering the adapter lmm's game catalog sets
			// the game up with, and what taking it means for the mods
			// already installed - the game page's note and confirmation.
			"game_status_suggested_adapter",
			core.GameStatus{
				Game:                jsonGoldenGame,
				LinkMethod:          domain.LinkSymlink,
				EffectiveLinkMethod: domain.LinkSymlink,
				LinkMethodSource:    "global",
				ResolvedCachePath:   "/home/user/.local/share/lmm",
				Profiles:            []core.ProfileSummary{{Name: "default", ModCount: 2, IsDefault: true}},
				ActiveProfile:       "default",
				InstalledModCount:   2,
				EnabledModCount:     2,
				SuggestedAdapter:    "bethesda",
				SuggestedAdapterWarning: "2 mod(s) already installed for this game keep the layout they were installed with; " +
					"only mods installed or updated after the switch get the bethesda adapter's layout. " +
					"To lay an installed mod out again, uninstall it (from every profile that has it) and install it again",
			},
		},
		{
			// #641: the drift summary, every reason set.
			"profile_drift",
			core.ProfileDrift{
				Profile: "default", NotInstalled: 1, Version: 2, ModType: 1, Files: 1,
				Fomod: 1, NotEnabled: 1, Unlisted: 3, SwitchedOff: 2, Overrides: 1,
				// #686: the directional counts' mods, by name.
				NotInstalledNames: []string{"ExploreForever"},
				UnlistedNames:     []string{"Extra One", "Extra Two", "Extra Three"},
				VersionNames:      []string{"Old Version", "Older Version"},
			},
		},
		{
			// #641: GameStatus for an active profile an apply would change -
			// what the web UI's Profile card offers Apply on.
			"game_status_drift",
			core.GameStatus{
				Game:                jsonGoldenGame,
				LinkMethod:          domain.LinkSymlink,
				EffectiveLinkMethod: domain.LinkSymlink,
				LinkMethodSource:    "global",
				ResolvedCachePath:   "/home/user/.local/share/lmm",
				Profiles:            []core.ProfileSummary{{Name: "default", ModCount: 3, IsDefault: true}},
				ActiveProfile:       "default",
				InstalledModCount:   2,
				EnabledModCount:     2,
				ProfileDrift:        &core.ProfileDrift{Profile: "default", NotInstalled: 1, Version: 2, Overrides: 1, NotInstalledNames: []string{"ExploreForever"}, VersionNames: []string{"Old Version", "Older Version"}},
			},
		},
		{
			// #606: one entry of lmm's game catalog - GET /api/v1/games/known's
			// row, the game editor's choices for `catalog:`.
			"known_game",
			core.KnownGame{Slug: "skyrim-se", Name: "Skyrim Special Edition", SteamAppID: "489830", Adapter: "bethesda"},
		},
		{
			"search_hit",
			core.SearchHit{Mod: jsonGoldenMod, Installed: true},
		},
		{
			// #420/#433: a Workshop hit - author keeps the creator's
			// steamid64 and author_name carries its persona name beside it;
			// updated_at is the date the search surfaces show.
			"search_hit_workshop",
			core.SearchHit{
				Mod: domain.Mod{
					ID: "3617086610", SourceID: "steamworkshop", Name: "Workshop Item",
					Version: "7987119735124793734", Author: "76561198000000000",
					AuthorName: "Cargo Captain", GameID: "1133870", UpdatedAt: fixedTime,
					DisplayVersion: "2026-08-27",
				},
				External: true,
			},
		},
		{
			// Warnings carries the structured SourceWarning (SourceID + the
			// error's message, never a pre-formatted line), and Mods is left
			// nil to pin that an empty result marshals as "[]", not "null".
			"search_report",
			core.SearchReport{
				GameID: "skyrim-se", Query: "armor",
				Mods:           nil,
				Warnings:       []core.SourceWarning{{SourceID: "curseforge", ErrorMessage: "network down"}},
				TotalResults:   0,
				AttemptedCount: 2,
				// #503: always present - the sort the hits are in and the
				// sorts a frontend may offer for this result.
				Sort:           domain.SortUpdated,
				SortsAvailable: []domain.SearchSort{domain.SortRelevance, domain.SortUpdated, domain.SortDownloads},
				// #383 (F1): omitempty, so the key only appears when a
				// searchable source really was skipped for want of a key.
				SkippedUnauthenticated: []string{"steamworkshop"},
			},
		},
		{
			// #651: one collection a search found; its url is the
			// reference `lmm profile import --nexus-collection` takes.
			"collection_hit",
			core.CollectionHit{SourceID: "nexusmods", ID: "tckf0m", Name: "Stardew Valley VERY Expanded", Author: "curator",
				Summary: "A curated list.", URL: "https://www.nexusmods.com/games/stardewvalley/collections/tckf0m",
				Endorsements: 4893, Downloads: 767891, Revision: 114, ModCount: 105, SizeBytes: 464703554,
				UpdatedAt: fixedTime},
		},
		{
			// #651: one page of a collection search. Author, summary and
			// updated_at are omitted when the source states none (the
			// second hit), and adult is always present.
			"collection_search_report",
			core.CollectionSearchReport{
				GameID: "stardew", SourceID: "nexusmods", Query: "expanded",
				Collections: []core.CollectionHit{
					{SourceID: "nexusmods", ID: "tckf0m", Name: "Stardew Valley VERY Expanded", Author: "curator",
						Summary: "A curated list.", URL: "https://www.nexusmods.com/games/stardewvalley/collections/tckf0m",
						Endorsements: 4893, Downloads: 767891, Revision: 114, ModCount: 105, SizeBytes: 464703554,
						UpdatedAt: fixedTime},
					{SourceID: "nexusmods", ID: "9cnwku", Name: "Expanded Xtardew Valley",
						URL: "https://www.nexusmods.com/games/stardewvalley/collections/9cnwku", Revision: 4, ModCount: 38,
						SizeBytes: 288269282, Adult: true},
				},
				TotalResults: 155, Sort: domain.SortPopular, SortsAvailable: domain.SearchSorts(),
				Page: 0, PageSize: 2, HasMore: true,
			},
		},
		{
			"game_list_entry",
			goldenGameListEntry,
		},
		{
			// #426: a game whose adapter lmm DERIVED - no `adapter` key,
			// because games.yaml has none, and `effective_adapter` naming
			// the one in use. A generic game omits the key, which is why
			// game_list_entry above is unchanged.
			"game_list_entry_effective_adapter",
			goldenGameEffectiveAdapter,
		},
		{
			// #413 re-review L2: a game every flow refuses uses no adapter,
			// so effective_adapter is absent and adapter_error says why -
			// rather than an absent effective_adapter alone, which reads
			// as generic-files.
			"game_list_entry_adapter_error",
			goldenGameAdapterError,
		},
		{
			"verify_report",
			core.VerifyReport{
				GameID: "skyrim-se", Profile: "default",
				Result: &core.VerifyResult{
					Findings: []core.VerifyFinding{{ModID: "42", ModName: "Sample Mod", FileID: "file-1", Status: "ok"}},
					Issues:   0, Warnings: 1, Checked: 1, HasFiles: true,
				},
			},
		},
		{
			"conflict",
			core.Conflict{RelativePath: "Data/textures/armor/mesh.dds", CurrentSourceID: "nexusmods", CurrentModID: "7"},
		},
		{
			"conflict_mod_ref",
			core.ConflictModRef{Key: "nexusmods:42", Name: "Sample Mod"},
		},
		{
			"profile_conflict",
			core.ProfileConflict{
				Path:            "Data/textures/armor/mesh.dds",
				Owner:           core.ConflictModRef{Key: "nexusmods:42", Name: "Sample Mod"},
				AlsoIn:          []core.ConflictModRef{{Key: "nexusmods:7", Name: "Other Mod"}},
				LoadOrderWinner: core.ConflictModRef{Key: "nexusmods:7", Name: "Other Mod"},
				Stale:           true,
			},
		},
		{
			// Conflicts deliberately left nil (no `omitempty` on the tag):
			// a profile with nothing to report must marshal as "[]", which
			// is what `lmm conflicts --json` emits for both an empty profile
			// and a clean one.
			"conflict_report",
			core.ConflictReport{GameID: "skyrim-se", Profile: "default", Conflicts: nil},
		},
		{
			// #668: a known (intended) conflict - its winner is marked over
			// every other provider.
			"profile_conflict_known",
			core.ProfileConflict{
				Path:            "archive/pc/mod/basegame.archive",
				Owner:           core.ConflictModRef{Key: "nexusmods:7", Name: "Other Mod"},
				AlsoIn:          []core.ConflictModRef{{Key: "nexusmods:42", Name: "Sample Mod"}},
				LoadOrderWinner: core.ConflictModRef{Key: "nexusmods:7", Name: "Other Mod"},
				Known:           true,
			},
		},
		{
			"conflict_pair",
			core.ConflictPair{Winner: "nexusmods:7", Loser: "42"},
		},
		{
			// #668: a mark that replaced the pair's old direction.
			"known_conflicts_result",
			core.KnownConflictsResult{
				GameID: "cyberpunk2077", Profile: "default",
				Added:   domain.KnownConflicts{{Winner: "nexusmods:7", Loser: "nexusmods:42", Origin: domain.KnownConflictUser}},
				Removed: domain.KnownConflicts{{Winner: "nexusmods:42", Loser: "nexusmods:7", Origin: domain.KnownConflictCollection}},
				KnownConflicts: domain.KnownConflicts{
					{Winner: "nexusmods:9", Loser: "nexusmods:7", Origin: domain.KnownConflictCollection},
					{Winner: "nexusmods:7", Loser: "nexusmods:42", Origin: domain.KnownConflictUser},
				},
			},
		},
		{
			// #668: an unmark that found nothing to remove - every list is [].
			"known_conflicts_result_empty",
			core.KnownConflictsResult{GameID: "cyberpunk2077", Profile: "default",
				Added: domain.KnownConflicts{}, Removed: domain.KnownConflicts{}, KnownConflicts: domain.KnownConflicts{}},
		},
		{
			"download_result",
			core.DownloadResult{Path: "/cache/g/src-1/1.0/file.zip", Size: 1234, Checksum: "md5", SHA256: "abc"},
		},
		{
			"import_result",
			core.ImportResult{
				Mod: &jsonGoldenMod, FilesExtracted: 4, LinkedSource: "nexusmods",
				AutoDetected: true, RetainedFileID: "sample-mod.exmodz",
			},
		},
		{
			"scan_result",
			core.ScanResult{
				FilePath: "/home/user/Downloads/sample-mod-1.2.3.zip", FileName: "sample-mod-1.2.3.zip",
				Mod: &jsonGoldenMod, MatchedSource: "nexusmods", AlreadyTracked: true,
				// #685: the installed mod a tracked entry belongs to.
				TrackedBy: "Sample Mod",
				ResolvedFile: &domain.DownloadableFile{
					ID: "file-1", Name: "Main File", FileName: "sample-mod-1.2.3.zip", Version: "1.2.3",
					Size: 104857600, IsPrimary: true,
				},
			},
		},
		{
			// Updates deliberately left nil (no `omitempty` on the tag) to
			// pin that a check with nothing to report marshals as "[]", not
			// "null", and ErrorMessage left empty to pin that a COMPLETE
			// check carries no "error" key at all.
			"update_check_report",
			core.UpdateCheckReport{
				GameID:  "skyrim-se",
				Profile: "default",
				Updates: nil,
				Skipped: core.UpdateSkips{Pinned: 2, Local: 1},
			},
		},
		{
			// #672: a check that answered most mods from their record,
			// because their source said they had not changed.
			"update_check_report_unchanged",
			core.UpdateCheckReport{
				GameID:    "skyrim-se",
				Profile:   "default",
				Updates:   nil,
				Skipped:   core.UpdateSkips{Pinned: 2},
				Unchanged: 340,
			},
		},
		{
			// #269/#538: the external keys, all populated - an update for
			// a Workshop item, one tracked item Steam no longer lists, and
			// the warning a partly unreadable Steam manifest leaves.
			"update_check_report_external",
			core.UpdateCheckReport{
				GameID:   "space-engineers-2",
				Profile:  "default",
				Updates:  []domain.Update{{InstalledMod: jsonGoldenExternal, NewVersion: "8100000000000000001"}},
				Skipped:  core.UpdateSkips{},
				External: 1,
				ExternalMissing: []core.ExternalModRef{
					{SourceID: "steamworkshop", ModID: "3512001122", Name: "Unsubscribed Item"},
				},
				Warnings: []string{"/steam/steamapps/workshop/appworkshop_1133870.acf: unbalanced braces"},
			},
		},
		{
			"external_mod_ref",
			core.ExternalModRef{SourceID: "steamworkshop", ModID: "3512001122", Name: "Unsubscribed Item"},
		},
		{
			// #539: installed mods their source's catalog no longer has -
			// reported beside the updates the rest of the check found.
			"update_check_report_catalog_missing",
			core.UpdateCheckReport{
				GameID:  "icarus",
				Profile: "default",
				Updates: []domain.Update{},
				Skipped: core.UpdateSkips{},
				CatalogMissing: []core.CatalogModRef{
					{SourceID: "icarus", ModID: "dLs3nvmWj5uOPnXxezGe", Name: "Bear Mount"},
				},
			},
		},
		{
			// #582: a check a source refused for want of a key names that
			// source beside the error text, so a frontend can link to where
			// its key is set.
			"update_check_report_auth_required",
			core.UpdateCheckReport{
				GameID:       "wow",
				Profile:      "default",
				Updates:      []domain.Update{},
				Skipped:      core.UpdateSkips{},
				ErrorMessage: "update check had 1 source error(s): source curseforge: authentication required: CurseForge API key required",
				AuthRequired: []string{"curseforge"},
			},
		},
		{
			// #542: an update the user skipped is reported apart from the
			// updates offered, and counted in skipped.updates.
			"update_check_report_skipped_updates",
			core.UpdateCheckReport{
				GameID:  "skyrim-se",
				Profile: "default",
				Updates: []domain.Update{},
				Skipped: core.UpdateSkips{Updates: 1},
				SkippedUpdates: []domain.Update{{
					InstalledMod: domain.InstalledMod{
						Mod:         domain.Mod{ID: "42", SourceID: "nexusmods", Name: "Sample Mod", Version: "1.2.3", GameID: "skyrim-se"},
						ProfileName: "default", InstalledAt: fixedTime, UpdatePolicy: domain.UpdateNotify, SkippedVersion: "1.3.0",
					},
					NewVersion: "1.3.0",
				}},
			},
		},
		{
			// #667: the collection-locked mods are counted, not listed.
			"update_check_report_collection_locked",
			core.UpdateCheckReport{
				GameID:  "cyberpunk2077",
				Profile: "Welcome to Night City",
				Updates: []domain.Update{},
				Skipped: core.UpdateSkips{Locked: 352, Collection: "Welcome to Night City", CollectionSync: true},
			},
		},
		{
			// #673: the collection checked as the update unit, with a newer
			// revision out.
			"update_check_report_collection_revision",
			core.UpdateCheckReport{
				GameID:  "cyberpunk2077",
				Profile: "Welcome to Night City",
				Updates: []domain.Update{},
				Skipped: core.UpdateSkips{Locked: 352, Collection: "Welcome to Night City", CollectionSync: true},
				CollectionRevision: &core.CollectionRevisionStatus{
					Name: "Welcome to Night City", Origin: core.CollectionOriginSource, SourceID: "nexusmods",
					Installed: 30, Latest: 31, Available: true, Checked: true, Sync: true,
				},
			},
		},
		{
			"collection_revision_status",
			core.CollectionRevisionStatus{
				Name: "Welcome to Night City", Origin: core.CollectionOriginSource, SourceID: "nexusmods",
				Installed: 31, Latest: 31, Checked: true, Sync: true,
			},
		},
		{
			// #673: an .lmmc address is not asked; the sync plan fetches it.
			"collection_revision_status_unchecked",
			core.CollectionRevisionStatus{
				Name: "Shared Setup", Origin: core.CollectionOriginURL, Installed: 2,
				Reason: core.CollectionUncheckedURL, Sync: true,
			},
		},
		{
			// #674: an .lmmc address, checked by a conditional GET.
			"collection_revision_status_url",
			core.CollectionRevisionStatus{
				Name: "Shared Setup", Origin: core.CollectionOriginURL, Installed: 1, Latest: 2,
				Available: true, Checked: true, Sync: true,
			},
		},
		{
			// #674 review: the address's document carries no version.
			"collection_revision_status_latest_unknown",
			core.CollectionRevisionStatus{
				Name: "Shared Setup", Origin: core.CollectionOriginURL, Installed: 1,
				Checked: true, LatestUnknown: true, Sync: true,
			},
		},
		{
			// #673 review: the source is holding requests (#671).
			"collection_revision_status_held",
			core.CollectionRevisionStatus{
				Name: "Welcome to Night City", Origin: core.CollectionOriginSource, SourceID: "nexusmods",
				Installed: 30, Error: "not asking NexusMods again until 14:03:00: rate limited",
				HeldUntil: fixedTime, HeldBy: "NexusMods", Sync: true,
			},
		},
		{
			// #673 review: no installed revision to compare against.
			"collection_revision_status_installed_unknown",
			core.CollectionRevisionStatus{
				Name: "Welcome to Night City", Origin: core.CollectionOriginSource, SourceID: "nexusmods",
				Latest: 31, InstalledUnknown: true, Checked: true, Sync: true,
			},
		},
		{
			// #673: the request failed; the mods' check did not.
			"collection_revision_status_error",
			core.CollectionRevisionStatus{
				Name: "Welcome to Night City", Origin: core.CollectionOriginSource, SourceID: "nexusmods",
				Installed: 30, Error: "checking NexusMods collection iszwwe: rate limited", Sync: true,
			},
		},
		{
			"catalog_mod_ref",
			core.CatalogModRef{SourceID: "icarus", ModID: "dLs3nvmWj5uOPnXxezGe", Name: "Bear Mount"},
		},
		{
			// #590: a gone mod with the likely new ID of it republished.
			"catalog_mod_ref_successors",
			core.CatalogModRef{SourceID: "icarus", ModID: "dLs3nvmWj5uOPnXxezGe", Name: "Larger Resource Stacks",
				Successors: []core.CatalogSuccessor{{ModID: "8m1z04vNo2CCdKcD2C0H", Name: "Larger Resource Stacks", Author: "Donovan", Version: "1.2.0"}}},
		},
		{
			"catalog_successor",
			core.CatalogSuccessor{ModID: "8m1z04vNo2CCdKcD2C0H", Name: "Larger Resource Stacks", Author: "Donovan", Version: "1.2.0"},
		},
		{
			// #590: a gone mod of a source with unstable IDs, re-linked on
			// its own to its one successor.
			"catalog_relinked",
			core.CatalogRelinked{SourceID: "icarus", FromModID: "dLs3nvmWj5uOPnXxezGe", ToModID: "8m1z04vNo2CCdKcD2C0H", Name: "Larger Resource Stacks",
				Message:  "Larger Resource Stacks moved to a new ID in Icarus (Project Daedalus); re-linked (dLs3nvmWj5uOPnXxezGe -> 8m1z04vNo2CCdKcD2C0H)",
				Warnings: []string{"could not sync merged pak: game running"}},
		},
		{
			// #590: the automatic re-link on a check's report - one
			// running in a job, one already made.
			"catalog_auto_relink",
			core.CatalogAutoRelink{JobID: "j-1", Mods: []string{"icarus:aaaa"},
				Relinked: []core.CatalogRelinked{{SourceID: "icarus", FromModID: "dLs3nvmWj5uOPnXxezGe", ToModID: "8m1z04vNo2CCdKcD2C0H", Name: "Larger Resource Stacks",
					Message: "Larger Resource Stacks moved to a new ID in Icarus (Project Daedalus); re-linked (dLs3nvmWj5uOPnXxezGe -> 8m1z04vNo2CCdKcD2C0H)"}}},
		},
		{
			"auto_relink_failure",
			core.AutoRelinkFailure{Mod: "icarus:bbbb", Name: "Bear Mount", ToModID: "cccc", Error: "moving installed record: database is locked"},
		},
		{
			// #590: the automatic re-link job's result.
			"auto_relink_result",
			core.AutoRelinkResult{
				Relinked: []core.CatalogRelinked{{SourceID: "icarus", FromModID: "dLs3nvmWj5uOPnXxezGe", ToModID: "8m1z04vNo2CCdKcD2C0H", Name: "Larger Resource Stacks",
					Message: "Larger Resource Stacks moved to a new ID in Icarus (Project Daedalus); re-linked (dLs3nvmWj5uOPnXxezGe -> 8m1z04vNo2CCdKcD2C0H)"}},
				Failed: []core.AutoRelinkFailure{{Mod: "icarus:bbbb", Name: "Bear Mount", ToModID: "cccc", Error: "source \"icarus\" is not configured for Icarus"}},
			},
		},
		{
			"update_skips",
			core.UpdateSkips{Pinned: 3, Local: 2},
		},
		{
			// #667: the mods a collection locks were not checked; the
			// collection is named, and records an origin to sync from.
			"update_skips_collection_locked",
			core.UpdateSkips{Pinned: 1, Locked: 352, Collection: "Welcome to Night City", CollectionSync: true},
		},
		{
			// #667: `lmm update --skip-all --json`, POST
			// /api/v1/updates/skip-all (and unskip-all, the same shape).
			"update_skip_all_result",
			core.UpdateSkipAllResult{
				GameID: "skyrim-se", Profile: "default",
				Mods:    []core.SkippedUpdateRef{{SourceID: "nexusmods", ModID: "42", Name: "Sample Mod", Version: "1.3.0"}},
				Applied: 1,
			},
		},
		{
			// #667 review: the web UI's rows, one of which no longer applied.
			"update_skip_all_result_not_applied",
			core.UpdateSkipAllResult{
				GameID: "skyrim-se", Profile: "default",
				Mods:       []core.SkippedUpdateRef{{SourceID: "nexusmods", ModID: "42", Name: "Sample Mod", Version: "1.3.0"}},
				Applied:    1,
				NotApplied: 1,
			},
		},
		{
			// #667 review: one row of POST /api/v1/updates/skip-all's body.
			"update_skip_item",
			core.UpdateSkipItem{SourceID: "nexusmods", ModID: "42", NewVersion: "1.3.0"},
		},
		{
			"skipped_update_ref",
			core.SkippedUpdateRef{SourceID: "nexusmods", ModID: "42", Name: "Sample Mod", Version: "1.3.0"},
		},
		{
			// #667: nothing to skip is an empty list, never null.
			"update_skip_all_result_empty",
			core.UpdateSkipAllResult{GameID: "skyrim-se", Profile: "default", Mods: []core.SkippedUpdateRef{}},
		},
		{
			"hook_result",
			core.HookResult{Stdout: "hook completed\n", Stderr: "warning: deprecated option used\n", ExitCode: 1},
		},
		{
			// Missing is deliberately left nil to pin that a nil slice
			// marshals as "[]", not "null" - Installed/AlreadyCached/
			// NeedsRedownload (also non-omitempty) each carry an entry
			// instead.
			"import_plan",
			core.ImportPlan{
				Profile: &domain.Profile{
					Name: "default", GameID: "skyrim-se",
					Mods:       []domain.ModReference{{SourceID: "nexusmods", ModID: "42", Version: "1.2.3"}},
					LinkMethod: domain.LinkSymlink,
				},
				Installed: []domain.ModReference{{SourceID: "nexusmods", ModID: "42", Version: "1.2.3"}},
				// #371: a mod installed under some OTHER profile - its bytes
				// are cached, so this import writes the row without
				// downloading anything.
				AlreadyCached:   []domain.ModReference{{SourceID: "nexusmods", ModID: "13", Version: "2.0.0"}},
				NeedsRedownload: []domain.ModReference{{SourceID: "nexusmods", ModID: "7", Version: "1.0.0"}},
				Missing:         nil,
				Exists:          true,
			},
		},
		{
			"profile_import_result",
			core.ProfileImportResult{
				ProfileName: "default", Installed: 3, Failed: 1, Skipped: 1,
				Warnings: []string{"could not install nexusmods:99"},
				Notes:    []string{"created profile default"},
				// #308: the structured half of Warnings above - same
				// information, without a consumer having to parse
				// "source:mod: reason" back apart.
				Failures: []core.ItemFailure{
					{SourceID: "nexusmods", ModID: "99", Name: "Sample Mod", Reason: "failed to fetch mod: upstream timeout"},
				},
			},
		},
		{
			// #608: a profile imported from a source's collection names it.
			"profile_summary_collection",
			core.ProfileSummary{Name: "Essential Mods", ModCount: 2,
				Collection: &domain.CollectionOrigin{SourceID: "nexusmods", Slug: "xk05aw", Revision: 325}},
		},
		{
			// #608: a fill plan - one match, every pending and ignored kind.
			"profile_fill_plan",
			core.ProfileFillPlan{
				Profile: "Essential Mods", GameID: "skyrim-se",
				Collection: &domain.CollectionOrigin{SourceID: "nexusmods", Slug: "xk05aw", Revision: 325},
				Matched: []core.FillMatch{{
					SourceID: "nexusmods", ModID: "30379", Name: "SKSE64", Version: "2.2.6", ModType: "dinput",
					Files:     []core.FillFile{{FileID: "400000", FileName: "SKSE64", Size: 612345, MD5: "0123456789abcdef0123456789abcdef", Archive: "skse64_2_02_06.7z"}},
					Installer: true, AutoUpdate: true,
				}},
				Pending: []core.FillPending{
					{SourceID: "nexusmods", ModID: "3863", Name: "SkyUI", Version: "5.2",
						Files: []core.FillFile{{FileID: "1", Size: 2048, MD5: "fedcba9876543210fedcba9876543210"}}, Reason: core.FillNoArchive},
					{SourceID: "nexusmods", ModID: "12604", Files: []core.FillFile{}, Reason: core.FillNoChecksum},
				},
				Ignored: []core.FillIgnored{
					{Name: "SkyUI_5_2.7z", Size: 2048, Reason: core.FillIgnoredChecksumMismatch},
				},
				Scanned: 4, Hashed: 2, RecordedOnly: true, ActiveProfile: "default",
				IgnoredCounts: []core.FillIgnoredCount{{Reason: core.FillIgnoredNoMatch, Count: 12}, {Reason: core.FillIgnoredSymlink, Count: 1}},
				Notes:         []string{"The curator wants these on their newest file, but they are locked, so they stay on the installed file: SkyUI."},
			},
		},
		{
			// #608: the fill plan's parts on their own.
			"fill_file",
			core.FillFile{FileID: "1", FileName: "SkyUI", Size: 2048, MD5: "fedcba9876543210fedcba9876543210", Archive: "SkyUI_5_2.7z"},
		},
		{
			"fill_match",
			core.FillMatch{SourceID: "nexusmods", ModID: "3863", Name: "SkyUI", Version: "5.2",
				Files: []core.FillFile{{FileID: "1", Size: 2048, MD5: "fedcba9876543210fedcba9876543210", Archive: "SkyUI_5_2.7z"}}},
		},
		{
			"fill_pending",
			core.FillPending{SourceID: "nexusmods", ModID: "3863", Name: "SkyUI", Version: "5.2",
				Files:  []core.FillFile{{FileID: "1", Size: 2048, MD5: "fedcba9876543210fedcba9876543210"}, {FileID: "2", Size: 10, MD5: "00112233445566778899aabbccddeeff", Archive: "patch.7z"}},
				Reason: core.FillPartial},
		},
		{
			"fill_ignored_count",
			core.FillIgnoredCount{Reason: core.FillIgnoredNoMatch, Count: 12},
		},
		{
			"fill_ignored",
			core.FillIgnored{Name: "SkyUI_5_2.7z", Size: 2048, Reason: core.FillIgnoredChecksumMismatch},
		},
		{
			// #608: an empty fill plan's lists are [], never null.
			"profile_fill_plan_empty",
			core.ProfileFillPlan{Profile: "p", GameID: "g", Matched: []core.FillMatch{}, Pending: []core.FillPending{}, Ignored: []core.FillIgnored{}},
		},
		{
			// #608: a fill's outcome.
			"profile_fill_result",
			core.ProfileFillResult{
				Profile: "Essential Mods", Installed: 2, Failed: 1, Remaining: 3,
				Warnings: []string{"could not set nexusmods:1 to update automatically: database is locked"},
				Notes:    []string{"1 mod(s) the curator wants on their newest file were installed at the tested file and set to update automatically."},
				Failures: []core.ItemFailure{{SourceID: "nexusmods", ModID: "99", Name: "Sample Mod",
					Reason: "installing from sample.7z failed: sample.7z changed since the fill was planned"}},
			},
		},
		{
			// Every optional key is populated (Update, RecompileNeeded,
			// Changelog, Refusal all together) - on a real plan RecompileNeeded
			// and a version-bump Update never co-occur, but the golden's job is
			// to pin each key's wire shape, not to be a plausible plan (same
			// convention as install_plan/install_plan_entry above).
			"update_plan",
			core.UpdatePlan{
				Mod: domain.InstalledMod{
					Mod:         domain.Mod{ID: "42", SourceID: "nexusmods", Name: "Sample Mod", Version: "1.2.2", GameID: "skyrim-se", UpdatedAt: fixedTime},
					ProfileName: "default", InstalledAt: fixedTime, UpdatePolicy: domain.UpdateNotify,
				},
				Locked:        true,
				LockedVersion: "1.2.2",
				Pinned:        false,
				Update: &domain.Update{
					InstalledMod: domain.InstalledMod{
						Mod:         domain.Mod{ID: "42", SourceID: "nexusmods", Name: "Sample Mod", Version: "1.2.2", GameID: "skyrim-se", UpdatedAt: fixedTime},
						ProfileName: "default", InstalledAt: fixedTime, UpdatePolicy: domain.UpdateNotify,
					},
					NewVersion: "1.2.3",
					Changelog:  "Fixed a crash on load.",
				},
				RecompileNeeded: true,
				Changelog:       "Fixed a crash on load.",
				Refusal:         "Sample Mod is locked at v1.2.2 in profile default - unlock with 'lmm mod unlock -s nexusmods -p default 42' first",
			},
		},
		{
			// #530: every optional key populated - a mismatch carries both
			// the advertised and the matched file, the normalised-match flag,
			// a lock refusal and a hook. The unexported marker/fingerprint/
			// snapshot fields must not appear at all.
			"update_from_archive_plan",
			core.UpdateFromArchivePlan{
				Archive:     "/downloads/Sample-Mod-Classic-1.2.3 (1).zip",
				ArchiveName: "Sample-Mod-Classic-1.2.3 (1).zip",
				Mod: domain.InstalledMod{
					Mod:         domain.Mod{ID: "42", SourceID: "curseforge", Name: "Sample Mod", Version: "1.2.2", GameID: "skyrim-se", UpdatedAt: fixedTime},
					ProfileName: "default", InstalledAt: fixedTime, UpdatePolicy: domain.UpdateNotify,
				},
				FromVersion:     "1.2.2",
				ToVersion:       "1.2.3",
				FileIDs:         []string{"5002"},
				Match:           core.ArchiveMatchMismatch,
				MatchedFile:     &core.ArchiveFileRef{ID: "5002", FileName: "Sample-Mod-Classic-1.2.3.zip", Version: "1.2.3"},
				MatchNormalized: true,
				Advertised:      &core.ArchiveFileRef{ID: "5001", FileName: "Sample-Mod-1.2.3.zip", Version: "1.2.3"},
				Locked:          true,
				LockedVersion:   "1.2.2",
				Refusal:         "Sample Mod is locked at v1.2.2 in profile default - unlock with 'lmm mod unlock -s curseforge -p default 42' first",
				Files:           []string{"SampleMod/SampleMod.esp"},
				Hooks:           []string{"install.before_each"},
				Warnings:        []string{"could not check curseforge for an update: request timed out"},
			},
		},
		{
			// #680: a name three listed files share, told apart by the
			// archive's checksum - same_name, matched_by and match_note are
			// present only then.
			"update_from_archive_plan_same_name",
			core.UpdateFromArchivePlan{
				Archive:     "/downloads/TradeSkillMaster.zip",
				ArchiveName: "TradeSkillMaster.zip",
				Mod: domain.InstalledMod{
					Mod:         domain.Mod{ID: "42", SourceID: "curseforge", Name: "TradeSkillMaster", Version: "4.15.6", GameID: "wow", UpdatedAt: fixedTime},
					ProfileName: "default", InstalledAt: fixedTime, UpdatePolicy: domain.UpdateNotify,
				},
				FromVersion: "4.15.6", ToVersion: "4.15.9", FileIDs: []string{"5001"},
				Match:       core.ArchiveMatchAdvertised,
				MatchedFile: &core.ArchiveFileRef{ID: "5001", FileName: "TradeSkillMaster.zip", Version: "4.15.9"},
				SameName: []core.ArchiveFileRef{
					{ID: "5001", FileName: "TradeSkillMaster.zip", Version: "4.15.9"},
					{ID: "5000", FileName: "TradeSkillMaster.zip", Version: "4.15.8"},
					{ID: "4999", FileName: "TradeSkillMaster.zip", Version: "4.15.7"},
				},
				MatchedBy:  core.MatchedByChecksum,
				MatchNote:  "3 of the source's files are named TradeSkillMaster.zip, and this archive's checksum identifies it as v4.15.9 (file 5001), the update the source advertised",
				Advertised: &core.ArchiveFileRef{ID: "5001", FileName: "TradeSkillMaster.zip", Version: "4.15.9"},
				Files:      []string{"TradeSkillMaster/TradeSkillMaster.lua"}, Hooks: []string{}, Warnings: []string{},
			},
		},
		{
			// #680: an install from a file whose name two listed files
			// share and whose content cannot tell them apart - "ambiguous",
			// no matched file, both still candidates.
			"import_archive_plan_install_ambiguous",
			core.ImportArchivePlan{
				Archive:      "/downloads/TradeSkillMaster.zip",
				Mod:          jsonGoldenMod,
				LinkedSource: "curseforge",
				Files:        []string{"TradeSkillMaster/TradeSkillMaster.lua"},
				Conflicts:    []core.Conflict{},
				Hooks:        []string{},
				Match:        core.ArchiveMatchAmbiguous,
				Expected:     &core.ArchiveFileRef{ID: "5001", FileName: "TradeSkillMaster.zip", Version: "4.15.9"},
				SameName: []core.ArchiveFileRef{
					{ID: "5001", FileName: "TradeSkillMaster.zip", Version: "4.15.9"},
					{ID: "5000", FileName: "TradeSkillMaster.zip", Version: "4.15.8"},
				},
				Candidates: []core.ArchiveFileRef{
					{ID: "5001", FileName: "TradeSkillMaster.zip", Version: "4.15.9"},
					{ID: "5000", FileName: "TradeSkillMaster.zip", Version: "4.15.8"},
				},
				MatchNote: "2 of the source's files are named TradeSkillMaster.zip, and lmm could not tell which one this is from what the source declares about them - it may be v4.15.9 (file 5001), the file lmm would install; no file ID is recorded, so future update checks compare versions only",
				Warnings:  []string{},
			},
		},
		{
			// #530: ArchiveFileRef alone - the advertised/matched file
			// reference both the plan and ArchiveMismatchError's details
			// carry. Version is omitempty: a source with no file labels.
			"archive_file_ref",
			core.ArchiveFileRef{ID: "5001", FileName: "Sample-Mod-1.2.3.zip"},
		},
		{
			// #269: what a workshop scan says - the app, the libraries it
			// was found in, and the items themselves. Warnings left empty
			// to pin that its omitempty drops the key on a clean scan.
			"workshop_scan",
			core.WorkshopScan{
				GameID:    "space-engineers-2",
				AppID:     "1133870",
				Libraries: []string{"/home/user/.steam/steam"},
				Items: []domain.WorkshopItem{{
					FileID:      "3617086610",
					Path:        "/home/user/.steam/steam/steamapps/workshop/content/1133870/3617086610",
					SizeOnDisk:  572330,
					Manifest:    "7987119735124793734",
					TimeUpdated: 1764767935,
				}},
				Tracked:   1,
				Untracked: 1,
			},
		},
		{
			// One entry Steam described in full. Its ACF facts and its
			// metadata are separate keys on purpose: the manifest is what
			// is on disk, the mod is what Steam publishes about it.
			"workshop_adopt_entry",
			core.WorkshopAdoptEntry{
				FileID:      "3617086610",
				Path:        "/home/user/.steam/steam/steamapps/workshop/content/1133870/3617086610",
				SizeOnDisk:  572330,
				Manifest:    "7987119735124793734",
				TimeUpdated: 1764767935,
				Mod: &domain.Mod{
					ID: "3617086610", SourceID: "steamworkshop", Name: "Sample Workshop Item",
					Version: "7987119735124793734", Author: "76561198000000000",
					GameID: "space-engineers-2", Category: "Blueprint", UpdatedAt: fixedTime,
					SourceURL: "https://steamcommunity.com/sharedfiles/filedetails/?id=3617086610",
				},
			},
		},
		{
			// A plan carrying one describable entry and one Steam refuses to
			// describe - the golden's job is to pin every key's wire shape,
			// including the unavailable/note pair, not to be a plausible
			// plan. The unexported snapshot field must not appear at all.
			"workshop_adopt_plan",
			core.WorkshopAdoptPlan{
				GameID:  "space-engineers-2",
				Profile: "default",
				Scan: &core.WorkshopScan{
					GameID: "space-engineers-2", AppID: "1133870",
					Libraries: []string{"/home/user/.steam/steam"},
					Items:     []domain.WorkshopItem{},
					Untracked: 2,
					Warnings:  []string{"could not fetch Steam metadata (items are still adoptable): timeout"},
				},
				Entries: []core.WorkshopAdoptEntry{
					{
						FileID: "3617086610", Manifest: "7987119735124793734", TimeUpdated: 1764767935,
						Path: "/home/user/.steam/steam/steamapps/workshop/content/1133870/3617086610",
					},
					{
						FileID:      "2900001111",
						Path:        "/home/user/.steam/steam/steamapps/workshop/content/1133870/2900001111",
						Unavailable: true,
						Note:        "Steam does not describe this item - it may be delisted, deleted or private",
					},
				},
			},
		},
		{
			"workshop_adopt_result",
			core.WorkshopAdoptResult{
				Adopted:  28,
				Skipped:  1,
				Failed:   1,
				Warnings: []string{"Workshop item 2900001111: could not update profile: profile is read-only"},
			},
		},
		{
			// #269 W2: the collection document. It rides on ImportPlan
			// (below) and is the `collection` half of the combined
			// --workshop-collection --json document
			// (workshop_collection_import_result). One item of each kind -
			// already adopted from a Steam subscription, and one the user
			// has to subscribe to first.
			"workshop_collection",
			core.WorkshopCollection{
				SourceID:     "steamworkshop",
				CollectionID: "2500900001",
				Name:         "Cargo Ships",
				URL:          "https://steamcommunity.com/sharedfiles/filedetails/?id=2500900001",
				GameID:       "space-engineers-2",
				ProfileName:  "cargo-ships",
				Items: []core.WorkshopCollectionItem{
					{
						FileID: "3617086610", Name: "Sample Workshop Item",
						URL:     "https://steamcommunity.com/sharedfiles/filedetails/?id=3617086610",
						Tracked: true,
					},
					{
						FileID: "3512001122", Name: "Second Workshop Item",
						URL:  "https://steamcommunity.com/sharedfiles/filedetails/?id=3512001122",
						Note: "subscribe in Steam and re-run `lmm import --workshop`",
					},
				},
				Tracked:       1,
				NotSubscribed: 1,
			},
		},
		{
			// One row of the collection above, on its own: an item the user
			// is NOT subscribed to, which is the shape carrying the note.
			"workshop_collection_item",
			core.WorkshopCollectionItem{
				FileID: "3512001122",
				Name:   "Second Workshop Item",
				URL:    "https://steamcommunity.com/sharedfiles/filedetails/?id=3512001122",
				Note:   "subscribe in Steam and re-run `lmm import --workshop`",
			},
		},
		{
			// The plan half: an ordinary ImportPlan whose refs are Workshop
			// items, carrying the collection. Its buckets pin #365's two
			// additive display fields - external, and the revision timestamp
			// a renderer shows INSTEAD of the 19-digit content id in
			// Version. Missing is nil, as import_plan's is, so the "[]" not
			// "null" rule stays pinned here too.
			"profile_import_workshop_plan",
			core.ImportPlan{
				Profile: &domain.Profile{
					Name: "cargo-ships", GameID: "space-engineers-2",
					Mods: []domain.ModReference{
						{SourceID: "steamworkshop", ModID: "3617086610", External: true, UpdatedAt: fixedTime},
						{SourceID: "steamworkshop", ModID: "3512001122", External: true},
					},
					LinkMethod: domain.LinkSymlink,
				},
				Installed: []domain.ModReference{
					{SourceID: "steamworkshop", ModID: "3617086610", Version: "7987119735124793734", External: true, UpdatedAt: fixedTime},
				},
				NeedsRedownload: []domain.ModReference{},
				Missing: []domain.ModReference{
					{SourceID: "steamworkshop", ModID: "3512001122", External: true},
				},
				WorkshopCollection: &core.WorkshopCollection{
					SourceID: "steamworkshop", CollectionID: "2500900001", Name: "Cargo Ships",
					GameID: "space-engineers-2", ProfileName: "cargo-ships",
					Items: []core.WorkshopCollectionItem{
						{FileID: "3617086610", Name: "Sample Workshop Item", Tracked: true},
						{FileID: "3512001122", Note: "subscribe in Steam and re-run `lmm import --workshop`"},
					},
					Tracked: 1, NotSubscribed: 1,
				},
			},
		},
		{
			// #621: one item of an lmm collection import plan - with, and
			// below without, the source this machine lacks.
			"collection_import_item",
			core.CollectionImportItem{
				SourceID: "custom-src", ModID: "42", Name: "Much Better Ammo", Version: "1.8.0",
				Unavailable: `lmm has no source "custom-src" here; add it, then re-import (a collection never carries a custom source's definition: ask its author for it)`,
			},
		},
		{
			// #615: an item whose collection records FOMOD installer
			// choices, as the plan shows them.
			"collection_import_item_installer_choices",
			core.CollectionImportItem{
				SourceID: "nexusmods", ModID: "12604", Name: "Sample Mod", Version: "1.0",
				InstallerChoices: []string{"Main Files > Texture Resolution: 2K", "Main Files > Patches: none"},
			},
		},
		{
			"import_hook",
			core.ImportHook{Hook: "install.after_all", Command: "/home/author/bin/after.sh"},
		},
		{
			// #621's override gate: an override of an imported document
			// that does not target a text config file.
			"restricted_override",
			core.RestrictedOverride{Path: "bin/x64/version.dll", Reason: "not a text config file (.cfg, .conf, .config, .cvars, .ini, .json, .lsx, .ltx, .properties, .ron, .toml, .txt, .xml, .yaml, .yml); imported only with --allow-any-overrides"},
		},
		{
			// A version-0 import's plan with its hooks and a restricted
			// override listed (#621 gates).
			"import_plan_gated",
			core.ImportPlan{
				Profile:             &domain.Profile{Name: "shared", GameID: "g1"},
				Installed:           []domain.ModReference{},
				AlreadyCached:       []domain.ModReference{},
				NeedsRedownload:     []domain.ModReference{},
				Missing:             []domain.ModReference{},
				Hooks:               []core.ImportHook{{Hook: "install.after_all", Command: "/home/author/bin/after.sh"}},
				Overrides:           []string{"Config/Game.ini", "bin/x64/version.dll"},
				RestrictedOverrides: []core.RestrictedOverride{{Path: "bin/x64/version.dll", Reason: "not a text config file (.cfg, .conf, .config, .cvars, .ini, .json, .lsx, .ltx, .properties, .ron, .toml, .txt, .xml, .yaml, .yml); imported only with --allow-any-overrides"}},
			},
		},
		{
			// And its result without --with-hooks or --allow-any-overrides.
			"profile_import_result_gated",
			core.ProfileImportResult{
				ProfileName: "shared", Skipped: 1, HooksWithheld: 1,
				OverridesSkipped: []core.RestrictedOverride{{Path: "bin/x64/version.dll", Reason: "not a text config file (.cfg, .conf, .config, .cvars, .ini, .json, .lsx, .ltx, .properties, .ron, .toml, .txt, .xml, .yaml, .yml); imported only with --allow-any-overrides"}},
			},
		},
		{
			// #623: a bundled item of a collection import plan, holding code
			// the import holds back without --allow-any-overrides.
			"collection_bundled_item",
			core.CollectionBundledItem{
				Item: "my-patch", ModID: "2f8c7a3e-0000-4000-8000-000000000001.my-patch", Name: "My Patch",
				Version: "66a0a9f0ac25f0849c1e7b3d2f5a8e60", Files: 3, Bytes: 4096,
				Restricted: []core.RestrictedOverride{{Path: "bin/helper.dll", Reason: "code the system runs (.dll)"}},
			},
		},
		{
			// #610: a plan item installing with an exact file list and
			// patches, one of them to code (applied only with
			// --allow-any-overrides).
			"collection_import_item_file_list_patches",
			core.CollectionImportItem{
				SourceID: "nexusmods", ModID: "5662", Name: "Ridgeside Village", Version: "2.5.17", FileList: 2,
				Patches: []core.CollectionItemPatch{
					{FileID: "116329", Path: `Ridgeside Village\RidgesideVillage\RidgesideVillage.dll`, CRC32: "EA4AFECF", Restricted: "code the system runs (.dll)"},
					{FileID: "116329", Path: `Ridgeside Village\RidgesideVillage\config.json`, CRC32: "A3A75AA6"},
				},
			},
		},
		{
			// #610 review B1: a version-0 import plan's mods that install
			// with a file list or patches, one patch re-aimed at a DLL.
			"import_tree_inputs",
			core.ImportTreeInputs{SourceID: "nexusmods", ModID: "21", FileList: 2,
				Patches: []core.CollectionItemPatch{{FileID: "210", Path: `Mod\Helper.dll`, CRC32: "CABDDFC4", Restricted: "code the system runs (.dll)"}}},
		},
		{
			"collection_item_patch",
			core.CollectionItemPatch{FileID: "120872", Path: `[CP] Animated Furniture and Stuff\content.json`, CRC32: "CABDDFC4"},
		},
		{
			// #610: a converted collection's items: one with an exact file
			// list and patches, and one bundled in the recipe.
			"converted_collection_items_c5",
			[]core.ConvertedCollectionItem{
				{ID: "42648:158600", Name: "Ginger Island Extra Locations - redux", Version: "1.5.1", ModID: "42648", FileID: "158600",
					State: core.CollectionItemWillInstall, UpdatePolicy: "exact", FileList: 3, Patches: 2, MD5: "b11b944eda3c04514d45dccfa77408b6", SizeBytes: 18082584},
				{ID: "item:0", Name: "Stardew Valley VERY Expanded Collection", Version: "2.0.0", State: core.CollectionItemBundled,
					UpdatePolicy: "exact", Bundled: "Bundled - Stardew Valley VERY Expanded Collection (v2.0.0)"},
			},
		},
		{
			// #623: its row in the plan's item list.
			"collection_import_item_bundled",
			core.CollectionImportItem{
				SourceID: domain.SourceCollection, ModID: "2f8c7a3e-0000-4000-8000-000000000001.my-patch",
				Name: "My Patch", Version: "66a0a9f0ac25f0849c1e7b3d2f5a8e60", Bundled: true,
			},
		},
		{
			// #623: a result that held a bundled item back.
			"profile_import_result_bundled_skipped",
			core.ProfileImportResult{ProfileName: "coop", Installed: 1, BundledSkipped: []string{"my-tool"}},
		},
		{
			// #623: a mod an export can bundle (GET /api/v1/profiles/{name}/
			// bundle-candidates): one imported from a file, and one a
			// collection already bundled.
			"bundle_candidate",
			core.BundleCandidate{SourceID: domain.SourceLocal, ModID: "6f1d…", Name: "My Tweaks"},
		},
		{
			"bundle_candidate_always",
			core.BundleCandidate{SourceID: domain.SourceCollection, ModID: "2f8c7a3e-0000-4000-8000-000000000001.my-patch", Name: "My Patch", Always: true},
		},
		{
			"unsupported_collection_feature",
			core.UnsupportedCollectionFeature{Feature: "fomod", Items: []string{"nexusmods:107"}},
		},
		{
			// The gate's refusal, which is also its --json envelope details.
			"collection_unsupported_error",
			core.CollectionUnsupportedError{
				Unsupported: []core.UnsupportedCollectionFeature{{Feature: "fomod"}},
				Supported:   []string{"external"},
			},
		},
		{
			"collection_import",
			collectionImportFixture(),
		},
		{
			// #622: a collection fetched from an https address - its hooks
			// never importable, the address shown redacted in its origin.
			"collection_import_url",
			func() *core.CollectionImport {
				c := collectionImportFixture()
				c.Input, c.HooksImportable = core.CollectionFromURL, false
				c.Origin = &domain.CollectionOrigin{SourceID: "nexusmods", Slug: "iszwwe", Revision: 484, Author: "curator",
					ImportURL: "https://example.invalid/shared/coop.lmmc?…"}
				c.Warnings = nil
				return c
			}(),
		},
		{
			// The JSON plan of a version-1 import (#621) - the document
			// POST /api/v1/plans/profile_import answers: the ordinary
			// buckets with the collection beside them.
			"import_plan_collection",
			core.ImportPlan{
				Profile: &domain.Profile{
					Name: "coop", GameID: "cyber",
					Mods: []domain.ModReference{{SourceID: "nexusmods", ModID: "1", Version: "1.8.0", Locked: true}},
					Collection: &domain.CollectionInfo{
						ID: "2f8c7a3e-0000-4000-8000-000000000001", Version: 3, Title: "Welcome to Night City",
						Origin: &domain.CollectionOrigin{SourceID: "nexusmods", Slug: "iszwwe", Revision: 484},
					},
					External: []domain.CollectionExternalItem{{Name: "CET", URL: "https://example.invalid/cet"}},
				},
				Installed:       []domain.ModReference{},
				AlreadyCached:   []domain.ModReference{},
				NeedsRedownload: []domain.ModReference{},
				Missing:         []domain.ModReference{{SourceID: "nexusmods", ModID: "1", Version: "1.8.0", Locked: true}},
				Collection:      collectionImportFixture(),
			},
		},
		{
			// #607: one item of a converted source collection - every field
			// set, as a NexusMods "latest" item installing its tested file.
			"converted_collection_item",
			core.ConvertedCollectionItem{
				ID: "30379:400000", Name: "SKSE64", Version: "2.2.6", ModID: "30379", FileID: "400000",
				FileCategory: "OLD_VERSION", URL: "https://www.nexusmods.com/skyrimspecialedition/mods/30379?tab=files&file_id=400000",
				State: core.CollectionItemWillInstall, Optional: true, Phase: 1, UpdatePolicy: "latest", ModType: "dinput",
				Installer: true, Instructions: "Launch the game through skse64_loader.exe.", AutoUpdate: true,
				Note:     "curator asks for the latest file; installs the tested file now, then auto-updates",
				Features: []string{"file_list"}, MD5: "0123456789abcdef0123456789abcdef", SizeBytes: 650275,
			},
		},
		{
			"collection_tool",
			core.CollectionTool{Name: "SSEEdit", Exe: `Data\SSEEdit 4.1.5f\SSEEdit.exe`},
		},
		{
			// #611: the plugin list a collection import saves, as its plan
			// summarises it (CollectionImport.Plugins).
			"collection_plugin_summary",
			core.CollectionPluginSummary{Plugins: 113, Active: 111, Inactive: []string{"Optional Patch.esp", "Unused.esp"}, Rules: 35, Groups: []string{"Underrides", "default", "Fixes"}, Managed: true},
		},
		{
			// #607: the conversion a source collection's import plan carries
			// (CollectionImport.Source): a free account's manual downloads,
			// an optional item opted in, the curator's tool listed.
			"converted_collection",
			convertedCollectionFixture(),
		},
		{
			// #654: one item of a plan summary's attention list - its id and
			// its reasons; a reason code a frontend does not know is shown as
			// is (#657 adds more).
			"collection_attention_item",
			core.CollectionAttentionItem{ID: "item:7", Reasons: []core.CollectionAttentionReason{core.CollectionAttentionExternal}},
		},
		{
			// #654: a converted collection plan's overview - the counts both
			// frontends lead with, and the items needing the user, with why.
			"collection_plan_summary",
			core.CollectionPlanSummary{
				Items: 9, Install: 3, Installed: 1, Optional: 2, OptionalSelected: 1,
				InstallerQuestions: 1, ManualDownload: 0, External: 2, Unsupported: 1,
				Attention: []core.CollectionAttentionItem{
					{ID: "2:22", Reasons: []core.CollectionAttentionReason{core.CollectionAttentionInstallerQuestions, core.CollectionAttentionOldFile}},
					{ID: "2400:240", Reasons: []core.CollectionAttentionReason{core.CollectionAttentionPrerequisite}},
					{ID: "6:66", Reasons: []core.CollectionAttentionReason{core.CollectionAttentionUnsupported}},
					{ID: "item:7", Reasons: []core.CollectionAttentionReason{core.CollectionAttentionExternal}},
				},
			},
		},
		{
			// #607: the JSON plan of `lmm profile import --nexus-collection`
			// - the converted document's import plan with the source
			// collection beside it (CollectionImport.Source).
			"import_plan_source_collection",
			core.ImportPlan{
				Profile: &domain.Profile{
					Name: "Essential Mods", GameID: "skyrimse",
					Mods: []domain.ModReference{{SourceID: "nexusmods", ModID: "30379", Version: "2.2.6", FileIDs: []string{"400000"}, ModType: "dinput"}},
					Collection: &domain.CollectionInfo{
						ID: "nexusmods:xk05aw", Version: 325, Title: "Essential Mods",
						Origin: &domain.CollectionOrigin{SourceID: "nexusmods", Slug: "xk05aw", Revision: 325,
							URL: "https://www.nexusmods.com/games/skyrimspecialedition/collections/xk05aw", Author: "curator"},
					},
				},
				Installed:       []domain.ModReference{},
				AlreadyCached:   []domain.ModReference{},
				NeedsRedownload: []domain.ModReference{},
				Missing:         []domain.ModReference{{SourceID: "nexusmods", ModID: "30379", Version: "2.2.6", FileIDs: []string{"400000"}, ModType: "dinput"}},
				Collection: &core.CollectionImport{
					FormatVersion: 1, Input: core.CollectionFromSource,
					ID: "nexusmods:xk05aw", Version: 325, Name: "Essential Mods", ProfileName: "Essential Mods",
					Author: "curator",
					Origin: &domain.CollectionOrigin{SourceID: "nexusmods", Slug: "xk05aw", Revision: 325,
						URL: "https://www.nexusmods.com/games/skyrimspecialedition/collections/xk05aw", Author: "curator"},
					Game:      domain.CollectionGame{Name: "Skyrim Special Edition", Sources: map[string]string{"nexusmods": "skyrimspecialedition"}},
					GameID:    "skyrimse",
					MatchedBy: "game",
					Requires:  []string{"mod_type:dinput"},
					Unsupported: []core.UnsupportedCollectionFeature{
						{Feature: "plugin_order"},
					},
					Items:  []core.CollectionImportItem{{SourceID: "nexusmods", ModID: "30379", Name: "SKSE64", Version: "2.2.6"}},
					Source: convertedCollectionFixture(),
				},
			},
		},
		{
			// A collection import's result: its hooks withheld, and the
			// notes saying so and naming the external items.
			"collection_import_result",
			core.CollectionImportResult{
				Collection: collectionImportFixture(),
				Result: &core.ProfileImportResult{
					ProfileName: "coop", Installed: 1, HooksWithheld: 1,
					Notes: []string{
						"1 item(s) of this collection are not fetched by lmm: get them by hand (the profile records them, with the curator's instructions).",
					},
				},
			},
		},
		{
			// #613: a collection update's plan - every bucket, the plugin
			// list's change, the overrides and the new document's gate.
			"collection_update_plan",
			core.CollectionUpdatePlan{
				GameID: "skyrim", Profile: "coll", Origin: core.CollectionFromURL,
				URL: "https://example.com/c.lmmc?…", ID: "coll-1", Name: "Shared", Version: 1, NewVersion: 2,
				Added:     []core.CollectionUpdateItem{{SourceID: "nexusmods", ModID: "13", Name: "Thirteen", NewVersion: "1"}},
				Changed:   []core.CollectionUpdateItem{{SourceID: "nexusmods", ModID: "10", Name: "Ten", Version: "1", NewVersion: "2", Changes: []string{"version", "files"}, Locked: true}},
				Removed:   []core.CollectionUpdateItem{{SourceID: "nexusmods", ModID: "11", Version: "1"}},
				Conflicts: []core.CollectionUpdateItem{{SourceID: "nexusmods", ModID: "14", Name: "Fourteen", Version: "3", NewVersion: "4", Changes: []string{"version"}, Locked: true}},
				Plugins: &core.CollectionPluginChange{
					Added: []string{"Thirteen.esp"}, Removed: []string{"Eleven.esp"}, Reordered: true, Rules: true,
					Summary: &core.CollectionPluginSummary{Plugins: 2, Active: 2, Managed: true},
				},
				OverridesAdded:      []string{"doorstop_config.ini"},
				OverridesChanged:    []string{"Config/Game.ini"},
				LoadOrders:          []core.CollectionLoadOrderChange{{ID: "cyberpunk2077-archive", Added: []string{"d.archive"}, Reordered: true}},
				OverridesRemoved:    []string{"Config/Old.ini"},
				OverrideConflicts:   []string{"Config/Mine.ini"},
				RestrictedOverrides: []core.RestrictedOverride{{Path: "doorstop_config.ini", Reason: "loader configuration"}},
				ExternalAdded:       []domain.CollectionExternalItem{{Name: "ENB", URL: "https://enbdev.com"}},
				Hooks:               []core.ImportHook{{Hook: "install.after_all", Command: "/usr/bin/false"}},
				Requires:            []string{"external", "patches"},
				Unsupported:         []core.UnsupportedCollectionFeature{{Feature: "patches"}},
				Warnings:            []string{"the new version carries hooks; an update never applies a collection's hooks, and the profile keeps its own"},
			},
		},
		{
			// #657: a skipped mod a new version pins anew at an available
			// file, kept skipped by the user's choice.
			"collection_update_item_reoffered_kept",
			core.CollectionUpdateItem{SourceID: "nexusmods", ModID: "266", Name: "USSEP", Version: "4.3.8a", NewVersion: "4.3.9",
				Note:        "previously skipped because its pinned file was gone; the collection now pins file 800000 (version 4.3.9), which is available; kept skipped",
				KeepSkipped: true},
		},
		{
			// #657: an update plan's skipped mods - one still pinned at its
			// gone file, one pinned anew and kept skipped - and the choice
			// echoed.
			"collection_update_plan_skipped",
			core.CollectionUpdatePlan{
				GameID: "skyrim", Profile: "coll", Origin: core.CollectionFromSource, SourceID: "nexusmods", Slug: "abcdef",
				ID: "nexusmods:abcdef", Name: "Three Mods", Version: 3, NewVersion: 4,
				Skipped: []core.CollectionUpdateItem{{SourceID: "nexusmods", ModID: "13", Name: "Thirteen", Version: "1", NewVersion: "1",
					Note: "skipped when its pinned file was gone, and the collection still pins that file"}},
				Reoffered: []core.CollectionUpdateItem{{SourceID: "nexusmods", ModID: "10", Name: "Ten", Version: "1", NewVersion: "3",
					Note:        "previously skipped because its pinned file was gone; the collection now pins file 102 (version 3), which is available; kept skipped",
					KeepSkipped: true}},
				KeepSkipped: []string{"nexusmods:10"},
			},
		},
		{
			// #613: one entry of an update plan's buckets, with every field.
			"collection_update_item",
			core.CollectionUpdateItem{SourceID: "nexusmods", ModID: "10", Name: "Ten", Version: "1", NewVersion: "2", Changes: []string{"version", "files", "lock"}, Locked: true},
		},
		{
			// #613: an entry whose files change at the same version carried
			// the note that they apply at its next reinstall, before #639
			// reinstalled it (the field's shape; the note text is now
			// collection_update_item_same_version_files_reinstall's).
			"collection_update_item_same_version_files",
			core.CollectionUpdateItem{SourceID: "nexusmods", ModID: "10", Version: "1", NewVersion: "1", Changes: []string{"files"},
				Note: "its files change at the same version: the profile records them, and they apply when the mod is next reinstalled"},
		},
		{
			// #639: the note an entry whose files change at the same version
			// carries now that the update reinstalls it.
			"collection_update_item_same_version_files_reinstall",
			core.CollectionUpdateItem{SourceID: "nexusmods", ModID: "10", Version: "1", NewVersion: "1", Changes: []string{"files"},
				Note: "files changed at the same version: the update reinstalls the mod with the new files"},
		},
		{
			// #613 x #620: what an update does to one file load order.
			"collection_load_order_change",
			core.CollectionLoadOrderChange{ID: "cyberpunk2077-archive", Added: []string{"d.archive"}, Removed: []string{"old.archive"},
				Reordered: true, Moved: []string{"a.archive"}},
		},
		{
			// #613: what an update does to the plugin list.
			"collection_plugin_change",
			core.CollectionPluginChange{Added: []string{"New.esp"}, Removed: []string{"Old.esp"}, Reordered: true, Rules: true,
				Summary:   &core.CollectionPluginSummary{Plugins: 3, Active: 2, Inactive: []string{"Off.esp"}, Managed: true},
				Conflicts: []string{"Mine.esp"}, Moved: []string{"A.esp", "B.esp"}, RulesConflict: true},
		},
		{
			// #657: a mod's current main file, which installs in place of
			// a gone pin.
			"collection_current_file",
			core.CollectionCurrentFile{FileID: "800000", Name: "Unofficial Skyrim Special Edition Patch", Version: "4.3.9"},
		},
		{
			// #657: a pinned file NexusMods no longer offers, decided.
			"collection_gone_pin",
			core.CollectionGonePin{SourceID: "nexusmods", ModID: "266", Name: "Unofficial Skyrim Special Edition Patch", Version: "4.3.8a",
				FileIDs: []string{"733846"}, Current: &core.CollectionCurrentFile{FileID: "800000", Name: "USSEP", Version: "4.3.9"},
				Choice: core.GonePinUseCurrent},
		},
		{
			// #657 review: a gone optional file beside a pinned main, its
			// same-category stand-in matched by name.
			"collection_gone_file",
			core.CollectionGoneFile{FileID: "105", Name: "Ten Optional Patch", Role: core.GoneFileSecondary,
				Replacement: &core.CollectionCurrentFile{FileID: "106", Name: "Ten Optional Patch v2", Version: "2"}},
		},
		{
			// #657 review: a gone optional no current file matches: it can
			// be left out, or the mod skipped; a conflict's pin.
			"collection_gone_pin_secondary",
			core.CollectionGonePin{SourceID: "nexusmods", ModID: "10", Name: "Ten", Version: "1", FileIDs: []string{"105"},
				Files:       []core.CollectionGoneFile{{FileID: "105", Name: "Ten Optional Patch", Role: core.GoneFileSecondary}},
				CanSkipFile: true, Conflict: true, Choice: core.GonePinSkipFile},
		},
		{
			// #660: a gone pin's default - the current file - when the
			// curator pinned the version exactly.
			"collection_gone_pin_default",
			core.CollectionGonePin{SourceID: "nexusmods", ModID: "266", Name: "Unofficial Skyrim Special Edition Patch", Version: "4.3.8a",
				FileIDs: []string{"733846"}, Current: &core.CollectionCurrentFile{FileID: "800000", Name: "USSEP", Version: "4.3.9"},
				Choice: core.GonePinUseCurrent, Default: true, CuratorExact: true},
		},
		{
			// #660: a deploy, switch or apply plan's readout of an
			// unfinished collection.
			"collection_incomplete",
			core.CollectionIncomplete{Warning: "collection incomplete: 1 item(s) unresolved (FSMP); the game may not behave as the curator intended - finish it with `lmm profile finish`",
				Items: []core.CollectionTodoItem{{SourceID: "nexusmods", ModID: "4044", Name: "FSMP", Reason: domain.TodoInstallerQuestions,
					FomodReason: core.FomodReasonStale, Action: core.TodoActionAnswerInstaller,
					Remedy: "FSMP's installer changed since the curator recorded their choices; answer it to continue"}}},
		},
		{
			// #660: one item left to finish.
			"collection_todo_item",
			core.CollectionTodoItem{SourceID: "nexusmods", ModID: "4044", Name: "FSMP", Reason: domain.TodoInstallerQuestions,
				FomodReason: core.FomodReasonStale, Action: core.TodoActionAnswerInstaller,
				Remedy: "FSMP's installer changed since the curator recorded their choices; answer it to continue"},
		},
		{
			// #660: `lmm profile finish --json`'s list.
			"collection_todo_report",
			core.CollectionTodoReport{Profile: "Skyrim Plus", Collection: "Skyrim Plus", Total: 1000, Todos: []core.CollectionTodoItem{
				core.CollectionTodoItem{SourceID: "nexusmods", ModID: "4044", Name: "FSMP", Reason: domain.TodoInstallerQuestions,
					FomodReason: core.FomodReasonStale, Action: core.TodoActionAnswerInstaller,
					Remedy: "FSMP's installer changed since the curator recorded their choices; answer it to continue"},
				core.CollectionTodoItem{SourceID: "nexusmods", ModID: "999", Name: "Removed Mod", Reason: domain.TodoGonePin,
					Detail: "NexusMods no longer offers file 5000 (version 1.0), and no current file stands in for it",
					Action: core.TodoActionChooseFile, Remedy: "the source no longer offers the file the collection pins for Removed Mod: use the mod's current file, or skip it",
					FileIDs: []string{"5000"}},
			}},
		},
		{
			// #660: one item a finish installs.
			"collection_finish_item",
			core.CollectionFinishItem{Todo: core.CollectionTodoItem{SourceID: "nexusmods", ModID: "999", Name: "Removed Mod", Reason: domain.TodoGonePin,
				Detail: "NexusMods no longer offers file 5000 (version 1.0), and no current file stands in for it",
				Action: core.TodoActionChooseFile, Remedy: "the source no longer offers the file the collection pins for Removed Mod: use the mod's current file, or skip it",
				FileIDs: []string{"5000"}}, Choice: core.FinishUseCurrent,
				Current: &core.CollectionCurrentFile{FileID: "6000", Name: "Removed Mod 2", Version: "2.0"}, Reused: 1},
		},
		{
			// #660: what a finish will do.
			"collection_finish_plan",
			core.CollectionFinishPlan{Profile: "Skyrim Plus", GameID: "skyrimse",
				Todos: []core.CollectionTodoItem{core.CollectionTodoItem{SourceID: "nexusmods", ModID: "4044", Name: "FSMP", Reason: domain.TodoInstallerQuestions,
					FomodReason: core.FomodReasonStale, Action: core.TodoActionAnswerInstaller,
					Remedy: "FSMP's installer changed since the curator recorded their choices; answer it to continue"}},
				Install: []core.CollectionFinishItem{{Todo: core.CollectionTodoItem{SourceID: "nexusmods", ModID: "4044", Name: "FSMP", Reason: domain.TodoInstallerQuestions,
					FomodReason: core.FomodReasonStale, Action: core.TodoActionAnswerInstaller,
					Remedy: "FSMP's installer changed since the curator recorded their choices; answer it to continue"}, Choice: core.FinishRetry, Reused: 1}},
				Skip: []core.CollectionTodoItem{}, ReusableDownloads: 1},
		},
		{
			// #660: what a finish did, one item failing again.
			"collection_finish_result",
			core.CollectionFinishResult{Profile: "Skyrim Plus", Installed: 1, Skipped: []string{"nexusmods:999"}, Failed: 1,
				Failures: []core.ItemFailure{{SourceID: "nexusmods", ModID: "4044", Name: "FSMP", Reason: "download failed: HTTP 503"}},
				Todos: []core.CollectionTodoItem{core.CollectionTodoItem{SourceID: "nexusmods", ModID: "4044", Name: "FSMP", Reason: domain.TodoInstallerQuestions,
					FomodReason: core.FomodReasonStale, Action: core.TodoActionAnswerInstaller,
					Remedy: "FSMP's installer changed since the curator recorded their choices; answer it to continue"}}, Total: 999, ReusedDownloads: 1},
		},
		{
			// #660: a collection import that installed what it could.
			"profile_import_collection_todos",
			core.ProfileImportResult{ProfileName: "Skyrim Plus", Installed: 998, Failed: 1,
				Failures: []core.ItemFailure{{SourceID: "nexusmods", ModID: "4044", Name: "FSMP", Reason: "download failed: FSMP has an installer (FOMOD) whose choices need answering"}},
				Todos: []core.CollectionTodoItem{core.CollectionTodoItem{SourceID: "nexusmods", ModID: "4044", Name: "FSMP", Reason: domain.TodoInstallerQuestions,
					FomodReason: core.FomodReasonStale, Action: core.TodoActionAnswerInstaller,
					Remedy: "FSMP's installer changed since the curator recorded their choices; answer it to continue"}, core.CollectionTodoItem{SourceID: "nexusmods", ModID: "999", Name: "Removed Mod", Reason: domain.TodoGonePin,
					Detail: "NexusMods no longer offers file 5000 (version 1.0), and no current file stands in for it",
					Action: core.TodoActionChooseFile, Remedy: "the source no longer offers the file the collection pins for Removed Mod: use the mod's current file, or skip it",
					FileIDs: []string{"5000"}}}, Total: 1000, ReusedDownloads: 3},
		},
		{
			// #613: the --json error envelope's details for an origin
			// serving an older version.
			"collection_update_mismatch_error",
			core.CollectionUpdateMismatchError{Code: core.CollectionUpdateOlderVersion, ID: "coll-1", Version: 5, FetchedID: "coll-1", FetchedVersion: 4},
		},
		{
			// #647: one version a refused mixed-version install selection
			// spans, with its files.
			"mixed_version",
			core.MixedVersion{Version: "1.0", Files: []core.MixedVersionFile{{ID: "11", FileName: "main-1.0.zip"}, {ID: "12", FileName: "patch-1.0.zip"}}},
		},
		{
			// #647: one selected file, named by id alone when the source
			// gives it no name.
			"mixed_version_file",
			core.MixedVersionFile{ID: "13"},
		},
		{
			// #647: the --json error envelope's details for the refusal.
			"mixed_version_selection_error_details",
			(&core.MixedVersionSelectionError{Versions: []core.MixedVersion{
				{Version: "2.0", Files: []core.MixedVersionFile{{ID: "21", FileName: "main-2.0.zip"}}},
				{Version: "1.0", Files: []core.MixedVersionFile{{ID: "12", FileName: "patch-1.0.zip"}}},
			}}).Details(),
		},
		{
			// #662: an install plan whose main files are separate
			// components carries each file's copy key for the picker.
			"install_plan_file_copies",
			core.InstallPlan{
				GameID: "skyrim-se", Profile: "default", SourceID: "nexusmods",
				Mod:   jsonGoldenMod,
				Files: []domain.DownloadableFile{{ID: "c12", Name: "Core", FileName: "Core-1.2.zip", Version: "1.2", Category: "MAIN", IsPrimary: true}},
				FilePool: []domain.DownloadableFile{
					{ID: "c12", Name: "Core", FileName: "Core-1.2.zip", Version: "1.2", Category: "MAIN", IsPrimary: true},
					{ID: "t10", Name: "Textures", FileName: "Textures-1.0.zip", Version: "1.0", Category: "MAIN"},
				},
				FileCopies: map[string]string{"c12": "c12", "t10": "t10"},
			},
		},
		{
			// #662: a user's stored files healed to the recorded version.
			"stored_files_heal",
			core.StoredFilesHeal{SourceID: "nexusmods", ModID: "42", Name: "Some Mod", Version: "2.0", Dropped: []core.MixedVersion{
				{Version: "1.0", Files: []core.MixedVersionFile{{ID: "11", FileName: "main-1.0.zip"}}},
			}},
		},
		{
			// #662: no main file at the recorded version, so the newest's
			// were kept.
			"stored_files_heal_newest",
			core.StoredFilesHeal{SourceID: "nexusmods", ModID: "42", Version: "3.0", RecordedVersion: "0.9", Dropped: []core.MixedVersion{
				{Version: "2.0", Files: []core.MixedVersionFile{{ID: "21", FileName: "main-2.0.zip"}}},
			}},
		},
		{
			// #662: a collection's mod installing the curator's mixed files.
			"curator_mixed_files",
			core.CuratorMixedFiles{SourceID: "nexusmods", ModID: "42", Name: "Some Mod", Versions: []core.MixedVersion{
				{Version: "1.0", Files: []core.MixedVersionFile{{ID: "11", FileName: "main-1.0.zip"}}},
				{Version: "2.0", Files: []core.MixedVersionFile{{ID: "21", FileName: "main-2.0.zip"}}},
			}},
		},
		{
			// #613: an origin serving the profile's own version.
			"collection_update_plan_up_to_date",
			core.CollectionUpdatePlan{
				GameID: "skyrim", Profile: "coll", Origin: core.CollectionFromSource, SourceID: "nexusmods", Slug: "abcdef",
				ID: "nexusmods:abcdef", Name: "Three Mods", Version: 4, NewVersion: 4, UpToDate: true, NoChanges: true,
			},
		},
		{
			// #613: what an update did, with the converge's own result.
			"collection_update_result",
			core.CollectionUpdateResult{
				Profile: "coll", Version: 3, NewVersion: 4, Added: 1, Changed: 1, Overridden: 1, Kept: 1, Conflicts: 1,
				Removed:  []string{"nexusmods:11"},
				Import:   &core.ProfileImportResult{ProfileName: "coll", Installed: 2},
				Warnings: []string{"could not remove revision 3's recipe from the cache: permission denied"},
			},
		},
		{
			// The result half: a collection import installs NOTHING (Tier 3
			// owns the download path), so every un-subscribed item is
			// Skipped and the note says what to do about them.
			"profile_import_workshop_result",
			core.ProfileImportResult{
				ProfileName: "cargo-ships",
				Skipped:     1,
				Notes:       []string{"1 item(s) are not subscribed: subscribe in Steam and re-run `lmm import --workshop`"},
			},
		},
		{
			// The whole `lmm profile import --workshop-collection --json`
			// document (W2 review, Minor 6): the result's counts say what
			// happened, and the collection beside them says to WHICH items -
			// the per-item note being the only machine-readable form of the
			// remedy. Emitting the result alone dropped all of it.
			"workshop_collection_import_result",
			core.WorkshopCollectionImportResult{
				Collection: &core.WorkshopCollection{
					SourceID: "steamworkshop", CollectionID: "2500900001", Name: "Cargo Ships",
					URL:    "https://steamcommunity.com/sharedfiles/filedetails/?id=2500900001",
					GameID: "space-engineers-2", ProfileName: "cargo-ships",
					Items: []core.WorkshopCollectionItem{
						{
							FileID: "3617086610", Name: "Sample Workshop Item",
							URL:     "https://steamcommunity.com/sharedfiles/filedetails/?id=3617086610",
							Tracked: true,
						},
						{
							FileID: "3512001122", Name: "Second Workshop Item",
							URL:  "https://steamcommunity.com/sharedfiles/filedetails/?id=3512001122",
							Note: "subscribe in Steam and re-run `lmm import --workshop`",
						},
					},
					Tracked: 1, NotSubscribed: 1,
				},
				Result: &core.ProfileImportResult{
					ProfileName: "cargo-ships",
					Skipped:     1,
					Notes:       []string{"1 item(s) are not subscribed: subscribe in Steam and re-run `lmm import --workshop`"},
				},
			},
		},
		{
			// #365 on the OTHER leaking plan: a sync bucket holding an
			// external ref. Same two fields, same reason - the renderer
			// prints the date, never the content id.
			"profile_sync_plan_external",
			core.ProfileSyncPlan{
				GameID:  "space-engineers-2",
				Profile: "default",
				ToAdd: []domain.ModReference{
					{SourceID: "steamworkshop", ModID: "3617086610", Version: "7987119735124793734", External: true, UpdatedAt: fixedTime},
				},
				Names: map[string]string{"steamworkshop:3617086610": "Sample Workshop Item"},
			},
		},
		{
			// #269: an update lmm can REPORT but never apply. external says
			// which kind of refusal this is; refusal is the existing field,
			// reused rather than a second refusal-rendering path.
			"update_plan_external",
			core.UpdatePlan{
				Mod:      jsonGoldenExternal,
				External: true,
				Update: &domain.Update{
					InstalledMod: jsonGoldenExternal,
					NewVersion:   "8100000000000000001",
				},
				Refusal: core.ReasonExternalNoUpdate,
			},
		},
		{
			// Every optional key populated at once (Changelog/Reason rarely
			// co-occur on a real result), same convention as install_plan
			// above - the golden's job is to pin every key's wire shape.
			"update_apply_result",
			core.UpdateApplyResult{
				Mod:         domain.ModReference{SourceID: "nexusmods", ModID: "42", Version: "1.2.4", FileIDs: []string{"file-1"}},
				Name:        "Sample Mod",
				FromVersion: "1.2.3",
				ToVersion:   "1.2.4",
				Changelog:   "Fixed a crash on load.",
				Status:      core.UpdateUpdated,
				Reason:      "locked",
				Warnings:    []string{"could not sync merged pak"},
				Notes:       []string{"applied update for Sample Mod"},
			},
		},
		{
			// #324. Every optional key populated at once (a real plan whose
			// selection matched everything carries no NotFound) - the
			// golden's job is to pin each key's wire shape. The unexported
			// snapshot field must not appear at all, same as update_plan.
			"update_batch_plan",
			core.UpdateBatchPlan{
				GameID:  "skyrim-se",
				Profile: "default",
				Updates: []domain.Update{{
					InstalledMod: domain.InstalledMod{
						Mod:         domain.Mod{ID: "42", SourceID: "nexusmods", Name: "Sample Mod", Version: "1.2.3", GameID: "skyrim-se", UpdatedAt: fixedTime},
						ProfileName: "default", InstalledAt: fixedTime, UpdatePolicy: domain.UpdateNotify,
					},
					NewVersion: "1.2.4",
					Changelog:  "Fixed a crash on load.",
				}},
				NotFound: []string{"curseforge:7"},
			},
		},
		{
			// #324. Applied is non-omitzero, so a batch that applied
			// nothing still pins as "[]" rather than "null"; Failed and
			// Skipped each carry one entry. The skip is a locked ref (#97) -
			// an UpdateApplyResult with UpdateSkipped and the engine's own
			// refusal sentence as its Reason.
			"update_batch_result",
			core.UpdateBatchResult{
				GameID:  "skyrim-se",
				Profile: "default",
				Applied: []core.UpdateApplyResult{{
					Mod:         domain.ModReference{SourceID: "nexusmods", ModID: "42", Version: "1.2.4", FileIDs: []string{"file-1"}},
					Name:        "Sample Mod",
					FromVersion: "1.2.3",
					ToVersion:   "1.2.4",
					Status:      core.UpdateUpdated,
				}},
				Failed: []core.UpdateBatchFailure{{
					Mod:         "curseforge:7",
					Name:        "Broken Mod",
					FromVersion: "1.2",
					ToVersion:   "1.3",
					Error:       "fetching mod: source unavailable",
				}, {
					// #513/#530: a download the source refused - the page to
					// fetch it from, and that it must be fetched by hand.
					Mod:            "curseforge:8",
					Name:           "Manual Mod",
					FromVersion:    "2.0",
					ToVersion:      "2.1",
					Error:          "downloading update: mod author has disabled third-party downloads",
					ModURL:         "https://www.curseforge.com/minecraft/mc-mods/manual-mod",
					ManualDownload: true,
				}},
				Skipped: []core.UpdateApplyResult{{
					Mod:         domain.ModReference{SourceID: "nexusmods", ModID: "9", Version: "1.0", Locked: true},
					Name:        "Locked Mod",
					FromVersion: "1.0",
					ToVersion:   "2.0",
					Status:      core.UpdateSkipped,
					Reason:      "Locked Mod is locked at v1.0 in profile default - unlock with 'lmm mod unlock -s nexusmods -p default 9' first",
				}},
			},
		},
		{
			// #543: a batch item skipped because its source will not serve
			// the file - never attempted, so not a failure; the page to
			// fetch it from rides on the skip.
			"update_batch_result_manual_only",
			core.UpdateBatchResult{
				GameID:  "minecraft",
				Profile: "default",
				Applied: []core.UpdateApplyResult{},
				Skipped: []core.UpdateApplyResult{{
					Mod:         domain.ModReference{SourceID: "curseforge", ModID: "238222", Version: "2.0"},
					Name:        "Opted Out",
					FromVersion: "2.0",
					ToVersion:   "2.1",
					Status:      core.UpdateSkipped,
					Reason:      core.ReasonManualDownload,
					ManualOnly:  true,
					ModURL:      "https://www.curseforge.com/minecraft/mc-mods/opted-out",
				}},
			},
		},
		{
			// #543: the check still reports a manual-only mod's update, and
			// says it is manual-only on the row.
			"update_check_report_manual_only",
			core.UpdateCheckReport{
				GameID:  "minecraft",
				Profile: "default",
				Updates: []domain.Update{{
					InstalledMod: domain.InstalledMod{
						Mod: domain.Mod{ID: "238222", SourceID: "curseforge", Name: "Opted Out", Version: "2.0", GameID: "minecraft",
							SourceURL: "https://www.curseforge.com/minecraft/mc-mods/opted-out", ManualOnly: true},
						ProfileName: "default", Enabled: true, Deployed: true, InstalledAt: fixedTime,
					},
					NewVersion: "2.1",
				}},
				Skipped: core.UpdateSkips{},
			},
		},
		{
			// #627: the check cleared a manual-only mod's record because its
			// source serves the mod through its API again, and says so.
			"update_check_report_manual_only_cleared",
			core.UpdateCheckReport{
				GameID:  "minecraft",
				Profile: "default",
				Updates: []domain.Update{},
				Skipped: core.UpdateSkips{},
				ManualOnlyCleared: []core.ManualOnlyCleared{{
					SourceID: "curseforge", ModID: "238222", Name: "Opted Back In",
					Message: "Opted Back In: automatic downloads are available again - CurseForge serves it through its API now",
				}},
			},
		},
		{
			// #627: `lmm update --all --json`'s batch result carries what the
			// check before it cleared.
			"update_batch_result_manual_only_cleared",
			core.UpdateBatchResult{
				GameID:  "minecraft",
				Profile: "default",
				Applied: []core.UpdateApplyResult{{
					Mod:         domain.ModReference{SourceID: "curseforge", ModID: "238222", Version: "2.1", FileIDs: []string{"5001"}},
					Name:        "Opted Back In",
					FromVersion: "2.0",
					ToVersion:   "2.1",
					Status:      core.UpdateUpdated,
				}},
				ManualOnlyCleared: []core.ManualOnlyCleared{{
					SourceID: "curseforge", ModID: "238222", Name: "Opted Back In",
					Message: "Opted Back In: automatic downloads are available again - CurseForge serves it through its API now",
				}},
			},
		},
		{
			// #627: `lmm update <id>`'s plan carries what its check cleared.
			"update_plan_manual_only_cleared",
			core.UpdatePlan{
				Mod: domain.InstalledMod{
					Mod:         domain.Mod{ID: "238222", SourceID: "curseforge", Name: "Opted Back In", Version: "2.0", GameID: "minecraft", UpdatedAt: fixedTime},
					ProfileName: "default", InstalledAt: fixedTime, UpdatePolicy: domain.UpdateNotify,
				},
				ManualOnlyCleared: []core.ManualOnlyCleared{{
					SourceID: "curseforge", ModID: "238222", Name: "Opted Back In",
					Message: "Opted Back In: automatic downloads are available again - CurseForge serves it through its API now",
				}},
			},
		},
		{
			"manual_only_cleared",
			core.ManualOnlyCleared{
				SourceID: "curseforge", ModID: "238222", Name: "Opted Back In",
				Message: "Opted Back In: automatic downloads are available again - CurseForge serves it through its API now",
			},
		},
		{
			// #587: lmm serve's automatic pass, waiting for the game to
			// close before applying the auto-policy update the check found.
			"update_check_report_auto_update_waiting",
			core.UpdateCheckReport{
				GameID:  "wow",
				Profile: "default",
				Updates: []domain.Update{{
					InstalledMod: domain.InstalledMod{
						Mod:         domain.Mod{ID: "1234", SourceID: "curseforge", Name: "EllesmereUI", Version: "9.6.9", GameID: "wow"},
						ProfileName: "default", Enabled: true, Deployed: true, InstalledAt: fixedTime, UpdatePolicy: domain.UpdateAuto,
					},
					NewVersion: "9.7.1",
				}},
				Skipped: core.UpdateSkips{},
				AutoUpdate: &core.ModAutoUpdate{
					State:      core.ModAutoUpdateWaitingForGame,
					Mods:       []string{"curseforge:1234"},
					GameName:   "World of Warcraft",
					DetectedBy: core.GameRunningLaunchUnit,
				},
			},
		},
		{
			// #587: the same pass, applying them in a job.
			"mod_auto_update",
			core.ModAutoUpdate{
				State: core.ModAutoUpdateApplying,
				Mods:  []string{"curseforge:1234", "curseforge:5678"},
				JobID: "0f1e2d3c4b5a6978",
			},
		},
		{
			// #615: an automatic update held back for re-answering its
			// FOMOD installer's choices.
			"mod_auto_update_failure_fomod_reanswer",
			core.ModAutoUpdateFailure{
				UpdateBatchFailure: core.UpdateBatchFailure{
					Mod: "nexusmods:12604", Name: "Sample Mod", FromVersion: "1.0", ToVersion: "1.1",
					Error: core.ReasonFomodReanswer,
				},
				JobID: "0f1e2d3c4b5a6978", FomodReanswer: true,
			},
		},
		{
			// #587: an automatic update that failed, held back until the
			// user checks again - the card says so instead of listing it
			// unexplained.
			"mod_auto_update_failed",
			core.ModAutoUpdate{
				State: core.ModAutoUpdateFailed,
				Mods:  []string{"curseforge:7"},
				Failed: []core.ModAutoUpdateFailure{{
					UpdateBatchFailure: core.UpdateBatchFailure{
						Mod: "curseforge:7", Name: "Broken Mod", FromVersion: "1.2", ToVersion: "1.3",
						Error: "download failed: 503 Service Unavailable",
					},
					JobID: "0f1e2d3c4b5a6978",
				}},
			},
		},
		{
			"mod_auto_update_failure",
			core.ModAutoUpdateFailure{
				UpdateBatchFailure: core.UpdateBatchFailure{
					Mod: "nexusmods:42", Name: "Manual Mod", FromVersion: "1.0", ToVersion: "1.1",
					Error:  "nexusmods only serves this file through its website",
					ModURL: "https://www.nexusmods.com/skyrimspecialedition/mods/42", ManualDownload: true,
				},
				JobID: "0f1e2d3c4b5a6978",
			},
		},
		{
			"update_batch_failure",
			core.UpdateBatchFailure{
				Mod:         "curseforge:7",
				Name:        "Broken Mod",
				FromVersion: "1.2",
				ToVersion:   "1.3",
				Error:       "fetching mod: source unavailable",
			},
		},
		{
			// #513: a failure that was a download carries the mod's page.
			"update_batch_failure_download",
			core.UpdateBatchFailure{
				Mod:         "curseforge:7",
				Name:        "Broken Mod",
				FromVersion: "1.2",
				ToVersion:   "1.3",
				Error:       "downloading update: mod author has disabled third-party downloads",
				ModURL:      "https://www.curseforge.com/minecraft/mc-mods/broken-mod",
			},
		},
		{
			// #601: a batch item the account was refused carries the manual
			// remedy and the account flag.
			"update_batch_failure_account_restricted",
			core.UpdateBatchFailure{
				Mod:               "nexusmods:107",
				Name:              "Cyber Engine Tweaks",
				FromVersion:       "1.34.0",
				ToVersion:         "1.35.0",
				Error:             "downloading update: NexusMods serves downloads through its API to Premium accounts only, and this API key's account is not Premium: download the file from the mod's page instead",
				ModURL:            "https://www.nexusmods.com/cyberpunk2077/mods/107",
				ManualDownload:    true,
				AccountRestricted: true,
			},
		},
		{
			"rollback_result",
			core.RollbackResult{
				Mod:     domain.ModReference{SourceID: "nexusmods", ModID: "42", Version: "1.2.2", FileIDs: []string{"file-0"}},
				ModName: "Sample Mod", FromVersion: "1.2.3", ToVersion: "1.2.2",
				Status:   core.UpdateRolledBack,
				Warnings: []string{"could not sync merged pak"},
				Notes:    []string{"rolled back Sample Mod"},
			},
		},
		{
			// Every optional key populated at once (Locked/LockedVersion/
			// Refusal, TargetInstalled) - on a real plan a locked re-link
			// and an already-occupied target can co-occur, but the golden's
			// job is to pin each key's wire shape, not to be a plausible
			// plan (same convention as update_plan/rollback_plan below).
			"relink_plan",
			core.RelinkPlan{
				Mod: domain.InstalledMod{
					Mod:         domain.Mod{ID: "42", SourceID: "nexusmods", Name: "Sample Mod", Version: "1.2.3", GameID: "skyrim-se", UpdatedAt: fixedTime},
					ProfileName: "default", InstalledAt: fixedTime, UpdatePolicy: domain.UpdateNotify,
				},
				From:            domain.ModReference{SourceID: "nexusmods", ModID: "42", Version: "1.2.3"},
				To:              domain.ModReference{SourceID: "curseforge", ModID: "99"},
				Relink:          true,
				TargetInstalled: true,
				Locked:          true,
				LockedVersion:   "1.2.3",
				// #294 (Ruling 5, M1): lockedRefUnlockOnlyMessage's
				// canonical wording, SENTENCE ONLY - none of update_plan's,
				// rollback_plan's, or this Refusal carries the "mod is
				// locked: " sentinel prefix; that prefix comes only from
				// the wrapping error's Error(), which cobra prints for a
				// failing command. This is exactly what PlanRelinkMod produces.
				Refusal:           "Sample Mod is locked at v1.2.3 in profile default - unlock with 'lmm mod unlock -s nexusmods -p default 42' first",
				MergedPakAffected: true,
				Profile:           "default",
			},
		},
		{
			// Notes/Warnings both populated at once (a real edit rarely
			// produces both), same convention as install_plan above.
			"relink_result",
			core.RelinkResult{
				Mod: domain.InstalledMod{
					Mod:         domain.Mod{ID: "99", SourceID: "curseforge", Name: "Sample Mod", Version: "1.2.3", GameID: "skyrim-se", UpdatedAt: fixedTime},
					ProfileName: "default", InstalledAt: fixedTime, UpdatePolicy: domain.UpdateNotify,
				},
				Changes:  []string{"source -> curseforge (was nexusmods)"},
				Notes:    []string{"Warning: could not update profile: mod is locked"},
				Warnings: []string{"could not sync merged pak: base pak missing"},
			},
		},
		{
			// Every optional key at once (a Skipped entry, an AlreadyListed
			// mod, a link-method difference), same convention as
			// relink_plan above (#437).
			"copy_mod_plan",
			core.CopyModPlan{
				GameID: "skyrim-se", From: "default", To: "survival", All: true,
				Mods: []core.CopyModEntry{
					{SourceID: "nexusmods", ModID: "42", Name: "Sample Mod", Version: "1.2.3", FileIDs: []string{"file-0"}, Locked: true},
					{SourceID: "nexusmods", ModID: "43", Name: "Other Mod", Version: "2.0", Disabled: true, AlreadyListed: true, ExistingVersion: "1.9"},
				},
				Skipped:           []core.CopyModSkip{{SourceID: "steamworkshop", ModID: "7", Name: "Workshop Item", Reason: core.ReasonExternalNoCopy}},
				DestinationActive: true,
				LinkMethod:        domain.LinkHardlink, SourceLinkMethod: domain.LinkSymlink, LinkMethodDiffers: true,
			},
		},
		{
			"copy_mod_entry",
			core.CopyModEntry{SourceID: "nexusmods", ModID: "42", Name: "Sample Mod", Version: "1.2.3", FileIDs: []string{"file-0"},
				Locked: true, Disabled: true, AlreadyListed: true, ExistingVersion: "1.2.2"},
		},
		{
			// #592: the user category a copy carries.
			"copy_mod_entry_category",
			core.CopyModEntry{SourceID: "nexusmods", ModID: "42", Name: "Sample Mod", Version: "1.2.3", Category: "Favourites"},
		},
		{
			// #614: the question document a FOMOD install refuses with.
			"fomod_choices_required_error",
			&core.FomodChoicesRequiredError{Mods: []core.FomodQuestion{sampleFomodQuestion()}},
		},
		{"fomod_question", sampleFomodQuestion()},
		{
			// #609: a collection's recorded choices not replayed, because
			// the archive is not the one they were recorded against.
			"fomod_question_archive_mismatch",
			func() core.FomodQuestion {
				q := sampleFomodQuestion()
				q.Reason = core.FomodReasonArchiveMismatch
				q.ArchiveMismatch = &core.FomodArchiveMismatch{ExpectedMD5: "0123456789abcdef0123456789abcdef", ActualMD5: "fedcba9876543210fedcba9876543210"}
				return q
			}(),
		},
		{"fomod_archive_mismatch", core.FomodArchiveMismatch{ExpectedMD5: "0123456789abcdef0123456789abcdef", ActualMD5: "fedcba9876543210fedcba9876543210"}},
		{
			// #634: one file's installer of a mod whose files each carry
			// one - labelled with its file, answered under its file key.
			"fomod_question_per_file",
			func() core.FomodQuestion {
				q := sampleFomodQuestion()
				q.FileID, q.FileName = "37471", "Sample Mod - Patches"
				return q
			}(),
		},
		{
			"fomod_installer_file",
			core.FomodInstallerFile{FileID: "37471", Name: "Sample Mod - Patches", Choices: domain.FomodChoices{ConfigSHA256: "ab12",
				Steps: []fomod.StepChoice{{Name: "Patches", Groups: []fomod.GroupChoice{{Name: "Which", Choices: []fomod.OptionChoice{{Name: "USSEP", Idx: 0}}}}}}}},
		},
		{
			// #634: a reconfigure plan of a mod with two installers lists
			// them to pick from.
			"fomod_reconfigure_plan_per_file",
			core.FomodReconfigurePlan{GameID: "skyrimse", Profile: "default",
				Mod: domain.InstalledMod{Mod: domain.Mod{ID: "43532", SourceID: "nexusmods", Name: "Scrambled Bugs", Version: "1.0", GameID: "skyrimse"},
					ProfileName: "default", UpdatePolicy: domain.UpdateNotify, InstalledAt: time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC),
					Enabled: true, Deployed: true, LinkMethod: domain.LinkSymlink, FileIDs: []string{"100", "101"}},
				Choices: domain.FomodChoices{Steps: []fomod.StepChoice{}},
				Installers: []core.FomodInstallerFile{
					{FileID: "100", Name: "Scrambled Bugs", Choices: domain.FomodChoices{ConfigSHA256: "ab12", Steps: []fomod.StepChoice{{Name: "Main",
						Groups: []fomod.GroupChoice{{Name: "Fixes", Choices: []fomod.OptionChoice{{Name: "All", Idx: 0}}}}}}}},
					{FileID: "101", Name: "Scrambled Bugs - Patches", Choices: domain.FomodChoices{ConfigSHA256: "cd34", Steps: []fomod.StepChoice{}}},
				}},
		},
		{
			"copy_mod_entry_fomod_files",
			core.CopyModEntry{SourceID: "nexusmods", ModID: "43532", Name: "Scrambled Bugs", Version: "1.0", FileIDs: []string{"100", "101"},
				FomodFiles: domain.FomodFiles{"100": {ConfigSHA256: "ab12", Steps: []fomod.StepChoice{}}, "101": {ConfigSHA256: "cd34", Steps: []fomod.StepChoice{}}}},
		},
		{
			"installed_detail_fomod_files",
			core.InstalledDetail{Version: "1.0", Profile: "default", UpdatePolicy: domain.UpdateNotify,
				Fomod:      &domain.FomodChoices{Steps: []domain.FomodStepChoice{}},
				FomodFiles: domain.FomodFiles{"100": {ConfigSHA256: "ab12", Steps: []fomod.StepChoice{}}, "101": {ConfigSHA256: "cd34", Steps: []fomod.StepChoice{}}}},
		},
		{
			// #615: a question whose preselection is not the installer's
			// own carries the defaults too (--fomod-defaults).
			"fomod_question_defaults",
			func() core.FomodQuestion {
				q := sampleFomodQuestion()
				q.Defaults = []fomod.StepChoice{{Name: "Main Files", Groups: []fomod.GroupChoice{
					{Name: "Texture Resolution", Choices: []fomod.OptionChoice{{Name: "4K", Idx: 1}}},
					{Name: "Patches", Choices: []fomod.OptionChoice{}},
				}}}
				return q
			}(),
		},
		{"fomod_question_step", sampleFomodQuestion().Steps[0]},
		{"fomod_question_group", sampleFomodQuestion().Steps[0].Groups[0]},
		{"fomod_question_option", sampleFomodQuestion().Steps[0].Groups[0].Options[0]},
		{"fomod_group_ref", core.FomodGroupRef{Step: "Main Files", Group: "Texture Resolution"}},
		{"fomod_unmatched_choice", core.FomodUnmatchedChoice{Step: "Main Files", Group: "Texture Resolution", Option: "8K", Reason: "no such option"}},
		{"fomod_rule_violation", core.FomodRuleViolation{Step: "Main Files", Group: "Texture Resolution", Type: "SelectExactlyOne", Selected: 2}},
		{
			"fomod_install_error",
			&core.FomodInstallError{SourceID: "nexusmods", ModID: "12604", Name: "Sample Mod",
				Reason: "it is a scripted installer (fomod/script.cs or an OMOD), which lmm never runs"},
		},
		{
			// #614: the update batch's skip for choices that no longer fit.
			"update_apply_result_fomod_reanswer",
			core.UpdateApplyResult{Mod: domain.ModReference{SourceID: "nexusmods", ModID: "12604", Version: "1.0"},
				Name: "Sample Mod", FromVersion: "1.0", ToVersion: "1.1", Status: core.UpdateSkipped,
				Reason: core.ReasonFomodReanswer, FomodReanswer: true},
		},
		{
			// #615: the same skip carrying its question, for a frontend to
			// ask.
			"update_apply_result_fomod_question",
			core.UpdateApplyResult{Mod: domain.ModReference{SourceID: "nexusmods", ModID: "12604", Version: "1.0"},
				Name: "Sample Mod", FromVersion: "1.0", ToVersion: "1.1", Status: core.UpdateSkipped,
				Reason: core.ReasonFomodReanswer, FomodReanswer: true,
				FomodChoicesRequired: &core.FomodChoicesRequiredError{Mods: []core.FomodQuestion{sampleFomodQuestion()}}},
		},
		{
			// #614: the recorded FOMOD choices a copy carries.
			"copy_mod_entry_fomod",
			core.CopyModEntry{SourceID: "nexusmods", ModID: "42", Name: "Sample Mod", Version: "1.2.3",
				Fomod: domain.FomodChoices{ConfigSHA256: "ab12", Steps: []fomod.StepChoice{{Name: "Main Files",
					Groups: []fomod.GroupChoice{{Name: "Texture Resolution", Choices: []fomod.OptionChoice{{Name: "2K", Idx: 1}}}}}}}},
		},
		{
			// #615: `lmm mod fomod`'s plan - the installed row and the
			// recorded choices the question is preselected from.
			"fomod_reconfigure_plan",
			core.FomodReconfigurePlan{GameID: "skyrimse", Profile: "default",
				Mod: domain.InstalledMod{Mod: domain.Mod{ID: "12604", SourceID: "nexusmods", Name: "Sample Mod", Version: "1.0", GameID: "skyrimse"},
					ProfileName: "default", UpdatePolicy: domain.UpdateNotify, InstalledAt: time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC),
					Enabled: true, Deployed: true, LinkMethod: domain.LinkSymlink, FileIDs: []string{"37471"}},
				Choices: domain.FomodChoices{ConfigSHA256: "ab12", Steps: []fomod.StepChoice{{Name: "Main Files",
					Groups: []fomod.GroupChoice{{Name: "Texture Resolution", Choices: []fomod.OptionChoice{{Name: "2K", Idx: 0}}}}}}}},
		},
		{
			"copy_mod_skip",
			core.CopyModSkip{SourceID: "steamworkshop", ModID: "7", Name: "Workshop Item", Reason: core.ReasonExternalNoCopy},
		},
		{
			"copy_mod_outcome",
			core.CopyModOutcome{SourceID: "nexusmods", ModID: "42", Name: "Sample Mod", Version: "1.2.3", Deployed: true, Replaced: true},
		},
		{
			"copy_mod_result",
			core.CopyModResult{
				From: "default", To: "survival",
				Copied: []core.CopyModOutcome{
					{SourceID: "nexusmods", ModID: "42", Name: "Sample Mod", Version: "1.2.3", Deployed: true, Replaced: true},
				},
				Skipped:  []core.CopyModSkip{{SourceID: "nexusmods", ModID: "43", Name: "Other Mod", Reason: "already in profile survival (version 1.9)"}},
				Warnings: []string{"could not sync merged pak: base pak missing"},
			},
		},
		{
			"mod_setting_result",
			core.ModSettingResult{
				Mod: domain.InstalledMod{
					Mod:         domain.Mod{ID: "42", SourceID: "nexusmods", Name: "Sample Mod", Version: "1.2.3", GameID: "skyrim-se", UpdatedAt: fixedTime},
					ProfileName: "default", InstalledAt: fixedTime, UpdatePolicy: domain.UpdateAuto,
				},
				Locked:        true,
				LockedVersion: "1.2.3",
				UpdatePolicy:  domain.UpdateAuto,
				ConvertPaks:   boolPtr(true),
			},
		},
		{
			// #592: SetModCategory's result.
			"mod_setting_result_category",
			core.ModSettingResult{
				Mod: domain.InstalledMod{
					Mod:         domain.Mod{ID: "42", SourceID: "nexusmods", Name: "Sample Mod", Version: "1.2.3", GameID: "skyrim-se", CategoryName: "Armour"},
					ProfileName: "default", InstalledAt: fixedTime, UpdatePolicy: domain.UpdateNotify,
				},
				UpdatePolicy:      domain.UpdateNotify,
				EffectiveCategory: "Favourites",
				CategorySource:    core.CategorySourceUser,
			},
		},
		{
			// #667: `lmm mod unlock --json` of a mod the collection locked.
			"mod_setting_result_left_collection",
			core.ModSettingResult{
				Mod: domain.InstalledMod{
					Mod:         domain.Mod{ID: "42", SourceID: "nexusmods", Name: "Sample Mod", Version: "1.2.3", GameID: "skyrim-se"},
					ProfileName: "default", InstalledAt: fixedTime, UpdatePolicy: domain.UpdateNotify,
				},
				UpdatePolicy:   domain.UpdateNotify,
				LeftCollection: true,
			},
		},
		{
			// #542: `lmm mod skip-update --json` / POST .../skip-update.
			"mod_setting_result_skipped",
			core.ModSettingResult{
				Mod: domain.InstalledMod{
					Mod:         domain.Mod{ID: "42", SourceID: "nexusmods", Name: "Sample Mod", Version: "1.2.3", GameID: "skyrim-se"},
					ProfileName: "default", InstalledAt: fixedTime, UpdatePolicy: domain.UpdateNotify, SkippedVersion: "1.3.0",
				},
				UpdatePolicy:   domain.UpdateNotify,
				SkippedVersion: "1.3.0",
			},
		},
		{
			// #684: `lmm mod set-managed --json` / POST .../managed-elsewhere.
			"managed_elsewhere_result",
			core.ManagedElsewhereResult{
				ModSettingResult: core.ModSettingResult{
					Mod: domain.InstalledMod{
						Mod:         domain.Mod{ID: "26886", SourceID: "curseforge", Name: "TradeSkillMaster", Version: "4.15.9", GameID: "wow"},
						ProfileName: "default", InstalledAt: fixedTime, UpdatePolicy: domain.UpdateNotify,
						Enabled: true, Deployed: true, External: true, ManagedElsewhere: true, ManagedBy: "TSM app",
					},
					UpdatePolicy: domain.UpdateNotify,
				},
				FilesSetAside: 756,
				Notes:         []string{"Warning: could not record the profile's enabled state: permission denied"},
			},
		},
		{
			// #684: `lmm mod set-managed --unset --json`.
			"managed_elsewhere_result_cleared",
			core.ManagedElsewhereResult{
				ModSettingResult: core.ModSettingResult{
					Mod: domain.InstalledMod{
						Mod:         domain.Mod{ID: "26886", SourceID: "curseforge", Name: "TradeSkillMaster", Version: "4.15.9", GameID: "wow"},
						ProfileName: "default", InstalledAt: fixedTime, UpdatePolicy: domain.UpdateNotify,
						Enabled: true, Deployed: true,
					},
					UpdatePolicy: domain.UpdateNotify,
				},
				FilesReturned: 756,
				// #683: the files the other program replaced, with the
				// restore offered.
				ReplacedFiles: &core.ReplacedFiles{
					SourceID: "curseforge", ModID: "26886", ModName: "TradeSkillMaster",
					Paths: []core.ReplacedPath{{Path: "TradeSkillMaster/Core.lua"}, {Path: "TradeSkillMaster/TSM.toc"}},
					Note:  "TradeSkillMaster: 2 of its files were replaced outside lmm (by you or another program, such as an addon's own updater), so lmm kept them and the game still has them: TradeSkillMaster/Core.lua, TradeSkillMaster/TSM.toc - `lmm mod restore 26886 -s curseforge` puts lmm's files back",
				},
			},
		},
		{
			"mod_file_entry",
			core.ModFileEntry{Path: "Data/Sample.esp", Size: 1234, Deployed: true},
		},
		{
			// Files is deliberately non-empty (MergedPakOnly and a non-empty
			// Files never co-occur on a real report) to pin ModFileEntry's
			// wire shape nested inside - same convention as install_plan
			// above.
			"mod_files_report",
			core.ModFilesReport{
				Mod: domain.InstalledMod{
					Mod:         domain.Mod{ID: "42", SourceID: "nexusmods", Name: "Sample Mod", Version: "1.2.3", GameID: "skyrim-se", UpdatedAt: fixedTime},
					ProfileName: "default", InstalledAt: fixedTime, UpdatePolicy: domain.UpdateNotify,
				},
				Files: []core.ModFileEntry{
					{Path: "Data/Sample.esp", Size: 1234, Deployed: true},
				},
			},
		},
		{
			// Every optional key is populated (Locked/LockedVersion/Refusal
			// and CacheMissing together) - on a real plan a locked rollback and
			// a missing cache entry can co-occur, but the golden's job is to
			// pin each key's wire shape, not to be a plausible plan (same
			// convention as update_plan above).
			"rollback_plan",
			core.RollbackPlan{
				Mod: domain.InstalledMod{
					Mod:         domain.Mod{ID: "42", SourceID: "nexusmods", Name: "Sample Mod", Version: "1.2.3", GameID: "skyrim-se", UpdatedAt: fixedTime},
					ProfileName: "default", InstalledAt: fixedTime, UpdatePolicy: domain.UpdateNotify,
				},
				FromVersion:   "1.2.3",
				ToVersion:     "1.2.2",
				Locked:        true,
				LockedVersion: "1.2.3",
				Refusal:       "Sample Mod is locked at v1.2.3 in profile default - unlock with 'lmm mod unlock -s nexusmods -p default 42' first",
				CacheMissing:  true,
			},
		},
		{
			// The catalog match row: every key populated, including the
			// derived local game_id that keeps a CurseForge add keyed
			// "minecraft" rather than its numeric identifier (#307).
			"game_catalog_match",
			core.GameCatalogMatch{Identifier: "432", Name: "Minecraft", Slug: "minecraft", GameID: "minecraft"},
		},
		{
			// `lmm game add --query`'s document: the query echoed back
			// beside its matches, so a stored response is self-describing.
			"game_catalog_report",
			core.GameCatalogReport{
				SourceID: "curseforge",
				Query:    "mine",
				Matches: []core.GameCatalogMatch{
					{Identifier: "432", Name: "Minecraft", Slug: "minecraft", GameID: "minecraft"},
				},
			},
		},
		{
			// #563: one version type, the row both documents below carry.
			"game_version_type",
			core.GameVersionType{ID: 67408, Name: "WoW Classic", Slug: "wow-classic"},
		},
		{
			// #563: `lmm game version-types --json` - a source's version
			// types for one game, sorted by name, each by id, name and slug.
			"game_version_types_report",
			core.GameVersionTypesReport{
				GameID: "wow-classic", SourceID: "curseforge",
				Types: []core.GameVersionType{
					{ID: 67408, Name: "WoW Classic", Slug: "wow-classic"},
					{ID: 517, Name: "WoW Retail", Slug: "game"},
				},
			},
		},
		{
			// #563: a --curseforge-version-type naming no type, with every
			// valid type in the envelope's details.
			"game_version_type_error",
			core.GameVersionTypeError{
				GameID: "wow-classic", SourceID: "curseforge", Value: "classic",
				Reason: core.GameVersionTypeUnknown,
				Types: []core.GameVersionType{
					{ID: 67408, Name: "WoW Classic", Slug: "wow-classic"},
					{ID: 517, Name: "WoW Retail", Slug: "game"},
				},
			},
		},
		{
			// #567: one systemd user unit's state, as `lmm service status`
			// reports it.
			"unit_status",
			core.UnitStatus{
				Name: "lmm-serve.service", Installed: true, Origin: core.UnitOriginUser,
				Path:    "/home/user/.config/systemd/user/lmm-serve.service",
				Enabled: true, Active: true, EnabledState: "enabled", ActiveState: "active",
			},
		},
		{
			// #567: `lmm service install|uninstall|status`'s document. The
			// units list is a list so #569's timer joins it without a new
			// shape.
			"service_report",
			core.ServiceReport{
				Changed: true,
				Units: []core.UnitStatus{{
					Name: "lmm-serve.service", Installed: true, Origin: core.UnitOriginPackage,
					Path:         "/usr/lib/systemd/user/lmm-serve.service",
					EnabledState: "disabled", ActiveState: "inactive",
				}},
				Linger: false,
			},
		},
		{
			// #582: a source whose key lmm-serve will not see - it comes
			// only from this shell's environment. Never the key itself.
			"service_report_env_only_credentials",
			core.ServiceReport{
				Units: []core.UnitStatus{{
					Name: "lmm-serve.service", Installed: true, Origin: core.UnitOriginUser,
					Path:    "/home/user/.config/systemd/user/lmm-serve.service",
					Enabled: true, Active: true, EnabledState: "enabled", ActiveState: "active",
				}},
				EnvOnlyCredentials: []core.EnvOnlyCredential{
					{SourceID: "curseforge", Name: "CurseForge", EnvVar: "CURSEFORGE_API_KEY"},
				},
			},
		},
		{
			// #649: `lmm service status|restart`'s document with the binary
			// each unit runs beside the running one - here a unit left on a
			// previous mise Go install's build.
			"service_report_binary_mismatch",
			core.ServiceReport{
				Units: []core.UnitStatus{{
					Name: "lmm-serve.service", Installed: true, Origin: core.UnitOriginUser,
					Path:    "/home/user/.config/systemd/user/lmm-serve.service",
					Enabled: true, Active: true, EnabledState: "enabled", ActiveState: "active",
					Binary:         &core.LmmBinary{Path: "/home/user/.local/share/mise/installs/go/1.27.3/bin/lmm", Version: "2.3.0 (dev: v2.3.0-39-gdef)"},
					BinaryMismatch: true,
				}},
				Running: &core.LmmBinary{Path: "/home/user/.local/share/mise/installs/go/1.27.4/bin/lmm", Version: "2.3.0 (dev: v2.3.0-484-gabc)"},
			},
		},
		{
			// #649: `lmm service install` (or `restart --switch`) over a
			// unit on another binary says what it changed.
			"service_report_binary_updated",
			core.ServiceReport{
				Changed: true,
				Units: []core.UnitStatus{{
					Name: "lmm-serve.service", Installed: true, Origin: core.UnitOriginUser,
					Path:    "/home/user/.config/systemd/user/lmm-serve.service",
					Enabled: true, Active: true, EnabledState: "enabled", ActiveState: "active",
					Binary:         &core.LmmBinary{Path: "/home/user/.local/share/mise/installs/go/1.27.4/bin/lmm", Version: "2.3.0"},
					Change:         core.UnitUpdated,
					PreviousBinary: "/home/user/.local/share/mise/installs/go/1.27.3/bin/lmm",
					Restarted:      true,
				}},
			},
		},
		{
			"lmm_binary",
			core.LmmBinary{Path: "/usr/bin/lmm", Version: core.UnknownBinaryVersion},
		},
		{
			"env_only_credential",
			core.EnvOnlyCredential{SourceID: "nexusmods", Name: "Nexus Mods", EnvVar: "NEXUSMODS_API_KEY"},
		},
		{
			// #333's source-removal refusal: the games that still map the
			// source, so a frontend names them instead of saying "in use".
			"source_in_use_error",
			core.SourceInUseError{SourceID: "my-mods", Games: []string{"alpha", "zeta"}},
		},
		{
			// #326 fix wave's M5 (epic review M-4): the mirror one level
			// down - installed mods, not games, still referencing a source
			// UpdateGameSources was asked to drop from the map.
			"game_source_in_use_error",
			core.GameSourceInUseError{SourceID: "nexusmods", GameID: "skyrim-se", Count: 1, Mods: []string{"nexusmods:m1"}},
		},
		{
			// #501: `lmm launch --json` for a Steam game started as a
			// transient systemd user service, with a Force launch's drift
			// warning - every optional key populated.
			"launch_result",
			core.LaunchResult{
				Game: "valheim", Profile: "default", Method: "steam",
				Argv: []string{"/usr/bin/steam", "steam://rungameid/892970"},
				Command: []string{"systemd-run", "--user", "--collect", "--service-type=exec", "--unit=lmm-launch-valheim-abcd1234", "--description=lmm: Valheim",
					"--setenv=DISPLAY=:0", "--", "/usr/bin/steam", "steam://rungameid/892970"},
				Unit: "lmm-launch-valheim-abcd1234", Requested: true, Undeployed: 2,
				Warnings: []string{"launching anyway: 2 enabled mod(s) in profile \"default\" of valheim are not deployed; deploy first (`lmm launch --deploy`)"},
			},
		},
		{
			// #501: a dry run of a launch.command game started detached
			// (no systemd): no unit, Command is Argv, nothing requested.
			"launch_result_dry_run_detached",
			core.LaunchResult{
				Game: "wow", Profile: "default", Method: "command",
				Argv:    []string{"/usr/bin/lutris", "lutris:rungame/wow"},
				Command: []string{"/usr/bin/lutris", "lutris:rungame/wow"},
				DryRun:  true,
			},
		},
		{
			// #501: GameStatus.launch for a game that can launch.
			"launch_info",
			core.LaunchInfo{Method: "steam"},
		},
		{
			// #501: GameStatus.launch for one that cannot: the reason is
			// the Play button's tooltip.
			"launch_info_reason",
			core.LaunchInfo{Reason: "it has no launch.command in games.yaml and lmm found no Steam app id for it"},
		},
		{
			// #501: the drift refusal's Details - what the web UI's
			// Deploy & launch choice renders from.
			"launch_drift_error",
			core.LaunchDriftError{GameID: "valheim", Profile: "default", Undeployed: 2, StillDeployed: 1, ModPathError: "mod_path /g/mods does not exist"},
		},
		{
			// #648 review: the open's refusal of a database a newer lmm
			// already migrated - the same details as the running one's.
			"schema_too_new_error",
			core.SchemaTooNewError{Code: core.SchemaTooNewCode, Version: 29, Supported: 28},
		},
		{
			// #648: the refusal a running lmm gives once a newer lmm has
			// migrated the database - the web UI's restart banner reads
			// its code and both versions.
			"schema_upgraded_error",
			core.SchemaUpgradedError{Code: core.SchemaTooNewCode, Version: 29, Supported: 28},
		},
		{
			// #427: a mod_path lmm deployed into that has gone, with the
			// repair a frontend can offer as a button - here the BepInEx
			// game's root.
			"mod_path_missing_error",
			core.ModPathMissingError{
				GameID: "human-host", ModPath: "/games/human-host/mods",
				Reason: "does not exist", DeployedFiles: 4, SuggestedModPath: "/games/human-host",
			},
		},
		{
			// #427 review F3: an absent mod_path a deploy could not create -
			// the install path is gone too.
			"mod_path_missing_error_install_path_missing",
			core.ModPathMissingError{
				GameID: "skyrim-se", ModPath: "/games/skyrim-se/Data", Reason: "does not exist",
				InstallPath: "/games/skyrim-se", InstallPathMissing: true,
			},
		},
		{
			// #427 review F3: an absent mod_path outside the install path.
			"mod_path_missing_error_outside_install_path",
			core.ModPathMissingError{
				GameID: "skyrim-se", ModPath: "/old-library/skyrim-se/Data", Reason: "does not exist",
				InstallPath: "/games/skyrim-se", OutsideInstallPath: true,
			},
		},
		{
			// #451: a mod_path changed behind lmm's back, with files still
			// deployed under the old one.
			"mod_path_moved_error",
			core.ModPathMissingError{
				GameID: "skyrim-se", ModPath: "/games/skyrim-se/Mods", Reason: "is not where lmm deployed its files",
				DeployedFiles: 3,
				DeployedUnder: []core.DeployedUnder{{ModPath: "/games/skyrim-se/Data", Files: 3, Profiles: []string{"default", "survival"}}},
			},
		},
		{
			"deployed_under",
			core.DeployedUnder{ModPath: "/games/skyrim-se/Data", Files: 3, Profiles: []string{"default"}},
		},
		{
			// #528: an install_path change that is not a move of the whole
			// folder - the old one is still there.
			"game_install_path_in_use_error",
			core.GameInstallPathInUseError{
				GameID: "valheim", InstallPath: "/games/valheim", NewInstallPath: "/mnt/library/valheim",
				ModPath: "/games/valheim/BepInEx/plugins", NewModPath: "/mnt/library/valheim/BepInEx/plugins",
				DeployedFiles: 3, Profiles: []core.ProfileDeployedFiles{{Profile: "default", DeployedFiles: 3}},
				OldInstallPathExists: true,
			},
		},
		{
			// #528: a move whose new folder lacks some of what lmm recorded,
			// including a replaced file's backup target.
			"game_install_path_in_use_error_missing",
			core.GameInstallPathInUseError{
				GameID: "valheim", InstallPath: "/games/valheim", NewInstallPath: "/mnt/library/valheim",
				ModPath: "/games/valheim/BepInEx/plugins", NewModPath: "/mnt/library/valheim/BepInEx/plugins",
				DeployedFiles: 3, Profiles: []core.ProfileDeployedFiles{{Profile: "default", DeployedFiles: 3}},
				Originals: 2, MissingFiles: 1, MissingOriginals: 1,
			},
		},
		{
			// #451: a move refused while files are deployed under a
			// mod_path other than the current one.
			"game_mod_path_in_use_error_deployed_under",
			core.GameModPathInUseError{
				GameID: "skyrim-se", ModPath: "/games/skyrim-se/Mods", NewModPath: "/games/skyrim-se/Other",
				DeployedUnder: []string{"/games/skyrim-se/Data"},
				DeployedFiles: 3, ActiveProfile: "default",
				Profiles: []core.ProfileDeployedFiles{{Profile: "default", DeployedFiles: 3}},
			},
		},
		{
			// #427/#456: a mod_path move refused because it would strand
			// deployed files, naming every profile that has them (#427
			// review F2).
			"game_mod_path_in_use_error",
			core.GameModPathInUseError{
				GameID: "skyrim-se", ModPath: "/games/skyrim-se/Data", NewModPath: "/games/skyrim-se/Mods",
				DeployedFiles: 12, ActiveProfile: "default",
				Profiles: []core.ProfileDeployedFiles{
					{Profile: "default", DeployedFiles: 10},
					{Profile: "survival", DeployedFiles: 2},
				},
			},
		},
		{
			// #445 audit: a live file only a non-active profile records,
			// whose mod the active profile lists - it has to be recorded
			// under the active profile before any purge can clear it.
			"game_mod_path_in_use_error_listed_unrecorded",
			core.GameModPathInUseError{
				GameID: "skyrim-se", ModPath: "/games/skyrim-se/Data", NewModPath: "/games/skyrim-se/Mods",
				DeployedFiles: 1, ActiveProfile: "survival",
				Profiles:         []core.ProfileDeployedFiles{{Profile: "default", DeployedFiles: 1}},
				ListedUnrecorded: 1, NeedsApply: true,
			},
		},
		{
			// #445 final gate F-C: such a file whose mod the active profile
			// lists at a version no cache holds and no source lmm has can
			// supply - only an edit of that profile's document ends it.
			"game_mod_path_in_use_error_listed_unavailable",
			core.GameModPathInUseError{
				GameID: "skyrim-se", ModPath: "/games/skyrim-se/Data", NewModPath: "/games/skyrim-se/Mods",
				DeployedFiles: 1, ActiveProfile: "survival",
				Profiles:         []core.ProfileDeployedFiles{{Profile: "default", DeployedFiles: 1}},
				ListedUnrecorded: 1,
				ListedUnavailable: []core.ListedVersionUnavailable{{
					SourceID: "local", ModID: "a", Version: "2.0", Cached: []string{"unknown"},
					ProfileFile: "/home/user/.config/lmm/games/skyrim-se/profiles/survival.yaml",
				}},
			},
		},
		{
			// #445 gate 2, G2-1: such a file another game sharing the
			// directory records too - that game's non-active profile has to
			// let it go before the active profile can record it.
			"game_mod_path_in_use_error_release_first",
			core.GameModPathInUseError{
				GameID: "skyrim-se", ModPath: "/games/shared/Data", NewModPath: "/games/skyrim-se/Mods",
				DeployedFiles: 1, ActiveProfile: "survival",
				Profiles:         []core.ProfileDeployedFiles{{Profile: "default", DeployedFiles: 1}},
				ListedUnrecorded: 1, NeedsApply: true,
				ReleaseFirst: []core.OtherGameProfile{{GameID: "skyrim-vr", Profile: "vanilla"}},
			},
		},
		{
			// #445 gate 2, G2-1: a file the active profile lists that another
			// game keeps for its own active profile - that game's, so the
			// active profile's apply deploys the mod after the move.
			"game_mod_path_in_use_error_apply_after_move",
			core.GameModPathInUseError{
				GameID: "skyrim-se", ModPath: "/games/shared/Data", NewModPath: "/games/skyrim-se/Mods",
				DeployedFiles: 1, ActiveProfile: "survival",
				Profiles:       []core.ProfileDeployedFiles{{Profile: "default", DeployedFiles: 1}},
				ApplyAfterMove: true,
			},
		},
		{
			// One entry of game_mod_path_in_use_error's release_first.
			"other_game_profile",
			core.OtherGameProfile{GameID: "skyrim-vr", Profile: "vanilla"},
		},
		{
			// One entry of game_mod_path_in_use_error's listed_unavailable:
			// a mod listed with no version, and nothing of it cached.
			"listed_version_unavailable",
			core.ListedVersionUnavailable{SourceID: "local", ModID: "b", ProfileFile: "/home/user/.config/lmm/games/skyrim-se/profiles/survival.yaml"},
		},
		{
			// #445 gate 2, G2-3: one the cache holds at the listed version,
			// whose deployment at another version by another profile is what
			// no apply can replace.
			"listed_version_unavailable_live",
			core.ListedVersionUnavailable{
				SourceID: "local", ModID: "k", Version: "2.0", Cached: []string{"1.0", "2.0"},
				LiveVersion: "1.0", LiveProfile: "default",
				ProfileFile: "/home/user/.config/lmm/games/skyrim-se/profiles/survival.yaml",
			},
		},
		{
			// One profile's share of game_mod_path_in_use_error.
			"profile_deployed_files",
			core.ProfileDeployedFiles{Profile: "survival", DeployedFiles: 2},
		},
		{
			// #427: a game row whose mod_path is gone carries the sentence
			// that repairs it.
			"game_list_entry_mod_path_error",
			core.GameListEntry{
				Game:         jsonGoldenGame,
				ModPathError: "mod_path /games/skyrim-se/Data does not exist, but lmm recorded 4 deployed file(s) under it; if the game still loads mods from there, run `lmm deploy --game skyrim-se` to put the active profile's back, or, if it loads them from somewhere else, purge them and run `lmm game edit skyrim-se --mod-path <path>`, which names the purge each profile needs",
			},
		},
		{
			// #373: a bare mod ID that matched more than one source. Caveat
			// is populated here because `update` alone adds one; the
			// uninstall/mod-edit refusals omit it (omitempty).
			"ambiguous_mod_error",
			core.AmbiguousModError{
				ModID: "alpha", Profile: "default",
				Sources: []string{"localmods", "repo"},
				Flag:    "--source",
				Caveat:  "(local mods cannot be update-checked)",
			},
		},
		{
			// #505: an update whose advertised file is gone, refused rather
			// than replaced by a same-label file of another flavor. The
			// candidates are what the user can pick with `lmm install --file`.
			"update_target_unavailable_error",
			core.UpdateTargetUnavailableError{
				SourceID: "curseforge", ModID: "4242", ModName: "Big Pack", Profile: "default",
				TargetVersion:  "1.9.0",
				MissingFileIDs: []string{"8999930"},
				Advertised:     true,
				Candidates: []core.UpdateTargetCandidate{
					{ID: "8999990", Name: "bigpack-fabric-1.20.1-1.9.0", Version: "1.9.0", Category: "release"},
				},
			},
		},
		{
			// #505: one candidate file. Category is omitted when the source
			// sets none (custom sources).
			"update_target_candidate",
			core.UpdateTargetCandidate{ID: "x-2", Name: "pack-x", Version: "2.0"},
		},
		{
			// #79: the credential a frontend cannot read and the action
			// that fixes it. Sources is present because a single damaged
			// row names only itself - a key-file-level failure (missing,
			// permissions, malformed) carries no sources and drops the key.
			// Err is absent from the wire (json:"-"), like every other
			// typed error here: it exists for errors.Is/As, not a client.
			"token_key_error",
			core.TokenKeyError{
				KeyPath: "/home/u/.local/share/lmm/key",
				Reason:  "undecryptable",
				Sources: []string{"nexusmods"},
			},
		},
		{
			// The field-named rejection an SPA form renders against the
			// offending input. Err is deliberately absent from the wire
			// (json:"-"): it exists for errors.Is, not for a client.
			"game_spec_error",
			core.GameSpecError{
				Field:  "install_path",
				Value:  "/games/nope",
				Reason: "path does not exist",
				Err:    domain.ErrInvalidGameID,
			},
		},
		{
			// One detect listing row: the embedded DetectedGame flat (as
			// every whole-record wire type in this file embeds its record),
			// plus the 1-based index a selection names and the
			// already-configured marker.
			"game_detect_entry",
			core.GameDetectEntry{
				DetectedGame: domain.DetectedGame{
					Detector: domain.DetectorSteam, DetectorID: "489830", SteamAppID: "489830", Slug: "skyrim-se", Name: "Skyrim Special Edition",
					InstallPath: "/games/skyrim", ModPath: "/games/skyrim/Data",
					NexusID: "skyrimspecialedition", Known: true,
				},
				Index:             1,
				AlreadyConfigured: true,
			},
		},
		{
			// #206's unknown row, pinned as its own golden because a client
			// branches on exactly these two absences: no "known" member
			// (omitzero) and "index": 0, which is what says "installed, but
			// a detect selection cannot name it - add it from the detected
			// game instead".
			"game_detect_entry_unknown",
			core.GameDetectEntry{
				DetectedGame: domain.DetectedGame{
					Detector: domain.DetectorSteam, DetectorID: "526870", SteamAppID: "526870", Slug: "satisfactory", Name: "Satisfactory",
					InstallPath: "/games/satisfactory",
				},
			},
		},
		{
			// The pre-selection listing GET /api/v1/games/detect answers
			// with: rows plus the scan's own warnings, carried in the
			// document rather than written to stderr (Ruling 15).
			"game_detect_listing",
			core.GameDetectListing{
				Games: []core.GameDetectEntry{{
					DetectedGame: domain.DetectedGame{
						Detector: domain.DetectorSteam, DetectorID: "489830", SteamAppID: "489830", Slug: "skyrim-se", Name: "Skyrim Special Edition",
						InstallPath: "/games/skyrim", ModPath: "/games/skyrim/Data",
						NexusID: "skyrimspecialedition", Known: true,
					},
					Index: 1,
				}, {
					// The wider listing (GET /api/v1/games/detect?all=1,
					// `lmm game detect --include-unknown`) mixes both row
					// kinds in scan order; the known rows keep 1..N and the
					// unknown ones carry no index at all (#206).
					DetectedGame: domain.DetectedGame{
						Detector: domain.DetectorSteam, DetectorID: "526870", SteamAppID: "526870", Slug: "satisfactory", Name: "Satisfactory",
						InstallPath: "/games/satisfactory",
					},
				}},
				Warnings: []string{"steam library /mnt/games could not be read"},
			},
		},
		{
			// #350's originals-store manifest row, which is also what
			// every snapshot document carries as "the originals in
			// force". The deploy shape (a mod identity beside the op) -
			// a profile override's row carries the same keys with
			// source_id/mod_id omitted.
			"original_file",
			core.OriginalFile{
				Root:         core.OriginalRootModPath,
				RelativePath: "Data/shipped.esp",
				SHA256:       "3f786850e387550fdab836ed7e6dc881de23001b1b4bd0e0e2a4a9d1d8d1a1f1",
				Size:         4096,
				// Review finding 6: the mode the file had, so an
				// executable comes back executable.
				Mode:       0o755,
				CapturedAt: fixedTime,
				Op:         core.OriginalOpDeploy,
				SourceID:   "nexusmods",
				ModID:      "42",
				Profile:    "default",
			},
		},
		{
			// The snapshot document itself (#350): the file on disk AND
			// the wire shape /api/v1 hands back. Four halves - the
			// profile export, the installed rows, the deployed-files
			// manifest, the originals in force.
			"snapshot",
			core.Snapshot{
				Name: "before-tweaks", GameID: "skyrim-se", Profile: "default",
				CreatedAt: fixedTime,
				ProfileDocument: &domain.ExportedProfile{
					Name: "default", GameID: "skyrim-se",
					Mods: []domain.ModReference{{
						SourceID: "nexusmods", ModID: "42", Version: "1.2.3",
						FileIDs: []string{"1"}, Locked: true,
					}},
				},
				Installed: []domain.InstalledMod{{
					Mod:         jsonGoldenMod,
					ProfileName: "default", UpdatePolicy: domain.UpdateNotify,
					InstalledAt: fixedTime, Enabled: true, Deployed: true,
					LinkMethod: domain.LinkSymlink, FileIDs: []string{"1"},
				}},
				DeployedFiles: []core.SnapshotFile{{
					RelativePath: "Data/mod.esp", SourceID: "nexusmods", ModID: "42",
					SHA256: "3f786850e387550fdab836ed7e6dc881de23001b1b4bd0e0e2a4a9d1d8d1a1f1", Size: 2048,
				}},
				Originals: []core.OriginalFile{{
					Root: core.OriginalRootModPath, RelativePath: "Data/shipped.esp",
					SHA256: "9c1185a5c5e9fc54612808977ee8f548b2258d31", Size: 4096,
					CapturedAt: fixedTime, Op: core.OriginalOpDeploy,
					SourceID: "nexusmods", ModID: "42", Profile: "default",
				}},
			},
		},
		{
			// A tracked path that was NOT on disk: recorded rather than
			// dropped, with no checksum, because "tracked and absent" is a
			// different fact from "never tracked".
			"snapshot_file_missing",
			core.SnapshotFile{
				RelativePath: "Data/gone.esp", SourceID: "nexusmods", ModID: "42", Missing: true,
			},
		},
		{
			"snapshot_file",
			core.SnapshotFile{
				RelativePath: "Data/mod.esp", SourceID: "nexusmods", ModID: "42",
				SHA256: "3f786850e387550fdab836ed7e6dc881de23001b1b4bd0e0e2a4a9d1d8d1a1f1", Size: 2048,
			},
		},
		{
			"snapshot_result",
			core.SnapshotResult{
				Name: "before-tweaks", GameID: "skyrim-se", Profile: "default",
				CreatedAt: fixedTime, Path: "/home/u/.local/share/lmm/snapshots/skyrim-se/before-tweaks.json",
				Mods: 12, DeployedFiles: 340, Originals: 3, SizeBytes: 1048576,
			},
		},
		{
			"snapshot_info",
			core.SnapshotInfo{
				Name: "auto-deploy-20260827-120000", GameID: "skyrim-se", Profile: "default",
				CreatedAt: fixedTime, Auto: true,
				Mods: 12, DeployedFiles: 340, Originals: 3, SizeBytes: 1048576,
			},
		},
		{
			"snapshot_listing",
			core.SnapshotListing{
				GameID: "skyrim-se",
				Snapshots: []core.SnapshotInfo{{
					Name: "before-tweaks", GameID: "skyrim-se", Profile: "default",
					CreatedAt: fixedTime, Mods: 12, DeployedFiles: 340, Originals: 3, SizeBytes: 1048576,
				}},
				Warnings: []string{"broken.json could not be read: parsing the snapshot: unexpected EOF"},
			},
		},
		{
			// The restore plan (#350): what `snapshot restore --dry-run`
			// prints and what the confirm modal renders. The refusals
			// list is the point - a version a source can no longer serve
			// is visible BEFORE anything is purged.
			"snapshot_restore_plan",
			core.SnapshotRestorePlan{
				GameID: "skyrim-se", Profile: "default",
				Snapshot: "before-tweaks", CreatedAt: fixedTime,
				ToPurge: []domain.InstalledMod{{
					Mod:         jsonGoldenMod,
					ProfileName: "default", UpdatePolicy: domain.UpdateNotify,
					InstalledAt: fixedTime, Enabled: true, Deployed: true,
					LinkMethod: domain.LinkSymlink,
				}},
				// Review finding 2: the restore also carries the switch
				// back to the snapshot's profile, so the plan says which
				// profile it is switching away from and what that costs.
				ActiveProfile: "survival",
				ToPurgeActive: []domain.InstalledMod{{
					Mod:         jsonGoldenMod,
					ProfileName: "survival", UpdatePolicy: domain.UpdateNotify,
					InstalledAt: fixedTime, Enabled: true, Deployed: true,
					LinkMethod: domain.LinkSymlink,
				}},
				Originals: []core.SnapshotRestoreOriginal{{
					Root: core.OriginalRootModPath, RelativePath: "Data/shipped.esp",
					Status: core.SnapshotOriginalRestorable,
				}, {
					Root: core.OriginalRootInstallPath, RelativePath: "Data/game.ini",
					Status: core.SnapshotOriginalUnavailable,
					Reason: "checksum 9c11 does not match the recorded 3f78",
				}},
				Mods: []core.SnapshotRestoreMod{{
					SourceID: "nexusmods", ModID: "42", Name: "Sample Mod",
					Version: "1.2.3", Cached: true,
				}, {
					SourceID: "curseforge", ModID: "7", Name: "Gone Mod",
					Version: "0.9", Error: "no downloadable files",
				}},
				Refusals: []core.InstalledRef{{
					SourceID: "curseforge", ModID: "7", Name: "Gone Mod",
					Version: "0.9", Reason: "no downloadable files",
				}},
				ProfileChanged: true,
			},
		},
		{
			// #269 x #350: the restore's account of a Steam Workshop item.
			// ToPurge is EMPTY and external names it - the same split
			// purge_plan_external pins - and the Mods row carries
			// external/updated_at with Cached FALSE and no Error, because
			// "not cached" here must not read as "will be downloaded".
			// external_missing is the second row: the item was unsubscribed
			// after the snapshot, which is a finding, not a refusal, so
			// refusals stays absent.
			"snapshot_restore_plan_external",
			core.SnapshotRestorePlan{
				GameID: "skyrim-se", Profile: "default",
				Snapshot: "before-tweaks", CreatedAt: fixedTime,
				ToPurge:   []domain.InstalledMod{},
				External:  []string{"Workshop Item", "Gone Workshop Item"},
				Originals: []core.SnapshotRestoreOriginal{},
				Mods: []core.SnapshotRestoreMod{{
					SourceID: "steamworkshop", ModID: "3617086610", Name: "Workshop Item",
					Version: "7987119735124793734", External: true, UpdatedAt: fixedTime,
				}, {
					SourceID: "steamworkshop", ModID: "3617086611", Name: "Gone Workshop Item",
					Version: "7987119735124793735", External: true, ExternalMissing: true,
				}},
			},
		},
		{
			"snapshot_restore_original",
			core.SnapshotRestoreOriginal{
				Root: core.OriginalRootModPath, RelativePath: "Data/shipped.esp",
				Status: core.SnapshotOriginalRestorable,
			},
		},
		{
			"snapshot_restore_mod",
			core.SnapshotRestoreMod{
				SourceID: "nexusmods", ModID: "42", Name: "Sample Mod",
				Version: "1.2.3", Cached: true,
			},
		},
		{
			// The restore result, in its most informative shape: a
			// partial restore. This is also what
			// SnapshotRestorePartialError's "details" carries.
			"snapshot_restore_result",
			core.SnapshotRestoreResult{
				Snapshot: "before-tweaks", Profile: "default",
				SwitchedFrom:      "survival",
				SafetySnapshot:    "auto-snapshot_restore-20260827-120000",
				Purged:            4,
				OriginalsRestored: 2,
				OriginalsSkipped: []core.SnapshotRestoreOriginal{{
					Root: core.OriginalRootInstallPath, RelativePath: "Data/game.ini",
					Status: core.SnapshotOriginalUnavailable,
					Reason: "the stored copy is missing",
				}},
				Disabled: 1, Enabled: 2, Installed: 3, Replaced: 1, Deployed: 7,
				// #386: a mod the restored profile does not list. Its
				// download and its row are kept, so it is neither a refusal
				// nor a failure - it is the reason `lmm list` counts one
				// more mod than the profile has.
				LeftInstalled: []core.InstalledRef{{
					SourceID: "nexusmods", ModID: "13", Name: "Stock Override",
					Version: "2.0", Reason: "not listed in the restored profile; its download is kept",
				}},
				Refused: []core.InstalledRef{{
					SourceID: "curseforge", ModID: "7", Name: "Gone Mod",
					Version: "0.9", Reason: "no downloadable files",
				}},
				Notes:    []string{"the current state was recorded as auto-snapshot_restore-20260827-120000"},
				Warnings: []string{"could not sync merged pak"},
			},
		},
		{
			// #687 review: `lmm profile remove-entry --dry-run --json`, and
			// its result.
			"profile_entry_remove_plan",
			core.ProfileEntryRemovePlan{
				GameID: "wow", Profile: "default", SourceID: "curseforge", ModID: "26886",
				ModName: "TradeSkillMaster", Version: "2.14.3", PendingInstall: true,
			},
		},
		{
			// #687: one installed row of a game games.yaml does not list.
			"unknown_game_mod",
			goldenUnknownGameMod,
		},
		{
			"unknown_game",
			goldenUnknownGame,
		},
		{
			// #687: `lmm game prune --dry-run --json`, and Setup's list.
			"game_prune_plan",
			core.GamePrunePlan{Games: []core.UnknownGame{goldenUnknownGame, goldenUnknownGameKept}, Mods: 1},
		},
		{
			// #687: `lmm game prune --json`.
			"game_prune_result",
			core.GamePruneResult{Games: []string{"1"}, Mods: 1, Kept: []core.UnknownGame{goldenUnknownGameKept}},
		},
		{
			// #678: one cache entry a prune removes.
			"cache_prune_entry",
			goldenCachePruneEntry,
		},
		{
			"cache_prune_skip",
			core.CachePruneSkip{GameID: "skyrim-se", Reason: "reading snapshot before.json: unexpected end of JSON input"},
		},
		{
			// #678: `lmm cache prune --dry-run --json`.
			"cache_prune_plan",
			core.CachePrunePlan{
				KeepPreviousVersions: 3, Games: []string{"skyrim-se", "wow"},
				Entries:  []core.CachePruneEntry{goldenCachePruneEntry, goldenCachePruneVariant},
				Versions: 2, Bytes: 3072,
				Skipped:            []core.CachePruneSkip{{GameID: "wow", Reason: "reading profile raid of wow: yaml: line 3: did not find expected key"}},
				IncludeUninstalled: true,
				Uninstalled:        []core.CacheUninstalledMod{goldenCacheUninstalled},
			},
		},
		{
			// #678 review S5: a mod nothing references.
			"cache_uninstalled_mod",
			goldenCacheUninstalled,
		},
		{
			// #678: `lmm cache prune --json`.
			"cache_prune_result",
			core.CachePruneResult{
				Entries: []core.CachePruneEntry{goldenCachePruneEntry}, Versions: 1, Bytes: 2048,
				Warnings: []string{"could not prune version 0.9 of Other Mod from the cache: permission denied"},
			},
		},
		{
			// #678: a flow's prune afterwards, on its plan and its result.
			"cache_prune_summary",
			core.CachePruneSummary{Versions: 1, Bytes: 2048, Entries: []core.CachePruneEntry{goldenCachePruneEntry}},
		},
		{
			"cache_game_status",
			goldenCacheGameStatus,
		},
		{
			// #678: `lmm cache status --json`.
			"cache_status",
			core.CacheStatus{
				KeepPreviousVersions: 3, Games: []core.CacheGameStatus{goldenCacheGameStatus},
				Bytes: 1073741824, ReclaimableBytes: 536870912, ReclaimableVersions: 4,
				UninstalledBytes: 4096,
			},
		},
		{
			"snapshot_delete_result",
			core.SnapshotDeleteResult{Name: "before-tweaks", GameID: "skyrim-se", Deleted: true},
		},
		{
			// #359: `lmm game show <id>`'s document - a game-list row plus
			// the loader report. The embedded Game carries the DECLARATION
			// under "loader"; what is actually on disk is the separate
			// "loader_status".
			"game_detail",
			core.GameDetail{
				GameListEntry: goldenGameDetailEntry,
				Loader: &core.LoaderStatus{
					GameID:          "valheim",
					Declared:        &domain.GameLoader{Kind: domain.LoaderKindBepInEx, Version: "5.4.23.5"},
					DetectedRuntime: domain.LoaderRuntimeMono, DetectedBootstrap: domain.LoaderBootstrapProton,
					EffectiveRuntime: domain.LoaderRuntimeMono, EffectiveBootstrap: domain.LoaderBootstrapProton,
					LaunchOption: core.BepInExLaunchOptionProton,
					Installed:    true,
					LoadedAt:     "2026-08-27T12:00:00Z",
				},
			},
		},
		{
			// #605: `lmm game show`'s document for a game with a prefix -
			// here one games.yaml names, resolved, with the user Proton
			// gives every prefix. game_detail.golden is a game with
			// nothing to show, and carries no prefix_status member at all.
			"game_detail_prefix",
			core.GameDetail{
				GameListEntry: core.GameListEntry{
					Game: domain.Game{
						ID: "skyrim-se", Name: "Skyrim Special Edition",
						InstallPath: "/home/user/Games/Heroic/Skyrim Special Edition",
						ModPath:     "/home/user/Games/Heroic/Skyrim Special Edition/Data",
						SourceIDs:   map[string]string{"nexusmods": "skyrimspecialedition"},
						Prefix:      "/home/user/Games/Heroic/Prefixes/skyrim",
					},
				},
				Loader: &core.LoaderStatus{GameID: "skyrim-se"},
				Prefix: &core.PrefixStatus{
					Path: "/home/user/Games/Heroic/Prefixes/skyrim", Origin: core.PrefixOriginExplicit,
					User: "steamuser", UserOrigin: core.PrefixUserProton,
					UserPath: "/home/user/Games/Heroic/Prefixes/skyrim/drive_c/users/steamuser",
					Resolved: true,
				},
			},
		},
		{
			// #605: a prefix derived from Steam's compatdata, found in two
			// libraries - the most recently used wins, and the document
			// says which, from where, and why.
			"prefix_status",
			core.PrefixStatus{
				Path:       "/mnt/games/SteamLibrary/steamapps/compatdata/489830/pfx",
				Origin:     core.PrefixOriginSteam,
				SteamAppID: "489830",
				Library:    "/mnt/games/SteamLibrary",
				Candidates: []core.PrefixCandidate{
					{Library: "/mnt/games/SteamLibrary", Path: "/mnt/games/SteamLibrary/steamapps/compatdata/489830/pfx", ModifiedAt: fixedTime},
					{Library: "/home/user/.local/share/Steam", Path: "/home/user/.local/share/Steam/steamapps/compatdata/489830/pfx", ModifiedAt: fixedTime.Add(-24 * time.Hour)},
				},
				Note:       "app 489830 has a compatdata prefix in 2 Steam libraries; using the most recently used one, in /mnt/games/SteamLibrary (last used 2026-08-27T12:00:00Z) - set prefix: to choose another",
				User:       "steamuser",
				UserOrigin: core.PrefixUserProton,
				UserPath:   "/mnt/games/SteamLibrary/steamapps/compatdata/489830/pfx/drive_c/users/steamuser",
				Resolved:   true,
			},
		},
		{
			// #616: one ordering constraint, as a plugin-order cycle names
			// its edges.
			"plugin_order_edge",
			core.PluginOrderEdge{From: "Base.esm", To: "Patch.esp", Reason: core.PluginEdgeMaster},
		},
		{
			// #616: the plugin-order cycle refusal (its Details() is the
			// cycle, under the same key).
			"plugin_order_cycle_error",
			core.PluginOrderCycleError{Edges: []core.PluginOrderEdge{
				{From: "B.esp", To: "A.esp", Reason: core.PluginEdgeMaster},
				{From: "A.esp", To: "B.esp", Reason: core.PluginEdgeAfter},
			}},
		},
		{
			// #616: one plugin-list finding - an active plugin whose master
			// is not installed.
			"plugin_finding",
			core.PluginFinding{
				Code: core.PluginFindingMissingMaster, Severity: core.PluginSeverityError, Plugin: "Patch.esp",
				Missing: []string{"Absent.esm"},
				Message: "Patch.esp needs the master(s) Absent.esm (not installed) - the game will not start with it active: install and activate them, or deactivate it",
			},
		},
		{
			// #616: a deploy's plugin-list outcome (DeployResult.Plugins,
			// PurgeResult.Plugins): written, with one external plugin kept
			// and one finding of each severity.
			"plugin_list_result",
			core.PluginListResult{
				Status:   core.PluginListWritten,
				ListFile: "/home/user/.steam/steam/steamapps/compatdata/489830/pfx/drive_c/users/steamuser/AppData/Local/Skyrim Special Edition/Plugins.txt",
				Plugins:  12, Active: 11, External: 1,
				Findings: []core.PluginFinding{
					{Code: core.PluginFindingOverLimit, Severity: core.PluginSeverityError, Class: "full", Count: 256, Limit: 254,
						Message: "256 full plugins are active, but the game loads at most 254 - deactivate 2 of them"},
					{Code: core.PluginFindingUnencodable, Severity: core.PluginSeverityWarning, Plugin: "日本.esp",
						Message: "\"日本.esp\" cannot be written to Plugins.txt (its name has a character with no Windows-1252 spelling, or a control character), so it is left out - rename the plugin"},
				},
			},
		},
		{
			// #616: a plugin list the sync could not write - the prefix is
			// unresolved, so the mods are deployed and the list is not.
			"plugin_list_result_skipped",
			core.PluginListResult{
				Status: core.PluginListSkipped,
				Findings: []core.PluginFinding{{Code: core.FindingPrefixUnresolved, Severity: core.PluginSeverityWarning,
					Message: "the game's Plugins.txt was not written, because lmm cannot find the game's Wine prefix: no Steam compatdata prefix for app 489830 in any Steam library: run the game once through Steam (with Proton), or set prefix: (`lmm game edit skyrim-se --prefix <dir>`)"}},
			},
		},
		{
			// #617: one plugin of the effective order - a patch a rule holds
			// after another plugin, with a master that is not active.
			"plugin_order_entry",
			goldenPluginOrderEntry,
		},
		{
			// #617: `lmm plugins list`'s document - the game's own master, an
			// external plugin, lmm's plugins, an undeployed order entry, the
			// rules and a finding.
			"plugin_order_report",
			goldenPluginOrderReport,
		},
		{
			// #617: one plugin edit - a move.
			"plugin_edit",
			core.PluginEdit{Op: core.PluginOpMove, Plugin: "Patch.esp", After: "SkyUI_SE.esp"},
		},
		{
			// #617: a rule edit, as `lmm plugins rules add` sends it.
			"plugin_edit_rule",
			core.PluginEdit{Op: core.PluginOpRuleAdd, Rule: domain.PluginRule{Name: "Patch.esp", Group: "Late Loaders", After: []string{"SkyUI_SE.esp"}}},
		},
		{
			// #617: `lmm plugins ... --dry-run`'s document.
			"plugin_edit_plan",
			core.PluginEditPlan{
				GameID: "skyrim-se", Profile: "default", Active: true,
				Edit:    core.PluginEdit{Op: core.PluginOpDisable, Plugins: []string{"Optional.esp"}},
				Changes: []string{"Optional.esp: disabled"},
				Notes:   []string{"Patch.esp is already enabled"},
				Order:   &goldenPluginOrderReport,
			},
		},
		{
			// #617: what an applied plugin edit did, the list written.
			"plugin_edit_result",
			core.PluginEditResult{
				GameID: "skyrim-se", Profile: "default", Changed: true,
				Changes: []string{"Patch.esp: moved after SkyUI_SE.esp"},
				Notes:   []string{"Later.esp is not deployed: the rule applies once it is"},
				List: &core.PluginListResult{Status: core.PluginListWritten,
					ListFile: "/pfx/drive_c/users/steamuser/AppData/Local/Skyrim Special Edition/Plugins.txt", Plugins: 3, Active: 2, External: 1},
				Order: &goldenPluginOrderReport,
			},
		},
		{
			// #617: `lmm plugins rules list`'s document.
			"plugin_rules_report",
			core.PluginRulesReport{GameID: "skyrim-se", Profile: "default", Rules: goldenPluginRules},
		},
		{
			// #620: one file load-order finding - a name the list cannot hold.
			"load_order_finding",
			goldenLoadOrderFinding,
		},
		{
			// #620: a deploy's file load-order outcome (DeployResult.LoadOrders,
			// PurgeResult.LoadOrders): written, one external archive kept.
			"file_load_order_result",
			goldenLoadOrderResult,
		},
		{
			// #620: one file of a load order, deployed by lmm and placed by
			// the profile's order.
			"file_load_order_entry",
			goldenLoadOrderReport.Files[0],
		},
		{
			// #620: one file load order of a profile - lmm's archives, an
			// external one, an undeployed entry and an unlisted file.
			"file_load_order_report",
			goldenLoadOrderReport,
		},
		{
			// #620: `lmm load-order list --json`'s document.
			"file_load_orders_report",
			core.FileLoadOrdersReport{GameID: "cyberpunk2077", Profile: "default", Orders: []core.FileLoadOrderReport{goldenLoadOrderReport}},
		},
		{
			// #646: Baldur's Gate 3's .pak order - a list that enables: the
			// game's own entry and a user's mod external, lmm's paks by name.
			"file_load_order_report_modsettings",
			core.FileLoadOrderReport{
				GameID: "bg3", Profile: "default", ID: "baldursgate3", Label: "Paks", Enables: true, Active: true, Recorded: true,
				ListFile: "/pfx/drive_c/users/steamuser/AppData/Local/Larian Studios/Baldur's Gate 3/PlayerProfiles/Public/modsettings.lsx",
				Files: []core.FileLoadOrderEntry{
					{Position: 1, Name: "GustavX", Placement: core.LoadOrderPlacedExternal},
					{Position: 2, Name: "ImprovedUI.pak", Managed: true, SourceID: "nexusmods", ModID: "366", ModName: "ImpUI", Placement: core.LoadOrderPlacedOrder},
					{Position: 3, Name: "A user's mod", Placement: core.LoadOrderPlacedExternal},
					{Position: 4, Name: "Camera.pak", Managed: true, SourceID: "nexusmods", ModID: "945", ModName: "Native Camera Tweaks", Placement: core.LoadOrderPlacedDefault},
				},
				NotDeployed: []string{"Gone.pak"},
				Findings: []core.LoadOrderFinding{{Code: core.LoadOrderFindingPakUnreadable, Severity: core.PluginSeverityWarning, File: "Zstd.pak",
					Message: "Zstd.pak is not listed in modsettings.lsx, so the game will not load it: lmm could not read the module it declares (its meta.lsx is zstd-compressed, which lmm does not read) - reinstall the mod, or enable it with BG3 Mod Manager"}},
			},
		},
		{
			// #646: a deploy that could not enable the paks: the game has not
			// written its mod list yet.
			"file_load_order_result_list_missing",
			core.FileLoadOrderResult{ID: "baldursgate3", Status: core.PluginListSkipped,
				ListFile: "/pfx/drive_c/users/steamuser/AppData/Local/Larian Studios/Baldur's Gate 3/PlayerProfiles/Public/modsettings.lsx",
				Findings: []core.LoadOrderFinding{{Code: core.LoadOrderFindingListMissing, Severity: core.PluginSeverityWarning, File: "modsettings.lsx",
					Message: "modsettings.lsx is not there yet (/pfx/.../modsettings.lsx), so the paks lmm deploys are not enabled: run the game once so it writes its mod list, then `lmm deploy` (or `lmm verify --fix`) lists them"}}},
		},
		{
			// #620: one load-order edit - a move.
			"file_load_order_edit",
			core.FileLoadOrderEdit{ID: "cyberpunk2077-archive", Op: core.LoadOrderOpMove, File: "b.archive", Before: "a.archive"},
		},
		{
			// #620: `lmm load-order move ... --dry-run`'s document.
			"file_load_order_edit_plan",
			core.FileLoadOrderEditPlan{
				GameID: "cyberpunk2077", Profile: "default", Active: true,
				Edit:    core.FileLoadOrderEdit{ID: "cyberpunk2077-archive", Op: core.LoadOrderOpMove, File: "b.archive", Before: "a.archive"},
				Changes: []string{"move b.archive before a.archive"},
				Order:   &goldenLoadOrderReport,
			},
		},
		{
			// #620: what an applied load-order edit did, the list written.
			"file_load_order_edit_result",
			core.FileLoadOrderEditResult{
				GameID: "cyberpunk2077", Profile: "default", Changed: true,
				Changes: []string{"move b.archive before a.archive"},
				List:    &goldenLoadOrderResult,
				Order:   &goldenLoadOrderReport,
			},
		},
		{
			// #620: a collection import's file load order (CollectionImport.
			// LoadOrders), its files tied to the collection's mods where the
			// source says so.
			"collection_load_order_summary",
			core.CollectionLoadOrderSummary{ID: "cyberpunk2077-archive", Label: "Archives", Managed: true, FirstWins: true,
				Files: []core.CollectionLoadOrderFile{{Name: "! fixes.archive", Mod: "Story Quest Fixes"}, {Name: "basegame_x.archive"}}},
		},
		{
			// #646: a collection's Baldur's Gate 3 pak order, which lmm lists
			// in the game's mod list (enables).
			"collection_load_order_summary_paks",
			core.CollectionLoadOrderSummary{ID: "baldursgate3", Label: "Paks", Managed: true, Enables: true,
				Files: []core.CollectionLoadOrderFile{{Name: "ImpUI.pak", Mod: "ImpUI"}, {Name: "Override.pak"}}},
		},
		{
			// #620: one file of a collection's load order.
			"collection_load_order_file",
			core.CollectionLoadOrderFile{Name: "! fixes.archive", Mod: "Story Quest Fixes"},
		},
		{
			// #620: what a conversion did with a recipe's load order
			// (ConvertedCollection.LoadOrders).
			"converted_load_order",
			core.ConvertedLoadOrder{ID: "cyberpunk2077-archive", Files: 275, Matched: 181},
		},
		{
			// #605: one library's compatdata prefix, as prefix_status's
			// candidates list each.
			"prefix_candidate",
			core.PrefixCandidate{Library: "/mnt/games/SteamLibrary", Path: "/mnt/games/SteamLibrary/steamapps/compatdata/489830/pfx", ModifiedAt: fixedTime},
		},
		{
			// #605: a game whose adapter needs its prefix, and lmm cannot
			// find one - the prefix_unresolved finding, never an error.
			"prefix_status_unresolved",
			core.PrefixStatus{
				SteamAppID: "489830",
				Problem:    "no Steam compatdata prefix for app 489830 in any Steam library: run the game once through Steam (with Proton), or set prefix: (`lmm game edit skyrim-se --prefix <dir>`)",
				Needed:     true,
				Finding:    core.FindingPrefixUnresolved,
			},
		},
		{
			// #359 unit 3: the loader report `lmm game show` prints and the
			// web game page renders. It carries the declared AND the detected
			// answer, so a disagreement is visible on the wire rather than
			// resolved away.
			"loader_status",
			core.LoaderStatus{
				GameID: "valheim",
				Declared: &domain.GameLoader{
					Kind: domain.LoaderKindBepInEx, Version: "5.4.23.5",
					Bootstrap: domain.LoaderBootstrapProton,
				},
				DetectedRuntime: domain.LoaderRuntimeMono, DetectedBootstrap: domain.LoaderBootstrapProton,
				EffectiveRuntime: domain.LoaderRuntimeMono, EffectiveBootstrap: domain.LoaderBootstrapProton,
				LaunchOption: core.BepInExLaunchOptionProton,
				Installed:    true,
				LoadedAt:     "2026-08-27T12:00:00Z",
			},
		},
		{
			// #697: the same report for a game that loads mods through
			// UE4SS. lmm finds it on disk; a game cannot declare it.
			"loader_status_ue4ss",
			core.LoaderStatus{
				GameID:            "surroundead",
				DetectedBootstrap: domain.LoaderBootstrapProton, EffectiveBootstrap: domain.LoaderBootstrapProton,
				DetectedLoader: core.LoaderUE4SS,
				LaunchOption:   core.UE4SSLaunchOption,
			},
		},
		{
			// #529: the folder chooser's listing - one symlinked folder, one
			// hidden, one unreadable - and the Nearest fallback's Requested.
			"directory_listing",
			core.DirectoryListing{
				Path: "/home/me/Games", Parent: "/home/me", Requested: "/home/me/Games/Valheim",
				Entries: []core.DirectoryEntry{
					{Name: ".cache", Path: "/home/me/Games/.cache", Hidden: true, Readable: true},
					{Name: "locked", Path: "/home/me/Games/locked"},
					{Name: "steam", Path: "/home/me/Games/steam", Readable: true, Symlink: true},
				},
			},
		},
		{
			// #529: one folder in a listing.
			"directory_entry",
			core.DirectoryEntry{Name: "steam", Path: "/home/me/Games/steam", Hidden: false, Readable: true, Symlink: true},
		},
		{
			// #529: the chooser's refusal as the envelope's details.
			"directory_list_error",
			core.DirectoryListError{Path: "/home/me/gone", Reason: core.DirectoryNotFound},
		},
		{
			// #529: a listing with nothing in it says [] and has no parent
			// at the root.
			"directory_listing_empty",
			core.DirectoryListing{Path: "/", Entries: []core.DirectoryEntry{}},
		},
		{
			// #359: the loader declaration as a frontend sends it - four
			// unparsed strings, so a rejection can name the wire field.
			"loader_spec",
			core.LoaderSpec{Kind: "bepinex", Version: "5.4.23.5", Runtime: "mono", Bootstrap: "proton"},
		},
		{
			// #359's plan-time precondition. The setup steps are DATA on the
			// wire, which is what lets the web UI render the same sentences
			// the terminal prints instead of carrying its own copy - so the
			// golden records what newLoaderRequirement actually produces for
			// an archive-shape claim (no version: a shape cannot know one),
			// not a hand-built stand-in of the same shape (review F12).
			// TestPlanImportArchive_BepInEx_RefusesAGameWithNoLoader pins
			// that the import flow builds exactly this.
			"loader_required_error",
			core.NewLoaderRequirementForTest(
				&domain.Game{ID: "lethal-company"}, "Skinwalkers",
				domain.LoaderKindBepInEx, "", "game-root-relative"),
		},
		{
			// #697: the refusal for a game that runs on UE4SS. "game_loader"
			// is the additive key, and there are no steps to take.
			"loader_required_error_ue4ss",
			&core.LoaderRequiredError{
				GameID: "surroundead", Kind: domain.LoaderKindBepInEx, ModName: "Skinwalkers",
				Layout: "game-root-relative", GameLoader: core.LoaderUE4SS, Setup: []string{},
			},
		},
		{
			// #409: the same refusal, reported by the SOURCE instead of
			// inferred from an archive. Two members differ and both are
			// additive - "version", which an archive's shape can never
			// know, and a "layout" that quotes the dependency STRING rather
			// than a directory layout - so this golden exists to prove the
			// shape is one shape and the sentences are one set of
			// sentences.
			"loader_required_error_from_source",
			core.NewLoaderRequirementForTest(
				&domain.Game{ID: "lethal-company"}, "Skinwalkers",
				domain.LoaderKindBepInEx, "5.4.2100",
				"the package depends on BepInEx-BepInExPack-5.4.2100"),
		},
		{
			// #602: two mods' loader refusals collected into one, as an
			// install-shaped Apply's decide step builds it. "mods" is the
			// additive key; mod_name reads them as one phrase.
			"loader_required_error_merged",
			core.MergeLoaderRequirementsForTest(
				core.NewLoaderRequirementForTest(&domain.Game{ID: "lethal-company"}, "Skinwalkers",
					domain.LoaderKindBepInEx, "", "game-root-relative"),
				core.NewLoaderRequirementForTest(&domain.Game{ID: "lethal-company"}, "MoreCompany",
					domain.LoaderKindBepInEx, "", "game-root-relative")),
		},
		{
			// #602: an import refused before anything was written. The same
			// document an incomplete import carries, with the additive
			// "refused" and "loader_required" keys and every item's
			// "refusal" code - the refused mod's, and the held-back one's.
			"profile_import_result_refused",
			core.ProfileImportResult{
				ProfileName: "modded", Failed: 2,
				Failures: []core.ItemFailure{
					{SourceID: "thunderstore", ModID: "MoreCompany", Name: "MoreCompany",
						Reason: "held back: another mod refused, so nothing was written", Refusal: core.RefusalHeldBack},
					{SourceID: "thunderstore", ModID: "Skinwalkers", Name: "Skinwalkers",
						Reason: "download failed: Skinwalkers needs the BepInEx mod loader", Refusal: core.RefusalLoaderRequired},
				},
				Refused: true,
				LoaderRequired: core.NewLoaderRequirementForTest(&domain.Game{ID: "lethal-company"}, "Skinwalkers",
					domain.LoaderKindBepInEx, "", "game-root-relative"),
			},
		},
		{
			// #602: the install batch's refused document - still an
			// InstallResult (exit 0), every mod in Failed and Skipped with
			// its refusal code.
			"install_result_refused",
			core.InstallResult{
				Installed: nil,
				Skipped: []core.InstalledRef{
					{SourceID: "thunderstore", ModID: "MoreCompany", Name: "MoreCompany", Version: "1.0.0",
						Reason: "held back: another mod refused, so nothing was written", Refusal: core.RefusalHeldBack},
					{SourceID: "thunderstore", ModID: "Skinwalkers", Name: "Skinwalkers", Version: "5.0.0",
						Reason: "download failed: Skinwalkers needs the BepInEx mod loader", Refusal: core.RefusalLoaderRequired},
				},
				Failed: []core.InstalledRef{
					{SourceID: "thunderstore", ModID: "MoreCompany", Name: "MoreCompany", Version: "1.0.0",
						Reason: "held back: another mod refused, so nothing was written", Refusal: core.RefusalHeldBack},
					{SourceID: "thunderstore", ModID: "Skinwalkers", Name: "Skinwalkers", Version: "5.0.0",
						Reason: "download failed: Skinwalkers needs the BepInEx mod loader", Refusal: core.RefusalLoaderRequired},
				},
				Refused: true,
				LoaderRequired: core.NewLoaderRequirementForTest(&domain.Game{ID: "lethal-company"}, "Skinwalkers",
					domain.LoaderKindBepInEx, "", "game-root-relative"),
			},
		},
		{
			// `lmm version --json` and GET /api/v1/updates/lmm (#568): a
			// cached failure beside what the last success learned, so
			// every field is on the wire at once.
			"release_status",
			core.ReleaseStatus{
				Current:         "2.0.1",
				Latest:          "2.1.0",
				UpdateAvailable: true,
				ReleaseURL:      "https://github.com/DonovanMods/linux-mod-manager/releases/tag/v2.1.0",
				CheckedAt:       time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC),
				CheckError:      "GitHub answered 403 Forbidden",
				CheckEnabled:    true,
				Dev:             true,
				Install: core.InstallMethod{
					Method:         core.InstallPackage,
					Manager:        "dpkg",
					Package:        "lmm",
					UpgradeCommand: "sudo apt install --only-upgrade lmm",
				},
				Installed: "2.1.0",
				AutoUpdate: &core.AutoUpdateStatus{
					Enabled: true,
					Reason:  "lmm was installed by the lmm package (dpkg), so your package manager updates it, never lmm itself: sudo apt install --only-upgrade lmm",
				},
			},
		},
		{
			// GET /api/v1/updates/lmm's auto_update (#586), with an update
			// made and a later one that failed, so every field is on the
			// wire.
			"auto_update_status",
			core.AutoUpdateStatus{
				Enabled:    true,
				Applicable: true,
				Last:       &core.AutoUpdateRecord{From: "2.2.0", To: "2.3.0", At: time.Date(2026, 10, 30, 3, 0, 0, 0, time.UTC), First: true},
				Failure:    &core.AutoUpdateFailure{Version: "2.4.0", At: time.Date(2026, 11, 2, 3, 0, 0, 0, time.UTC), Error: "lmm 2.4.0 has no signature (checksums.txt.sig), so it cannot be verified; nothing was installed", RetryAt: time.Date(2026, 11, 3, 3, 0, 0, 0, time.UTC)},
			},
		},
		{
			"auto_update_record",
			core.AutoUpdateRecord{From: "2.3.0", To: "2.4.0", At: time.Date(2026, 11, 3, 3, 0, 0, 0, time.UTC)},
		},
		{
			"auto_update_failure",
			// A release check that failed: no version, an hour's back-off.
			core.AutoUpdateFailure{At: time.Date(2026, 11, 2, 3, 0, 0, 0, time.UTC), Error: "GitHub answered 503 Service Unavailable", RetryAt: time.Date(2026, 11, 2, 4, 0, 0, 0, time.UTC)},
		},
		{
			// A never-checked, self-managed binary: the omitted fields.
			"release_status_unchecked",
			core.ReleaseStatus{
				Current: "2.0.1",
				Install: core.InstallMethod{Method: core.InstallSelfManaged},
			},
		},
		{
			// `lmm self-update --check --json` (#569): an update to install.
			"self_update_plan",
			core.SelfUpdatePlan{
				Current:    "2.1.0",
				Latest:     "2.2.0",
				Executable: "/home/u/.local/bin/lmm",
				Asset:      "lmm_2.2.0_linux_amd64.tar.gz",
				ReleaseURL: "https://github.com/DonovanMods/linux-mod-manager/releases/tag/v2.2.0",
			},
		},
		{
			// Already up to date: the omitted fields.
			"self_update_plan_up_to_date",
			core.SelfUpdatePlan{Current: "2.2.0", Latest: "2.2.0", UpToDate: true, Executable: "/home/u/.local/bin/lmm"},
		},
		{
			// `lmm self-update --yes --json`: installed, with the service
			// restart that failed after it, so every field is on the wire.
			"self_update_result",
			core.SelfUpdateResult{
				Updated:           true,
				Previous:          "2.1.0",
				Version:           "2.2.0",
				Executable:        "/home/u/.local/bin/lmm",
				ServeRestartError: "systemctl --user try-restart lmm-serve.service: exit status 1",
			},
		},
		{
			"install_method",
			core.InstallMethod{
				Method:         core.InstallPackage,
				Manager:        "pacman",
				Package:        "lmm",
				UpgradeCommand: "sudo pacman -Syu",
			},
		},
	}

	seen := make(map[string]bool, len(tests))
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Falsef(t, seen[tt.name], "duplicate golden name %q", tt.name)
			seen[tt.name] = true

			b, err := json.Marshal(tt.value, json.Deterministic(true), jsontext.WithIndent("  "))
			require.NoError(t, err)

			path := filepath.Join("testdata", "json", tt.name+".golden")
			if *updateJSONGoldens {
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
				require.NoError(t, os.WriteFile(path, append(b, '\n'), 0o644))
				return
			}

			want, err := os.ReadFile(path)
			require.NoError(t, err, "golden %s missing - record it with -update-json-goldens BEFORE relying on this test", path)
			require.Equal(t, string(want), string(b)+"\n", "%s JSON shape drifted from the recorded golden", tt.name)
		})
	}
}

// collectionImportFixture is one version-1 collection import plan's
// collection half (#621), shared by the goldens that carry it.
func collectionImportFixture() *core.CollectionImport {
	return &core.CollectionImport{
		FormatVersion: 1, Container: true, Input: core.CollectionFromFile,
		ID: "2f8c7a3e-0000-4000-8000-000000000001", Version: 3,
		Name: "Welcome to Night City", ProfileName: "coop",
		Author: "curator", Description: "A curated list.", InstallInstructions: "Run the game once first.",
		Origin:    &domain.CollectionOrigin{SourceID: "nexusmods", Slug: "iszwwe", Revision: 484, Author: "curator"},
		Game:      domain.CollectionGame{Name: "Cyberpunk 2077", SteamAppID: "1091500", Sources: map[string]string{"nexusmods": "cyberpunk2077"}},
		GameID:    "cyber",
		MatchedBy: "steam_app_id",
		Requires:  []string{"external"},
		Items: []core.CollectionImportItem{
			{SourceID: "nexusmods", ModID: "1", Name: "Much Better Ammo", Version: "1.8.0"},
		},
		External:        []domain.CollectionExternalItem{{Name: "CET", URL: "https://example.invalid/cet", Instructions: "Install by hand."}},
		Hooks:           []core.ImportHook{{Hook: "install.after_all", Command: "/home/author/bin/after.sh"}},
		HooksImportable: true,
		Overrides:       []string{"engine/config/user.ini"},
		Warnings:        []string{"the container's signature (collection.yaml.sig) was not checked: this version of lmm does not verify collection signatures"},
	}
}

// convertedCollectionFixture is a converted NexusMods collection (#607) as
// its import plan carries it.
func convertedCollectionFixture() *core.ConvertedCollection {
	return &core.ConvertedCollection{
		SourceID: "nexusmods", Slug: "xk05aw", Revision: 325, Name: "Essential Mods",
		URL: "https://www.nexusmods.com/games/skyrimspecialedition/collections/xk05aw", Author: "curator",
		Items: []core.ConvertedCollectionItem{
			{ID: "30379:400000", Name: "SKSE64", Version: "2.2.6", ModID: "30379", FileID: "400000",
				URL:   "https://www.nexusmods.com/skyrimspecialedition/mods/30379?tab=files&file_id=400000",
				State: core.CollectionItemManualDownload, UpdatePolicy: "exact", ModType: "dinput"},
			{ID: "3863:1", Name: "SkyUI", Version: "5.2", ModID: "3863", FileID: "1",
				State: core.CollectionItemManualDownload, Optional: true, UpdatePolicy: "exact", Installer: true},
			{ID: "item:2", Name: "ENB Series", URL: "https://enbdev.example", State: core.CollectionItemExternal},
		},
		Counts:      map[core.CollectionItemState]int{core.CollectionItemManualDownload: 2, core.CollectionItemExternal: 1},
		Features:    []string{"external", "fomod", "list", "mod_type:dinput", "optional", "plugin_order"},
		Unsupported: []core.UnsupportedCollectionFeature{{Feature: "plugin_order"}},
		Tools:       []core.CollectionTool{{Name: "SSEEdit", Exe: `Data\SSEEdit 4.1.5f\SSEEdit.exe`}},
		Notes: []string{
			"The collection lists 1 tool shortcut(s) (SSEEdit); lmm neither creates nor runs a collection's tools.",
		},
		Optional: []string{"3863:1"}, AccountTier: "free", ManualDownload: true,
	}
}

// goldenPluginRules is a profile's plugin rules, as the #617 goldens
// carry them: a group, and a plugin placed in it after another.
var goldenPluginRules = domain.PluginRules{
	Groups:  []domain.PluginGroup{{Name: "Late Loaders", After: []string{"default"}}},
	Plugins: []domain.PluginRule{{Name: "Patch.esp", Group: "Late Loaders", After: []string{"SkyUI_SE.esp"}}},
}

// goldenPluginOrderEntry is the #617 goldens' rule-placed plugin.
var goldenPluginOrderEntry = core.PluginOrderEntry{
	Position: 4, Name: "Patch.esp", Active: true,
	Masters: []string{"Skyrim.esm", "Absent.esm"}, MissingMasters: []string{"Absent.esm"},
	Managed: true, SourceID: "nexusmods", ModID: "1234", ModName: "Sample Patch",
	Placement:   core.PluginPlacementRule,
	Constraints: []core.PluginOrderEdge{{From: "SkyUI_SE.esp", To: "Patch.esp", Reason: core.PluginEdgeAfter}},
}

// goldenPluginOrderReport is `lmm plugins list`'s document for the #617
// goldens.
var goldenPluginOrderReport = core.PluginOrderReport{
	GameID: "skyrim-se", Profile: "default", Active: true, Sorted: true,
	ListFile: "/pfx/drive_c/users/steamuser/AppData/Local/Skyrim Special Edition/Plugins.txt",
	Plugins: []core.PluginOrderEntry{
		{Position: 1, Name: "Skyrim.esm", Active: true, Master: true, Placement: core.PluginPlacementImplicit},
		{Position: 2, Name: "ccQDRSSE001-SurvivalMode.esl", Active: true, Master: true, Light: true, Placement: core.PluginPlacementExternal},
		{Position: 3, Name: "SkyUI_SE.esp", Active: true, Managed: true, SourceID: "nexusmods", ModID: "12604", ModName: "SkyUI", Placement: core.PluginPlacementOrder},
		goldenPluginOrderEntry,
		{Position: 5, Name: "Optional.esp", Managed: true, SourceID: "nexusmods", ModID: "99", ModName: "Optional", Placement: core.PluginPlacementNew},
	},
	NotDeployed: []domain.PluginEntry{{Name: "Removed.esp", Enabled: false}},
	Rules:       goldenPluginRules,
	Findings: []core.PluginFinding{{Code: core.PluginFindingMissingMaster, Severity: core.PluginSeverityError, Plugin: "Patch.esp",
		Missing: []string{"Absent.esm"},
		Message: "Patch.esp needs the master(s) Absent.esm (not installed) - the game will not start with it active: install and activate them, or deactivate it"}},
}

// #620's load-order golden values.
var (
	goldenLoadOrderFinding = core.LoadOrderFinding{
		Code: core.LoadOrderFindingUnencodable, Severity: core.PluginSeverityWarning, File: "bad\x01.archive",
		Message: "\"bad\\x01.archive\" cannot be written to modlist.txt (its name has a control character), so it is left out and loads after the listed files - rename it",
	}
	goldenLoadOrderResult = core.FileLoadOrderResult{
		ID: "cyberpunk2077-archive", Status: core.PluginListWritten,
		ListFile: "/games/cyberpunk2077/archive/pc/mod/modlist.txt", Files: 3, External: 1,
		Findings: []core.LoadOrderFinding{goldenLoadOrderFinding},
	}
	goldenLoadOrderReport = core.FileLoadOrderReport{
		GameID: "cyberpunk2077", Profile: "default", ID: "cyberpunk2077-archive", Label: "Archives",
		ListFile: "/games/cyberpunk2077/archive/pc/mod/modlist.txt", FirstWins: true, Active: true, Recorded: true,
		Files: []core.FileLoadOrderEntry{
			{Position: 1, Name: "b.archive", Managed: true, SourceID: "nexusmods", ModID: "29152", ModName: "Story Quest Fixes", Placement: core.LoadOrderPlacedOrder},
			{Position: 2, Name: "mine.archive", Placement: core.LoadOrderPlacedExternal},
			{Position: 3, Name: "a.archive", Managed: true, SourceID: "nexusmods", ModID: "33808", ModName: "Shadows Fix", Placement: core.LoadOrderPlacedDefault},
		},
		NotDeployed: []string{"gone.archive"},
		Findings:    []core.LoadOrderFinding{goldenLoadOrderFinding},
	}
)

// sampleHandOffs is the #638 goldens' hand-offs: a mod_path file and a
// game-root one, from one removed mod to two heirs.
func sampleHandOffs() []core.HandOff {
	from := core.HandOffMod{SourceID: "nexusmods", ModID: "42", Name: "Sample Mod"}
	return []core.HandOff{
		{Path: "Data/shared.esp", From: from, To: core.HandOffMod{SourceID: "nexusmods", ModID: "7", Name: "Realistic Needs"}},
		{Path: "d3d11.dll", Root: domain.RootInstallPath, From: from, To: core.HandOffMod{SourceID: "local", ModID: "reshade", Name: "ReShade"}},
	}
}

// sampleHeals is one #662 heal, for the plan goldens.
func sampleHeals() []core.StoredFilesHeal {
	return []core.StoredFilesHeal{{SourceID: "nexusmods", ModID: "42", Name: "Some Mod", Version: "2.0", Dropped: []core.MixedVersion{
		{Version: "1.0", Files: []core.MixedVersionFile{{ID: "11", FileName: "main-1.0.zip"}}},
	}, Kept: []core.MixedVersion{
		{Version: "0.9", Files: []core.MixedVersionFile{{ID: "31", FileName: "textures-0.9.zip"}}},
	}}}
}

// sampleCuratorMixed is one #662 collection note, for the plan goldens.
func sampleCuratorMixed() []core.CuratorMixedFiles {
	return []core.CuratorMixedFiles{{SourceID: "nexusmods", ModID: "77", Name: "Curated Mod", Versions: []core.MixedVersion{
		{Version: "1.0", Files: []core.MixedVersionFile{{ID: "71", FileName: "curated-1.0.zip"}}},
		{Version: "1.1", Files: []core.MixedVersionFile{{ID: "72", FileName: "curated-1.1.zip"}}},
	}}}
}

// goldenCachePruneEntry is the cache prune goldens' plain entry (#678).
var goldenCachePruneEntry = core.CachePruneEntry{
	GameID: "skyrim-se", SourceID: "nexusmods", ModID: "12345", ModName: "SkyUI",
	Version: "5.1", Bytes: 2048,
}

// goldenCachePruneVariant is a variant entry: a FOMOD install's tree.
var goldenCachePruneVariant = core.CachePruneEntry{
	GameID: "skyrim-se", SourceID: "nexusmods", ModID: "12345", ModName: "SkyUI",
	Version: "5.0", Variant: "abcdef123456", Bytes: 1024,
}

// goldenCacheGameStatus is one game's cache, shared with another game.
var goldenCacheGameStatus = core.CacheGameStatus{
	GameID: "skyrim-se", GameName: "Skyrim Special Edition", Path: "/home/user/.local/share/lmm/cache/skyrim-se",
	SharedWith: []string{"skyrim-vr"}, Bytes: 1073741824, Mods: 12, Versions: 30,
	ReclaimableBytes: 536870912, ReclaimableVersions: 4,
	Uninstalled: []core.CacheUninstalledMod{goldenCacheUninstalled}, UninstalledBytes: 4096,
}

// goldenCacheUninstalled is a mod nothing references (#678 review S5).
var goldenCacheUninstalled = core.CacheUninstalledMod{
	GameID: "skyrim-se", SourceID: "nexusmods", ModID: "999", Versions: 2, Bytes: 4096,
}

// goldenUnknownGameMod is the owner's stray row (#687).
var goldenUnknownGameMod = core.UnknownGameMod{
	SourceID: "curseforge", ModID: "26886", Name: "TradeSkillMaster", Profile: "EllesmereUI+", Version: "2.14.3",
}

// goldenUnknownGame is a removable unknown game (#687), holding another
// program's files (#688).
var goldenUnknownGame = core.UnknownGame{
	GameID: "1", Mods: []core.UnknownGameMod{goldenUnknownGameMod}, DeployRecords: 3, HeldRecords: 756, Removable: true,
}

// goldenUnknownGameKept is one a prune keeps, with the reason (#687).
var goldenUnknownGameKept = core.UnknownGame{
	GameID: "old-game", Mods: []core.UnknownGameMod{{SourceID: "nexusmods", ModID: "12", Profile: "default"}},
	DeployRecords: 1, KeptReason: "1 file lmm deployed is still in /games/old/Data (a.esp), and no game in games.yaml records it: add the game back to games.yaml and run `lmm purge`, or delete that file, then prune again",
}

// goldenLeftovers are two attributed leftovers: one by the baseline, one by
// an adapter's convention (#689).
func goldenLeftovers() []core.Leftover {
	return []core.Leftover{
		{Path: "SKSE/Plugins/SkyUI.ini", Size: 120, Reason: core.LeftoverByAdapter("bethesda"), Rule: "script-extender-plugin"},
		{Path: "SkyUI/cache/state.bin", Size: 4096, Reason: core.LeftoverByBaseline},
	}
}

// goldenSetAsideFiles are goldenLeftovers set aside.
func goldenSetAsideFiles() []core.SetAsideFile {
	return []core.SetAsideFile{
		{Path: "SKSE/Plugins/SkyUI.ini", Original: "/games/skyrim/Data/SKSE/Plugins/SkyUI.ini", Stored: "mod_path/SKSE/Plugins/SkyUI.ini",
			Size: 120, Reason: core.LeftoverByAdapter("bethesda"), Rule: "script-extender-plugin"},
		{Path: "SkyUI/cache/state.bin", Original: "/games/skyrim/Data/SkyUI/cache/state.bin", Stored: "mod_path/SkyUI/cache/state.bin",
			Size: 4096, Reason: core.LeftoverByBaseline},
	}
}

func goldenSetAsideManifest() core.SetAsideManifest {
	return core.SetAsideManifest{
		Format: 1, Purpose: core.SetAsidePurposeReset, GameID: "skyrim-se", Profile: "default",
		SourceID: "nexusmods", ModID: "3863", ModName: "SkyUI", ModVersion: "5.2", CreatedAt: fixedTime,
		Files: goldenSetAsideFiles(),
	}
}

func goldenSetAsideSummary() core.SetAsideSummary {
	return core.SetAsideSummary{
		Dir: "/home/user/.local/share/lmm/set-aside/skyrim-se/20260827T120000Z-nexusmods-3863", Files: goldenSetAsideFiles(),
		Restore: "lmm mod restore-set-aside 3863",
		Note:    "Set aside 2 files SkyUI made in /home/user/.local/share/lmm/set-aside/skyrim-se/20260827T120000Z-nexusmods-3863; `lmm mod restore-set-aside 3863` puts them back.",
	}
}
