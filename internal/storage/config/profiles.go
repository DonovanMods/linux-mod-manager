package config

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/safeyaml"

	"go.yaml.in/yaml/v3"
)

// ProfileHookConfigYAML uses pointers to distinguish "not set" from "set to empty"
type ProfileHookConfigYAML struct {
	BeforeAll  *string `yaml:"before_all"`
	BeforeEach *string `yaml:"before_each"`
	AfterEach  *string `yaml:"after_each"`
	AfterAll   *string `yaml:"after_all"`
}

// ProfileHooksYAML is the YAML representation of profile hooks
type ProfileHooksYAML struct {
	Install   ProfileHookConfigYAML `yaml:"install"`
	Uninstall ProfileHookConfigYAML `yaml:"uninstall"`
}

// ProfileConfig is the YAML representation of a profile
type ProfileConfig struct {
	Name       string               `yaml:"name"`
	GameID     string               `yaml:"game_id"`
	Mods       []ModReferenceConfig `yaml:"mods"`
	LinkMethod string               `yaml:"link_method,omitempty"`
	IsDefault  bool                 `yaml:"is_default,omitempty"`
	Hooks      ProfileHooksYAML     `yaml:"hooks,omitempty"`
	Overrides  map[string]string    `yaml:"overrides,omitempty"` // path (relative to game install) -> file content (INI tweaks, etc.)
	// Collection and External are #621's: the collection identity of a
	// profile imported from (or exported as) a collection document, and
	// the items lmm cannot fetch. Both omitempty, so a file without them
	// is unchanged.
	Collection *domain.CollectionInfo          `yaml:"collection,omitempty"`
	External   []domain.CollectionExternalItem `yaml:"external,omitempty"`
	// Plugins is #616's plugin list; omitempty, so a file without one is
	// unchanged.
	Plugins *ProfilePluginsConfig `yaml:"plugins,omitempty"`
	// LoadOrders is #620's file load orders; omitempty, so a file without
	// one is unchanged.
	LoadOrders domain.FileLoadOrders `yaml:"load_orders,omitempty"`
	// KnownConflicts is #668's list of mod pairs whose file conflict is
	// intended; omitempty, so a file without one is unchanged.
	KnownConflicts domain.KnownConflicts `yaml:"known_conflicts,omitempty"`
	// CollectionBaseline is #613's record of what the profile's collection
	// last applied (domain.Profile.CollectionBaseline); omitempty, so a file
	// without one is unchanged.
	CollectionBaseline *CollectionBaselineConfig `yaml:"collection_baseline,omitempty"`
}

// CollectionBaselineConfig is the profile file's `collection_baseline:`
// block.
type CollectionBaselineConfig struct {
	Plugins    *ProfilePluginsConfig `yaml:"plugins,omitempty"`
	Overrides  map[string]string     `yaml:"overrides,omitempty"`
	LoadOrders domain.FileLoadOrders `yaml:"load_orders,omitempty"`
	// Skipped is #657's: the collection's mods the user skipped because
	// their pinned file was gone. Omitted when none, so a file without it
	// is unchanged.
	Skipped []domain.CollectionSkip `yaml:"skipped,omitempty"`
	// KnownConflicts is #668's: the pairs the collection last marked
	// known. Omitted when none.
	KnownConflicts domain.KnownConflicts `yaml:"known_conflicts,omitempty"`
}

// baselineFromConfig is the domain baseline c records; nil records none.
// A present but empty block (`collection_baseline: {}`) is an empty
// baseline, not none: the collection applied nothing beyond its entries.
func baselineFromConfig(c *CollectionBaselineConfig) *domain.CollectionBaseline {
	if c == nil {
		return nil
	}
	b := &domain.CollectionBaseline{Plugins: pluginsFromConfig(c.Plugins), LoadOrders: c.LoadOrders.Clone()}
	if len(c.Overrides) > 0 {
		b.Overrides = maps.Clone(c.Overrides)
	}
	b.Skipped = cloneSkips(c.Skipped)
	b.KnownConflicts = c.KnownConflicts.Clone()
	return b
}

