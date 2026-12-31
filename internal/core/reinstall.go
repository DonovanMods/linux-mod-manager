// Package core: reinstall.go is the reinstall flow (#689): `lmm mod
// reinstall`, `lmm mod reinstall --reset` and `lmm update --reset`, and the
// web UI's "Reinstall…", "Reset installation…" and the update
// confirmation's "Reset installation" option.
//
// A reinstall installs an installed mod's version again, from its cache
// when the cache holds it whole and by downloading it otherwise. A RESET
// installation - what mod authors call a fresh install - is a reinstall
// (or, with Update, an update) that leaves the game directory as if the
// old version had never been installed:
//
//  1. every file the mod's current install deployed is removed, through the
//     same Replace an update uses (the #633/#638 hand-off included);
//  2. the files attribution (leftovers.go) says the mod made at runtime are
//     set aside (set_aside.go) - moved, never deleted - right before that
//     Replace, after every refusal, so a refused install moves nothing;
//  3. a FOMOD installer is answered as on a first install: a mod a
//     collection installed replays the curator's recorded answers, and any
//     other asks again (*FomodChoicesRequiredError), with no preselection;
//  4. the version is installed keeping the profile entry's load-order
//     position, lock, update policy, enabled state and overrides.
//
// Save games are never touched: attribution never names one.
package core

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/source"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/db"
)

// VerbReinstall is the reinstall flow's active-profile refusal wording.
const VerbReinstall DeployVerb = "reinstall a mod in"

// reasonManagedNoReinstall refuses a reinstall of a mod another program
// manages (#684); reasonExternalNoReinstall a Steam Workshop item's.
const (
	reasonManagedNoReinstall  = "%s manages this mod's files, so lmm does not install them again - turn that off first (`lmm mod set-managed %s --unset`)"
	reasonExternalNoReinstall = "Steam keeps a Workshop item's files itself - lmm has no copy of them to install again"
)

// ReinstallPlanOptions says which reinstall PlanReinstall plans.
type ReinstallPlanOptions struct {
	// Reset resets the installation: leftovers set aside, the installer
	// answered as on a first install.
	Reset bool
	// Update installs the mod's available update rather than its installed
	// version (`lmm update --reset`). Only with Reset.
	Update bool
}

// ReinstallPlan is PlanReinstall's description of a reinstall.
type ReinstallPlan struct {
	// GameID and Profile name where the mod is installed.
	GameID  string `json:"game_id"`
	Profile string `json:"profile"`
	// Mod is the installed row.
	Mod domain.InstalledMod `json:"mod"`
	// Reset marks a reset installation.
	Reset bool `json:"reset"`
	// Version is the version installed: the installed one, or the update's.
	Version string `json:"version"`
	// Update is the update an update-and-reset installs; absent otherwise.
	Update *UpdatePlan `json:"update,omitempty"`
	// FromCache reports that the mod's cached copy is installed again, with
	// nothing downloaded.
	FromCache bool `json:"from_cache"`
	// Reacquires reports that a reset installation downloads the mod's files
	// from its source again rather than install them from its cache: lmm
	// cannot prove the cached copy pristine (#689 ruling) - no checksum
	// recorded for a file it deployed (a symlink deployment records none),
	// or a cached file that differs from it (an edit through a link, or to
	// a hard link, changes the cache too). Any deployed file whose cached
	// copy differs from the download is set aside as edited.
	Reacquires bool `json:"reacquires,omitzero"`
	// CacheUnverified is the sentence a reset installation from a cache lmm could
	// not prove pristine carries, because the files cannot be acquired again
	// (a mod imported from an archive on disk, an account the source
	// refuses downloads to, a source that is gone or does not answer): an
	// edit may come back. It names the files when lmm knows which changed.
	CacheUnverified string `json:"cache_unverified,omitempty"`
	// AsksInstaller reports that the mod's FOMOD installer is asked again,
	// as on a first install: the apply refuses with
	// *FomodChoicesRequiredError until it is answered.
	AsksInstaller bool `json:"asks_installer,omitzero"`
	// SetAside is a reset installation's leftovers: every file the apply sets
	// aside, and the sentence about files lmm cannot attribute. Absent for
	// a plain reinstall.
	SetAside *LeftoverReport `json:"set_aside,omitempty"`
	// Note is the confirmation's sentence.
	Note string `json:"note"`

	snapshot installedSnapshot
	install  *InstallPlan
	// cacheChanged is every deployed path whose cached copy lmm knows
	// differs from what it deployed; reacquireOnly the set-aside files
	// listed only because the install downloads (isEditedForReacquire) -
	// both for an Apply that falls back to the cache.
	cacheChanged  []domain.DeployPath
	reacquireOnly map[domain.DeployPath]bool
	// curator is the collection's own installer answers a reset installation of
	// a collection's mod replays (#689 review B6); nil when they could not
	// be read back, and the recorded answers are replayed.
	curator *curatorAnswers
}

// curatorAnswers are a collection's installer answers for one mod, read
// back from its recipe: as the profile's ref holds them, one installer's
// as fomod, several files' per file.
type curatorAnswers struct {
	fomod domain.FomodChoices
	files domain.FomodFiles
	// collection names the collection, for the plan's sentence.
	collection string
}

// ReinstallOptions configures ApplyReinstall.
type ReinstallOptions struct {
	// Fomod answers the FOMOD installer's questions, keyed as
	// InstallOptions.Fomod is.
	Fomod map[string]domain.FomodChoices
	// AcceptConflicts, Force, SkipHooks and SkipVerify are InstallOptions'.
	AcceptConflicts bool
	Force           bool
	SkipHooks       bool
	SkipVerify      bool
}

