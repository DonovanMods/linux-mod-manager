package core_test

// Every Plan must reach the game adapter's precondition (#411, I4).
//
// The precondition used to be checked inside currentInstalledSnapshot only,
// which every Apply reaches through checkPlanFresh but only some Plans
// reach: the eight that already held their installed set built their
// snapshot with the free function snapshotOf and skipped it entirely. So
// `lmm deploy` rendered a clean plan for a game whose loader was missing
// and its own Apply then refused - the single most-used flow.
//
// The two REMOVAL flows are the deliberate exception (#413 final review
// F4): purge and uninstall take away what lmm recorded deploying, which no
// adapter fact can make unsafe, and they are the first step out of every
// state an adapter refuses. TestRemovalPlansIgnoreTheAdapterPrecondition
// pins that half. adapter_precondition_ratchet_test.go keeps the exemption
// to those two by reading the source, and keeps gatedPlans complete;
// adapter_precondition_apply_test.go is the same claim about every Apply.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/source"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/config"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

// refusingAdapter is the smallest adapter with a Preconditioner, and it
// always refuses.
type refusingAdapter struct{ err error }

func (refusingAdapter) ID() string    { return "refuser" }
func (refusingAdapter) Label() string { return "Refuser" }
func (refusingAdapter) NormalizeArchive(adapter.NormalizeRequest) (adapter.Layout, error) {
	return adapter.Layout{}, nil
}
func (r refusingAdapter) CheckPreconditions(*domain.Game, []domain.InstalledMod) error {
	return r.err
}

// unstableAdoptSource is adoptTestSource declaring unstable IDs (#590).
type unstableAdoptSource struct{ *adoptTestSource }

func (unstableAdoptSource) UnstableIDs() bool { return true }

// gatedPlan is one Plan* entry point the adapter precondition gates, and a
// call that reaches it.
type gatedPlan struct {
	name string
	call func(t *testing.T, svc *core.Service, game *domain.Game, fx planFixture) error
}