// cloneSkips is a deep copy of skips, nil when there are none.
func cloneSkips(skips []domain.CollectionSkip) []domain.CollectionSkip {
	if len(skips) == 0 {
		return nil
	}
	out := make([]domain.CollectionSkip, len(skips))
	for i, s := range skips {
		out[i] = domain.CollectionSkip{SourceID: s.SourceID, ModID: s.ModID, Pin: *s.Pin.Clone(), Declined: s.Declined}
	}
	return out
}

// baselineConfigOf is b as the profile file writes it: nil for none, and
// an empty block for an empty baseline.
func baselineConfigOf(b *domain.CollectionBaseline) *CollectionBaselineConfig {
	if b == nil {
		return nil
	}
	out := &CollectionBaselineConfig{Plugins: pluginsConfigOf(b.Plugins)}
	if !b.LoadOrders.IsZero() {
		out.LoadOrders = b.LoadOrders.Clone()
	}
	if len(b.Overrides) > 0 {
		out.Overrides = maps.Clone(b.Overrides)
	}
	out.Skipped = cloneSkips(b.Skipped)
	out.KnownConflicts = b.KnownConflicts.Clone()
	return out
}

// sameBaseline reports whether a and b record the same baseline. None
// (nil) and an empty one differ: the file says which.
func sameBaseline(a, b *domain.CollectionBaseline) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Plugins.Equal(b.Plugins) && maps.Equal(a.Overrides, b.Overrides) && a.LoadOrders.Equal(b.LoadOrders) &&
		slices.EqualFunc(a.Skipped, b.Skipped, func(x, y domain.CollectionSkip) bool {
			return x.SourceID == y.SourceID && x.ModID == y.ModID && x.Pin.Version == y.Pin.Version && slices.Equal(x.Pin.FileIDs, y.Pin.FileIDs) &&
				x.Declined == y.Declined
		}) && a.KnownConflicts.Equal(b.KnownConflicts)
}

// ModReferenceConfig is the YAML representation of a mod reference.
//
// Disabled carries #431's per-mod off marker; like Locked it is
// `omitempty`, so a profile file written before the marker existed - and
// every profile whose mods are all enabled - is byte-identical to what
// SaveProfile wrote before, and an older file simply decodes to false
// ("absent means enabled") with no migration step.
type ModReferenceConfig struct {
	SourceID string   `yaml:"source_id"`
	ModID    string   `yaml:"mod_id"`
	Version  string   `yaml:"version,omitempty"`
	FileIDs  []string `yaml:"file_ids,omitempty"`
	Locked   bool     `yaml:"locked,omitempty"`
	Disabled bool     `yaml:"disabled,omitempty"`
	// Category is the #592 user category; `omitempty` for the same reason
	// as Disabled - a file with no user category is unchanged.
	Category string `yaml:"category,omitempty"`
	// ModType is the #607 stated mod type; omitted when empty, so a file
	// without one is unchanged.
	ModType string `yaml:"mod_type,omitempty"`
	// Fomod is the #614 recorded FOMOD choices, a nested block; omitted
	// when none are recorded (domain.FomodChoices.IsZero), so a file with
	// none is unchanged.
	Fomod domain.FomodChoices `yaml:"fomod,omitempty"`
	// FomodFiles is #634's per-file recorded choices, keyed by file id;
	// omitted when none are recorded, so a file without them is unchanged.
	FomodFiles domain.FomodFiles `yaml:"fomod_files,omitempty"`
	// FomodOrder is #634's layer-order hint for FomodFiles; omitted when
	// empty.
	FomodOrder []string `yaml:"fomod_order,omitempty"`
	// FromCollection is #613's marker for an entry the profile's
	// collection brought in (domain.ModReference.FromCollection); omitted
	// when false, so a file without it is unchanged.
	FromCollection bool `yaml:"from_collection,omitempty"`
	// SubstitutedFor is #657's record of the gone pin a collection entry's
	// current file stands in for (domain.ModReference.SubstitutedFor);
	// omitted when nil, so a file without it is unchanged.
	SubstitutedFor *domain.CollectionPin `yaml:"substituted_for,omitempty"`
	// Todo is #660's record of why a collection item is not installed
	// (domain.ModReference.Todo); omitted when nil, so a file without it
	// is unchanged.
	Todo *domain.CollectionTodo `yaml:"todo,omitempty"`
	// PendingInstall is #687's record of an entry a profile import saved
	// without installing (domain.ModReference.PendingInstall); omitted when
	// false, so a file without it is unchanged.
	PendingInstall bool `yaml:"pending_install,omitempty"`
	// FileList and Patches are #610's exact file lists and binary patches,
	// keyed by file id; omitted when empty, so a file without them is
	// unchanged.
	FileList domain.FileLists   `yaml:"file_list,omitempty"`
	Patches  domain.FilePatches `yaml:"patches,omitempty"`
}