// ReinstallResult is what ApplyReinstall did.
type ReinstallResult struct {
	Mod  domain.ModReference `json:"mod"`
	Name string              `json:"name"`
	// FromVersion is the version installed before; Version the one
	// installed now.
	FromVersion string `json:"from_version"`
	Version     string `json:"version"`
	Reset       bool   `json:"reset"`
	FromCache   bool   `json:"from_cache"`
	// SetAside is where a reset installation put the mod's leftovers, and how
	// to put them back. Absent when it set nothing aside.
	SetAside *SetAsideSummary `json:"set_aside,omitempty"`
	// Note is the tracking sentence when lmm could not attribute every
	// leftover (LeftoverReport.Note).
	Note string `json:"note,omitempty"`
	// CacheUnverified is the plan's sentence of that name, or - when the
	// download a reset installation planned was refused or failed and it went on
	// from the cache - one saying so (#689 ruling).
	CacheUnverified string `json:"cache_unverified,omitempty"`
	// Warnings and Notes are the install's or update's.
	Warnings []string `json:"warnings,omitempty"`
	Notes    []string `json:"notes,omitempty"`
	// ReplacedFiles is each mod whose files were kept because they were
	// replaced outside lmm (#683).
	ReplacedFiles []ReplacedFiles `json:"replaced_files,omitempty"`
}

// SetAsideSummary is a set-aside as a flow's result reports it.
type SetAsideSummary struct {
	// Dir is the set-aside's folder.
	Dir string `json:"dir"`
	// Files is every file set aside.
	Files []SetAsideFile `json:"files"`
	// Restore is the command that puts them back.
	Restore string `json:"restore"`
	// Note is the whole sentence: how many, where, and the command.
	Note string `json:"note"`
}

// resetInstall carries a reset installation through the install and update
// flows: how it answers the installer, and the set-aside it makes right
// before the old files are replaced. Every method is nil-safe, so the
// flows call them unconditionally.
type resetInstall struct {
	// firstFomod answers a FOMOD installer as a first install does.
	firstFomod bool
	// setAside moves the leftovers; ran marks that it has.
	setAside func(ctx context.Context) error
	ran      bool
	// committed marks the new install in place: a failure after it keeps
	// the leftovers set aside.
	committed bool
	// curator, when set, are the answers the installer replays: the
	// collection's own (#689 review B6).
	curator *curatorAnswers
	// hook is the Service's resetInstallHook: nil in production.
	hook func(stage string) error
	// staged, set by the install once it has downloaded a same-version
	// reinstall into its cache transaction, names a deployed path's
	// cached copy before and after: the set-aside keeps a copy of each
	// the user's edit changed through a link (#689 ruling).
	staged func(p domain.DeployPath) (old, fresh string)
	// onCommit runs once the new install is in place.
	onCommit func()
}

// answerFirst drops the recorded choices from fx, so the installer is
// evaluated as on a first install - the preselection a question carries
// is the installer's own. This run's answers stay.
//
// A collection's mod replays the collection's own answers (curator)
// instead of those recorded since.
func (f *resetInstall) answerFirst(fx *fomodInput) {
	if f == nil {
		return
	}
	if c := f.curator; c != nil {
		if !fx.answered {
			fx.choices = c.fomod
		}
		fx.recorded = c.fomod
		fx.fileChoices = c.files.Clone()
		return
	}
	if !f.firstFomod {
		return
	}
	if !fx.answered {
		fx.choices = domain.FomodChoices{}
	}
	fx.recorded = domain.FomodChoices{}
	fx.fileChoices = nil
	fx.orderHint = nil
}

// setAsideNow sets the leftovers aside, once.
func (f *resetInstall) setAsideNow(ctx context.Context) error {
	if f == nil || f.setAside == nil || f.ran {
		return nil
	}
	f.ran = true
	if err := f.setAside(ctx); err != nil {
		return err
	}
	return f.at("set-aside")
}

// at calls the test hook, if any, at stage.
func (f *resetInstall) at(stage string) error {
	if f == nil || f.hook == nil {
		return nil
	}
	return f.hook(stage)
}

// commit marks the new install in place.
func (f *resetInstall) commit() {
	if f != nil {
		f.committed = true
		if f.onCommit != nil {
			f.onCommit()
		}
	}
}

