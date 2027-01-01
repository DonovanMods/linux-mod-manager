package core

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/adapter"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/linker"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/db"
)

// Installer handles mod installation and uninstallation
type Installer struct {
	cache  *cache.Cache
	linker linker.Linker
	db     *db.DB // Optional: enables file tracking for conflict detection
	log    *slog.Logger

	// originals is #350's originals store, set by
	// Service.getInstallerForProfile. Nil disables capture entirely, which
	// is what keeps the white-box tests that build an Installer directly
	// working unchanged. Every deploy in the product funnels through this
	// type, which is why ONE field here covers the accepted-Overwrite
	// install, the archive import and a compile game's merged artifact
	// alike - see internal/core/originals.go's package comment.
	originals *originalsStore

	// adapter is the game adapter whose FileRouter decides which of a mod's
	// cached files the linker deploys (#353). Never nil: NewInstaller
	// defaults it to the built-in identity - which routes every file to the
	// linker, exactly as lmm always did - and Service.newInstallerWithLinker
	// replaces it with the game's resolved adapter.
	adapter adapter.GameAdapter

	// recordedOnly narrows every removal to the paths a deployed_files row
	// names for the mod (#413 fix round 4, F2). Service.newInstallerWithLinker
	// sets it when the game's adapter is refused: purge and uninstall still
	// run then (removalSnapshotOf), but without the adapter's routing a
	// path the cache entry merely NAMES - a seeded config the user has
	// since replaced with a link of their own - is no proof lmm put what is
	// there, and the linker removes any symlink it is pointed at.
	recordedOnly bool

	// afterLink is Service.afterDeployLink (#588): a test-only seam between
	// placing a file and recording it. Nil in production.
	afterLink func(file string)

	// keepReplacedLinks makes an uninstall leave, and stop recording, a
	// regular file at a path a symlink deployment recorded - the user's
	// replacement of lmm's link (#469). Set for `lmm purge`, whose record
	// the mod_path refusal waits on; every other removal keeps reporting
	// such a path as an undeploy failure.
	keepReplacedLinks bool

	// refused is the adapter refusal this Installer was built under, or
	// nil (#413). Service.newInstallerWithLinker sets it with recordedOnly;
	// every deploy method returns it before touching anything. The flows
	// ask the adapter first (deployRefusal, a Plan's snapshot) and say so in
	// their own words - this is the backstop that makes a path that forgot
	// fail rather than deploy through the identity routing a refused
	// adapter leaves behind.
	refused error

	// otherGames reads the records of every other configured game whose mod
	// directory overlaps the one a call is for (Service.otherGamesRecording,
	// #445 gate 2, G2-1). Every removal and every overwrite asks it first
	// and leaves a path another game records exactly as it is (heldPath):
	// that game still tracks the file, which may be its live, user-edited
	// copy, and its own flows decide it. A read that fails refuses the call
	// before anything is touched. Nil - an Installer built without a
	// Service - asks nothing.
	otherGames func(context.Context, *domain.Game) (*otherGameRecords, error)

	// keptUser is the record of each path (slash form) a removal through
	// this Installer left because the file there is the user's (#466), so a
	// deploy through the same Installer leaves it too, and records it
	// again. An Installer with an originals store keeps this on the store
	// instead (rememberKept), where every Installer of the running flow
	// sees it - `lmm deploy --purge` purges and deploys through two.
	keptUser map[domain.DeployPath]keptFile

	// placedEdits finds the edits of the entry a flow is placing files from,
	// made anew by each Install and replace.
	placedEdits *editFinder

	// editsStay says the running flow leaves the entry it replaces to the
	// profile that has it - a profile switch - and the user's edits of it
	// with it, so its links are not turned into files (#702).
	editsStay bool

	// editsSetAside says the running flow already copied the user's edits
	// aside - a reset installation - so its replace puts the mod's own
	// files in their place instead of keeping them (#702).
	editsSetAside bool

	// lastSkipped is how many deployable paths the last Install left as
	// they were - another game's, the user's, or content lmm could not
	// preserve - so a flow can count only the files it wrote (#466 review
	// D7).
	lastSkipped int

	// cacheRoots is every directory lmm-owned content for the game lives
	// under (Service.cacheRoots): a link into one is lmm's (#466 review
	// F1). Nil - an Installer built without a Service - has none.
	cacheRoots []string

	// overridden is Service.readOverriddenModFiles: the files under a
	// game's mod path a profile's overrides replace (#630), which a deploy
	// places as overridden copies instead of links, or the profile's read
	// failure. Nil - an Installer built without a Service - overrides
	// nothing.
	overridden func(game *domain.Game, profileName string) (overriddenFiles, error)

	// placing is overridden's answer for the Install or replace in
	// progress, which its rollbacks place and remove by too.
	placing overriddenFiles

	// heirs lists the mods a removal may hand a shared path to (#633):
	// Service.pathHeirsFor. Every replace asks it, and so does
	// uninstallHandingOff; a plain Uninstall - a deploy's undeploy, a
	// repair's, a purge's - never does. Nil - an Installer built without a
	// Service - hands nothing on.
	heirs *heirSource

	// baseline takes the deploy-time baseline of every directory this
	// Installer deploys into (#689, dir_baseline.go); made on first use.
	baseline *baseliner
}

// NewInstaller creates a new installer
// The db parameter is optional - if nil, file tracking is disabled
func NewInstaller(cache *cache.Cache, linker linker.Linker, database *db.DB) *Installer {
	return &Installer{
		cache:   cache,
		linker:  linker,
		db:      database,
		log:     slog.New(slog.DiscardHandler),
		adapter: adapter.Generic{},
	}
}

// SetLogger sets the logger used for diagnostics. nil resets to discard,
// which is also the default.
func (i *Installer) SetLogger(l *slog.Logger) {
	if l == nil {
		l = slog.New(slog.DiscardHandler)
	}
	i.log = l
}

// setOriginals wires the originals store this Installer captures into
// (#350). Unexported: an Installer is a core primitive, and the store is
// resolved from the Service's data directory, never by a caller.
func (i *Installer) setOriginals(store *originalsStore) { i.originals = store }

// setAdapter wires the game's resolved adapter into this Installer (#353).
// Unexported for setOriginals' reason: an Installer is a core primitive, and
// the adapter is resolved from the Service's registry, never by a caller.
func (i *Installer) setAdapter(a adapter.GameAdapter) { i.adapter = a }

// captureOriginal preserves whatever is at dstPath before a deploy
// replaces it, when that file is one lmm does not own.
//
// "Does not own" is three cheap tests in order of cost: the destination
// must exist (Lstat), it must be a REGULAR file (a symlink is lmm's own
// deployment, or another manager's link - never stock content), and the
// deployed_files table must not already attribute it to a mod in this GAME
// (any profile - minor 7). The DB query only ever runs for a destination
// that is already a real file, which on a normal deploy is nothing at all,
// so this costs a stat per file and no more.
//
// A capture failure does not fail the deploy, but since #466 review D4 it
// does stop the deploy of that path: the file lmm could not preserve is
// left where it is, the other files go ahead, and the returned error is
// what the caller reports (uncapturableOverwriteNote) on the pending list
// the running flow drains onto its result's Warnings. The diagnostic Warn
// line stays for the log. A nil error is a capture made, or none needed.
func (i *Installer) captureOriginal(ctx context.Context, game *domain.Game, profileName string, relPath domain.DeployPath, dstPath string, mod *domain.Mod) error {
	if i.originals == nil {
		return nil
	}
	info, err := os.Lstat(dstPath)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	if i.db != nil {
		// Game-scoped, not profile-scoped (#350 review minor 7): the
		// question here is "did lmm put this here at all", and `lmm deploy
		// -p B` over a copy deployment made under profile A must not treat
		// A's own file as stock content.
		owned, err := i.db.AnyProfileOwnsFile(ctx, game.ID, relPath)
		if err == nil && owned {
			return nil
		}
	}
	root, rel := originalRootOf(relPath)
	row := OriginalFile{
		Root: root, RelativePath: rel,
		Op: OriginalOpDeploy, Profile: profileName,
	}
	if mod != nil {
		row.SourceID, row.ModID = mod.SourceID, mod.ID
	}
	if err := i.originals.capture(row, dstPath); err != nil {
		i.log.Warn("could not preserve the file this deploy would replace, so it is left in place",
			"path", dstPath, "err", err)
		return err
	}
	return nil
}

// restoreReplacedOriginal puts back whatever lmm displaced at relPath, at
// the moment lmm's own file there is removed (coordinator ruling on review
// note 13). No-op when this Installer has no store, or when nothing was
// ever captured for that path - which is every ordinary uninstall.
//
// Never fatal: a removal that succeeded must not be reported as a failure
// because the original could not go back. The failure is recorded on the
// store's always-on channel instead (review finding 5), which is where a
// user needs it - the file lmm cannot return is the one it holds the only
// copy of.
func (i *Installer) restoreReplacedOriginal(relPath domain.DeployPath, dstPath string) {
	if i.originals == nil {
		return
	}
	root, rel := originalRootOf(relPath)
	restored, err := i.originals.release(root, rel, dstPath)
	if err != nil {
		i.log.Warn("could not put back the file this mod replaced", "path", dstPath, "err", err)
		i.originals.noteFailure(fmt.Sprintf(
			"could not put back the file lmm replaced at %s; `lmm snapshot restore` can still do it: %v", dstPath, err))
		return
	}
	if restored {
		i.log.Debug("put back the file this mod replaced", "path", dstPath)
	}
}

// notLinkerOwned reports that the game's adapter routed this cache member
// away from the linker (#413): adapter.RouteCopyOnce, which is a real file
// the user owns after its first deploy, or adapter.RouteSkip, which is
// never deployed at all.
//
// Every REMOVAL loop asks it, and each of them iterates the cache entry's
// RAW ListFiles union rather than its deployable set - deliberately, so a
// stale member a pre-#210 deploy linked is still cleaned up. That union
// names the routed members too, and neither of them is lmm's to remove:
// "never entered into deployed_files, and never removed by an uninstall"
// is the whole standing adapter.RouteCopyOnce inherits from a profile
// override.
//
// It is asked BEFORE foreignFile rather than left to it. In production
// foreignFile already protects a seeded file - it is a regular file no
// profile has a deployed_files row for - so this changes nothing a user
// can see (#413 review F8). What it changes is where the guarantee comes
// from: foreignFile can only answer with a database and answers false
// without one, so the promise held for a Service and not for a bare
// Installer. Asking the adapter first makes it a property of the route
// rather than of the ownership lookup.
//
// member is the cache-entry-relative member (deployItem.member) - the name
// the adapter's FileRouter routes by.
func (i *Installer) notLinkerOwned(game *domain.Game, member string) bool {
	return adapter.Route(i.adapter, game, filepath.ToSlash(member)) != adapter.RouteLink
}

// heldPath is a path a removal or an overwrite left as it is because other
// games whose mod directories overlap this one record it (#445 gate 2,
// G2-1), or - userReason set - because the file there is the user's
// (#466).
type heldPath struct {
	path       domain.DeployPath
	games      []string
	userReason string
	// replacement marks a userReason keep of a file lmm recorded deploying
	// that was replaced or changed outside it (#683): reported grouped per
	// mod (reportHeld) rather than as a line of its own. changed
	// is the judgement's (keptReplaced).
	replacement, changed bool
}

// reportHeld reports a path a removal of mod left: grouped per mod when it
// is a replacement (#683), else as removalNote's line.
func (i *Installer) reportHeld(mod *domain.Mod, h heldPath) {
	if h.replacement && mod != nil && i.originals != nil {
		i.originals.noteReplaced(keptReplaced{
			sourceID: mod.SourceID, modID: mod.ID, name: mod.Name, rel: h.path,
			changed: h.changed,
		})
		return
	}
	i.noteHeld(h.removalNote())
}

// removalNote is what a removal that left h reports.
func (h heldPath) removalNote() string {
	if h.userReason != "" {
		return userFileNote(h.path, h.userReason)
	}
	return fmt.Sprintf("%s was left in place: %s records it too", h.path, gamesText(h.games))
}

