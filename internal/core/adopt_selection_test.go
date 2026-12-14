package core_test

// #685: the adopt scan tracks every folder lmm deployed (not only the one
// named after the mod), a plan adopts exactly the entries it names, and an
// entry it names is always adopted or refused with its reason.

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newExtractAdoptService is newAdoptTestService with the game in extract
// mode, where the scan looks at folders - an AddOns folder's shape.
func newExtractAdoptService(t *testing.T) (*core.Service, *domain.Game) {
	t.Helper()
	svc, game := newAdoptTestService(t)
	game.DeployMode = domain.DeployExtract
	require.NoError(t, svc.SaveGame(context.Background(), game))
	return svc, game
}

// handPlaced drops a folder the user put there by hand.
func handPlaced(t *testing.T, game *domain.Game, names ...string) {
	t.Helper()
	for _, name := range names {
		dir := filepath.Join(game.ModPath, name)
		require.NoError(t, os.MkdirAll(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, name+".toc"), []byte("## Title: "+name), 0o644))
	}
}

// deployMultiFolderMod installs and deploys a mod shipping three top-level
// folders, only one of which carries the mod's name - EllesmereUI's shape.
func deployMultiFolderMod(t *testing.T, svc *core.Service, game *domain.Game) {
	t.Helper()
	ctx := context.Background()
	seedNamedInstalledMod(t, svc, game, "src", "1477613", "EllesmereUI", "10.0.7", true, map[string][]byte{
		"EllesmereUI/EllesmereUI.toc":         []byte("core"),
		"EllesmereUIBags/EllesmereUIBags.toc": []byte("bags"),
		"EllesmereUIChat/EllesmereUIChat.toc": []byte("chat"),
	})
	seedProfileWithMod(t, svc, game.ID, "default", "src", "1477613", "10.0.7")
	plan, err := svc.PlanDeploy(ctx, game, "default", core.DeployOptions{})
	require.NoError(t, err)
	_, err = svc.ApplyDeploy(ctx, game, plan, core.DeployOptions{}, nil)
	require.NoError(t, err)
	require.FileExists(t, filepath.Join(game.ModPath, "EllesmereUIBags", "EllesmereUIBags.toc"))
}

func fileNames(results []core.ScanResult) []string {
	var out []string
	for _, r := range results {
		out = append(out, r.FileName)
	}
	return out
}

func TestScanLocal_EveryFolderAModDeployedIsTracked(t *testing.T) {
	svc, game := newExtractAdoptService(t)
	deployMultiFolderMod(t, svc, game)
	handPlaced(t, game, "HandMod")

	scan, err := svc.ScanLocal(context.Background(), game, core.ScanOptions{ProfileName: "default"})
	require.NoError(t, err)
	assert.Equal(t, []string{"HandMod"}, fileNames(scan.Untracked), "lmm's own folders are never offered for adoption")
	assert.ElementsMatch(t, []string{"EllesmereUI", "EllesmereUIBags", "EllesmereUIChat"}, fileNames(scan.Tracked))
	for _, r := range scan.Tracked {
		assert.Equal(t, "EllesmereUI", r.TrackedBy, "%s names the mod it belongs to", r.FileName)
	}
}

func TestScanLocal_AFolderAnotherProfileDeployedIsTracked(t *testing.T) {
	svc, game := newExtractAdoptService(t)
	deployMultiFolderMod(t, svc, game)
	// A second profile, active now, that lists nothing: the files are
	// still the first profile's.
	pm := svc.NewProfileManager()
	_, err := pm.Create(context.Background(), game.ID, "other")
	require.NoError(t, err)

	scan, err := svc.ScanLocal(context.Background(), game, core.ScanOptions{ProfileName: "other"})
	require.NoError(t, err)
	assert.Empty(t, scan.Untracked, "a folder any profile of the game deployed is lmm's")
}