// PlanReinstall plans a reinstall of sourceID/modID in profileName - the
// game's active profile (see this file's doc comment). It refuses a mod
// that is not installed, disabled, external or managed by another program,
// and - with Update - one with no update to install or whose update is
// refused (a lock).
func (s *Service) PlanReinstall(ctx context.Context, game *domain.Game, profileName, sourceID, modID string, opts ReinstallPlanOptions) (*ReinstallPlan, error) {
	if opts.Update && !opts.Reset {
		return nil, errors.New("a reinstall installs the update only when it resets the installation; `lmm update` updates a mod")
	}
	if err := s.requireActiveProfile(ctx, game.ID, profileName, VerbReinstall); err != nil {
		return nil, err
	}
	row, err := s.GetInstalledMod(ctx, sourceID, modID, game.ID, profileName)
	if err != nil {
		return nil, err
	}
	if row.ManagedElsewhere {
		return nil, &ExternalModError{Op: "reinstall", Mod: domain.ModReference{SourceID: row.SourceID, ModID: row.ID, Version: row.Version},
			ModName: row.Name, Reason: fmt.Sprintf(reasonManagedNoReinstall, row.ManagedByLabel(), row.ID)}
	}
	if err := refuseExternal("reinstall", row, reasonExternalNoReinstall); err != nil {
		return nil, err
	}
	if !row.Enabled {
		return nil, fmt.Errorf("%s is disabled; enable it (lmm mod enable %s) before installing it again", row.Name, row.ID)
	}
	snapshot, err := s.currentInstalledSnapshot(ctx, game.ID, profileName)
	if err != nil {
		return nil, err
	}
	plan := &ReinstallPlan{GameID: game.ID, Profile: profileName, Mod: *row, Reset: opts.Reset, Version: row.Version, snapshot: snapshot}

	ref := s.recordedRef(ctx, game.ID, profileName, row.SourceID, row.ID)
	plan.AsksInstaller = opts.Reset && s.isFomodInstall(game, row, ref) && (ref == nil || !ref.FromCollection)
	if opts.Reset && !opts.Update && ref != nil && ref.FromCollection && s.isFomodInstall(game, row, ref) {
		plan.curator = s.curatorAnswersFor(ctx, game, profileName, ref)
	}

	holds := s.cacheHoldsInstalled(game, row)
	pristine := true
	if opts.Reset && !opts.Update && holds && !plan.AsksInstaller && plan.curator == nil {
		if plan.cacheChanged, pristine, err = s.verifyCachedCopy(ctx, game, profileName, row); err != nil {
			return nil, err
		}
	}

	switch {
	case opts.Update:
		up, err := s.PlanUpdate(ctx, game, profileName, row.SourceID, row.ID)
		if err != nil {
			return nil, err
		}
		if up.Update == nil {
			return nil, fmt.Errorf("%s is up to date; `lmm mod reinstall %s --reset` resets its installation", row.Name, row.ID)
		}
		if up.Refusal != "" {
			return nil, errors.New(up.Refusal)
		}
		plan.Update, plan.Version = up, up.Update.NewVersion
	case holds && !plan.AsksInstaller && plan.curator == nil && pristine:
		plan.FromCache = true
	case holds && !plan.AsksInstaller && plan.curator == nil:
		// #689 ruling: not provably pristine - download, as a first install
		// does, unless the source cannot serve it again.
		if why := s.cannotReacquire(ctx, row); why != "" {
			plan.FromCache, plan.CacheUnverified = true, cacheUnverifiedNote(row.Name, plan.cacheChanged, why)
			break
		}
		if plan.install, err = s.planInstallOfInstalled(ctx, game, profileName, row); err != nil {
			s.logger().Warn("could not plan a download for a reset installation; installing from the cache", "mod", row.ID, "err", err)
			plan.FromCache, plan.CacheUnverified = true, cacheUnverifiedNote(row.Name, plan.cacheChanged, err.Error())
			break
		}
		plan.Reacquires = true
	default:
		if row.SourceID == domain.SourceLocal {
			if plan.AsksInstaller {
				return nil, fmt.Errorf("%s was imported from a local archive, so lmm cannot run its installer again; import the archive again (lmm import <archive>) to reset its installation", row.Name)
			}
			return nil, fmt.Errorf("%s was imported from a local archive and its cached copy is incomplete, so lmm cannot install it again; import the archive again (lmm import <archive>)", row.Name)
		}
		if plan.install, err = s.planInstallOfInstalled(ctx, game, profileName, row); err != nil {
			return nil, err
		}
	}
	if opts.Reset {
		if plan.SetAside, err = s.AttributeLeftovers(ctx, game, profileName, row.SourceID, row.ID); err != nil {
			return nil, err
		}
		// A download of the same version replaces the cache entry, so a
		// hard link whose edit reached it can get the mod's own copy too.
		downloads := !plan.FromCache && plan.Update == nil
		edited, reacquireOnly, err := s.editedFiles(ctx, game, profileName, row, downloads, plan.Update != nil)
		if err != nil {
			return nil, err
		}
		if downloads {
			plan.reacquireOnly = reacquireOnly
		}
		plan.SetAside.Files = append(plan.SetAside.Files, edited...)
		slices.SortFunc(plan.SetAside.Files, func(a, b Leftover) int {
			return cmp.Or(cmp.Compare(a.Root, b.Root), cmp.Compare(a.Path, b.Path))
		})
	}
	plan.Note = reinstallNote(plan)
	return plan, nil
}

// curatorAnswersFor reads back the installer answers the collection the
// profile came from recorded for ref's mod (#689 review B6): its recipe,
// cached since the import or fetched again from the collection's origin.
// Nil - and the recorded answers are replayed - when the profile has no
// collection origin on the mod's source, the mod's file stands in for a
// pin that is gone (#657: the curator answered another archive), the
// recipe records no answers for it, or the recipe cannot be read (logged).
// An lmm collection document (.lmmc) imported from a file keeps no recipe:
// its mods replay their recorded answers.
func (s *Service) curatorAnswersFor(ctx context.Context, game *domain.Game, profileName string, ref *domain.ModReference) *curatorAnswers {
	if ref.SubstitutedFor != nil {
		return nil
	}
	p, err := s.NewProfileManager().Get(ctx, game.ID, profileName)
	if err != nil || p.Collection == nil || p.Collection.Origin == nil {
		return nil
	}
	o := *p.Collection.Origin
	if o.SourceID != ref.SourceID || o.Slug == "" || o.Revision <= 0 {
		return nil
	}
	m, err := s.collectionRecipeFor(ctx, game, o)
	if err != nil {
		s.logger().Warn("could not read the collection's recipe; replaying the recorded installer answers",
			"game", game.ID, "collection", o.Slug, "revision", o.Revision, "err", err)
		return nil
	}
	// As the import records them (collection_convert.go): one installer's
	// answers as the mod's, several files' per file.
	var installers []source.ManifestMod
	for _, mod := range m.Mods {
		if mod.SourceType == "nexus" && mod.ModID == ref.ModID && mod.InstallerType == "fomod" {
			installers = append(installers, mod)
		}
	}
	out := &curatorAnswers{collection: cmp.Or(p.Collection.Title, p.Name)}
	switch {
	case len(installers) == 1 && len(installers[0].Choices) > 0:
		out.fomod = domain.FomodChoices{Steps: slices.Clone(installers[0].Choices)}
	case len(installers) > 1:
		for _, it := range installers {
			if len(it.Choices) == 0 {
				continue
			}
			if out.files == nil {
				out.files = domain.FomodFiles{}
			}
			out.files[it.FileID] = domain.FomodChoices{Steps: slices.Clone(it.Choices)}
		}
	}
	if out.fomod.IsZero() && len(out.files) == 0 {
		return nil
	}
	return out
}

