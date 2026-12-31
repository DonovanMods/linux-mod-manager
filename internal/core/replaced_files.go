// Package core: replaced_files.go groups the deployed files lmm judges no
// longer its own - replaced or changed outside lmm, by the user or by another
// program such as an addon's own updater (#683) - per mod, so a verify, a plan
// and a flow's result each say "756 of TradeSkillMaster's files" once
// instead of 756 times.
//
// The judgement itself is deployedJudge's (#466/#483): this file only reads
// it for a profile's recorded files and groups what it says. The one action
// that writes over such a file is restore (mod_restore.go), which asks
// first.
package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/cache"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/db"
)

// replacedOutside is how lmm says who replaced a file it deployed: it does
// not know, so it does not say the user did (#683).
const replacedOutside = "outside lmm (by you or another program, such as an addon's own updater)"

// ReplacedFiles is one mod's deployed files that lmm judges no longer its
// own (#683): a link replaced with a regular file, or a copy whose content
// changed after lmm deployed it. Every removal leaves such a file and every
// deploy writes around it, so the game keeps whatever is there until the
// mod's files are restored (PlanRestoreReplaced).
//
// It rides on verify's grouped deployed_modified row (VerifyFinding.Paths),
// on the update, deploy, switch and apply plans that will keep the files,
// and on those flows' results.
type ReplacedFiles struct {
	SourceID string `json:"source_id"`
	ModID    string `json:"mod_id"`
	ModName  string `json:"mod_name,omitempty"`
	// Paths is every such file of the mod, in path order.
	Paths []ReplacedPath `json:"paths"`
	// Changed reports that at least one of Paths is a copy or hard link
	// whose content changed, rather than a link that was replaced: the
	// wording then says "replaced or changed".
	Changed bool `json:"changed,omitzero"`
	// Note is the whole sentence a frontend shows, in the context the
	// document carries it: a plan says the files will be kept, a result
	// that they were.
	Note string `json:"note"`
}

// ReplacedPath is one file of a ReplacedFiles group.
type ReplacedPath struct {
	// Path is relative to Root, in slash form.
	Path string `json:"path"`
	// Root is the game directory Path is relative to: absent for the
	// mod_path, "install_path" for a game-root file (#629).
	Root domain.DeployRoot `json:"root,omitzero"`
}

// DeployPath is the deployed path p names.
func (p ReplacedPath) DeployPath() domain.DeployPath {
	return domain.DeployPath{Root: p.Root, Rel: filepath.FromSlash(p.Path)}
}

// String is p as a person reads it: "<game root>/..." for a game-root file.
func (p ReplacedPath) String() string { return p.DeployPath().String() }

// Count is how many files the group names.
func (r ReplacedFiles) Count() int { return len(r.Paths) }

// name is the mod as a sentence names it.
func (r ReplacedFiles) name() string {
	if r.ModName != "" {
		return r.ModName
	}
	return r.ModID
}

// verb is "replaced", or "replaced or changed" when a copy changed.
func (r ReplacedFiles) verb() string {
	if r.Changed {
		return "replaced or changed"
	}
	return "replaced"
}

// lead is the sentence's head: "TradeSkillMaster: 756 of its files were
// replaced outside lmm (by you or another program, ...)".
func (r ReplacedFiles) lead() string {
	n := len(r.Paths)
	if n == 1 {
		return fmt.Sprintf("%s: 1 of its files was %s %s", r.name(), r.verb(), replacedOutside)
	}
	return fmt.Sprintf("%s: %d of its files were %s %s", r.name(), n, r.verb(), replacedOutside)
}

// sample names up to shown of r's paths, then how many more there are.
func (r ReplacedFiles) sample(shown int) string {
	list := make([]string, 0, min(shown, len(r.Paths)))
	for i, p := range r.Paths {
		if i == shown {
			break
		}
		list = append(list, p.String())
	}
	more := ""
	if len(r.Paths) > shown {
		more = fmt.Sprintf(" and %d more", len(r.Paths)-shown)
	}
	return strings.Join(list, ", ") + more
}

// replacedSampleSize is how many paths a one-line report names.
const replacedSampleSize = 3

// restoreCommand is the CLI remedy that puts lmm's files back.
func restoreCommand(sourceID, modID string) string {
	return fmt.Sprintf("`lmm mod restore %s -s %s`", modID, sourceID)
}