// overwriteNote is what a deploy that did not replace h reports.
func (h heldPath) overwriteNote() string {
	return fmt.Sprintf("%s was not replaced: %s records it too, so lmm left that game's file there", h.path, gamesText(h.games))
}

// gamesText names games: "game a", or "games a, b".
func gamesText(games []string) string {
	if len(games) == 1 {
		return "game " + games[0]
	}
	return "games " + strings.Join(games, ", ")
}

// otherGamesFor reads what the games overlapping game's mod directory
// record (Installer.otherGames), or nil when there is no one to ask.
func (i *Installer) otherGamesFor(ctx context.Context, game *domain.Game) (*otherGameRecords, error) {
	if i.otherGames == nil {
		return nil, nil
	}
	others, err := i.otherGames(ctx, game)
	if err != nil {
		return nil, fmt.Errorf("checking which other games record files under %s, so nothing was changed: %w", game.ModPath, err)
	}
	return others, nil
}

// heldElsewhere is file as a heldPath when another game records it and
// something is at dstPath for that game to lose - a path that cannot be
// checked counts as there.
func heldElsewhere(others *otherGameRecords, file domain.DeployPath, dstPath string) (heldPath, bool) {
	games := others.recording(file)
	if len(games) == 0 {
		return heldPath{}, false
	}
	if _, err := os.Lstat(dstPath); errors.Is(err, fs.ErrNotExist) {
		return heldPath{}, false
	}
	return heldPath{path: file, games: games}, true
}

// noteHeld puts a held path's report on the pending list the running flow
// drains onto its result's Warnings (Service.takeCaptureWarnings).
func (i *Installer) noteHeld(msg string) {
	if i.originals != nil {
		i.originals.note(msg)
	}
}

// refusePrefixRecorded refuses a removal of mod's files when profileName
// records some of them in game's prefix and the prefix does not resolve
// (#636): lmm cannot tell what is there, so it neither removes those files
// nor forgets them.
func (i *Installer) refusePrefixRecorded(ctx context.Context, game *domain.Game, mod *domain.Mod, profileName string) error {
	if game.PrefixRoot != nil || i.db == nil || mod == nil {
		return nil
	}
	recorded, err := i.db.GetDeployedFilesForMod(ctx, game.ID, profileName, mod.SourceID, mod.ID)
	if err != nil {
		return fmt.Errorf("listing tracked deployed files: %w", err)
	}
	for _, p := range recorded {
		if p.IsPrefix() {
			return &PrefixUnresolvedError{GameID: game.ID, Problem: "the files lmm deployed there cannot be found until it is"}
		}
	}
	return nil
}

// refuseStranded refuses a deploy while game has files recorded under a
// mod_path other than its current one (#451): deploying here would upsert
// their records onto this mod_path and orphan the files where they are.
// The refusal is ModPathProblem's, naming both ways out.
func (i *Installer) refuseStranded(ctx context.Context, game *domain.Game) error {
	problem, err := modPathMovedProblem(ctx, i.db, game)
	if err != nil {
		return err
	}
	if problem != nil {
		return problem
	}
	return nil
}

// deployedFingerprint is the fingerprint a deploy records for the file it
// just wrote at dstPath (#466): none for a symlink, whose link is its
// identity, and none when the file cannot be read back - that row is then
// unverified, removed as rows always were.
func (i *Installer) deployedFingerprint(dstPath string) *db.FileFingerprint {
	if i.linker.Method() == domain.LinkSymlink {
		return nil
	}
	fp, err := fingerprintFile(dstPath)
	if err != nil {
		i.log.Warn("could not fingerprint a deployed file; a removal will not be able to tell it from yours", "path", dstPath, "err", err)
		return nil
	}
	return fp
}

// heldFingerprint is the fingerprint a deploy records for file, a path it
// left because another game records it (#466 review D5): the content on
// disk when it is what that game deployed, otherwise that game's record of
// what it deployed - so this game's own removals can still tell a changed
// file from lmm's. None when that game fingerprinted nothing.
func (i *Installer) heldFingerprint(ctx context.Context, others *otherGameRecords, file domain.DeployPath, dstPath string) *db.FileFingerprint {
	if i.linker.Method() == domain.LinkSymlink {
		return nil
	}
	theirs, err := others.fingerprints(ctx, file)
	if err != nil || len(theirs) == 0 {
		return nil
	}
	if live, err := fingerprintFile(dstPath); err == nil {
		for _, st := range theirs {
			if st.Fingerprint.Checksum == live.Checksum {
				return live
			}
		}
	}
	return theirs[0].Fingerprint
}

// recordDeployed records file as mod's, deployed under game's current
// mod_path with fingerprint fp (nil for none).
func (i *Installer) recordDeployed(ctx context.Context, game *domain.Game, profileName string, file domain.DeployPath, mod *domain.Mod, fp *db.FileFingerprint) error {
	if err := i.db.RecordDeployedFile(ctx, db.DeployedFileRecord{
		GameID: game.ID, Profile: profileName, Path: file,
		SourceID: mod.SourceID, ModID: mod.ID,
		ModPath: recordRoot(game), Fingerprint: fp,
	}); err != nil {
		return err
	}
	if _, overridden := i.placing.content(file); overridden {
		shareOverrideCopyRecord(ctx, i.db, i.log, game, profileName, file, fp)
	}
	return nil
}

// judgeFor is the deployedJudge an Installer asks about game's paths on
// behalf of profileName. others is what the overlapping games record;
// cached, when set, is the cache entry of the mod whose deployment is being
// removed, which is the proof a record with no fingerprint still has.
func (i *Installer) judgeFor(game *domain.Game, profileName string, others *otherGameRecords, cached *cachedMod) deployedJudge {
	jd := deployedJudge{db: i.db, game: game, profile: profileName, cacheRoots: i.cacheRoots, others: others}
	if cached != nil {
		jd.cached = cached.fileFor
	}
	return jd
}

// cachedMod is one version of a mod in a cache: what a removal of that
// deployment compares an unfingerprinted file with (#466 review D10).
// method is how that deployment was made: only a copy or a hard link is
// compared - a regular file where a symlink deployment's link should be is
// #469's state, which keeps today's handling.
type cachedMod struct {
	cache  *cache.Cache
	game   *domain.Game
	mod    *domain.Mod
	method domain.LinkMethod
}

// fileFor is c's cached copy of rel when st records c's mod, the
// deployment was a copy or a hard link, and the copy is a regular file on
// disk, otherwise "".
func (c *cachedMod) fileFor(st db.DeployedFileState, rel domain.DeployPath) string {
	if c == nil || c.cache == nil || c.method == domain.LinkSymlink || st.SourceID != c.mod.SourceID || st.ModID != c.mod.ID {
		return ""
	}
	k := cache.Key{GameID: c.game.ID, SourceID: c.mod.SourceID, ModID: c.mod.ID, Version: c.mod.Version, Variant: c.mod.Variant}
	return cachedCopy(c.cache.ModPath(k), c.game, rel)
}

// removalCheck is keepOnRemoval's answer.
type removalCheck struct {
	// keep: leave the file, and report held.
	keep bool
	held heldPath
	// keepRecord: leave the path's record too - the file could not be
	// judged at all (#466 review D3), so nothing about it may change.
	keepRecord bool
	// unverified: the file goes with no content to compare; legacy says
	// its records predate schema v18.
	unverified, legacy bool
	// ownCopy: the file is a regular file proven lmm's - under a symlink
	// deployment, the overridden copy a profile override left (#630) -
	// which removeDeployed removes as the file it is.
	ownCopy bool
}

// keepOnRemoval reports whether a removal must leave dstPath where it is
// because the file there is not provably lmm's (#466); the Installer
// remembers it for a deploy that follows (keptUser).
func (i *Installer) keepOnRemoval(ctx context.Context, jd deployedJudge, file domain.DeployPath, dstPath string) removalCheck {
	j := jd.judge(ctx, file, dstPath)
	kf, _ := i.keptBefore(file)
	if kf.detached && j.verdict != deployedGone {
		// #702: this flow made it a file of its own to keep the edit in it,
		// whatever the records say of how it was deployed.
		j = deployedJudgement{verdict: deployedUsers, reason: contentChangedNote, recorded: true, regular: true}
	}
	switch j.verdict {
	case deployedUsers:
		rel := file
		replacement, changed := isReplacement(j)
		i.rememberKept(rel, keptFile{record: j.kept, reason: j.reason, sharesCache: j.sharesCache, replacement: replacement, detached: kf.detached})
		if !j.unchecked && j.recorded && (j.regular || j.kept != nil) {
			// Its record goes: a later deploy that sets it aside says so.
			i.markKeptUser(rel)
		}
		held := heldPath{path: rel, userReason: j.reason, replacement: replacement, changed: changed}
		return removalCheck{keep: true, held: held, keepRecord: j.unchecked}
	case deployedUnverified:
		return removalCheck{unverified: true, legacy: j.legacy}
	}
	return removalCheck{ownCopy: j.verdict == deployedOurs && j.regular}
}

// keptFile is what a removal remembers about a path it left as the
// user's: the fingerprinted record it was judged against (nil when the keep
// rested on none), and why.
type keptFile struct {
	record      *db.DeployedFileState
	reason      string
	sharesCache bool
	// replacement: the file was replaced or changed outside lmm (#683),
	// reported grouped per mod.
	replacement bool
	// detached: the running flow turned lmm's link into this file to keep
	// the edit made through it (#702, keepLinkedEdits).
	detached bool
}

// rememberKept records that a removal left rel as the user's (keptUser).
func (i *Installer) rememberKept(rel domain.DeployPath, kf keptFile) {
	if i.originals != nil {
		i.originals.rememberKept(rel, kf)
		return
	}
	if i.keptUser == nil {
		i.keptUser = make(map[domain.DeployPath]keptFile)
	}
	i.keptUser[rel] = kf
}

// markKeptUser marks rel in the originals store as a file a removal left
// as the user's and stopped tracking (originalsStore.markKeptUser).
func (i *Installer) markKeptUser(rel domain.DeployPath) {
	if i.originals != nil {
		i.originals.markKeptUser(rel)
	}
}

// keptBefore is rememberKept's answer for rel.
func (i *Installer) keptBefore(rel domain.DeployPath) (keptFile, bool) {
	if i.originals != nil {
		return i.originals.keptBefore(rel)
	}
	kf, ok := i.keptUser[rel]
	return kf, ok
}

// noteUnverified puts rel on the flow's unverified report.
func (i *Installer) noteUnverified(rel domain.DeployPath, legacy bool) {
	if i.originals != nil {
		i.originals.noteUnverified(rel, legacy)
	}
}

// deployCheck is keepOnDeploy's answer.
type deployCheck struct {
	// keep: the deploy leaves the path as it is.
	keep bool
	// restore is the record the deploy writes for a kept path: the
	// fingerprinted record it was judged against. Nil writes nothing, and
	// leaves whatever record the path had as it was (#466 review F6).
	restore *db.DeployedFileState
	// preserve: the path holds content lmm has no record of, which the
	// deploy may replace only once captureOriginal has preserved it (#466
	// review D4).
	preserve bool
}