// LeftoverEdited is the reason a reset installation sets aside a file of the
// mod's own install that was changed outside lmm (#689 review B5): a copy
// whose content changed, or a link replaced by a file - #683's replaced
// files. Its place gets the mod's own copy again; an ordinary deploy,
// reinstall or update keeps such a file as the user's (#466).
const LeftoverEdited = "edited"

// editedFiles is every file row's install deployed that was changed outside
// lmm and is a regular file now: what a reset installation sets aside so the
// mod's own copy goes in its place. A link or folder the user put there
// stays, as #466 keeps it. downloads counts a hard link whose edit reached
// the cache (isEditedForReacquire) - only an install that does not link
// that cache again can put the mod's own copy in its place - and reports
// those in reacquireOnly. An edit made through a symlink (#702) is listed
// for either install that leaves that cached copy behind: downloads, or
// updates, to another version.
func (s *Service) editedFiles(ctx context.Context, game *domain.Game, profileName string, row *domain.InstalledMod, downloads, updates bool) ([]Leftover, map[domain.DeployPath]bool, error) {
	reacquireOnly := map[domain.DeployPath]bool{}
	groups, err := s.replacedFilesJudged(ctx, game, profileName, []domain.InstalledMod{*row}, nil, false, nil, func(p domain.DeployPath, j deployedJudgement) (bool, bool) {
		if ok, changed := isReplacement(j); ok || !downloads {
			return ok, changed
		}
		ok, changed := isEditedForReacquire(j)
		if ok {
			reacquireOnly[p] = true
		}
		return ok, changed
	})
	if err != nil {
		return nil, nil, err
	}
	var out []Leftover
	for _, g := range groups {
		for _, p := range g.Paths {
			info, err := os.Lstat(deployTarget(game, p.DeployPath()))
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			out = append(out, Leftover{Root: p.Root, Path: p.Path, Size: info.Size(), Reason: LeftoverEdited})
		}
	}
	if !downloads && !updates {
		return out, reacquireOnly, nil
	}
	links, err := s.editedLinks(ctx, game, profileName, row)
	if err != nil {
		return nil, nil, err
	}
	dir := s.cachedEntryDir(game, row)
	for p, e := range links {
		out = append(out, Leftover{Root: p.Root, Path: filepath.ToSlash(p.Rel), Size: e.Size, Reason: LeftoverEdited, from: filepath.Join(dir, e.Member)})
		if downloads {
			reacquireOnly[p] = true
		}
	}
	return out, reacquireOnly, nil
}

// editedThroughLinks is every deployed file of row, not already in
// listed, that is a link to its old cached copy - a symlink into the cache,
// or a hard link of it - whose content differs from the freshly downloaded
// copy (staged): an edit made through the link changed the cache itself,
// so no record shows it (#689 ruling). Each is set aside as a copy of the
// old cached file; the link stays for the install to replace.
func (s *Service) editedThroughLinks(ctx context.Context, game *domain.Game, profileName string, row *domain.InstalledMod, listed []Leftover, staged func(domain.DeployPath) (string, string)) []Leftover {
	paths, err := s.db.GetDeployedFilesForMod(ctx, game.ID, profileName, row.SourceID, row.ID)
	if err != nil {
		s.logger().Warn("could not read the mod's deployed files to keep edits made through links", "mod", row.ID, "err", err)
		return nil
	}
	have := map[domain.DeployPath]bool{}
	for _, l := range listed {
		have[l.DeployPath()] = true
	}
	var out []Leftover
	for _, p := range paths {
		if have[p] || p.IsPrefix() {
			continue
		}
		old, fresh := staged(p)
		if old == "" || !isRegularFile(fresh) {
			continue
		}
		deployed, err := os.Stat(deployTarget(game, p))
		if err != nil {
			continue
		}
		cached, err := os.Stat(old)
		if err != nil || !os.SameFile(deployed, cached) {
			continue
		}
		oldSum, _, err1 := hashFile(old)
		freshSum, _, err2 := hashFile(fresh)
		if err1 != nil || err2 != nil || oldSum == freshSum {
			continue
		}
		out = append(out, Leftover{Root: p.Root, Path: filepath.ToSlash(p.Rel), Size: cached.Size(), Reason: LeftoverEdited, from: old})
	}
	return out
}

// cannotReacquire says why row's files cannot be acquired from its source
// again, "" when they can (as far as a plan can tell): a mod imported from
// an archive on disk, a source no longer registered, a mod lmm recorded
// as manual-download-only (#543), or an account the source reports it
// refuses downloads to (#601).
func (s *Service) cannotReacquire(ctx context.Context, row *domain.InstalledMod) string {
	if row.SourceID == domain.SourceLocal {
		return "it was imported from an archive on disk, which lmm does not keep"
	}
	if _, err := s.sourceByID(row.SourceID); err != nil {
		return fmt.Sprintf("its source %s is not available", row.SourceID)
	}
	if s.db != nil && s.manualOnlyRecorded(ctx, row.GameID, row.SourceID, row.ID) {
		// #543: lmm never downloads a mod its source will not serve.
		return fmt.Sprintf("its source %s will not serve its files through its API, so they can only be downloaded by hand from the mod's page", row.SourceID)
	}
	if tier, ok := s.accountTier(ctx, row.SourceID); ok && !tier.Premium() {
		return fmt.Sprintf("your %s account cannot download files through its API", row.SourceID)
	}
	return ""
}