// parseProfileHooks converts YAML hooks to domain types, tracking which were explicitly set
func parseProfileHooks(yaml ProfileHooksYAML) (domain.GameHooks, domain.GameHooksExplicit) {
	hooks := domain.GameHooks{}
	explicit := domain.GameHooksExplicit{}

	// Install hooks
	if yaml.Install.BeforeAll != nil {
		hooks.Install.BeforeAll = ExpandPath(*yaml.Install.BeforeAll)
		explicit.Install.BeforeAll = true
	}
	if yaml.Install.BeforeEach != nil {
		hooks.Install.BeforeEach = ExpandPath(*yaml.Install.BeforeEach)
		explicit.Install.BeforeEach = true
	}
	if yaml.Install.AfterEach != nil {
		hooks.Install.AfterEach = ExpandPath(*yaml.Install.AfterEach)
		explicit.Install.AfterEach = true
	}
	if yaml.Install.AfterAll != nil {
		hooks.Install.AfterAll = ExpandPath(*yaml.Install.AfterAll)
		explicit.Install.AfterAll = true
	}

	// Uninstall hooks
	if yaml.Uninstall.BeforeAll != nil {
		hooks.Uninstall.BeforeAll = ExpandPath(*yaml.Uninstall.BeforeAll)
		explicit.Uninstall.BeforeAll = true
	}
	if yaml.Uninstall.BeforeEach != nil {
		hooks.Uninstall.BeforeEach = ExpandPath(*yaml.Uninstall.BeforeEach)
		explicit.Uninstall.BeforeEach = true
	}
	if yaml.Uninstall.AfterEach != nil {
		hooks.Uninstall.AfterEach = ExpandPath(*yaml.Uninstall.AfterEach)
		explicit.Uninstall.AfterEach = true
	}
	if yaml.Uninstall.AfterAll != nil {
		hooks.Uninstall.AfterAll = ExpandPath(*yaml.Uninstall.AfterAll)
		explicit.Uninstall.AfterAll = true
	}

	return hooks, explicit
}

// stringPtrIfExplicit returns a pointer to value when explicit is true (the
// *string-pointer encoding parseProfileHooks decodes: present-but-empty
// means "explicitly disabled", absent means "inherit from game"), or nil
// otherwise - the reverse of parseProfileHooks's per-field decoding.
func stringPtrIfExplicit(value string, explicit bool) *string {
	if !explicit {
		return nil
	}
	return &value
}