// keepOnDeploy reports whether a deploy must leave dstPath as it is (#466)
// and notes why: a file a removal in this flow kept as the user's, a
// recorded file that is no longer provably lmm's, a link or directory lmm
// did not make (review D2), or an unrecorded file the originals store
// cannot preserve because it already holds an earlier original of the
// path.
func (i *Installer) keepOnDeploy(ctx context.Context, jd deployedJudge, file domain.DeployPath, dstPath string, mod *domain.Mod) deployCheck {
	rel := file
	if kf, ok := i.keptBefore(rel); ok {
		if _, err := os.Lstat(dstPath); !errors.Is(err, fs.ErrNotExist) {
			if kf.replacement && mod != nil {
				i.noteReplaced(mod, rel, kf.reason, true)
			} else {
				i.noteHeld(userFileOverwriteNote(rel, kf.reason, kf.sharesCache))
			}
			return deployCheck{keep: true, restore: kf.record}
		}
	}
	if i.db == nil {
		return deployCheck{}
	}
	j := jd.judge(ctx, file, dstPath)
	switch {
	case j.verdict != deployedUsers:
		return deployCheck{}
	case !j.regular && j.kept == nil:
		// A link or directory no record of the acting profile names
		// (#466 re-review R1): the originals store cannot preserve it.
		i.noteHeld(uncapturableOverwriteNote(rel, j.reason))
		return deployCheck{keep: true}
	case j.recorded:
		if ok, _ := isReplacement(j); ok && mod != nil {
			// #683: grouped per mod, one line for all of its files.
			i.noteReplaced(mod, rel, j.reason, true)
		} else {
			i.noteHeld(userFileOverwriteNote(rel, j.reason, j.sharesCache))
		}
		return deployCheck{keep: true, restore: j.kept}
	case !j.regular:
		i.noteHeld(uncapturableOverwriteNote(rel, j.reason))
		return deployCheck{keep: true}
	case i.originals == nil:
		return deployCheck{}
	}
	// Unrecorded content: captureOriginal preserves it before the deploy
	// replaces it - unless the store already holds an original of the path,
	// which a capture would leave as it is, or cannot say whether it does.
	held, err := i.originals.holds(originalRootOf(rel))
	switch {
	case err != nil:
		i.originals.noteFailure(uncapturableOverwriteNote(rel, fmt.Sprintf("the originals store could not be read: %v", err)))
		return deployCheck{keep: true}
	case held:
		i.noteHeld(unpreservedOverwriteNote(rel))
		return deployCheck{keep: true}
	}
	return deployCheck{preserve: true}
}

// overridesFor is the files under game's mod path that profileName's
// overrides replace (#630); none for an Installer built without a Service.
func (i *Installer) overridesFor(game *domain.Game, profileName string) overriddenFiles {
	if i.overridden == nil {
		return nil
	}
	// A profile that cannot be read overrides nothing: the flow that
	// reads it for its own purposes reports the failure.
	files, _ := i.overridden(game, profileName)
	return files
}

// place deploys file - srcPath, at dstPath under game's mod path - once
// keepOnDeploy has judged what is there replaceable: through the linker,
// or, for a file the acting profile's overrides replace (#630), as the
// overridden copy - a regular file of its own holding the override, so the
// cache entry srcPath names is never linked to and never written.
//
// An overridden copy that cannot be written (its directory leaves the mod
// path through a link, say) does not fail the mod (#630 review): the file
// is deployed through the linker instead, as the deploy's override pass
// would leave it, and the flow is told why - from then on this Install or
// replace treats the file as not overridden.
func (i *Installer) place(game *domain.Game, file domain.DeployPath, srcPath, dstPath string) error {
	if content, ok := i.placing.content(file); ok {
		err := writeOverriddenCopy(deployRootDir(game, file), file.Rel, content)
		if err == nil {
			return nil
		}
		i.placing.forget(file)
		i.noteHeld(fmt.Sprintf("%s: the profile's override could not be placed (%v), so the mod's own file was deployed there", file, err))
	}
	return deployOver(linkerFor(i.linker, game, file), srcPath, dstPath)
}

// placedFingerprint is the fingerprint a deploy records for file, which
// place just wrote at dstPath: an overridden copy's own under every link
// method (#630) - it is a regular file even under symlink - and otherwise
// deployedFingerprint's.
//
// srcPath is the cached copy it was placed from. One the user edited (#702,
// through a symlink, before the game's link method changed) is recorded with
// the mod's own checksum, not its own: the file is then the user's, as an
// edited copy is.
func (i *Installer) placedFingerprint(file domain.DeployPath, srcPath, dstPath string) *db.FileFingerprint {
	if _, ok := i.placing.content(file); !ok {
		fp := i.deployedFingerprint(dstPath)
		if fp == nil {
			return nil
		}
		if i.placedEdits == nil {
			i.placedEdits = newEditFinder()
		}
		e, ok, err := i.placedEdits.at(srcPath)
		if err != nil {
			i.log.Warn("could not check whether a deployed file is one you edited", "path", dstPath, "err", err)
		}
		if ok && e.Sum == fp.Checksum {
			return &db.FileFingerprint{Checksum: cmp.Or(e.Was, "edited"), Size: fp.Size}
		}
		return fp
	}
	// #631: remembered, so an apply under the copy method finds the copy
	// once the override is gone without hashing every deployed file.
	i.originals.noteOverrideCopy(file)
	fp, err := fingerprintFile(dstPath)
	if err != nil {
		i.log.Warn("could not fingerprint an overridden mod file; a removal will not be able to tell it from yours", "path", dstPath, "err", err)
		return nil
	}
	return fp
}

// unplace removes file, which this Install or replace placed at dstPath
// in game, on its way back out: as removeDeployed does, an overridden copy
// being lmm's own.
func (i *Installer) unplace(game *domain.Game, file domain.DeployPath, dstPath string) error {
	_, own := i.placing.content(file)
	return removeDeployed(linkerFor(i.linker, game, file), dstPath, own)
}

// removeDeployed removes lmm's own file at dst through lnk - except that
// ownCopy, a regular file a judge found to be lmm's, is removed as the
// file it is (#630): an overridden copy where a symlink deployment's link
// was, which the symlink linker would refuse as not a link.
//
// A game-root file's linker (rootLinker) removes it through its contained
// walk, whichever case it is.
func removeDeployed(lnk linker.Linker, dst string, ownCopy bool) error {
	if rl, ok := lnk.(rootLinker); ok && ownCopy {
		return rl.removeOwnCopy(dst)
	}
	if ownCopy {
		if info, err := os.Lstat(dst); err == nil && info.Mode().IsRegular() {
			if err := os.Remove(dst); err != nil {
				return fmt.Errorf("removing file: %w", err)
			}
			return nil
		}
	}
	return lnk.Undeploy(dst)
}

// deployOver deploys srcPath at dstPath through lnk once keepOnDeploy has
// judged what is there replaceable. A link there is then lmm's own, and it
// is removed first: a linker never writes through one (#466 review D2). A
// game-root file's rootLinker replaces the entry itself, through its
// contained walk.
func deployOver(lnk linker.Linker, srcPath, dstPath string) error {
	if _, ok := lnk.(rootLinker); ok {
		return lnk.Deploy(srcPath, dstPath)
	}
	if info, err := os.Lstat(dstPath); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		if err := os.Remove(dstPath); err != nil {
			return fmt.Errorf("removing the link lmm deployed: %w", err)
		}
	}
	return lnk.Deploy(srcPath, dstPath)
}

// preserveBeforeDeploy preserves what is at dstPath before a deploy
// replaces it (#350), and reports whether the deploy may go ahead: a path
// whose unrecorded content could not be preserved is left (#466 review D4).
func (i *Installer) preserveBeforeDeploy(ctx context.Context, game *domain.Game, profileName string, file domain.DeployPath, dstPath string, mod *domain.Mod, check deployCheck) bool {
	err := i.captureOriginal(ctx, game, profileName, file, dstPath, mod)
	if err == nil {
		// #466 review F5: a file an earlier removal left as the user's is
		// now set aside, and the user was told it was kept - so say where
		// it went.
		if check.preserve && i.originals.takeKeptUser(file) {
			if _, overridden := i.placing.content(file); overridden {
				// #630 re-review: what goes there is the profile's
				// override, not the mod's version.
				i.noteHeld(fmt.Sprintf("%s is the file you changed, which lmm keeps set aside while the profile overrides it; this deploy put the profile's override there again - removing the mod, or `lmm purge`, puts yours back",
					file))
			} else {
				i.noteHeld(fmt.Sprintf("%s is the file you changed, which lmm left in place when it last removed the mod; this deploy set it aside and put the mod's version there - `lmm purge` puts yours back",
					file))
			}
		}
		return true
	}
	if check.preserve {
		i.originals.noteFailure(uncapturableOverwriteNote(file, err.Error()))
		return false
	}
	// A file lmm has a record of was never the store's to keep; the failed
	// capture of one (a record under another profile of the game) is a
	// note, as it always was.
	i.originals.noteFailure(fmt.Sprintf(
		"could not preserve %s before replacing it; it will not be restorable from a snapshot: %v", dstPath, err))
	return true
}

// foreignFile reports whether dstPath holds content lmm did not put there:
// a REGULAR file (a symlink is a deployment, lmm's or another tool's) that
// no profile of this GAME has a deployed_files row for.
//
// It is the same judgement captureOriginal makes before storing an
// original, and it is deliberately conservative in the same direction: an
// Installer with no database cannot tell, and answers false, so a
// db-less Installer behaves exactly as it always has.
//
// The ownership question is asked twice, profile first and then game-wide
// (#404): the deployed tree is GAME-GLOBAL, one directory every profile
// shares, so a file ANOTHER profile deployed is lmm's own file - not stock
// content - and a cross-profile Replace must be free to remove it. Asking
// only the profile-scoped question made "exactly one version of a mod on
// disk" true for symlink deployments and false for copy and hardlink ones:
// under those the deployed file IS regular, the acting profile has no row
// of its own for it, and the obsolete-file loop skipped the very file it
// exists to remove - leaving both versions live after a `lmm profile
// import` or a `lmm profile switch` that converges across profiles. It is
// the same "did lmm put this here at all" question #350 review minor 7
// added AnyProfileOwnsFile for and wired into captureOriginal.
//
// The widening is deliberate and bounded by the callers: each loop iterates
// ONE mod's own cache listing, so the paths reached are that mod's, and
// game-global "last writer wins" is the semantics the deployed tree already
// has. A file no profile ever deployed - the game's own content - is still
// foreign, so it is still captured rather than destroyed.
func (i *Installer) foreignFile(ctx context.Context, game *domain.Game, profileName string, relPath domain.DeployPath, dstPath string) bool {
	if i.db == nil {
		return false
	}
	info, err := os.Lstat(dstPath)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	owner, err := i.db.GetFileOwner(ctx, game.ID, profileName, relPath)
	if err != nil || owner != nil {
		return false
	}
	owned, err := i.db.AnyProfileOwnsFile(ctx, game.ID, relPath)
	return err == nil && !owned
}

