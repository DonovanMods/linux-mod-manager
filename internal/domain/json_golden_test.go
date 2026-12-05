package domain_test

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/fomod"
	"github.com/stretchr/testify/require"
)

// updateJSONGoldens re-records the JSON contract goldens for every
// domain type. Run ONCE:
//
//	go test ./internal/domain/ -run TestJSONGoldens -update-json-goldens
//
// After that the files are frozen: they pin the exact wire shape (snake_case
// keys, enums as text names, nil slices as "[]") that Task 19's json tags
// promise, so any future field/tag change shows up as a diff here instead of
// silently reaching a future JSON frontend. Named -update-json-goldens
// rather than -update: cmd/lmm already registers package-level "-update"
// (verify_golden_test.go) and "-update-modshow" (mod_show_golden_test.go),
// and internal/core registers "-update-events" (events_golden_test.go) -
// Go's flag package panics on a duplicate registration within the same test
// binary, so this name follows that established disambiguation convention.
var updateJSONGoldens = flag.Bool("update-json-goldens", false, "rewrite internal/domain/testdata/json/*.golden")

// fixedTime is the sample timestamp every golden with a time.Time field
// uses, so a golden diff is never just "the clock moved."
var fixedTime = time.Date(2026, 8, 27, 12, 0, 0, 0, time.UTC)

// sampleFomodChoices is a recorded choice set with every shape a golden
// should pin: two same-named options told apart by index, and a group
// answered with nothing picked.
func sampleFomodChoices() domain.FomodChoices {
	second := 1
	return domain.FomodChoices{
		ConfigSHA256: "9f2c4e1d0b8a7c6e5f4d3c2b1a0918273645546372819a0b1c2d3e4f5a6b7c8d",
		Steps: []fomod.StepChoice{{
			Name: "Main Files",
			Groups: []fomod.GroupChoice{
				{Name: "Texture Resolution", Choices: []fomod.OptionChoice{{Name: "2K", Idx: 1}}},
				{Name: "Patches", Choices: []fomod.OptionChoice{{Name: "USSEP", Idx: 0}, {Name: "USSEP", Idx: 2, Index: &second}}},
				{Name: "Extras", Choices: []fomod.OptionChoice{}},
			},
		}},
	}
}