// them is the pronoun for r's files.
func (r ReplacedFiles) them() string {
	if len(r.Paths) == 1 {
		return "it"
	}
	return "them"
}

// verifyNote is verify's grouped row note.
func (r ReplacedFiles) verifyNote() string {
	return fmt.Sprintf("%s, so lmm leaves %s in place: %s", r.lead(), r.them(), r.sample(replacedSampleSize))
}

// planNote is a deploy-direction plan's sentence: the files will be kept,
// and the game will not get the mod's version of them (toVersion, when the
// plan moves the mod to one) until they are restored.
func (r ReplacedFiles) planNote(toVersion string) string {
	what := "the mod's own files"
	if toVersion != "" {
		what = "v" + strings.TrimPrefix(toVersion, "v")
	}
	they := "they are"
	if len(r.Paths) == 1 {
		they = "it is"
	}
	return fmt.Sprintf("%s, and will be kept; the game will not get %s until %s restored (%s)",
		r.lead(), what, they, restoreCommand(r.SourceID, r.ModID))
}

// removalPlanNote is a plan's sentence for a mod it takes down: the files
// will be left in place.
func (r ReplacedFiles) removalPlanNote() string {
	return fmt.Sprintf("%s, and will be left in place", r.lead())
}

// resultNote is a deploy-direction result's sentence: the files were kept.
func (r ReplacedFiles) resultNote() string {
	return fmt.Sprintf("%s, so lmm kept %s and the game still has %s: %s - %s puts lmm's files back",
		r.lead(), r.them(), r.them(), r.sample(replacedSampleSize), restoreCommand(r.SourceID, r.ModID))
}

// removalNote is a removal's sentence: the files were left in place.
func (r ReplacedFiles) removalNote() string {
	return fmt.Sprintf("%s, so lmm left %s in place: %s", r.lead(), r.them(), r.sample(replacedSampleSize))
}

// replacedPathOf is rel as a ReplacedPath.
func replacedPathOf(rel domain.DeployPath) ReplacedPath {
	return ReplacedPath{Path: relOf(rel), Root: rootOf(rel)}
}

// replacedGroups builds ReplacedFiles groups in first-seen mod order.
type replacedGroups struct {
	order []string
	by    map[string]*ReplacedFiles
	seen  map[string]map[domain.DeployPath]bool
}

// add puts rel on the group of the mod sourceID/modID (named name).
func (g *replacedGroups) add(sourceID, modID, name string, rel domain.DeployPath, changed bool) {
	if g.by == nil {
		g.by = map[string]*ReplacedFiles{}
		g.seen = map[string]map[domain.DeployPath]bool{}
	}
	key := domain.ModKey(sourceID, modID)
	grp, ok := g.by[key]
	if !ok {
		grp = &ReplacedFiles{SourceID: sourceID, ModID: modID, ModName: name}
		g.by[key] = grp
		g.seen[key] = map[domain.DeployPath]bool{}
		g.order = append(g.order, key)
	}
	if grp.ModName == "" {
		grp.ModName = name
	}
	if g.seen[key][rel] {
		return
	}
	g.seen[key][rel] = true
	grp.Paths = append(grp.Paths, replacedPathOf(rel))
	grp.Changed = grp.Changed || changed
}

// list is the groups, each with its paths sorted and note set by note.
func (g *replacedGroups) list(note func(ReplacedFiles) string) []ReplacedFiles {
	if len(g.order) == 0 {
		return nil
	}
	out := make([]ReplacedFiles, 0, len(g.order))
	for _, key := range g.order {
		grp := *g.by[key]
		slices.SortFunc(grp.Paths, func(a, b ReplacedPath) int {
			return strings.Compare(a.String(), b.String())
		})
		if note != nil {
			grp.Note = note(grp)
		}
		out = append(out, grp)
	}
	return out
}

// isReplacement reports whether a judgement is a file lmm recorded
// deploying that was replaced or changed outside it - the #683 group: a
// link replaced by something else, or a copy or hard link whose content
// changed. Anything else the judge keeps - a file it could not check, a
// link where lmm deployed a copy, content lmm has no record of, a hard
// link whose edit reached the mod's cache (whose remedy is a reinstall,
// not a restore) - is reported on its own, with its own reason. changed
// is set for a copy or hard link whose content changed.
func isReplacement(j deployedJudgement) (ok, changed bool) {
	if j.verdict != deployedUsers || j.unchecked || !j.recorded || j.sharesCache {
		return false, false
	}
	switch j.reason {
	case replacedLinkNote:
		return true, false
	case contentChangedNote, cacheDiffersNote:
		return true, true
	}
	return false, false
}