// gatedPlans is every Plan* entry point on the Service that must refuse
// when the game's adapter does. TestEveryServicePlanIsGatedOrExempt fails
// the build for a Plan* method listed neither here nor in
// adapterExemptPlans.
var gatedPlans = []gatedPlan{
	{"PlanAdopt", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanAdopt(context.Background(), g, "default", core.AdoptOptions{})
		return err
	}},
	{"PlanDeploy", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanDeploy(context.Background(), g, "default", core.DeployOptions{})
		return err
	}},
	{"PlanFomodReconfigure", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanFomodReconfigure(context.Background(), g, "default", "acme", "m1")
		return err
	}},
	{"PlanRelinkMod", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanRelinkMod(context.Background(), g, "default", "acme", "m1", "acme", "m2")
		return err
	}},
	{"PlanRestoreReplaced", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanRestoreReplaced(context.Background(), g, "default", "acme", "m1")
		return err
	}},
	{"PlanReinstall", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanReinstall(context.Background(), g, "default", "acme", "m1", core.ReinstallPlanOptions{Fresh: true})
		return err
	}},
	{"PlanCopyMod", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanCopyMod(context.Background(), g, core.CopyModRequest{From: "default", To: "other", SourceID: "acme", ModID: "m1"})
		return err
	}},
	{"PlanImportArchive", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanImportArchive(context.Background(), g, "default", fx.archive, core.ImportArchiveOptions{})
		return err
	}},
	{"PlanProfileApply", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanProfileApply(context.Background(), g, "default")
		return err
	}},
	{"PlanCollectionFinish", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		markCollectionProfile(t, svc, g.ID, "default")
		_, err := svc.PlanCollectionFinish(context.Background(), g, core.CollectionFinishRequest{Profile: "default"})
		return err
	}},
	{"PlanProfileFill", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		markCollectionProfile(t, svc, g.ID, "default")
		_, err := svc.PlanProfileFill(context.Background(), g, core.ProfileFillRequest{Profile: "default", Paths: []string{t.TempDir()}})
		return err
	}},
	{"PlanProfileSync", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanProfileSync(context.Background(), g, "default")
		return err
	}},
	{"PlanSnapshotRestore", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanSnapshotRestore(context.Background(), g, fx.snapshotName)
		return err
	}},
	{"PlanInstall", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanInstall(context.Background(), g, "default", "acme", "m2", false)
		return err
	}},
	{"PlanInstallMany", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanInstallMany(context.Background(), g, "default",
			[]*domain.Mod{{ID: "m2", SourceID: "acme", Name: "M2", GameID: g.ID}}, false)
		return err
	}},
	{"PlanRollback", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanRollback(context.Background(), g, "default", "acme", "m1")
		return err
	}},
	{"PlanProfileSwitch", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanProfileSwitch(context.Background(), g, "other")
		return err
	}},
	{"PlanImport", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanImport(context.Background(), g, fx.profileDoc)
		return err
	}},
	{"PlanCollectionImport", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanCollectionImport(context.Background(), core.CollectionImportRequest{Data: fx.collectionDoc, GameID: g.ID})
		return err
	}},
	{"PlanCollectionImportURL", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanCollectionImportURL(context.Background(), core.CollectionURLImportRequest{URL: fx.collectionURL, GameID: g.ID})
		return err
	}},
	{"PlanCollectionUpdate", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		subscribeToCollectionURL(t, svc, g, fx.collectionURL)
		_, err := svc.PlanCollectionUpdate(context.Background(), g, core.CollectionUpdateRequest{Profile: "default"})
		return err
	}},
	{"PlanUpdate", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanUpdate(context.Background(), g, "default", "acme", "m1")
		return err
	}},
	{"PlanUpdateFromArchive", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanUpdateFromArchive(context.Background(), g, "default", "acme", "m1", fx.archive, core.UpdateFromArchiveOptions{Version: "2.0"})
		return err
	}},
	{"PlanUpdateFrom", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanUpdateFrom(context.Background(), g, "default", fx.update)
		return err
	}},
	{"PlanUpdateBatch", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanUpdateBatch(context.Background(), g, "default", nil)
		return err
	}},
	{"PlanUpdateBatchFrom", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanUpdateBatchFrom(context.Background(), g, "default", []domain.Update{fx.update}, nil)
		return err
	}},
	{"PlanAutoUpdate", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		// #587: the automatic pass's plan holds the snapshot of the set its
		// check read, built where every other snapshot is.
		installed, err := svc.GetInstalledMods(context.Background(), g.ID, "default")
		if err != nil {
			return err
		}
		auto := fx.update
		auto.InstalledMod.UpdatePolicy = domain.UpdateAuto
		_, err = svc.PlanAutoUpdate(context.Background(), g, "default", installed, []domain.Update{auto})
		return err
	}},
	{"PlanAutoRelink", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		// #590: the automatic re-link's plan holds the snapshot of the set
		// its check read, built where every other snapshot is. acme is
		// re-registered declaring unstable IDs, so m1 - gone, with m3 its
		// one successor - qualifies.
		src, err := svc.GetSource("acme")
		if err != nil {
			return err
		}
		svc.RegisterSource(unstableAdoptSource{src.(*adoptTestSource)})
		installed, err := svc.GetInstalledMods(context.Background(), g.ID, "default")
		if err != nil {
			return err
		}
		_, err = svc.PlanAutoRelink(context.Background(), g, "default", installed, []core.CatalogModRef{
			core.WithAutoTargetForTest(core.CatalogModRef{SourceID: "acme", ModID: "m1", Name: "M1", Successors: []core.CatalogSuccessor{{ModID: "m3", Version: "1.0"}}}, "m3"),
		})
		return err
	}},
	{"PlanWorkshopAdopt", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanWorkshopAdopt(context.Background(), g, "default", core.WorkshopAdoptOptions{})
		return err
	}},
	{"PlanWorkshopCollectionImport", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		_, err := svc.PlanWorkshopCollectionImport(context.Background(), g, "default", fx.collection)
		return err
	}},
	{"PlanSourceCollectionImport", func(t *testing.T, svc *core.Service, g *domain.Game, fx planFixture) error {
		// A source collection whose recipe cannot be fetched still plans
		// its list, so it reaches the gate without 7z or a network.
		src := &recipeSource{mockSource: newMockSource("revisioned"), urlErr: domain.ErrAuthRequired,
			collection: source.Collection{ID: "abcdef", Name: "Listed", Revision: 1,
				Items: []source.CollectionItem{{Kind: source.CollectionItemModFile, ModID: "10", FileID: "100", Name: "Ten", UpdatePolicy: "exact"}}}}
		svc.RegisterSource(src)
		g.SourceIDs["revisioned"] = "g1"
		_, err := svc.PlanSourceCollectionImport(context.Background(), g, core.SourceCollectionImportRequest{SourceID: "revisioned", Ref: "abcdef"})
		return err
	}},
}