func TestJSONGoldens(t *testing.T) {
	endorsements := int64(500)

	tests := []struct {
		name  string
		value any
	}{
		{
			"mod_file",
			domain.ModFile{
				Path:     "Data/textures/armor/mesh.dds",
				Size:     2048576,
				Checksum: "3b8d5a1f2c9e7d6b4a0f1e2d3c4b5a6978869788978978978978978978978a",
			},
		},
		{
			"downloadable_file",
			domain.DownloadableFile{
				ID:          "file-1",
				Name:        "Main File",
				FileName:    "sample-mod-1.2.3.zip",
				Version:     "1.2.3",
				Size:        104857600,
				IsPrimary:   true,
				Category:    "MAIN",
				Description: "The primary archive for this mod.",
				SHA256:      "d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2",
			},
		},
		{
			// #433: uploaded_at, the file's own date for the install
			// picker, present only when the source reports one.
			"downloadable_file_dated",
			domain.DownloadableFile{
				ID: "file-2", Name: "Main File", FileName: "sample-mod-1.2.4.zip",
				Version: "1.2.4", Size: 1024, IsPrimary: true, Category: "MAIN",
				UploadedAt: time.Date(2026, 9, 1, 8, 30, 0, 0, time.UTC),
			},
		},
		{
			// #680: the MD5 and SHA-1 a source declares beside SHA-256
			// (CurseForge's hashes), omitted when it declares none.
			"downloadable_file_hashes",
			domain.DownloadableFile{
				ID: "file-3", Name: "Main File", FileName: "TradeSkillMaster.zip",
				Version: "4.15.9", Size: 4200, IsPrimary: true, Category: "Release",
				MD5:  "098f6bcd4621d373cade4e832627b4f6",
				SHA1: "a94a8fe5ccb19ba61c4c0873d391e987982fbbd3",
			},
		},
		{
			"mod_reference",
			domain.ModReference{
				SourceID: "nexusmods",
				ModID:    "12345",
				Version:  "2.0.0",
				FileIDs:  []string{"file-1", "file-2"},
				Locked:   true,
			},
		},
		{
			// #592: the user category, omitted when empty (mod_reference
			// above), present when set.
			"mod_reference_category",
			domain.ModReference{SourceID: "nexusmods", ModID: "12345", Version: "2.0.0", Category: "User Interface"},
		},
		{
			// #614: recorded FOMOD choices, in Vortex's choices shape plus
			// lmm's optional index, beside the installer's config hash.
			"mod_reference_fomod",
			domain.ModReference{SourceID: "nexusmods", ModID: "12604", Version: "2.0.0", FileIDs: []string{"37471"}, Fomod: sampleFomodChoices()},
		},
		{
			"fomod_choices",
			sampleFomodChoices(),
		},
		{
			// #634: choices recorded per file, keyed by file id, for a mod
			// whose files each carry an installer.
			"mod_reference_fomod_files",
			domain.ModReference{SourceID: "nexusmods", ModID: "43532", Version: "1.0", FileIDs: []string{"100", "101"},
				FomodFiles: domain.FomodFiles{"100": sampleFomodChoices(), "101": {ConfigSHA256: "cd34", Steps: []fomod.StepChoice{}}}},
		},
		{
			// #634: with the layer-order hint a collection's rules set.
			"mod_reference_fomod_order",
			domain.ModReference{SourceID: "nexusmods", ModID: "43532", Version: "1.0", FileIDs: []string{"100", "101"},
				FomodFiles: domain.FomodFiles{"100": {ConfigSHA256: "ab12", Steps: []fomod.StepChoice{}}, "101": {ConfigSHA256: "cd34", Steps: []fomod.StepChoice{}}},
				FomodOrder: []string{"101", "100"}},
		},
		{
			// #610: an exact file list and binary patches, keyed by the file
			// id they describe; paths as the curator's tool wrote them.
			"mod_reference_file_list_patches",
			domain.ModReference{SourceID: "nexusmods", ModID: "5662", Version: "1.2.0", FileIDs: []string{"120872"},
				FileList: domain.FileLists{"120872": {{Path: `FontSmasher\FontSmasher.dll`, MD5: "a8842e74aa57af6d038d163ef31df62f"}}},
				Patches: domain.FilePatches{"120872": {{Path: `[CP] Animated Furniture and Stuff\content.json`, CRC32: "CABDDFC4",
					SHA256: "0f3c4f2bd9f8c7d1ab2f0e3a0d5c6b7a8e9f0a1b2c3d4e5f6a7b8c9d0e1f2a3b"}}}},
		},
		{
			"file_list_entry",
			domain.FileListEntry{Path: `r6\scripts\BrowserExtension\browser.reds`, MD5: "25aa7b0b0c4d9b7f4f3f6e5a1c2b3d4e"},
		},
		{
			"file_patch",
			domain.FilePatch{Path: `Ridgeside Village\RidgesideVillage\config.json`, CRC32: "A3A75AA6",
				SHA256: "9b1c4f2bd9f8c7d1ab2f0e3a0d5c6b7a8e9f0a1b2c3d4e5f6a7b8c9d0e1f2a3b"},
		},
		{
			// #592: the source's category id (category) beside its name.
			"mod_category_name",
			domain.Mod{ID: "12345", SourceID: "nexusmods", Name: "Sample Mod", Version: "2.0.0", GameID: "skyrimspecialedition",
				Category: "42", CategoryName: "User Interface"},
		},
		{
			// Dependencies is deliberately left nil (no `omitempty` on the
			// tag) to pin that a nil slice marshals as "[]", not "null".
			"mod",
			domain.Mod{
				ID:           "42",
				SourceID:     "nexusmods",
				Name:         "Sample Mod",
				Version:      "1.2.3",
				Author:       "Sample Author",
				Summary:      "A short one-line summary.",
				Description:  "A longer, multi-sentence description of the mod.",
				GameID:       "skyrim-se",
				Category:     "Gameplay",
				Downloads:    15000,
				Endorsements: &endorsements,
				PictureURL:   "https://example.invalid/picture.jpg",
				SourceURL:    "https://example.invalid/mods/42",
				Files: []domain.ModFile{
					{Path: "Data/textures/armor/mesh.dds", Size: 2048576, Checksum: "abc123"},
				},
				Dependencies: nil,
				UpdatedAt:    fixedTime,
			},
		},
		{
			// #543: a mod its source will not serve through the API - the
			// one document shape that carries "manual_only".
			"mod_manual_only",
			domain.Mod{
				ID:         "238222",
				SourceID:   "curseforge",
				Name:       "Opted Out",
				Version:    "2.0",
				GameID:     "432",
				SourceURL:  "https://www.curseforge.com/minecraft/mc-mods/opted-out",
				ManualOnly: true,
			},
		},
		{
			// Files (embedded via Mod) is deliberately left nil this time -
			// Mod's own golden above nils Dependencies instead - so both of
			// Mod's non-omitempty slice fields are pinned as "[]" somewhere
			// in the set.
			"installed_mod",
			domain.InstalledMod{
				Mod: domain.Mod{
					ID:           "42",
					SourceID:     "nexusmods",
					Name:         "Sample Mod",
					Version:      "1.2.3",
					Author:       "Sample Author",
					Summary:      "A short one-line summary.",
					Description:  "A longer, multi-sentence description of the mod.",
					GameID:       "skyrim-se",
					Category:     "Gameplay",
					Downloads:    15000,
					Endorsements: &endorsements,
					PictureURL:   "https://example.invalid/picture.jpg",
					SourceURL:    "https://example.invalid/mods/42",
					Files:        nil,
					Dependencies: []domain.ModReference{{SourceID: "nexusmods", ModID: "99", Version: "1.0.0"}},
					UpdatedAt:    fixedTime,
				},
				ProfileName:     "default",
				UpdatePolicy:    domain.UpdateAuto,
				InstalledAt:     fixedTime,
				LastUpdatedAt:   fixedTime.AddDate(0, 1, 0), // #596
				Enabled:         true,
				Deployed:        true,
				PreviousVersion: "1.2.2",
				PreviousFileIDs: []string{"file-0"},
				LinkMethod:      domain.LinkHardlink,
				FileIDs:         []string{"file-1"},
				AdoptedInPlace:  true,
				ConvertPaks:     true,
			},
		},
		{
			// #269 Tier 1: the same struct for an EXTERNAL mod - a Steam
			// Workshop item lmm tracks but never deploys. Its absences are
			// the contract as much as its two new keys: no file ids (lmm
			// downloaded nothing), no manual_download, and Version is the
			// ACF content id rather than anything human-readable.
			"installed_mod_external",
			domain.InstalledMod{
				Mod: domain.Mod{
					ID:          "3617086610",
					SourceID:    "steamworkshop",
					Name:        "Sample Workshop Item",
					Version:     "7987119735124793734",
					Author:      "76561198000000000",
					Summary:     "An item subscribed in the Steam client.",
					Description: "An item subscribed in the Steam client.",
					GameID:      "space-engineers-2",
					Category:    "Blueprint",
					PictureURL:  "https://example.invalid/preview.jpg",
					SourceURL:   "https://steamcommunity.com/sharedfiles/filedetails/?id=3617086610",
					UpdatedAt:   fixedTime,
				},
				ProfileName:  "default",
				UpdatePolicy: domain.UpdateNotify,
				InstalledAt:  fixedTime,
				Enabled:      true,
				Deployed:     true,
				LinkMethod:   domain.LinkSymlink,
				External:     true,
				ExternalPath: "/home/user/.steam/steam/steamapps/workshop/content/1133870/3617086610",
			},
		},
		{
			// #542: a mod with one pending update skipped - the single key
			// the skip adds, present only while a version is skipped.
			"installed_mod_skipped_version",
			domain.InstalledMod{
				Mod: domain.Mod{
					ID:       "42",
					SourceID: "nexusmods",
					Name:     "Sample Mod",
					Version:  "1.2.3",
					GameID:   "skyrim-se",
				},
				ProfileName:    "default",
				UpdatePolicy:   domain.UpdateNotify,
				InstalledAt:    fixedTime,
				Enabled:        true,
				Deployed:       true,
				LinkMethod:     domain.LinkSymlink,
				SkippedVersion: "1.3.0",
			},
		},
		{
			// The scan row #269's adopt flow is built from: what Steam's
			// own appworkshop manifest says about one installed item.
			"workshop_item",
			domain.WorkshopItem{
				FileID:      "3617086610",
				Path:        "/home/user/.steam/steam/steamapps/workshop/content/1133870/3617086610",
				SizeOnDisk:  572330,
				Manifest:    "7987119735124793734",
				TimeUpdated: 1764767935,
			},
		},
		{
			"update",
			domain.Update{
				InstalledMod: domain.InstalledMod{
					Mod: domain.Mod{
						ID: "42", SourceID: "nexusmods", Name: "Sample Mod", Version: "1.2.2",
						GameID: "skyrim-se", UpdatedAt: fixedTime,
					},
					ProfileName:  "default",
					UpdatePolicy: domain.UpdateNotify,
					InstalledAt:  fixedTime,
					Enabled:      true,
					Deployed:     true,
					LinkMethod:   domain.LinkSymlink,
				},
				NewVersion:         "1.2.3",
				Changelog:          "Fixed a crash on load.",
				FileIDReplacements: map[string]string{"file-0": "file-1"},
				RecompileNeeded:    true,
				RecompileReason:    "base pak updated",
			},
		},
		{
			"game",
			domain.Game{
				ID:                  "skyrim-se",
				Name:                "Skyrim Special Edition",
				InstallPath:         "/home/user/games/skyrim-se",
				ModPath:             "/home/user/games/skyrim-se/Data",
				SourceIDs:           map[string]string{"nexusmods": "skyrimspecialedition", "curseforge": "skyrim-special-edition"},
				LinkMethod:          domain.LinkSymlink,
				LinkMethodExplicit:  true,
				CachePath:           "/home/user/.cache/lmm/skyrim-se",
				Hooks:               domain.GameHooks{Install: domain.HookConfig{BeforeAll: "scripts/before_all.sh"}, Uninstall: domain.HookConfig{AfterAll: "scripts/after_all.sh"}},
				DeployMode:          domain.DeployCompile,
				ConvertPaks:         true,
				ConvertPaksExplicit: true,
			},
		},
		{
			// #359's loader block on its own: the four members, with the
			// two closed enums as their wire NAMES rather than ints.
			"game_loader",
			domain.GameLoader{
				Kind:      domain.LoaderKindBepInEx,
				Version:   "5.4.23.5",
				Runtime:   domain.LoaderRuntimeMono,
				Bootstrap: domain.LoaderBootstrapProton,
			},
		},
		{
			// A BepInEx game: the game-root shape (mod_path IS install_path,
			// #358) plus the loader block, so the ADDITIVE "loader" member's
			// placement in the Game document is pinned. game.golden above is
			// the loaderless case, and stays byte-identical to what it was
			// before this field existed.
			"game_bepinex",
			domain.Game{
				ID:          "lethal-company",
				Name:        "Lethal Company",
				InstallPath: "/home/user/.steam/steam/steamapps/common/Lethal Company",
				ModPath:     "/home/user/.steam/steam/steamapps/common/Lethal Company",
				SourceIDs:   map[string]string{"nexusmods": "lethalcompany"},
				LinkMethod:  domain.LinkSymlink,
				Loader: &domain.GameLoader{
					Kind:      domain.LoaderKindBepInEx,
					Version:   "5.4.23.5",
					Runtime:   domain.LoaderRuntimeMono,
					Bootstrap: domain.LoaderBootstrapProton,
				},
			},
		},
		{
			// #544's curseforge block on its own.
			"game_curse_forge",
			domain.GameCurseForge{GameVersionTypes: []int{67408, 77522}},
		},
		{
			// #544: a CurseForge game that accepts only some of the
			// source's game version types (WoW Classic under CurseForge's
			// one WoW game id). game.golden is the unset case, and stays
			// byte-identical to what it was before this field existed.
			"game_curseforge",
			domain.Game{
				ID:          "wow-classic",
				Name:        "World of Warcraft Classic",
				InstallPath: "/home/user/Games/wow/_classic_era_",
				ModPath:     "/home/user/Games/wow/_classic_era_/Interface/AddOns",
				SourceIDs:   map[string]string{"curseforge": "1"},
				LinkMethod:  domain.LinkSymlink,
				CurseForge:  &domain.GameCurseForge{GameVersionTypes: []int{67408}},
			},
		},
		{
			// #605: a game that names its Wine/Proton prefix and the
			// Windows user inside it. game.golden is the unset case, and
			// stays byte-identical to what it was before these fields
			// existed (both omitempty).
			"game_prefix",
			domain.Game{
				ID:          "skyrim-se",
				Name:        "Skyrim Special Edition",
				InstallPath: "/home/user/Games/Heroic/Skyrim Special Edition",
				ModPath:     "/home/user/Games/Heroic/Skyrim Special Edition/Data",
				SourceIDs:   map[string]string{"nexusmods": "skyrimspecialedition"},
				LinkMethod:  domain.LinkSymlink,
				Prefix:      "/home/user/Games/Heroic/Prefixes/default/Skyrim Special Edition",
				PrefixUser:  "dyoung",
			},
		},
		{
			// #606: `catalog:` names the known-games catalog entry a game
			// is - a GOG or Epic install under a custom id. game.golden is
			// the unset case and stays byte-identical (omitempty).
			"game_catalog",
			domain.Game{
				ID:          "gog-skyrim",
				Name:        "Skyrim Special Edition (GOG)",
				InstallPath: "/home/user/Games/Heroic/Skyrim Special Edition",
				ModPath:     "/home/user/Games/Heroic/Skyrim Special Edition/Data",
				SourceIDs:   map[string]string{"nexusmods": "skyrimspecialedition"},
				LinkMethod:  domain.LinkSymlink,
				Adapter:     "bethesda",
				Catalog:     "skyrim-se",
			},
		},
		{
			// #605: a Steam app whose compatdata prefix exists carries it,
			// as information - the prefix lmm will derive. It is never
			// written to the games.yaml the row configures.
			"detected_game_prefix",
			domain.DetectedGame{
				Detector:    domain.DetectorSteam,
				DetectorID:  "489830",
				SteamAppID:  "489830",
				Slug:        "skyrim-se",
				Name:        "Skyrim Special Edition",
				InstallPath: "/home/user/.steam/steam/steamapps/common/Skyrim Special Edition",
				ModPath:     "/home/user/.steam/steam/steamapps/common/Skyrim Special Edition/Data",
				NexusID:     "skyrimspecialedition",
				Sources:     map[string]string{"nexusmods": "skyrimspecialedition"},
				Known:       true,
				Prefix:      "/home/user/.steam/steam/steamapps/compatdata/489830/pfx",
			},
		},
		{
			// A CURATED candidate: every field the known-games entry
			// supplies, plus #206's "known": true.
			"detected_game",
			domain.DetectedGame{
				Detector:    domain.DetectorSteam,
				DetectorID:  "489830",
				SteamAppID:  "489830",
				Slug:        "skyrim-se",
				Name:        "Skyrim Special Edition",
				InstallPath: "/home/user/.steam/steam/steamapps/common/Skyrim Special Edition",
				ModPath:     "/home/user/.steam/steam/steamapps/common/Skyrim Special Edition/Data",
				NexusID:     "skyrimspecialedition",
				DeployMode:  "extract",
				Sources:     map[string]string{"nexusmods": "skyrimspecialedition"},
				Known:       true,
			},
		},
		{
			// #206's OTHER half, pinned as its own golden because its
			// absences are the contract: an installed game nobody has
			// curated carries the manifest's name, a derived slug and an
			// install path - an EMPTY mod path, no sources, no nexus id,
			// and no "known" member at all (omitzero). A client that reads
			// this row must default the mod path itself and say so.
			"detected_game_unknown",
			domain.DetectedGame{
				Detector:    domain.DetectorSteam,
				DetectorID:  "526870",
				SteamAppID:  "526870",
				Slug:        "satisfactory",
				Name:        "Satisfactory",
				InstallPath: "/home/user/.steam/steam/steamapps/common/Satisfactory",
			},
		},
		{
			// #416: a curated entry that declares the game's mod loader.
			// The catalog answers kind and version only - runtime and
			// bootstrap are facts about a particular installation, which
			// `lmm game show` reads off the game directory - so those two
			// members are absent, and so is `loader` itself on every other
			// detect document (omitempty), which is what keeps the three
			// goldens above byte-identical.
			"detected_game_loader",
			domain.DetectedGame{
				Detector:    domain.DetectorSteam,
				DetectorID:  "892970",
				SteamAppID:  "892970",
				Slug:        "valheim",
				Name:        "Valheim",
				InstallPath: "/home/user/.steam/steam/steamapps/common/Valheim",
				ModPath:     "/home/user/.steam/steam/steamapps/common/Valheim",
				NexusID:     "valheim",
				Sources:     map[string]string{"nexusmods": "valheim"},
				Known:       true,
				Loader:      &domain.GameLoader{Kind: domain.LoaderKindBepInEx, Version: "5.4.23.5"},
			},
		},
		{
			// #412: a curated entry that names the game's ADAPTER. Only a
			// curated entry can - nothing on disk says what a game does
			// with mod content - so `adapter` is absent from every other
			// detect document (omitempty), which is what keeps the goldens
			// above byte-identical. Icarus carries `deploy_mode: compile`
			// beside it: the two coexist for 2.0 (design OQ1), and the
			// catalog states the adapter rather than relying on the
			// migration.
			"detected_game_adapter",
			domain.DetectedGame{
				Detector:    domain.DetectorSteam,
				DetectorID:  "1149460",
				SteamAppID:  "1149460",
				Slug:        "icarus",
				Name:        "Icarus",
				InstallPath: "/home/user/.steam/steam/steamapps/common/Icarus",
				ModPath:     "/home/user/.steam/steam/steamapps/common/Icarus/Icarus/Content/Paks/mods",
				DeployMode:  "compile",
				Adapter:     "icarus",
				Sources:     map[string]string{"icarus": "icarus"},
				Known:       true,
			},
		},
		{
			// #269's detection prefill: an app whose appworkshop manifest
			// declares installed items gets `steamworkshop: <appid>` added
			// to its sources map, and the item count that justified it.
			"detected_game_workshop",
			domain.DetectedGame{
				Detector:      domain.DetectorSteam,
				DetectorID:    "1133870",
				SteamAppID:    "1133870",
				Slug:          "space-engineers-2",
				Name:          "Space Engineers 2",
				InstallPath:   "/home/user/.steam/steam/steamapps/common/SpaceEngineers2",
				ModPath:       "/home/user/.steam/steam/steamapps/common/SpaceEngineers2/Mods",
				Sources:       map[string]string{"steamworkshop": "1133870"},
				Known:         true,
				WorkshopItems: 30,
			},
		},
		{
			// #545: a Battle.net row. Its identity is the detector and the
			// product code - there is no Steam app id, so that member is
			// absent - and it carries the Wine prefix it was found in and
			// the catalog's CurseForge flavor (#544). Its launch prefill is
			// never on the wire (json:"-", like domain.Game's).
			"detected_game_battlenet",
			domain.DetectedGame{
				Detector:    domain.DetectorBattleNet,
				DetectorID:  "wow_classic",
				Slug:        "wow-classic",
				Name:        "World of Warcraft Classic",
				InstallPath: "/home/user/Games/battlenet/drive_c/Program Files (x86)/World of Warcraft/_classic_",
				ModPath:     "/home/user/Games/battlenet/drive_c/Program Files (x86)/World of Warcraft/_classic_/Interface/AddOns",
				Sources:     map[string]string{"curseforge": "1"},
				Known:       true,
				WinePrefix:  "/home/user/Games/battlenet",
				CurseForge:  &domain.GameCurseForge{GameVersionTypes: []int{79434}},
				Launch:      &domain.GameLaunch{Via: "battlenet"},
			},
		},
		{
			// Mods is deliberately left nil to pin "[]" for a load-order
			// list that is genuinely empty for a brand-new profile.
			"profile",
			domain.Profile{
				Name:               "default",
				GameID:             "skyrim-se",
				Mods:               nil,
				Overrides:          map[string][]byte{"config/game.ini": []byte("[General]\nsLanguage=ENGLISH\n")},
				LinkMethod:         domain.LinkHardlink,
				LinkMethodExplicit: true,
				IsDefault:          true,
				Hooks: domain.GameHooks{
					Install:   domain.HookConfig{BeforeAll: "scripts/before_all.sh", BeforeEach: "scripts/before_each.sh", AfterEach: "scripts/after_each.sh", AfterAll: "scripts/after_all.sh"},
					Uninstall: domain.HookConfig{BeforeAll: "scripts/uninstall_before_all.sh"},
				},
				HooksExplicit: domain.GameHooksExplicit{
					Install:   domain.HookExplicitFlags{BeforeAll: true, BeforeEach: true, AfterEach: true, AfterAll: true},
					Uninstall: domain.HookExplicitFlags{BeforeAll: true},
				},
			},
		},
		{
			// Mods is deliberately left nil, mirroring Profile's own golden.
			// The hook pair (#296) mirrors Profile's too, including an
			// explicitly-DISABLED uninstall.after_all - set in
			// HooksExplicit with an empty value in Hooks - which is the
			// distinction the export exists to carry.
			"exported_profile",
			domain.ExportedProfile{
				Name:       "default",
				GameID:     "skyrim-se",
				Mods:       nil,
				LinkMethod: "hardlink",
				Overrides:  map[string]string{"config/game.ini": "[General]\nsLanguage=ENGLISH\n"},
				Hooks: domain.GameHooks{
					Install:   domain.HookConfig{AfterAll: "scripts/after_all.sh"},
					Uninstall: domain.HookConfig{AfterAll: ""},
				},
				HooksExplicit: domain.GameHooksExplicit{
					Install:   domain.HookExplicitFlags{AfterAll: true},
					Uninstall: domain.HookExplicitFlags{AfterAll: true},
				},
			},
		},
		{
			// #668: one known (intended) conflict, a directed mod pair.
			"known_conflict",
			domain.KnownConflict{Winner: "nexusmods:200", Loser: "nexusmods:100", Origin: domain.KnownConflictCollection},
		},
		{
			// #668: an exported profile carries its known conflicts, so a
			// snapshot restores them; absent when there are none.
			"exported_profile_known_conflicts",
			domain.ExportedProfile{
				Name: "default", GameID: "cyberpunk2077",
				KnownConflicts: domain.KnownConflicts{
					{Winner: "nexusmods:200", Loser: "nexusmods:100", Origin: domain.KnownConflictCollection},
					{Winner: "nexusmods:300", Loser: "nexusmods:200", Origin: domain.KnownConflictUser},
				},
			},
		},
		{
			// #621: the collection format's portable game identity.
			"collection_game",
			domain.CollectionGame{
				Name: "Cyberpunk 2077", SteamAppID: "1091500",
				Sources:  map[string]string{"nexusmods": "cyberpunk2077"},
				Versions: []string{"2.5.0.0"},
			},
		},
		{
			// #660: why a collection item is not installed.
			"collection_todo",
			domain.CollectionTodo{Reason: domain.TodoGonePin, Name: "Removed Mod", Detail: "NexusMods no longer offers file 5000",
				FileIDs: []string{"5000", "5001"}, CanSkipFile: true},
		},
		{
			"mod_reference_todo",
			domain.ModReference{SourceID: "nexusmods", ModID: "4044", Version: "2.1", FileIDs: []string{"9000"}, FromCollection: true,
				Todo: &domain.CollectionTodo{Reason: domain.TodoInstallerQuestions, Name: "FSMP", FomodReason: "stale"}},
		},
		{
			// #687: an entry a profile import saved without installing it.
			"mod_reference_pending_install",
			domain.ModReference{SourceID: "curseforge", ModID: "26886", Version: "4.14.2", PendingInstall: true},
		},
		{
			// #657: a gone pin an entry's current file stands in for.
			"collection_pin",
			domain.CollectionPin{Version: "4.3.8a", FileIDs: []string{"733846"}},
		},
		{
			"mod_reference_substituted_for",
			domain.ModReference{SourceID: "nexusmods", ModID: "266", Version: "4.3.9", FileIDs: []string{"800000"}, FromCollection: true,
				SubstitutedFor: &domain.CollectionPin{Version: "4.3.8a", FileIDs: []string{"733846"}}},
		},
		{
			"collection_origin",
			domain.CollectionOrigin{SourceID: "nexusmods", Slug: "iszwwe", Revision: 484, URL: "https://www.nexusmods.com/games/cyberpunk2077/collections/iszwwe", Author: "curator"},
		},
		{
			// #622: the origin of a profile imported from an https address.
			"collection_origin_import_url",
			domain.CollectionOrigin{Author: "curator", ImportURL: "https://example.invalid/shared/coop.lmmc"},
		},
		{
			// #674: with the address's HTTP validators.
			"collection_origin_import_url_validators",
			domain.CollectionOrigin{ImportURL: "https://example.invalid/shared/coop.lmmc", ETag: `W/"5f2b-1a"`, LastModified: "Sun, 22 Nov 2026 10:00:00 GMT"},
		},
		{
			"collection_external_item",
			domain.CollectionExternalItem{Name: "Tool", URL: "https://example.invalid/tool", Instructions: "Install it by hand."},
		},
		{
			// #616: a profile's plugins: block - its order and its rules.
			"profile_plugins",
			domain.ProfilePlugins{
				Order: []domain.PluginEntry{{Name: "SkyUI_SE.esp", Enabled: true}, {Name: "Optional Thing.esp", Enabled: false}},
				Rules: domain.PluginRules{
					Groups:  []domain.PluginGroup{{Name: "Late Loaders", After: []string{"default"}}},
					Plugins: []domain.PluginRule{{Name: "Patch.esp", Group: "Late Loaders", After: []string{"SkyUI_SE.esp"}}},
				},
			},
		},
		{
			"plugin_entry",
			domain.PluginEntry{Name: "Optional Thing.esp", Enabled: false},
		},
		{
			"plugin_rules",
			domain.PluginRules{Plugins: []domain.PluginRule{{Name: "Patch.esp", Req: []string{"Base.esm"}}}},
		},
		{
			"plugin_group",
			domain.PluginGroup{Name: "Late Loaders", After: []string{"default"}},
		},
		{
			"plugin_rule",
			domain.PluginRule{Name: "Patch.esp", Group: "Late Loaders", After: []string{"SkyUI_SE.esp"}, Req: []string{"Base.esm"}},
		},
		{
			"collection_file_ref",
			domain.CollectionFileRef{ID: "123", MD5: "25aa0000000000000000000000000000", Size: 1234567},
		},
		{
			// A profile imported from a collection document: its identity
			// (with the curator's origin) and its unfetchable items.
			"collection_info",
			domain.CollectionInfo{
				ID: "2f8c7a3e-0000-4000-8000-000000000001", Version: 3, Title: "Welcome to Night City",
				Author: "curator", Description: "A curated list.", InstallInstructions: "Run the game once first.",
				Origin: &domain.CollectionOrigin{SourceID: "nexusmods", Slug: "iszwwe", Revision: 484},
			},
		},
		{
			"hook_config",
			domain.HookConfig{
				BeforeAll:  "scripts/before_all.sh",
				BeforeEach: "scripts/before_each.sh",
				AfterEach:  "scripts/after_each.sh",
				AfterAll:   "scripts/after_all.sh",
			},
		},
		{
			"game_hooks",
			domain.GameHooks{
				Install:   domain.HookConfig{BeforeAll: "scripts/install_before_all.sh", AfterAll: "scripts/install_after_all.sh"},
				Uninstall: domain.HookConfig{BeforeAll: "scripts/uninstall_before_all.sh", AfterAll: "scripts/uninstall_after_all.sh"},
			},
		},
		{
			"hook_explicit_flags",
			domain.HookExplicitFlags{BeforeAll: true, BeforeEach: true, AfterEach: true, AfterAll: true},
		},
		{
			"game_hooks_explicit",
			domain.GameHooksExplicit{
				Install:   domain.HookExplicitFlags{BeforeAll: true, BeforeEach: true, AfterEach: true, AfterAll: true},
				Uninstall: domain.HookExplicitFlags{BeforeAll: true},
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