// isEditedForReacquire is isReplacement for a reset installation that acquires
// the mod's files from its source again (#689 re-review 3): a hard link
// whose edit in place reached the mod's cache is the user's edit too - the
// install no longer links the cache, so its own copy can go in its place.
func isEditedForReacquire(j deployedJudgement) (ok, changed bool) {
	if j.sharesCache && j.verdict == deployedUsers && !j.unchecked && j.recorded {
		return true, true
	}
	return isReplacement(j)
}

// replacedFilesOf reads which of profileName's recorded deployed files,
// under game's current mod_path, lmm judges replaced or changed outside it
// (#683) - verify's deployed-content judgement - grouped per mod. mods
// selects the mods to look at, and names them; a recorded file of any other
// mod is not read. A file the profile's overrides replace (#630) is the
// profile's own choice and never listed.
//
// A file another game whose mod directory overlaps game's records is never
// listed: it may be that game's own deployment, and a restore must never
// write over it.
//
// estimate is a plan's: on a filesystem with no trustworthy inode change
// time, a copy whose size and mtime are what lmm recorded is taken as
// lmm's without hashing it (deployedJudge.estimate), so a deploy, update,
// switch or apply plan does not hash every deployed copy. A restore, which
// overwrites what it lists, passes false.
//
// A read failure is returned: a plan that cannot say what it keeps fails
// rather than claim it keeps nothing.
func (s *Service) replacedFilesOf(ctx context.Context, game *domain.Game, profileName string, mods []domain.InstalledMod, note func(ReplacedFiles) string, estimate bool) ([]ReplacedFiles, error) {
	return s.replacedFilesJudged(ctx, game, profileName, mods, note, estimate, nil, func(_ domain.DeployPath, j deployedJudgement) (bool, bool) {
		return isReplacement(j)
	})
}

// replacedFilesLeaving is replacedFilesOf for a plan that moves some mods
// off their cached copy (leaves): a file the user edited through lmm's link
// to that copy becomes a file of its own then (keepLinkedEdits, #702), so
// the plan lists it too.
func (s *Service) replacedFilesLeaving(ctx context.Context, game *domain.Game, profileName string, mods []domain.InstalledMod, leaves func(*domain.InstalledMod) bool, note func(ReplacedFiles) string) ([]ReplacedFiles, error) {
	linked := map[string]map[domain.DeployPath]cache.Edit{}
	for i := range mods {
		if !leaves(&mods[i]) {
			continue
		}
		edits, err := s.editedLinks(ctx, game, profileName, &mods[i])
		if err != nil {
			return nil, err
		}
		if len(edits) > 0 {
			linked[domain.ModKey(mods[i].SourceID, mods[i].ID)] = edits
		}
	}
	return s.replacedFilesJudged(ctx, game, profileName, mods, note, true, linked, func(_ domain.DeployPath, j deployedJudgement) (bool, bool) {
		return isReplacement(j)
	})
}