// cacheUnverifiedNote is ReinstallPlan.CacheUnverified for name, the paths
// known to have changed, and why the files cannot be acquired again.
func cacheUnverifiedNote(name string, changed []domain.DeployPath, why string) string {
	what := fmt.Sprintf("lmm couldn't confirm its copy of %s's files is unmodified, so files you edited may come back as edited.", name)
	if len(changed) > 0 {
		paths := make([]string, len(changed))
		for i, p := range changed {
			paths[i] = p.String()
		}
		what = fmt.Sprintf("lmm's copy of %s's files changed after it deployed them (%s), so %s may come back as edited.",
			name, strings.Join(paths, ", "), plural(len(changed), "that file", "those files"))
	}
	return fmt.Sprintf("%s lmm can't download it again: %s.", what, strings.TrimSuffix(domain.SanitizeLine(why), "."))
}

// modsOwnCopyAt reports whether the deployed path p of game holds lmm's
// own deployed file for sourceID/modID (#689 re-review 2): every current
// record of p names that mod, and the deployed-content judgement verify
// makes finds the file lmm's. Anything else - another mod's file, one
// lmm has no record of, one that cannot be judged - is not.
func (s *Service) modsOwnCopyAt(ctx context.Context, game *domain.Game, profileName, sourceID, modID string, p domain.DeployPath) bool {
	if s.db == nil {
		return false
	}
	states, err := currentStates(ctx, s.db, game, p)
	if err != nil || len(states) == 0 {
		return false
	}
	for _, st := range states {
		if st.SourceID != sourceID || st.ModID != modID {
			return false
		}
	}
	others, err := s.getInstaller(game).otherGamesFor(ctx, game)
	if err != nil {
		return false
	}
	dst := deployTarget(game, p)
	if _, held := heldElsewhere(others, p, dst); held {
		return false
	}
	var cached *cachedMod
	if row, err := s.GetInstalledMod(ctx, sourceID, modID, game.ID, profileName); err == nil {
		cached = &cachedMod{cache: s.GetGameCache(game), game: game, mod: &row.Mod, method: row.LinkMethod}
	}
	jd := deployedJudge{
		db: s.db, game: game, profile: profileName, cacheRoots: s.cacheRoots(game), others: others,
		cached: func(st db.DeployedFileState, rel domain.DeployPath) string { return cached.fileFor(st, rel) },
	}
	return jd.judge(ctx, p, dst).verdict == deployedOurs
}

// verifyCachedCopy checks row's cache entry against the checksums lmm
// recorded when it deployed the mod's files (#689 ruling): proven is true
// only when every deployed file has one and its cached copy matches it.
// changed is every file whose cached copy differs. A symlink deployment
// records no checksum, so its cache is never proven: an edit through the
// link changes the cache itself. A path the profile overrides (#630)
// records the override's fingerprint, and one another game holds (#445)
// that game's: neither says anything about the cache, so both are passed
// over - the override goes back on after the install.
func (s *Service) verifyCachedCopy(ctx context.Context, game *domain.Game, profileName string, row *domain.InstalledMod) (changed []domain.DeployPath, proven bool, err error) {
	if s.db == nil {
		return nil, true, nil
	}
	paths, err := s.db.GetDeployedFilesForMod(ctx, game.ID, profileName, row.SourceID, row.ID)
	if err != nil {
		return nil, false, fmt.Errorf("reading %s's deployed files: %w", row.Name, err)
	}
	others, err := s.getInstaller(game).otherGamesFor(ctx, game)
	if err != nil {
		return nil, false, err
	}
	overridden := s.overriddenModFiles(game, profileName)
	c, key := s.GetGameCache(game), modCacheKey(game.ID, row.Mod)
	proven = true
	for _, p := range paths {
		if _, ok := overridden.content(p); ok {
			continue
		}
		if _, held := heldElsewhere(others, p, deployTarget(game, p)); held {
			continue
		}
		states, err := currentStates(ctx, s.db, game, p)
		if err != nil {
			return nil, false, fmt.Errorf("reading the record of %s: %w", p, err)
		}
		var fp *db.FileFingerprint
		for _, st := range states {
			if st.Profile == profileName && st.SourceID == row.SourceID && st.ModID == row.ID && st.Fingerprint != nil {
				fp = st.Fingerprint
				break
			}
		}
		if fp == nil {
			proven = false
			continue
		}
		matched := false
		for _, member := range cachedMembersOf(game, p) {
			path := c.GetFilePath(key, member)
			info, err := os.Lstat(path)
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			if fsKeepsChangeTime(path) && unchangedSince(info, fp) {
				matched = true
				break
			}
			sum, _, err := hashFile(path)
			if err != nil {
				return nil, false, fmt.Errorf("reading %s's cached copy of %s: %w", row.Name, p, err)
			}
			matched = sum == fp.Checksum
			break
		}
		if !matched {
			proven = false
			changed = append(changed, p)
		}
	}
	return changed, proven, nil
}

