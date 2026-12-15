# Fresh install (#689)

Renamed to 'reset installation' (`--reset`) by #694.

Status: built on `feat/689-fresh-install`. #692 is the later, fuller
version (ownership of every file a mod touches); nothing here builds it.

A fresh install starts an installed mod over as if it had never been
installed: lmm removes every file its installed version deployed, sets
aside the files the mod made at runtime (settings, logs, caches), asks
its FOMOD installer again as on a first install, and installs the
version again. `lmm mod reinstall <mod-id> --fresh` does that for the
installed version, and `lmm update <mod-id> --fresh` does it for an
update. Without `--fresh`, `lmm mod reinstall` puts the cached files
back and changes nothing else. `lmm mod restore-set-aside <mod-id>`
undoes a set-aside.

lmm never touches save games. The plan's note, the help and the guide all
say so, and attribution never claims a file that looks like a save (§2).

## Owner decisions this design rests on

- **No options.** A fresh install has no `--reask-fomod` and no opt-in for
  files lmm cannot prove are the mod's. The files to be set aside are
  reported in the plan and never asked about.
- **FOMOD as on a first install.** A mod a collection installed
  (`ref.FromCollection`) replays the curator's answers, read back from
  the collection's recipe (§4). Any other FOMOD mod asks again, with
  nothing preselected from the recorded answers (the installer's own
  defaults still apply, as on a first install).
- **Prove before moving.** A file is set aside only when a deploy-time
  baseline or an adapter's naming convention proves it is the mod's.
  Everything else stays, and the plan says once from when lmm has been
  tracking.
- **Set aside, never delete.** Files are moved to a set-aside store with
  a manifest. `lmm mod restore-set-aside` puts them back.
- **One term.** "Set aside" everywhere: help, guide, plan and result.
  `lmm mod restore` and `lmm mod restore-set-aside` name each other in a
  See also line.
- **General pieces.** Attribution and the set-aside store are core
  primitives that any flow can call, and the store is keyed by purpose
  (see "Future callers").

## 1. The deploy-time baseline