// replacedFilesJudged is replacedFilesOf with the judgement's test given:
// a reset installation that acquires the mod's files again also counts a hard
// link whose edit reached the cache (isEditedForReacquire). linked, by
// domain.ModKey, are links that count as they are (replacedFilesLeaving).
func (s *Service) replacedFilesJudged(ctx context.Context, game *domain.Game, profileName string, mods []domain.InstalledMod, note func(ReplacedFiles) string, estimate bool, linked map[string]map[domain.DeployPath]cache.Edit, accept func(p domain.DeployPath, j deployedJudgement) (ok, changed bool)) ([]ReplacedFiles, error) {
	if s.db == nil || len(mods) == 0 {
		return nil, nil
	}
	byKey := make(map[string]*domain.InstalledMod, len(mods))
	for i := range mods {
		if !mods[i].External {
			byKey[domain.ModKey(mods[i].SourceID, mods[i].ID)] = &mods[i]
		}
	}
	if len(byKey) == 0 {
		return nil, nil
	}
	rows, err := s.db.ListDeployedFiles(ctx, game.ID, profileName)
	if err != nil {
		return nil, fmt.Errorf("listing %s's deployed files: %w", profileName, err)
	}
	gameCache := s.GetGameCache(game)
	cached := make(map[string]*cachedMod, len(byKey))
	for k, m := range byKey {
		cached[k] = &cachedMod{cache: gameCache, game: game, mod: &m.Mod, method: m.LinkMethod}
	}
	others, err := s.getInstaller(game).otherGamesFor(ctx, game)
	if err != nil {
		return nil, err
	}
	jd := deployedJudge{
		db: s.db, game: game, profile: profileName, cacheRoots: s.cacheRoots(game),
		others: others, estimate: estimate,
		cached: func(st db.DeployedFileState, rel domain.DeployPath) string {
			return cached[domain.ModKey(st.SourceID, st.ModID)].fileFor(st, rel)
		},
	}
	overridden := s.overriddenModFiles(game, profileName)
	var groups replacedGroups
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		m, ok := byKey[domain.ModKey(row.SourceID, row.ModID)]
		if !ok || !judgeableRow(game, row) {
			continue
		}
		dst := deployTarget(game, row.Path)
		if content, ok := overridden.content(row.Path); ok && holdsOverriddenCopy(dst, content) {
			continue
		}
		if _, ok := linked[domain.ModKey(row.SourceID, row.ModID)][row.Path]; ok {
			groups.add(row.SourceID, row.ModID, m.Name, row.Path, true)
			continue
		}
		if !worthJudging(jd, dst) {
			continue
		}
		if _, held := heldElsewhere(others, row.Path, dst); held {
			continue
		}
		j := jd.judge(ctx, row.Path, dst)
		if ok, changed := accept(row.Path, j); ok {
			groups.add(row.SourceID, row.ModID, m.Name, row.Path, changed)
		}
	}
	return groups.list(note), nil
}

// flowReplaced is a switch's or an apply's ReplacedFiles (#683): the
// replaced files profileName - the profile whose files the game directory
// holds - records for each mod the flow takes down (removing) or deploys
// again (deploying, which wins), keyed by domain.ModKey.
//
// to is the version of each mod the flow moves to another one: a file edited
// through lmm's link is kept then too (#702). A mod a flow only takes down,
// or deploys again at its version, keeps its cached copy, edit included.
func (s *Service) flowReplaced(ctx context.Context, game *domain.Game, profileName string, removing, deploying map[string]bool, to map[string]string) ([]ReplacedFiles, error) {
	if profileName == "" || (len(removing) == 0 && len(deploying) == 0) {
		return nil, nil
	}
	installed, err := s.GetInstalledMods(ctx, game.ID, profileName)
	if err != nil {
		return nil, fmt.Errorf("listing %s's installed mods: %w", profileName, err)
	}
	var touched []domain.InstalledMod
	for _, m := range installed {
		k := domain.ModKey(m.SourceID, m.ID)
		if removing[k] || deploying[k] {
			touched = append(touched, m)
		}
	}
	leaves := func(m *domain.InstalledMod) bool {
		v, ok := to[domain.ModKey(m.SourceID, m.ID)]
		return ok && v != m.Version
	}
	return s.replacedFilesLeaving(ctx, game, profileName, touched, leaves, func(r ReplacedFiles) string {
		if deploying[domain.ModKey(r.SourceID, r.ModID)] {
			return r.planNote("")
		}
		return r.removalPlanNote()
	})
}

// judgeableRow reports whether row names a file under game's current
// mod_path that lmm can look at: a local path, and - for a prefix file
// (#636) - a prefix that resolves.
func judgeableRow(game *domain.Game, row db.DeployedPath) bool {
	if !underCurrentRoot(game, row.ModPath) || !filepath.IsLocal(filepath.FromSlash(row.Path.Rel)) {
		return false
	}
	return !row.Path.IsPrefix() || game.PrefixRoot != nil
}

// worthJudging is the cheap pre-check that spares the judge's database
// read for the common case: nothing is at dst, or a link into the game's
// cache is - lmm's own whatever its records say (judgeLink).
func worthJudging(jd deployedJudge, dst string) bool {
	info, err := os.Lstat(dst)
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	if err == nil && info.Mode()&fs.ModeSymlink != 0 && jd.linksIntoCache(dst) {
		return false
	}
	return true
}