// Install deploys a mod to the game directory. If DB tracking is enabled and a
// SaveDeployedFile fails, only the file that failed to track is rolled back so
// the filesystem stays consistent with the database (previously deployed+tracked
// files are left in place).
func (i *Installer) Install(ctx context.Context, game *domain.Game, mod *domain.Mod, profileName string) error {
	if i.refused != nil {
		return i.refused
	}
	// #633: the flow's heirs are read again after a deploy.
	i.heirFlowChanged(game, mod)
	if err := i.refuseStranded(ctx, game); err != nil {
		return err
	}
	// Check if mod is cached
	if !i.cache.Exists(cache.Key{GameID: game.ID, SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version, Variant: mod.Variant}) {
		return fmt.Errorf("mod not in cache: %s/%s@%s", mod.SourceID, mod.ID, mod.Version)
	}

	// Get list of files in the cached mod
	files, err := deployableFiles(i.cache, i.adapter, game, modCacheKey(game.ID, *mod), mod.ModType)
	if err != nil {
		return fmt.Errorf("resolving deployable files: %w", err)
	}
	files = onePerPath(files)
	// #636: a file the adapter places in the prefix needs the prefix.
	if err := refusePrefixItems(game, files); err != nil {
		return err
	}

	// #353/#413: the adapter's copy-once members are seeded BEFORE anything
	// is linked, and they are not in `files` at all - deployableFiles
	// already routed them out, because they are not the linker's to deploy.
	// They take no deployed_files row and no rollback slot deliberately:
	// once one is on disk it is the user's file, and the two things that
	// make a file lmm's own are exactly the two things a hand-edited config
	// must not be subject to.
	//
	// First rather than interleaved (where #358's BepInEx version sat), so
	// a seeding failure aborts with NOTHING deployed rather than with a
	// partial deployment to roll back. The install still fails, which is
	// the semantics that matters: a mod whose defaults could not be written
	// is not installed.
	others, err := i.otherGamesFor(ctx, game)
	if err != nil {
		return err
	}
	if err := seedCopyOnceFiles(i.cache, i.adapter, game, modCacheKey(game.ID, *mod), &seedBaseline{ctx: ctx, b: i.baselines(), mod: mod}); err != nil {
		return err
	}

	var deployed []domain.DeployPath
	i.lastSkipped = 0
	i.placing = i.overridesFor(game, profileName)
	i.placedEdits = newEditFinder()
	for _, item := range files {
		file := item.path
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		srcPath := i.cache.GetFilePath(cache.Key{GameID: game.ID, SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version, Variant: mod.Variant}, item.member)
		dstPath := deployTarget(game, file)

		// #445 gate 2, G2-1: another game's file is never replaced. The
		// profile still records the path - it is where its mod's file
		// goes - so its own purge keeps the file for that game, and a purge
		// of that game's keeps it for this one.
		if held, ok := heldElsewhere(others, file, dstPath); ok {
			i.noteHeld(held.overwriteNote())
			i.lastSkipped++
			i.baselines().recordedWithout(ctx, game, mod, file, dstPath)
			if i.db != nil {
				if err := i.recordDeployed(ctx, game, profileName, file, mod, i.heldFingerprint(ctx, others, file, dstPath)); err != nil {
					return fmt.Errorf("tracking deployed file %s: %w", file, err)
				}
			}
			continue
		}
		// #466: nor the user's.
		check := i.keepOnDeploy(ctx, i.judgeFor(game, profileName, others, nil), file, dstPath, mod)
		if check.keep {
			i.lastSkipped++
			i.baselines().recordedWithout(ctx, game, mod, file, dstPath)
			if check.restore != nil {
				if err := i.recordDeployed(ctx, game, profileName, file, mod, check.restore.Fingerprint); err != nil {
					return fmt.Errorf("tracking deployed file %s: %w", file, err)
				}
			}
			continue
		}

		// #350: preserve whatever is there before the deploy replaces it.
		if !i.preserveBeforeDeploy(ctx, game, profileName, file, dstPath, mod, check) {
			i.lastSkipped++
			continue
		}

		if err := i.placeBaselined(ctx, game, mod, file, srcPath, dstPath); err != nil {
			rollbackErr := i.rollbackDeploy(game, deployed)
			// A rolled-back install must leave no hole either: every file
			// it removed on the way out gets its original back, including
			// the one whose deploy just failed (capture ran before it).
			i.restoreReplacedOriginals(game, append(append([]domain.DeployPath(nil), deployed...), file))
			if i.db != nil {
				_ = i.db.DeleteDeployedFiles(ctx, game.ID, profileName, mod.SourceID, mod.ID)
			}
			if rollbackErr != nil {
				return &domain.DeployError{Op: fmt.Sprintf("deploying %s", file), Primary: err, Rollback: rollbackErr}
			}
			return fmt.Errorf("deploying %s: %w", file, err)
		}
		deployed = append(deployed, file)
		if i.afterLink != nil {
			i.afterLink(file.String())
		}

		// Track file ownership in database (for conflict detection)
		if i.db != nil {
			if err := i.recordDeployed(ctx, game, profileName, file, mod, i.placedFingerprint(file, srcPath, dstPath)); err != nil {
				// Roll back only the file that failed to track; leave previously
				// deployed+tracked files and DB records intact.
				rollbackErr := i.rollbackDeploy(game, []domain.DeployPath{file})
				i.restoreReplacedOriginals(game, []domain.DeployPath{file})
				if rollbackErr != nil {
					return &domain.DeployError{Op: fmt.Sprintf("tracking deployed file %s", file), Primary: err, Rollback: rollbackErr}
				}
				return fmt.Errorf("tracking deployed file %s: %w", file, err)
			}
		}
	}

	return nil
}

// Replace swaps an existing deployment with a new cached version and restores
// the old files if the replacement fails.
func (i *Installer) Replace(ctx context.Context, game *domain.Game, oldMod, newMod *domain.Mod, profileName string) error {
	return i.replaceWithCaches(ctx, game, i.cache, i.cache, oldMod, newMod, profileName, nil, nil)
}

// ReplaceForUpdate is Replace carrying the update path's file-ID transition:
// the mod's installed file IDs BEFORE the update (oldFileIDs) and the full
// set being installed by it (newFileIDs - ApplyUpdate's downloadedFileIDs,
// exactly what it records to the DB row and profile ref). They matter only in
// the degenerate same-version shape - a file-only update whose version string
// does not change shares ONE version-keyed cache directory between the old
// and new files, so the plain union replace could never undeploy a departing
// file's members (#144 item 4). ApplyRollback wires the same transition
// reversed - current FileIDs -> PreviousFileIDs - so a same-version rollback
// narrows identically instead of deploying the union (#150). See
// resolveSharedDirUpdate for the exact
// ownership rules; on a normal different-version update (distinct cache dirs)
// this behaves exactly like Replace.
func (i *Installer) ReplaceForUpdate(ctx context.Context, game *domain.Game, oldMod, newMod *domain.Mod, profileName string, oldFileIDs, newFileIDs []string) error {
	return i.replaceWithCaches(ctx, game, i.cache, i.cache, oldMod, newMod, profileName, oldFileIDs, newFileIDs)
}

// ReplaceWithCaches swaps an existing deployment using explicit old and new caches.
func (i *Installer) ReplaceWithCaches(ctx context.Context, game *domain.Game, oldCache, newCache *cache.Cache, oldMod, newMod *domain.Mod, profileName string) error {
	return i.replaceWithCaches(ctx, game, oldCache, newCache, oldMod, newMod, profileName, nil, nil)
}

// ReplaceWithOldCache swaps an existing deployment using an alternate cache
// snapshot for the old version.
func (i *Installer) ReplaceWithOldCache(ctx context.Context, game *domain.Game, oldCache *cache.Cache, oldMod, newMod *domain.Mod, profileName string) error {
	return i.replaceWithCaches(ctx, game, oldCache, i.cache, oldMod, newMod, profileName, nil, nil)
}

// ReplaceWithMissingOldCache keeps recorded old paths until the repaired
// install is committed. The absent cache cannot restore a removed path if
// deployment or the subsequent installed-row write fails.
func (i *Installer) ReplaceWithMissingOldCache(ctx context.Context, game *domain.Game, oldCache *cache.Cache, oldMod, newMod *domain.Mod, profileName string) error {
	return i.replace(ctx, game, oldCache, i.cache, oldMod, newMod, profileName, nil, nil, true)
}

func (i *Installer) replaceWithCaches(ctx context.Context, game *domain.Game, oldCache, newCache *cache.Cache, oldMod, newMod *domain.Mod, profileName string, oldFileIDs, newFileIDs []string) error {
	return i.replace(ctx, game, oldCache, newCache, oldMod, newMod, profileName, oldFileIDs, newFileIDs, false)
}