func TestScanLocal_AFolderWithALinkIntoTheCacheIsTracked(t *testing.T) {
	svc, game := newExtractAdoptService(t)
	ctx := context.Background()
	seedNamedInstalledMod(t, svc, game, "src", "334372", "Questie", "12.18.0", true, map[string][]byte{
		"QuestieTrace/LICENSE.md": []byte("license"),
	})
	// No deployed-file record: only the link says it is lmm's.
	target := filepath.Join(svc.GetGameCache(game).ModPath(cache.Key{GameID: game.ID, SourceID: "src", ModID: "334372", Version: "12.18.0"}), "QuestieTrace", "LICENSE.md")
	require.FileExists(t, target)
	require.NoError(t, os.MkdirAll(filepath.Join(game.ModPath, "QuestieTrace", "Libs"), 0o755))
	require.NoError(t, os.Symlink(target, filepath.Join(game.ModPath, "QuestieTrace", "Libs", "LICENSE.md")))

	scan, err := svc.ScanLocal(ctx, game, core.ScanOptions{ProfileName: "default"})
	require.NoError(t, err)
	assert.Empty(t, scan.Untracked)
	require.Len(t, scan.Tracked, 1)
	assert.Equal(t, "Questie", scan.Tracked[0].TrackedBy)
}

func TestScanLocal_AFolderAManagedModHoldsIsTracked(t *testing.T) {
	svc, game := newExtractAdoptService(t)
	ctx := context.Background()
	handPlaced(t, game, "AppAddon")
	plan, err := svc.PlanAdopt(ctx, game, "default", core.AdoptOptions{SkipMatch: true, ManagedElsewhere: []string{"AppAddon"}, ManagedBy: "App"})
	require.NoError(t, err)
	_, err = svc.ApplyAdopt(ctx, game, plan, nil)
	require.NoError(t, err)
	// Renamed in lmm, so its name no longer matches the folder: the held
	// file records still do.
	mods, err := svc.GetInstalledMods(ctx, game.ID, "default")
	require.NoError(t, err)
	require.Len(t, mods, 1)
	row := mods[0]
	row.Name = "The App's Addon"
	require.NoError(t, svc.SaveInstalledMod(ctx, &row))

	scan, err := svc.ScanLocal(ctx, game, core.ScanOptions{ProfileName: "default"})
	require.NoError(t, err)
	assert.Empty(t, scan.Untracked)
	require.Len(t, scan.Tracked, 1)
	assert.Equal(t, "The App's Addon", scan.Tracked[0].TrackedBy)
}

func TestPlanAdopt_OnlyAdoptsExactlyTheNamedEntries(t *testing.T) {
	svc, game := newExtractAdoptService(t)
	ctx := context.Background()
	handPlaced(t, game, "Alpha", "Beta", "Gamma")

	plan, err := svc.PlanAdopt(ctx, game, "default", core.AdoptOptions{SkipMatch: true, Only: []string{"Beta"}})
	require.NoError(t, err)
	require.Len(t, plan.Matches, 1)
	assert.Equal(t, "Beta", plan.Matches[0].Untracked.FileName)
	assert.Equal(t, []string{"Beta"}, fileNames(plan.Scan.Untracked))
	assert.Equal(t, []string{"Alpha", "Gamma"}, fileNames(plan.Unselected))

	result, err := svc.ApplyAdopt(ctx, game, plan, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, result.Adopted)
	mods, err := svc.GetInstalledMods(ctx, game.ID, "default")
	require.NoError(t, err)
	require.Len(t, mods, 1)
	assert.Equal(t, "Beta", mods[0].Name)
}

func TestPlanAdopt_EmptyOnlyAdoptsNothing(t *testing.T) {
	svc, game := newExtractAdoptService(t)
	handPlaced(t, game, "Alpha")

	plan, err := svc.PlanAdopt(context.Background(), game, "default", core.AdoptOptions{SkipMatch: true, Only: []string{}})
	require.NoError(t, err)
	assert.Empty(t, plan.Matches)
	assert.Equal(t, []string{"Alpha"}, fileNames(plan.Unselected))
}