// adapterExemptPlans are the Plans that deliberately do NOT refuse for the
// adapter - the two removals (removalSnapshotOf) - each with the test that
// pins the exemption's behaviour.
var adapterExemptPlans = map[string]string{
	"PlanPurge":     "TestRemovalPlansIgnoreTheAdapterPrecondition/purge",
	"PlanUninstall": "TestRemovalPlansIgnoreTheAdapterPrecondition/uninstall",
	// #617: a plugin edit deploys no mod - it writes the profile's plugins:
	// block and the plugin list - and only a PluginOrderer adapter has a
	// plugin list at all, so another adapter's refusal never reaches it.
	"PlanPluginEdit": "TestPluginEditIsNoDeployUnderARefusingAdapter",
	// #620: a load-order edit deploys no mod either - it writes the
	// profile's load_orders: list and the game's list file - and only a
	// FileLoadOrderer adapter has one.
	"PlanFileLoadOrderEdit": "TestFileLoadOrderEditIsNoDeployUnderARefusingAdapter",
	// #678: a cache prune deploys nothing - it removes old cached versions
	// no profile or snapshot references - and a game whose adapter refuses
	// still has a cache to clear.
	"PlanCachePrune": "TestRemovalPlansIgnoreTheAdapterPrecondition/cache_prune",
	// #687: a game prune deletes the records of a game no games.yaml
	// lists - there is no adapter to ask - and touches no file.
	"PlanGamePrune": "TestRemovalPlansIgnoreTheAdapterPrecondition/game_prune",
	// #687 review: removing one profile entry for a mod that is not
	// installed writes the profile only; nothing is deployed.
	"PlanRemoveProfileEntry": "TestRemovalPlansIgnoreTheAdapterPrecondition/profile_remove_entry",
	// #689: restoring set-aside files moves the user's own files back from
	// lmm's store, from the manifest alone - no mod is deployed, and the
	// mod need not be installed at all.
	"PlanRestoreSetAside": "moves set-aside files back; deploys no mod",
}

// TestFileLoadOrderEditIsNoDeployUnderARefusingAdapter pins
// PlanFileLoadOrderEdit's exemption, as the plugin edit's is pinned.
func TestFileLoadOrderEditIsNoDeployUnderARefusingAdapter(t *testing.T) {
	svc, game, _ := newPreconditionFixture(t)
	_, err := svc.PlanFileLoadOrderEdit(context.Background(), game, "default", core.FileLoadOrderEdit{Op: core.LoadOrderOpReset})
	require.ErrorIs(t, err, core.ErrNoFileLoadOrder)
	assert.NotErrorIs(t, err, adapter.ErrPreconditionUnmet)
}

// TestPluginEditIsNoDeployUnderARefusingAdapter pins PlanPluginEdit's
// exemption: under an adapter that refuses deploys (and so manages no
// plugin list) a plugin edit is refused as a game with no plugin list,
// never planned into a deploy the adapter objects to.
func TestPluginEditIsNoDeployUnderARefusingAdapter(t *testing.T) {
	svc, game, _ := newPreconditionFixture(t)
	_, err := svc.PlanPluginEdit(context.Background(), game, "default", core.PluginEdit{Op: core.PluginOpSort})
	require.ErrorIs(t, err, core.ErrNoPluginList)
	assert.NotErrorIs(t, err, adapter.ErrPreconditionUnmet)
}

// TestEveryPlanChecksTheAdapterPrecondition walks every Plan* entry point
// on the Service with a refusing adapter registered for the game, and
// requires each to refuse at PLAN time rather than leaving the refusal to
// its Apply.
func TestEveryPlanChecksTheAdapterPrecondition(t *testing.T) {
	for _, tc := range gatedPlans {
		t.Run(tc.name, func(t *testing.T) {
			svc, game, fx := newPreconditionFixture(t)
			err := tc.call(t, svc, game, fx)

			require.Error(t, err, "%s must refuse at plan time, not leave it to its Apply", tc.name)
			assert.ErrorIs(t, err, adapter.ErrPreconditionUnmet)
			var typed *core.AdapterPreconditionError
			require.ErrorAs(t, err, &typed)
			assert.Equal(t, "refuser", typed.Adapter)
			assert.Contains(t, typed.Reason, "install the loader first")
		})
	}
}