func (i *Installer) replace(ctx context.Context, game *domain.Game, oldCache, newCache *cache.Cache, oldMod, newMod *domain.Mod, profileName string, oldFileIDs, newFileIDs []string, missingOldCache bool) error {
	if i.refused != nil {
		return i.refused
	}
	// #633: the flow's heirs are read again after a deploy.
	i.heirFlowChanged(game, oldMod, newMod)
	if err := i.refuseStranded(ctx, game); err != nil {
		return err
	}
	if !oldCache.Exists(cache.Key{GameID: game.ID, SourceID: oldMod.SourceID, ModID: oldMod.ID, Version: oldMod.Version, Variant: oldMod.Variant}) {
		return fmt.Errorf("old mod not in cache: %s/%s@%s", oldMod.SourceID, oldMod.ID, oldMod.Version)
	}
	if !newCache.Exists(cache.Key{GameID: game.ID, SourceID: newMod.SourceID, ModID: newMod.ID, Version: newMod.Version, Variant: newMod.Variant}) {
		return fmt.Errorf("new mod not in cache: %s/%s@%s", newMod.SourceID, newMod.ID, newMod.Version)
	}

	others, err := i.otherGamesFor(ctx, game)
	if err != nil {
		return err
	}
	i.placing = i.overridesFor(game, profileName)
	i.placedEdits = newEditFinder()
	oldListing, err := oldCache.ListFiles(cache.Key{GameID: game.ID, SourceID: oldMod.SourceID, ModID: oldMod.ID, Version: oldMod.Version, Variant: oldMod.Variant})
	if err != nil {
		return fmt.Errorf("listing old cached files: %w", err)
	}
	// #629: the old entry's members as the deployed files they become, and
	// where the old deployment's records put any of them under another
	// path (withRecordedRoots) - so the obsolete-file loop removes that
	// copy instead of the record going and the file staying.
	oldFiles := i.withRecordedRoots(ctx, game, oldMod, profileName, deployItems(i.adapter, game, oldMod.ModType, oldListing))
	newFiles, err := deployableFiles(newCache, i.adapter, game, modCacheKey(game.ID, *newMod), newMod.ModType)
	if err != nil {
		return fmt.Errorf("resolving deployable new-side files: %w", err)
	}
	// #636: neither side's prefix files are touched without the prefix.
	if err := refusePrefixItems(game, newFiles); err != nil {
		return err
	}
	if err := i.refusePrefixRecorded(ctx, game, oldMod, profileName); err != nil {
		return err
	}

	// #702: a file the user edited through lmm's link lives in the old
	// entry, which this replace takes the game's links off: it becomes a
	// file of its own first, which the loops below leave as the user's. An
	// entry replaced by itself keeps the edit, and its link.
	if !i.editsStay {
		if err := i.keepLinkedEdits(ctx, game, profileName, oldMod, oldCache.ModPath(modCacheKey(game.ID, *oldMod)),
			inOrLike(game, newCache, modCacheKey(game.ID, *newMod))); err != nil {
			return err
		}
	}

	// #144 item 4: in the degenerate same-version shape (old and new resolve
	// to ONE cache dir, so both listings are the same union), the deploy set
	// narrows to the members the mod's CURRENT file IDs own - every other
	// listed member is excluded from the NEW side, so the obsolete-file loop
	// below undeploys it like any other old-only file (Undeploy tolerates an
	// already-absent path) and the deploy/DB loops never touch it. Rollback
	// likewise narrows to what the OLD side's IDs actually owned. A false ok
	// (distinct dirs, no departing ID, or incomplete provenance) leaves the
	// historical union behavior byte-for-byte intact.
	newCurrent, oldDeployed, provenanceOK := resolveSharedDirUpdate(game.ID, oldCache, newCache, oldMod, newMod, oldFileIDs, newFileIDs, membersOf(newFiles))

	// oldRestorable starts as the old side's deployable set (deploy-direction,
	// #210), not the raw oldFiles union: a rollback restores the pre-replace
	// DEPLOYMENT, which is whatever deployableFiles resolved for the old
	// entry, never the union. An old-side mixed entry (recorded markers plus
	// a retained source plus an unclaimed stale file) never deploys the stale
	// file in the first place, so a mid-replace failure must not link it
	// fresh either - using oldFiles here would resurrect it through this
	// error path even though the #210 narrowing kept it off disk on every
	// success path.
	oldRestorable, err := deployableFiles(oldCache, i.adapter, game, modCacheKey(game.ID, *oldMod), oldMod.ModType)
	if err != nil {
		return fmt.Errorf("resolving deployable old-side files: %w", err)
	}
	if provenanceOK {
		kept := make([]deployItem, 0, len(newFiles))
		for _, file := range newFiles {
			if newCurrent[file.member] {
				kept = append(kept, file)
			}
		}
		newFiles = kept

		kept = make([]deployItem, 0, len(oldFiles))
		for _, file := range oldFiles {
			if oldDeployed[file.member] {
				kept = append(kept, file)
			}
		}
		oldRestorable = kept
	}
	// #704: after the narrowing, which goes by member.
	oldFiles, newFiles, oldRestorable = onePerPath(oldFiles), onePerPath(newFiles), onePerPath(oldRestorable)

	// oldSet drives every restore decision: only members the OLD deployment
	// actually owned may be put back by a rollback. Without provenance it is
	// the full old listing, preserving the historical behavior exactly.
	// It maps each path to the old item, whose member a restore deploys.
	oldSet := make(map[domain.DeployPath]deployItem, len(oldRestorable))
	for _, file := range oldRestorable {
		oldSet[file.path] = file
	}
	newSet := make(map[domain.DeployPath]bool, len(newFiles))
	for _, file := range newFiles {
		newSet[file.path] = true
	}

	// #466 review D9: the old deployment's records exactly as they are, so
	// a failure below puts them back as they were - fingerprints and all -
	// and so a path this replace leaves as the user's keeps its record.
	var oldRecords map[domain.DeployPath]db.DeployedFileRecord
	if i.db != nil {
		records, err := i.db.DeployedFileRecordsForMod(ctx, game.ID, profileName, oldMod.SourceID, oldMod.ID)
		if err != nil {
			return fmt.Errorf("reading file tracking: %w", err)
		}
		oldRecords = make(map[domain.DeployPath]db.DeployedFileRecord, len(records))
		for _, rec := range records {
			oldRecords[rec.Path] = rec
		}
	}
	// keepRecords is the old-side paths whose records stay exactly as they
	// are: a file this replace could not judge (#466 review D3).
	keepRecords := make(map[domain.DeployPath]bool)
	if missingOldCache {
		// The old cache listing is empty, but its deployed-file ledger is
		// still live. Keep every old-only row through the fallible replace
		// and installed-row write. Reconcile it only after both succeed.
		for file := range oldRecords {
			if !newSet[file] {
				keepRecords[file] = true
			}
		}
	}

	// #700: a file deployed where the mod's files went before its game's
	// adapter changed is there, by its record, and not where the old version
	// would put it now. A rollback puts it back there and nowhere else.
	unrecorded := make(map[string][]domain.DeployPath)
	for path, item := range oldSet {
		if _, ok := oldRecords[path]; !ok {
			unrecorded[item.member] = append(unrecorded[item.member], path)
		}
	}
	for _, item := range oldFiles {
		if _, ok := oldRecords[item.path]; !ok {
			continue
		}
		if _, known := oldSet[item.path]; known {
			continue
		}
		item = item.restorable()
		for _, path := range unrecorded[item.member] {
			delete(oldSet, path)
		}
		// Not one the user took out, nor one the cache no longer has.
		if _, err := os.Lstat(deployTarget(game, item.path)); err != nil {
			continue
		}
		if _, err := os.Stat(oldCache.GetFilePath(modCacheKey(game.ID, *oldMod), item.member)); err != nil {
			continue
		}
		oldSet[item.path] = item
	}

	var removedOld []deployItem
	for _, item := range oldFiles {
		file := item.path
		if newSet[file] {
			continue
		}
		dstPath := deployTarget(game, file)
		// #413: a copy-once member the OLD version shipped stays exactly
		// where it is. It is the user's file, and the new version's own
		// default is seeded above only if nothing is there.
		if i.notLinkerOwned(game, item.member) {
			continue
		}
		// #632: nor a path another mod of the profile now holds - its
		// file is there, over whatever original this mod displaced.
		if i.anotherModHolds(ctx, game, oldMod, profileName, file) {
			continue
		}
		// #350 / review finding 4: this loop iterates the OLD entry's RAW
		// ListFiles union, not its deployable set, so a member lmm never
		// deployed is visited here - the #210 narrowing case, and the
		// stale-unclaimed-member case. Under copy or hardlink Undeploy
		// removes whatever is at the path, which for such a member is the
		// game's own content. Same guard, same reason, as Uninstall's:
		// leave a regular file with no deployed_files row alone. Nothing
		// is captured, because nothing is being replaced - the file stays
		// exactly where it is.
		if i.foreignFile(ctx, game, profileName, file, dstPath) {
			i.log.Debug("leaving a file this update does not own where it is", "path", dstPath)
			continue
		}
		// #466: nor the user's - asked before whether another game
		// records it, so a changed file is reported as the user's (review
		// D5).
		rc := i.keepOnRemoval(ctx, i.judgeFor(game, profileName, others, &cachedMod{cache: oldCache, game: game, mod: oldMod, method: i.linker.Method()}), file, dstPath)
		if rc.keep {
			i.reportHeld(oldMod, rc.held)
			if rc.keepRecord {
				keepRecords[file] = true
			}
			continue
		}
		// #445 gate 2, G2-1: nor one another game records.
		if held, ok := heldElsewhere(others, file, dstPath); ok {
			i.noteHeld(held.removalNote())
			continue
		}
		if err := removeDeployed(linkerFor(i.linker, game, file), dstPath, rc.ownCopy); err != nil {
			if rollbackErr := i.restoreOldFiles(oldCache, game, oldMod, removedOld, nil, oldSet); rollbackErr != nil {
				return &domain.DeployError{Op: fmt.Sprintf("removing obsolete file %s", file), Primary: err, Rollback: rollbackErr}
			}
			return fmt.Errorf("removing obsolete file %s: %w", file, err)
		}
		if rc.unverified {
			i.noteUnverified(file, rc.legacy)
		}
		removedOld = append(removedOld, item)
	}

	// #353/#413: the new version's copy-once defaults, seeded before
	// anything is linked. They are not part of the replacement and never
	// were: the old version's copy stays exactly where it is (the
	// obsolete-file loop above skips it - a regular file with no
	// deployed_files row, which foreignFile answers for), and copyOnce
	// never overwrites the user's edit with a new version's default.
	if err := seedCopyOnceFiles(newCache, i.adapter, game, modCacheKey(game.ID, *newMod), &seedBaseline{ctx: ctx, b: i.baselines(), mod: newMod}); err != nil {
		if rollbackErr := i.restoreOldFiles(oldCache, game, oldMod, removedOld, nil, oldSet); rollbackErr != nil {
			return &domain.DeployError{Op: "seeding adapter files", Primary: err, Rollback: rollbackErr}
		}
		return err
	}

	var replacedOrAdded []domain.DeployPath
	// What the DB loop below records for each new-side path: the
	// fingerprint of the file this loop wrote, or - for a path it left as
	// the user's (#466) - the record that path is kept under, or no record
	// at all (skipped).
	fingerprints := make(map[domain.DeployPath]*db.FileFingerprint)
	kept := make(map[domain.DeployPath]*db.DeployedFileState)
	skipped := make(map[domain.DeployPath]bool)
	newJudge := i.judgeFor(game, profileName, others, nil)
	for _, item := range newFiles {
		file := item.path
		select {
		case <-ctx.Done():
			if rollbackErr := i.restoreOldFiles(oldCache, game, oldMod, removedOld, replacedOrAdded, oldSet); rollbackErr != nil {
				return &domain.DeployError{Primary: ctx.Err(), Rollback: rollbackErr}
			}
			return ctx.Err()
		default:
		}

		srcPath := newCache.GetFilePath(cache.Key{GameID: game.ID, SourceID: newMod.SourceID, ModID: newMod.ID, Version: newMod.Version, Variant: newMod.Variant}, item.member)
		dstPath := deployTarget(game, file)
		// #445 gate 2, G2-1: another game's file is never replaced; the
		// path is still recorded for the new version below, as Install
		// records it.
		if held, ok := heldElsewhere(others, file, dstPath); ok {
			i.noteHeld(held.overwriteNote())
			fingerprints[file] = i.heldFingerprint(ctx, others, file, dstPath)
			i.baselines().recordedWithout(ctx, game, newMod, file, dstPath)
			continue
		}
		// #466: nor the user's.
		check := i.keepOnDeploy(ctx, newJudge, file, dstPath, newMod)
		if check.keep {
			i.baselines().recordedWithout(ctx, game, newMod, file, dstPath)
			if check.restore != nil {
				kept[file] = check.restore
			} else {
				skipped[file] = true
			}
			continue
		}
		// #350: a replace can also land on a file lmm does not own - a
		// new version whose file list grew into stock content - so the
		// original is preserved here before the new file goes over it.
		// The obsolete-file loop above needs no capture of its own: since
		// review finding 4 it SKIPS a path lmm does not own rather than
		// removing it, and restoreOldFiles only ever puts lmm's own files
		// back. What that loop DOES need is the release, which is at the
		// end of this function - see the comment there.
		if !i.preserveBeforeDeploy(ctx, game, profileName, file, dstPath, newMod, check) {
			skipped[file] = true
			continue
		}
		if err := i.placeBaselined(ctx, game, newMod, file, srcPath, dstPath); err != nil {
			cleanupErr := i.unplace(game, file, dstPath)
			rollbackFiles := append(append([]domain.DeployPath(nil), replacedOrAdded...), file)
			rollbackErr := i.restoreOldFiles(oldCache, game, oldMod, removedOld, rollbackFiles, oldSet)
			if cleanupErr != nil || rollbackErr != nil {
				return &domain.DeployError{Op: fmt.Sprintf("deploying %s", file), Primary: err, Cleanup: cleanupErr, Rollback: rollbackErr}
			}
			return fmt.Errorf("deploying %s: %w", file, err)
		}
		replacedOrAdded = append(replacedOrAdded, file)
		fingerprints[file] = i.placedFingerprint(file, srcPath, dstPath)
		if i.afterLink != nil {
			i.afterLink(file.String())
		}
	}

	if i.db != nil {
		restoreOldRecords := func() {
			_ = i.db.DeleteDeployedFiles(ctx, game.ID, profileName, newMod.SourceID, newMod.ID)
			for _, rec := range oldRecords {
				_ = i.db.RecordDeployedFile(ctx, rec)
			}
		}
		if err := i.db.DeleteDeployedFiles(ctx, game.ID, profileName, oldMod.SourceID, oldMod.ID); err != nil {
			if rollbackErr := i.restoreOldFiles(oldCache, game, oldMod, removedOld, replacedOrAdded, oldSet); rollbackErr != nil {
				return &domain.DeployError{Op: "resetting file tracking", Primary: err, Rollback: rollbackErr}
			}
			return fmt.Errorf("resetting file tracking: %w", err)
		}
		// What is written: each new-side path this replace deployed or
		// kept with a fingerprinted record; each path it left with no
		// record to write (#466 review F6) or could not judge keeps its old
		// record exactly as it was, under the new mod.
		var records []db.DeployedFileRecord
		written := make(map[domain.DeployPath]bool)
		for _, item := range newFiles {
			file := item.path
			rec := db.DeployedFileRecord{
				GameID: game.ID, Profile: profileName, Path: file,
				SourceID: newMod.SourceID, ModID: newMod.ID,
				ModPath: recordRoot(game), Fingerprint: fingerprints[file],
			}
			if restore := kept[file]; restore != nil {
				rec.Fingerprint = restore.Fingerprint
			} else if skipped[file] {
				old, ok := oldRecords[file]
				if !ok {
					continue
				}
				rec.ModPath, rec.Fingerprint = old.ModPath, old.Fingerprint
			}
			records = append(records, rec)
			written[file] = true
		}
		for file := range keepRecords {
			if old, ok := oldRecords[file]; ok && !written[file] {
				records = append(records, old)
			}
		}
		for _, rec := range records {
			if err := i.db.RecordDeployedFile(ctx, rec); err != nil {
				file := rec.Path
				restoreOldRecords()
				if rollbackErr := i.restoreOldFiles(oldCache, game, oldMod, removedOld, replacedOrAdded, oldSet); rollbackErr != nil {
					return &domain.DeployError{Op: fmt.Sprintf("tracking deployed file %s", file), Primary: err, Rollback: rollbackErr}
				}
				return fmt.Errorf("tracking deployed file %s: %w", file, err)
			}
		}
		for _, file := range replacedOrAdded {
			if _, overridden := i.placing.content(file); overridden {
				shareOverrideCopyRecord(ctx, i.db, i.log, game, profileName, file, fingerprints[file])
			}
		}
	}

	// #350 re-review finding N1 - ruling (a) for the obsolete-file loop.
	// That loop removed lmm's OWN files (a member the new side no longer
	// ships), which is exactly the removal ruling (a) covers: whatever each
	// of them replaced goes back, so `lmm update` and `lmm update rollback`
	// stop leaving the hole every other removal path has stopped leaving.
	//
	// Deliberately HERE rather than inside the loop, because this function -
	// unlike Uninstall and Install's rollbacks - can still fail after the
	// removal: every error path above replays removedOld through
	// restoreOldFiles, which would deploy the old mod's file back OVER a
	// just-restored original whose manifest row had already been dropped,
	// leaving lmm with no record and the user with the wrong bytes. Past the
	// last failure point there is nothing left to roll back, and "the row
	// goes once the original is back in place" stays true. A failed put-back
	// is reported on the always-on channel and keeps its row, so
	// `lmm snapshot restore` can still do it (restoreReplacedOriginal).
	//
	// #633: a path the next mod in load order ships passes to that mod
	// instead, here for the same reason - nothing can roll it back now.
	ho := i.newHandOff(oldMod, nil, game)
	for _, item := range removedOld {
		dstPath := deployTarget(game, item.path)
		if i.handOffPath(ctx, game, profileName, ho, others, item.path, dstPath) {
			continue
		}
		i.restoreReplacedOriginal(item.path, dstPath)
	}
	// #697: a file the new side has elsewhere, or not at all, may have been
	// the last in its folder. Pruned as Uninstall prunes, and here because
	// only now is it settled what stays: the new files, a restored original
	// and a handed-on path each keep their folder.
	cleanupRemoved(ctx, i.db, i.log, game, i.adapter, pathsOf(removedOld))

	return nil
}