// TestPlanAdopt_ManagedAloneAdoptsOnlyThatEntry is the owner's case (#685):
// TradeSkillMaster and TradeSkillMaster_AppHelper side by side, no rows,
// and TradeSkillMaster named as managed by the TSM app. Exactly that entry
// is adopted, as managed; its neighbour is left alone.
func TestPlanAdopt_ManagedAloneAdoptsOnlyThatEntry(t *testing.T) {
	svc, game := newExtractAdoptService(t)
	ctx := context.Background()
	src := newAdoptTestSource("curseforge")
	src.searchMods = []domain.Mod{{ID: "26886", SourceID: "curseforge", Name: "TradeSkillMaster", GameID: "g1", ManualOnly: true}}
	svc.RegisterSource(src)
	game.SourceIDs = map[string]string{"curseforge": "g1"}
	require.NoError(t, svc.SaveGame(ctx, game))
	handPlaced(t, game, "TradeSkillMaster", "TradeSkillMaster_AppHelper")

	plan, err := svc.PlanAdopt(ctx, game, "default", core.AdoptOptions{
		ManagedElsewhere: []string{"TradeSkillMaster"}, ManagedBy: "TSM app",
	})
	require.NoError(t, err)
	require.Len(t, plan.Matches, 1, "the plan lists exactly what will be adopted")
	assert.Equal(t, "TradeSkillMaster", plan.Matches[0].Untracked.FileName)
	assert.True(t, plan.Matches[0].ManagedElsewhere)
	assert.Equal(t, []string{"TradeSkillMaster_AppHelper"}, fileNames(plan.Unselected))

	result, err := svc.ApplyAdopt(ctx, game, plan, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, result.Adopted)
	mods, err := svc.GetInstalledMods(ctx, game.ID, "default")
	require.NoError(t, err)
	require.Len(t, mods, 1, "%+v", mods)
	assert.Equal(t, "26886", mods[0].ID)
	assert.True(t, mods[0].ManagedElsewhere)
	assert.Equal(t, "TSM app", mods[0].ManagedBy)
}

func TestPlanAdopt_NamingATrackedEntryIsRefusedWithItsOwner(t *testing.T) {
	svc, game := newExtractAdoptService(t)
	deployMultiFolderMod(t, svc, game)

	for _, opts := range []core.AdoptOptions{
		{SkipMatch: true, Only: []string{"EllesmereUIBags"}},
		{SkipMatch: true, ManagedElsewhere: []string{"EllesmereUIBags"}},
	} {
		_, err := svc.PlanAdopt(context.Background(), game, "default", opts)
		require.ErrorIs(t, err, core.ErrAdoptEntryTracked)
		assert.Contains(t, err.Error(), `"EllesmereUIBags" belongs to "EllesmereUI"`)
	}

	_, err := svc.PlanAdopt(context.Background(), game, "default", core.AdoptOptions{SkipMatch: true, Only: []string{"Nope"}})
	require.ErrorIs(t, err, core.ErrUnknownAdoptEntry)
}

// TestApplyAdopt_ANamedDuplicateIsReportedNotDropped pins that an entry the
// user named, which the adopt skips as a duplicate of an installed mod, is
// said to be skipped - in the plan and in the result - with its reason.
func TestApplyAdopt_ANamedDuplicateIsReportedNotDropped(t *testing.T) {
	svc, game := newExtractAdoptService(t)
	ctx := context.Background()
	seedNamedInstalledMod(t, svc, game, "src", "x1", "Trade-Skill-Master", "1.0", true, nil)
	handPlaced(t, game, "TradeSkillMaster", "Other")

	plan, err := svc.PlanAdopt(ctx, game, "default", core.AdoptOptions{
		SkipMatch: true, ManagedElsewhere: []string{"TradeSkillMaster"},
	})
	require.NoError(t, err)
	require.Len(t, plan.Matches, 1)
	assert.Equal(t, "Trade-Skill-Master", plan.Matches[0].DuplicateOf, "the plan says why it will be skipped")

	result, err := svc.ApplyAdopt(ctx, game, plan, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, result.Skipped)
	require.Len(t, result.SkippedEntries, 1)
	assert.Equal(t, "TradeSkillMaster", result.SkippedEntries[0].Name)
	assert.Equal(t, `duplicate of "Trade-Skill-Master"`, result.SkippedEntries[0].Reason)
}