Migration v33 adds `dir_baselines` (game, absolute path, `taken_at`,
`late`, `created`, the mod whose deploy created it - `creator_source`,
`creator_mod` - and the directory's device and inode) and
`dir_baseline_entries` (the names a directory held). A trigger clears the
creator when the mod's last installed row in the game goes; saving a row
(an upsert) and renaming a profile (an update) do not fire it.

- When lmm first deploys into a directory, the Installer records the
  names already there, before it writes anything. That covers the parent
  of every deployed file and every directory up to the deploy root, but
  not the root itself, which is never attributed into. A directory lmm
  creates on the way gets an empty baseline, marked `created`, naming the
  mod being deployed. Copy-once seeds (BepInEx's config, written before
  the deploy and never recorded as deployed) are baselined the same way.
- A baseline is taken once. Later deploys do not extend it, because what
  appears afterwards is not stock.
- When lmm removes a directory, its baseline is dropped. Every such
  removal goes through one helper that forgets (`removeEmptyDirs` and
  `removeEmptyDir` in `dir_baseline.go`; an override's own folders through
  `removeOverrideDirs` and `forgetOverrideDirs`), verify's nested-tree fix
  included; `dir_baseline_ratchet_test.go` refuses a direct
  `linker.CleanupEmptyDirs` anywhere else in package core but the
  extraction staging tree. A directory removed and made again outside lmm
  is caught by its device and inode, and is baselined again (the test
  injects the identity, so it does not depend on whether the filesystem
  reuses an inode number).
- A directory lmm deployed into before this feature gets a **late**
  baseline at its next deploy. Whatever is there then, old leftovers
  included, counts as the game's. The `late` flag and `taken_at` give the
  plan its "lmm started tracking files this mod creates on <date>" note.
- The Wine/Proton prefix (#636) gets none, because nothing there is ever
  attributed.
- A baseline that cannot be read or written is logged and the deploy goes
  on. It never changes what a deploy does; the directory just stays
  unattributable. Writes run under `context.WithoutCancel` (Ruling 16).
- `ForgetGame`, uninstall and purge drop the baselines of directories they
  remove, and a purge also drops the baselines of every directory nothing
  of the game is deployed under any more - a stock folder, or a created
  one a leftover keeps. A purge followed by a deploy therefore takes a
  fresh, non-late baseline that counts the old leftovers as stock, which
  errs toward keeping files.
- Baselines are lmm's bookkeeping, not a record that keeps a game:
  `RecordedGameIDs` (the unknown-games list, #687/#688) does not count
  them, so a game is never listed, or kept, for its baselines alone. A
  prune of every unknown game drops the baselines of each game id
  games.yaml does not list, except a kept game's; a prune of named games
  drops theirs through `ForgetGame`.

## 2. Attribution (`Service.AttributeLeftovers`)

`internal/core/leftovers.go` answers which files that lmm did not deploy
belong to an installed mod M. A leftover E (a regular file or a directory
that no deployed-file record names, no profile override wrote, and the
originals store does not keep) is M's by its baseline only inside a
directory lmm **created for M**:

- E's directory D, or the nearest ancestor of D with a baseline, was
  created by M's deploy (the baseline's creator is M);
- no other mod deploys anywhere under that directory - in any profile of
  the game, and in any other game whose deploy roots resolve to the same
  physical paths (#445) - or ever has: the deploy that first puts another
  mod's file under a created directory marks its baseline `shared`, in
  every game whose baseline names that directory (by path, or by device
  and inode for a game reaching it through a link), and the mark is never
  cleared. That mod may have left runtime files there that outlive its
  records (#689 re-review 1). Each directory is judged by its own mark: a
  subdirectory that only M ever deployed under stays M's;
- E's name is not in D's baseline, and D is not a deploy root or a
  structural directory: one the adapter names as where mods install
  (`adapter.StructuralDirs` - Cyberpunk 2077's `archive/pc/mod`,
  `r6/scripts`, `r6/tweaks`, `red4ext/plugins` and the CET mods folder; a
  script extender's plugin folder; `BepInEx/plugins`; Witcher 3's `mods/`,
  `dlc/` and `bin/config/r4game/user_config_matrix/pc`; Baldur's Gate
  3's loose Data/ folders), or a file load order's directory. An adapter
  names each folder relative to the root it lives under: core asks for
  a directory under the mod_path and for one under the install_path
  (#629's game-root deploys), each relative to that root, so Witcher 3's
  game-root `dlc/` is found with the catalog's mod_path of `mods/`. Such a folder is shared by nature, whoever created
  it, so the first mod lmm deployed there never owns it (#689 review).
  Icarus and D2R need no entry: their mod_path is the install folder,
  and a deploy root is never read;
- E is not mod content (#689 review): an E whose extension is that of a
  file any record deploys into D - a new `.archive` beside deployed ones,
  a `.dll` beside a `.dll` - or a new folder holding such a file anywhere
  below it is something a user added, not output the mod made. The kinds
  mods generate (`.ini`, `.json`, `.log`, `.cfg`, `.toml`, `.yaml`,
  `.txt`, `.bak`, `.tmp`, `.cache`) are exempt, so a mod's runtime
  settings are still found when it ships a default of the same kind.

In a directory lmm did not create - a stock folder, one that existed
before lmm deployed into it, or one with a late baseline - **nothing** is
attributed by baseline. Only an adapter's naming convention can claim a
file there. A directory whose creator is gone (its last row removed)
attributes nothing to anyone, and a directory created for one profile's
mod never attributes to another profile's. A subdirectory with a baseline
created for another mod is skipped.

Every protection counts the other games sharing a physical path: their
deployed records, the files they hold for mods managed elsewhere, their
override writes, their originals store and captured originals, their
mods deploying under a directory, and their baselines at the same
directory. Paths are compared in resolved form, so hardlink, copy and
symlink deployments, and a game whose root is a link to another's,
behave the same.

A directory E holding no deployed file of any mod goes whole, file by
file. Links, files that look like save games, and anything outside the
game's `mod_path` and `install_path` are never attributed. Each
`Leftover` carries its root, path, size and reason (`baseline`,
`adapter:<id>` with the adapter's rule, or `edited` - §4). The
`LeftoverReport` adds `tracking_since` and the note when a baseline is
missing or late.

**Adapter conventions** (`adapter.LeftoverAttributor`, documented in
docs/adapters.md) claim files in shared directories. They are judged
against the nearest baseline above the file, so they never claim a stock
file:

- `bethesda`: a script extender plugin's `<name>.ini/.toml/.json/.log`
  and its `<name>/` folder beside the DLL the mod deployed, and MCM
  Helper settings (`MCM/Settings/<X>.ini`) for each `MCM/Config/<X>/`
  the mod deploys.
- `bepinex`: `BepInEx/config/<GUID>.cfg`, where `<GUID>` is the first
  argument of a `[BepInPlugin(GUID, …)]` attribute in one of M's own
  plugin DLLs. Core reads it from the assembly's CLI metadata
  (`internal/clrmeta`: `debug/pe` and a stdlib ECMA-335 reader of the
  `#~`, `#Strings` and `#Blob` streams, input capped at 64 MiB, fuzzed as
  `internal/larian` is) and hands the adapter `AttributeStrings`; the
  adapter never reads a file. A GUID naming a loader config
  (`BepInEx.cfg`, any `BepInEx.*`) or a path is refused. A DLL that is
  not a .NET assembly, or whose metadata does not read cleanly, claims
  nothing.

## 3. The set-aside store

```text
<data>/set-aside/<game>/<YYYYMMDDTHHMMSSZ>-<source>-<mod>[-n]/
    manifest.json
    mod_path/<path relative to mod_path>
    install_path/<path relative to install_path>
```

The manifest records the format, the purpose (`fresh-install`), the game,
profile, source, mod id, name and version, when it was made, and every
file with its root, original path, stored path, size, reason and rule.
Restore works from the manifest alone. The mod need not still be
installed, and the game's paths need not be the same.

- The manifest is written first, listing every planned file. Each file
  is then moved with `renameat2(RENAME_NOREPLACE)` (a link and unlink
  where the filesystem lacks it), so nothing that appeared at the
  destination is ever replaced. Across filesystems the file is copied to
  a temporary name beside the destination, keeping mode and mtime, synced
  and hash-compared, renamed into place the same way, and only then is
  the original removed: a crash never leaves a partial file under the
  final name. Restore moves the same way.
  The manifest is rewritten with what was moved. A failure moves back
  what was moved. Directories the moves emptied are pruned, up to the
  nearest baselined directory or root.
- Restore (`PlanRestoreSetAside`/`ApplyRestoreSetAside`) takes the newest
  set-aside of the mod. It refuses while any original path is occupied,
  and lists those paths; a path that becomes occupied after the plan is
  `ErrStalePlan`. It removes the set-aside folder once it is empty.

## 4. The flows

- `PlanReinstall(ctx, game, profile, source, mod, ReinstallPlanOptions{Fresh, Update})`
  refuses a mod managed elsewhere, an external mod, and a disabled mod,
  and `Update` without `Fresh`. It plans one of three ways:
  - `Update`: the update plan (`PlanUpdate`). A mod that is up to date
    is refused.
  - From the cache: when the cache holds the installed version whole and
    the installer is not to be asked. A redeploy through
    `Installer.Replace`, with the `install.before_each` and `after_each`
    hooks.
  - Otherwise, an install of the installed version
    (`planInstallOfInstalled`, shared with `lmm mod fomod`). A local
    source with an installer to ask is refused, because lmm cannot
    download it again.

  With `Fresh`, the plan carries the attribution report, and adds the
  mod's own files that were changed outside lmm - #683's replaced files
  that are regular files now - as `edited`. Setting those aside lets the
  install put the mod's own copy back; an ordinary deploy, reinstall or
  update keeps them as the user's (#466). Restoring such a set-aside
  refuses while the fresh copy is in the way, as for any occupied path:
  the user decides which copy to keep.
- A fresh install's files come from a copy lmm can prove pristine, as a
  first install's do (#689 ruling). A fresh install that does not update
  checks the cache entry against the checksums lmm recorded when it
  deployed the mod's files (`verifyCachedCopy`), passing over a path the
  profile overrides (its record holds the override's fingerprint, #630)
  and one another game holds (that game's, #445). Only when every other
  deployed file has a checksum and its cached copy matches is the cache
  used. Otherwise the plan's `reacquires` is set, both frontends show
  "Files from: a new download", and the install of the installed version
  goes through the same-version reinstall's cache transaction, which
  always downloads (or re-ingests a directory source). That is always the
  case for a symlink deployment, lmm's default, which records no checksum
  and whose cache an edit through the link changes. Just before the
  Replace, every deployed path that is a link to the old cached copy
  (symlink or hard link) and whose content differs from the download is
  set aside as `edited`, as a copy of the old cached file
  (`editedThroughLinks`; an undo only drops the copy). Such an edit is
  found only against the download, after the plan's set-aside count, so
  a plan that downloads says instead that files edited through lmm's
  links are kept as copies in the set-aside (#689 final review). A hard link whose
  edit reached the cache also counts as `edited` at plan time
  (`isEditedForReacquire`).
- When the files cannot be acquired again, the fresh install does not
  refuse. That covers a mod imported from an archive on disk, a source no
  longer registered, a mod lmm recorded as manual-download-only (#543,
  known at plan time), an account the source reports it serves no
  downloads to (#601), a plan that cannot reach the source, and a
  download refused or failed at Apply (`downloadFailedError`). A download
  that fails at Apply has its `install_download_done` and
  `install_download_failed` events held back while the fallback is still
  possible (`downloadFailureHold`): a job that falls back emits
  `install_cache_fallback` with the sentence below in their place, so
  neither frontend shows a failure for a job that succeeded; one that
  cannot fall back sends them as they were. It goes on from the cache,
  and the plan or the result carries `cache_unverified`: "lmm couldn't
  confirm its copy of <mod>'s files is unmodified, so files you edited may
  come back as edited", naming the files instead when lmm knows which
  changed, and why it can't download.
- For a collection's FOMOD mod, a fresh install replays the collection's
  own answers, read back from the recipe of the profile's collection
  origin (`collectionRecipeFor`: cached since the import, else fetched
  from the source), as the import records them - one installer's as the
  mod's, several files' per file. The recorded answers are replayed
  instead when the profile has no origin on the mod's source (an `.lmmc`
  imported from a file keeps no document to read back, and lmm does not
  start keeping one for this), when the mod's file stands in for a gone
  pin (#657), when the recipe records none, or when it cannot be read
  (logged). A fresh **update** keeps the recorded answers: the curator
  answered another version's installer.
- `ApplyReinstall` takes the mutation slot once and runs the unlocked
  install, update or cache flow inside it, so the set-aside, the install
  and the undo are one operation. It hands a `freshInstall` to the
  engine, which answers FOMOD as on a first install (`answerFirst`), sets
  aside just before the old files are replaced (`setAsideNow`), and
  commits once the new row is saved. A failure or cancellation before
  that puts every set-aside file back, still inside the op. An `edited`
  file whose path the failed Replace (or its rollback) left holding lmm's
  own copy goes back over that copy in one rename: only when every record
  of the path names the mod and verify's judgement finds the file lmm's,
  never over anything else (#689 re-review 2). A failure
  after it, or a file that could not be put back, is
  `*SetAsideKeptError`: its sentence names the set-aside folder and the
  restore command, its `Details()` is the set-aside (the `--json`
  envelope, and the web UI's job failure), and the result carries it. A FOMOD question is the usual
  `FomodChoicesRequiredError`, which is answered by re-running Apply with
  `Options.Fomod`. Previous version and file ids are kept, because a
  reinstall is not an update.
- The result names the set-aside folder and `lmm mod restore-set-aside
  <mod-id>`.

## 5. Surfaces

- CLI: `lmm mod reinstall <mod-id> [--fresh] [--dry-run] [--json]`,
  `lmm update <mod-id> --fresh`, and
  `lmm mod restore-set-aside <mod-id> [--dry-run] [--json]`, with JSON
  goldens and man pages. `update --fresh` prints the reinstall documents.
  No confirmation prompt: install and update don't prompt, and the
  set-aside is reversible.
- Web: plan kinds `mod_reinstall` and `mod_restore_set_aside`.
  **Reinstall…** and **Fresh install…** sit in the library row menu and
  the mod panel. A **Fresh install** option appears in a single mod's
  update confirmation, which re-plans as `mod_reinstall` with `update`.
  **Restore set-aside files…** is on the full mod page, and on a search
  result's panel for a mod no longer installed, shown when the mod
  detail's `has_set_aside` is true (a top-level field, set whether or not
  the mod is installed). Unticking **Fresh install** in the update
  confirmation goes back to it with Skip hooks and Force as they were.

## Vortex, for comparison

Facts from Vortex's source (GPL; read, not copied):

- Vortex's **Reinstall** (`extensions/mod_management/views/ModList.tsx`)
  starts the install of the mod's archive again with the recorded
  `installerChoices` and `allowAutoEnable: false`, so a FOMOD replays the
  earlier answers.
- Installing an archive whose mod already exists
  (`extensions/mod_management/InstallManager.ts`, `checkNameLoop`) offers
  to replace the mod or install it as a variant.
- Neither removes files the mod made at runtime, and Vortex has no
  set-aside store.

lmm diverges on purpose. Plain `lmm mod reinstall` is Vortex's reinstall:
recorded answers, same files. `--fresh` is what a user means by "start
it over", which Vortex cannot do. It asks the installer with no
preselection, and moves the mod's runtime files out of the way where it
can prove they are the mod's, reversibly.

## Decisions to revisit

- Baselines are keyed by absolute path with a device/inode guard; a
  game folder moved elsewhere starts over as late baselines.
- A purge followed by a deploy takes a non-late baseline that treats old
  leftovers as stock (errs toward keeping files).
- A directory with no baseline reports `tracking_since` as now.
- Adapter claims need a baselined ancestor.
- Baseline attribution only inside directories created for the mod
  finds no file a mod writes into the game's own folders; there only an
  adapter convention does. #692 is the fuller answer.
- The creator is cleared only when the mod's last installed row in the
  game goes, so a directory created for a mod another profile still has
  keeps naming it.
- The BepInEx rule reads only the `[BepInPlugin]` attribute: a DLL
  without one (a preloader patcher) claims no config file.
- The save-game heuristic (extensions and folder names) is broad on
  purpose.
- Restore takes only the newest set-aside; there is no listing, no
  choice and no pruning of old set-asides.
- Follow-up: record a checksum per cached file at extraction, so a fresh
  install of a symlinked mod can prove its cache pristine without a
  download. Not done here: extraction runs through system tools for
  .7z/.rar, so it would mean reading every extracted file back, which is
  not cheap for a large mod.
- A database migrated by a branch build at 100e8bc8 or b6840b86 lacks
  v33's later columns, and nothing repairs it; only branch builds were
  affected, and it fails safe.
- **Restore set-aside files…** appears on the mod page, not in the row
  menu.

## Future callers

Attribution and the set-aside store are not part of the fresh install.
They are core primitives with the fresh install as their first caller:

- **Profile switch**: a switch that leaves a mod out could set aside the
  files the mod made (purpose `profile-switch`) and restore them when a
  later switch brings it back, instead of leaving them in the game folder
  for the other profile.
- **Backups and snapshots**: a mod backup, or a profile snapshot, could
  copy a mod's attributed runtime files next to its deployed ones, so a
  restore brings the mod's settings back too. That needs a copy mode
  beside the move mode, under its own purpose key.

A new caller adds a purpose constant, calls `AttributeLeftovers` for its
mod, and writes through the same store, so restore works on it unchanged.