// ReconcileMissingCacheDepartures removes old-only paths after a repaired
// reinstall has committed its deployed and installed rows. An unresolved
// path keeps its ledger row so a later purge can judge it again.
func (i *Installer) ReconcileMissingCacheDepartures(ctx context.Context, game *domain.Game, profileName string, oldOnlyRecords []db.DeployedFileRecord) error {
	if game.PrefixRoot == nil {
		for _, rec := range oldOnlyRecords {
			if rec.Path.IsPrefix() {
				return &PrefixUnresolvedError{GameID: game.ID, Problem: "the files lmm deployed there cannot be found until it is"}
			}
		}
	}
	others, err := i.otherGamesFor(ctx, game)
	if err != nil {
		return err
	}
	judge := i.judgeFor(game, profileName, others, nil)
	var errs []error
	var removed []domain.DeployPath
	for _, rec := range oldOnlyRecords {
		file := rec.Path
		if !underCurrentRoot(game, rec.ModPath) {
			continue
		}
		if !filepath.IsLocal(filepath.FromSlash(file.Rel)) {
			errs = append(errs, fmt.Errorf("unsafe deployed-file record %q", file))
			continue
		}
		if i.notLinkerOwned(game, file.Rel) {
			continue
		}
		dst := deployTarget(game, file)
		if _, held := heldElsewhere(others, file, dst); held {
			continue
		}
		states, err := currentStates(ctx, i.db, game, file)
		if err != nil {
			errs = append(errs, fmt.Errorf("reading owners of %s: %w", file, err))
			continue
		}
		shared := false
		for _, state := range states {
			if state.Profile != profileName {
				shared = true
				break
			}
		}
		if shared {
			continue
		}
		j := judge.judge(ctx, file, dst)
		if j.verdict != deployedOurs && j.verdict != deployedGone {
			continue
		}
		if err := removeDeployed(linkerFor(i.linker, game, file), dst, j.verdict == deployedOurs && j.regular); err != nil {
			errs = append(errs, fmt.Errorf("removing obsolete file %s: %w", file, err))
			continue
		}
		removed = append(removed, file)
		if err := i.db.DeleteDeployedFile(ctx, game.ID, profileName, file); err != nil {
			errs = append(errs, fmt.Errorf("clearing obsolete file record %s: %w", file, err))
			continue
		}
		i.restoreReplacedOriginal(file, dst)
	}
	cleanupRemoved(ctx, i.db, i.log, game, i.adapter, removed) // #697
	return errors.Join(errs...)
}

// resolveSharedDirUpdate resolves member ownership for a same-version
// file-only update whose old and new cache keys share ONE version directory
// (#144 item 4). It returns ok=false - meaning "fall back to today's union
// behavior exactly" - unless EVERY condition for positive provenance holds:
//
//   - both ID sets are known, the transition actually CHANGES the installed
//     ID set (set(oldFileIDs) != set(newFileIDs) - a symmetric predicate, so
//     the forward call and its swapped-transition compensation call always
//     answer the same way; asking only "does an old ID depart?" diverges on
//     pure-removal/pure-addition transitions and made a compensated failure
//     union-deploy a stale generation's never-deployed member), and the old
//     and new keys resolve to the same version directory (distinct dirs are
//     already handled by the obsolete-file loop),
//   - every ID in oldFileIDs and newFileIDs has a completion marker with a
//     RECORDED member manifest (a legacy bare marker - any pre-manifest
//     cache entry - makes what that file contributed, or what it still
//     needs, unknowable),
//   - every file in the shared directory's listing is attributed by at least
//     one recorded manifest, stale markers included (unattributed content
//     proves an unmanifested contributor exists, e.g. an entry populated
//     directly by `lmm import`).
//
// unionFiles is the caller's deploy-direction set (deployableFiles' output,
// #210), not always the raw ListFiles union: when that resolver narrowed to
// recorded members, every entry here is attributed by construction, since
// resolveSharedDirUpdate independently requires all-recorded provenance too;
// when it fell back to the full union, the attribution check below behaves
// exactly as before.
//
// The ownership rule: the DEPLOY set is exactly the members attributed to the
// mod's current (new-side) file IDs - newCurrent. Every other listed member
// is undeployed, its provenance being its own manifest: that covers both the
// departing IDs of THIS update and stale members left by earlier same-version
// updates, whose markers remain in the shared dir after their IDs left the
// installed set. Those stale markers are deliberately NOT survivors - a
// survivor is an ID the mod still installs, never "any marker present" -
// otherwise chained same-version updates would resurrect the members the
// previous update correctly removed. oldDeployed (the members attributed to
// the old-side IDs) is what a rollback may restore: the pre-replace
// deployment, not the union.
//
// The fallback is deliberately silent - pre-manifest caches are the norm for
// existing installs, and they must not produce a warning storm; they simply
// keep the historical union behavior. Never guess, never undeploy without
// positive provenance.
func resolveSharedDirUpdate(gameID string, oldCache, newCache *cache.Cache, oldMod, newMod *domain.Mod, oldFileIDs, newFileIDs, unionFiles []string) (newCurrent, oldDeployed map[string]bool, ok bool) {
	if len(oldFileIDs) == 0 || len(newFileIDs) == 0 {
		return nil, nil, false
	}
	newIDs := make(map[string]bool, len(newFileIDs))
	for _, id := range newFileIDs {
		newIDs[id] = true
	}
	oldIDs := make(map[string]bool, len(oldFileIDs))
	for _, id := range oldFileIDs {
		oldIDs[id] = true
	}
	sameIDSet := len(oldIDs) == len(newIDs)
	if sameIDSet {
		for id := range oldIDs {
			if !newIDs[id] {
				sameIDSet = false
				break
			}
		}
	}
	if sameIDSet {
		return nil, nil, false
	}
	oldDir := oldCache.ModPath(cache.Key{GameID: gameID, SourceID: oldMod.SourceID, ModID: oldMod.ID, Version: oldMod.Version, Variant: oldMod.Variant})
	newDir := newCache.ModPath(cache.Key{GameID: gameID, SourceID: newMod.SourceID, ModID: newMod.ID, Version: newMod.Version, Variant: newMod.Variant})
	if filepath.Clean(oldDir) != filepath.Clean(newDir) {
		return nil, nil, false
	}

	manifests, err := newCache.FileManifests(cache.Key{GameID: gameID, SourceID: newMod.SourceID, ModID: newMod.ID, Version: newMod.Version, Variant: newMod.Variant})
	if err != nil {
		return nil, nil, false // unreadable bookkeeping is absent bookkeeping: union fallback
	}
	memberSet := func(ids []string) (map[string]bool, bool) {
		set := make(map[string]bool)
		for _, id := range ids {
			m, present := manifests[id]
			if !present || !m.Recorded {
				return nil, false
			}
			for _, member := range m.Members {
				set[member] = true
			}
		}
		return set, true
	}
	newCurrent, ok = memberSet(newFileIDs)
	if !ok {
		return nil, nil, false
	}
	oldDeployed, ok = memberSet(oldFileIDs)
	if !ok {
		return nil, nil, false
	}

	attributed := make(map[string]bool)
	for _, m := range manifests {
		if !m.Recorded {
			continue // a bare STALE marker attributes nothing; old/new-side bareness already failed above
		}
		for _, member := range m.Members {
			attributed[member] = true
		}
	}
	for _, file := range unionFiles {
		if !attributed[file] {
			return nil, nil, false
		}
	}
	return newCurrent, oldDeployed, true
}

