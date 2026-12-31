package core

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/source"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/config"
)

// ModDetail is everything both interfaces need to render a mod's full detail:
// the source-side metadata plus, when the mod is installed in the named
// profile, its local install state. Composed here rather than in each caller
// because the install state spans three stores - the DB row (version,
// policy), the profile YAML (lock), and the game config (pak conversion
// eligibility) - and frontends are thin adapters over core, so no frontend
// re-derives that join for itself (#86).
type ModDetail struct {
	// Mod.Description carries a source's raw markup (e.g. NexusMods HTML)
	// all the way through, including on the wire (`--json`) - existing,
	// accepted precedent (#86). A future HTML renderer (e.g. `lmm serve`)
	// MUST sanitize it before ever trusting it as safe markup
	// (`html/template.HTML`); Go's default auto-escaping neutralizes it as
	// plain text, which is safe but drops the mod's formatting.
	Mod       *domain.Mod      `json:"mod,omitempty"`
	Installed *InstalledDetail `json:"installed,omitempty"`
	// DescriptionText is Mod.Description with its markup stripped, through
	// the same CleanChangelog path `lmm mod show` has always printed it
	// through (#342). It exists because the raw field above cannot be
	// rendered safely by a frontend that escapes its output - the web UI
	// showed the reader "<p>Adds bigger backpacks.</p>" verbatim - and
	// re-implementing the cleaner in a frontend would put core logic in an
	// adapter. Paragraph breaks survive as newlines; nothing else does.
	//
	// omitzero: a mod with no description adds no key. The raw
	// Mod.Description is untouched and stays the field a `--json` consumer
	// that wants the markup reads.
	DescriptionText string `json:"description_text,omitzero"`
	// Changelog is populated best-effort from the source's optional
	// source.ChangelogProvider capability (#87) - absent when the source
	// does not implement it, or when it has nothing to report. A provider
	// error never fails ModDetail; it lands in Notes instead. Unlike
	// Mod.Description above, source.ChangelogProvider's contract requires
	// plain text, so this field never needs its own sanitization pass.
	Changelog string `json:"changelog,omitzero"`
	// HasSetAside reports that files of this mod are in lmm's set-aside store
	// - a reset installation's (#689), or ones the user edited (#702) -
	// installed or not, so
	// the web UI offers "Restore set-aside files…" (`lmm mod
	// restore-set-aside`). omitzero.
	HasSetAside bool `json:"has_set_aside,omitzero"`
	// Notes carries non-fatal degradations (currently: a failed changelog
	// fetch) - populated only when something best-effort didn't work, never
	// present on a clean fetch.
	Notes []string `json:"notes,omitempty"`
}

// InstalledDetail is the local install state. Nil on ModDetail when the mod
// is not installed in the profile - an ordinary state, not an error.
type InstalledDetail struct {
	Version string `json:"version"`
	// DisplayVersion is the installed row's domain.Mod.DisplayVersion
	// (#458).
	DisplayVersion string              `json:"display_version,omitempty"`
	Profile        string              `json:"profile"`
	UpdatePolicy   domain.UpdatePolicy `json:"update_policy"`
	Locked         bool                `json:"locked"`
	LockedVersion  string              `json:"locked_version,omitempty"`
	// LockedByCollection reports that the lock is the profile's
	// collection's (#667), as ModListing.LockedByCollection does: unlocking
	// the mod takes it out of the collection's hands. omitzero.
	LockedByCollection bool `json:"locked_by_collection,omitzero"`
	// ConvertPaks is nil when pak conversion does not apply to this mod at
	// all (not a merge-compile game, or no pak merge source) - distinct from
	// a non-nil pointer to false, which means "applies, and is off".
	ConvertPaks *bool `json:"convert_paks,omitempty"`

	// External and ExternalPath mirror the installed row's own two fields
	// (#269), so `lmm mod show` and the SPA's mod page can render
	// "Managed by: Steam Workshop (<path>)" - and hide the deploy, disable,
	// rollback and relink actions - without a second lookup.
	External     bool   `json:"external,omitzero"`
	ExternalPath string `json:"external_path,omitempty"`
	// ManagedElsewhere and ManagedBy mirror the row's #684 fields: the mod
	// is managed by another program (External is true too), named by the
	// user's note. omitzero/omitempty.
	ManagedElsewhere bool   `json:"managed_elsewhere,omitzero"`
	ManagedBy        string `json:"managed_by,omitempty"`
	// UpdatedAt is when the source published the revision that is
	// INSTALLED - distinct from Mod.UpdatedAt above, which describes the
	// revision the source has NOW. The two differ exactly when an update is
	// available. It is what a human-facing surface prints as the installed
	// version for a mod whose Version is not a readable string (#269: a
	// Steam Workshop item's version identity is a 19-digit content id).
	// omitzero: absent for a row installed before lmm recorded the date.
	UpdatedAt time.Time `json:"updated_at,omitzero"`
	// SkippedVersion is the update version the user skipped (#542) - the
	// installed row's own field - so the full mod page can say so and offer
	// Unskip. omitempty.
	SkippedVersion string `json:"skipped_version,omitempty"`
	// EffectiveCategory and CategorySource are the mod's category as the mod
	// list groups it (#592, ModListing's pair): the profile ref's user
	// category, else the installed row's stored source category name.
	// ModDetail.Mod.CategoryName is the source's name as fetched just now,
	// which a later update check records on the row. omitempty.
	EffectiveCategory string `json:"effective_category,omitempty"`
	CategorySource    string `json:"category_source,omitempty"`
	// Fomod reports a mod installed through a FOMOD installer (#615): the
	// choices its profile reference records, so the full mod page can offer
	// "Reconfigure installer…" (`lmm mod fomod`). Nil for any other mod.
	Fomod *domain.FomodChoices `json:"fomod,omitempty"`
	// FomodFiles are the per-file choices of a mod whose files each carry
	// an installer (#634), by file id; Fomod is then present and empty.
	// Absent for every other mod.
	FomodFiles domain.FomodFiles `json:"fomod_files,omitempty"`
	// FomodNotRun reports a FOMOD mod installed before lmm ran FOMOD
	// installers (#614, Service.IsLegacyFomodInstall): the archive's raw
	// contents, every option at once, are what is deployed. It keeps
	// working as it always did; reconfiguring it runs its installer.
	// omitzero.
	FomodNotRun bool `json:"fomod_not_run,omitzero"`
}