// keptReplaced is one file a flow kept because it was replaced or changed
// outside lmm (#683), as the originals store collects them for the flow's
// grouped report.
type keptReplaced struct {
	sourceID, modID, name string
	rel                   domain.DeployPath
	changed               bool
	// deploying: the keep was a deploy's - the mod's file was not put in
	// its place - rather than a removal's.
	deploying bool
}

// noteReplaced puts a kept replaced file on the running flow's grouped
// report (originalsStore.noteReplaced); a flow without a store reports
// nothing, as noteHeld does.
func (i *Installer) noteReplaced(mod *domain.Mod, rel domain.DeployPath, reason string, deploying bool) {
	if i.originals == nil || mod == nil {
		return
	}
	i.originals.noteReplaced(keptReplaced{
		sourceID: mod.SourceID, modID: mod.ID, name: mod.Name, rel: rel,
		changed: reason != replacedLinkNote, deploying: deploying,
	})
}

// replacedReport is a drain's grouping of the kept replaced files: the
// groups a deploy kept files of, and the groups only removals kept.
type replacedReport struct {
	deployed, removed []ReplacedFiles
}

// groupKeptReplaced groups kept per mod: a mod any deploy kept a file of
// is reported as a deploy (its files were not put in place), any other as
// a removal.
func groupKeptReplaced(kept []keptReplaced) replacedReport {
	deploying := map[string]bool{}
	for _, k := range kept {
		if k.deploying {
			deploying[domain.ModKey(k.sourceID, k.modID)] = true
		}
	}
	var dep, rem replacedGroups
	for _, k := range kept {
		g := &rem
		if deploying[domain.ModKey(k.sourceID, k.modID)] {
			g = &dep
		}
		g.add(k.sourceID, k.modID, k.name, k.rel, k.changed)
	}
	return replacedReport{
		deployed: dep.list(ReplacedFiles.resultNote),
		removed:  rem.list(ReplacedFiles.removalNote),
	}
}

// lines is the report as Warnings lines, one per mod.
func (r replacedReport) lines() []string {
	var out []string
	for _, g := range r.deployed {
		out = append(out, g.Note)
	}
	for _, g := range r.removed {
		out = append(out, g.Note)
	}
	return out
}

// takeReplacedFiles is the replaced files the running flow kept in gameID,
// grouped per mod with a result's note (#683) - a deploy's first, then a
// removal's: what a flow's result carries as ReplacedFiles. Drained by the flow's
// takeCaptureWarnings, so it is called after it.
func (s *Service) takeReplacedFiles(gameID string) []ReplacedFiles {
	store := s.originalsStoreFor(gameID)
	if store == nil {
		return nil
	}
	r := store.takeReplacedReport()
	return append(r.deployed, r.removed...)
}

// KeptCause is the kind of reason a removal keeps a PurgeKeptUserFile path
// (#683 review): what a summary counts it under, so "replaced or changed
// outside lmm" is never said of a file lmm could not check, or of one it
// has no record of.
type KeptCause string

// The KeptCause values.
const (
	// KeptCauseReplaced: replaced or changed outside lmm - `lmm mod
	// restore` puts lmm's back.
	KeptCauseReplaced KeptCause = "replaced"
	// KeptCauseUnchecked: the file, its record or its content could not
	// be read, so lmm could not tell whose it is.
	KeptCauseUnchecked KeptCause = "unchecked"
	// KeptCauseUnrecorded: lmm has no record of deploying what is there.
	KeptCauseUnrecorded KeptCause = "unrecorded"
	// KeptCauseHanded: the game's adapter hands the file to the user.
	KeptCauseHanded KeptCause = "handed"
	// KeptCauseYours: any other reason the file is the user's.
	KeptCauseYours KeptCause = "yours"
)

// UserFileCause is k's KeptCause, read from the sentence core wrote in
// Note; "" for a path kept for any reason but PurgeKeptUserFile.
func (k PurgeKeptPath) UserFileCause() KeptCause {
	if k.Reason != PurgeKeptUserFile {
		return ""
	}
	switch {
	case k.Note == "":
		return KeptCauseHanded
	case k.Note == replacedLinkNote, k.Note == contentChangedNote, k.Note == cacheDiffersNote:
		return KeptCauseReplaced
	case strings.Contains(k.Note, "could not be"):
		return KeptCauseUnchecked
	case strings.Contains(k.Note, "lmm has no record of deploying"):
		return KeptCauseUnrecorded
	}
	return KeptCauseYours
}