func TestApplyAdopt_AWithinBatchDuplicateIsReported(t *testing.T) {
	svc, game := newAdoptTestService(t)
	writeLooseMod(t, game, "DupMod-1.0.zip", "one")
	writeLooseMod(t, game, "DupMod-2.0.zip", "two")

	plan, err := svc.PlanAdopt(context.Background(), game, "default", core.AdoptOptions{
		SkipMatch: true, Only: []string{"DupMod-1.0.zip", "DupMod-2.0.zip"},
	})
	require.NoError(t, err)
	result, err := svc.ApplyAdopt(context.Background(), game, plan, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, result.Adopted)
	require.Len(t, result.SkippedEntries, 1)
	assert.True(t, slices.Contains([]string{"DupMod-1.0.zip", "DupMod-2.0.zip"}, result.SkippedEntries[0].Name))
	assert.Contains(t, result.SkippedEntries[0].Reason, "duplicate of")
}

// TestScanLocal_AShortModIDInsideAWordIsNoMatch pins the ID heuristic's
// word boundary (#685): mod "a" does not claim "Beta Mod", while an
// archive named with a mod's ID still matches it.
func TestScanLocal_AShortModIDInsideAWordIsNoMatch(t *testing.T) {
	svc, game := newExtractAdoptService(t)
	seedNamedInstalledMod(t, svc, game, "src", "a", "Alpha Mod", "1.0", true, nil)
	handPlaced(t, game, "Beta Mod")

	scan, err := svc.ScanLocal(context.Background(), game, core.ScanOptions{ProfileName: "default"})
	require.NoError(t, err)
	assert.Equal(t, []string{"Beta Mod"}, fileNames(scan.Untracked))

	svc, game = newAdoptTestService(t)
	seedNamedInstalledMod(t, svc, game, "nexus", "12345", "Some Mod", "1.0", true, nil)
	writeLooseMod(t, game, "SomeMod-12345-1-0.zip", "x")
	scan, err = svc.ScanLocal(context.Background(), game, core.ScanOptions{ProfileName: "default"})
	require.NoError(t, err)
	assert.Equal(t, []string{"SomeMod-12345-1-0.zip"}, fileNames(scan.Tracked))
	assert.Equal(t, "Some Mod", scan.Tracked[0].TrackedBy)
}

// TestAdoptPlan_WithSelectionMakesNoSourceRequest pins the #685 review's
// fix: the web UI's ticks narrow the plan it already has, so picking
// entries repeats none of the per-entry source searches.
func TestAdoptPlan_WithSelectionMakesNoSourceRequest(t *testing.T) {
	svc, game := newExtractAdoptService(t)
	ctx := context.Background()
	src := newAdoptTestSource("curseforge")
	src.searchMods = []domain.Mod{{ID: "26886", SourceID: "curseforge", Name: "TradeSkillMaster", GameID: "g1"}}
	svc.RegisterSource(src)
	game.SourceIDs = map[string]string{"curseforge": "g1"}
	require.NoError(t, svc.SaveGame(ctx, game))
	handPlaced(t, game, "TradeSkillMaster", "TradeSkillMaster_AppHelper", "Other")

	plan, err := svc.PlanAdopt(ctx, game, "default", core.AdoptOptions{})
	require.NoError(t, err)
	require.Len(t, plan.Matches, 3)
	searched := src.searches

	picked, err := plan.WithSelection(core.AdoptSelection{Only: []string{}, ManagedElsewhere: []string{"TradeSkillMaster"}, ManagedBy: "TSM app"})
	require.NoError(t, err)
	assert.Equal(t, searched, src.searches, "a selection sends no new source request")
	require.Len(t, picked.Matches, 1)
	assert.Equal(t, "26886", picked.Matches[0].Untracked.Mod.ID, "the entry keeps the match the plan made")
	assert.True(t, picked.Matches[0].ManagedElsewhere)
	assert.Equal(t, "TSM app", picked.ManagedBy)
	assert.Equal(t, []string{"Other", "TradeSkillMaster_AppHelper"}, fileNames(picked.Unselected))
	assert.Len(t, plan.Matches, 3, "the plan itself is unchanged")

	_, err = plan.WithSelection(core.AdoptSelection{Only: []string{"Nope"}})
	require.ErrorIs(t, err, core.ErrUnknownAdoptEntry)

	result, err := svc.ApplyAdopt(ctx, game, picked, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, result.Adopted)
	mods, err := svc.GetInstalledMods(ctx, game.ID, "default")
	require.NoError(t, err)
	require.Len(t, mods, 1)
	assert.True(t, mods[0].ManagedElsewhere)
}