// TestRemovalPlansIgnoreTheAdapterPrecondition: a purge or an uninstall
// under the same refusing adapter plans AND applies, and removes what was
// deployed. A refusal here would leave the user no lmm command that
// undoes a deployment before they change the configuration the adapter
// objects to.
func TestRemovalPlansIgnoreTheAdapterPrecondition(t *testing.T) {
	ctx := context.Background()

	t.Run("purge", func(t *testing.T) {
		svc, game, _ := newPreconditionFixture(t)
		plan, err := svc.PlanPurge(ctx, game, "default", core.PurgeOptions{})
		require.NoError(t, err)
		res, err := svc.ApplyPurge(ctx, game, plan, core.PurgeOptions{}, nil)
		require.NoError(t, err)
		assert.Equal(t, 1, res.Purged)
	})

	t.Run("uninstall", func(t *testing.T) {
		svc, game, _ := newPreconditionFixture(t)
		plan, err := svc.PlanUninstall(ctx, game, "default", "acme", "m1", core.UninstallOptions{})
		require.NoError(t, err)
		_, err = svc.ApplyUninstall(ctx, game, plan, core.UninstallOptions{})
		require.NoError(t, err)
		_, err = svc.GetInstalledMod(ctx, "acme", "m1", game.ID, "default")
		assert.Error(t, err, "the record is gone")
	})

	t.Run("cache_prune", func(t *testing.T) {
		svc, game, _ := newPreconditionFixture(t)
		setKeepPrevious(t, svc, "0")
		seedVersions(t, svc, game, "acme", "old", "1.0", "2.0")
		seedRow(t, svc, game, "other", "acme", "old", "3.0", "")
		plan, err := svc.PlanCachePrune(ctx, []*domain.Game{game}, core.CachePruneOptions{})
		require.NoError(t, err)
		require.Len(t, plan.Entries, 2)
		res, err := svc.ApplyCachePrune(ctx, plan, nil)
		require.NoError(t, err)
		assert.Equal(t, 2, res.Versions)
	})

	t.Run("game_prune", func(t *testing.T) {
		svc, _, _ := newPreconditionFixture(t)
		require.NoError(t, svc.SaveInstalledMod(ctx, &domain.InstalledMod{
			Mod: domain.Mod{ID: "26886", SourceID: "curseforge", Name: "TradeSkillMaster", GameID: "1"}, ProfileName: "default",
		}))
		plan, err := svc.PlanGamePrune(ctx, nil)
		require.NoError(t, err)
		res, err := svc.ApplyGamePrune(ctx, plan)
		require.NoError(t, err)
		assert.Equal(t, 1, res.Mods)
	})

	t.Run("profile_remove_entry", func(t *testing.T) {
		svc, game, _ := newPreconditionFixture(t)
		require.NoError(t, svc.NewProfileManager().AddMod(ctx, game.ID, "default", domain.ModReference{SourceID: "acme", ModID: "listed"}))
		plan, err := svc.PlanRemoveProfileEntry(ctx, game, "default", "acme", "listed")
		require.NoError(t, err)
		require.NoError(t, svc.ApplyRemoveProfileEntry(ctx, plan))
	})
}

type planFixture struct {
	archive      string
	snapshotName string
	profileDoc   []byte
	// collectionDoc is profileDoc as an lmm collection (#621), and
	// collectionURL an https address serving it (#622).
	collectionDoc []byte
	collectionURL string
	collection    string
	update        domain.Update
}

func newPreconditionFixture(t *testing.T) (*core.Service, *domain.Game, planFixture) {
	t.Helper()
	svc, game, fx := newPlanFixtureWithAdapter(t, nil)
	svc.RegisterAdapter(refusingAdapter{err: errLoaderMissing})
	game.Adapter = "refuser"
	require.NoError(t, svc.SaveGame(context.Background(), game))
	return svc, game, fx
}

// markCollectionProfile records a source collection on profile, as a
// collection import does, so `lmm profile fill` (#608) plans for it.
func markCollectionProfile(t *testing.T, svc *core.Service, gameID, profile string) {
	t.Helper()
	p, err := config.LoadProfile(svc.ConfigDir(), gameID, profile)
	require.NoError(t, err)
	p.Collection = &domain.CollectionInfo{ID: "acme:coll", Origin: &domain.CollectionOrigin{SourceID: "acme", Slug: "coll", Revision: 1}}
	require.NoError(t, config.SaveProfile(svc.ConfigDir(), p))
}

var errLoaderMissing = &loaderMissing{}

type loaderMissing struct{}

func (*loaderMissing) Error() string { return "install the loader first" }