// isFomodInstall reports whether row was installed through a FOMOD
// installer, as PlanFomodReconfigure judges it.
func (s *Service) isFomodInstall(game *domain.Game, row *domain.InstalledMod, ref *domain.ModReference) bool {
	if ref != nil && (!ref.FomodRecord().IsZero() || installerTree(row, refTreeInputs(ref))) {
		return true
	}
	return installerTree(row, nil) || s.IsLegacyFomodInstall(game, row)
}

// cacheHoldsInstalled reports whether the cache holds row's installed
// files whole: every recorded file's completion marker, or - for a row
// that records none - its entry.
func (s *Service) cacheHoldsInstalled(game *domain.Game, row *domain.InstalledMod) bool {
	c := s.GetGameCache(game)
	key := modCacheKey(game.ID, row.Mod)
	if len(row.FileIDs) > 0 {
		return c.HasFileIDs(key, row.FileIDs)
	}
	return c.Exists(key)
}

// reinstallNote is a reinstall plan's sentence.
func reinstallNote(p *ReinstallPlan) string {
	name := p.Mod.Name
	var what string
	switch {
	case p.Update != nil:
		what = fmt.Sprintf("Updating %s to %s and resetting its installation removes every file of its installed version", name, p.Version)
	case p.Reset:
		what = fmt.Sprintf("Resetting the installation of %s %s removes every file of its installed version", name, p.Version)
	case p.FromCache:
		return fmt.Sprintf("Reinstalling %s %s puts its files from lmm's cache back in the game directory.", name, p.Version)
	default:
		return fmt.Sprintf("Reinstalling %s %s downloads it again and puts its files back in the game directory.", name, p.Version)
	}
	var made, edited int
	for _, f := range p.SetAside.Files {
		if f.Reason == LeftoverEdited {
			edited++
		} else {
			made++
		}
	}
	switch {
	case made > 0 && edited > 0:
		what += fmt.Sprintf(" and sets aside %d %s it made and %d %s you changed, so it starts as if it had never been installed.",
			made, plural(made, "file", "files"), edited, plural(edited, "file", "files"))
	case made > 0:
		what += fmt.Sprintf(" and sets aside %d %s it made, so it starts as if it had never been installed.", made, plural(made, "file", "files"))
	case edited > 0:
		what += fmt.Sprintf(" and sets aside %d %s you changed, putting its own copy back; lmm found no files it made to set aside.", edited, plural(edited, "file", "files"))
	default:
		what += "; lmm found no files it made to set aside."
	}
	switch {
	case p.Reacquires:
		// #689 final review: an edit through a link (a symlink, a hard
		// link with no recorded checksum) changed the cache itself, so it
		// is found only at apply, against the download - after this plan's
		// set-aside count.
		what += " lmm can't confirm its copy of the files is unmodified, so it downloads it again, as on a first install." +
			" Files you edited through lmm's links are kept as copies in the set-aside."
	case p.CacheUnverified != "":
		what += " " + p.CacheUnverified
	}
	switch {
	case p.AsksInstaller:
		what += " Its installer asks its questions again, as on a first install."
	case p.curator != nil:
		what += fmt.Sprintf(" Its installer replays the answers collection %s installed it with.", p.curator.collection)
	}
	return what + " Save games are never touched."
}