// TestPlanAdopt_TwoEntriesOfOneSourceModAreMarkedAtPlanTime pins the
// in-batch duplicate (#685 review): two entries that resolve to the same
// source mod are marked in the plan - the second names the first - as the
// adopt will skip it; dropping the first from the selection clears it.
func TestPlanAdopt_TwoEntriesOfOneSourceModAreMarkedAtPlanTime(t *testing.T) {
	svc, game := newExtractAdoptService(t)
	ctx := context.Background()
	src := newAdoptTestSource("curseforge")
	src.searchMods = []domain.Mod{{ID: "7", SourceID: "curseforge", Name: "Questie", GameID: "g1"}}
	svc.RegisterSource(src)
	game.SourceIDs = map[string]string{"curseforge": "g1"}
	require.NoError(t, svc.SaveGame(ctx, game))
	handPlaced(t, game, "Questie", "Questie-1.2")

	plan, err := svc.PlanAdopt(ctx, game, "default", core.AdoptOptions{})
	require.NoError(t, err)
	require.Len(t, plan.Matches, 2)
	assert.Empty(t, plan.Matches[0].DuplicateOf)
	assert.Equal(t, "Questie", plan.Matches[1].DuplicateOf)
	assert.Equal(t, "Questie", plan.Matches[1].DuplicateOfEntry)
	assert.Empty(t, plan.Duplicates, "Duplicates stays the installed-mod preview")

	only, err := plan.WithSelection(core.AdoptSelection{Only: []string{"Questie-1.2"}})
	require.NoError(t, err)
	require.Len(t, only.Matches, 1)
	assert.Empty(t, only.Matches[0].DuplicateOf, "with its twin left out, it is adopted")

	result, err := svc.ApplyAdopt(ctx, game, plan, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, result.Adopted)
	require.Len(t, result.SkippedEntries, 1)
	assert.Equal(t, "Questie-1.2", result.SkippedEntries[0].Name)
}

// TestScanLocal_TheCacheLinkWalkBudgetIsScanWideAndSaid pins the #685
// review's budget: the walk for links into lmm's cache spends one budget
// across the whole scan, and the entries it runs out on are offered as
// untracked but named as unchecked.
func TestScanLocal_TheCacheLinkWalkBudgetIsScanWideAndSaid(t *testing.T) {
	svc, game := newExtractAdoptService(t)
	handPlaced(t, game, "A", "B", "C")
	// Each folder is two walk entries: itself and its .toc.
	core.SetCacheLinkWalkBudgetForTest(t, 2)

	scan, err := svc.ScanLocal(context.Background(), game, core.ScanOptions{ProfileName: "default"})
	require.NoError(t, err)
	assert.Equal(t, []string{"A", "B", "C"}, fileNames(scan.Untracked))
	assert.Equal(t, []string{"B", "C"}, scan.UncheckedForLinks)
}

// TestCacheLinkWalk_StopsOnACancelledContext: the walk checks its context,
// so a cancelled scan ends rather than walking on.
func TestCacheLinkWalk_StopsOnACancelledContext(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "x.toc"), []byte("x"), 0o644))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, ok, unchecked, err := core.CacheLinkOwnerForTest(ctx, t.TempDir(), "Entry", dir)
	assert.False(t, ok)
	assert.Empty(t, unchecked)
	require.ErrorIs(t, err, context.Canceled)
}