// ModDetail fetches modID from sourceID and joins whatever local install
// state exists for it in profile. The source fetch is a live network call for
// remote sources (Service.GetMod does not cache), so callers on a UI thread
// must run this off the render path.
//
// A mod whose source no registry answers for - an `lmm import`ed mod under
// domain.SourceLocal, or one whose source has since been unregistered - is
// described from its installed row (#447): that row is everything lmm knows
// about it, and a detail view of an installed mod must not fail for want of
// a catalog entry nobody can serve.
//
// It is a read, with one write (#627): when the source says explicitly that
// it serves the mod through its API (domain.Mod.Distributable), the mod's
// manual-only record is cleared, as an update check clears it. Unlike the
// check, ModDetail gives no notice of it - the document simply no longer
// says manual_only. Every reader of the source's metadata clears on its
// word, and a detail view has no place for a one-time "available again".
func (s *Service) ModDetail(ctx context.Context, game *domain.Game, profile, sourceID, modID string) (*ModDetail, error) {
	mod, err := s.GetMod(ctx, sourceID, game.ID, modID)
	liveSource := err == nil
	if err != nil {
		if _, regErr := s.GetSource(sourceID); regErr == nil {
			// #539: GetMod's own ModNotInCatalogError already says it.
			var gone *ModNotInCatalogError
			if errors.As(err, &gone) {
				return nil, err
			}
			return nil, fmt.Errorf("mod not found: %w", err)
		}
		row, rowErr := s.GetInstalledMod(ctx, sourceID, modID, game.ID, profile)
		if rowErr != nil {
			return nil, fmt.Errorf("mod not found: %w", err)
		}
		installedMod := row.Mod
		mod = &installedMod
	}
	if liveSource {
		s.resolveAuthorNames(ctx, sourceID, mod)
	}
	detail := &ModDetail{Mod: mod}
	// #627: a source that says it serves the mod clears lmm's record first.
	if liveSource && explicitlyDistributable(mod) {
		s.clearManualOnly(ctx, game.ID, sourceID, modID)
	}
	// #543: the source's own classification, or a refusal lmm recorded -
	// installed or not, since a refused install is when the user looks.
	mod.ManualOnly = mod.ManualOnly || s.manualOnlyRecorded(ctx, game.ID, sourceID, modID)
	s.fillModDescription(ctx, sourceID, game, mod)
	detail.DescriptionText = CleanChangelog(mod.Description)
	detail.HasSetAside = s.HasSetAside(game.ID, sourceID, modID)
	detail.Changelog, detail.Notes = s.modChangelog(ctx, sourceID, game, modID, mod.Version)

	// Only a genuine "not installed" - the ordinary case for a mod browsed
	// from search - omits the Installed block. Any other failure is a real
	// DB error and must surface rather than masquerade as an uninstalled
	// mod, which the user cannot tell apart from an absence (#236).
	installed, err := s.GetInstalledMod(ctx, sourceID, modID, game.ID, profile)
	switch {
	case errors.Is(err, domain.ErrModNotFound):
		s.stampDisplayVersion(mod, false) // #458
		return detail, nil
	case err != nil:
		return nil, fmt.Errorf("loading installed mod: %w", err)
	}

	s.stampDisplayVersion(mod, installed.SourceExternal()) // #458
	info := &InstalledDetail{
		DisplayVersion:   installed.DisplayVersion,
		Version:          installed.Version,
		Profile:          profile,
		UpdatePolicy:     installed.UpdatePolicy,
		External:         installed.External,
		ExternalPath:     installed.ExternalPath,
		ManagedElsewhere: installed.ManagedElsewhere,
		ManagedBy:        installed.ManagedBy,
		UpdatedAt:        installed.UpdatedAt,
		SkippedVersion:   installed.SkippedVersion,
	}
	if game.DeployMode == domain.DeployCompile && s.ModHasPakMergeSource(game, installed) {
		v := installed.ConvertPaks
		info.ConvertPaks = &v
	}
	// Lock lives in the profile YAML, not the DB. A load failure degrades to
	// "unlocked" rather than failing the call - same as doModShow, which
	// ignores this error.
	userCategory := ""
	var inputs map[string]domain.TreeInputs // #644: the ref's file lists and patches
	if prof, perr := config.LoadProfile(s.ConfigDir(), game.ID, profile); perr == nil {
		if ref := prof.FindRef(sourceID, modID); ref != nil {
			if ref.Locked {
				info.Locked = true
				info.LockedVersion = ref.Version
				info.LockedByCollection = ref.FromCollection
			}
			userCategory = ref.Category
			inputs = refTreeInputs(ref)
			if !ref.Fomod.IsZero() {
				choices := ref.Fomod
				info.Fomod = &choices
			}
			info.FomodFiles = ref.FomodFiles.Clone()
			if info.Fomod == nil && info.FomodFiles != nil {
				info.Fomod = &domain.FomodChoices{Steps: []domain.FomodStepChoice{}}
			}
		}
	}
	info.FomodNotRun = s.IsLegacyFomodInstall(game, installed)
	if info.Fomod == nil && (installerTree(installed, inputs) || info.FomodNotRun) {
		// A FOMOD install whose profile lost its choices (an older lmm
		// dropped the key on a rewrite), or one installed before lmm ran
		// FOMOD installers (its cache entry is the raw installer archive),
		// can still be reconfigured (#615).
		info.Fomod = &domain.FomodChoices{Steps: []domain.FomodStepChoice{}}
	}
	info.EffectiveCategory, info.CategorySource = effectiveCategory(userCategory, installed.CategoryName)
	detail.Installed = info
	return detail, nil
}