// ApplyReinstall carries out plan (see this file's doc comment). A FOMOD
// mod whose installer is asked again refuses with
// *FomodChoicesRequiredError until opts.Fomod answers it, and a conflict
// with *ConflictError until opts.AcceptConflicts - both having written
// nothing. A failure before the new install is in place puts the files it
// set aside back; one after it, or a set-aside file that could not be put
// back, is a *SetAsideKeptError naming where they are - and the result's
// SetAside says so too. One mutation slot covers it all: the install, the
// set-aside, and the putting back.
//
// sink may be nil.
func (s *Service) ApplyReinstall(ctx context.Context, game *domain.Game, plan *ReinstallPlan, opts ReinstallOptions, sink EventSink) (*ReinstallResult, error) {
	if plan == nil {
		return &ReinstallResult{}, errors.New("reinstall plan is nil: call PlanReinstall first")
	}
	release, err := s.beginOp(ctx)
	if err != nil {
		return &ReinstallResult{}, err
	}
	defer release()
	row := plan.Mod
	result := &ReinstallResult{
		Mod:  domain.ModReference{SourceID: row.SourceID, ModID: row.ID, Version: row.Version},
		Name: row.Name, FromVersion: row.Version, Version: row.Version,
		Reset: plan.Reset, FromCache: plan.FromCache,
	}
	reset := &resetInstall{firstFomod: plan.AsksInstaller, curator: plan.curator, hook: s.resetInstallHook}
	var sa *setAside
	result.CacheUnverified = plan.CacheUnverified
	// files is what the set-aside moves: the plan's, less what only a
	// download resets when the install falls back to the cache.
	var files []Leftover
	if plan.Reset && plan.SetAside != nil {
		result.Note = plan.SetAside.Note
		files = plan.SetAside.Files
		reset.setAside = func(ctx context.Context) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			list := files
			if reset.staged != nil {
				list = append(slices.Clone(files), s.editedThroughLinks(ctx, game, plan.Profile, &row, files, reset.staged)...)
			}
			if len(list) == 0 {
				return nil
			}
			moved, skipped, err := s.setAsideFiles(game, SetAsidePurposeReset, plan.Profile, &row, list, time.Now())
			for _, p := range skipped {
				result.Warnings = append(result.Warnings, fmt.Sprintf("%s was not set aside: it is no longer a regular file", p))
			}
			if err != nil {
				return errors.Join(fmt.Errorf("setting files aside: %w", err), moved.undo())
			}
			if moved != nil {
				moved.ownCopyAt = func(f SetAsideFile) bool {
					return s.modsOwnCopyAt(context.WithoutCancel(ctx), game, plan.Profile, row.SourceID, row.ID, f.DeployPath())
				}
			}
			sa = moved
			reset.onCommit = func() { s.markEditsSetAside(game, &row, list) }
			return nil
		}
	}

	switch {
	case plan.Update != nil:
		var up *UpdateApplyResult
		up, err = s.applyUpdate(ctx, game, plan.Update, UpdateOptions{Force: opts.Force, SkipHooks: opts.SkipHooks, Fomod: opts.Fomod, reset: reset}, sink)
		if up != nil {
			result.Warnings = append(result.Warnings, up.Warnings...)
			result.Notes = append(result.Notes, up.Notes...)
			result.ReplacedFiles = up.ReplacedFiles
			if up.Name != "" {
				result.Version, result.Mod.Version = up.ToVersion, up.ToVersion
			}
		}
	case plan.FromCache:
		err = s.applyReinstallFromCache(ctx, game, plan, opts, reset, result, sink)
	default:
		var in *InstallResult
		var fileIDs []string
		if len(row.FileIDs) > 0 {
			fileIDs = row.FileIDs
		}
		installSink, hold := sink, (*downloadFailureHold)(nil)
		if plan.Reacquires && sink != nil {
			hold = &downloadFailureHold{sink: sink}
			installSink = hold.emit
		}
		in, err = s.applyInstall(ctx, game, plan.install, InstallOptions{
			TargetFileIDs: fileIDs, Fomod: opts.Fomod, AcceptConflicts: opts.AcceptConflicts,
			Force: opts.Force, SkipHooks: opts.SkipHooks, SkipVerify: opts.SkipVerify,
			reset: reset, reinstall: true,
		}, installSink)
		if in != nil {
			result.Warnings = append(result.Warnings, in.Warnings...)
			result.Notes = append(result.Notes, in.Notes...)
			for _, r := range in.Installed {
				if r.SourceID == row.SourceID && r.ModID == row.ID {
					result.Version, result.Mod.Version = r.Version, r.Version
				}
			}
		}
		var dl *downloadFailedError
		if err != nil && plan.Reacquires && !reset.ran && errors.As(err, &dl) && ctx.Err() == nil && s.cacheHoldsInstalled(game, &row) {
			// #689 ruling: the download only proves the files pristine; the
			// source refused it or failed, so go on from the cache, saying so.
			s.logger().Warn("a reset installation's download failed; installing from the cache", "mod", row.ID, "err", err)
			result.CacheUnverified = cacheUnverifiedNote(row.Name, plan.cacheChanged, dl.cause.Error())
			hold.fellBack(result.CacheUnverified)
			files = slices.DeleteFunc(slices.Clone(files), func(l Leftover) bool { return plan.reacquireOnly[l.DeployPath()] })
			reset.staged = nil
			result.FromCache = true
			err = s.applyReinstallFromCache(ctx, game, plan, opts, reset, result, sink)
		}
		hold.release()
	}
	if err == nil && reset.committed {
		err = reset.at("committed")
	}
	if err != nil {
		if sa == nil {
			return result, err
		}
		if !reset.committed {
			// Still inside the op: nothing else runs before the files are
			// back.
			if herr := reset.at("undo"); herr != nil {
				err = errors.Join(err, herr)
			}
			uerr := sa.undo()
			if uerr == nil {
				return result, err
			}
			err = errors.Join(err, fmt.Errorf("putting the set-aside files back: %w", uerr))
		}
		result.SetAside = setAsideSummary(sa)
		return result, &SetAsideKeptError{Err: err, SetAside: result.SetAside}
	}
	if sa != nil {
		result.SetAside = setAsideSummary(sa)
	}
	return result, nil
}

// SetAsideKeptError is a reset installation that failed with files still set
// aside (#689 review B4): after its new install was in place, or with a
// file it could not put back. Error names where they are and the command
// that puts them back; Details is the set-aside itself, as a result
// reports it.
type SetAsideKeptError struct {
	// Err is the failure.
	Err error
	// SetAside is what stays set aside.
	SetAside *SetAsideSummary
}

// Error is the failure, then where the files are and how to put them
// back.
func (e *SetAsideKeptError) Error() string {
	return fmt.Sprintf("%v - %s", e.Err, e.SetAside.Note)
}

// Unwrap is the failure.
func (e *SetAsideKeptError) Unwrap() error { return e.Err }

// Details is the --json error envelope's: the set-aside.
func (e *SetAsideKeptError) Details() any { return e.SetAside }

// setAsideSummary is sa as a result reports it.
func setAsideSummary(sa *setAside) *SetAsideSummary {
	m := sa.manifest
	restore := "lmm mod restore-set-aside " + ShellQuoteArg(m.ModID)
	n := len(m.Files)
	return &SetAsideSummary{
		Dir: sa.dir, Files: m.Files, Restore: restore,
		Note: fmt.Sprintf("Set aside %d %s %s made in %s; `%s` puts %s back.", n, plural(n, "file", "files"),
			setAsideModName(m.ModName, m.ModID), sa.dir, restore, plural(n, "it", "them")),
	}
}