// newPlanFixtureWithAdapter builds a service with enough state for every
// Plan to reach its installed-set read: a game with a profile, one enabled
// installed mod with a cached file, a registered source, a saved snapshot
// and an archive on disk.
func newPlanFixtureWithAdapter(t *testing.T, _ adapter.GameAdapter) (*core.Service, *domain.Game, planFixture) {
	t.Helper()
	collectionDoc := []byte("lmm_collection: 1\nname: default\nmods:\n  - {source_id: acme, mod_id: m1, version: \"1.0\"}\n")
	docServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(collectionDoc) }))
	t.Cleanup(docServer.Close)
	svc := newFlowsTestServiceWith(t, docServer.Client())
	game := &domain.Game{
		ID: "g1", Name: "Game",
		InstallPath: t.TempDir(),
		ModPath:     t.TempDir(),
		LinkMethod:  domain.LinkSymlink,
		SourceIDs:   map[string]string{"acme": "g1", "steamworkshop": "440"},
	}
	require.NoError(t, svc.SaveGame(context.Background(), game))

	src := newAdoptTestSource("acme")
	src.mods["m1"] = &domain.Mod{ID: "m1", SourceID: "acme", Name: "M1", GameID: "g1", Version: "1.0"}
	src.mods["m2"] = &domain.Mod{ID: "m2", SourceID: "acme", Name: "M2", GameID: "g1", Version: "1.0"}
	// A file to select, so PlanInstall gets past selection when the
	// adapter consents (TestEveryApplyRechecksTheAdapterPrecondition).
	src.files = []domain.DownloadableFile{{ID: "f2", Name: "M2", FileName: "M2-1.0.zip", Version: "1.0", IsPrimary: true, Category: "MAIN"}}
	svc.RegisterSource(src)

	// The real workshop fakes, so PlanWorkshopAdopt and
	// PlanWorkshopCollectionImport both get past their source gate and
	// reach their installed-set read.
	ws := newCollectionTestSource()
	ws.scan = source.WorkshopScan{Roots: []string{t.TempDir()}}
	ws.collection = source.Collection{ID: "1234", Name: "Coll", ItemIDs: []string{"9001"}}
	svc.RegisterSource(ws)

	seedInstalledMod(t, svc, game, "acme", "m1", "1.0", true, map[string][]byte{"a.esp": []byte("a")})
	seedProfileWithMod(t, svc, game.ID, "default", "acme", "m1", "1.0")
	// PlanRollback refuses "no previous version" ahead of its snapshot read,
	// so the row needs one for that Plan to reach the precondition at all.
	installed, err := svc.GetInstalledMod(context.Background(), "acme", "m1", game.ID, "default")
	require.NoError(t, err)
	installed.PreviousVersion = "0.9"
	require.NoError(t, svc.SaveInstalledMod(context.Background(), installed))

	_, err = svc.CreateProfile(context.Background(), game.ID, "other")
	require.NoError(t, err)

	snap, err := svc.CreateSnapshot(context.Background(), game, "default", "snap1")
	require.NoError(t, err)

	exported, err := svc.ExportProfile(context.Background(), game.ID, "default")
	require.NoError(t, err)
	doc, err := yaml.Marshal(exported)
	require.NoError(t, err)

	archive := filepath.Join(t.TempDir(), "Mod-1.0.zip")
	createImportTestZip(t, archive, map[string]string{"b.esp": "b"})
	require.FileExists(t, archive)

	return svc, game, planFixture{
		archive:       archive,
		snapshotName:  snap.Name,
		profileDoc:    doc,
		collectionDoc: collectionDoc,
		collectionURL: docServer.URL + "/default.yaml",
		collection:    "1234",
		update: domain.Update{
			InstalledMod: domain.InstalledMod{
				Mod:         domain.Mod{ID: "m1", SourceID: "acme", Name: "M1", GameID: "g1", Version: "1.0"},
				ProfileName: "default",
				Enabled:     true,
			},
			NewVersion: "2.0",
		},
	}
}

// subscribeToCollectionURL records url as the default profile's collection
// origin (#613), as a URL import would, so a collection update fetches it.
func subscribeToCollectionURL(t *testing.T, svc *core.Service, g *domain.Game, url string) {
	t.Helper()
	pm := svc.NewProfileManager()
	p, err := pm.Get(context.Background(), g.ID, "default")
	require.NoError(t, err)
	p.Collection = &domain.CollectionInfo{Origin: &domain.CollectionOrigin{ImportURL: url}}
	require.NoError(t, config.SaveProfile(svc.ConfigDir(), p))
}