// serializeProfileHooks converts domain hooks/explicit-flags back to their
// YAML representation - the reverse of parseProfileHooks, used by
// SaveProfile so a profile's hooks: overrides survive a load/mutate/save
// cycle (#295).
func serializeProfileHooks(hooks domain.GameHooks, explicit domain.GameHooksExplicit) ProfileHooksYAML {
	return ProfileHooksYAML{
		Install: ProfileHookConfigYAML{
			BeforeAll:  stringPtrIfExplicit(hooks.Install.BeforeAll, explicit.Install.BeforeAll),
			BeforeEach: stringPtrIfExplicit(hooks.Install.BeforeEach, explicit.Install.BeforeEach),
			AfterEach:  stringPtrIfExplicit(hooks.Install.AfterEach, explicit.Install.AfterEach),
			AfterAll:   stringPtrIfExplicit(hooks.Install.AfterAll, explicit.Install.AfterAll),
		},
		Uninstall: ProfileHookConfigYAML{
			BeforeAll:  stringPtrIfExplicit(hooks.Uninstall.BeforeAll, explicit.Uninstall.BeforeAll),
			BeforeEach: stringPtrIfExplicit(hooks.Uninstall.BeforeEach, explicit.Uninstall.BeforeEach),
			AfterEach:  stringPtrIfExplicit(hooks.Uninstall.AfterEach, explicit.Uninstall.AfterEach),
			AfterAll:   stringPtrIfExplicit(hooks.Uninstall.AfterAll, explicit.Uninstall.AfterAll),
		},
	}
}

