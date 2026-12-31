package adapter

import (
	"path/filepath"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
)

// LeftoverAttributor is the optional capability of an adapter whose game's
// mods leave files by a naming convention (#689, design
// docs/plans/2026-12-14-fresh-install-design.md §2): an SKSE plugin's
// Data/SKSE/Plugins/<name>.ini beside its <name>.dll, a BepInEx plugin's
// BepInEx/config/<guid>.cfg. Core's attribution asks it for two things a
// directory's deploy-time baseline cannot answer on its own:
//
//   - which directories are STRUCTURAL - the game's own folders every mod
//     of a kind deploys into, such as Data/SKSE/Plugins or BepInEx/plugins.
//     Core never attributes a leftover there by the baseline alone, even
//     when only one mod deploys into it today;
//   - which leftovers in such a shared directory are one mod's by name.
//
// It is pure, like every adapter: core lists directories and reads the
// deployed files it is asked about (LeftoverRequest.List,
// .AttributeStrings), and
// then judges every claim itself - a claimed path that is another mod's
// deployed file, a profile override, a captured original, a save, a link,
// or a name the directory's baseline holds is never moved.
type LeftoverAttributor interface {
	StructuralDirs
	// AttributeLeftovers names the leftovers req.Mod's files claim by g's
	// conventions, none when it has none.
	AttributeLeftovers(g *domain.Game, req LeftoverRequest) []LeftoverClaim
}

// StructuralDirs is the optional capability of an adapter that knows where
// its game's mods install (#689 review): the folders every mod of a kind
// deploys into - Cyberpunk 2077's archive/pc/mod or r6/scripts, a script
// extender's plugin folder, BepInEx/plugins. Such a folder is never one
// mod's, whoever created it, so attribution (core's leftovers.go) never
// reads a leftover there as a mod's by its baseline: the user drops mods
// of their own in. LeftoverAttributor includes it; an adapter with no
// naming conventions may declare its folders alone. Such a folder also
// stays when a removal empties it, unless lmm created it (#699), so naming
// one here decides that too. Core also treats the
// directory of every file load order the adapter declares as one.
type StructuralDirs interface {
	// StructuralDir reports whether rel, a directory relative to root
	// (slash-separated, "" for the root itself), is one of g's structural
	// directories. Core asks with RootModPath for a directory under the
	// mod_path and with RootInstallPath for one under the install_path
	// (#629's game-root deploys) - both, for a mod_path inside the
	// install_path - so an adapter names each folder relative to the root
	// it knows it by, and answers false for a root it names none under.
	StructuralDir(g *domain.Game, root DeployRoot, rel string) bool
}

// LeftoverRequest is what AttributeLeftovers is asked about. Every path is
// relative to the game's mod_path and slash-separated.
type LeftoverRequest struct {
	// Mod is the deployed files of the mod whose leftovers are wanted.
	Mod []string
	// Others is every other mod's deployed files, in every profile of the
	// game.
	Others []string
	// List returns the names directly in a directory, nil when it does not
	// exist or cannot be read.
	List func(dir string) []string
	// AttributeStrings returns, for the deployed .NET assembly rel, the
	// first argument of each custom attribute whose type is
	// namespace.name and whose constructor takes a string first (#689
	// review A3: read from the assembly's CLI metadata, internal/clrmeta);
	// nil when rel is no assembly or cannot be read.
	AttributeStrings func(rel, namespace, name string) []string
}

// LeftoverClaim is one leftover an adapter attributes to a mod: a file, or
// a directory whose whole subtree is claimed.
type LeftoverClaim struct {
	// Path is the leftover, mod_path-relative and slash-separated.
	Path string
	// Rule names the convention that claims it ("skse-plugin-config"), for
	// the reason core records with it.
	Rule string
}

// GameFolder reports whether root is g's game folder, the root a table of
// game-folder-relative directories (Cyberpunk 2077's, BepInEx's) names its
// folders under: the install_path, or the mod_path when it is the
// install_path, or when no install_path is known.
func GameFolder(g *domain.Game, root DeployRoot) bool {
	switch root {
	case RootInstallPath:
		return true
	case RootModPath:
		return g.InstallPath == "" || filepath.Clean(g.ModPath) == filepath.Clean(g.InstallPath)
	}
	return false
}

// FoldDir reports whether rel, a slash-separated relative directory, is
// one of dirs, case-insensitively - the Windows-authored mods a structural
// table describes spell a folder either way.
func FoldDir(rel string, dirs []string) bool {
	rel = strings.Trim(rel, "/")
	for _, d := range dirs {
		if strings.EqualFold(rel, d) {
			return true
		}
	}
	return false
}