// fillModDescription best-effort completes mod.Description from sourceID's
// optional source.DescriptionFetcher capability (#246), in place. It is
// ModDetail's ONLY caller by design: the fetch is a second round trip per
// mod, which is affordable for the one mod a detail view shows and is not
// affordable for a search page or an update check (see
// source.DescriptionFetcher's own doc comment).
//
// Three things make it a no-op: a source that does not implement the
// interface, a mod that already carries a description (nothing to complete,
// so nothing worth a round trip), and a fetch that returns empty. A fetch
// that FAILS degrades to leaving the field empty and logs at Warn - unlike
// modChangelog's Note, because Description is a field of the mod document
// itself rather than a ModDetail decoration, and inventing a note about an
// empty field would put a degradation message on the wire where a frontend
// would have to render it next to the description it is about.
func (s *Service) fillModDescription(ctx context.Context, sourceID string, game *domain.Game, mod *domain.Mod) {
	if mod == nil || mod.Description != "" {
		return
	}
	src, err := s.registry.Get(sourceID)
	if err != nil {
		return
	}
	fetcher, ok := src.(source.DescriptionFetcher)
	if !ok {
		return
	}

	sourceGameID := game.ID
	if id, ok := game.SourceIDs[sourceID]; ok && id != "" {
		sourceGameID = id
	}

	description, err := fetcher.Description(ctx, sourceGameID, mod.ID)
	if err != nil {
		s.logger().Warn("fetching mod description failed",
			"source_id", sourceID, "mod_id", mod.ID, "err", err)
		return
	}
	mod.Description = domain.SanitizeText(description) // #594
}

// modChangelog best-effort fetches modID's changelog text from sourceID's
// optional source.ChangelogProvider capability (#87) - the same
// registry-lookup + type-assert pattern GetMod uses for the sourceID ->
// source-specific game ID mapping. A source that doesn't implement the
// capability, or a live call failure, both degrade to an empty changelog:
// the failure additionally appends a Note rather than propagating, since a
// changelog is decoration on ModDetail, not something callers should have
// to handle as an error.
func (s *Service) modChangelog(ctx context.Context, sourceID string, game *domain.Game, modID, version string) (changelog string, notes []string) {
	src, err := s.registry.Get(sourceID)
	if err != nil {
		return "", nil
	}
	provider, ok := src.(source.ChangelogProvider)
	if !ok {
		return "", nil
	}

	sourceGameID := game.ID
	if id, ok := game.SourceIDs[sourceID]; ok && id != "" {
		sourceGameID = id
	}

	changelog, err = provider.Changelog(ctx, sourceGameID, modID, version)
	if err != nil {
		return "", []string{fmt.Sprintf("changelog unavailable: %v", err)}
	}
	return domain.SanitizeText(changelog), nil // #594
}