func (i *Installer) restoreOldFiles(oldCache *cache.Cache, game *domain.Game, oldMod *domain.Mod, removedOld []deployItem, replacedOrAdded []domain.DeployPath, oldSet map[domain.DeployPath]deployItem) error {
	var errs []error

	for j := len(replacedOrAdded) - 1; j >= 0; j-- {
		file := replacedOrAdded[j]
		dstPath := deployTarget(game, file)
		if old, ok := oldSet[file]; ok {
			srcPath := oldCache.GetFilePath(cache.Key{GameID: game.ID, SourceID: oldMod.SourceID, ModID: oldMod.ID, Version: oldMod.Version, Variant: oldMod.Variant}, old.member)
			if err := i.restorePlaced(game, file, srcPath, dstPath); err != nil {
				errs = append(errs, fmt.Errorf("restoring %s: %w", file, err))
			}
			continue
		}
		if err := i.unplace(game, file, dstPath); err != nil {
			errs = append(errs, fmt.Errorf("removing %s: %w", file, err))
			continue
		}
		// #369, ruling (a) in the failure direction. This file is NEW-only:
		// the replace deployed it over whatever was at the path, capturing
		// the original first (replaceWithCaches' deploy loop). Removing it
		// again is the same removal ruling (a) covers, so the original goes
		// back here - after the Undeploy and only if it succeeded, exactly
		// as Uninstall's own loop orders the pair. The oldSet branch above
		// needs no release: it puts lmm's OWN file back at that path, so
		// nothing lmm displaced there has been given up.
		i.restoreReplacedOriginal(file, dstPath)
	}

	for j := len(removedOld) - 1; j >= 0; j-- {
		file := removedOld[j].path
		// Only restore members the OLD deployment actually owned. Without
		// provenance oldSet is the full old listing and this never skips;
		// with it, a stale member routed through the obsolete loop (its
		// Undeploy was a no-op - it wasn't deployed) must not be deployed
		// by the rollback either.
		old, ok := oldSet[file]
		if !ok {
			continue
		}
		srcPath := oldCache.GetFilePath(cache.Key{GameID: game.ID, SourceID: oldMod.SourceID, ModID: oldMod.ID, Version: oldMod.Version, Variant: oldMod.Variant}, old.member)
		dstPath := deployTarget(game, file)
		if err := i.restorePlaced(game, file, srcPath, dstPath); err != nil {
			errs = append(errs, fmt.Errorf("restoring removed %s: %w", file, err))
		}
	}

	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

// restorePlaced puts the old version's file back at dstPath for a rolled
// back replace: the overridden copy for a file the profile overrides
// (#630), otherwise the linker's deployment.
func (i *Installer) restorePlaced(game *domain.Game, file domain.DeployPath, srcPath, dstPath string) error {
	if content, ok := i.placing.content(file); ok {
		return writeOverriddenCopy(deployRootDir(game, file), file.Rel, content)
	}
	return linkerFor(i.linker, game, file).Deploy(srcPath, dstPath)
}

// rollbackDeploy undeploys the given relative paths under modPath (reverse order).
// Returns the first Undeploy error encountered, if any.
// restoreReplacedOriginals is restoreReplacedOriginal over a set of
// relative paths - the rollback shape.
func (i *Installer) restoreReplacedOriginals(game *domain.Game, relativePaths []domain.DeployPath) {
	if i.originals == nil {
		return
	}
	for _, rel := range relativePaths {
		i.restoreReplacedOriginal(rel, deployTarget(game, rel))
	}
}

func (i *Installer) rollbackDeploy(game *domain.Game, relativePaths []domain.DeployPath) error {
	var firstErr error
	for j := len(relativePaths) - 1; j >= 0; j-- {
		dstPath := deployTarget(game, relativePaths[j])
		if err := i.unplace(game, relativePaths[j], dstPath); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Uninstall removes a mod from the game directory, then prunes the
// directories its own removals emptied (#415 - only those; see
// linker.CleanupEmptyDirs).
//
// A path another game records is left as it is (#445 gate 2, G2-1) and
// reported on the flow's Warnings; the profile's record of it goes, as the
// recorded-only purge's PurgeKeptOtherGame drops it.
func (i *Installer) Uninstall(ctx context.Context, game *domain.Game, mod *domain.Mod, profileName string) error {
	return i.uninstallReporting(ctx, game, mod, profileName, nil)
}

// uninstallHandingOff is Uninstall for a removal that takes mod away for
// good - an uninstall, a disable, a switch or an apply turning it off
// (#633): each shared path it takes lmm's file from passes to the next
// enabled mod of the profile, in load order, that ships it, and only a
// path no such mod ships gets its original back. incoming, when set, is
// the mod deployed right after in mod's place; the paths it ships are left
// for that deploy.
func (i *Installer) uninstallHandingOff(ctx context.Context, game *domain.Game, mod *domain.Mod, profileName string, incoming *domain.Mod) error {
	return i.uninstallReporting(ctx, game, mod, profileName, i.newHandOff(mod, incoming, game))
}

// uninstallReporting is Uninstall's body, handing paths on through ho
// (nil: none).
func (i *Installer) uninstallReporting(ctx context.Context, game *domain.Game, mod *domain.Mod, profileName string, ho *handOff) error {
	removed, held, err := i.uninstall(ctx, game, mod, profileName, ho)
	for _, h := range held {
		i.reportHeld(mod, h)
	}
	// Pruned even on failure: the paths in removed are gone either way, so
	// the directories they emptied are lmm's to tidy either way.
	cleanupRemoved(ctx, i.db, i.log, game, i.adapter, removed)
	return err
}

// uninstall is Uninstall without the prune or the report, returning the
// paths (relative to game.ModPath) it actually removed and the ones it left
// for another game. purgeMods composes it so that a whole purge prunes
// ONCE, over its whole removal set, instead of per mod - which is what its
// single trailing CleanupEmptyDirs has always been - and reports the held
// paths as its own. ho, when set, hands each removed path on (#633).
func (i *Installer) uninstall(ctx context.Context, game *domain.Game, mod *domain.Mod, profileName string, ho *handOff) ([]domain.DeployPath, []heldPath, error) {
	// #636: a mod with files recorded in an unresolved prefix is neither
	// removed there nor forgotten.
	if err := i.refusePrefixRecorded(ctx, game, mod, profileName); err != nil {
		return nil, nil, err
	}
	files, err := i.removalPaths(ctx, game, mod, profileName)
	if err != nil {
		return nil, nil, err
	}
	return i.uninstallFiles(ctx, game, mod, profileName, files, ho)
}

// uninstallMoved takes away what from's deployment of mod left in the game
// once to has deployed the mod too (#705): each file from recorded at a path
// no record of to names, because the mod's files belong somewhere else now -
// the game's adapter changed, or a folder is spelled another way. It reports
// whether there was any. from then has no deployment of mod, so every record
// it kept of one goes, as an uninstall's does; the caller marks its row.
//
// i is from's Installer, and every file is judged as an uninstall judges it:
// one the user changed stays and is reported, and an original goes back.
func (i *Installer) uninstallMoved(ctx context.Context, game *domain.Game, mod *domain.Mod, from, to string) (moved bool, err error) {
	if i.db == nil {
		return false, nil
	}
	recorded, err := i.db.GetDeployedFilesForMod(ctx, game.ID, from, mod.SourceID, mod.ID)
	if err != nil {
		return false, fmt.Errorf("reading file tracking: %w", err)
	}
	current, err := i.db.GetDeployedFilesForMod(ctx, game.ID, to, mod.SourceID, mod.ID)
	if err != nil {
		return false, fmt.Errorf("reading file tracking: %w", err)
	}
	have := make(map[domain.DeployPath]bool, len(current))
	for _, p := range current {
		have[p] = true
	}
	var left []deployItem
	for _, p := range recorded {
		if have[p] {
			continue
		}
		if _, err := os.Lstat(deployTarget(game, p)); err != nil {
			continue
		}
		owner, err := i.db.GetFileOwner(ctx, game.ID, to, p)
		if err != nil {
			return false, err
		}
		if owner == nil {
			left = append(left, recordedItem(p))
		}
	}
	if len(left) == 0 {
		return false, nil
	}
	removed, held, err := i.uninstallFiles(ctx, game, mod, from, left, nil)
	for _, h := range held {
		// Not reportHeld: to has the mod's file, so there is nothing for
		// `lmm mod restore` to put back here.
		i.noteHeld(h.removalNote())
	}
	cleanupRemoved(ctx, i.db, i.log, game, i.adapter, removed)
	return true, err
}

// uninstallFiles is uninstall for files, the paths to take away; every record
// profileName has of mod goes with them.
func (i *Installer) uninstallFiles(ctx context.Context, game *domain.Game, mod *domain.Mod, profileName string, files []deployItem, ho *handOff) ([]domain.DeployPath, []heldPath, error) {
	others, err := i.otherGamesFor(ctx, game)
	if err != nil {
		return nil, nil, err
	}
	// #451: rows recorded under another mod_path stay; only a purge knows
	// how to clear them.
	stranded, err := strandedRoots(ctx, i.db, game)
	if err != nil {
		return nil, nil, err
	}
	keepRoots := make([]string, len(stranded))
	for j, r := range stranded {
		keepRoots[j] = r.ModPath
	}

	jd := i.judgeFor(game, profileName, others, &cachedMod{cache: i.cache, game: game, mod: mod, method: i.linker.Method()})
	// keepPaths is the paths whose records stay: files this removal could
	// not judge (#466 review D3).
	var keepPaths []domain.DeployPath

	// Undeploy each file
	var removed []domain.DeployPath
	var held []heldPath
	for _, item := range files {
		file := item.path
		select {
		case <-ctx.Done():
			return removed, held, ctx.Err()
		default:
		}

		dstPath := deployTarget(game, file)

		// #350: never delete a file lmm does not own.
		//
		// This loop undeploys every path the mod's cache entry NAMES,
		// which is not the same as every path the mod actually put there.
		// The copy and hardlink linkers remove whatever is at the path, so
		// a deploy (which undeploys before it installs), a purge or an
		// ordinary uninstall would DELETE stock game content sitting where
		// one of this mod's files would go - silently, and with no way
		// back. The symlink linker refuses to remove a non-symlink, which
		// is exactly why this went unnoticed: the default link method does
		// not have the bug.
		//
		// lmm's own deployments are unaffected: a symlink is not a regular
		// file, and a copy/hardlink deployment carries a deployed_files
		// row written by the same loop that created it - under the
		// DEPLOYING profile, which is why foreignFile asks the game-wide
		// question too (#404).
		if i.foreignFile(ctx, game, profileName, file, dstPath) {
			i.log.Debug("leaving a file this mod does not own where it is", "path", dstPath)
			continue
		}
		// #466: nor the user's - a copy or hardlink whose content is no
		// longer what lmm deployed. Asked before whether another game
		// records the file, so a changed one is reported, and kept, as the
		// user's (review D5).
		rc := i.keepOnRemoval(ctx, jd, file, dstPath)
		if rc.keep {
			held = append(held, rc.held)
			if rc.keepRecord {
				keepPaths = append(keepPaths, file)
			}
			continue
		}
		// #445 gate 2, G2-1: nor one another game records.
		if h, ok := heldElsewhere(others, file, dstPath); ok {
			held = append(held, h)
			continue
		}
		// #469: a symlink deployment is never a regular file, so one at a
		// symlink profile's recorded path is the user's replacement of
		// lmm's link. It stays; its record goes with the others below.
		if i.keepReplacedLinks && i.linker.Method() == domain.LinkSymlink && !rc.ownCopy && replacedLink(dstPath) {
			i.noteHeld(fmt.Sprintf("%s was left in place: a regular file is where lmm deployed a link, so it was replaced %s", file, replacedOutside))
			continue
		}

		_, statErr := os.Lstat(dstPath)
		if err := removeDeployed(linkerFor(i.linker, game, file), dstPath, rc.ownCopy); err != nil {
			return removed, held, fmt.Errorf("undeploying %s: %w", file, err)
		}
		if rc.unverified {
			i.noteUnverified(file, rc.legacy)
		}
		removed = append(removed, file)
		if statErr == nil {
			// #689: lmm's file was there, so lmm deployed into its
			// directory before - a baseline taken there next is late.
			i.baselines().noteRemoved(game, []domain.DeployPath{file})
		}
		// #633: the next mod in load order that ships the path takes it,
		// over the original lmm keeps set aside.
		if i.handOffPath(ctx, game, profileName, ho, others, file, dstPath) {
			continue
		}
		// lmm's own file is gone; whatever it displaced goes back.
		i.restoreReplacedOriginal(file, dstPath)
	}

	// Remove file ownership records from database
	if i.db != nil {
		if err := i.db.DeleteDeployedFilesExcept(ctx, game.ID, profileName, mod.SourceID, mod.ID, keepRoots, keepPaths); err != nil {
			return removed, held, fmt.Errorf("removing file tracking: %w", err)
		}
	}

	return removed, held, nil
}

// replacedLink reports whether path holds a regular file - at a path a
// symlink deployment recorded, the user's replacement of lmm's link (#469).
// Copy and hardlink deployments are regular files themselves; telling
// theirs from the user's needs the recorded checksum #466 adds.
func replacedLink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

// removalPaths lists the paths, relative to game.ModPath, an uninstall of
// mod considers removing - the ONE list the removal loop walks and every
// removal preview (PlanUninstall, PlanPurge's merged artifact, deploy
// --purge) describes, so a dry run cannot name a file the real run leaves.
//
// It is the cache entry's full ListFiles union, not deployableFiles (#210):
// removal must cover anything that might ever have been linked, including
// stale unclaimed files a pre-fix deploy linked. Narrowing this would
// strand those links forever.
//
// An absent cache entry is not an error (#260): uninstall must stay
// idempotent when the entry is already gone - the steady state
// syncMergedPak's zero branch and purge --uninstall leave behind. The
// deployment can still be fully on disk, though (a copy/hardlink deploy
// owns real files, not links back into the cache), so the DB's tracked
// deployed paths stand in rather than orphaning them while erasing the only
// record that they were ours. Ownership rows upsert on overwrite ("new mod
// takes ownership"), so the fallback never names a path another mod has
// since claimed.
//
// Three narrowings follow. A member the adapter routes away from the
// linker is left out (notLinkerOwned), and so is a path another installed
// mod of the profile now holds (anotherModHolds, #632): the file there is
// that mod's. And when the game's adapter is refused (recordedOnly), only a
// path this profile's deployed_files rows name for the mod is kept: without
// the adapter, a listing is not proof.
func (i *Installer) removalPaths(ctx context.Context, game *domain.Game, mod *domain.Mod, profileName string) ([]deployItem, error) {
	listing, err := i.cache.ListFiles(cache.Key{GameID: game.ID, SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version, Variant: mod.Variant})
	var files []deployItem
	switch {
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("listing cached files: %w", err)
	case err != nil:
		if i.db == nil {
			break
		}
		recorded, err := i.db.GetDeployedFilesForMod(ctx, game.ID, profileName, mod.SourceID, mod.ID)
		if err != nil {
			return nil, fmt.Errorf("listing tracked deployed files: %w", err)
		}
		for _, p := range recorded {
			files = append(files, recordedItem(p))
		}
	case i.recordedOnly:
		if files, err = i.onlyRecorded(ctx, game, mod, profileName, i.withRecordedRoots(ctx, game, mod, profileName, deployItems(i.adapter, game, mod.ModType, listing))); err != nil {
			return nil, err
		}
	default:
		files = i.withRecordedRoots(ctx, game, mod, profileName, deployItems(i.adapter, game, mod.ModType, listing))
	}

	kept := files[:0:0]
	for _, file := range files {
		// #413: a member the adapter routed away from the linker was never
		// deployed as mod content, so an uninstall does not remove it.
		if i.notLinkerOwned(game, file.member) {
			continue
		}
		// #632: nor is a path another mod of the profile now holds.
		if i.anotherModHolds(ctx, game, mod, profileName, file.path) {
			continue
		}
		kept = append(kept, file)
	}
	return onePerPath(kept), nil
}

// anotherModHolds reports whether profileName's record of file, under the
// game's current mod_path, names an installed mod other than mod (#632):
// two mods ship the path, the other one's deploy took it over (the record
// upserts on overwrite), and the file there is that mod's. Removing mod
// must leave it, and must not hand back an original the other mod's file
// still stands over - a deploy undeploys each mod before it installs it, so
// the second of two mods sharing a path over a stock file used to remove
// the first one's file, put the stock file back, and then refuse to replace
// it as the user's.
//
// Only a record whose mod is still installed in the profile counts: a
// record left under a mod that is gone (one a removal could not judge,
// #466 review D3) holds the path for no one. A record that cannot be read
// answers false, the removal's behaviour before #632.
func (i *Installer) anotherModHolds(ctx context.Context, game *domain.Game, mod *domain.Mod, profileName string, file domain.DeployPath) bool {
	if i.db == nil {
		return false
	}
	states, err := currentStates(ctx, i.db, game, file)
	if err != nil {
		return false
	}
	for _, st := range statesOf(states, profileName) {
		if st.LinkMethod != nil && (st.SourceID != mod.SourceID || st.ModID != mod.ID) {
			return true
		}
	}
	return false
}

// withRecordedRoots is listed - a listing's members as the deployed files
// the adapter routes them to now - plus each deployed path profileName's
// deployed_files rows record for mod of a listed member under ANOTHER path
// (#629): the file a deploy made before the game's adapter routed it
// differently is where that deploy put it, and a removal must find it
// there. A record of a member the listing does not name adds nothing, unless
// the entry was laid out again and the file belongs elsewhere now (#697,
// movedTo) - the cache alone included, for a file the adapter no longer
// deploys - and then only when removing it loses nothing. A prefix record
// (#636) is always kept: its path is where the adapter placed a member (a
// wrapped pak's folder dropped), so it need not name one, and it is lmm's
// own record of a file it put in the user's prefix. Dropping it would forget
// the file for good. It is paired with the listed member of the same file
// name (case-insensitively), else stands for itself (recordedItem).
func (i *Installer) withRecordedRoots(ctx context.Context, game *domain.Game, mod *domain.Mod, profileName string, listed []deployItem) []deployItem {
	if i.db == nil {
		return listed
	}
	rows, err := i.db.GetDeployedFilesForMod(ctx, game.ID, profileName, mod.SourceID, mod.ID)
	if err != nil || len(rows) == 0 {
		return listed
	}
	recorded := make(map[domain.DeployPath]bool, len(rows))
	for _, r := range rows {
		recorded[r] = true
	}
	have := make(map[domain.DeployPath]bool, len(listed))
	named := make(map[string]bool, len(listed))
	// #704: the members by any spelling of their folders, for an adapter
	// that deploys by the folders on disk.
	_, spells := i.adapter.(adapter.FolderSpeller)
	anyFolder := func(member string) string {
		return strings.ToLower(filepath.ToSlash(filepath.Dir(member))) + "/" + filepath.Base(member)
	}
	folded := map[string]string{}
	byBase := make(map[string]string, len(listed))
	for _, it := range listed {
		have[it.path] = true
		named[filepath.ToSlash(it.member)] = true
		if spells {
			folded[anyFolder(it.member)] = it.member
		}
		base := strings.ToLower(filepath.Base(it.member))
		if _, dup := byBase[base]; !dup {
			byBase[base] = it.member
		}
	}
	waiting := func(it deployItem) bool {
		return !recorded[it.path] && !i.anotherModHolds(ctx, game, mod, profileName, it.path)
	}
	cached := func(member string) string { return i.cache.GetFilePath(modCacheKey(game.ID, *mod), member) }
	out := listed
	for _, r := range rows {
		if have[r] {
			continue
		}
		if r.IsPrefix() {
			item := recordedItem(r)
			if member, ok := byBase[strings.ToLower(filepath.Base(r.Rel))]; ok {
				item.member = member
			}
			out = append(out, item)
			have[r] = true
			continue
		}
		for _, member := range cachedMembersOf(game, r) {
			ok := named[filepath.ToSlash(member)]
			if !ok && spells && foldsMember(game, r, member) {
				member, ok = folded[anyFolder(member)]
			}
			if ok {
				out = append(out, deployItem{path: r, member: member})
				have[r] = true
				break
			}
		}
		if have[r] {
			continue
		}
		if to, same, _ := movedTo(r, deployTarget(game, r), listed, waiting, cached); same {
			item := recordedItem(r)
			item.now = to.member
			out = append(out, item)
			have[r] = true
		}
	}
	return out
}

// onlyRecorded keeps the entries of files that profileName's deployed_files
// rows name for mod. An Installer with no database has no proof of any.
func (i *Installer) onlyRecorded(ctx context.Context, game *domain.Game, mod *domain.Mod, profileName string, files []deployItem) ([]deployItem, error) {
	if i.db == nil {
		return nil, nil
	}
	rows, err := i.db.GetDeployedFilesForMod(ctx, game.ID, profileName, mod.SourceID, mod.ID)
	if err != nil {
		return nil, fmt.Errorf("listing tracked deployed files: %w", err)
	}
	recorded := make(map[domain.DeployPath]bool, len(rows))
	for _, r := range rows {
		recorded[r] = true
	}
	var kept []deployItem
	for _, f := range files {
		if recorded[f.path] {
			kept = append(kept, f)
		}
	}
	return kept, nil
}

// IsInstalled checks if a mod is currently deployed. Returns true only if every
// cached file is deployed (partial installs report as not installed).
func (i *Installer) IsInstalled(ctx context.Context, game *domain.Game, mod *domain.Mod) (bool, error) {
	// Check if mod is cached first
	if !i.cache.Exists(cache.Key{GameID: game.ID, SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version, Variant: mod.Variant}) {
		return false, nil
	}

	// Get list of files in the cached mod
	files, err := deployableFiles(i.cache, i.adapter, game, modCacheKey(game.ID, *mod), mod.ModType)
	if err != nil {
		return false, fmt.Errorf("resolving deployable files: %w", err)
	}

	if len(files) == 0 {
		return false, nil
	}

	// Consider installed only if all files are deployed
	for _, file := range files {
		dstPath := deployTarget(game, file.path)
		deployed, err := i.linker.IsDeployed(dstPath)
		if err != nil {
			return false, err
		}
		if !deployed {
			return false, nil
		}
	}
	return true, nil
}

// Conflict represents a file that would be overwritten by installing a mod
type Conflict struct {
	// RelativePath is relative to Root, in slash form.
	RelativePath string `json:"relative_path"`
	// Root is the game directory RelativePath is relative to: absent for
	// the mod_path, "install_path" for a game-root file (#629).
	Root            domain.DeployRoot `json:"root,omitzero"`
	CurrentSourceID string            `json:"current_source_id"`
	CurrentModID    string            `json:"current_mod_id"`
}

// GetConflicts checks if installing a mod would overwrite files from other mods.
// Returns conflicts for files owned by OTHER mods (not the mod being installed).
//
// It stays EXPORTED with no in-tree caller outside this package: Task 19
// (#291) folded ImportArchive's own conflict check inline, which removed
// its last cmd/lmm caller, production and test alike. Unlike the
// Service-primitive ratchet elsewhere in this phase, this is one method on
// an exported type - package main still legitimately holds an *Installer
// via Service.GetInstaller (see that method's own doc comment for the
// precedent: cmd/lmm's tests build fixtures through it), so unexporting
// just this method would buy nothing but a fourth shim.
func (i *Installer) GetConflicts(ctx context.Context, game *domain.Game, mod *domain.Mod, profileName string) ([]Conflict, error) {
	if i.db == nil {
		return nil, nil
	}

	return i.conflictsIn(ctx, i.cache, modCacheKey(game.ID, *mod), game, mod, profileName)
}

// conflictsIn is GetConflicts over the files of the entry k in c rather
// than mod's own entry in the installer's cache: an archive import asks it
// of the tree it has staged and not yet committed (#644).
func (i *Installer) conflictsIn(ctx context.Context, c *cache.Cache, k cache.Key, game *domain.Game, mod *domain.Mod, profileName string) ([]Conflict, error) {
	if i.db == nil {
		return nil, nil
	}
	if !c.Exists(k) {
		return nil, fmt.Errorf("mod not in cache: %s/%s@%s", mod.SourceID, mod.ID, mod.Version)
	}
	files, err := deployableFiles(c, i.adapter, game, k, mod.ModType)
	if err != nil {
		return nil, fmt.Errorf("resolving deployable files: %w", err)
	}
	return i.conflictsForPaths(ctx, game, mod, profileName, pathsOf(files))
}

// conflictsForPaths is GetConflicts' twin for a caller that already knows the
// game-dir-relative paths in question rather than owning a cache entry to
// derive them from (#314): PlanImportArchive computes an archive's file list
// from its LISTING, so it can ask the conflict question before anything has
// been ingested. Same self-filter, same wrapping - only the source of the
// path list differs.
func (i *Installer) conflictsForPaths(ctx context.Context, game *domain.Game, mod *domain.Mod, profileName string, paths []domain.DeployPath) ([]Conflict, error) {
	if i.db == nil {
		return nil, nil
	}

	dbConflicts, err := i.db.CheckFileConflicts(ctx, game.ID, profileName, paths)
	if err != nil {
		return nil, fmt.Errorf("checking conflicts: %w", err)
	}

	// Filter out conflicts with self (re-installing same mod)
	var conflicts []Conflict
	for _, c := range dbConflicts {
		if c.SourceID != mod.SourceID || c.ModID != mod.ID {
			conflicts = append(conflicts, Conflict{
				RelativePath:    relOf(c.Path),
				Root:            rootOf(c.Path),
				CurrentSourceID: c.SourceID,
				CurrentModID:    c.ModID,
			})
		}
	}
	sortConflicts(conflicts)

	return conflicts, nil
}

// sortConflicts puts a conflict list in the one order every renderer wants
// (#315, Ruling 4's determinism rule): OWNING MOD first, path second. The
// DB answers ordered by path alone, which interleaves two owners' files -
// and every renderer groups per owning mod (the CLI's "From <mod> (<id>):"
// block, `--json`'s details.conflicts), so grouping a path-ordered list
// meant iterating a map, and the group order varied run to run. Sorting
// here means the group order falls out of the slice order, once, for every
// caller and every frontend.
func sortConflicts(conflicts []Conflict) {
	sort.Slice(conflicts, func(a, b int) bool {
		x, y := conflicts[a], conflicts[b]
		if x.CurrentSourceID != y.CurrentSourceID {
			return x.CurrentSourceID < y.CurrentSourceID
		}
		if x.CurrentModID != y.CurrentModID {
			return x.CurrentModID < y.CurrentModID
		}
		if x.Root != y.Root {
			return x.Root < y.Root // mod_path files first (#629)
		}
		return x.RelativePath < y.RelativePath
	})
}

// GetDeployedFiles returns the list of files deployed for a mod
func (i *Installer) GetDeployedFiles(ctx context.Context, game *domain.Game, mod *domain.Mod) ([]string, error) {
	if !i.cache.Exists(cache.Key{GameID: game.ID, SourceID: mod.SourceID, ModID: mod.ID, Version: mod.Version, Variant: mod.Variant}) {
		return nil, nil
	}

	files, err := deployableFiles(i.cache, i.adapter, game, modCacheKey(game.ID, *mod), mod.ModType)
	if err != nil {
		return nil, fmt.Errorf("resolving deployable files: %w", err)
	}

	var deployed []string
	for _, item := range files {
		file := item.path
		dstPath := deployTarget(game, file)

		isDeployed, err := i.linker.IsDeployed(dstPath)
		if err != nil {
			i.log.Debug("checking deployed state failed", "path", dstPath, "err", err)
			continue
		}
		if isDeployed {
			deployed = append(deployed, file.String())
		}
	}

	return deployed, nil
}