// validateSegment enforces that value is usable as a single path segment:
// non-empty (after trimming whitespace), no path separators ("/" or "\"),
// and no ".." substring. The rule is deliberately conservative — harmless
// values like "foo..bar" or non-escaping subpaths like "a/b" are rejected
// too — because filepath.Join collapses ".." segments, so anything less
// strict risks resolving outside configDir (e.g. "../../evil"). Failures
// wrap sentinel so callers can branch on which field was invalid.
func validateSegment(value string, sentinel error) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%w: value is empty", sentinel)
	}
	if strings.ContainsAny(value, `/\`) || strings.Contains(value, "..") {
		return fmt.Errorf("%w: %q must not contain path separators or \"..\"", sentinel, value)
	}
	return nil
}

// validateProfilePath guards both path segments a profile file path is built
// from: the game ID and the profile name.
func validateProfilePath(gameID, profileName string) error {
	if err := validateSegment(gameID, domain.ErrInvalidGameID); err != nil {
		return err
	}
	return validateSegment(profileName, domain.ErrInvalidProfileName)
}

// LoadProfile reads gameID's profile profileName from
// <configDir>/games/<gameID>/profiles/<profileName>.yaml.
//
// The profile's identity is where its file is, not what the file says
// (#441): Name is profileName and GameID is gameID, whatever the file's own
// `name:` and `game_id:` hold. Every lmm command finds a profile by its file
// name, and SaveProfile writes back to the file Name and GameID name - so a
// hand-copied profile whose `name:` still says the original's is read, and
// written, as the copy, never as the file it was copied from.
// DeclaredProfileName reports a `name:` that disagrees.
func LoadProfile(configDir, gameID, profileName string) (*domain.Profile, error) {
	profilePath, err := ProfilePath(configDir, gameID, profileName)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(profilePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, domain.ErrProfileNotFound
		}
		return nil, fmt.Errorf("reading profile: %w", err)
	}

	var cfg ProfileConfig
	if err := safeyaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parsing profile: %w", err)
	}
	return profileFromConfig(cfg, gameID, profileName)
}

// DeclaredProfileName returns the `name:` gameID's profile profileName's
// file declares - "" when it declares none. It differs from profileName
// only in a hand-copied or hand-renamed file, which LoadProfile reads under
// its file name anyway; a frontend reports the difference (#441).
func DeclaredProfileName(configDir, gameID, profileName string) (string, error) {
	profilePath, err := ProfilePath(configDir, gameID, profileName)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(profilePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", domain.ErrProfileNotFound
		}
		return "", fmt.Errorf("reading profile: %w", err)
	}
	var cfg struct {
		Name string `yaml:"name"`
	}
	if err := safeyaml.Unmarshal(data, &cfg); err != nil {
		return "", fmt.Errorf("parsing profile: %w", err)
	}
	return cfg.Name, nil
}

// profileFromConfig is the domain profile cfg, the document of gameID's
// profile file profileName, describes - named for the file (LoadProfile).
func profileFromConfig(cfg ProfileConfig, gameID, profileName string) (*domain.Profile, error) {
	linkMethod, ok := domain.ParseLinkMethod(cfg.LinkMethod)
	if !ok {
		return nil, fmt.Errorf("%w: profile %q (game %q): link_method %q (valid: %s)",
			domain.ErrInvalidLinkMethod, profileName, gameID, cfg.LinkMethod, domain.ValidLinkMethods)
	}

	profile := &domain.Profile{
		Name:               profileName,
		GameID:             gameID,
		LinkMethod:         linkMethod,
		LinkMethodExplicit: cfg.LinkMethod != "",
		IsDefault:          cfg.IsDefault,
		Mods:               make([]domain.ModReference, len(cfg.Mods)),
	}

	for i, m := range cfg.Mods {
		profile.Mods[i] = domain.ModReference{
			SourceID: m.SourceID,
			ModID:    m.ModID,
			Version:  m.Version,
			FileIDs:  m.FileIDs,
			Locked:   m.Locked,
			Disabled: m.Disabled,
			Category: m.Category,
			ModType:  m.ModType,
			Fomod:    m.Fomod,
			// #634: copied, so the profile's map is its own.
			FomodFiles:     m.FomodFiles.Clone(),
			FomodOrder:     slices.Clone(m.FomodOrder),
			FromCollection: m.FromCollection,
			SubstitutedFor: m.SubstitutedFor.Clone(),
			Todo:           m.Todo.Clone(),
			PendingInstall: m.PendingInstall,
			// #610: copied, so the profile's maps are its own.
			FileList: m.FileList.Clone(),
			Patches:  m.Patches.Clone(),
		}
	}

	profile.Hooks, profile.HooksExplicit = parseProfileHooks(cfg.Hooks)
	if !cfg.Collection.IsZero() {
		profile.Collection = cfg.Collection
	}
	if len(cfg.External) > 0 {
		profile.External = cfg.External
	}
	profile.Plugins = pluginsFromConfig(cfg.Plugins)
	profile.LoadOrders = cfg.LoadOrders.Clone()
	profile.KnownConflicts = cfg.KnownConflicts.Clone()
	profile.CollectionBaseline = baselineFromConfig(cfg.CollectionBaseline)

	if len(cfg.Overrides) > 0 {
		profile.Overrides = make(map[string][]byte)
		for path, content := range cfg.Overrides {
			profile.Overrides[path] = []byte(content)
		}
	}

	return profile, nil
}

// ListProfiles returns all profile names for a game
func ListProfiles(configDir, gameID string) ([]string, error) {
	if err := validateSegment(gameID, domain.ErrInvalidGameID); err != nil {
		return nil, err
	}
	profileDir := filepath.Join(configDir, "games", gameID, "profiles")
	entries, err := os.ReadDir(profileDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading profiles dir: %w", err)
	}

	var profiles []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasSuffix(name, ".yaml") {
			profiles = append(profiles, strings.TrimSuffix(name, ".yaml"))
		}
	}

	return profiles, nil
}

// DeleteProfile removes a profile from disk
func DeleteProfile(configDir, gameID, profileName string) error {
	if err := validateProfilePath(gameID, profileName); err != nil {
		return err
	}
	profilePath := filepath.Join(configDir, "games", gameID, "profiles", profileName+".yaml")
	if err := os.Remove(profilePath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return domain.ErrProfileNotFound
		}
		return fmt.Errorf("deleting profile: %w", err)
	}
	return nil
}

// exportedProfileYAML is the exported profile's wire shape - the YAML DTO
// ExportProfile/ImportProfile marshal, so the hooks block uses the SAME
// *string-pointer encoding a profile file does (#296). domain.
// ExportedProfile carries the hooks as domain types; only their "unset vs
// explicitly disabled" distinction needs the pointer form, which no yaml tag
// on domain.GameHooks could express - hence a DTO here rather than tags
// there. Field order is the file's key order, matching ProfileConfig's:
// hooks sits between link_method and overrides.
//
// Mods stays []domain.ModReference (ModReference's own yaml tags), exactly
// as the pre-#296 export marshaled it - the bytes must not move.
type exportedProfileYAML struct {
	Name       string                `yaml:"name"`
	GameID     string                `yaml:"game_id"`
	Mods       []domain.ModReference `yaml:"mods"`
	LinkMethod string                `yaml:"link_method,omitempty"`
	Hooks      ProfileHooksYAML      `yaml:"hooks,omitempty"`
	Overrides  overridesYAML         `yaml:"overrides,omitempty"`
}

// ExportProfileValue builds profile's portable domain.ExportedProfile
// value: exactly the fields ExportProfile marshals to YAML (LinkMethod only
// when explicit, Overrides as strings), but with Hooks/HooksExplicit left
// as domain.GameHooks/GameHooksExplicit rather than run through the YAML
// DTO's *string-pointer encoding - domain.ExportedProfile's own pair
// already carries the "unset vs explicitly disabled" tri-state, so no
// round trip through the pointer form is needed here. Shared by
// ExportProfile (YAML) and core.Service.ExportProfile (`lmm profile export
// --json`, #309) so the two document formats cannot drift apart on what
// counts as "the exported profile".
func ExportProfileValue(profile *domain.Profile) *domain.ExportedProfile {
	exported := SnapshotProfileValue(profile)
	// #660 review: this machine's records are never exported - not in the
	// YAML (their yaml "-" tags), and not in this value either, which
	// `profile export --json` emits.
	for i := range exported.Mods {
		exported.Mods[i].Todo, exported.Mods[i].SubstitutedFor = nil, nil
		exported.Mods[i].PendingInstall = false // #687
	}
	return exported
}

// SnapshotProfileValue is ExportProfileValue keeping this machine's records
// - each mod's to-do (#660) and the gone pin a substitute stands in for
// (#657): a snapshot is this machine's own state, and a restore must put
// them back. Its Mods are a copy, never profile's own slice.
func SnapshotProfileValue(profile *domain.Profile) *domain.ExportedProfile {
	var linkMethod string
	if profile.LinkMethodExplicit {
		linkMethod = profile.LinkMethod.String()
	}
	var overrides map[string]string
	if len(profile.Overrides) > 0 {
		overrides = make(map[string]string, len(profile.Overrides))
		for path, content := range profile.Overrides {
			overrides[path] = string(content)
		}
	}
	mods := slices.Clone(profile.Mods)
	return &domain.ExportedProfile{
		Name:          profile.Name,
		GameID:        profile.GameID,
		Mods:          mods,
		LinkMethod:    linkMethod,
		Overrides:     overrides,
		Hooks:         profile.Hooks,
		HooksExplicit: profile.HooksExplicit,
		Collection:    collectionOrNil(profile.Collection),
		External:      profile.External,
		Plugins:       profile.Plugins.Clone(),
		LoadOrders:    profile.LoadOrders.Clone(),
		// #668: the known conflicts travel with the profile's mods - a
		// snapshot restores them, and `profile export --json` shows them.
		KnownConflicts: profile.KnownConflicts.Clone(),
	}
}

// collectionOrNil is c, or nil when it records nothing - so an empty
// collection block is never written or emitted.
func collectionOrNil(c *domain.CollectionInfo) *domain.CollectionInfo {
	if c.IsZero() {
		return nil
	}
	return c
}

// ExportProfile exports a profile to a portable format
func ExportProfile(profile *domain.Profile) ([]byte, error) {
	exported := ExportProfileValue(profile)

	// yaml.v3 omits a zero struct under omitempty, so a profile with no
	// explicit override writes no hooks: key at all and its export stays
	// byte-identical to every export made before #296.
	data, err := yaml.Marshal(&exportedProfileYAML{
		Name:       exported.Name,
		GameID:     exported.GameID,
		Mods:       exported.Mods,
		LinkMethod: exported.LinkMethod,
		Hooks:      serializeProfileHooks(exported.Hooks, exported.HooksExplicit),
		Overrides:  exported.Overrides,
	})
	if err != nil {
		return nil, fmt.Errorf("marshaling exported profile: %w", err)
	}

	return data, nil
}

// ImportProfile imports a profile from portable format
func ImportProfile(data []byte) (*domain.Profile, error) {
	var wire exportedProfileYAML
	if err := safeyaml.Unmarshal(data, &wire); err != nil {
		return nil, fmt.Errorf("parsing exported profile: %w", err)
	}

	exported := domain.ExportedProfile{
		Name:       wire.Name,
		GameID:     wire.GameID,
		Mods:       wire.Mods,
		LinkMethod: wire.LinkMethod,
		Overrides:  wire.Overrides,
	}
	// A profile's collection: and external: blocks (#621) are neither
	// written nor read by this pair (review S4): a version-0 document never
	// carried them legitimately, and a stranger's copy would be unsanitised
	// and uncapped. The collection import sets them itself, from a document
	// it has checked (core's PlanCollectionImport).
	// An export with no hooks: key (every export made before #296 included)
	// decodes to all-nil pointers, so nothing is marked explicit and the
	// profile keeps inheriting the game's hooks - the pre-#296 behaviour.
	exported.Hooks, exported.HooksExplicit = parseProfileHooks(wire.Hooks)

	linkMethod, ok := domain.ParseLinkMethod(exported.LinkMethod)
	if !ok {
		return nil, fmt.Errorf("%w: imported profile %q (game %q): link_method %q (valid: %s)",
			domain.ErrInvalidLinkMethod, exported.Name, exported.GameID, exported.LinkMethod, domain.ValidLinkMethods)
	}

	p := &domain.Profile{
		Name:               exported.Name,
		GameID:             exported.GameID,
		Mods:               exported.Mods,
		LinkMethod:         linkMethod,
		LinkMethodExplicit: exported.LinkMethod != "",
		Hooks:              exported.Hooks,
		HooksExplicit:      exported.HooksExplicit,
	}
	if len(exported.Overrides) > 0 {
		p.Overrides = make(map[string][]byte)
		for path, content := range exported.Overrides {
			p.Overrides[path] = []byte(content)
		}
	}
	return p, nil
}

// ProfileFromExported is ExportProfileValue's inverse: the *domain.Profile
// an exported document describes.
//
// It exists for `lmm snapshot restore` (#350), which has to put a recorded
// profile document back on disk without going through the YAML round trip
// ImportProfile performs - the snapshot stores the document as JSON, and
// re-serialising it to YAML just to parse it again would make a snapshot's
// fidelity depend on the YAML DTO's own lossiness. Keeping the two
// functions adjacent is what stops them drifting: a field added to one
// must be answered in the other, and profiles_test.go round-trips them.
//
// IsDefault is NOT part of the exported document (it never was - an export
// is portable, and "is this game's default" is local state), so it is left
// zero here and the caller preserves the live profile's own value.
func ProfileFromExported(exported *domain.ExportedProfile) *domain.Profile {
	if exported == nil {
		return nil
	}
	profile := &domain.Profile{
		Name:           exported.Name,
		GameID:         exported.GameID,
		Mods:           exported.Mods,
		Hooks:          exported.Hooks,
		HooksExplicit:  exported.HooksExplicit,
		Collection:     collectionOrNil(exported.Collection),
		External:       exported.External,
		Plugins:        exported.Plugins.Clone(),
		LoadOrders:     exported.LoadOrders.Clone(),
		KnownConflicts: exported.KnownConflicts.Clone(),
	}
	// LinkMethod is only carried when it was EXPLICIT: ExportProfileValue
	// writes it as "" otherwise, and turning "" into a phantom symlink
	// override is exactly what SaveProfile's own LinkMethodExplicit guard
	// exists to prevent.
	if exported.LinkMethod != "" {
		if method, ok := domain.ParseLinkMethod(exported.LinkMethod); ok {
			profile.LinkMethod, profile.LinkMethodExplicit = method, true
		}
	}
	if len(exported.Overrides) > 0 {
		profile.Overrides = make(map[string][]byte, len(exported.Overrides))
		for path, content := range exported.Overrides {
			profile.Overrides[path] = []byte(content)
		}
	}
	return profile
}