// applyReinstallFromCache installs plan's mod again from its cache entry:
// the install hooks around a Replace of the deployment by the same entry,
// which places every file again - and, for a reset installation, sets the
// leftovers aside right before it.
//
// The caller holds the mutation slot.
func (s *Service) applyReinstallFromCache(ctx context.Context, game *domain.Game, plan *ReinstallPlan, opts ReinstallOptions, reset *resetInstall, result *ReinstallResult, sink EventSink) error {
	emit := func(e Event) {
		if sink != nil {
			sink(e)
		}
	}
	if err := s.requireActiveProfile(ctx, game.ID, plan.Profile, VerbReinstall); err != nil {
		return err
	}
	if err := s.checkPlanFresh(ctx, game.ID, plan.Profile, plan.snapshot); err != nil {
		return err
	}
	row := plan.Mod
	if !s.cacheHoldsInstalled(game, &row) {
		return fmt.Errorf("%w: %s's cached copy changed after this reinstall was planned; plan it again", ErrStalePlan, row.Name)
	}
	hooks, err := s.resolvedHooks(ctx, game, plan.Profile)
	if err != nil {
		return err
	}
	runner, err := s.hookRunner(ctx)
	if err != nil {
		return err
	}
	scope := Scope{Op: OpReinstall, Mod: &result.Mod, ModName: row.Name}
	hookCtx := hookContextFor(game)
	hookCtx.ModID, hookCtx.ModName, hookCtx.ModVersion = row.ID, row.Name, row.Version
	if err := runHook(ctx, opts.SkipHooks, runner, &hookCtx, "install.before_each", hooks.GetInstallBeforeEach()); err != nil {
		if !opts.Force {
			return fmt.Errorf("install.before_each hook failed: %w", err)
		}
		msg := fmt.Sprintf("install.before_each hook failed (forced): %v", err)
		result.Warnings = append(result.Warnings, msg)
		emit(HookEvent{Scope: scope, Phase: InstallBeforeEachForced, Stage: "install.before_each", Detail: msg})
	}
	method, err := s.GetEffectiveLinkMethod(ctx, game, plan.Profile)
	if err != nil {
		return err
	}
	installer := s.newInstallerWithLinker(game, s.getLinker(method))
	emit(StepEvent{Scope: scope, Phase: InstallDeploying})
	if err := reset.setAsideNow(ctx); err != nil {
		return err
	}
	if err := installer.Replace(ctx, game, &row.Mod, &row.Mod, plan.Profile); err != nil {
		return fmt.Errorf("deployment failed: %w", err)
	}
	reset.commit()
	if err := s.setModLinkMethod(ctx, row.SourceID, row.ID, game.ID, plan.Profile, method); err != nil {
		result.Notes = append(result.Notes, fmt.Sprintf("Warning: could not update link method: %v", err))
	}
	s.takeCaptureWarnings(game.ID, OpReinstall, InstallWarning, &result.Warnings, emit)
	result.ReplacedFiles = s.takeReplacedFiles(game.ID)
	if warnings, err := s.syncMergedPak(ctx, game, plan.Profile); err != nil {
		msg := fmt.Sprintf("syncing merged pak: %v", err)
		result.Warnings = append(result.Warnings, msg)
		emit(WarningEvent{Scope: scope, Phase: InstallWarning, Message: msg})
	} else {
		for _, w := range warnings {
			result.Warnings = append(result.Warnings, w)
			emit(WarningEvent{Scope: scope, Phase: InstallWarning, Message: w})
		}
	}
	emit(ModEvent{Scope: scope, Phase: InstallDone, Version: row.Version})
	if err := runHook(ctx, opts.SkipHooks, runner, &hookCtx, "install.after_each", hooks.GetInstallAfterEach()); err != nil {
		msg := fmt.Sprintf("install.after_each hook failed: %v", err)
		result.Warnings = append(result.Warnings, msg)
		emit(WarningEvent{Scope: scope, Phase: InstallWarning, Message: msg})
	}
	return nil
}

// downloadFailureHold is the sink a reset installation's download (#689) runs
// under while going on from the cache is still possible: a failed
// download's InstallDownloadDone and InstallDownloadFailed are held back,
// so a job that succeeds through the fallback reads as the fallback
// (InstallCacheFallback), never as a failure. Each InstallDownloadDone
// waits for the next event to say whether it was a failure's; everything
// after a failure waits for the decision. A nil hold does nothing.
type downloadFailureHold struct {
	sink EventSink
	held []Event
	// failed is set once a download failed: everything after it is held
	// for the decision.
	failed bool
}

// emit is the hold's EventSink.
func (h *downloadFailureHold) emit(e Event) {
	if h.failed {
		h.held = append(h.held, e)
		return
	}
	fe, ok := e.(FlowEvent)
	if ok && fe.FlowPhase() == InstallDownloadFailed {
		h.held, h.failed = append(h.held, e), true
		return
	}
	h.flush()
	if ok && fe.FlowPhase() == InstallDownloadDone {
		h.held = append(h.held, e)
		return
	}
	h.sink(e)
}

// flush sends what the hold has back, in order.
func (h *downloadFailureHold) flush() {
	for _, e := range h.held {
		h.sink(e)
	}
	h.held = nil
}

// fellBack puts the fallback notice, detail the result's CacheUnverified
// sentence, in the place of the failed download's InstallDownloadFailed,
// drops its InstallDownloadDone, and sends the rest held, in order.
func (h *downloadFailureHold) fellBack(detail string) {
	if h == nil || !h.failed {
		return
	}
	held := h.held
	h.held, h.failed = nil, false
	for _, e := range held {
		fe, ok := e.(FlowEvent)
		switch {
		case ok && fe.FlowPhase() == InstallDownloadDone:
		case ok && fe.FlowPhase() == InstallDownloadFailed:
			h.sink(ModEvent{Scope: fe.EventScope(), Phase: InstallCacheFallback, Detail: detail})
		default:
			h.sink(e)
		}
	}
}

// release sends anything still held: the install did not fall back.
func (h *downloadFailureHold) release() {
	if h == nil {
		return
	}
	h.failed = false
	h.flush()
}
