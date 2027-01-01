# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- **Unreal games: paks and UE4SS script mods each go to their own folder
  (#697).** One mod often ships both, and lmm put everything in the game's
  one mod path, where half of it never loaded. The new `unreal` adapter
  sends `.pak`, `.utoc` and `.ucas` files to `<Project>/Content/Paks/` and
  script mods to UE4SS's `Mods` folder, including archives that carry their
  own `ue4ss/Mods/` or have no mod folder at all. Uninstall, purge and
  profile switch remove both halves together. Loose readmes are not
  deployed, a script mod UE4SS will not load by itself is pointed out, and
  UE4SS itself is refused as a mod. `lmm game detect` sets the adapter for
  SurrounDead (new in the catalog), Windrose, Subnautica 2, StarRupture, The
  Blood of Dawnwalker, Halo: Campaign Evolved and LEGO Batman: Legacy of the
  Dark Knight; for a game you already have, run
  `lmm game edit <game> --adapter unreal`. Mods already installed keep their
  layout until you install them again.

- **Reinstall a mod, or reset its installation (#689, #694).** `lmm mod
reinstall <mod-id>` puts the installed version's files back from the
  cache. With `--reset`, lmm resets the mod's installation - what mod
  authors call a fresh install - so it starts as if it had never been
  installed: every file its installed version deployed is removed, the
  files it made while the game ran (settings, logs, caches) are set aside,
  any of its files you changed get the mod's own copy back (your copy is
  set aside too). The files come from a copy lmm can prove is the mod's
  own: its cache when every file matches the checksum recorded at deploy,
  otherwise a new download, as on a first install, which is always the
  case for the default symlink method. The plan shows which, and that
  files edited through lmm's links are kept as copies. When the mod can't
  be downloaded again (an archive imported from disk, a free account, a
  mod its source only serves by hand, a source that is gone), it goes on
  from the cache and says that edits may come back; a download refused at
  the time reads as that fallback in the activity tray, not as a failure.
  Its FOMOD installer asks again as on a first install (a collection's mod
  replays the answers the collection installed it with), and the version
  is installed again. `lmm update <mod-id> --reset` takes an update the
  same way. lmm never touches save games. A file is set aside only when
  lmm can tell it is the mod's: files a mod creates in its own folders -
  folders lmm created for that mod, which no other mod has ever deployed
  into, other than the folders where the game's mods install - are found,
  except mod content (a file of a kind lmm deployed there, such as an
  `.archive` you added by hand); files it writes into the game's folders
  are found only where lmm knows the mod's naming convention (a script
  extender plugin's ini/toml/json/log, an MCM settings file, a BepInEx
  plugin's `<GUID>.cfg`, the GUID read from the plugin DLL's own
  `[BepInPlugin]` attribute). Another game entry deploying to the same
  place counts as another mod. To tell, lmm now records which names each
  folder held before its first deploy there, and which mod's deploy
  created it (database schema v33). A folder deployed into before this
  release gets that record late, and the plan says from when. Set-aside
  files go to `<data>/set-aside/<game>/`, one folder per reset with a
  manifest, and are never deleted or overwritten; a move across
  filesystems goes through a verified temporary copy. A reset that fails
  before its new version is in place puts every file back, your changed
  copy over the mod's own; one that fails after says where the files are.
  The new `lmm mod restore-set-aside <mod-id>` puts them back, and refuses
  while any file is in the way. The web UI offers **Reinstall…** and
  **Reset installation…** in the library row menu and the mod panel, a
  **Reset installation** option in a single mod's update confirmation, and
  **Restore set-aside files…** on the mod's page and, once it is
  uninstalled, its search result. New plan kinds: `mod_reinstall` and
  `mod_restore_set_aside`; a mod's detail carries `has_set_aside`.

### Fixed

- **Switching profiles no longer leaves a mod's files at their old place
  (#705).** When a mod's files belong somewhere else than the profile you
  leave had put them, for instance after you changed the game's adapter, the
  switch put them at the new place and left the old ones too. The game went
  on loading them, even after you uninstalled the mod, and `lmm verify` did
  not say so. Deploying a mod, in a switch or any other way, now takes away
  the files another profile left at a place the mod no longer uses, and a
  switch also clears ones an earlier lmm left. A file you changed there
  stays, and a warning names it.

- **A mod with more than about 32,000 files can be installed (#703).** The
  check for files other mods own failed with "too many SQL variables", so
  the install or import stopped there.
- **A failed update puts back files that were still in their old place
  (#700).** After a game's folder rules change, a mod's files stay where they
  were until the next deploy. An update that failed in between removed them
  and did not put them back. They now go back where they were. `lmm verify`
  also no longer says such a file's content is different when the file is
  simply missing.
- **A mod's config file you edited is no longer lost when the mod updates
  (#702).** With the default symlink method the file in the game folder is
  lmm's cached copy, so an edit changed the cache, and an update, a
  rollback or installing the mod again put the new default in its place
  without a word. lmm now records a checksum of every file it caches and
  knows when you changed one. Before the cached copy is replaced or left
  behind, your version becomes a file of its own in the game folder; the
  plan and the result say so, and `lmm mod restore` takes the mod's
  version instead. Where no file stays in the game - uninstalling the mod,
  updating one that is turned off, or removing an old version from the
  cache - your version goes to the set-aside folder and a warning names
  it. Changing a game's link method keeps an edited file yours too.
  `lmm verify` lists files edited this way. For mods cached before this
  release, lmm goes by when each file was last written.

- **An Unreal game's paks and script mods follow the folder's spelling
  (#704).** lmm kept the spelling the folder had when a mod was imported, so
  after `Paks/mods` was removed, renamed or made again, mods could end up in
  both `mods` and `Mods`. When the folder is there under another spelling, a
  deploy now uses it. Where both are already there, lmm does not merge
  them: move any files of your own out of the one you do not want, delete
  it and run `lmm deploy`, which puts its mods in the other.

- **An emptied pak folder keeps the game's spelling (#699).** Removing the
  last mod from a folder where a game's mods install, such as an Unreal
  game's `Content/Paks/mods`, removed the folder too, and the next pak went
  to a second folder, `Paks/Mods`. lmm now removes such a folder only when
  its own records say it created it. This holds for every game whose adapter
  names its mod folders. A folder an earlier version of lmm created may stay
  behind empty, as lmm has no record of that.

- **"Open on Nexus Mods" on a search result opens the mod's page (#696).**
  A NexusMods search hit linked to `nexusmods.com//mods/<id>`, without the
  game, in every game, and a mod installed from a search result kept that
  link. Search hits now carry the game's domain, and the first command
  after upgrading repairs the links lmm stored.

- **`lmm verify --fix` no longer removes a file that only has to move
  (#697).** When a mod's file belonged in another folder than the one it was
  deployed to, for instance after switching the game's adapter, `--fix`
  deleted the deployed copy, put nothing in its place and then reported the
  mod as fine. It now keeps the file, says where it belongs, and points to
  `lmm deploy`, which moves it.

- **Installing a mod over itself no longer leaves empty folders behind
  (#697).** When the new copy put a file somewhere else, or did not have it,
  the folder the old one was in stayed, empty. A reinstall, an update, a
  rollback and a profile switch now remove the folders they emptied, as an
  uninstall does. A folder with anything left in it stays.

- **"Files deployed" counts only the files that go to the game (#697).** A
  pak with a readme was reported as 2 files after an install or an import,
  and `lmm import --dry-run` and the web UI's plan listed both, though lmm
  keeps the readme in its cache. The same goes for the `info.json` in a
  Baldur's Gate 3 mod.

- **Importing an archive no longer keeps failing as out of date (#697).**
  When another mod had already put a file in the game that lmm now keeps in
  its cache, the import listed it as a conflict and then refused to run
  without `--force`. Such a file is not overwritten, so it is no conflict.

- **lmm no longer tells every Windows game to use BepInEx's Steam launch
  option (#697).** `lmm game show` and the web UI's loader panel printed
  `WINEDLLOVERRIDES="winhttp=n,b" %command%` for any game with a `.exe` in
  its folder, Skyrim, Cyberpunk and Unreal games included. On an Unreal
  game that uses UE4SS, pasting it over the right option stops every UE4SS
  mod from loading. A game with UE4SS installed now gets UE4SS's own
  option, `WINEDLLOVERRIDES="dwmapi=n,b" %command%`, even if it declares
  BepInEx, with a warning that says how to remove that declaration.
  `lmm verify` and the choice of adapter no longer treat such a game as a
  BepInEx one, and a BepInEx mod is refused there with the reason instead
  of steps for installing BepInEx. BepInEx's option is shown only for a
  Unity game or one that declares BepInEx or has it installed. In `--json`
  and the API, `loader_status` gains `detected_loader` (`ue4ss`), its
  `launch_option` is absent for a game that needs neither, and the loader
  refusal gains `game_loader`.

- **Two web UI import tests no longer fail on a busy machine (#698,
  test-only).** They opened the activity tray while the import job could
  still be running. When the job ends, the page moves to the imported
  profile, which closes the tray. They now wait for that move first.

## [2.4.0] - 2026-12-14

lmm 2.4 imports NexusMods collections, runs FOMOD installers for every
game, and writes the plugin and load-order files Bethesda games,
Cyberpunk 2077 and Baldur's Gate 3 read. Every feature works in both the
CLI and the web UI.

### Highlights

- **NexusMods collections**: import one as a profile, including its FOMOD
  answers, plugin order, exact file lists and binary patches (#597, #607).
  The import installs what it can and leaves the rest as to-dos (#660).
  `lmm profile fill` installs pending mods from your own downloads, so a
  free account can finish one (#608), and `lmm profile sync --collection`
  updates a collection profile from where it came from (#613).
- **lmm collections**: share a profile as a versioned `.lmmc` file or an
  https link, with bundled files (#621, #622, #623).
- **FOMOD installers** run for every game, and you answer them in the
  terminal or the web UI. Your answers are recorded and replayed, and
  `lmm mod fomod` asks the questions again (#614, #615).
- **Plugins and load order**: a `bethesda` adapter and a deterministic
  plugin sort that writes `Plugins.txt` (`lmm plugins`, #606, #616, #617),
  Cyberpunk 2077's archive order (#620), and Baldur's Gate 3's
  `modsettings.lsx`, so the .pak mods lmm deploys are enabled (#636, #646).
- **Deployment**: files that belong in the game's root folder go there
  (#629), a removed mod hands a shared file to the next mod in load order
  (#633, #638), and overrides are converged on switch and apply (#631).
- **Faster checks**: update checks, verifies and deploys reuse a mod's
  file list while the mod is unchanged (#672, #676). NexusMods rate limits
  are waited out and reported (#671).
- **Cache**: lmm keeps the installed version and up to 3 earlier versions
  of each mod and prunes the rest (#678).

### Upgrading from 2.3

- The database moves to a new schema. A `lmm serve` still running the
  older binary stops writing and asks to be restarted (#648).
- `lmm profile import` now holds back hooks, and overrides that aren't
  text config files, from every file. Pass `--with-hooks` or
  `--allow-any-overrides` to keep them when re-importing your own export
  (#621).

<!-- release-notes-end -->

### Added

- **Verify reports a mod the profile lists but that isn't installed
  (#687).** `lmm verify` and the web UI's Health card report a profile
  entry with no install under the profile, when nothing explains why, as
  "listed in the profile but not installed" (status
  `listed_not_installed`, with the entry's `source_id`). A warning `--fix`
  never acts on. Each direction acts on that one entry: `lmm install`
  installs the mod, and the new `lmm profile remove-entry` removes the
  entry and leaves every other one as it is (`lmm profile sync` would
  remove it too, but it rewrites the whole profile). The Health row offers
  both, as **Install…** and **Remove from profile…**, each through its
  plan. Entries meant to wait are left out: a collection's items (#660's
  to-dos, #608's fill), entries switched off, and entries
  `lmm profile import` saved without installing them (`--no-install`, a
  manual download, a failed download). The profile file now marks those
  last ones `pending_install: true` until the mod is installed, by
  whichever flow installs it; an export never carries the mark, and a
  profile JSON document carries `pending_install` only when it is set. A
  profile imported with `--no-install` before this release has no mark, so
  verify lists its entries until you apply the profile or remove them.
- **`lmm game prune` removes lmm's records of games `games.yaml` doesn't
  list (#687).** An adopt in earlier versions could save a mod's record
  under its site's own game id (CurseForge's `1` for World of Warcraft), a
  game no configuration names, so no game-scoped command could reach it.
  `lmm game list` now says when lmm holds such records, and
  `lmm game prune` (with `--dry-run`, `--yes` and `--json`) deletes them:
  the installed records under each such id, in every profile, their
  deploy records, manual-only marks and cached file lists. It never
  touches a file - the game's snapshots and any cache folder for its id
  stay where they are - and it keeps a game's records,
  saying why, when its profiles are still in the config directory or files
  lmm deployed are still on disk or are recorded where lmm can't place
  them without the game. In the web UI, Setup > Games lists them
  under **Unknown games**, with **Remove records…** opening the same
  preview.
- **`lmm game prune` no longer keeps a game id for records of another
  program's files, and says what to do when it keeps one (#688).** Held
  records (the files of a mod another program manages, such as an addon
  WowUp keeps) are no longer counted as files lmm deployed, so an old
  adopt's records under CurseForge's `1` are removed even though the
  AddOns folder still exists; the records go with their mod and the files
  stay. A game is kept only for a file lmm itself deployed that is still
  on disk and that no configured game records too. The reason counts
  those files and names a few, says to add the game back and run
  `lmm purge` or delete them, and says when the id looks like a site's
  own game id (all digits, or a configured game's id on a source). The
  `--dry-run` list and its JSON (`held_records`, beside
  `deploy_records`, which now counts lmm's own records only) show held
  records apart, and Setup > Games' **Unknown games** says the same.

- **Every action button says what it does, and the Profile card says which
  way each of its buttons goes (#686).** Hover over a button, or move to it
  with Tab, and a short description says what it does and names the
  command that does the same (for example `lmm profile apply`); Escape
  hides it, it stays on screen at a phone's width, and screen readers
  announce it as the button's description. It covers the attention cards,
  the library's toolbar, row menu and batch bar, the top bar, and every
  plan's Confirm, and it replaces the hover-only `title` explanations
  buttons had. The Profile card names the mods involved ("2 mods in this
  profile are not installed: ExploreForever and TradeSkillMaster") and says
  what each button does to them. Its **Sync…** is now **Update from
  game…** (in the profiles list too), its **Apply profile…** is **Apply
  to game…**, and the Conflicts card's
  **Resolve…** is **Choose winner…**. `lmm status --game` lists the same
  mods under its drift line and names both commands, and
  `profile_drift` in `--json` gains `not_installed_names`, `unlisted_names`
  and `version_names` (the first three of each). The one-line help of `lmm
profile apply`, `sync`, `switch` and `import` now says which way each
  goes.
  A button refused for a reason (Update all with nothing to update, a
  locked mod's Re-link, Roll back or Update from file) stays reachable
  with Tab and says why, and the first Escape on a description only
  hides it - a dialog or menu under it stays open. A listed mod no profile
  has is named from the newest snapshot that recorded it.
- **Files replaced outside lmm are one finding per mod, and `lmm mod
restore` takes them back (#683).** When another program (an addon's own
  updater, say) replaced 756 of a mod's deployed links, `lmm verify`
  printed 756 warnings that blamed you and told you to delete each file.
  It now prints one line per mod, "TradeSkillMaster: 756 of its files were
  replaced outside lmm (by you or another program, such as an addon's own
  updater)", with a sample of paths; `--verbose` and `--json` list every
  path (the row's new `paths`, plus `restorable`). `lmm mod restore
<mod-id>` (and **Restore lmm's files…** on the web UI's Health row) lists
  every file it will overwrite with the mod's own, asks first, and writes
  nothing if any listed file changed since the list, or a file it needs from
  the cache is gone. It never writes through a folder that links out of
  the game's folders (an addon's development checkout linked in). `--fix` alone still
  never overwrites such a file. Deploy, update, profile switch and profile
  apply now say in the plan, and again in the result, how many files they
  will keep and that the game will not get the new version of them until
  they are restored (`replaced_files` on each plan and result), where an
  update used to report success. An uninstall's or `deploy --purge`'s plan
  counts only the files Apply removes and lists the rest as kept, where it
  used to say "would remove 756 files" and then keep them.
- **Adopt picks exactly the entries you name, and never offers lmm's own
  folders (#685).** `lmm import --only <entry>` (repeatable) adopts just
  the named entries and leaves the rest; `--managed <entry>` names its entry
  the same way, so `lmm import --managed TradeSkillMaster --managed-by
"TSM app"` adopts only TradeSkillMaster, where it used to adopt every untracked
  entry and only mark that one. The web UI's adopt preview has an **Adopt**
  box on every entry, **Select all** / **Select none**, and its **Managed by
  another program** tick picks its entry; a tick picks in the browser and
  the picks travel with **Confirm**, so ticking never searches the sources
  again. The scan now counts an entry as
  tracked when lmm deployed any file under it in any profile of the game,
  when a mod another program manages lives there, or when it holds links
  into lmm's cache, so a mod's extra folders (EllesmereUIBags under
  EllesmereUI, QuestieTrace under Questie) are no longer offered as new
  local mods; the preview lists them under **Already tracked** with the mod
  each belongs to, and a scanned entry's `tracked_by` names it in `--json`.
  A named entry is always adopted or reported: one lmm tracks is refused
  with the mod it belongs to, and one that duplicates an installed mod is
  marked in the plan (`duplicate_of`) and reported as skipped with its reason
  (`skipped_entries` on the result); so is the second of two named entries
  that are the same source mod (`duplicate_of_entry` names the first). A plan
  that names entries lists the rest as `unselected`. The scan looks inside
  at most 200,000 files for links into lmm's cache; an entry it could not
  finish checking is offered as before and listed in `unchecked_for_links`,
  which the CLI and the preview both mention. The web UI's finished adopt job now says how many
  entries it adopted, skipped and failed, and names each skipped or failed
  one with its reason, where it used to say only "Done" - which is how a
  named entry could go unadopted without a word. A mod's ID now has to
  appear in a file name as a whole word for the scan to count the file as
  that mod's, so a short ID no longer claims an unrelated folder.
- **A mod can be left to the program that keeps it up to date (#684).**
  Some mods come with their own updater (an addon's companion app, a
  launcher). Mark one **Managed by another program…** in its **⋯** menu, or
  run `lmm mod set-managed <mod-id> --by "<program>"`, and lmm keeps it in
  the library, marked **Managed** with the program's name, and leaves its
  files alone. Deploy, profile switch and apply, purge and snapshot restore
  never write, remove or take them over. Uninstall only stops tracking it.
  Update checks skip it, because lmm would not apply an update the other
  program owns and its recorded version would read "update available"
  forever; `lmm update` counts it as "managed by another program". Verify
  checks only that its files are present, with no checksum or "replaced"
  findings. Conflict checks still know its paths. Its line in the game's
  `Plugins.txt`, Cyberpunk 2077 `modlist.txt` or Baldur's Gate 3
  `modsettings.lsx` is kept where it is, through later deploys and a
  purge, as a line lmm did not add. Enable, disable, update, rollback,
  re-link, copy to another profile, install and archive import are refused
  with the program's name. The state is the game's, not one profile's:
  every profile's copy of the mod takes it, so switching or applying any
  profile never installs, enables or removes the mod, and a profile
  created, duplicated or imported later keeps it managed, with its paths.
  **Manage with lmm again** (`--unset`) changes nothing on disk: lmm claims
  its recorded paths again, a file the other program replaced is kept as
  the user's, never overwritten, and the list line is lmm's again at once
  (the lists re-sync, and a Baldur's Gate 3 module goes back to being one
  lmm added), so a later disable or purge takes it out with the file. When the other program replaced some of its files, the
  result says how many (`replaced_files` on the JSON document) and offers
  #683's restore (`lmm mod restore`, the toast's **Restore lmm's files…**);
  it never runs it. A restore of a mod another program manages is
  refused. A snapshot taken while the mod was managed restores it as
  the ordinary mod it is now. `lmm import` scan mode adopts an entry
  straight into this state with `--managed <entry>` and `--managed-by`,
  recording the files under an adopted folder, and the web adopt preview
  has a per-entry checkbox. That marks every profile's row of the mod, and
  a plain adopt of an entry whose mod (or, for a local entry, whose file)
  another profile has handed over is adopted the same way, under the same
  program, with a note saying why. A cache prune keeps any version the
  mod's links in the game still point into: it reads the mod's set-aside
  records, and `--include-uninstalled` first looks for links into the
  cache in the game folders, so a mod you stopped tracking keeps the cache
  entry its links use (a game folder it can't read keeps that game's
  whole cache). A Steam Workshop item can't be handed over:
  Steam already manages it.
  Underneath, a managed mod is the second kind of external mod (#269): it
  shares the `external` column and the refusals, and two additive columns,
  `managed_elsewhere` and `managed_by`, set it apart. Its deployed-file
  records move to a new `managed_elsewhere_files` table (schema v32) so no
  ledger walk touches its files, and they come back when the state is
  turned off. New JSON: `managed_elsewhere`/`managed_by` on installed mods,
  `DeployPlanMod.class` `managed_elsewhere`, `PurgePlan.managed_elsewhere`,
  `SnapshotRestorePlan.managed_elsewhere`, `skipped.managed_elsewhere`,
  `managed_elsewhere_unchanged` on switch and apply plans, verify's
  `managed_elsewhere` count and finding flags, and the
  `ManagedElsewhereResult` document from `POST
/api/v1/mods/{source}/{id}/managed-elsewhere` (body `{by}`) and
  `.../managed-elsewhere/clear`.
- **The Updates card's notices can be dismissed (#679).** Two lines stayed
  on the Updates card until the next **Check for updates**: "automatic
  downloads are available again" (#627) and an automatic re-link
  (#590). Each now has a **Dismiss** button, which forgets the line for
  that game and profile, so a page reload doesn't bring it back. Focus
  then moves to the next note's Dismiss, the card's Check again, or, when
  the card goes away, the library toolbar, and a screen reader hears
  "Dismissed the notice about" and the mod's name. A card
  with no updates on it, only notes like these, no longer reads "Updates
  (0)" or offers Select all, Skip all, **Update all (0)** or Update
  selected. It keeps **Check again**. Under it is `POST
/api/v1/updates/notices/dismiss`, which takes `{kind, source_id,
mod_id}` (kind `manual_only_cleared` or `relinked`; a re-link is named
  by its old mod id) or `{all: true}`. It forgets only the server's
  in-memory notice and writes nothing to the database. The CLI needs no
  counterpart: `lmm update` prints these lines on the check that produced
  them and keeps nothing.
- **lmm prunes old mod versions from its cache (#678).** The cache kept
  every version of every mod forever; a mod that updates weekly filled it
  with versions nobody goes back to. Per mod, lmm now keeps every
  installed version, the newest 3 other versions
  (`cache.keep_previous_versions` in `config.yaml`, default 3; `0` keeps
  only installed ones, `unlimited` or a negative count never prunes), and
  on top of those every older version a profile or snapshot still needs:
  a rollback target, a locked or pinned version, a collection pin (the one
  a substitute stands in for and a skipped one included), another
  profile's version, a snapshot's, one the game directory's links still
  point into. A needed version among the newest 3
  counts as one of them, so updates from 1.0 to 5.0 keep 5.0, 4.0, 3.0 and
  2.0. "Newest" is when lmm first cached the version (a stamp written once
  per entry), so a re-stamp or a repair never makes an old version look
  new; a FOMOD install's variants are one version with their plain tree.
  Games that share one cache folder (compared as the same directory,
  symlinks included) protect each other's versions, and so do the records
  of a game removed from `games.yaml`. A mod nothing references at all
  (uninstalled with its cache kept) is left whole and listed as "not
  installed anywhere"; only `lmm cache prune --include-uninstalled`, or the
  matching checkbox in the web preview, removes it. The merged pak's entry
  and anything in the cache lmm's markers do not vouch for are never
  touched, and a game whose profiles, installed records or snapshots lmm
  cannot read is left whole, with the reason. An update, rollback, profile
  apply or switch, or collection update prunes the mods it changed
  afterwards (an update batch once, at its end); its plan says what that
  frees ("frees 1.2 GiB (2 old versions)"), and a prune that fails is a
  warning, never a failed update. `lmm cache` (or `lmm cache status`)
  shows each game's cache size, what a prune frees and the mods not
  installed anywhere, `lmm cache prune` (`--game`, `--dry-run`, `--yes`,
  `--include-uninstalled`, `--json`) prunes every game or one, and `lmm
cache keep` shows or sets the setting, which a running `lmm serve`
  follows at once. The web UI's new **Setup → Storage** section shows the
  same status, sets the same setting, and prunes through a preview listing
  every version it removes with its size; every flow's preview says what
  its prune frees. Nothing is pruned on its own when you upgrade: existing
  old versions go at each mod's next update, or by an explicit prune.

- **NexusMods holds outlast the command that set them (#675).** When
  NexusMods (or Cloudflare in front of it) asks lmm to wait, when lmm's
  own breaker trips, or when a key's hourly and daily quota are both
  spent, the hold is now written to `nexusmods-holds.json` in the data
  directory, as Thunderstore's already were. The next `lmm` command, and a
  running `lmm serve`, honour it: a script running `lmm update` and then
  `lmm verify` no longer hits the limit again on its first request. A
  command that starts inside a hold says so before it asks anything ("Not
  asking NexusMods again until 14:03:00 (in 12m)."), and waits out a hold
  that ends within two minutes. The quota hold is kept per key, under a
  one-way fingerprint of the key (never the key itself), so a different
  key is not held; setting the same key again lifts nothing. A missing,
  unreadable or damaged file holds nothing, the file is written
  atomically and readable only by you, and an expired hold is dropped.
  The store is the one Thunderstore used, moved into the shared HTTP
  client; Thunderstore's holds behave as before.

- **A collection imported from an address is checked for a new version
  (#674).** Importing an `.lmmc` from an https address now records the
  ETag and Last-Modified the server answered with (`origin.etag`,
  `origin.last_modified` in the profile file: this machine's record, like
  the address, never read from a document or exported), and a collection
  update records the new version's. The collection revision check (#673)
  sends them back in a conditional GET: a 304 is up to date, and a changed
  document is read, within the import's size cap, for its version, so
  "revision N available" appears only when it is newer. A profile with no
  validators recorded (imported before this, or from a server sending
  neither) is downloaded in full to check, at most once per five-minute
  cache window. The same cache, `--refresh` / **Check for updates**
  bypass, `lmm update` line and Updates-card line as a NexusMods
  collection; `collection_revision.origin` is `url`. The check has its own
  20-second deadline (the import and the sync keep theirs), and a failed
  answer is kept for the same window. A document with no version reads as
  checked with its version unknown (`latest_unknown`), and one older than
  the installed version as the sync's own refusal. Only an address lmm
  doesn't fetch (not https, or no host) is still reported as not
  checkable, saying why.

- **A collection is checked as a collection (#673).** A collection
  profile's update check asks the collection for its latest revision
  instead of checking the mods it locks one by one (#667 already leaves
  those out; a mod you unlocked is checked like any other). For a NexusMods
  collection that is one small GraphQL request, through the same retrying
  client and rate-limit holds as every other NexusMods request (#671). `lmm
update` prints "Collection X: revision N available (installed M)" with
  the `lmm profile sync <profile> --collection` command, or "up to date
  (revision M)", and the web Updates card's collection line says the same,
  with **Update collection…**; a newer revision brings the card up even
  when no mod has an update. A collection imported from an `.lmmc` address
  isn't checked: lmm records no validator for the address, so learning its
  version means fetching the whole document, which is what the sync plan
  does. One imported from a file has nowhere to ask, and a Steam Workshop
  collection records no collection revision; the line says which. The
  update report gains `collection_revision` (`name`, `origin`,
  `installed`, `installed_unknown`, `latest`, `available`, `checked`,
  `reason`, `error`, `held_until`, `held_by`, `sync`), and NexusMods gains
  a `LatestCollectionRevision` source method. When NexusMods is holding
  requests, both frontends say until when ("NexusMods is holding requests
  until 14:03; revision not checked"). The answer is kept for five minutes,
  so opening pages doesn't re-ask; **Check for updates** (`lmm update
--refresh`) asks again, and a collection update forgets it. A collection
  you authored yourself (an exported profile) gets no line.

- **Mark a conflict as intended (#668).** Two mods sharing a file is
  often the point: a collection's order exists so one of its mods replaces
  another's files. A profile now records **known conflicts**, each a mod
  pair with a direction ("Mod B overrides Mod A"), covering every file the
  two share, including one they come to share after an update. The mark
  records the winner, so a reorder that makes the other mod win reports the
  conflict again. A file's conflict is known when its winner is marked over
  every other mod that has the file.
  - `lmm conflicts` lists the unresolved conflicts first and folds the
    known ones into a count; `--all` lists them too. `lmm conflicts ack
<winner> <loser>` marks a pair, `lmm conflicts ack --all-current`
    accepts every present conflict as it stands, and `lmm conflicts unack`
    removes a mark. `--json` rows gain `known` (additive), and ack/unack
    emit a new `KnownConflictsResult` document.
  - The web UI's Conflicts card gains **Mark as intended** on each row and
    **Mark all as intended**. Known conflicts leave the card and the
    attention area for a collapsed "N known conflicts" line with
    **Unmark** (`POST /api/v1/conflicts/mark` and `/unmark`). The library's
    conflict badge is muted for a mod whose conflicts are all known, the mod
    panel and mod page say "known", and the reorder preview marks a known
    winner and an order that makes it a conflict again.
  - A collection import marks every conflict between two of the
    collection's own mods known, and a profile fill or Finish collection
    marks the pairs the mods it installs bring. `lmm profile sync
--collection` recomputes them against the new version, keeps your own
    marks, and leaves a pair you unmarked unmarked.
  - The profile file gains a `known_conflicts:` list (with `origin: user`
    or `collection`). A removed mod takes its marks with it, and a re-linked
    one (`lmm mod edit`) keeps them under its new identity. Snapshots
    and `lmm profile duplicate` carry the list.

- **A collection's locked mods are no longer checked for updates; Skip all
  (#667).** A mod whose profile entry is locked by its collection (a
  collection import locks each mod it pins) is the collection's to move,
  so a bulk update check never asks its site about it: `lmm update`, the
  web Updates card, automatic updates and update batches leave it out,
  which also makes checking a big collection profile much quicker. Both
  frontends count those mods in one line instead of a row apiece ("352
  mods locked by collection Welcome to Night City (not checked)"), naming
  `lmm profile sync <profile> --collection`, or the card's **Update
  collection…** button, when the collection records an origin. The update
  report's `skipped` gains `locked`, `collection` and `collection_sync`
  (omitted when zero). A lock you set yourself is checked as before, and
  `lmm update <mod-id>`, which names the mod, still asks. Unlocking a
  collection's mod makes it yours and returns it to the checks: the web
  UI's side panel and row menu say so before the click, `lmm mod unlock`
  says so after, the mod listing and the mod detail carry
  `locked_by_collection` and the unlock's settings document
  `left_collection`. `lmm update -v` counts the mods it actually asks.
  There is no cheap check for a new collection revision yet (it would need
  a source query of its own), so neither frontend announces one.
  - **Skip all / Unskip all**: #542's skip for every update offered at
    once. In the terminal, `lmm update --skip-all` / `--unskip-all` (a new
    `UpdateSkipAllResult` document under `--json`, with `applied` and
    `not_applied` counts) skips what its own check offers. In the web UI,
    a **Skip all** button on the Updates card sends the rows the card
    shows to `POST /api/v1/updates/skip-all` (`{"updates": [...]}`), so it
    works even when another source's check failed, and **Unskip all** on
    the skipped-updates line calls `POST /api/v1/updates/unskip-all`. Each
    writes in one transaction; a row whose mod is gone, or that names the
    installed version, counts as not applied. A collection's locked mods
    are never skipped.

- **Switch to a collection's profile when its import finishes (#666).**
  Importing into a profile that is not the active one records its mods
  and deploys nothing, so the library stayed on the old profile.
  `lmm profile import` now takes `--switch`, which switches to the
  imported profile once the import finishes, as `lmm profile switch`
  does: the active profile's mods come down and the imported profile is
  deployed and made active. `--no-switch` never switches. With neither, an
  interactive run shows the switch's plan after the import and asks
  `Switch to <profile> now? [Y/n]`; a run that is not interactive, `-y`
  or `--json` keeps today's behaviour. In the web UI the import's plan has
  **Switch to this profile when the import finishes**, ticked by default
  and saying whose mods come down, and the page moves to the new profile
  when the job ends (or, if you moved on meanwhile, a notice offers **Go
  to** it). A collection with items left to finish still
  switches, with its warning; a failed switch never undoes the import.
  `--json` and the job's result carry a new `switch` object
  (`core.ImportSwitch`); the job's options take `switch`.

- **Search a game's NexusMods collections (#651).** `lmm search
--collections [query]` lists the game's collections on NexusMods (no API
  key needed): name, curator, endorsements, mod count, latest revision and
  the page address `lmm profile import --nexus-collection` takes, with
  `--sort`, `--limit` and `--json` (a new `CollectionSearchReport`
  document). Without a query it lists the game's collections in the sort's
  order. Adult collections are listed, as NexusMods lists them, and
  marked. The web UI's search page gains a **Collections** tab
  (`?type=collections`, `GET /api/v1/search/collections`) whose results
  offer **Import…**, opening the import dialog with the address filled in;
  the search box links to it beside **See all results**, and **Import
  collection…** links to the game's collections.

- **Baldur's Gate 3: lmm enables the .pak mods it deploys (#646).** The game
  loads a pak from its `Mods` folder only while its mod list,
  `PlayerProfiles/Public/modsettings.lsx` in the game's prefix, names it.
  On a game set up with `adapter: baldurs-gate-3`, every deploy now lists
  the module each pak's `meta.lsx` declares. The game's own `GustavX` entry
  stays first, an entry lmm did not add (a mod you or the in-game manager
  enabled) is kept byte for byte where it is, a pak with no `meta.lsx` (an
  override pak) gets no entry, as in Vortex, and a pak lmm cannot read is
  left out with a warning that names it. lmm never creates the list: until
  the game has written it on its first run, a deploy warns instead. A list
  from before Patch 7 is left alone, with a warning. The list lmm first
  replaced is kept, and `lmm purge` (or switching off every mod with a pak)
  puts it back, keeping what changed in it since.
  - The paks' order is the profile's `load_orders: {baldursgate3: [...]}`,
    shown and changed with `lmm load-order list|move|reset` and the web
    reorder modal's new **Paks** tab. A pak the order does not name goes at
    the end, and `reset` keeps the paks listed in the order they have.
  - `lmm verify` and the Health card report a pak the list has dropped or
    moved (the game empties its list when it meets a mod it cannot load),
    or whose entry's name, version or checksum no longer matches the pak,
    and `--fix` lists it again.
  - An entry you added yourself for a mod you later install with lmm is
    taken over, and given back as you wrote it when that mod is disabled
    or purged.
  - A NexusMods collection's top-level `loadOrder` fills the pak order on a
    Baldur's Gate 3 game, so such collections are no longer refused for
    `manifest:loadOrder` (every other game's still is). `mergedData`, which
    the survey found only in Witcher 3 script-merge collections, stays
    refused.
  - The paks are read by a new standard-library reader of Larian's LSPK
    format (versions 15, 16 and 18; LZ4 and zlib), which reads only a pak's
    file list and `meta.lsx`, caps every size, and is fuzzed. A
    zstd-compressed `meta.lsx`, which none of the 56 most popular mods
    surveyed uses, is not read; the deploy says so.
  - JSON, all additive: `FileLoadOrderReport` gains `enables` (true for a
    list that enables its files), `CollectionLoadOrderSummary` gains
    `enables`, and load-order findings gain the codes
    `load_order_pak_unreadable`, `load_order_list_missing` and
    `load_order_list_format`. The deploy's Baldur's Gate 3 advice now names
    the list lmm writes instead of saying it doesn't.

- **Plan previews name the mod a shared file passes to (#638).** When
  removing a mod's file hands a shared path to the next mod in load order
  (#633), the plan now says so before you confirm, instead of only after:
  "Data/foo.dll passes to Mod B (from Mod A)". The CLI's previews for
  `uninstall --dry-run`, `update rollback`, `update --from-file`,
  `mod copy --replace`, `profile apply` and `profile switch` list them grouped
  by the mod that takes the files (five paths per mod, then "and N more"),
  and the web UI's plan views for the same kinds show the same list. The
  heir is computed from the load-order rule and the functions Apply itself
  uses, and the preview says it is expected: Apply still decides from live
  state and reports what it did. A plan lists each other mod's cached files
  at most once and reads the profile once, however many mods it turns off.
  Every
  plan document (`--dry-run --json`, `/api/v1` plans) gains an additive
  `handoffs` list (`path`, `root`, `from`, `to`), absent when there are none;
  a mod copy carries it per entry. An update from a mod site names none: the
  new version's files are not known until it is downloaded.

- **A collection import installs what it can, and the rest is left to
  finish (#660).** A collection import (NexusMods, `.lmmc`, a link) and a
  collection update are no longer all or nothing: one mod that fails no
  longer throws away the other 999. Every mod that installs is installed;
  each one that does not stays in the profile, in its place in the load
  order, with why and the one action that resolves it - answer its
  installer, use the mod's current file, retry the download, download it
  by hand, install a missing tool, or skip it (the skip is remembered, so
  an update does not add it back). The import never stops part-way to
  ask. It ends "Imported 998 of 1000 mods; 2 need you", with the command
  for each, and its last line is the command to run next. **`lmm profile
finish <profile>`** lists and resolves the list (`--retry <mod>|all`,
  `--use-current`, `--skip-file`, `--skip`, `--from <folder>`, the FOMOD
  flags, `--dry-run`, `--json`); a retry reuses the archives an earlier
  attempt downloaded, and says so. Deploy, launch, `profile switch` and
  `profile apply` run on an unfinished collection with a warning that the
  game may not behave as the curator intended, and leave its items alone;
  `lmm status` counts them. The web UI's API gains the `collection_finish`
  plan kind and `GET /api/v1/profiles/{name}/todos`; a collection import
  job that leaves items to finish succeeds, with them on its tally
  (`todos`, `total`).
- **Finish collection in the web UI (#660).** A collection import, update
  or finish that leaves mods to finish now reads "Imported 38 of 40 mods;
  2 need you" in amber, never as a green success ("Recorded", as the CLI
  says it, into a profile that is not the active one), and its notice and
  activity entry lead with **Finish collection** until the collection is
  finished; a clean one reads "Imported 40 mods". Finish collection lists each mod left with why and
  its one action - answer its installer (in the installer wizard), use
  the current file or skip a gone file, retry, or download it by hand
  (the fill folder chooser and drop zone) - beside Skip, plus Retry all;
  each is a plan to confirm, which says how many downloaded files it
  reuses. It opens from the Profile card ("Finish collection: 2 of 40 need
  you"), the profile's row in Manage profiles and the import's notice and
  activity entry. The deploy, switch and apply plans name the mods left to
  finish, the Profile card counts them, and Play's notice says the
  collection is incomplete. A gone pin the curator pinned exactly is
  marked so in the import plan. An activity entry's event log keeps only
  the latest progress line per mod; its failures, refusals and notes all
  stay.
- **A gone pin defaults to the mod's current file (#660).** When a file the
  collection pins is gone and a current file stands in for it, the import
  installs the current file without asking first, and the plan says so -
  and says when the curator pinned that version exactly (`curator_exact`
  in `--json`, beside `default`). `--skip <mod>` leaves it out instead. A
  gone pin nothing stands in for is left to finish rather than refusing
  the import. In the browser the current file is preselected, with Skip
  beside it.

- **A collection pinning a file NexusMods no longer offers is decided at
  plan time, per mod (#657).** Authors who remove old files on every update
  (the Unofficial Skyrim Special Edition Patch does) used to fail a
  NexusMods collection's whole import after every other download. The plan
  now finds such pins first, from the collection's own file list and at
  most one file listing per mod it does not vouch for. A file missing from
  the mod's listing is gone; an archived one is not (NexusMods still serves
  it, so the curator's file installs, with a plan note). Each gone pin is
  listed under **Needs your attention** with the current file that would
  stand in for it, in the gone file's role: the mod's current main file
  for a gone main file, a current file of the same kind whose name matches
  for a gone optional one (never a current main beside the curator's).
  `lmm profile import --nexus-collection` and `lmm profile sync
--collection` take `--use-current <mod>` (repeatable),
  `--use-current-all`, `--skip-file <mod>` (leave a gone optional file out,
  install the rest) and `--skip <mod>`; the web UI offers the same choices
  per mod, and Confirm waits until each is decided.
  Without a choice the import refuses, writing nothing, and `--json` carries
  the pins as the error's `details`. A mod installed at its current file
  keeps `from_collection` and records the pin it stands in for
  (`substituted_for:` in the profile file); a skipped mod is recorded under
  `collection_baseline: skipped:`. A collection update leaves a substitute
  while the same gone file is pinned and follows the curator's newer pin,
  keeps a skipped mod out while its pin is still gone, and brings it back,
  listed for attention, when the curator pins an available file
  (`--keep-skipped <mod>`, or the web UI's **Keep it skipped**, keeps it
  out, and the declined pin is remembered). It decides its own gone pins
  the same way; a mod you changed yourself needs its decided only when you
  take the collection's side of its conflict. The curator's installer choices are not
  replayed on a substituted archive: its installer asks.
- **A collection's plan is grouped, with a summary first (#654).** A
  NexusMods collection's import plan, and a collection update's, leads
  with a summary line: how many mods will be installed, how many are
  optional and how many of those are selected, how many installers will ask
  questions, how many to download by hand, how many external or
  prerequisite items, and anything lmm cannot import. Then the optional
  mods (each with its version, the curator's description, its file page
  and its id), then **Needs your attention** (installers that will ask,
  old-version files, items to get by hand and prerequisite steps, each
  with why), then every item. In the browser each count goes to its
  section, the optional mods are tick boxes beside their names with
  **Select all** and **Select none**, toggling one updates the summary,
  the full list is folded away until opened, and long names and notes wrap
  instead of running off the window. The `--json` plan gains
  `collection.source.summary` (and the update plan `source.summary`):
  the counts and the attention items with reason codes.
- **`lmm profile import --nexus-collection` takes `--optional <id>`
  (#654)**, repeatable, to include one optional mod by the id the plan
  lists, as `lmm profile sync --collection` already did and as the web
  UI's per-mod tick box does. On both commands, and in the web UI, an id
  that is not one of the collection's optional mods is now refused with
  the ids that are, instead of being accepted and opting nothing in.
- **Importing a collection is easy to find in the web UI (#650).** The
  profile picker's menu has **Import collection…** under **Manage
  profiles…**, and Mission Control's Profile card has the same button: it
  opens a small window with the Profiles window's own import inputs (a
  collection file, a collection's address, a Steam Workshop collection, a
  NexusMods collection). The search box (the omnibar and the search page)
  now recognises a pasted NexusMods collection address (with or without a
  revision), a bare slug when the search finds no mods for it, and an
  `https://` address of a `.lmmc` file, as it already recognised a Steam
  Workshop collection's link, and offers **Import it…**, which opens the
  same plan the Profiles window does. A NexusMods collection for another
  game than the selected one says so instead of offering an import the
  source would refuse.
- **`--nexus-collection` takes a revision's page address and an `http://`
  page address (#650).** `lmm profile import --nexus-collection
https://www.nexusmods.com/games/<game>/collections/<slug>/revisions/<n>`
  (or the `next.nexusmods.com` form) imports revision `<n>`, as
  `<slug>@<n>` does; naming a revision both ways is refused. An `http://`
  collection page address is read as its `https://` one: it only names the
  collection, which lmm always resolves through the NexusMods API over
  https (a collection fetched from a `.lmmc` address is still https only).
  The web UI's NexusMods input and its search box take the same forms, and
  the two parsers are held to one shared fixture.

- **Baldur's Gate 3's .pak mods deploy where the game loads them (#636).**
  On a game with the `baldurs-gate-3` adapter, every `.pak` a mod ships now
  deploys into the `Mods` folder in the game's Wine/Proton prefix
  (`drive_c/users/steamuser/AppData/Local/Larian Studios/Baldur's Gate 3/Mods`),
  directly inside it (a folder the archive wraps the pak in is dropped,
  since the game ignores a pak in a subfolder), instead of into `Data/`,
  where the game never reads it. Loose files, and a pak named like one of
  the game's own (a replacer), still go into `Data/`; a mod's `info.json`
  is no longer deployed, and a mod with two paks that would land on one
  name in `Mods` is refused, naming both. lmm finds the prefix as it does
  for a Bethesda game's `Plugins.txt` (`prefix:`/`prefix_user:`, else
  Steam's compatdata); when it can't, every flow that would deploy for the
  game is refused at plan time with a message naming what to set, and so
  is any uninstall, disable, purge or update of files already deployed
  there - lmm never puts the pak anywhere else, and never forgets one it
  cannot find. Every flow handles the new place: deploy, install, update
  and rollback, uninstall, disable and enable, purge, profile switch and
  apply, verify (and `--fix`), conflicts, mod files and snapshots, in the
  terminal and the web UI alike. A pak of your own with the same name
  (whatever its letter case, as Wine matches names) is kept first and put
  back when the mod's goes; lmm writes only inside the prefix's user
  folder, refuses a folder on the way that is a link elsewhere, and never
  removes a folder there. Wherever lmm lists a deployed file, one in the
  prefix is shown as `<prefix>/AppData/...`, and the web UI's Health card
  marks such a row with a **Prefix** badge; in `--json` and the web API, a
  document that reports a deployed file as an object gains the root value
  `"prefix"` (a mod_path file still has no `root` field, so every existing
  document is unchanged), and a refused plan answers 409. The game also
  loads a pak only once its `modsettings.lsx` enables it, which lmm
  doesn't write yet: after a deploy that placed one, both frontends say
  so. The adapter also knows the `bg3-replacer` mod type a NexusMods
  collection can state (deployed into `Data/`). Switching a game to
  `baldurs-gate-3` now warns that its paks move, and the next deploy moves
  them out of `Data/` with no reinstall; switching away moves them back.
  The database moves to schema version 28 (`deployed_files` accepts the
  new root), so an older lmm refuses to open it, as for every schema
  change.

- **The web UI installs several files of a mod at once (#637).** The
  install preview's file picker is now a checkbox per file instead of a
  single-choice list, so a main file and its patch install in one job, as
  `lmm install --file a,b` does. The main file starts checked as before,
  the preview lists every checked file, and Confirm waits until at least
  one is checked. When several of the files carry a FOMOD installer, the
  installer window asks about each file in turn, headed with its name. A
  selection the CLI refuses (a pak and an exmodz that are two forms of the
  same mod) fails with the same message.

- **The web UI offers Apply whenever a profile has drifted (#641).** The
  Profile card used to offer **Apply profile…** only when a listed mod was
  not installed at all, so a hand-edited version, other files (#639),
  other FOMOD choices or tree inputs (#614, #610), another mod type
  (#607), a mod left disabled or a changed override (#631) needed a
  terminal and `lmm profile apply`. Core now works out the active
  profile's drift by the apply plan's own comparison, without a download
  or a source call, and the card offers Apply whenever there is any,
  naming the reasons ("Differs from what is installed: 2 mods at another
  version, 1 override changed"). `lmm status --game <game>` prints the
  same line, and its `--json` (and `GET /api/v1/status?game=`) carries the
  counts as a new `profile_drift` member (`not_installed`, `version`,
  `mod_type`, `files`, `fomod`, `not_enabled`, `unlisted`,
  `switched_off`, `overrides`), absent when nothing differs. The override
  count is the one part that looks at the game directory; it is skipped
  when nothing about the game is override-related, and otherwise
  remembered until the next change lmm makes or the next edit of a
  profile file.

- **A collection's exact file lists, binary patches and bundled files
  (#610).** A NexusMods collection's replicate-mode items (`hashes`) now
  install only the files the curator listed, each checked against its
  md5; its BSDIFF40 patches are applied as the mod installs - only to the
  file each was made against, by its CRC32: any other file refuses the
  import with nothing written, a deliberate divergence from Vortex, which
  installs the file unpatched; and its `bundle` items install from the
  collection's own archive, like a `.lmmc`'s bundled files (#623), even on
  a free account. A patch in any other format raises `patch_format`, which
  stays unsupported. Both are recorded on the profile as each mod's new
  `file_list:` and `patches:` (keyed by file id), so a rebuild - a switch,
  an apply, a deploy that finds the cache gone, `lmm verify --fix` -
  installs the same tree, which is a cache variant of its own. An lmm
  collection carries them and requires `file_list` / `patches` (both join
  the supported features, and `bundled` is no longer refused for a
  NexusMods collection); a `.lmmc` carries the patches as
  `patches/<sha256>.diff`, and lmm keeps every imported patch under the
  game's `collections/patches/`. Paths are checked and never rewritten. A
  patch to code (a DLL, an executable, a system script or a loader
  configuration) needs `--allow-any-overrides` (the web UI's **Apply these
  patches**), and without it the import is refused rather than installed
  unpatched; a kept patch applies only to the mods' files an import
  admitted it for, so any profile document - an older export included, whose plan now
  lists its file lists and patches too - naming one for another file is
  gated the same way, and a patch whose result is native code applies only
  where that was allowed; a bundle holding code is held back as a `.lmmc`'s is. The
  plan, in the terminal and the web UI, lists each item's file list and
  patches and the bundled items. Of the 72 surveyed NexusMods collections,
  51 now import (40 before). See the guide's
  [Importing a NexusMods collection](docs/guide/profiles.md#importing-a-nexusmods-collection)
  and [the collection format](docs/collection-format.md#exact-file-lists-and-patches).
- **Update a collection profile from where it came from (#613).** `lmm
profile sync --collection` (in the web UI, **Update collection…** beside
  the profile in the Profiles window) fetches a profile's collection again
  (the address it was imported from, compared by the document's `id` and
  `version`, or its NexusMods collection's newest revision) and plans the
  update: the mods the new version adds, the ones whose pin it moves, the
  ones it no longer lists, and conflicts with mods you changed yourself
  (locked, unlocked, updated, rolled back, updated from a file, re-answered
  the installer of, reinstalled at another version or with other answers,
  set to update automatically, or re-linked; an update the auto policy
  makes on its own does not count). A mod the collection brought in follows its new pin even when
  locked (the lock was the collection's); a mod it drops is kept, as yours,
  unless you remove it (`--remove`, `--remove-obsolete`, or a tick box);
  and your own version of a conflicting mod is kept unless you take the
  collection's (`--override`, `--override-conflicts`, or a tick box). Mods
  you added keep their place. The plugin list, the file load orders (#620)
  and config overrides follow the same rule through a three-way merge against what the collection last
  applied: your on/off states, moves, added plugins and edited overrides
  stay yours, and where you and the collection both changed one the plan
  names the conflict and keeps yours unless you override it. An obsolete
  mod that fails to uninstall stays in the profile, installed, and the
  result says so. The new version passes every import check
  (the feature gate, held-back overrides, hooks listed and never applied),
  installs through the same all-acquired-first engine, and a NexusMods
  update drops the old revision's recipe from the cache once nothing uses
  it. `--dry-run --json` prints the plan. A plain `lmm profile sync` is
  unchanged. Profiles now mark each entry a collection brought in
  (`from_collection: true`) and record what the collection last applied
  to the plugin list and overrides (`collection_baseline:`); both are this
  machine's record, and no export carries them;
  and `lmm profile list --json`/`lmm status --json` profile rows carry
  `collection_origin` (`url` or `source`) for a profile that can update. A collection
  served as a `.lmmc` with bundled items updates them as an import installs
  them: an item holding code is held back without `--allow-any-overrides`,
  and one the profile already has stays at its version.

- **Cyberpunk 2077's archive load order (#620).** A Cyberpunk 2077 game on
  the new `cyberpunk2077` adapter (Steam detection sets it; `lmm verify`
  suggests it for a game added before) can keep the order its `.archive`
  mods load in, in the profile's new `load_orders:` block, and lmm writes it
  to `archive/pc/mod/modlist.txt` at every deploy. It is opt-in: a profile
  with no order leaves the list alone. `lmm load-order list|move|reset`
  (with `--dry-run` and `--json`) and the web UI's **Archives** tab in the
  Reorder window show the order (what placed each archive, and its mod) and
  change it; the first move records the order. An archive lmm
  did not deploy is never reordered: lmm lists every one where the game
  loads it now, as Vortex does, and a purge takes back the ones it added. A
  mod that ships its own `modlist.txt` is not written over, and the list lmm
  first replaced is kept: `lmm purge` and `lmm load-order reset` put it
  back, keeping what changed since. `lmm verify` reports an archive of lmm's
  the list has dropped or moved since (`load_order_drift`, with
  `fixed_load_order_drift` for `--fix`, which rewrites it). Deploy and purge (`--json`:
  `load_orders`) and their web readouts say what they did to the list.
  A NexusMods collection's archive order (`fbLoadOrders`) imports as the
  profile's order, the plan listing it with each archive's mod where the
  collection says; such a collection now imports on a game set up with
  `adapter: cyberpunk2077` (`file_load_order:cyberpunk2077-archive` joins the
  supported features, per game) and is still refused anywhere else. An lmm
  collection carries the order and requires that feature. The order's
  names are checked and never rewritten: a path separator, a control or
  formatting character, or an over-long name refuses the document. See the
  guide's [Archive load order](docs/guide/load-order.md). The REDmod order
  stays unsupported.

- **Bundled files in a collection (#623).** A `.lmmc` can now carry its
  author's own files - a compatibility patch, a config pack - under
  `files/<item>/`, named in the document by a `mods:` entry whose source is
  `lmm-collection` (the `bundled` feature, which leaves the unsupported
  set). `lmm profile export -o <file>.lmmc --bundle <mod>` (repeatable; in
  the web UI, **Export with my files…** in the Profiles window) carries the
  files of a mod imported from a file; a mod from NexusMods, CurseForge or
  any other source is refused, and a mod a collection already bundled is
  carried again by every container export. An import - from a file, an
  upload or an https address - lists each bundled item in the plan, checks
  its files against the version the document records (a digest of the
  files) and installs it like any mod. The container is kept under the
  game's cache, with an index of the items the import admitted, so a
  profile switch or apply, another profile, and `lmm verify --fix` rebuild
  an admitted item from it; nothing else does. A bundled item comes in only
  with its container: any other profile document naming source
  `lmm-collection` is refused, and so is an
  `lmm import --source lmm-collection`. `lmm-collection`, `lmm-merged` and
  `local` are reserved: a game cannot map them, and a custom source
  definition with one of those ids is now refused (one would have collided
  with lmm's own mods; rename it, and relink its mods with
  `lmm mod edit --source`). The container is untrusted: links, devices,
  absolute or `..` paths, backslashes, control characters, a path that is
  both a file and a directory, and paths differing only in case are
  refused, never rewritten, and items, files and their total size are
  capped. An item holding code (a DLL or other executable, a
  system script, a loader configuration) is skipped unless
  `--allow-any-overrides` (the web UI's **Import these bundled items
  too**). A plain YAML document cannot carry files, so a bundled item in
  one is refused. Bundled items are skipped by update checks, like local
  mods. New `--json` and `/api/v1` fields, all additive: the import plan's
  `collection.bundled` and each item's `bundled`, the import result's
  `bundled_skipped`, `GET /api/v1/profiles/{name}/bundle-candidates`, and an
  optional `bundle` list in `POST /api/v1/profiles/{name}/collection`.
  An older lmm still ignores a container's `files/` with its warning, and
  refuses a document requiring `bundled`.

- **A collection's FOMOD answers replay only against the curator's archive
  (#609).** A collection records each file's md5; before replaying the
  curator's installer answers, lmm compares it with the md5 of the archive
  it downloaded (computed by the download itself, so a large archive is
  never read twice). When they differ, the answers are not replayed: the
  installer's questions are asked, with the curator's answers selected, and
  the question says why - its new reason `archive_mismatch`, with the
  `archive_mismatch` object's `expected_md5` and `actual_md5` in the
  `--json` error details. The terminal walk prints both md5s and the web
  UI's installer window shows them. A collection that records no md5
  replays as before. Nothing new is saved on the profile: a mod installed
  later (after `--no-install`) is checked against the recipe of the
  NexusMods collection the profile came from, read once per command, until
  its answers have been installed once; a recipe that cannot be read is a
  warning, and the answers replay unchecked.
- **A NexusMods collection's install phases reach its installers (#609).**
  An installer's file checks (a patch that installs only when its target
  is there) see the mods of the collection's earlier phases, though none is
  installed yet, and never those of its own or a later phase, as Vortex
  installs a collection. A collection's items now download in phase order.
- **FOMOD installers see a plugin's real state (#618).** For a game whose
  plugin list lmm manages (Skyrim, Fallout 4, Starfield, ...), an
  installer's check that a plugin is active or inactive reads the profile's
  plugin list: a plugin the profile turns off is Inactive, as is a plugin
  of the game's own that its `Plugins.txt` leaves off; the game's masters
  are always active. Before, every plugin that was there counted as active.
  Recorded `file_states` now say `Inactive` for such a plugin.

- **Install a collection's pending mods from your downloads (#608).** The
  new `lmm profile fill <profile> [folder-or-archive...]` (your downloads
  folder when none is named) installs the mods
  a free NexusMods account's collection import left pending, from the files
  you downloaded by hand: each file is recognised by the size and md5 the
  collection's recipe records for it (re-fetched when its cache entry is
  gone), and installed as if downloaded, with the recorded installer
  choices (per file, for a mod with several installers, #634) and mod type, locked as the curator pinned it, and set to update
  automatically when the curator asked for the newest file. The plan lists
  what installs, what is still pending and why, and names each file of a
  pending file's size it did not use; the rest of a folder is only counted,
  by reason, so a folder chosen by mistake is never listed back;
  `--dry-run` and `--json` show it without installing. Only a folder's top
  level is read, links are never followed, a file is read only when its
  size is a pending file's, and your files are copied, never moved or
  deleted. In the web UI, on the collection import's entry in the activity
  tray or **Fill from downloads…** for the profile in Manage profiles,
  either choose the folder (the folder chooser opens at your downloads
  folder, from the new `GET /api/v1/fs/downloads`; a link to a folder is
  accepted as the folder itself; the server reads it as the command does,
  nothing is uploaded) or
  drop the files: only files of a pending size and at most 2 GiB are
  uploaded, up to four at a time. `lmm profile list --json` (and the web UI's profile list) name a
  profile's source collection under the new `collection` key.

- **Import a collection from a link (#622).** `lmm profile import
https://…` (in the web UI, the Profiles window's **From a URL** field)
  downloads an lmm collection - a `.lmmc`, its YAML, or an older profile
  export, told apart by the first bytes - and imports it as it would a file.
  The address must be `https`; a redirect to plain `http` is refused, and
  the download is capped as it arrives (64 MiB for a `.lmmc`, 4 MiB for a
  YAML document). Hooks are never imported from a link, even with
  `--with-hooks`: the plan lists them and the result counts them as held
  back. The profile records the address as its collection origin
  (`origin.import_url`), for a later collection update to fetch again; a
  `user:password@` part is used for the download and never saved. Only the
  profile file keeps the whole address: the plan, every `--json` document,
  the web UI and every message show it without its query string, a
  redirect never passes it on as a `Referer`, and no export carries it. An
  older export from a link imports into `--game`, or the game its
  `game_id` names, and takes `--as`.

- **FOMOD choices per file (#634).** A mod whose files each carry their
  own FOMOD installer - a NexusMods collection that pins a mod's main file
  and a patch file, each a FOMOD, such as Scrambled Bugs - now installs:
  each file's installer asks in the same round, headed with its file, and
  its answers are recorded per file (the profile's new `fomod_files:` block,
  keyed by file id; a mod with one installer keeps `fomod:`, written exactly
  as before). Answer a file's installer under `source:id#file-id` in a
  `--fomod-choices` file. An update hands each file's answers to the file
  replacing it and asks only about one whose installer changed; a rollback
  restores them; `lmm mod fomod <mod-id> --file <file-id>` (in the web UI,
  **Reconfigure installer…**'s installer list) changes one file's answers.
  The NexusMods collection import no longer refuses such a mod
  (`fomod_multi_file`); with #611's plugin order, the Skyrim sample
  collection `xk05aw` now converts with nothing refused. An lmm collection document (`.lmmc`, or
  a version-1 YAML export) that records choices per file requires the
  `fomod_multi_file` feature, so an older lmm refuses to import it rather
  than install it wrong. A plain profile file or version-0 export carries no
  such gate: an older lmm reads it as recording no choices for that mod, so
  its installers ask again, and it drops the block if it rewrites the file,
  as with `fomod:`. The rollback record keeps the per-file form in the
  existing database column, so no database migration. A mod's files share
  one install, so when two of its installers write the same file one of
  them has to win: the files layer in one order whichever command installs
  them - by file id, unless the profile's new `fomod_order:` list says
  otherwise - and a NexusMods collection's before/after rules between the
  mod's own files set that list, as Vortex would by installing each file as
  its own mod. An update pairs each file with the file replacing it by the
  source's own replacement, else by name or category, and asks again about
  a file it cannot pair rather than replay another file's answers.
- **More NexusMods collections import: Starfield, The Witcher 3, Baldur's
  Gate 3 and Stardew Valley mod types (#635).** A collection's mods carry
  Vortex's mod type, and a type the game's adapter does not know refuses
  the import. Starfield's `starfield-data-folder` now deploys into `Data/`;
  the new `witcher3` adapter deploys `witcher3tl` and `dinput` mods from the
  game folder, and the new `baldurs-gate-3` adapter deploys `bg3-loose`
  mods into `Data/`. `lmm game detect` sets the two new adapters for the
  games from Steam, and Mission Control and `lmm verify` suggest them for a
  game added before. Stardew Valley's SMAPI, which has its own installer, is
  now listed in the plan (CLI and web UI) as a step for you, with its page
  and how to install it, and the rest of the collection imports. Of the 72
  surveyed collections, 17 now import, up from 9. Witcher 3's
  `witcher3dlc` and `witcher3menumodroot` types are still refused.
- **Import a NexusMods collection (#607).** The new
  `lmm profile import --nexus-collection <slug|slug@revision|URL>` (in the
  web UI, the Profiles window's **NexusMods collection** field) reads a
  collection's list and its install recipe, converts them into an lmm
  collection and imports it as a new profile. The import is all or nothing
  while files are fetched: if any item cannot be downloaded, nothing is
  written, the profile included; a failure after that, while the fetched
  mods are installed, is reported as an incomplete import. Each mod is pinned to the exact file the curator
  chose, old and archived files included; an `exact` pin is locked, and a
  `latest` one installs the tested file and is set to update automatically.
  The curator's install phases and before/after rules order the profile (a
  rule naming a mod outside the collection is skipped, with a note), and
  recorded FOMOD installer choices are replayed (#609 stays open for
  checking each archive's md5 before replaying, and for install-phase-aware
  installer conditions). Items NexusMods does not host are listed with where
  to get them, and the curator's tool shortcuts are listed but never run.
  Optional mods are left out unless you add `--with-optional` (in the web
  UI, a tick box on each). On a free NexusMods account, which NexusMods
  serves no downloads to, the plan marks every mod a manual download with
  its file's page, and the import installs only what needs no download (a
  mod another profile already has) and saves the profile with the rest
  pending; if a Premium account lapses between the plan and the import, the
  import says once to plan again. A collection that needs something lmm
  cannot replay yet (an exact file list, bundled files,
  patches, a file-based load order, a mod type the game's adapter does not
  route) shows its plan, naming what is missing
  and which mods need it, and is refused with nothing written. The recipe is
  a `.7z`, so the import needs the `7z` command and says so when it is
  missing.
- **A NexusMods collection's plugin load order imports (#611).** The
  curator's plugin list becomes the profile's `plugins:` order (each
  plugin's active state kept; a name listed twice keeps its first place)
  and their LOOT-style plugin rules its `plugins.rules`: groups and the
  order between them, and each plugin's group, `after` and required
  plugins. Both spellings of the rule keys are read (`req`/`inc` and
  `requires`/`incompatible`). A collection whose curator marked the rules
  not to be applied (`excludePluginRules`) imports its order without them,
  with a note. lmm writes the order to `Plugins.txt` at every deploy, so a
  collection with a plugin order imports only into a game whose plugin
  list lmm manages (`adapter: bethesda`); elsewhere it is refused for
  `plugin_order`, and a rule marking two plugins incompatible, which the
  profile's rules cannot hold, is refused as `plugin_rules_incompatible`.
  Every collection import plan, in the terminal and the web UI, now
  summarises the plugin list it saves - how many plugins, which are
  inactive, the rules and groups, and whether lmm writes it - and warns
  when the rules form a cycle no load order satisfies (the import goes
  ahead; every deploy then reports the cycle until a rule changes). The web
  plan lists the whole order behind **Show the load order** (`--json`: the
  plan's `collection.plugins`, new). Of the 71 collections surveyed for
  #607, 25 now import (9 before).
- **A mod can state where it deploys (`mod_type`, #607).** A profile entry
  may carry `mod_type:` (a NexusMods collection's mod type: `dinput` for a
  script extender); every deploy routes the whole mod by it through the
  game's adapter, and a type the adapter does not know is refused with the
  reason. Import plans show it beside the mod. An lmm collection relying on
  one requires `mod_type:<type>`, which a game whose adapter routes the type
  supports. The installed row keeps a copy (database schema version 27).
- The NexusMods account tier is asked for afresh by every collection plan,
  checked again after 15 minutes otherwise, and at once after NexusMods
  refuses a download as Premium-only, so an upgrade or a lapse under a
  long-running `lmm serve` is noticed (#607).
- **`lmm plugins` and the web UI's Plugins tab (#617).** On a game with
  the `bethesda` adapter, `lmm plugins list` shows the plugin load order
  lmm writes to `Plugins.txt`: each plugin's state, its master/light/medium
  flags, the masters it needs (a missing one marked), what placed it (the
  game, the profile's order, new, a rule, a master, or external) and its
  mod, then the findings. `lmm plugins enable|disable|move|sort` and
  `lmm plugins rules list|add|remove` (with `lmm plugins rules group
add|remove`) change the profile's `plugins:` block and, for the active
  profile, write `Plugins.txt` at once; each takes `--dry-run`, and
  `--json` emits the new `core.PluginOrderReport`,
  `core.PluginEditPlan`/`core.PluginEditResult` and
  `core.PluginRulesReport` documents. A move or a sort records the order as
  you see it in the profile, so nothing else moves; a rule that would make
  the order impossible is refused with the existing
  `PluginOrderCycleError`; the game's own plugins and plugins lmm did not
  deploy are refused as not the profile's to change (to switch, to move, or
  as a rule's subject; they may still be a rule's `after`/`req`). In the web UI the
  reorder modal gains a **Plugins** tab beside **Mods** for these games,
  with the same order, badges and findings, and the same changes (sort
  previews first), over the new `GET`/`POST /api/v1/profiles/{name}/plugins`.
  See the new guide page, `docs/guide/plugins.md`.
- **lmm writes a Bethesda game's plugin list (#616).** On a game with the
  `bethesda` adapter, every flow that changes which plugins are deployed
  (`lmm deploy`, `install`, `update` and rollbacks, `mod enable`/`disable`,
  `uninstall`, `profile switch`/`apply`/`sync`, imports, `mod edit`/`copy`,
  `verify --fix`, and their web UI actions) now writes the game's
  `Plugins.txt` (and Skyrim 2011's `loadorder.txt`) in its Wine prefix, in a
  deterministic order: masters first, each plugin after its own masters, the
  game's own plugins never listed, then the profile's new `plugins:` block
  (an `order` of `{name, enabled}` and LOOT-userlist-shaped `rules`), then
  mod order, then name; a plugin the profile's order does not list yet loads
  last, after its own masters, as in LOOT, MO2 and Vortex. The order lmm
  computes is never written back to the profile. Plugins lmm did not deploy (installed by hand, or by the game's
  Creations menu) keep their place and their active state; lmm never
  deactivates one. An existing file keeps its name's spelling, its line
  endings and its comment lines where they were (the game's header at the
  top); a new one is `Plugins.txt` with LF endings, as the game writes its
  own. The list is written before `install.after_all` and
  `uninstall.after_all` hooks run, so a hook sees the final file and can
  adjust it. A list the game saves while lmm works out the order is read
  again rather than written over, and when lmm cannot read the game's
  plugin folder (a drive that is not mounted) it leaves the list alone and
  says so.
  lmm re-checks the prefix's user folder just before writing and never
  writes through a link. The deploy's result (`--json` and the web UI) gains
  a `plugins` object - status, the file, counts, and findings: a cycle among
  the rules (`plugin_order_cycle`, the list is left as it was), a missing
  master and too many active plugins (errors), a name with no Windows-1252
  spelling (a warning), and `prefix_unresolved` when lmm cannot find the
  prefix (the mods are still deployed). The findings are also the result's
  warnings. The file lmm first replaced is kept in its own
  `originals-prefix.json`, which older lmm never reads, and `lmm purge`
  puts it back (its result gains `plugins` too): lmm's own plugins come
  out, and every change made outside lmm since - a plugin added, turned on
  or off, or moved - stays. `lmm verify` reports the same findings and a new
  `plugin_drift` warning for one of lmm's own plugins that was moved,
  deactivated or dropped since; `--fix` writes the list again
  (`fixed_plugin_drift`). The web UI's deploy and purge readouts show the
  plugin list, and the Health card its rows. A collection document carries
  the profile's `plugins:` and requires the new `plugin_order` feature, so
  an older lmm refuses it rather than dropping the load order; a duplicate
  and a snapshot carry it too. The `lmm plugins` commands and the web UI's
  Plugins tab follow in #617.

- **Mod files that belong in the game folder are deployed there (#629).**
  On a game with the `bethesda` adapter, a script extender's loader and
  DLLs (`skse64_loader.exe`, `skse64_*.dll`, and the F4SE/SFSE/SKSEVR
  equivalents), an ENB's `d3d11.dll` and `enbseries/` folder, and the whole
  of an ENB preset or a `dinput8.dll` mod now deploy into the game's
  `install_path`, beside its executable, instead of into `Data/` where the
  game never loads them; the rest of the same mod still goes into `Data/`.
  Every flow handles them: `lmm deploy`, `lmm install`, `lmm update` and
  rollbacks, `lmm uninstall`, `lmm mod disable`/`enable`, `lmm purge`,
  `lmm profile switch`/`apply`, `lmm verify` (and `--fix`), `lmm
conflicts`, `lmm mod files`, snapshots, and a profile override on such a
  file (#630). When a mod's file replaces one the game ships (a stock
  `d3d11.dll`, say), lmm keeps the game's copy first and puts it back when
  the mod's file goes, exactly as it does in `Data/`. lmm writes and
  removes only inside the game folder: a folder there that is a link to
  somewhere else is refused, and the deploy says so. Wherever lmm lists a
  deployed file, one in the game folder is shown with the root named in
  front, `<game root>/d3d11.dll`, and the web UI's Health card marks such a
  row with a **Game root** badge. In `--json` and the web API, a document
  that reports a deployed file as an object (`lmm verify`'s findings,
  `lmm conflicts`, `lmm mod files`, a purge's or uninstall's kept,
  stranded and unshipped paths, a convergence's removed files, an install
  conflict, a snapshot's `deployed_files`) gains a `root` field,
  `"install_path"`, beside the path relative to it; a mod_path file has no
  `root` field, so every existing document is unchanged. A plain list of
  paths (a deploy plan's `link`, `remove` and `purge`, a purge plan's
  `remove`, an uninstall plan's `files`, the `removed` lists) spells a
  game-folder file `<game root>/...`.
  The database moves to schema version 26 (`deployed_files` records each
  file's root), so an older lmm refuses to open it, as for every schema
  change. A mod deployed into `Data/` before its game used the `bethesda`
  adapter has those files moved to the game folder by the next deploy (no
  reinstall needed), and an uninstall or purge before then finds them
  where they are; the warning `lmm game edit --adapter` and the web UI give
  when switching adapters now says so.

- **A profile override can change a mod's own file (#630).** A profile
  (or a collection) that overrides a file a deployed mod ships, such as a
  mod's `.ini`, now works under every link method: the deploy replaces
  that one file with a regular copy holding the override. The mod's link
  into lmm's shared cache is broken, never written through, so the cached
  mod every profile uses stays untouched; under `copy` the deployed copy
  holds the override. Every deploy-side flow treats the copy as the
  profile's choice: `lmm deploy` leaves it without warnings, `lmm install`,
  `lmm update`, a rollback and `lmm mod enable` place the copy rather than
  the link, and `lmm uninstall`, `lmm purge` and `lmm mod disable` remove
  it as they would the link. `lmm verify` reports it as the new status
  `deployed_overridden` ("mod file, overridden by the profile"; neither an
  issue nor a warning, and `--fix` leaves it), and the web UI's Health card
  shows the same row with an **Overridden** badge, without marking the mod
  unhealthy. Taking the override out of the profile and deploying again,
  or switching to (or applying) a profile without it, puts the plain link
  back; a switch or apply to a profile with it places the copy, even when
  the switch has no mods to change. A copy left behind after the override
  is taken out of the profile by hand is reported by `lmm verify` as
  `override_stale` (a warning), which `--fix` (or the web UI's Repair)
  resolves by putting the mod's own file back. When the file at the mod's
  path is your own - you edited the overridden copy, or replaced the mod's
  file before adding the override - the deploy sets it aside first, says
  so, and removing the mod or `lmm purge` puts it back; a file another
  game sharing the mod folder records is left alone, with a warning. An
  overridden copy that cannot be written (its folder leads outside the mod
  folder through a link) is deployed as the plain link, with a warning,
  rather than failing the mod. #621's interim skip and its warning
  ("this file belongs to a deployed mod; lmm cannot override a mod's own
  files yet") are gone.

- **Profile switch and apply converge every override, and preview it
  (#631).** `lmm profile switch` and `lmm profile apply` (and the web UI's
  Switch and Apply profile) now write the profile's overrides on files no
  mod ships, such as a stock game INI, as `lmm deploy` does - the game's
  own file is kept in lmm's originals store first. An override the new
  profile doesn't set goes back: the game's original returns, or a file
  the override created is removed. `lmm deploy` (and the web UI's Deploy)
  now does the same for an override taken out of the profile, where it
  used to leave the override in place. A file you changed after lmm wrote
  the override is left as it is, with a warning, and its original stays
  kept; the plans list it as `keep` (no change). An override written over
  such a file, where the game's original is kept already, first keeps
  your file in lmm's data folder
  (`snapshots/<game>/_originals/set-aside/`) and names where (`replace_changed`
  in the plans); see Fixed for `lmm deploy`. An override edited between a
  switch or apply plan and its confirm makes the plan stale, and taking
  away a file an override created also removes the folders it created,
  when they are empty. The switch and apply plans list every file the overrides change,
  mod files (#630) included, and the deploy plan lists the game files its
  overrides change: under "Will change N file(s) for the profile's
  overrides" in the terminal (write, rewrite or take the override away),
  as the new `overrides` list in the `--dry-run --json` plan (`path`,
  `root`, `action`: `place`, `update`, `replace_changed`, `restore` or `keep`, and the mod for a
  mod's own file), and in the confirm dialog's **Profile overrides**
  section. A switch or apply whose only changes are overrides is no longer
  `no_changes: true`: **`lmm profile switch` to a profile that differs
  only in its overrides now asks "Proceed?"** (pass `--yes` to skip it),
  where it used to switch without asking, and `lmm profile apply` no
  longer says "System already matches" when an override is out of date.
  Under the `copy` link method, an override deleted from the profile by
  hand is now taken away by the next apply too (#630's gap): lmm remembers
  where it wrote overridden copies, so it finds them without hashing every
  deployed file. And a switch to a profile that shares the mod now puts
  the mod's own file back in place of the other profile's override copy.
  The originals store's manifest gains three lists for this
  (`override_writes`, `override_copies`, `override_copies_game_root`) and a
  `set_aside` list; an older lmm ignores them.

- **A manual-download mod is updated automatically again once its author
  allows it (#627).** When CurseForge reports `allowModDistribution: true`
  for a mod lmm had marked manual-only (#543), the next update check clears
  the mark: from `lmm update`, or any check `lmm serve` makes. It costs no
  extra request, since the check already fetches every installed mod, and
  a mod with no pending update is cleared all the same. The mod takes part
  in **Update all**, `lmm update --all` and automatic updates again. The
  check says so once: `lmm update` (bulk or `lmm update <id>`) prints that
  automatic downloads are available again for the mod, the web UI's
  Updates card shows the same line until the next explicit **Check for
  updates**, and a `manual_only_cleared` list is added to the update
  check's `--json` document (and `GET /api/v1/updates`), to the batch
  result `lmm update --all --json` emits, and to the single-mod update
  plan. Only an
  explicit "allowed" clears the mark; a source that says nothing leaves it,
  and a later refusal records it again. `lmm mod show`, an update or
  install from a hand-downloaded file, an archive import, an adoption and a
  re-link clear it the same way when the source's metadata they read says
  so. Any source that reports the classification gets the same treatment.

- **lmm collections: a shareable, versioned profile export (#621).**
  `lmm profile export` now writes version 1 of lmm's collection format
  (spec: `docs/collection-format.md`): still YAML on stdout, so
  `lmm profile export coop > coop.yaml` works as before, and with
  `-o <file>` a compressed `.lmmc` container (`--plain` writes the YAML to
  the file). The document adds a stable collection id (minted on a
  profile's first export and recorded in the profile's new `collection:`
  block), the author's metadata (`--title`, `--author`, `--description`,
  `--instructions`, `--collection-version`; saved in that block too, so the
  next export reuses them, and the version is never raised for you), the
  game's portable identity
  (Steam app id, per-source ids) beside the author's `game_id`, mod display
  names, external items to get by hand, the curator's `origin` (kept
  through re-export, with a note that republishing is your call) and the
  `requires:` features it needs. `lmm profile import <file>` reads a
  `.lmmc`, a version-1 document or an older export: a collection is matched
  to your game by Steam app id, then source ids (`--game` when that is
  ambiguous), may be named with `--as`, lists its hooks, overrides, external
  items and missing sources before anything is written, imports its hooks
  only with `--with-hooks`, and is refused with nothing written when it
  needs a feature this lmm lacks (`CollectionUnsupportedError`). An older
  export imports exactly as before. In the web UI, **Export** downloads a
  `.lmmc`, and **Import** takes the same files, at the same sizes, as the
  terminal (it uploads the file), with a profile-name field for `--as` and
  a box each for `--with-hooks` and `--allow-any-overrides`.
  `lmm profile duplicate` makes the copy a new collection: no id (its first
  export mints one) and version reset, keeping the title, author,
  description, instructions and the curator's credit.

- **A `bethesda` game adapter for Skyrim SE/AE, Skyrim VR, Fallout 4,
  Fallout 4 VR, Starfield and Skyrim (#606).** `lmm game detect` now sets
  `adapter: bethesda` for those games from Steam, and finds Skyrim VR and
  Fallout 4 VR, which it did not know before. The adapter lays out archives
  packed relative to the game folder (a `Data/` folder, or SKSE's own
  archive) into `Data/`, and carries each game's plugin-order rules (where
  `Plugins.txt` lives, implicit plugins, master/light/medium header flags,
  the 255/4096/256 active limits) for the plugin list to come (#616). A
  game already in games.yaml is never switched: `lmm verify` prints an
  `adapter_suggested` note and the web UI's game page offers a **Use the
  bethesda adapter** button (`GameStatus` gains `suggested_adapter`, omitted
  when empty). Core gains a standard-library reader for plugin headers
  (`.esm`/`.esp`/`.esl` flags and masters). Script extender and ENB files
  are recognised as game-folder content, but still deploy into `Data/`
  until #629. The adapter answers #605's "uses a prefix" question for
  every game it recognises, so an unresolved prefix is reported for them.
  Switching an existing game to it warns, everywhere the switch is offered
  or made (`lmm game edit --adapter` on stderr, the verify note, and a
  confirmation on the game page), that mods already installed keep the
  layout they were installed with until they are uninstalled and installed
  again (`GameStatus` gains `suggested_adapter_warning`, omitted when empty).
- **games.yaml `catalog:` says which known game an entry is (#606).** For
  an install lmm cannot recognise by its Steam app id or a standard game
  id, such as a GOG or Epic copy under an id of your own,
  `catalog: skyrim-se` names its entry in lmm's game catalog (the games
  `lmm game detect` knows). lmm then treats it as that game: the `bethesda` adapter
  identifies it, and lmm suggests the catalog's adapter for it. Set it with
  `lmm game edit --catalog <id>` (`""` clears it) or the new **Game catalog
  entry** choice in the web UI's game editor; an unknown id is refused with
  the list of known ones, and one written by hand is a `catalog_unknown`
  note in `lmm verify`, never a load error. `lmm game show` prints it, the
  game's `--json` documents gain `catalog` (omitted when empty), and
  `GET /api/v1/games/known` lists the catalog.
- **A landing page for the project site (#625).**
  <https://donovanmods.github.io/linux-mod-manager/> now opens on a page that
  says what lmm is and who it is for, with screenshots of the web UI and the
  install options, and the user guide moves to
  <https://donovanmods.github.io/linux-mod-manager/guide/>. Every old guide
  address, such as `/linux-mod-manager/updates.html`, redirects to the same
  page under `/guide/`, keeping any `#section`. The page is plain HTML and
  CSS in `docs/site/`, with the web UI's colours and fonts and nothing
  loaded from another site. The Pages workflow now also builds the site on
  `develop`, without deploying it, so a change that breaks it shows up
  before a release.

- **A FOMOD installer engine, not yet wired into installs (#604).** The new
  `internal/fomod` package reads `fomod/ModuleConfig.xml` in any encoding
  real installers use and works out which files a set of installer choices
  installs, following Vortex's rules so a NexusMods collection's recorded
  choices reproduce the curator's install. It refuses C# scripted
  installers and OMODs rather than running them. Installs start using it
  in a later release (#354).
- **A Wine/Proton prefix for each game (#605).** `games.yaml` takes
  `prefix:` (the folder holding the game's `drive_c`) and `prefix_user:`
  (the Windows user folder inside it), both overrides: without them lmm
  finds a Steam game's own Proton prefix, `steamapps/compatdata/<appid>/pfx`,
  in any of your Steam libraries (the most recently used one if several
  have it), every time it needs it, and picks `steamuser`, or the only
  user folder besides `Public`, refusing one that links outside the
  prefix. `lmm game detect --json` shows the prefix it finds, without
  writing it to `games.yaml`; `lmm game edit --prefix` / `--prefix-user`
  set or clear them (`""`), as do two new
  fields in the web game editor; `lmm game show` prints the prefix lmm
  uses and where it came from, and its `--json` (and
  `GET /api/v1/games/<id>`) gains `prefix_status`. Nothing writes into the
  prefix yet: plugin order (#355) will, and for a game whose adapter needs
  it, `lmm verify` reports a prefix it cannot find as a
  `prefix_unresolved` warning.
- **An all-or-nothing import mode in core (#602).**
  `ProfileImportOptions.AllOrNothing` makes every acquire failure, not only
  an answerable one, refuse the whole import with nothing written. No
  frontend uses it yet; collection import will.
- **FOMOD installers install, for every game (#614).** A mod whose archive
  is a FOMOD installer (`fomod/ModuleConfig.xml`) is installed as the
  installer's choices say, rather than as the raw archive: only the chosen
  files, at the places the installer puts them, never the installer's own
  `fomod/` folder. This runs in `lmm install`, `lmm profile import`,
  `lmm import <archive>`, `lmm update` (and `--from-file`), profile switch
  and apply, and `verify --fix`. Scripted installers (`fomod/script.cs`)
  and OMODs are refused, never run.
  - What was chosen is recorded on the profile as a `fomod:` block beside
    `disabled:` and `category:`, with the hash of the installer it answers.
    Reinstalls, export and import, duplicate, `lmm mod copy`, re-links,
    switch and apply all reuse it, so they install the same files. Editing
    it, or importing a document with other choices, makes the next
    `lmm profile apply` reinstall the mod with them. A mod whose new archive
    is not an installer has its choices cleared, and a rollback restores the
    previous version's. An older lmm drops the block when it rewrites the
    profile.
  - A collection (#621) carries the choices in its `mods` entries and, when
    any mod records some, declares `requires: fomod`; `fomod` joins the
    features an import supports. An imported collection's choices are
    matched against the installer exactly as written, so a step, group,
    option or file name holding a control, escape or bidi/format character
    refuses the document rather than being cleaned, as do a malformed
    `config_sha256` or file state and more than 10,000 recorded entries or
    file states.
  - The installer's `fileDependency` conditions are answered from the
    profile being installed into: a file is present when a mod of that
    profile, or the game itself, provides it. The outcomes are recorded with
    the choices (`file_states:`), since they shape which files install.
  - An install with no recorded choices stops before anything is written,
    keeps the download, and reports the installer's questions: the error's
    `--json` details are the question document, and a multi-mod install or
    an import carries it as `fomod_choices_required` beside the existing
    `loader_required`, with the refusal code `fomod_choices_required`.
    Recorded choices that no longer fit the installer are asked about the
    same way, showing what no longer fits. (The prompts that answer them
    ship with this change, #615.)
  - Updates keep the choices. The update batch and automatic updates never
    ask: a mod whose new installer no longer accepts them is skipped with
    "installer choices need re-answering", and one that has just become an
    installer with "installer choices needed" (`fomod_reanswer: true` in
    `--json` for both); automatic updates list it with their failures.
  - A FOMOD mod installed before this release keeps its installed files and
    keeps working as before; `lmm mod show --json` marks it
    `fomod_not_run`, and reconfiguring it runs its installer (#615).
  - An archive member whose name is not a safe path is never installed and
    is reported as a warning. An installer that would copy more than four
    times its archive's size (plus 64 MiB) is refused.
  - Each set of choices gets its own cache entry beside the version
    (`<version>@<variant>`); the version shown everywhere is still the
    source's. The database gains `installed_mods.variant`,
    `previous_variant` and `previous_fomod` (schema versions 24 and 25), so
    rollback restores the right files and choices. After the upgrade, an older lmm refuses this database, as with
    every schema change.
  - Each cache entry records which version and variant it belongs to (a
    reserved `.lmm-key` file), so a source version that happens to spell
    another entry's folder, such as `1.0@abcdef123456`, can never read,
    replace or delete that entry; lmm refuses with an error naming both.
- **Answering FOMOD installers, in the terminal and the web UI (#615).**
  - At a terminal, `lmm install`, `lmm profile import`, `lmm import
<archive>`, `lmm install --from-file`, `lmm update` and
    `lmm update --from-file` walk the installer one step at a time, with
    each option's description (and the path of its image), keep the group
    rules (exactly one, at most one, at least one, all, any), and run the
    same command again with the answers. A step whose answer changes what
    comes next is checked against the installer first; nothing is
    downloaded twice.
  - Without a terminal, or under `--json`, `--fomod-defaults` takes the
    installer's own preselection (the question's new `defaults`, also on a
    reconfigure or when the recorded choices no longer fit) and `--fomod-choices <file.json>` takes the
    answers from a file (the profile's `fomod:` shape, or a collection's
    `choices` list; keyed by `source:id` when several mods ask). With
    neither, the command exits non-zero with the question: the `--json`
    error envelope's `details`, or a summary on stderr. A multi-mod install
    or a profile import whose result carries the question also exits
    non-zero now.
  - `lmm mod fomod <mod-id>` re-runs an installed mod's installer with its
    recorded choices preselected and installs and deploys the new selection
    in place of the old one, at the same version, keeping the mod's
    rollback history. When a changed answer brings up later steps again,
    they start from what was recorded, not from the installer's defaults.
    `lmm mod show` says whether a mod's installer was answered or never
    run. It also runs the
    installer of a FOMOD mod installed before lmm ran installers (which
    went in as the raw archive), replacing that install.
  - The web UI asks in a wizard, one step per page, with option
    descriptions and images, and re-posts the job with the answers; "Use
    the installer's defaults" answers a mod in one click, as
    `--fomod-defaults` does; the
    full mod page offers "Reconfigure installer…", and the activity tray
    "Answer installer…" on a failed job. Option images are served read-only
    from what the question kept (`GET /api/v1/fomod/images`): only images
    the archive contains, at most 8 MiB each, PNG, JPEG, GIF, WebP or BMP.
  - A collection import's plan, in the terminal and the web UI, names what
    the collection requires (`fomod` among it) and each mod's recorded
    installer choices (`installer_choices` on its items in `--json`), which
    are replayed as written; a collection whose recorded choices no longer
    fit asks, in the terminal and in the web UI's wizard.
  - The install, profile import, archive import, update from file and
    update batch jobs accept `fomod` answers; the new `mod_fomod` plan kind
    is the reconfigure. `lmm mod show --json` (and the mod page's document)
    carries the recorded choices as `installed.fomod`.
  - An update batch's `fomod_reanswer` skip now carries its question as
    `fomod_choices_required`, and the batch accepts answers, so the web UI
    asks when you update one mod, and `lmm update`'s batch answers it with
    the FOMOD flags (or at a terminal) and runs again over those mods. The
    update batch's terminal summary lists
    these mods with the `lmm update` command that asks, instead of under
    Steam Workshop items, and an automatic update held back for it is
    marked `fomod_reanswer` and says so on the Updates card.

### Changed

- **A mod's file list is reused across deploys, switches, applies and
  installs while the mod is unchanged (#676).** Every flow that needed a
  mod's files used to ask the source again, so a switch or apply of a
  353-mod collection could send hundreds of NexusMods requests for mods
  whose versions had not moved. lmm now keeps the last file list a source
  gave for each mod. It answers from it while the source's change signal
  (NexusMods' `updated.json`, #672) vouches the mod unchanged since, and
  otherwise fetches and replaces it. One change-signal answer per game
  serves a whole flow.
  - A stale list never picks the wrong file:
    - An install you ask for (`lmm install`, the web UI's Install) always
      asks the source, so "the latest file" is the latest. Its dependencies
      get their current files the same way (#676).
    - A flow that knows which file IDs it needs (a deploy's or switch's
      recorded files, a collection's pins, an install's `--file`) fetches
      the list again when one is missing.
    - A version that a stored list lacks is looked for once in the
      source's own list. That covers a version pin, and a switch, apply or
      deploy entry with a version and no file IDs.
    - An update fetches its new version's files fresh, and so do the
      archive-matching flows.
    - A download that finds its file gone fetches the list again and
      retries once in the same flow if the source still offers the file.
    - A mod its source no longer has drops the stored list. A throttle, an
      account refusal or a network error keeps it.
  - `lmm verify --refresh` and the web UI's Re-verify ask every source
    again.
  - Sources without a change signal are asked every time, as before.
  - The store is a database table (migration 30, `mod_file_lists`), kept
    per source, game and mod. It is bounded: lists for mods no profile has
    go after an hour, any list after 30 days, and the oldest past 5,000.

- **An update check and a verify fetch a mod's file list only when the mod
  has changed (#672).** Every check used to ask NexusMods for each mod's
  details and its file list, two requests per mod, every time. lmm now
  remembers what it found for each installed mod. When the source can say
  which mods changed since then, the rest are answered from that record:
  up to date, or the update it found last time.
  - NexusMods says so with one `updated.json` listing per game, the
    shortest of a day, a week or a month that reaches back to the
    least recently checked mod, as Vortex does. A mod last checked more
    than 28 days ago is checked in full, as Vortex does too: a mod's own
    `updated_time` follows its file uploads but not every change, so it
    cannot stand in.
  - Verify's version check skips a mod whose recorded version it already
    confirmed, unless the mod has changed. Its files are still checked
    every time.
  - Both frontends say how many: "340 mods unchanged since the last
    check, not asked again". The CLI prints it after `lmm update` and
    `lmm verify`. In the web UI it appears on the Updates card (or under
    the cards) and in the Health card's coverage line. `--json` gains
    `unchanged` and `version_unchanged` (additive).
  - An explicit refresh asks about every mod: `lmm update --refresh`,
    the new `lmm verify --refresh`, **Check for updates**, and
    **Re-verify** (`GET /api/v1/health` gains `refresh=1`).
  - The record lives in the database (migration 29, `mod_checks`), per
    profile and per installed version and file set. It moves with a
    renamed profile and goes away with the mod, or with a relink to
    another mod. A missing or unusable record only costs the fetch. Sources without
    a change signal are checked as before.

- **A large collection import no longer slows down as it goes (#661).**
  A profile import - a collection import or update included -
  `lmm profile finish` and `lmm profile fill` (and their web UI jobs) used
  to rewrite the whole profile file once per installed mod and re-read it
  for every mod they deployed, so their bookkeeping grew with the square
  of the collection's size. They now write the profile 25 mods at a time
  (or every 2 seconds), and once more when the install ends - finished,
  failed or cancelled - and read it once. A 600-mod import from a local
  test source (no real downloads) took 6.5 s and now takes 0.5 s; the
  profile file
  each flow ends with is unchanged, and no installed mod ends a cancelled
  run without its profile entry.

- **`lmm profile apply`, `lmm profile switch` and `lmm profile sync` write
  the profile in batches too (#663).** The three (and their web UI jobs)
  rewrote the whole profile file once per mod, the same slowdown #661
  removed from imports. They now write it 25 mods at a time (or every
  2 seconds), and once more when the loop ends. On a local test source (no
  real downloads), applying a 600-mod profile drops from 7.3 s and 600
  profile writes to 0.75 s and 24, a switch into one from 8.3 s to 0.8 s,
  and a sync of 600 entries from 2.9 s to 0.1 s; the profile file each one
  ends with is unchanged. When a profile write fails, all three report it
  once, naming the mods the profile does not record (an import used to
  report a failed mid-batch write a second time).

- **An install takes files from one version of a mod (#647).**
  `lmm install` used to accept files of different versions together (through
  the file picker or `--file a,b`), install them all, and record one
  version, so the mod's files no longer matched its recorded version and a
  later update or rollback worked from the wrong one. Now, when a mod's
  files span more than one version, the picker asks for the version first
  and then lists only that version's files, as the web UI's picker already
  did; `--version` skips the version step, and `--yes` installs the same
  default file as before. A `--file` list naming files of different
  versions is refused with "these files belong to versions X and Y; pick
  one version", nothing downloaded, and the `--json` error's details carry
  the code `mixed_version_files` and each version's files. The web UI's
  API refuses the same selection the same way. A file the source gives no
  version goes with any version. **Behaviour change:** a mixed-version
  `--file` list that used to install now fails.
- **Only copies of one main file must share a version (#662).** #647's
  rule is narrowed to what actually breaks. An optional, update or
  miscellaneous file (by the source's own category) often carries its own
  version, such as a 1.2 patch for a 4.3 main file, and may now go with any
  version's main file. And two main files conflict only when they are
  copies of one file: an author may version a mod's parts separately, such
  as "Core 1.2" beside "Textures 1.0" or "Textures 2K" beside "Textures
  4K", and those install together. Two files are copies only when their
  names are the same once each name's own whole version (and a download's
  upload timestamp) is taken out: `SkyUI_5_2_SE.7z` at 5.2 and
  `SkyUI_5_1_SE.7z` at 5.1 are copies, as are two NexusMods downloads of
  one file at different versions; `Core` and `Textures`, `2K` and `4K`,
  `Part1` and `Part2`, or `Disc_1` at 1.0 and `Disc_2` at 2.0 are not. A file the source gives no
  category, or one in an archived category (where a source keeps an old
  file of any role), counts as a main file, so a source that does not
  classify its files keeps #647's rule for copies. `lmm install` asks for
  a version only when copies of one main file span more than one, and then
  lists the chosen version's files followed by every other file that is
  not a copy of one of them, each labelled with its version; the web UI's
  picker does the same (its plan carries the new `file_copies` member). A
  `--file` list of a main file and another version's optional patch, or of
  two separate components at their own versions, which #647 refused, now
  installs; two copies of one main file at different versions are still
  refused. A mod's recorded version is now named by its main file
  whichever file the source lists first.

  A profile entry whose stored main files hold copies of one file at more
  than one version (recorded before #647, or edited by hand) is no longer
  replayed as it is or partly dropped without a word. `lmm profile apply`,
  `lmm profile switch` and `lmm profile import` (and their web UI jobs)
  heal it: of each file, the copy at the entry's recorded version stays
  (the newest copy when none is at it) and the other copies are dropped;
  separate components and every optional, update and miscellaneous file
  stay. Each plan says so before you confirm ("1 mod(s) have stored main
  files of more than one version: ~ Mod: keeps version 2.0, drops
  main-1.0.zip (1.0)"), names a separate component it keeps at another
  version, and says how to use a dropped copy instead (reinstall the mod at
  its version); its `--json` carries the new `heals` member. The run
  records the files it kept on the profile, so the next apply has nothing
  to do. Switch and import plans ask the source about at most 25 mods for
  this and say how many they left for the run (`heals_unchecked` on an
  import plan). A deploy that has to download a mod again, and an update -
  an automatic one included - heal the same way and warn, since neither has
  a file-level plan; neither ever drops a separate component, and a deploy
  whose heal would move the mod to another version skips it, saying so. A
  stored entry keeps its recorded version while any of its files carries
  it, so a mod recorded before this change rebuilds as it was.

  A collection's own entry is never healed: it installs the curator's exact
  files, and the plan notes copies at several versions (`curator_mixed` on
  an apply plan; a switch warns as it installs it, and a NexusMods
  collection's import notes it). One change for a collection entry pinned
  at a version none of its files carries: it now installs exactly those
  files and records their version, where it used to look for other files
  at the pinned version.

- **A failed collection item gets advice that fits it (#660).** "Reinstall
  the mod or run 'lmm update' to adopt the current version" is an
  installed mod's remedy; a collection item whose pinned file is gone was
  never installed, so its text is the fact alone and its to-do carries the
  action. An installed mod keeps the old sentence.
- **A collection import with failed items is no longer refused (#660).** It
  used to write nothing when one mod failed (C2's all-or-nothing rule);
  the owner ruled that out. The CLI exits non-zero while anything is
  left to finish (a gone pin nothing stands in for included), and
  `--json` gains `todos` and `total`; a free account's import, whose mods
  are pending downloads, still exits zero. A gone pin no longer refuses an
  import or update, so `CollectionGonePinsError` (#657, never released) is
  removed. `profile export --json` no longer carries a mod's
  `substituted_for` (nor its new `todo`): both are this machine's records,
  which the YAML export already left out. A snapshot keeps both, and a
  restore puts them back. A NexusMods account that stops being served downloads
  mid-import now leaves each mod a manual download rather than refusing.

- **Every field and form in the web UI is drawn one way (#653).** The
  control system that made every button one height and look (#518) now
  covers every other control and every form: text fields, selects and
  text areas share the button height, so a field and its button line up;
  checkboxes and radios are one size in the accent colour, and Setup's
  automatic-update setting is drawn as an on/off switch; every file picker
  is a real button you can reach with Tab (Setup's **Choose archive…** and
  the fill drop zone's **Choose files…** were labels dressed as buttons);
  a refused field is outlined in red beside its reason. Every dialog,
  Setup panel and the mod slide-over lays out its fields the same way:
  heading, fields, buttons, hint. Visible changes: a checkbox sits beside
  its text everywhere (several collection-import and collection-update
  options stacked the box above the text); the add-game form's catalog
  search field and **Search** button share a row; a plan's Advanced choice
  (deploy's link method) puts its label over its select; Setup's fields
  keep a reading width. The audit, by surface: Setup (games and the add
  form, the game editor, authentication, custom-source editor, archive
  import, adopt, search indexes, updates); the profiles window (create,
  rename, duplicate, export with files, fill from downloads, the four
  import sources) and **Import collection…**; the confirm windows' option
  controls (install's version and files, re-link, copy, purge's
  type-the-name, update-from-file's version prompt, every Advanced
  option); the FOMOD wizard and installer picker; the plugins tab's rule
  and group forms; the library toolbar and search page filters; the mod
  slide-over's settings and category. [docs/control-system.md](docs/control-system.md)
  says which class to use for what, and ratchet tests fail on a control or
  form styled by hand, plus a browser test that opens all 40 dialogs and
  forms in both themes (and again at a phone width). Whether a game maps the Steam Workshop, NexusMods or CurseForge
  is now decided by one rule everywhere in the web UI (a non-empty
  identifier, as core decides it), where the import window treated an
  empty mapping as mapped.

- **Removing the mod that wins a shared file hands it to the next mod in
  load order (#633).** When two enabled mods ship the same file and the one
  later in the load order goes - `lmm uninstall`, `lmm mod disable`, an
  `lmm update` (or rollback, or update from a file) to a version without
  the file, `lmm mod copy --replace` with a version without it, or a
  `lmm profile switch` / `lmm profile apply` that turns it off - the next
  enabled mod in load order that ships the file now has its copy deployed
  there in the same command, instead of the game's original coming back
  (or the path staying empty) until the next `lmm deploy`. The original
  lmm set aside stays set aside, and goes back only when no enabled mod is
  left to ship the file. This works under both deploy roots (the mod
  folder and the game folder) and all three link methods; a file the
  profile overrides stays overridden, and a file that is yours is still
  left alone. Each command says which mod's file now holds the path, as a
  warning naming the path's final owner once, however many of its steps
  passed it on; the web UI's readout for an uninstall, a disable, an
  install, an update, a rollback, a copy, an installer reconfigure, a
  profile import, an apply or a switch now shows a job's warnings where the
  job finished (only a switch's did before), an update batch's toast
  carries its items' warnings, and `lmm conflicts` and the web UI's
  conflicts view name the new owner.
- **The `--fomod-choices` error for several questions names the per-file key
  (#634).** An unkeyed choices file that meets more than one installer now
  says "answers one installer, but N ask; key its answers by mod
  (source:id), or by file (source:id#file-id) for a mod with several
  installers". The exit status is unchanged.
- **Profile overrides are written more carefully (#630).** Each override
  now replaces its file atomically (a temporary file renamed into place),
  and its directory is opened one step at a time from the game folder
  without following a link, so a directory swapped for a link while the
  deploy runs can no longer carry the write elsewhere. A directory, pipe
  or device at an override's path is refused before anything opens it (a
  pipe used to be able to hang the deploy). The warning for a link or a
  hard link the override will not write through now says it is one lmm
  did not deploy, rather than blaming a mod. In the web UI a profile
  document (`.lmmc`, `.yaml`, `.yml`, `.json`) over 64 MiB is refused when
  it is uploaded (413) rather than when the import is planned, and a plan
  no longer reads, and removes, an upload another running import is
  using.

- **`lmm profile export` writes the collection document (#621).** Its
  stdout output gains the version-1 keys (`lmm_collection`, `id`,
  `version`, `game`, …), writes only the hooks a profile sets (no `null`
  entries), and no longer includes the profile's `link_method` (or its
  default flag, which no export ever carried): both are machine
  preferences, so a backup restored by export and import no longer brings
  back an explicit link method. An older lmm still imports the new
  document by its `name` and `game_id`. `--json` is unchanged.
- **The first export of a profile writes to it (#621).** It records the
  collection id (and any metadata flags) in the profile, which takes lmm's
  operation lock: while another operation runs (a `lmm serve` job, say)
  that export fails and asks you to retry, after a shell `>` has already
  emptied its target file. Later exports with nothing new to record do not
  write. In the web UI, Export records the identity with a POST before the
  download, whose GET never writes.
- **`lmm profile import` now holds back hooks and some overrides from
  every file, older exports included (#621).** This is a deliberate
  incompatibility (owner ruling). Re-importing your own older export now
  needs **`--with-hooks`** to keep its hooks, and
  **`--allow-any-overrides`** to keep any of your own overrides that are not
  a text config file - a `.lua`, `.sii` or `.dat` file, a file with no
  extension, or a loader configuration (`doorstop_config.ini`,
  `enblocal.ini`). Without those flags the import still succeeds, and
  what it held back is skipped, so read its last lines. Every hook and
  every override a file carries is listed before anything is written. An
  override is imported by default when it is a text config file (`.ini`,
  `.cfg`, `.conf`, `.txt`, `.json`, `.xml`, `.toml`, `.yaml`, `.yml`,
  `.properties`, `.config`, `.ltx`, `.lsx`, `.cvars`, `.ron`) and not a
  loader configuration, which can make the game load a DLL. The result
  says what was held back and names the flag (`--json`: `hooks_withheld`,
  `overrides_skipped`); the web UI's import has a box for each. A file
  whose hook or override path holds control or formatting characters, or
  whose override path is absolute or leaves the game folder - all
  accepted before - is now refused, with nothing written. A profile you
  already have, and overrides you set yourself, are unaffected.
- **A profile override is never written through a link (#621).** Writing
  an override used to follow links in the game folder: a linked directory
  could take the file outside the game folder, and a mod file deployed as
  a symlink (the default) or a hardlink had the override written into
  lmm's shared mod cache. Now a directory link must stay inside the game
  folder, and a file link that stays inside it is replaced by a regular
  file. An override of a deployed mod's own file (a symlink out of the
  game folder, or a file with more than one hard link) was skipped with a
  warning until #630, which replaces the mod's file with an overridden
  copy instead (see Added). Each override stands on its own: one that is
  refused is named in a warning, and the rest are still written.
- **A version-0 profile document's `collection:` and `external:` keys are
  ignored on import (#621).** No version-0 export carried them; only a
  checked version-1 collection sets them.
- **Installing several mods, and importing a profile, now download
  everything before writing anything (#602).** A profile import, an install
  with dependencies and a multi-mod install acquire every mod first
  (download, verify, extract), then write them. Most of the time this only
  changes the order of the progress lines: the download lines for every mod
  come first, then the **Installed** lines, and an import's
  `✓ Imported profile` line now follows the downloads. An install's
  `install.before_all` hook runs after the downloads, and
  `install.before_each` runs right before each mod is written; their
  environment is unchanged, and a failing `before_each` still skips just
  that mod in a multi-mod install.
- **A mod that needs a mod loader now stops the whole import or install
  before anything is written (#602).** Previously, when one mod in a profile
  import needed BepInEx and the game did not declare it, the profile and
  the other mods were saved and only that mod failed, and running the import
  again failed with a stale-plan error. Now nothing is written: not the
  profile, not the other mods. lmm names every mod that needs the loader
  (one requirement, one set of setup steps), marks the rest as held back,
  and keeps the archives it downloaded, so running the same command again
  after `lmm game edit --loader` does not download them again (a Steam
  Workshop item fetched through steamcmd is not kept, and is fetched again;
  a kept archive is only reused for the same version of the mod). A failing
  `install.before_all` hook keeps the downloads the same way. The exit code and
  `--json` documents are unchanged in shape: an import still fails with its
  incomplete-import document and a multi-mod install still exits 0 with its
  install result, each with new `refused` and `loader_required` keys, and
  every listed mod carries a `refusal` code (`loader_required` or
  `held_back`). The loader refusal document gains a `mods` list when it
  covers more than one mod. The web UI shows the loader setup steps for
  these too.

- **The mod cache is addressed by one key (#603).** Internal groundwork
  for FOMOD installer variants: every cache lookup now takes a single key
  (game, source, mod, version, and a variant that is always empty for now)
  instead of four loose strings. Nothing changes on disk: every cache entry
  keeps exactly the path it has, and a future variant will live beside its
  version as `<version>@<variant>`.

### Fixed

- **An adopt no longer leaves a profile entry without its installed mod
  (#687).** Adopting a mod the scan matched on a site saved its record
  under the site's own game id (CurseForge's number for World of
  Warcraft), while its profile entry went to lmm's game. The profile then
  listed the mod, and lmm had no record of it: the Profile card showed "2
  mods in this profile are not installed: 1815567 and 26886", and
  TradeSkillMaster looked as if it had not been adopted. The record now
  always goes under lmm's game, beside its entry. Verify now reports
  entries an earlier adopt left this way, and `lmm game prune` removes the
  records it saved under the site's id (see Added).
- **A shared first or last word is no longer an adopt match (#687).** The
  scan's name matcher adopted `LoreForever` as CurseForge's
  `ExploreForever`: they share the long word "Forever", and the rest
  ("Lore" against "Explore") is only three letters apart. The words the
  two names don't share must now be a spelling difference themselves:
  `Immersive Armor` still matches `Immersive Armours`, `Grass FPS Boost`
  matches `Grass FPS Booster`, and `Run For Your Life` matches
  `Run For Your Lives`.

- **A lone Mission Control card keeps the full width beside a quiet line
  (#682).** After you skipped one of two updates, the Updates card holding
  the other shrank to about a quarter of the width, cut the mod's name to
  "A…" and wrapped its buttons onto three lines. Any of the quiet lines
  under the cards did this: skipped updates, known conflicts, the
  unchanged line and the collection note. They now sit under the cards
  instead of inside the cards' grid, so a lone card spans the row again
  and two to four cards share it as before.

- **The web UI's server tests no longer flake on shutdown (#681,
  test-only).** `TestAPIHealth_RefreshAsksEveryModsSourceAgain` failed
  about one run in 25 under `-race` with "shutting down: context deadline
  exceeded". Nothing lmm started was still running. The test sent two
  GETs through Go's shared default HTTP client, which sometimes dialed a
  spare connection and left it unused in its pool. A graceful shutdown
  waits up to five seconds for a connection that has not sent its first
  request, which is the whole of the test server's grace. Every test in
  `internal/serve` now sends through a client of its own and closes its
  idle connections before the server shuts down. A new ratchet,
  `TestServeTestsUseAPrivateHTTPClient`, keeps the shared client out of
  the package. The server itself is unaffected: it waits up to 10 seconds
  by default, so a stray connection like this one is closed at the
  five-second mark.

- **A file many releases share a name with is identified by its content
  (#680).** TradeSkillMaster names every release `TradeSkillMaster.zip`, so
  installing it from a downloaded file asked for the version and then
  warned that `TradeSkillMaster.zip` was "not the file lmm tried to download
  (TradeSkillMaster.zip)". When several of the source's files share the
  archive's name, install from a file and update from a file (`lmm install
--from-file`, `lmm update --from-file`, and both in the web UI) now
  compare the archive's exact size and checksums with what the source
  declares for each of them. Exactly one match is that file: its version
  and file ID are recorded and no version is asked. The expected file is
  `advertised` as before; another release (an older one, or a Classic build
  of the same name) is still a mismatch you confirm with "Install anyway" /
  `--accept-mismatch`, and the warning names both by version. Identical
  bytes listed under several file IDs count as the expected file when it
  is one of them. Several matches, or nothing to compare, is a new
  `ambiguous` match while the expected file is still among them (or
  nothing is expected): the plan says lmm could not tell which file it is
  (and that it may be the expected one), asks for the version, records no
  file ID, says so once rather than in a second warning, and needs no
  confirmation of a mismatch. When the content has ruled the expected
  file out, the archive is one of the others: a mismatch again, worded as
  such. Content that matches none of them is said to be a different
  build. A checksum match is preferred; a size counts only when one file
  alone has it. The archive is read only for checksums a listed file
  declares, and a cancelled plan stops reading it. Source files carry two
  more declared checksums, additive `md5` and `sha1` fields, which
  CurseForge fills from its file hashes (NexusMods' file lists declare
  sizes, not checksums). The plans gain additive `same_name`,
  `matched_by`, `candidates` and `match_note` fields; the mismatch and
  version-required errors' `--json` details gain `same_name` (and
  `matched_by` and `candidates`, or `note`).

- **A NexusMods file without a byte size no longer reports its size in KB
  as bytes (#680).** NexusMods' file list gives `size_in_bytes`, and also
  a legacy `size` that is in kilobytes (it always equals `size_kb`). When
  `size_in_bytes` was missing, lmm took `size` as bytes, which is 1,024
  times too small; the size is now unknown instead, so nothing compares a
  download or an archive against a wrong number.

- **A verify of a large profile is fast again, and says what it is doing
  (#677).** Checking the files a profile deployed looked up each path's
  records with a query the database could answer only by reading every
  deployed-file row of the game, so the check grew with the square of the
  profile's size: about 37 of the 45 seconds a verify took on a World of
  Warcraft profile with 23,000 deployed files. A new index (schema
  version 31, added automatically on first run) takes each lookup
  straight to that path's rows, so its cost barely grows with the
  profile; on a synthetic profile of 20,000 files that step went
  from 35 seconds to under half a second. Deploys and purges use the
  same lookup, so they speed up too. The steps after the version checks
  now report progress as well: the Health card's loading line names
  each step with its position ("Checking deployed files
  (1,200/23,236)…") instead of holding the last version check
  ("16/16"), the activity tray's row for a **Repair** (`verify --fix`)
  job names the step too, and `lmm verify -v` prints a line as each
  starts. A verify progress event, the web UI's `read_progress` frame and
  its job progress frame (as `verify_<phase>`) gain an additive `phase`
  field (`versions`, `files`, `deployed`, `blocked`,
  `records`, `convergence`), and the later steps' events are throttled
  to about one per percent.

- **NexusMods rate limits are waited out, said, and read as rate limits
  (#671).** A verify of a large collection hit Cloudflare's error 1015 on
  `api.nexusmods.com`, and every throttled request became a "could not
  check version" row carrying the raw JSON. NexusMods requests, REST and
  GraphQL alike, are now retried on a 429 or a 5xx: the wait a
  `Retry-After` header names is honoured, and so is the `retry_after` in
  Cloudflare's JSON body, which sends no header; otherwise lmm backs off
  exponentially with jitter. A request makes at most three attempts and
  waits at most two minutes in all. A longer wait is not slept through:
  lmm holds off NexusMods until then, and a short hold is waited out
  instead of failing every remaining mod. When NexusMods' quota headers
  (`X-RL-Hourly-Remaining`, `X-RL-Daily-Remaining`) say both budgets are
  spent, lmm sends nothing more until the hourly reset, or until the key
  changes: the quota is the key's, while a throttle's hold is the host's.
  - The wait is said while it runs ("Rate limited by NexusMods; retrying
    in 30s (attempt 2 of 3)."): on stderr in the terminal, on a job's
    progress and in the tray in the web UI, and now on the Health card's
    and the Updates card's loading line too, which are reads rather than
    jobs (`read_progress` frames gain `notice`, additive).
  - A throttle that outlasts the retries reads "NexusMods rate limit: try
    again in 30s", and `lmm verify` prints "could not check version
    (NexusMods rate limit: try again in 30s)", or "(lmm is not asking
    NexusMods again until 14:05:00)" while lmm holds off, rather than
    "source unreachable". The doubled "getting mod files: getting mod files:" is
    gone.
  - Verify no longer asks the source about a mod the profile's collection
    locks, as the update check already doesn't (#667): the collection pins
    its files, whose hashes verify still checks, and moves them itself.
    `lmm verify` says how many it left to the collection, the Health card's
    coverage line does too, and `--json` gains `collection_locked`
    (additive).
  - The retrying transport is now one shared piece
    (`internal/source/httpclient`) under NexusMods, Thunderstore and Steam
    Workshop. Steam Workshop honours a `Retry-After` as a floor rather than
    halving it, holds off past 30 seconds rather than cutting the wait
    short, and reports its waits like Thunderstore does.

- **An import's switch keeps its progress step in a view opened late
  (#669).** The web UI showed a collection import's switch to its profile
  (#666) as its own step, with an indeterminate bar, only if a progress
  view had been on screen when the switch began. A tray opened afterwards,
  with the progress toast dismissed, or the page reconnecting mid-switch,
  drew the switch's downloads as a determinate bar again, which could go
  back from where the import left it (#664). The step is now told from
  each progress frame alone.

- **The web UI's Activity tray keeps one size while jobs run (#670).** The
  tray grew to fit a running job's progress line, which changes with every
  mod's name and download, so during a multi-mod job its width and
  position jumped on every step, as the running toast did (#665). The tray
  now has one width (26rem, or the screen less its margins on a phone,
  allowing for a scrollbar). A running job's progress is two fixed lines:
  what is happening and where ("Downloading · Better Lights · 12 of 40"),
  then the download's bytes or the step's own message. The second line
  stays reserved, and empty, when there is nothing to show. A line too
  long for the tray ends in an ellipsis and shows its full text on hover,
  and the counters use tabular figures. An expanded job's event list keeps
  its own height limit and scrolls.

- **The web UI's running-job toast keeps one size (#665).** During a
  multi-mod install, such as a collection import, the progress toast in
  the bottom right changed size with every step, because its text changes
  with each mod's name and download. It flickered and was hard to read.
  Toasts now have one width (24rem, or the screen less its margins on a
  phone). A running toast's detail is two fixed lines: where the job is
  ("12 of 40 · Better Lights"), then what it is doing ("downloading 42% of 118
  MB"). The second line stays reserved, and empty, when there is no step
  to show. A line too long for the card ends in an ellipsis and shows its
  full text on hover. The counters use tabular figures.

- **An update shows every step after its download (#664).** An update said
  "Download done" for its mod and then nothing while it extracted the
  archive, ran its hooks, replaced the deployed files and recorded the new
  version, and its web bar sat where the download left it. The web UI's
  update readout, its tray entry and the job's event list now name each
  step for the mod - "Extracting · OpenMap", "Installing · OpenMap",
  "Recording · OpenMap", "Updated · OpenMap", and "Running hook" for a
  configured hook. An update's bar moves on at each step, within its mod's
  share of the batch, instead of sitting at the download's percentage, and
  never goes back: a mod with several files places each file's download
  after the one before it, and a warning holds the bar where it is. The
  batch's own lines read "Updating" and "Updated" rather than "Batch item",
  and every flow's "Download done" now reads "Downloaded", since it follows
  the extraction.
  `lmm update` for one mod, and `lmm update --from-file`, print "Extracting
  mod-2.0.zip..." and "Deploying to game directory..." under the header, as
  `lmm install` does; `--verbose` adds the hooks and "Recording the
  update...", and is where a batch (`lmm update --all`) prints them, beside
  its download percentage. The extraction step is one new event phase for
  every flow that extracts a download, so an install, a deploy's
  re-download of a missing cache entry, a profile switch or apply, and an
  import report it too, under each flow's own scope. New event phases
  (additive): `archive_extracting`, `update_running_hook`,
  `update_installing`, `update_recording`, `update_mod_updated`; an
  update's download and extracting events also carry `file_index` and
  `file_total`, as does the activity stream's progress frame.

- **A cancelled `lmm profile apply` no longer leaves an installed mod's
  profile entry behind (#663).** Cancelling an apply (Ctrl-C, or `lmm serve`
  shutting down during its web UI job) just after a mod was installed could leave the profile
  still naming the old version and files of that mod, so the next apply
  reinstalled it. The entry is now written whatever the cancellation says,
  as `lmm profile switch` already did.

- **`lmm service` says which lmm binary the service runs (#649).**
  `lmm service install` writes the path of the lmm that ran it into
  `lmm-serve.service`, and that path can be one a later build no longer
  goes to (a mise Go upgrade moves `make install` from `.../go/1.27.3/bin`
  to `.../go/1.27.4/bin`). The service then kept running the old build
  while `restart` and `status` said nothing. Now `lmm service status`
  names the binary each unit runs and its version, and `status` and
  `restart` warn when that is a different file from the lmm you are
  running: "lmm-serve.service runs /…/1.27.3/bin/lmm (2.3.0-39); you are
  running /…/1.27.4/bin/lmm (2.3.0-484)", with the fix. `restart` still
  restarts the unit as it is; the new **`lmm service restart --switch`**
  first points lmm's own units at the running binary, keeping their
  address, `--config`, `--data`, environment, line endings and systemd's
  `-`/`@`/`+`/`!` prefixes, then restarts, and fails rather than report
  success when a drop-in still overrides `ExecStart`. A unit a
  package installed is never rewritten: there is no warning when you run
  the packaged binary, and for another lmm the warning says how to run
  it instead. `lmm service install` over an existing unit says what it
  changed ("Updated lmm-serve.service to run … (was …); restarted.") and
  keeps "Already installed" for when nothing did. `--json` is additive:
  units gain `binary` (`path`, `version`, "unknown" when it could not be
  read), `binary_mismatch`, `change` and `previous_binary`, and status and
  restart gain `running`; an unchanged install's document is as it was.
  The web UI's **Setup** > **Updates** shows the service's binary and the
  same warning, read from the new `GET /api/v1/service`.

- **A running lmm stops when a newer lmm upgrades the database under it
  (#648).** The database's version was checked only when lmm started, so a
  `lmm serve` left running across an upgrade (or a command waiting for
  another to finish) kept writing to a database a newer lmm had changed,
  and failed part-way with an SQL error. Every change now checks first and
  refuses with "another, newer lmm upgraded the database; restart this lmm
  (for the web UI: `lmm service install` or restart lmm serve on the newer
  binary)". The web UI refuses every request that reads or writes the
  database the same way (HTTP 503) and shows a banner saying so, which
  stays until it is restarted onto the newer binary; the activity stream,
  job status and lmm's own release status keep answering. Under `--json`
  and in the web UI's error envelope the refusal's details are
  `{"code": "schema_too_new", "version", "supported"}` - and so are the
  details of the refusal at start-up of a database that was already newer,
  whose message is unchanged.

- **A collection import in the web UI shows its progress and its failure
  (#655).** A job whose own control is not on screen (a collection import
  confirmed in a window that then closes, or an install you navigated
  away from) now shows its progress in a card at the bottom right, for
  example **Importing collection…** with "12 of 600" and the item it is
  on, until it ends; a page reloaded mid-job shows it again, and more than
  three running jobs share one "N jobs running…" card. Before, only the
  bell's count said anything was happening. Toasts name the job in words
  ("Collection import failed", "Deploy finished") instead of its internal
  name (`profile_import`), and so does the activity tray. A failure that
  names several mods says how many, then lists one line per mod, its name
  and then why (the first five in a toast, ten in the import window, all
  in the activity tray), instead of the engine's joined text, which stays
  under **Details**; a refused import leads with the mod that refused and
  counts the ones only held back behind it ("1 mod refused · 299 held
  back"), in the terminal too. The tray keeps a refusal's next step
  (**Answer installer…**, a loader's setup steps) beside the list. A
  toast's two actions are two separate, spaced buttons. **Show in
  activity** opens the tray on that job from any page but Setup (where it
  would drop an unsaved draft), and a failed import offers **Back to
  import**, which opens the import window with the failure shown and the
  failed collection filled back in, in that import's game, instead of
  **Open profiles** (which showed an empty form, as nothing was imported).
  The web UI's job error and the CLI's `--json` error envelope gain an
  `items` list (each mod's `source_id`, `mod_id`, `name`, `reason` and
  `refusal`) when a refusal names mods; an incomplete profile import keeps
  its list in `details.failures` only, and `error` and `details` are
  unchanged. A job's status and the jobs index gain `game`, `profile` and
  `collection` (the collection a profile import imports).
- **A `.zip` compressed with BZIP2, LZMA, Deflate64, Zstandard or PPMd
  installs (#656).** lmm reads `.zip` archives itself, but only those
  compressed the usual way (Deflate, or stored); some mod authors use
  another method, and such a mod failed with "zip: unsupported compression
  algorithm". lmm now unpacks such a zip with the `7z` command, as it does
  `.7z` and `.rar` archives, with the same checks its own reader makes: a
  member that would land outside the mod, uses lmm's reserved `.lmm-`
  names, or is a link is refused and nothing is written. Planning an import
  of such a zip (`lmm import <archive>`, and the web UI's import) lists it
  through `7z` too. Without `7z` installed, the error names the member,
  its compression method, and that installing 7-Zip fixes it.

- **Verify reports a link left in a mod's cache, and Repair removes it
  (#659).** An archive unpacked by an lmm before #658 could leave a
  symbolic link in a mod's cache. Until another file was added to that
  mod, nothing said so. `lmm verify` now reports each symbolic link or
  special file (a named pipe, socket or device) in an installed mod's cache
  as **LINK IN CACHE**, naming the mod and the path, without ever following
  it. `lmm verify --fix` deletes the link itself, never what it points to.
  If the link stood in place of one of the mod's own files, the same run
  reports that file as missing from the cache (`cache_incomplete`) and
  downloads it again. A mod imported from an archive has to be imported
  again. Deploy no longer places a named pipe, socket or device from a
  mod's cache in the game folder: a copy deploy used to hang opening a
  named pipe, and a symlink or hard-link deploy put it in the game folder.
  Symbolic links were already skipped. Re-installing a mod and copying a
  mod to another profile skip them too. A link standing in place of a mod's file
  is no longer reported as a stale deployment, so `verify --fix` keeps the
  file in the game folder. `--json` is additive: findings gain the statuses
  `cache_link` (a warning; `file_id` is the path inside the mod's cache) and
  `fixed_cache_link`. The web UI's **Health** card shows the row with
  **Repair**, and the finished job lists the removal under what it
  repaired.

- **`.7z` and `.rar` archives are checked like `.zip` ones (#658).** lmm
  now unpacks a `.7z` or `.rar` the way it unpacks a zip through `7z`: it
  reads the archive's contents first and refuses, with nothing written, a
  member that is a symbolic or hard link, lands outside the mod, or uses
  lmm's reserved `.lmm-` names. Before, a link inside a `.7z` or `.rar`
  could land in lmm's cache. Planning an import of one (`lmm import
<archive>`, and the web UI's import) refuses a link member too. A mod
  whose cache still holds a link from an earlier unpacking loses it the
  next time a file is added to that cache entry, with a warning naming the
  mod; before, a link pointing outside the mod made every later install of
  that version fail. Every archive (`.zip`, `.7z`, `.rar`) is also checked
  against the free disk space first: one that unpacks to more than the
  disk has free is refused with both sizes named, instead of failing part
  way through. There is no fixed size limit.

- **A large `.7z` or `.rar` no longer fails after five minutes (#658).**
  Every `7z` run (listing or unpacking a `.7z`, a `.rar`, a zip `7z`
  unpacks for lmm, or a collection's recipe) used to be stopped after five
  minutes, which a multi-gigabyte texture pack on a slow disk can need.
  There is no time limit now: a run is stopped only when it is cancelled,
  or when it has written nothing and printed nothing for two minutes, and
  that error names the archive.

- **The web UI's collection import is drawn one way (#652).** In the
  **Import collection…** window and the Profiles window's import section,
  every source (a file, a URL, a Steam Workshop collection, a NexusMods
  collection) is laid out alike: its heading, its own full-width fields,
  its button, then a one-line hint. The URL field is no longer a small
  browser-default box: every text-entry field type the web UI uses is
  drawn by the same field style, and a test fails on an `<input>` of a type
  that style does not cover. **Choose file…** is a real button like the
  others, the file and the URL each have their own **Profile name** field
  (the file's name no longer silently applied to the URL import too), and
  the Steam Workshop and NexusMods sections appear only for a game that
  uses that site; a game that uses neither shows one line linking to
  **Setup → Games**, where its sources are mapped.

- **`lmm verify --fix` no longer removes the last copy of a mod lmm cannot
  download again (#645).** A mod imported from an archive (with no source,
  or from an archive its source does not list, #644), or one that records
  no source file, has nothing to download it from. When a file was
  deleted from such a mod's cache entry and the game deploys by copy or
  hard link, `--fix` still removed the file in the game folder as no
  longer provided - and that file was the only copy left. It is now kept,
  and verify reports it as `cache_incomplete` (`CACHE INCOMPLETE` in the
  terminal, naming the file in the game folder, a Health page row with no
  **Repair**), not fixable, because "the deployed copy is the only one
  left"; importing the mod's archive again rebuilds the entry. A file
  that really is stale (an entry shrunk on purpose) looks the same to
  verify: import the archive again, or delete the file from the game
  folder by hand, after which its leftover record is an ordinary stale
  deployment that `--fix` (or **Repair**) drops. A symlink
  deploy is unchanged: a link to a deleted cache file is removed, which
  loses nothing. Also fixed: after verify `--fix` moved an older
  BepInEx mod's files under `BepInEx/` (#424), a cache entry with a single
  completion marker from before lmm recorded each file's members now
  records them, so another profile still listing the old paths no longer
  reports the mod as `cache_incomplete` for good.

- **`lmm verify --fix` no longer removes a deployed file whose cache copy
  was deleted (#642).** When a file inside a mod's cache entry was deleted
  outside lmm together with the completion marker that vouched for it,
  `lmm verify` reported the mod OK and `--fix` then removed the deployed
  copy as no longer provided, so the game lost the file and nothing put
  it back. verify now checks each cache entry against the files the
  installed mod records: a file whose cached content is gone is a new
  `cache_incomplete` finding (an issue: `CACHE INCOMPLETE` in the
  terminal, a row with **Repair** on the web Health page, its note naming
  what is gone), and `--fix` re-downloads it into the mod's own entry - a
  FOMOD mod's tree and a same-version file set's entry (#639) included.
  Until the entry is whole again no deployed file of that mod is removed
  as stale: a mod whose source cannot be reached, or one imported from
  disk, keeps its deployed copy and stays reported.

- **An update no longer swaps a mod's unchanged optional file for the
  file it superseded (#643).** When an update replaced a mod's main file
  with a new one at the same version and the source still listed the old
  main as MAIN, `lmm update` (one mod or several) and the web UI's updates
  could pick that old main as the "new" copy of an unchanged optional
  file. The mod then recorded the new main and the old one, and since
  #639 the record is what deploys: the optional disappeared from the game
  directory and the superseded main came back. A file the update has
  already replaced is now never chosen again, so each file is replaced at
  most once and an unchanged optional keeps itself.

- **A profile that swaps a mod's file at the same version now reinstalls
  it (#639).** When a profile entry's `file_ids` changed but its `version`
  did not (a collection update that swaps a file, a profile edited by
  hand, an import of an edited profile), `lmm profile apply`,
  `lmm profile switch`, `lmm profile import` and a collection update all
  reported nothing to do, and the old file stayed installed. A different
  set of files is now drift, as a different version is: each of them
  reinstalls the mod with the new files, and its plan says so
  (`reinstall: files changed` in the terminal and the web UI;
  `"reason": "files_changed"` on an apply plan's entry and a
  `reinstall_reasons` map on a switch or import plan in `--json`, both
  new and omitted otherwise). File sets compare as sets, so the same files
  in another order are no change. Each set of files at a version now has
  a cache entry of its own (`<version>@<variant>` beside the version's
  own), so one set's tree is never reused for, or layered onto by,
  another: before, `lmm install --file` of another file at the same
  version, a multi-select or dependency install, a same-version
  `lmm update`, `lmm update --from-file` or `lmm import <archive>` with
  `--source`/`--id` wrote into the entry another profile (or the update's
  own previous files) was deploying from, so a later `lmm deploy` could
  bring a superseded file back. A rollback whose previous version's entry
  was cleared and refilled by another set of files now refuses, as a
  rollback with no cached previous version does, rather than deploy that
  other tree. A same-version update now retires the old
  files whole, as a version change does, even from an entry made before
  lmm recorded which file put which member there. An
  entry keeps its key for
  exactly the files it was built from, so installed mods keep theirs and
  nothing is re-downloaded after the upgrade; an entry from before lmm
  recorded its files is reused for the files an installed mod there
  records. A deploy that heals a mod to another file (#139) now moves the
  profile's entry to that file too, so the next apply does not reinstall
  it. A collection update's plan note for a same-version file change now
  says it reinstalls the mod.

- **An archive import or update from a file no longer changes another
  profile's cache entry (#644).** `lmm import <archive>` with
  `--source`/`--id`, `lmm install --from-file` and `lmm update --from-file`
  (and the web UI's archive import, **Install from file…** and **Update
  from file…**) of an archive that is none of the files the source lists
  recorded no file set, so the archive was cached as the plain version
  entry - the one a download of the source's own file builds, which
  another profile could be deploying from. That profile then deployed the
  archive's files while its plan reported nothing to do. Such an archive
  is now cached as an entry of its own, `<version>@archive-...`, named by
  its sha256: importing the same archive again finds it, and no other
  archive or download shares it. That includes an import whose source
  could not be reached (offline, or the mod lookup failed): lmm cannot
  tell which of the source's files the archive is, so it is kept as its
  own build, and nothing re-links it to the source's file later on its
  own; importing the archive again while the source answers does. The
  build is that profile's own: another
  profile that lists the same mod at that version installs the source's
  file (`lmm profile apply`, `lmm profile switch`, `lmm profile import`
  and the web UI alike) rather than borrowing it, and a profile entry that
  names one of the source's files is a change from it, which
  `lmm profile apply` installs. When the entry is gone, nothing downloads
  a different file into its place: `lmm deploy` skips the mod (the deploy
  plan's `skipped` reason), `lmm profile switch`, `lmm profile apply` and
  `lmm profile import` report it as failed, all saying to import the
  archive again, and `lmm verify` reports it as missing (not something
  `--fix` can repair).
  And an import or update from a file now holds the archive's files aside
  until nothing refuses it: before, they were written into the cache
  first, so a refusal - a file conflict you did not accept, a failing
  `install.before_all`/`before_each` hook, a stale plan - left a new entry
  behind, or had already rewritten an entry another profile used. A
  refused import or update now leaves the cache as it was, and an import
  whose deploy fails removes the entry it had just created. The held-aside
  files live in `lmm-import-entry-*` folders under lmm's `downloads`
  folder; one a killed lmm left behind is removed the next time lmm starts,
  once it is a day old. One error
  changes with it: an import whose entry's place is taken by something
  that is not a cache entry now fails before deploying, with an
  `import failed:` error naming that path, where it used to fail at the
  deploy with `mod not in cache` after a `could not rename cache entry`
  note.
  `lmm mod show`, `lmm mod fomod` (**Reconfigure installer…**) and a
  deploy's or `lmm verify --fix`'s rebuild also no longer mistake a plain
  mod with a collection's file list or patches (#610) for a FOMOD install.

- **A config override whose content starts with a tab now round-trips
  (#640).** Such content was written as a YAML block the reader then
  rejected ("found a tab character where an indentation space is
  expected"): a `.lmmc` or YAML collection export carrying it could not be
  imported again, and saving a profile holding it failed. Every writer of
  override content (the profile file, the collection export and the
  version-0 profile export) now writes content its usual form would not
  read back unchanged as a double-quoted string instead; everything else is
  written exactly as before, and files already on disk read unchanged.
- **An override no longer overwrites your edit of a game file for good
  (#631).** When you changed a file after lmm wrote a profile override
  there (or the game rewrote its INI), `lmm deploy` wrote the profile's
  override over it, and with the game's original already kept, your
  content was lost. lmm now keeps your file first, under
  `snapshots/<game>/_originals/set-aside/` in its data folder, and the
  warning names the copy; the override is still written. Profile switch
  and apply, which now write overrides too, follow the same rule.
- The web UI's mod page no longer offers **Re-link…** for a moment on a locked mod opened directly, before its library listing has loaded: a lock-gated action now waits until the lock is known. Found by a timing-dependent E2E failure (CI on e1e3bbba).
- **Two mods that ship the same file over one of the game's own no longer
  leave the game's file in place (#632).** When a file was already there
  (a stock `d3d11.dll`, say, or one you put there yourself) and two mods
  in the profile both ship it, as an ENB and ReShade both ship
  `d3d11.dll` and `dxgi.dll`, a deploy put the game's file back while
  deploying the second mod, left it there, and warned that you had
  replaced lmm's link with your own file, which you had not. The first mod
  to deploy the path now sets the game's file aside, as a single mod
  does, and the later mod in load order wins the path as an ordinary file
  conflict (`lmm conflicts` and the web UI's conflicts view list it);
  `lmm purge` puts the game's file back. Removing or updating the mod
  that lost such a path no longer takes the winning mod's file with it:
  `lmm uninstall`, `lmm mod disable` and `lmm update` leave the other
  mod's file where it is, and an uninstall's preview no longer lists that
  path. A file you really did put over one lmm deployed is still kept and
  reported as yours.
- **A crash while unpacking a download no longer leaves temporary folders
  behind (#628).** If an install, import or repair crashed while it was
  unpacking or laying out a mod (the web UI survives such a crash and
  keeps running), the unpacking folders beside the mod cache, the download
  folder and the same mod's earlier files were left on disk. They are now
  removed on the way out. A download whose mod has no version, and whose
  source gives neither the file's size nor its checksum, is no longer kept
  for a retry after a refusal: nothing could tell it apart from an older
  release under the same file id, so the retry downloads it again.

- **The web UI's mod page no longer blanks its live details when a job
  ends (#615).** After a job, the mod page reloads its documents. It used
  to clear the live description, changelog, versions table and
  **Reconfigure installer…** while it waited for the new answers. That
  swapped the buttons for new ones, so focus fell to the page for a moment
  after the FOMOD wizard closed. The mod page now keeps what it is showing
  until the new answers arrive. The same mod opened in another profile
  without reloading the page (Back, or a link) no longer shows the previous
  profile's lock, versions and update check while it loads: it is a
  different page, and shows its loading state instead.

- **A free NexusMods account's download refusal now says so, and offers the
  manual download (#601).** NexusMods serves downloads through its API to
  Premium accounts only. A free account's install or update used to fail
  with a raw `API error (status 403)`; it now says the account isn't
  Premium, links the mod's page, and offers **Install from file…** /
  **Update from file…** in the web UI (`--from-file` in the terminal), as
  for a mod whose author turned API downloads off. `verify --fix` fills a
  missing checksum from the cached files for such a mod too. Unlike an
  author's opt-out, the refusal is not recorded against the mod: it is the
  account's, so another account's updates still download it. In the
  `--json` error details and the update batch's failures, this refusal now
  sets `manual_download: true` (it was `false`), and a new
  `account_restricted: true` says the account is why.
  Internally, sources can now report the account's tier (`free`/`premium`)
  for later plans to use.

- **Saving a source's key while the web UI is busy can no longer race or
  leak the old key (#626).** `lmm serve` re-keys a source live when a key is
  saved in Setup. That re-key was a data race with any NexusMods,
  CurseForge, Steam Workshop or custom-source request already in flight,
  and a request could send one key and mask another in its own error, so
  the key it actually sent could reach an error message unmasked. Each
  request now reads the key once, and sends and masks that same key. No
  visible change in the terminal or the web UI.

- **Setup no longer says `make install` gives a self-updating lmm (#599).**
  The Updates tab, `lmm self-update --help`, the README and the
  configuration guide listed `make install` as self-managed. Only a
  `make install` of a release tag is; any other is a development build,
  which never updates itself.

### Documentation

- **Collections are no longer a non-goal (#612).** The README drops
  NexusMods collections from "What lmm does not have" and "Non-goals for
  2.0", and gains a Collections section (lmm's `.lmmc`, import from a file,
  a link or NexusMods, `lmm profile fill`, `lmm profile sync --collection`,
  and what a collection import still refuses) and an Archive load order
  section, with their commands in the command and `--json` tables and the
  shipped items on the roadmap. LOOT masterlist suggestions (#619) and
  signed collections (#624) are the non-goals that remain. The guide's home
  page links collection import and the free-account path, and the glossary
  gains Collection, FOMOD and Plugin.

## [2.3.0] - 2026-11-10

### Added

- **An "Updated" date in the web library (#596).** The library now shows
  when lmm last changed each mod's installed version: an update, a
  rollback, an update from a file, or Steam updating a Workshop item it
  manages. It shows at every window width, ahead of **Installed** (which
  still appears from 1440px), and **Sort → Recently updated** orders the
  library by it. The date is stored in a new `installed_mods.last_updated_at`
  column, and the mod list documents carry it as `last_updated_at`. Mods
  installed before this show their install date until their next version
  change.

- **Mod categories, below the frontends (#592).** Installed mods now keep
  their source's category name: CurseForge's primary category, and the
  NexusMods category resolved through the game's category list (one lookup
  per game). The name is recorded on install and update, and the update
  check fills it in for mods installed before this. You can also give a
  mod your own category, which is stored in the profile (it travels with
  export, import, duplicate and copy) and overrides the source's. Each
  entry in the mod list now carries its effective category, and core has
  one grouping rule for the frontends to share. The web UI controls come
  in a later change.

- **Mod categories in the terminal (#592).** `lmm list --group-by category`
  lists the mods under one heading per category, sorted by name, with the
  mods that have none last under "Uncategorized"; each group keeps the
  load order, and `--json` still prints the flat list (each mod carries
  `effective_category` and `category_source`).
  `lmm mod set-category <mod-id> <name>` gives a mod your own category,
  and `--clear` removes it; `--json` prints the mod-setting result. `lmm mod show` names the mod's
  category and whether it is yours or the source's.

- **Group the web UI's library by category (#592).** A **Group by
  category** switch above the library shows one group per category, sorted
  by name with **Uncategorized** last. The search, Filter and Sort apply
  first, and each group's heading folds it away. The browser remembers the
  switch and the folded groups. A mod's panel has a category field, which
  suggests the categories already in use and says whether the category
  came from the mod's site or from you. **Clear** goes back to the site's
  category. **Set category…** in a library row's menu opens the panel at
  that field. Grouping never changes the load order, and **Reorder…** stays
  a flat list. Behind it, `POST /api/v1/mods/{source}/{id}/category` sets
  or clears a mod's category, and `GET /api/v1/categories` lists the ones
  in use.

- **`lmm service restart` (#591).** Restarts the background web UI's
  `lmm-serve.service`, or starts it if it was stopped, without reinstalling
  it, and says a moment later whether it is running. It works for a unit
  `lmm service install` wrote and for one a package installed, and `--json`
  prints the same report as `lmm service status`. The hints that said
  `systemctl --user restart lmm-serve` (after storing an API key the
  service could not see, and after `lmm self-update`) now name it.

- **A mod that left its source's catalog gets its likely new ID suggested
  (#590).** When a mod was republished under a new ID, the update check
  and Health now look in the same source for a mod with the same name and
  the same author, compared ignoring case, spacing and punctuation. They
  search once for each missing mod, and a source with a local index
  answers from it. Every candidate is listed, the ones at the installed
  version or newer first. One match is offered as a suggestion: `lmm update` and
  `lmm verify` print the ready-to-run
  `lmm mod edit … --to-source-id <new-id>`, and the web UI's Updates card
  and Health row offer **Re-link to &lt;new-id&gt;**. The button opens
  the existing re-link preview (#326) with the new ID filled in. Several
  matches are all listed, and none is picked. Only a source whose IDs can
  change re-links by itself (next entry). The update check's
  `catalog_missing` entries and the new Health finding carry the
  candidates as `successors` (`mod_id`, `name`, `author`, `version`).

- **A moved Icarus mod is re-linked to its new ID automatically (#590).**
  Icarus's catalog sync deletes a mod and adds it again under a new ID, so
  an installed mod can drop out of the catalog while it is still there. A
  source can now declare that its IDs can change, and Icarus does. For
  such a source, when exactly one mod in it has the missing mod's name and
  author, lmm re-links the mod itself - but only when that one match has
  exactly the same name and author (case and spacing aside: "Mod+" is not
  "Mod", nor "Mod 2" "Mod2") and a version that is known and not older
  than the installed one. A current copy beside an older one is two
  matches, so neither is picked. The
  files lmm already has move with it, so nothing reads as missing
  afterwards, and a newer version is then offered as an ordinary update.
  It happens only where the automatic updates (#587) happen: `lmm update`
  (not `--dry-run`, and not a `--json` check without `--all`), and the web
  UI's own update check. It never waits behind a running job, never runs
  while the game is running, touches only the active profile, and leaves a
  locked mod alone. Each re-link reads "Bear Mount moved to a new ID in
  Icarus (Project Daedalus); re-linked (<old> -> <new>)" in `lmm update`,
  on the Updates card and Health card, and in the activity tray, where the
  re-link is an automatic `catalog_relink` job named "Re-linking
  automatically". The update report carries
  it as `auto_relink`. Several matches, a looser match, a missing or
  unreadable version, no match, or a source whose IDs
  are stable (NexusMods, CurseForge, Steam Workshop, custom sources) still
  only get the suggestion and the **Re-link to** button.

- **Battle.net detection finds Diablo II: Resurrected, Warcraft III:
  Reforged and StarCraft II (#546).** Warcraft III (`w3`, game id
  `warcraft3`) and StarCraft II (`s2`, `starcraft2`) keep custom maps in
  the prefix user's Documents, so the Battle.net catalog gains
  `mod_path_base: documents`: the mod path is `Documents/Warcraft III/Maps`
  or `Documents/StarCraft II/Maps` of the user whose Documents already
  holds the game's folder, else the prefix's own user (its `user.reg`, or
  `steamuser` in a Proton prefix), else the only one - never `Public`, and
  never a guess: a prefix that leaves it ambiguous is a detection warning.
  A Documents folder linked to `~/Documents` is stored by its real path.
  Both map NexusMods; most maps come from Hive Workshop or SC2Mapster and
  are added with `lmm import`. Diablo II: Resurrected (`osi`,
  `diablo2resurrected`) takes NexusMods mods into its `mods` folder
  through a new `d2r` game adapter, which lays every archive out as
  `<name>/<name>.mpq/`. The game loads a mod only when started with
  `-mod <name> -txt`, which Battle.net's `--exec` cannot pass, so every
  deploy and every `lmm launch` of it ends with the exact line to enter in
  Battle.net's "Additional command line arguments" - for the mod last in
  load order, with a warning when mods in other folders are enabled,
  since the game loads one, and a note when several mods share that
  folder: they are merged into it and load together, the later in load
  order winning a conflict. A profile switch and a profile apply say it
  too, and the deploy that drops the last mod says to remove the `-mod`
  line. An archive whose `<name>` has a space is refused at import, since
  Battle.net splits its arguments on spaces, with the rename that fixes
  it. An older prefix's `My Documents` is found (from `user.reg`, or by
  looking in both), and a Documents folder linked outside the prefix and
  the home directory is refused with a detection warning. The product codes, the launch codes (`OSI`, `W3`, `S2`) and
  the Warcraft III and StarCraft II NexusMods ids are unverified until
  someone with a real install confirms them. Diablo III, Diablo IV and
  StarCraft: Remastered stay out. World of Warcraft's Forever flavor
  (`wowf`, `wow-forever`) is now named "World of Warcraft: Forever", as
  Blizzard names it, and carries its CurseForge flavor, `88568`, verified
  from a real install, so it is offered only Forever addons.
- **Battle.net games are detected, World of Warcraft first (#545).**
  `lmm game detect`, `lmm game add --from-detected`, `lmm init` and the web
  UI's Setup → Games find Battle.net games installed under Wine or Proton:
  in `$WINEPREFIX`, `~/.wine`, Lutris' `~/Games/*`, Bottles (native and
  Flatpak) and Steam's `compatdata/*/pfx`. A game is confirmed by the
  product code in its `.build.info`, found through the prefix's Uninstall
  keys or directly under its Program Files. Each World of Warcraft flavor
  (Retail `wow`, Classic `wow_classic`, Classic Era `wow_classic_era`,
  Forever `wowf`; game ids `wow-retail`, `wow-classic`, `wow-classic-era`,
  `wow-forever`) is its own game at its own flavor folder, with mods in
  `Interface/AddOns` from CurseForge and its CurseForge flavor (#544)
  already set. A flavor you already added by hand is recognised by its
  install or mod folder, never by its id, and marked configured, not
  offered twice; adding it again fills in a flavor and launch the game
  doesn't already set. The catalog is extensible in
  `~/.config/lmm/battlenet-games.yaml`, and a broken one is a warning that
  leaves the built-in catalog (and Steam detection) working. Overwatch,
  Hearthstone, Heroes of the Storm and Call of Duty are never listed, not
  even with `--include-unknown`. A detected game launches through the
  Battle.net client in its prefix: a new `battlenet` launch method
  (`launch.battlenet` in `games.yaml`, prefilled when the game is added,
  with the exact GE-Proton build that made the prefix when it is installed)
  runs a Proton prefix with `umu-run` and any other with `wine`, and asks
  Battle.net to launch World of Warcraft Retail directly or opens the
  client for the rest. A detected game is now named by its detector and
  id: detect documents gain `detector` and `detector_id`, a Battle.net row
  is `battlenet:<product>` on the CLI, and `POST /api/v1/games` takes
  `from_detected`. `steam_app_id` and `from_steam_app_id` work as before.
- **`lmm launch` starts the game (#501).** It launches the active profile's
  game through `launch.command` in `games.yaml` when one is set, else
  through Steam by the game's app id, which lmm finds in the Steam library
  the game is installed in (the Flatpak Steam's included), so a game added
  from Steam needs nothing configured. The game starts as a transient
  systemd user service, so restarting `lmm serve` or closing the terminal
  leaves it running. Undeployed changes print a warning and the game
  launches anyway; `--deploy` deploys the profile first and `--strict`
  refuses instead. The refusal names the fix for each kind of drift, and
  `--deploy --strict` refuses before deploying when a deploy can't clear
  it (a disabled mod still deployed needs `lmm profile apply`). A program
  that cannot start fails the launch rather than printing "Started"
  (systemd-run `--service-type=exec`, so systemd 240 or later). No source's
  API key variable reaches the game or its mods. `--dry-run` prints the full command line, and `--json`
  emits it as a document. `lmm status --game <id> --json` gains a `launch`
  member saying how the game would launch, or why it cannot. The Steam
  library lookup behind it is cached until a library changes. In the web UI,
  a **Play** button next to Deploy does the same
  (`POST /api/v1/games/{id}/launch`, whose body is only a profile and
  `force`); it is disabled, with the reason as its tooltip, for a game lmm
  can't launch, or while you are viewing a profile that isn't the active
  one (its reason points at **Switch and deploy…**). Undeployed changes open
  a choice between **Deploy & launch** and **Launch anyway** (Play stays
  disabled until the deploy and the launch are done); a launch already
  under way finishes even if its tab is closed. The Health card's BepInEx
  "launch the game once to confirm" finding gets a Play button of its own. The web UI
  never starts a game without systemd, and `lmm serve` on a non-loopback
  address now warns that it can launch programs.

### Changed

- **lmm now updates itself by default (#586).** Automatic updates are ON for
  a self-managed install (the release tarball, `go install`, `make
install`): when the once-a-day release check finds a newer signed release,
  lmm installs it by itself through the same verified path as `lmm
self-update` (the release signature, then the checksum, then an atomic
  replace). After an interactive command, the CLI starts a detached `lmm
self-update --auto` and exits as it would have; a script or a pipe never
  triggers one. `lmm serve` installs it from its background refresh. No
  updater restarts `lmm-serve.service`, and neither does `lmm self-update`
  any more: they replace the binary and stop, because only `lmm serve` can
  see its own jobs. `lmm serve` running as `lmm-serve.service` looks at its
  binary every minute and restarts itself onto a newer one once no job is
  running; a `lmm serve` you started yourself, or any with
  `auto_update: false`, asks you to restart it. Only one update runs
  at a time, and a release whose update failed is not tried again for a
  day; the CLI-started run logs to `<data dir>/auto-update.log`. The first
  automatic update says so once, with how to turn them off ("lmm updated
  itself to vX. To turn this off: `auto_update: false` in config.yaml, or
  Setup > Updates."); later ones get a one-line notice. **To opt out**, set
  `auto_update: false` in `config.yaml` (an explicit `false` survives every
  save), or turn off **Update automatically** under the web UI's new
  **Setup > Updates**, which also shows the installed version, the latest
  release, the install method and the last automatic update
  (`GET /api/v1/updates/lmm` gains `auto_update`; the switch is
  `PUT /api/v1/settings/auto-update`). A package's lmm (deb, rpm, apk, AUR)
  and a development build are never updated by lmm, and Setup > Updates says
  why. `lmm-update.timer` (`lmm service install --auto-update`) is now
  optional, for a machine where lmm rarely runs. **An install of v2.2.0
  keeps v2.2.0's behaviour (automatic updates off) until it is updated once
  by hand** (`lmm self-update`) to the release that carries this change.
  An automatic update never runs while an lmm operation is running in any
  lmm process (the cross-process operation lock, and `lmm serve`'s own
  jobs); it tries again later. `lmm serve`'s restart onto a new binary
  waits for its running jobs (up to ten minutes, holding new jobs off while
  it restarts) or is left to you. A release check that fails (offline,
  GitHub erroring or rate-limiting) backs off from an hour, doubling up to
  a day, and never clears or replaces a release's own failed install,
  which waits its day; an install lmm cannot settle or a release tag it
  refuses waits a day. `config.yaml` writes (the default game, the
  auto-update switch) now take a short lock of their own, so two lmm
  processes writing it at once never lose either setting. The "updated
  itself" notice is shown once overall, by the terminal or the web UI,
  whichever comes first (`POST /api/v1/updates/lmm/notice`), and Setup >
  Updates' switch no longer waits behind a running job.

- **The web UI draws its text in the same face on every machine (#523).**
  It used the host's own `system-ui` font, so the page looked different, and
  laid out differently, from one machine to the next. `lmm serve` now
  bundles [Inter](https://github.com/rsms/inter) 4.1 for text and
  [JetBrains Mono](https://github.com/JetBrains/JetBrainsMono) 2.304 for
  paths, ids and code, embedded in the binary and served from it like the
  rest of the UI: nothing is fetched from the network or installed into
  system font directories, and the system faces stay as fallbacks. Both are
  SIL Open Font License 1.1, shipped unmodified; their license texts are in
  `THIRD_PARTY_NOTICES`, and the AUR package's license list now names
  `OFL-1.1`. The binary is about 0.9 MB larger.

- **The installed-mod "adopted in place" flag is named for what it means
  (#516).** `InstalledMod.ManualDownload` is now `AdoptedInPlace`: it was
  only ever read as "adopted in place by `lmm import` scan mode, so it may
  have no cache entry", while its name said "the source won't serve this
  file", which is #543's separate manual-only record. The database column
  keeps its historical name, `manual_download`, so an older lmm can still
  read the database, and the `--json` and `/api/v1` field keeps that name
  and its meaning too; `manual_only` is still the "download it by hand"
  fact.

- **The web UI says what it is waiting for (#583).** Mission Control used
  to wait for its slowest read before anything changed on screen, and the
  update check and the Health card's verify ask every mod's source, which
  took up to twelve seconds on a real setup, so switching game or profile
  looked frozen, and for that whole time the page kept showing the
  previous profile's mods under the new profile's name. Now each part of
  the page appears as soon as its own read answers. The previous context's
  documents, and the lines naming its reads still out, are dropped the
  moment you switch. Each slow read still running
  names itself in place, with how far it has got once the server says:
  "Checking 42 mods for updates (17/42)…", "Verifying 14 mods (3/14)…". A
  read that answers within 180 ms shows nothing, and a loading line, once
  shown, stays at least 300 ms so it doesn't flicker. The region is marked
  `aria-busy`, a polite live region says when a slow read starts and
  finishes, and focus is never moved. A job's control says what is running
  from its first frame ("Starting…", then "Deploying…") instead of
  "Working…", and a finished job's toast no longer waits on a second read
  unless the job's result can hold a next step. On the wire,
  `GET /api/v1/updates` and `GET /api/v1/health` take an optional
  `?progress=<token>`, and a read that names one publishes `read_progress`
  frames carrying it on `GET /api/v1/events`. Without a token they behave
  as before, and the Health card's verify is still answered from the
  unchanged-installation memo (#336).

- **The web UI's Health card shows each finding in full, without the
  CLI's "Not fixable" sentence (#585).** A row read "Not fixable: …", which
  explained what `lmm verify --fix` would not do. Nobody can run that from a
  browser, and the sentence took most of the row. The subject and the finding
  were each cut to one line, so a loader-stale row read "loader stale l…"
  and lost its remedy ("launch the game once to confirm…"). A row now wraps
  so its whole text can be read, and it offers an action only where it has
  one (**Repair**, **Set mod path…**, **Add API key…**). The engine's
  reason stays on the wire as `fixable_reason`, stays in `lmm verify`'s
  output, and shows as the row's tooltip.

### Fixed

- **Text a mod source supplies can no longer drive the terminal (#594).**
  A mod's name, author, summary, version, category, file names, description
  or changelog came from its source verbatim, so an ESC sequence in a mod
  page's metadata (clearing the screen, moving the cursor, setting the
  window title, an OSC 8 link) or a bidi override reached `lmm list`,
  `lmm mod show`, `lmm search` and the plan output raw. Core now strips
  C0/C1 control characters and bidi override/isolate controls from every
  source result as it arrives (single-line fields also turn tabs and line
  breaks into a space), and the installed-mod reads clean rows stored before
  this fix, without rewriting the database. Other Unicode is untouched.

- **A re-link keeps the mod's place and settings in the profile (#593).**
  `lmm mod edit --to-source/--to-source-id` (and **Re-link…** in the web
  UI) moved the re-linked mod to the end of the load order, which changes
  which mod's files win, and dropped what the profile recorded about it:
  a disabled mod came back enabled, so the next `lmm profile apply`
  deployed it again, and its file IDs were lost. The profile entry is now
  renamed where it stands, keeping its position, its disabled state, its
  file IDs and your category, and the profile file keeps its comments and
  layout. A mod the profile did not list is added at the end, as before.

- **Health says a mod has left its source's catalog instead of "could not
  check version" (#590).** A mod whose source answers "not found" was a
  Health row reading "could not check version: source "icarus": listing
  files for …: not in the catalog (HTTP 404): mod not found". It now
  reads "no longer in Icarus's catalog (removed, or republished under a new
  ID)", the update check's wording from #539, with the same suggested new
  ID. Health checks the same typed not-found condition as the update
  check, not the error text. The finding's status is the new
  `catalog_missing` (it was `skipped`); it still counts as a warning, and
  it carries `source_id`.
- **A re-link keeps the mod's cached files (#590).**
  `lmm mod edit --to-source-id` (and the web UI's Re-link) moved the mod to its new ID
  but left its cache entry under the old one. `lmm verify` then reported
  every file MISSING, and `verify --fix` downloaded them all again. The
  entry is now copied to the new ID before the mod moves. The old entry
  stays, since another profile may still use the old ID. A re-link that
  also changes the recorded version copies nothing, because the old files
  are not that version's; it says to run `lmm verify --fix` instead.
- **Updating the Icarus merged pak from the Updates card no longer fails
  with "mod not found" (#589).** The card's recompile row (`[recompile]`
  in `lmm update`) stands for the profile's merged pak, not an installed
  mod, but the update batch behind the card and `lmm update --all` looked
  it up as one and failed it. It now goes straight to the rebuild, which
  reads every member from the cache and asks no source, so it works with a
  member that has left its catalog, and is reported under the name the
  card offered. A member whose cached files are missing stops the rebuild,
  instead of being left out of the pak, with an error naming the mod and
  the fix (`lmm verify --fix`, or `lmm update <id> --from-file`). The
  Health card's **Repair** for a stale merged pak runs the same rebuild and
  stops the same way.

- **The Health card no longer reports lmm's own files as "not deployed"
  while a job is writing them (#588).** A health check that landed during
  a deploy, update or switch - routine since the automatic updates (#587)
  start from the same page load - walked the game folder halfway through
  it, found files placed but not yet recorded, and reported each as "not
  deployed - lmm did not put what is there"; the answer was then
  remembered, so the false finding outlived the job. A check now looks for
  a running mutation first - in this process, or another lmm holding the
  operation lock, probed without waiting - and does not walk: the web UI
  says **Checking after the current job finishes…**, or shows the last
  check with a note that a job is changing the game, and checks again when
  the job ends (or, for another process, a few seconds later - on the full
  mod page too). Those last-check findings are labelled **Last check** in
  the mod panel and on the full mod page, and offer no **Repair…** and match
  no **Unhealthy** filter in the library. A walk a mutation overlapped is
  discarded the same way and never remembered, and **Repair** waits for the
  job too; a background step that tried for the lock and was refused does
  not count as one. `/api/v1/health` carries it as
  `"deferred": "job_running"`. `lmm verify` (with or without `--json`)
  stops with the usual "another lmm operation is in progress" error, naming
  the process, while one is running; if one only overlapped the check and
  has finished, it says so and checks again.

- **Mods set to update automatically are updated when the web UI checks
  (#587).** Until now only `lmm update` in a terminal applied an Auto
  mod's update; `lmm serve` listed it on the Updates card for a hand
  install, which contradicted the guide. Every check the web UI makes (the
  main screen loading, **Check for updates**) now applies them through the
  same batch `lmm update` uses, as an ordinary job in the activity tray
  named "Updating automatically", with its result. The server decides, so two open tabs
  or overlapping checks apply an update once. It never queues behind a
  running job (the next check tries again), never retries a failed update
  until a newer version or an explicit check (the card says "Automatic
  update failed for <mod> - <reason>. Check for updates to retry." with a
  link to the job, and the activity bell counts it), leaves locked, manual-only
  and Steam Workshop mods alone, and never updates a profile other than
  the deployed one. While the game is running (a process from the game's
  folder is running, in its `lmm launch` unit or not, Wine and Proton
  games and a game folder reached through a symlink included; a launcher
  left open, such as Battle.net or Steam, does not count; a systemd user
  bus that does not answer within two seconds leaves the process check to
  decide) the update waits, and the Updates card says "waiting for
  <game> to close". Only the web UI's own requests start an automatic
  update: a check must carry the page's CSRF token, so another website
  making the browser fetch `/api/v1/updates` reads it and applies nothing.
  Nothing checks in the background, and `lmm update` is unchanged. The
  update check document gains `auto_update` (with `state` "applying",
  "waiting_for_game" or "failed", and `failed`: each held-back failure with
  its reason and `job_id`), and a job's summary gains `origin: "auto"`.

- **A detected game matches the game configured at its folder before the
  one sharing its id (#545).** A detect row whose slug is one game's id and
  whose install path is another's is now the second game, so selecting it
  can no longer repair the first game onto the second one's folder.

- **lmm refuses a database a newer lmm has migrated (#516).** This
  release and every later one guard against a downgrade; an lmm before it
  opened such a database anyway, skipping the migrations it didn't know, so a
  later schema change could break every command with an error like
  "no such column". Now every command, `lmm serve` included, stops at
  startup and says the database was written by a newer lmm and to upgrade
  lmm. A database at the current schema opens as before.
- **`lmm verify --fix` fills a manual-only mod's missing checksum from the
  cache without asking the source again (#516).** #514's cache-first fill
  keyed on the adopted-in-place flag. A mod the source has refused to serve
  (`manual_only`) now gets it too, instead of a download the source refuses
  every time.
- **A source that needs an API key says so, and links to where it goes
  (#582).** `lmm-serve.service` doesn't inherit a login shell's
  environment, so a key exported only there (`CURSEFORGE_API_KEY`,
  `NEXUSMODS_API_KEY`) never reached it, and the web UI's Health card
  reported each CurseForge mod as "could not check version: ... authentication
  required" and "Not fixable". `lmm service install` and `lmm service
status` now warn about each source whose key comes only from its
  environment variable (and that the user manager's own environment
  doesn't supply), naming `lmm auth login <source>` and the web UI's
  Setup > Authentication (their `--json` documents carry the list as
  `env_only_credentials`); lmm never writes a key into the unit file. In
  the web UI, the Health card's row reads "CurseForge needs an API key" with
  an **Add API key…** button, and the Updates card (which showed nothing
  for a refused check), search warnings and the search page's
  skipped-source notice offer the same button; it opens Setup >
  Authentication focused on that source's key field, or on its row when it
  already has a key (never on its **Log out** button). `lmm verify` prints `could not
check version: CurseForge needs an API key (run: lmm auth login
curseforge)` instead of "source unreachable"; a key the source refused
  reads "CurseForge rejected its API key", and when that key comes from
  `CURSEFORGE_API_KEY` the line says to check the variable, which outranks
  a stored key, instead of `lmm auth login`. On the wire,
  `VerifyFinding.auth_source`, `UpdateCheckReport.auth_required` and
  `SourceWarning.auth_required` carry the refusing source.
- **A finished update batch's control no longer flashes "Done" before its
  outcome (#364).** The web UI's job readout showed "Done" for a frame
  and then corrected itself to the batch's real outcome ("1 applied / 1
  skipped"), because that outcome came from a second request after the
  job had ended. The server now carries the outcome count on the job
  summary itself (`jobSummary.tally` on `GET /api/v1/jobs` and the
  `/api/v1/events` stream, and `tally` on `GET /api/v1/jobs/{id}`), so an
  update batch's or a profile import's control, its tray row and its toast
  read it the moment the job finishes.

- **`man lmm` lists `--version` (#581).** The root page's OPTIONS now
  include `--version`, which `lmm --version` has always accepted; the page
  generator only picked it up when something had already run `lmm` in the
  same process, which `make man` never had.

## [2.2.0] - 2026-10-29

The web UI can run in the background as a systemd user service, lmm says
when a new release of itself is out, and an lmm you installed yourself can
update itself with `lmm self-update`, which installs only a release signed
by the lmm release key. This is the first release published with a signed
`checksums.txt.sig`.

### Added

- **Run the web UI in the background (#567).** `lmm serve` can now run as
  the systemd user service `lmm-serve.service`, started at login (or at
  boot, with `loginctl enable-linger`, which lmm prints but never runs).
  The deb, rpm and apk packages and the AUR `PKGBUILD` install it to
  `/usr/lib/systemd/user`, turned off: `systemctl --user enable --now
lmm-serve` turns it on. For a tarball, `go install` or `make install`,
  `lmm service install [--addr host:port]` writes it to
  the directory the user manager loads units from, pointing at the
  running binary (the `lmm` on `PATH` when it is the same file) and
  carrying `--config`/`--data` and any differing `XDG_CONFIG_HOME`/
  `XDG_DATA_HOME`, and starts it, then checks a moment later that it is
  still running; `lmm service uninstall` removes it (only a unit file lmm
  wrote is ever overwritten or removed), and `lmm service status` reports
  whether it is installed, enabled and running and whether lingering is on
  (all three take `--json`). A missing `systemctl` or user manager is a
  clear error. The user guide has a new page, "Run the web UI in the
  background".

- **lmm says when a new release of itself is out (#568).** After an
  interactive command, a one-line notice on stderr names the newer version
  and how to get it: the package manager's upgrade command when one owns the
  binary (`dpkg`, `rpm`, `apk` or `pacman` is asked), the release page
  otherwise. `lmm serve` shows a dismissible banner linking the release
  notes, dismissed per version. The new `lmm version` reports the running
  version, the newest release and how lmm was installed (`--check` asks now,
  `--json` for scripts; `GET /api/v1/updates/lmm` serves the same document).
  lmm asks GitHub at most once a day, sending only an `lmm/<version>`
  User-Agent, caches the answer (and a failure) under the data dir, backs
  off to once a day on a network that never answers, ignores drafts and
  prereleases, and never reports one for a dev build; no notice
  is printed with `--json` or when stderr is not a terminal. It is on by
  default and says so the first time; `update_check: false` in
  `config.yaml` turns it off.

- **`lmm self-update` installs a new release of itself, verified (#569).**
  For an lmm you manage yourself (the release tarball, `go install`,
  `make install`), `lmm self-update` downloads the latest release into the
  staging directory, verifies `checksums.txt` against an ed25519 signature
  by the release key built into lmm (a missing or invalid signature is
  refused), then the tarball against its line there, extracts only the
  `lmm` binary and renames it over the running one, keeping its mode; if
  `lmm-serve.service` is running it is restarted onto the new version.
  `--check` only reports, `--yes` skips the question, and `--json` never
  asks: without `--yes` it prints the plan. A package-owned binary is
  refused with its package manager's upgrade command, a dev build is
  refused, and a directory you cannot write is a clear error that never
  suggests `sudo`. Already up to date does nothing. Unattended updates are
  opt-in: `lmm service install --auto-update` adds `lmm-update.timer`
  (daily, `Persistent=true`, up to an hour's random delay) running
  `lmm self-update --auto`, which installs nothing unless `config.yaml`
  says `auto_update: true`; `lmm service uninstall` removes it. A
  `lmm serve` started by hand, whose binary was replaced under it, shows
  "lmm vX is installed; restart `lmm serve` to use it" in its banner
  (`GET /api/v1/updates/lmm` gains `installed`). Releases now publish
  `checksums.txt.sig`, signed in the release workflow;
  `docs/release-signing.md` covers the key and its rotation.
  An install method lmm cannot settle
  (a package database that is locked or times out) is refused rather than
  read as self-managed, by `lmm self-update` and by
  `lmm service install --auto-update`; a release tag that is not exactly
  `vX.Y.Z` is refused before it is used; one self-update runs at a time
  (`<data dir>/self-update.lock`; a second is refused, and the timer's run
  steps aside with exit 0); downloads follow redirects only over https to
  GitHub's own hosts; `lmm-update.service` retries a failed run every five
  minutes, up to three times, and no longer names `network-online.target`;
  `lmm serve`'s replaced-binary check runs `<exe> --version` once for
  concurrent requests and backs off five minutes after a failure. Signing
  runs only in the `release` environment, for a tag whose commit is on
  `main`.

### Fixed

- **A tooltip raised by keyboard focus stays up when the page scrolls to
  the control (#572).** In a window narrow enough that a table runs past
  its edge, tabbing to a control off to the right (the Setup Games table's
  pencils at 700px) scrolls it into view, and the scroll took its tooltip
  straight back down a frame after showing it. A focus-raised tooltip now
  follows its control when the page scrolls, and hides only once the
  control has scrolled out of view, on blur, on Escape or on a click.
  A hovered tooltip still hides on scroll.

## [2.1.0] - 2026-10-29

Profiles can be duplicated and mods copied between them, a CurseForge game
can be limited to its own flavor (World of Warcraft Classic or Retail),
picked by name, and saving a game no longer rewrites the rest of
`games.yaml`.

### Added

- **Duplicate a profile (#438).** `lmm profile duplicate <source> <new>`,
  and **Duplicate** in the web UI's Profiles window, clone a profile without
  the export/import round trip: every mod in load order with its version,
  file ids, lock and disabled marker, the link method (an explicit one stays
  explicit), hooks and config overrides. The duplicate is never made the
  active profile; its mods are recorded as installed under it and deployed
  when you switch to it.
- **Copy a mod to another profile (#437).** `lmm mod copy <mod> --to
<profile>` (`--all` for every mod of the profile, `--replace` to
  overwrite one the destination already lists, `--dry-run` to preview), and
  **Copy to profile…** in the web UI's mod menu and mod panel, copy an
  installed mod into another profile of the same game without re-installing
  it: nothing is fetched, the copy keeps the source's version and lock, and
  an active destination gets the files deployed by its own link method.
  Steam Workshop items are refused: every profile already has them.
- **A CurseForge game can name the flavor it is (#544).** CurseForge serves
  every World of Warcraft flavor as one game, so a Classic install could be
  offered, installed or updated to an addon's Retail file. A game's
  `games.yaml` entry may now carry a `curseforge: game_version_types:` list
  of the CurseForge game version type ids it accepts (`67408` for Classic Era,
  `517` for Retail); set it with `lmm game edit <id>
--curseforge-version-type <type-id>` (repeatable, `""` clears it) or the
  web UI's game editor. With it, search hides addons with no file of those
  types, and version resolution, the file an install picks and the update
  check consider only files of those types; an addon with none is reported
  as having no installable file for this game. A game without the setting
  behaves exactly as before. The user guide's "Pick a CurseForge game
  flavor" says how to find the ids.
- **Pick a CurseForge game's version types by name (#563).** lmm now reads
  a game's version types (name, slug and id) from CurseForge itself, so
  nobody has to look up #544's ids. The web UI's game editor lists them as
  a checklist by name, the stored ones ticked; it falls back to the id
  field, with a link to the guide, when the list cannot load.
  `lmm game edit --curseforge-version-type` takes a slug (`wow-classic`) as
  well as an id, and a value that names no version type fails listing the
  game's valid ones. `lmm game version-types <game>` (and `--json`) lists
  them, and `GET /api/v1/sources/{id}/version-types?game=<game>` serves the
  list to the web UI. `games.yaml` still stores ids.

### Fixed

- **A game with no install path no longer writes profile overrides into the
  working directory.** A deploy resolved the empty path to wherever lmm was
  run from and wrote the profile's config overrides there; it now refuses
  with an error naming the game.
- **A web-UI plan refused for a Steam Workshop item answers 409, not 500
  (#437).** `lmm serve` classified the typed external-mod refusal as an
  unexpected server error; it is a conflict with the mod's state.
- **Saving one game no longer rewrites every other game in `games.yaml`
  (#362).** `lmm game add`, `game edit`, `game detect` and the web UI's game
  forms re-marshalled the whole file from its loaded, resolved form, so every
  other game's hand-written `~/` paths and relative `mod_path` came back
  expanded to absolute paths, and comments and indentation were lost. Only
  the saved game's entry is written now; every other game's lines stay
  byte-identical. A layout that cannot be edited line by line (a flow-style
  `games: {...}`) is edited as a YAML document instead, which keeps other
  games' values as written.
- **`games.yaml` and `config.yaml` are written atomically (#403).** Both were
  truncated and rewritten in place, so `lmm serve` (which re-reads
  `games.yaml` on every request) could read a partial file while the CLI was
  saving, and an interrupted save left a truncated file behind. They are now
  written to a temporary file in the same directory, synced, and renamed over
  the original, keeping its mode; a symlink's target is what changes, and a
  read-only file is still refused. Profiles were already written this way;
  their writes now also sync the directory after the rename.

## [2.0.1] - 2026-10-28

lmm now has a [user guide](https://donovanmods.github.io/linux-mod-manager/)
for new users, and release pages carry their notes again.

<!-- release-notes-end -->

### Added

- **A user guide for new users (#553).** A plain-language, task-by-task
  guide at <https://donovanmods.github.io/linux-mod-manager/>: installing,
  a first modded game, adding a game by hand, profiles, updates and locks,
  mods you downloaded yourself, BepInEx, troubleshooting, and a FAQ. Its
  source is `docs/guide/`, published to GitHub Pages from `main` by
  `.github/workflows/pages.yml`, so the site always describes the latest
  release. A test fails if the guide shows a command or flag the CLI does
  not have.

### Fixed

- **A release's GitHub body is no longer empty (#551).** `.goreleaser.yaml`
  set `changelog: disable: true`, which skips the GoReleaser pipe that
  applies `--release-notes`, so the notes the release workflow extracts from
  this file were dropped and v2.0.0's draft came out with an empty body.
  That draft was fixed by hand. The setting is gone, and a test fails if it
  comes back while the workflow relies on `--release-notes`.
- **The README's install-from-source notes describe 2.0 as released (#553).**
  They still said 2.0 lived on the `v2` branch and that `go install` needed
  `@v2` until the tag was published.

## [2.0.0] - 2026-10-28

lmm 2.0 adds a local web UI, `lmm serve`, alongside the CLI. Both run on
the same engine. A profile is now desired state: `lmm profile apply` brings
the game in line with it.

### Highlights

- **`lmm serve`**: everything the CLI does, in your browser (#326).
- **`lmm init`**: a guided first run (#351).
- **New sources**: Thunderstore and Steam Workshop (#360, #269).
- **Game adapters**, starting with Icarus and BepInEx (#353).
- **Snapshots**, **`--dry-run`** on every change, and **`--json`** on every
  command (#350, #293).
- **Packages**: `.deb`, `.rpm`, `.apk`, an Arch `PKGBUILD` and tarballs.

### Upgrading from 1.x

- The terminal UI (`lmm tui`) is removed.
- `--json` output has new document shapes; see the README.
- API keys are now encrypted at rest. Back up `$XDG_DATA_HOME/lmm/key`
  with `lmm.db` (#79).
- `lmm mod edit --source` is now `--to-source` (#396).
- Building from source needs Go 1.27 and the `/v2` module path.

<!-- release-notes-end -->

### v2 migration notes

This release removes the interactive TUI (#273); its frontends are the CLI
and the local web UI (`lmm serve`).

**`--json` output changes once, deliberately, in this release.** Every
document is now a type from `internal/core`, `internal/domain`, or
`internal/app` rather than a CLI-only view struct, and the error envelope is
`{"error": "...", "details": {...}}`; see the README's
[JSON output](README.md#json-output) section for the full command →
document table. **`--json` never prompts**: every confirmation now has a
deciding flag (`-y`/`--yes`, `--force`), and a run that would otherwise
prompt fails first with the error envelope instead of reading stdin. A mod
with no source-supplied timestamp now omits `updated_at` entirely instead of
carrying the zero-value `0001-01-01T00:00:00Z`, matching the
not-applicable-is-absent convention `convert_paks`/`auth`/`cache_path`
already use.

A handful of plain-text and event behaviours changed alongside the JSON
contract, each pinned by a re-recorded capture and detailed below: lock
refusals now read one canonical wording per refusal kind (#294); a
multi-source update check's `-v` progress counts globally instead of
restarting per source (#283); a profile export round-trips hook overrides
through import (#296); dry-run merged-artifact lines only print when the
artifact would actually change (Ruling 8); cancellation mid-mutation always
finishes a database write's paired profile write rather than splitting the
two (Ruling 16); a declined import conflict on a reproducible identity
does not restore the entry it overwrote (#310); `lmm game show-default`'s
plain text moves from stderr to stdout, where every other command's plain
text already lands (Ruling 17, #309); and an accepted `import <archive>`
conflict no longer reprints the import readout or mints a second mod ID
(Ruling 18).

Building lmm now requires Go 1.27. Config and data directories now honor
`XDG_CONFIG_HOME`/`XDG_DATA_HOME` by default, falling back to the legacy
paths when they still exist (#274).

The Go module path is now `github.com/DonovanMods/linux-mod-manager/v2`
(Ruling 14, Option A — semantic import versioning). Install with
`go install github.com/DonovanMods/linux-mod-manager/v2/cmd/lmm@latest`; the
unsuffixed `go install github.com/DonovanMods/linux-mod-manager/cmd/lmm@latest`
still resolves to v1.30.1, since Go's module rules do not treat a `v2.0.0+`
tag as a valid version for a module path without the `/v2` suffix. The
decision and its consequences are recorded in
`docs/plans/archive/v2.0.0-release-checklist.md`.

This preamble, the README's v2 architecture and JSON-contract sections, and
`docs/plans/archive/v2.0.0-release-checklist.md` were themselves written as
the phase's docs unit (#306).

### Security

- **Auth tokens are encrypted at rest (#79).** `lmm auth login` used to
  write your API key into `lmm.db` as readable text — and, because the
  database runs in WAL mode, into `lmm.db-wal` as well. Keys are now sealed
  with **AES-256-GCM** (Go standard library only) under a 32-byte key file
  at `$XDG_DATA_HOME/lmm/key`, created `0600` the first time you log in;
  each row carries its own random nonce and is bound to its source id, so a
  ciphertext copied between rows will not open. Credentials written by an
  older lmm are re-encrypted in place on the next open, in one transaction,
  after which the database is vacuumed and the write-ahead log truncated so
  the plaintext is gone from both files. Those last two steps need the
  database uncontended, so if another lmm process has it open — `lmm serve`
  while you run a CLI command — the migration **fails the open** and names
  the file, rather than reporting success over a key still readable in
  `lmm.db-wal`; close the other process and run the command again.

  That cleanup is an obligation lmm writes down, not one it infers: the
  transaction that encrypts the rows also records it in the database, and
  the record is cleared only once the rebuild and the log truncation have
  each proved they completed. So an open that still cannot finish it still
  fails — it never reports success on a later try merely because the rows
  are encrypted by then — and the first open that has the database to
  itself finishes the job. Nothing is reported as encrypted at rest while
  the old bytes can still be in `lmm.db` or `lmm.db-wal`. While it waits
  for the other process, lmm says so on stderr at any `--log-level`, and
  gives up after 45 seconds rather than hanging.

  Two user-visible consequences. **`lmm auth status`, `GET /api/v1/auth`
  and the web UI's Setup page no longer show a masked stored key** — a
  stored credential is never shown, returned or logged, so it is identified
  by a **fingerprint** (the first 8 hex of its SHA-256) plus when it was
  stored and last replaced; a key supplied through an environment
  variable, which lmm holds in the clear regardless, keeps its masked
  `abc...xyz` form and gains a fingerprint too. On the wire that is a new
  `key_fingerprint` field on `app.AuthStatusReport`'s source and orphan
  rows, a new `unreadable` flag, `created_at`/`updated_at` on a source row,
  and `key_masked` now appearing only for an environment key (it is gone
  from orphan rows entirely, which have no plaintext to mask).

  And **the key file is now part of your backup**: copying `lmm.db`
  without `key` leaves the credentials unrecoverable — run
  `lmm auth login <source>` again for each. A single row that will not
  decrypt is reported per source with the remedy named and does not disturb
  the others; a problem with the key FILE itself (missing, loose,
  malformed) is about every credential at once, so it is reported once —
  naming the file and the fix — and the status surface reports that instead
  of listing sources. Neither stops anything that needs no credential from
  working. The threat model is documented
  honestly in [docs/security.md](docs/security.md): this protects a
  database that is copied, synced or backed up, **not** a local attacker
  running as you.

### Added

- **Skip an available update without pinning the mod (#542).** The only
  ways to quiet the Updates card used to be pinning the mod - which stops
  every future check - or updating it. **Skip** on an Updates-card row, or
  `lmm mod skip-update <id> [--version V]` (default: the version the source
  offers now), now holds off that one update: the mod stays unpinned, and
  the skip lasts until the source offers a newer version, which is reported
  as normal. A skipped update is left out of the Updates card (which is not
  shown at all when every pending update is skipped), the library's update
  markers and counts, and every "update all" - the card's and the library's
  **Update all**, `lmm update --all` and auto-policy mods. It stays findable:
  a quiet "N skipped updates" line under the attention cards lists each with
  **Unskip**, `lmm update` names them in its skip summary beside pinned and
  local mods, and the full mod page and `lmm mod show` say which version is
  skipped. An explicit single update - `lmm update <id>`, or the mod page's
  **Update to vX** - still applies it and clears the skip;
  `lmm mod unskip-update <id>` clears it by hand. The skip is local state on
  the installed row (a new nullable `installed_mods.skipped_version`, schema
  migration 20), not part of the profile, so it is not exported. `--json`:
  `lmm update`'s check document gains `skipped_updates` (the updates left
  out, each `installed_mod.skipped_version` set) and `skipped.updates` (their
  count); `installed_mod`, `lmm mod show`'s `installed` and the mod settings
  document gain `skipped_version`; all are omitted when nothing is skipped.
  `lmm serve`: `POST /api/v1/mods/{source}/{id}/skip-update` (optional
  `{"version"}`) and `.../unskip-update` answer the mod settings document.

- **Install a mod from a file you downloaded (#535).** The install twin of
  #530: a search install of a mod whose source refuses API downloads (a
  CurseForge author's third-party opt-out) used to end at "Open on
  CurseForge" and a pointer to **Add mods → Import an archive**, where the
  source and mod ID had to be typed again. The failure now offers **Install
  from file…** right beside the **Open on …** link to its page - in the search results,
  the omnibar's fan-out, the search page, the slide-over and the activity
  tray - and the failure itself supplies the source, mod ID, game and
  profile, so nothing is retyped. On the command line, `lmm install --id
<id> -s <source> --from-file <archive>` (with `--file`, `--version`,
  `--accept-mismatch`, `--json`) does the same, and a failed manual-download
  install now ends with that exact command, every ID - the file's included -
  filled in (a failed single update ends with `lmm update <id> --from-file`
  instead of the archive import). It is the archive import with the
  install's identity: the archive's name is matched against the file the
  install tried (a failure's error now carries that file's `file_id` and
  `file_name`), or the file the install would pick, with #530's matcher -
  a match records that file's version **and file ID**, so later file-ID
  based update checks work; another file is refused unless accepted
  (**Install anyway** / `--accept-mismatch`); with nothing to match, the
  version comes from the name or `--version`. Hooks, conflicts, deploy and
  the archive's checksum work as for any install. Dependencies are not
  installed from a file: the plan names the missing ones (`unmet_dependencies`
  in `--json`), and the CLI prints the `lmm install` command for each. A
  mod already installed is refused with a pointer to `lmm update
--from-file`. The failure readout itself now leads with what the refusal
  means, with the engine's own text collapsed under **Details**, and a
  search result's finished readout takes a line of its own under the row
  rather than squeezing beside it.
- **Update a mod from a file you downloaded (#530).** A source that will
  not serve a file through its API - a CurseForge author who disabled
  third-party downloads - used to leave an update with one way forward:
  download the file by hand and `lmm import` it, re-entering the source and
  mod ID, which installed it fresh, with no previous version to roll back
  to. `lmm update <mod-id> --from-file <archive>` (with `-g`, `-p`,
  `--dry-run`, `--json`) now applies the archive as an update of the
  installed mod: its identity is the installed mod's, the lock and update
  policy are kept (a locked mod is refused, as any update is), the previous
  version is recorded for `lmm update rollback`, the archive's checksum is
  stored, hooks run, and a deployed mod is redeployed. When the update check
  advertises a file, the archive's name is compared with it -
  case-insensitively, ignoring a browser's ` (1)` duplicate suffix - and a
  match records that file's version **and file ID**, so later file-ID
  based checks stay correct; another file (a different flavor or loader's
  build) is refused unless `--accept-mismatch` is given. With nothing
  advertised, a file the source lists under the archive's name supplies
  both; otherwise the version comes from the archive's name or
  `--version`. The web UI offers **Update from file…** in the mod's
  slide-over, its full page and its library-row menu, and beside **Open on
  <source>** wherever a failed download of an installed mod is shown -
  including a failed update, whose result now shows the mod's page too -
  when its source refused the download; it uploads the archive and runs the
  same plan and job. A failed batch update's `failed[]` entries carry
  `manual_download` for this.

- **A folder chooser for every path field (#529).** A mistyped install or
  mod path saves a game that does not work, and a browser cannot help: its
  file input never reveals a real path and cannot pick a folder. So `lmm serve` now browses its own machine. Each directory
  field — the game editor's **Install path** and **Mod path**, and the
  add-game form's — has a **Browse…** button beside it that opens a chooser:
  an editable path bar, breadcrumbs and **Up**, the subfolders of where you
  are (double-click or Enter to open one, Backspace to go up, a **Show hidden
  folders** switch), and **Choose this folder**. It opens at what the field
  holds, or the nearest folder above it that exists, or your home folder;
  Escape or **Cancel** leaves the field alone. Typing a path still works. The
  chooser lists folders only — never a file — marks a symlinked folder
  without following it, and sits behind the same Host allow-list as the rest
  of the API: `GET /api/v1/fs/dirs?path=&hidden=&nearest=` (see the README),
  backed by a new `core.Service.ListDirectories`. On the command line,
  `--config`, `--data`, `lmm game add --path`/`--mod-path` and
  `lmm game edit --install-path`/`--mod-path` now complete folders only in
  bash, zsh and fish. The custom-source editor's `directory.path` is part of a
  YAML document, so it has an **Insert folder path…** button under the
  editor instead: it opens the same chooser (at the selected text if that is
  an absolute path, else your home folder), inserts the chosen path at the
  cursor — over any selection — and puts the cursor back in the editor just
  after it. The YAML is never parsed.

- **The web UI shows what a repair did, and what still fails (#517).** A
  `verify --fix` job (the Health card's **Repair** and **Repair all**) used to
  finish with a bare "Done": the findings and the repair's own notes were
  never rendered. Its result now lists, on the Health card and in the
  activity tray, **Still needs attention** first — each mod, "Still failing",
  the reason, and an **Open on …** link to its page when a re-download failed
  — then **Repaired**: each mod, "Repaired", and what was done ("Checksum
  filled from the cached files (the source won't serve this file)"). Healthy
  files are left out. Expanding the job in the tray also reads the repair's
  sub-lines out as it ran. To make that possible a repaired finding in
  `lmm verify --fix --json` and `/api/v1` gains `repair` (the sentence for a
  row a repair resolved to `ok`, which was otherwise indistinguishable from an
  untouched one), and a finding with a `mod_url` gains `source_id`; both are
  additive and absent otherwise.

- **A link to a mod's page, everywhere, and on every failed download
  (#513).** A mod that can't be downloaded — an author who has turned API
  downloads off, a removed file, a flaky host — used to leave you with an
  error and no way to the mod's page. The web UI now shows an **Open on
  Nexus Mods** link (the mod's own source) wherever a mod is shown: the slide-over (installed or a
  search result), the full mod page, search and omnibar rows, and the library
  row's ⋯ menu. It opens in a new tab (`rel="noopener noreferrer"`), and a
  failed install or update job shows it beside the failure, with a line on
  importing the file when the source won't hand it to lmm at all. In the
  terminal, every install and update download failure now ends with
  `Download it manually from: <url>` — not only the one CurseForge message
  `lmm install` used to match on its text — and a bulk `lmm update` lists the
  page of each mod it couldn't download. A refused manual download also
  keeps the source's own reason in the error (`download unavailable via API:
mod author has disabled third-party downloads; …`), which the old
  message dropped.

  The page travels as typed data, not text: a failed download is now a
  `core.DownloadError` whose `--json` / `/api/v1` error envelope carries
  `details` `{source_id, mod_id, mod_name, mod_url, manual_download}` (a Steam
  Workshop failure keeps its own keys beside these), and an entry in a bulk
  update's `failed` list gains `mod_url` when the failure was a download.
  Sources report a refused download as `source.ErrManualDownload`; CurseForge's
  third-party opt-out is the first. **Only `http:` and `https:` URLs are
  ever a link or a "visit" line** (`domain.SafeWebURL`, and the same rule in
  the browser): a custom manifest's `url` is the author's data, so a
  `javascript:`, `data:` or `file:` URL, or a relative one, shows nothing —
  and `lmm mod show` prints `URL:` only for a plain web address too.

- **Search puts the exact match first and can sort (#503).** Searching
  CurseForge for `auctionator`, a mod's own name, did not show that mod on
  the first page. Every search — `lmm search`, `GET /api/v1/search`, the web
  UI's search page and the omnibar — now lists a result whose name _is_ the
  query first, ignoring case, spacing and punctuation (`Leatrix Plus` is
  `leatrix-plus`), for every source and every sort. The rest follow the new
  `lmm search --sort relevance|updated|downloads|popular`
  (`GET /api/v1/search?sort=`; shell completion included): `updated` is last
  updated with the **newest first**, `downloads` is most downloaded first,
  `popular` is most endorsed first, and `relevance`, the default, is what
  each source returned, as before. CurseForge and NexusMods sort on their own
  servers, and Thunderstore, Icarus and `directory`/`manifest` sources sort
  their whole catalogue before paging, so `--limit` and the web UI's pages
  get the top of the order you asked for rather than a reshuffled first page;
  a source that cannot (Steam Workshop, `api` sources) is re-ordered within
  the page it returned. A CurseForge search whose exact-named mod is not on
  the first page makes one extra, best-effort lookup of that mod by its slug
  and puts it first; a failed lookup changes nothing. CurseForge's default
  ordering is otherwise unchanged. `--json` and the API add `sort` (the order
  the hits are in) and `sorts_available` (the sorts that mean something for
  the sources that answered: `popular` appears only where one reports a
  rating), and the web UI's search page replaces its old "Sort (on this
  page)" menu with a server-side one that offers only those. NexusMods
  search results now show their real download and endorsement counts; they
  carried none before.

- **Steam Workshop items show their author's name, not a number (#420).**
  A Workshop item's author was the creator's raw steamid64 everywhere. lmm
  now resolves it to the creator's Steam persona name: `lmm mod show`
  prints `Author: <name> (<steamid64>)`, `lmm search` and `lmm list` show
  the name, and the web UI shows the name with the id on hover. `--json`
  and the API keep the id in `author` and add `author_name` beside it. With
  a Steam Web API key the names come from one batched request; without
  one, from each creator's public Steam Community profile. Names are cached
  for six hours (a missing profile for one), a name that cannot be resolved
  shows the id, and `lmm list` and the library only show names lmm has
  already looked up — they never make a request of their own.

- **Search results and the install picker show when a mod was last
  updated (#433).** `lmm search` has an `UPDATED` column — an age for
  anything from the last week, the date after that — shown whenever at
  least one result has a date, with `-` for a result whose source reports
  none. The interactive install list and its file picker show the same fact
  per mod and per file, and the web UI's search results, omnibar results
  and install dialog show it as "Updated 3 hours ago" with the exact time on
  hover. NexusMods search results now carry their date (the search never
  asked for it), a file's upload date is recorded for NexusMods, CurseForge,
  Thunderstore and Steam Workshop (`uploaded_at` on the file documents, in
  `--json` too), the Icarus catalog reports each entry's last change, and a
  `directory` source dates a mod by its folder's or archive's modification
  time.

- **`lmm game edit <id> --mod-path <path>` (#427, #456).** A game's
  `mod_path` could only be changed by editing `games.yaml` by hand. It is
  now a command, and `PUT /api/v1/games/{id}` takes a `mod_path` member for
  the web UI. The value follows the rules `lmm game add` applies: a relative
  path is relative to the install path, `~/` is your home directory, a file
  is refused, and a directory that does not exist yet is accepted (a deploy
  creates it). lmm records each deployed file relative to the mod path, so
  the edit is **refused while any profile has files deployed**. The refusal
  names every such profile with its purge
  (`lmm purge --game <id> --profile <name>`) and says what the `lmm deploy`
  after the move does: it deploys the active profile, and any other profile
  is deployed into the new directory when you next switch to it. Where the
  active profile lists a mod whose live file only another profile records
  (what a v1.30.1 switch between profiles sharing a mod left), it first
  names `lmm profile apply <active>` or `lmm deploy`, which record that
  file under the active profile, and the active profile's purge; running
  exactly the commands it names, in its order, clears it. When the active
  profile lists such a mod at a version lmm cannot deploy — no cache
  holds it, and lmm has no source to download it from, as with a local mod
  pinned to a version it was never imported at — no command could record
  the file, so the refusal names none for it: it says which version is
  listed and which are cached, and names the profile file to edit, to list
  a cached version or to mark the mod `disabled: true`. With no single
  active profile it is refused naming `lmm profile list` instead. On the
  web it is a 409 carrying
  `{game_id, mod_path, new_mod_path, deployed_files, profiles[], active_profile}`,
  plus `listed_unrecorded`, `needs_apply` and `needs_deploy` when those
  first steps are needed, and `listed_unavailable`
  (`{source_id, mod_id, version, cached[], profile_file}` per mod) for a
  version nothing can supply.
  `lmm game detect`'s repair of an already-configured game, which rewrites
  `mod_path` from the catalog, is refused the same way (a 409 from
  `POST /api/v1/games/detect`) and writes nothing. The edit is also refused
  when it would leave a game every flow refuses (`adapter: bepinex` off the
  game root), while a game already in that state can still be moved back.
  `--source`, `--remove-source`, `--adapter` and `--mod-path` are **one
  edit**: every change is checked before any is written, so a run applies
  all of them or none, and the adapter and the mod path move together in
  either direction — `lmm game edit <id> --mod-path <install path> --adapter
bepinex` onto BepInEx, `lmm game edit <id> --adapter generic-files
--mod-path <dir>` off it. `PUT /api/v1/games/{id}` checks its body the
  same way.

- **A profile can say a mod is switched off (#431).** Mod references in a
  profile file gain an optional `disabled: true` key. Disabling a mod used
  to flip one column in the database and nothing else, so the profile
  document — the desired state `lmm profile apply` converges to — had
  nowhere to record it, and the intent survived nothing: a profile switch
  overwrote the row, an export never carried it, and a rebuilt database
  lost it. The marker is written by `lmm mod disable`. It keeps the mod's
  load-order position and pinned version, and it travels through `lmm
profile export`/`import` and `lmm profile sync`. A converge run never
  downloads or deploys a mod marked this way, and a mod newly added to a
  profile still defaults to enabled.

  `lmm deploy` is not a converge run and never takes files down. It skips a
  marked mod, and so does the web UI's Deploy button. If the mod's files are
  still deployed, deploy leaves them in place but names the mod and points at
  `lmm profile apply`; the dry run and the web UI's Deploy confirmation list
  it too. `lmm deploy --mod <mod-id>` refuses a marked mod by name. `lmm
deploy --all`, which exists to deploy switched-off mods, still deploys it,
  and its help now says the next `lmm profile apply` or `lmm profile switch`
  takes it down again.

  Three things clear the marker, and each is a request for that mod:

  - `lmm mod enable`, which clears it even when the database already said
    the mod was enabled, so a document and a database that disagree can
    always be brought back into line — except on a game whose adapter lmm
    refuses (#413), where enabling is refused like every deploy and leaves
    the marker where it is (`lmm mod disable` still writes it there);
  - `lmm install` of the same mod, because asking for a mod by name is a
    request to have it, not something the next converge run should undo;
  - installing a mod that depends on it. The user did not name the
    dependency, so the install plan names it before the prompt, and the
    result names it again with a warning: it is switched back on in that
    profile because the mod asked for cannot work without it. The install
    plan and result gain a `reenabled_dependencies` list for this.

  The key is additive in both directions. **A missing `disabled` key means
  enabled**, which is what every profile file written by an earlier lmm
  already says, so nothing is rewritten on read. The key is omitted whenever
  it would be false, so profile files, exports and every `--json` document
  that carries a mod reference stay byte-identical until you actually
  disable something. Editing it by hand is supported — see
  [docs/configuration.md](docs/configuration.md#per-mod-keys). A mod a
  hand edit lists twice is read by its first entry in every command, and
  lmm writes the marker onto every entry, so a `lmm profile sync` never
  deletes a marked entry along with an unmarked copy.

  **Some mods you had already disabled are recorded once, at upgrade.**
  Their off state lived only in the database, which no converge run reads.
  The first `lmm` command after the upgrade (or `lmm serve` as it starts)
  writes `disabled: true` for them, then prints each mod it recorded with its
  game, profile and file, followed by the `lmm mod enable` command that undoes
  it. Only rows lmm can be sure about are recorded: a mod that is switched off
  **and** not deployed, under the game's one profile file that says
  `is_default: true`. The database cannot tell anything else from a mod you
  want on:

  - every profile switch writes "off" onto the profile it leaves;
  - `lmm purge` (or `lmm deploy --purge`, or a failed `verify --fix` re-link)
    followed by a switch leaves exactly what a real disable leaves;
  - the #430 switch bug, and a failed enable during a switch, leave the
    active profile's row switched off while the mod is live.

  So mods in other profiles, and disables made before v1.28.0, stay
  unrecorded. They behave as they did before the upgrade, and one `lmm mod
disable` records them for good.

  The step edits only the one entry in the file the profile was read from.
  Comments, layout, line endings (LF, CRLF or CR) and `~/` paths survive,
  and a symlink is followed. A file it cannot edit is named in a warning and
  tried again once it changes, while every other profile is still recorded.
  That covers a read-only file, an entry it cannot change in place, and a
  failure of the step itself. A profile file the YAML parser itself fails
  on now reads as unparseable, for every command, rather than crashing lmm
  (`games.yaml`, `config.yaml` and custom source definitions are not
  covered yet: #452). A database row naming a game or profile that no file
  can have is named and skipped. Nothing in the step can stop lmm from
  starting, and a command never waits for it: when another lmm is
  mid-change, the next command that changes something runs the step first.
  `profile apply`, `profile sync` and `profile switch` decide from the
  marker, so they run the step before they plan, including the retry of a
  file that has changed since — a switch away from that profile is enough.
  A plan of theirs made before the step recorded a mod in its profile is
  refused as out of date, and the refusal says the profile's disabled
  markers changed, so one confirmed earlier cannot undo what the step just
  recorded. The step runs once per installation, decided by a database
  migration, and an installation with nothing to record writes nothing.
  Mods disabled afterwards by an older lmm still running, or after a
  downgrade, are not recorded.

- **`lmm serve` has a tab icon (#435).** The shell declared no icon, so the
  tab showed the browser's generic page glyph and every page load fired a
  `GET /favicon.ico` the server had no route for. An SVG mark now ships
  embedded in the binary like every other asset — no CDN, no build step —
  served both at `/static/favicon.svg`, which the shell names, and at
  `/favicon.ico`, which browsers ask for on their own. It is one drawing
  rather than a size per platform, and it is a filled tile so it reads on a
  light and a dark tab strip alike. Both paths, and every other embedded
  asset, now carry a content-hash `ETag`: the assets were already sent
  `Cache-Control: no-cache`, but an embedded file has no modification time,
  so there was nothing to revalidate against and every page load
  re-downloaded every module.

- **Every mod says whether it has been verified, and Verify is on screen
  (#418).** A library row carried a ⚠ when something was wrong and nothing
  at all otherwise — so "checked, fine" and "never checked" looked the same,
  which are opposite things to be told about your install. Each row now
  carries its own health badge in all three states (verified and clean, _N_
  findings, not verified yet) — exposed to a screen reader as that sentence,
  not as the bare glyph — the slide-over states the same thing in words,
  and **Verify** sits in the library header — where it is reachable
  on a healthy profile, which is exactly when the Health card is not there
  to ask. A row's ⋯ menu offers **Verify** and, for a mod with findings,
  **Repair…** scoped to that mod.

- **Updating a mod — or all of them — is something you can see (#417).** The
  web UI could already do both, and neither read as _the_ update action: the
  Updates card needed rows ticked first, the batch bar only exists once they
  are, and the per-mod Update was a click deep in the row's ⋯ menu. The
  library header now carries **Check for updates** — which asks the source
  again rather than re-reading what it has cached — and **Update all (3)**,
  counting what it is about to do; the Updates card carries the same pair;
  and a row with an update pending carries a visible **Update** button of its
  own, in the open rather than behind ⋯.

- **Select all, on the library and the Updates card (#434).** Both
  multi-select surfaces made you tick every row by hand. Each now has a
  header checkbox that takes everything **currently in view** — after the
  filter and whatever the omnibar is narrowing by, not the whole library —
  and reads back as checked, empty, or a partial selection. It skips the
  rows the actions cannot apply to rather than selecting them and having the
  buttons refuse: a Steam-managed row has no enable/disable at all, and an
  update lmm cannot apply has no checkbox of its own. The batch bar says
  **“3 of 12 selected”** (and a screen reader hears each change to the
  selection, not each keystroke of a search), every
  batch button carries the number it is about to act on — **Update (3)** —
  and the count always describes rows still on screen: updating a ticked mod
  from anywhere takes it out of the Updates card's count, and a confirmed
  batch clears that card's selection. With nothing in view it could take,
  the header checkbox is disabled rather than silently inert. Pressing **a**
  anywhere on Mission Control — outside a text field, and not while a modal
  or the slide-over is open — selects everything in view or clears it.

- **The game-adapter seam: one `adapter:` key in `games.yaml` (#353, #411).**
  What a game does with mod content — how an archive's files are laid out,
  which of them are configuration rather than mod content, whether its mods
  compile into one artifact, what `lmm verify` can honestly check — was
  spelled three different ways and hung off the wrong noun: compiling was a
  property of the _source_ a file came from, so an Icarus `.pak` downloaded
  from NexusMods could not compile. It is a property of the **game**, and
  `adapter:` now says so. The default is `generic-files`, the identity: an
  omitted key means every archive lands exactly where it was extracted and
  every file is deployed by the linker, which is what lmm has always done —
  byte-for-byte, with no configuration change and nothing to migrate. A
  `deploy_mode: compile` game keeps working untouched (lmm derives the
  compiling adapter for it), and `deploy_mode: compile` is now documented as
  deprecated in favour of the adapter. `lmm game list` gains an **ADAPTER**
  column, `lmm game show` names each game's, `lmm game add`/`lmm game edit`
  gain `--adapter`, the web UI's Games table shows each game's, and
  `POST`/`PUT /api/v1/games` read and write the key. Each of those names the
  adapter a game actually **uses**, including one lmm derived — `icarus`
  for `deploy_mode: compile`, `bepinex` for a game with BepInEx — rather
  than reading `generic-files` for a game with no key (#426); in `--json`
  and the API, `adapter` stays what `games.yaml` says and the additive
  `effective_adapter` names the one in use (omitted for `generic-files`).
  A game lmm refuses to run any flow on (an adapter this build does not
  ship, or one a composition rule refuses) uses no adapter, so it has no
  `effective_adapter`, and the additive `adapter_error` carries the
  refusal; the CLI shows its adapter as `<name> (refused)` (#413). The adapter, the source
  map and the loader (#359) are each their own edit: `lmm game edit` and
  `PUT /api/v1/games/{id}` refuse a run asking for more than one rather than
  silently picking an order, because each is its own gated write. Adapters live in the tree (`internal/adapter`) and are
  compile-time, not plugins: a contributor adds one without touching
  `internal/core`, and a boundary ratchet keeps it that way.

- **Icarus is the first real adapter — and an Icarus mod now compiles
  whichever source served it (#353, #412).** Compiling used to be a
  property of the SOURCE a file came from, so a `.pak` or `.exmodz` for
  Icarus downloaded from NexusMods (or imported from disk through a
  differently-mapped source) could not join the merged artifact, while the
  identical file from Project Daedalus could. Icarus's compile, `.EXMODZ`
  and merge rules now live behind the adapter seam (`adapter: icarus`), so
  the GAME answers and the source has no say. Nothing to migrate: a game
  already carrying `deploy_mode: compile` resolves to the Icarus adapter on
  its own, in memory, and `games.yaml` is not rewritten. Detection prefills
  it too — `lmm game detect` reports `adapter: icarus` for an Icarus
  install, and `lmm game add --from-detected` writes it. The merged
  artifact, the `.EXMODZ` wrapper handling (#237) and the pak-conversion
  pipeline (#221) are unchanged: this is where the rules live, not what
  they are.

- **`docs/adapters.md`: how to write a game adapter (#353, #414).** The
  whole point of the adapter seam is that a contributor can teach lmm about
  a game without touching its core, which is only true if the contract is
  written down. The new document is the interface, every optional
  capability and what each is for, the rule that decides where a line falls
  (an adapter supplies pure rule tables and read-only reports; lmm's core
  keeps every side effect, including every `--fix` repair), how `adapter:`
  composes with `deploy_mode`, `loader:` and `mod_path`, and a step-by-step
  walkthrough of adding one. The README's pipeline now names the adapter
  stage for what it is, `CONTRIBUTING.md` points at the walkthrough, and
  `docs/configuration.md` documents `adapter: bepinex` beside the other two.

- **BepInEx is the second real adapter (#353, #413).** Everything lmm knows
  about BepInEx — how a plugin archive's files are laid out, that
  `BepInEx/config/**` is the user's configuration rather than mod content,
  that a BepInEx archive going into a game with no BepInEx is a mistake
  worth refusing, and what `lmm verify` can honestly check about the
  installation — now lives behind the `adapter:` key (`adapter: bepinex`)
  instead of being threaded through `internal/core` as a bool parameter, an
  inline path test and an `if game.Loader != nil` branch.

  **Nothing to migrate, and nothing to type.** A game whose `mod_path` is
  its install path resolves to the adapter on its own, in memory, when it
  declares `loader: kind: bepinex` or merely HAS BepInEx installed in its
  directory — the same two-source rule #424 settled on, because the
  declaration is a statement of intent lmm asks for while the loader's own
  preloader on disk is a fact lmm can read. `games.yaml` is not rewritten
  either way.

  **A 1.x `games.yaml` keeps deploying where it did (#413).** BepInEx's
  layout is relative to the game root, so the adapter is only derived for
  a game that deploys there — the same directory as its install path,
  however `games.yaml` spells the two (a symlinked Steam library path
  included). A game configured before lmm supported
  BepInEx — `mod_path` pointing at `<install>/BepInEx/plugins` — keeps
  deploying its archives into that directory exactly as packaged, as 1.x
  did; deriving the adapter for it nested every plugin one level too deep,
  under `BepInEx/plugins/BepInEx/plugins/`, where BepInEx never loads it.
  lmm tells such a game how to move to the game root, or how to keep it as
  it is. `lmm game add` with a BepInEx loader or adapter — or on an
  install directory that already holds BepInEx — now defaults the mod
  path to the install path (with `--from-detected` and from the web UI
  too), and `adapter: bepinex` with any other mod
  path is refused, with both ways out spelled in the order that works:
  `lmm purge` first, while lmm's records still say where the files are,
  then the mod path. `lmm purge` and `lmm uninstall` (and their
  `--dry-run`) are never refused by a game's adapter — they remove what lmm
  recorded deploying, and they are the first step out of every
  configuration an adapter refuses. With the adapter refused they — and
  `lmm mod disable` — remove only what a deployment record names, so a
  `BepInEx/config` file the user replaced with a link of their own stays;
  and their `--dry-run` names exactly the files and the merged artifact the
  real run removes — no longer the seeded `BepInEx/config` files an
  uninstall never touches. Every flow that DEPLOYS is refused there with
  the same message and remedy as `lmm deploy`, including the ones with no
  plan step: `lmm mod enable` (and the web UI's Enable), the `lmm verify
--fix` repairs that re-link or re-deploy a mod — `lmm verify` still
  reports what they would fix, and says why `--fix` will not — and the
  merged-artifact rebuild a disable, reorder or uninstall ends with. A game
  that moved its mod path without purging first is caught too: `lmm verify` reports a `BepInEx/` directory
  left inside `BepInEx/plugins/` (where BepInEx loads each plugin in it a
  second time), and `--fix` removes it when every file in it is a link
  into that game's own part of lmm's mod cache that no `games.yaml` entry
  records — anything else, including the deployment of a second entry for
  the same install and a directory lmm cannot read, is a warning it leaves
  alone, and a `--fix` scoped to one mod leaves every such directory for a
  whole-profile run.

  Nothing changes for a correctly configured BepInEx game. Its seeded
  `BepInEx/config/**` files are still written once, never overwritten by a
  later deploy or a version update, and never removed by an uninstall, a
  profile switch or a purge; what changed is only how that is guaranteed —
  the adapter now routes those files away from the linker, where before
  the database's file-ownership check was what kept the removal loops off
  them. Likewise, the "this archive needs a mod loader your game does not
  have" refusal is no longer BepInEx-specific machinery in the core: any
  adapter can claim an archive as unmistakably its own, so the next loader
  lmm learns about is refused for the right reason with no change to the
  engine.

  **A game with BepInEx on another adapter is told so, where it matters
  (#413).** `loader:` describes the installation and `adapter:` decides
  what lmm does about it, so a game can have BepInEx while its adapter
  points elsewhere — an explicit `adapter: generic-files`, `deploy_mode:
compile` (which selects the Icarus adapter), or a mod path off the game
  root. Such a game gets none of the BepInEx rules: a Thunderstore
  package's `manifest.json` is deployed with the mod, a plugin stays
  wherever its archive put it, and a `BepInEx/config` file is linked from
  the shared mod cache instead of copied once. That stays allowed, but it
  is never silent:

  - the import plan or download of any archive the BepInEx rules would
    have laid out says so, for every such game;
  - a **contradiction** — a `loader:` block the adapter ignores, or an
    installed BepInEx that a derived adapter ignores — is also flagged when
    lmm opens `games.yaml`, in `lmm game show`'s loader section and the web
    UI's loader panel, as a `loader_adapter_ignored` warning in `lmm
verify` (and so in the web Health count), and right after the `lmm
game edit`/`lmm game add` that creates it;
  - an explicit `adapter:` with no `loader:` block, on a game whose BepInEx
    is merely installed, is a stated choice and is flagged nowhere else.

  Each warning names only fixes that, applied, silence it, and a command
  that shows a game's warning itself (`lmm game show`, `lmm verify`, `lmm
game edit`) prints it once.

  **BepInEx installed in the game directory satisfies a loader requirement,
  exactly as a declaration does (#413).** It already selected the adapter;
  the two loader preconditions now agree with it. A Thunderstore package
  depending on `BepInExPack` installs into such a game (with the notice that
  names `lmm game edit <game> --loader bepinex`) instead of being refused
  with advice to install the loader that is already there, and an archive
  imported into it under another adapter is warned about rather than
  refused.

  `lmm verify`'s loader tier reports exactly what it did — a missing
  preloader, a declared version the installation contradicts, bootstrap
  files that do not match the declared mode, a loader that has never run,
  a log older than the newest deployed plugin, an unlinked plugin, a mod
  deployed outside `BepInEx/` — and repairs exactly the two it could
  before. The split is now explicit: the adapter reports what only it can
  see, and lmm's core owns every repair.

- **BepInEx plugin archives deploy correctly (#358).** BepInEx installs into
  the game root, which lmm already expresses by pointing a game's
  `mod_path` at its own `install_path` (the same absolute path twice — not
  `mod_path: ""`, which is joined verbatim and deploys into whatever
  directory lmm was run from). With that, the common plugin archive —
  `BepInEx/plugins/Foo.dll` — deploys through the existing linker with no
  new deploy rule at all. What lmm now does at ingest is normalise the
  other real shapes: a package wrapped in a single directory
  (`BepInExPack/BepInEx/…`) has that directory stripped, a BepInEx-relative
  archive (a bare `plugins/`, `patchers/`, `monomod/` or `config/` root)
  gains its `BepInEx/` prefix, a loose root `.dll` becomes
  `BepInEx/plugins/<ModName>/`, and the package metadata every Thunderstore
  archive carries — a `manifest`, an `icon`, a `readme`, a `changelog` or a
  `license`, whatever extension it is spelled with, at the archive root or
  inside the wrapper — is dropped instead of being scattered into your game
  directory. An
  archive that is BepInEx **itself** (it installs `BepInEx/core/`) is
  refused as a mod, with the message that names the loader setup — the
  loader is a per-game prerequisite that must survive a profile switch, not
  a profile member. A layout lmm cannot place is reported, never guessed at.
  The `BepInEx` directory name and the directories BepInEx itself owns
  under it (`core`, `plugins`, `patchers`, `monomod`, `config`, `cache`)
  are recognised in any letter case and written in their canonical
  spelling, so a `bepinex/Core/` pack is still refused as the loader and a
  `PLUGINS/` root still lands in `BepInEx/plugins/`.

  The `BepInEx/` and wrapped shapes are recognised for any game, because an
  archive that names the directory `BepInEx` is not plausibly anything else.
  The two ambiguous shapes — a bare `plugins/` root and a bare `.dll` — need
  the game to declare a loader (`--loader bepinex`, #359), so a mod for
  another game rooted at `plugins/` keeps deploying exactly where it always
  did.

- **A mod's `BepInEx/config/**` files are seeded, not linked (#358).**
  BepInEx writes its plugin configs on first run and you hand-edit them
  afterwards, so a mod that ships one is offering a default. Those files are
  now written into the game directory as **real files, copied only when
  nothing is there already** — the same treatment a profile's own config
  overrides get. Your edits are never overwritten by a later deploy, never
  written back into the mod cache (where the next download would destroy
  them and every profile sharing the entry would inherit them), and never
  removed by an uninstall. Everything that is not config still deploys
  through the game's link method.

- **A game can declare a mod loader (#359).** `games.yaml` gains an optional
  `loader:` block — `kind` (today only `bepinex`), `version`, `runtime`
  (`mono`/`il2cpp`) and `bootstrap` (`native`/`proton`), every field but the
  kind optional — settable with `lmm game add --loader …`, `lmm game edit
--loader …` (and `--loader ""` to remove it), `POST /api/v1/games`, `PUT
/api/v1/games/{id}` and the web UI's Setup → Games row. An unrecognised
  runtime or bootstrap fails the load naming the game, the value and the
  valid set, the way an unrecognised `link_method` already does.

  A loader is not a mod: it installs into the game root, it belongs to the
  game installation rather than to a profile, and a plugin is useless without
  it. So it is a per-game prerequisite, and declaring one changes which rules
  apply — the archive normaliser's two ambiguous shapes (#358), the refusal
  below, and the verify checks below.

- **The Steam known-games catalog can declare a game's mod loader (#416).**
  A curated entry gains an optional `loader:` block (`kind`, and optionally
  `version`), which `lmm game detect`, `lmm game add --from-detected` and
  `POST /api/v1/games/detect` write into `games.yaml` — so a curated BepInEx
  game arrives configured rather than needing
  `lmm game edit --loader bepinex` before its first plugin will install.
  `runtime` and `bootstrap` are deliberately not part of it: they are facts
  about _your_ copy of the game, which `lmm game show` reads off the install
  directory — and nor is `version`, which would be compared against the pack
  you actually installed.

  **The five curated BepInEx games declare it**: Valheim, The Planet
  Crafter, Tainted Grail: The Fall of Avalon, For The King and Human Host.
  `lmm game detect` and `lmm game add --from-detected` write
  `loader: {kind: bepinex}` for each, next to the install-root `mod_path`
  BepInEx needs, so a plugin installs on the first try. Every other entry in
  the shipped list declares nothing — a declaration is a research claim
  about one game, and a wrong one would make lmm refuse a perfectly good mod
  for it. lmm still does not **install** BepInEx for you; it records that
  the game needs it, and `lmm game show` and `lmm verify` tell you whether
  it is there and whether it ran.

- **A plugin will not be deployed into a game that has no loader (#359).**
  A BepInEx-shaped archive installed into a game with no loader — none
  declared, and none installed in its directory (#424) — now fails at plan
  time with the setup steps — install the right build, record
  it with `lmm game edit --loader`, then check it — instead of putting a DLL
  somewhere nothing will load it from and reporting success. The steps travel
  as data, so `lmm install`, `lmm install --json` and the web UI's failed job
  all show the same three sentences. A download that was already fetched
  before the refusal is **kept**, so the retry after you record the loader
  does not download it again — which on a free NexusMods account would mean
  a second trip through the browser.

- **`lmm game show <game-id>` (#359).** Everything lmm knows about one game:
  its paths, its sources, and — for a game with a loader — whether the
  loader is installed, which Unity runtime and Linux bootstrap it needs, when
  it last ran, and **the exact Steam launch option to paste**
  (`./run_bepinex.sh %command%` for a native Linux build,
  `WINEDLLOVERRIDES="winhttp=n,b" %command%` under Proton). The runtime and
  bootstrap are read from files in the game's own install directory —
  `<Game>_Data/il2cpp_data/` versus `Managed/Assembly-CSharp.dll`,
  `UnityPlayer.so` versus `UnityPlayer.dll` — and where they do not say, lmm
  says "unknown" rather than guessing, because the wrong launch option
  launches the game normally and loads nothing. `GET /api/v1/games/{id}` and
  the web UI's loader panel carry the same document.

  **lmm never writes any of it for you.** Not Steam's `localconfig.vdf` —
  that must be edited with the client closed, in an undocumented format, and
  a bad write loses every launch option for every game in your account — and
  not a Proton prefix. It tells you precisely, and then checks the result.

- **`lmm verify` checks a loader-enabled game's loader (#359).** Five new
  checks for a game with a `loader:` block: the preloader present, the
  installed version matching the declaration, the bootstrap files matching
  the declared mode, `BepInEx/LogOutput.log` present and newer than your last
  deploy, and every enabled plugin actually linked. The log check is the
  point: it is the only honest evidence the loader **ran** rather than merely
  being installed, and it is how you find out the launch option is wrong
  instead of finding out from a mod that mysteriously does nothing. Only the
  plugin-link check is `--fix`-able (it re-deploys the mod); lmm does not
  install loaders or write launch options, so the rest report and point at
  the setup.

- **The Thunderstore index has a surface in both frontends (#410).**
  `lmm source index` shows the active game's index (packages, when it was
  last confirmed current, its size on disk) and `--refresh` rebuilds it now -
  the command to reach for when a package published in the last few hours
  does not show up. `lmm search --refresh` does the same before searching.
  `lmm source index --all` lists every index on disk, for every game, with
  the games that use each, and `lmm source index prune` removes what nothing
  needs: an index no game maps, and a mapped one not refreshed for 30 days.
  `--all` removes every index after asking (`-y` skips the question), and
  `--dry-run` lists exactly what a real run would remove. The design put
  these under an `lmm cache` command lmm does not have; they live beside the
  index instead.

  Pruning is fail-closed. Nothing is removed if `games.yaml` cannot be
  read, and only `--all` removes anything when `games.yaml` is missing,
  empty, or holds something lmm cannot read as a game - a mistyped key, a
  game indented out of its block, or a game whose profiles exist but which
  the file does not list - and the games lmm loaded when it started count as
  in use too. No unused index is removed while a game maps Thunderstore to
  an identifier lmm cannot use, and an index refreshed after the prune
  decided to remove it is kept. A directory is removed only when every file
  in it is provably lmm's - the exact name a build gives it and the content
  that build writes, so a `.index-my-backup.json` of your own is kept - and
  only through a directory handle, never through a symbolic link (the
  index lock included), and never when lmm has no permission to remove it,
  which the dry run already says. Indexes under a symlinked `_thunderstore`
  directory are listed, with the reason, and never removed. A run that
  could not remove an index it set out to exits 1; the web UI shows every
  index a confirmed prune could not remove or kept after all, and why, and
  its prune request must name the indexes it confirms. Every index is a
  copy of a public catalogue, so anything removed is rebuilt by the next
  search.

  While lmm is holding Thunderstore off, `lmm source index`, `--all` and the
  Setup page say until when and why, without asking it; the search page
  shows an index failure's reason and when to try again.

  The web UI's Setup page (the tab is now "Sources") lists the same indexes
  with a **Refresh index** button per used index and a **Prune unused
  indexes** action that previews first and removes only what it showed. The
  search page and the omnibar say "Building the Thunderstore index for …
  (one-time)…" while a first search waits on the build. Four new routes
  answer the same core documents the CLI's `--json` prints:
  `GET`/`POST /api/v1/sources/{id}/index`, `GET /api/v1/indexes` and
  `POST /api/v1/indexes/prune`.

  An index that cannot be had at all is now a typed error with its source,
  community, reason and - when lmm is holding off a host - when it will ask
  again (`--json` details; HTTP 502), and a game whose identifier for a
  source is missing or malformed is one with the game, source and value
  (HTTP 400) wherever they surface: the index routes, the search, a plan.

- **Thunderstore packages flagged NSFW are left out of search results unless
  you ask for them (#410).** They are marked with an `NSFW` category, and
  asking for that category or tag (`lmm search --tag NSFW`, or the search
  page's tag filter) is the opt-in - the default Thunderstore's own clients
  ship. The `Deprecated` category is now filterable the same way. Neither
  word matches as ordinary search text. A search that finds nothing only
  because the filter hid every match says so, and so does `lmm install
<query>`. Existing indexes are rebuilt once, on the next search, to pick
  the flag up.

- **A search served from a Thunderstore index that could not be refreshed
  says so (#410).** The results still come from the copy on disk, and a
  warning beside them names the community, how old the copy is and why the
  refresh failed - in `lmm search`, its `--json` document and the web UI's
  warning row - instead of passing an old answer off as current.

- **Thunderstore is a built-in source, with search over a locally cached
  community index (#360).** Thunderstore publishes one unpaginated document
  per community and no per-query search endpoint at all, so lmm keeps a local
  copy: the first search for a community downloads that document and turns it
  into a split index under `<data>/cache/_thunderstore/<community>/` — a
  searchable projection plus a byte-addressed detail store — and searches run
  against that. `lmm search` prints one line on **stderr** while the one-time
  build happens, so `--json` still writes exactly one document on stdout.

  The index is served with no request at all for six hours; past that, a
  refresh is a conditional request upstream usually answers "unchanged" in
  zero bytes. It is written whole and published with its watermark last, so a
  refresh interrupted halfway leaves an index that reads as absent — one
  wasted rebuild — rather than one whose offsets address the previous
  document, and a refresh that fails over a working index serves the copy you
  have rather than taking the source away. Results carry an **exact** total,
  so paging is exact and deep.

  **No credential of any kind**: Thunderstore needs no key for search,
  metadata or downloads, so this is the first built-in whose auth is reported
  as "none" rather than as a login you have not done yet. Map a game to it by
  community slug (`lmm game edit --source thunderstore=lethal-company`).

  **Installing works too (#409):** `lmm install <Namespace-Name> --source
thunderstore`, with the package's `full_name` as its id. A Thunderstore
  version IS a file — there is no file list to pick from — so `lmm mod files`
  lists one entry per published version (newest first, none dropped),
  `--version` resolves an exact one and `lmm update rollback` reaches any of
  them. Downloads are plain public URLs with no token and no expiry, checked
  against the exact byte count Thunderstore publishes. Update checks cost
  nothing upstream at all: every package's newest version is already in the
  local index, so `lmm update` for a Thunderstore game is a lookup rather than
  a request per mod, and a package that has left the community is reported as
  unavailable rather than as an update you cannot apply.

  **The `BepInExPack` dependency most packages declare is routed to the loader
  precondition, not installed as a mod (#409).** It is the BepInEx loader: it
  lives in the game root and has to survive a profile switch, so installing it
  into a profile would tear it out from under every plugin at the next
  uninstall. Installing a package that needs it into a game with no BepInEx —
  no `loader:` block and none installed in its directory — is now refused
  **before the download**, with the same three setup steps #359 prints for an
  archive, plus the loader version the package asked for. On a game that has
  the loader the dependency is already satisfied and the install proceeds. Every other dependency resolves through the ordinary
  resolver.

  **`lmm game detect` knows six communities (#409):** Lethal Company, Valheim,
  Risk of Rain 2, R.E.P.O., Content Warning and For The King prefill
  `sources: {thunderstore: <community>}`, so a detected game needs no
  configuration. The slug is not derivable from a Steam app id, so it is
  curated data rather than a guess; add your own in
  `~/.config/lmm/steam-games.yaml`. All six are BepInEx games, so each also
  declares `loader: {kind: bepinex}` like the rest of the curated BepInEx
  set (#416) — which is a claim about the GAME, not about your copy of it:
  `lmm game show` still reports whether the loader is actually installed,
  and `lmm verify` still flags a declared loader that is missing. Valheim
  and For The King have a NexusMods page as well and keep it: a `sources:`
  map is a game's complete source set, so an entry with both spells
  `nexusmods:` out inside the map.

  The index as a _surface_ — `lmm source index`, `lmm search --refresh`, and
  the web UI's index row — is still to come. Until then the index keeps itself
  current on its own six-hour TTL, and `lmm update --refresh` forces it past
  that.

- **The known-games list is documented and checked (#406).**
  [docs/configuration.md](docs/configuration.md#steam-gamesyaml-optional)
  now spells out every field of a `steam-games.yaml` entry and how to
  contribute one to the built-in list — including the rule that a game
  whose mods live outside the install directory stays detect-only rather
  than getting a guessed path. A new build-time check reads the whole
  shipped list and fails on a malformed app id, a bad or duplicated slug, a
  `mod_path` that is absolute or climbs out of the install directory, a
  `deploy_mode` lmm cannot parse, or a source id nothing registers.

- **`lmm game detect` recognises seven more games (#406).** StarRupture,
  Windrose, Cubic Odyssey, The Blood of Dawnwalker, Halo: Campaign Evolved,
  For The King and LEGO Batman: Legacy of the Dark Knight complete the
  curation pass over the games detection already finds installed. Two of
  their neighbours stay detect-only on purpose and lmm will not pretend
  otherwise: The Elder Scrolls Online keeps add-ons in your Documents
  folder rather than under the install, so there is no install-relative mod
  path to prefill, and Satisfactory Modeler is a factory-planning tool
  rather than a moddable game.

- **`lmm game detect` recognises nine more NexusMods-modded games
  (#406).** Cyberpunk 2077, Valheim, 7 Days to Die, Grim Dawn, No Man's Sky,
  Satisfactory, Subnautica 2, The Planet Crafter and Tainted Grail: The Fall
  of Avalon are detected with their NexusMods game domain and the mod folder
  their community documents already filled in — a game-specific mods folder,
  an Unreal pak drop folder, or the game root, which is where both a
  Cyberpunk mod (its own `archive/`, `bin/` and `r6/` trees merge with the
  install's) and a BepInEx plugin (the loader's `BepInEx/` tree —
  `plugins/`, `patchers/`, `config/` — hangs off the install root) belong.
  Each entry in the shipped list carries the public source its facts were
  read from. Installing BepInEx itself is still yours to do; lmm does not
  manage loaders yet (#359).

- **`lmm game detect` recognises Human Host (#406).** The first of the
  curated known-games entries this release adds: the game is detected with
  its mod folder (the game root, where the BepInEx loader's own tree lives)
  and its Steam Workshop source id already filled in, so adding it is one
  keystroke instead of answering
  `lmm game add`'s prompts by hand. Space Engineers and Space Engineers 2
  stay detect-only — the first loads local mods from `%APPDATA%`, outside
  the install directory a known-games `mod_path` is relative to, and the
  second publishes no mod folder at all — but detection still prefills
  `steamworkshop` for both from their Workshop manifests.

- **`POST /api/v1/jobs` now answers `id`, matching the rest of the job API
  (#400).** Starting a job answered `{"job_id"}` while `GET /api/v1/jobs`
  and `GET /api/v1/jobs/{id}` answered `{"id"}` — the same entity under two
  names, one call apart. The start response now carries `id`; `job_id` is
  still emitted with the same value for anything already written against it,
  is documented as deprecated, and will be dropped in a later major version.
  (`job_id` on the event stream is unrelated and unchanged: there it names
  the job an event belongs to.)

- **Every web UI view names itself (#399).** The browser tab, your history
  and your window switcher used to say "lmm" for every screen; they now
  carry the view and the game/profile it is showing (for example
  `Mission Control — skyrim-se/default · lmm`), and a screen reader is told
  the new view's name on each navigation, which a single-page app otherwise
  does silently.

- **First-run Setup offers a Steam Workshop scan (#348).** The Setup page's
  **Adopt** section — where you land straight after first-run detect, asking
  "what do I already have?" — now shows a second card for a game mapped to
  the `steamworkshop` source: **Scan Steam Workshop…** reads what the Steam
  client has already downloaded and offers to track the items lmm doesn't
  know about yet. It is a pure local read; nothing is downloaded, moved or
  copied. Same plan preview and confirm step as **Add mods ▾ → Track Steam
  Workshop items…** — one flow, two entry points — and the card is offered
  only when the game actually maps that source.

- **Steam Workshop tracking (#345, part of #269).** lmm can now track the
  Steam Workshop items you are already subscribed to. It reads Steam's own
  bookkeeping across every Steam library on the machine, records each
  installed item, and checks it for updates through Valve's keyless
  metadata API — with no account, no API key and no `steamcmd`.
  `lmm game detect` maps a game whose Workshop manifest shows installed
  items to the new built-in `steamworkshop` source (`--no-workshop` opts
  out), `lmm import --workshop` records them — or, in `lmm serve`,
  **Add mods ▾ → Track Steam Workshop items…** — and the web UI's library,
  mod panel and full mod page render the same facts.
  lmm **never** moves, copies, downloads or deletes a Workshop item's
  files: the Steam client owns them where they sit. Such a mod is marked
  EXTERNAL — counted and listed everywhere, refused by deploy, enable,
  disable, update-apply, rollback and re-link, skipped by purge and by a
  profile switch, absent from conflict detection and from the reorder
  list, never stored in the originals store or brought back by a snapshot
  restore (which records it, leaves it exactly as Steam has it, and says so
  if Steam no longer does), and uninstalled by removing lmm's tracking
  only. See the README's
  Steam Workshop section for what that does and does not cover; searching
  the Workshop (needs a personal API key) lands in its own unit.

- **Steam Workshop search and collections (#346, part of #269).** Searching
  the Workshop is now supported, behind **your own** free Steam Web API key
  (<https://steamcommunity.com/dev/apikey>): `lmm auth login steamworkshop`
  stores it — encrypted at rest, like every other source's — or export
  `STEAM_WEB_API_KEY`, the name every other Steam tool already uses. The key
  is personal and confidential; lmm ships none, shares none, and says so at
  the prompt and beside the web UI's key field. Without one, a Workshop
  search reports that authentication is required rather than returning
  nothing, and every other Workshop feature keeps working keyless.
  `--category` and `--tag` are both sent as required tags (the Workshop has
  no category concept distinct from tags), and results are cached for five
  minutes.

  **A Workshop collection imports as a profile**, because a collection _is_
  a mod list: `lmm profile import --workshop-collection <id|url>`, with
  `--as` to name the result. It needs no API key. The profile RECORDS the
  collection's list: items you already track are marked as such, every
  other item is listed with what to do about it — subscribe in Steam, then
  run `lmm import --workshop` — and nothing is downloaded: the import
  records the list. A Workshop item is
  game-global, so such a profile is a record of what the collection
  contains rather than a set you switch on and off; a switch to it deploys
  nothing. `--json` emits one document carrying both halves,
  `core.WorkshopCollectionImportResult`: the `collection` (with each item's
  `tracked` / `note` / `url`) and the import's own `result`. In `lmm serve` the same input is in the Profiles modal, and
  pasting a collection link into the search box offers the import directly.

- **Download a Steam Workshop item so lmm manages it (#347, part of
  #269).** `lmm install steamworkshop:<file id>` — and the same Install
  action in `lmm serve` — now downloads a Workshop item into lmm's own
  cache and deploys it like any other mod. Nothing about it is special
  once the bytes are on disk: no `EXTERNAL` marker, and deploy, disable,
  update, uninstall, conflict detection and load order all work normally.
  A handful of old UGC-era items are still served at a plain URL, checked
  against the exact byte count Valve reports; everything else goes through
  **`steamcmd`, anonymously**, which lmm probes for at the moment you ask
  and never bundles, never installs for you, and names with an install
  link when it is missing. No Steam password, session or subscription
  management is involved at any point, and steamcmd runs pinned to lmm's
  own staging directory with an isolated `HOME` so it can neither find nor
  write to your real Steam library.
  Anonymous downloads are a **per-app opt-in** and cannot be detected in
  advance — a refused item still describes itself perfectly — so when a
  publisher has not opted in, lmm says so and names the route that does
  work: subscribe in the Steam client, then `lmm import --workshop` to
  track it in place. Downloads report progress as they run, from
  steamcmd's own output and from lmm's own 15-second heartbeat, so a
  multi-gigabyte item never sits silent.

- **Snapshots: `lmm snapshot create|list|restore|delete` (#350).** The last
  unchecked item on the README's roadmap since v1. A snapshot is a named
  point you can bring a game back to, and it is **metadata**: the profile
  (with its load order and locks), the installed versions and settings, and
  the deployed files with their checksums. The mod files are already in the
  cache, so a snapshot costs kilobytes — creating one does hash the deployed
  tree, which is the same work `lmm verify` does.

  The part lmm could not reconstruct any other way is now kept too. Whenever
  a deploy, or a profile override, would replace a file lmm did not put
  there — stock game content, or a file another tool left — the original is
  copied to `$XDG_DATA_HOME/lmm/snapshots/<game>/_originals/` **first, and
  once**: the first original wins, because the second write's "original" is
  lmm's own first write. lmm's own deployments are never stored (a symlink is
  not stock content, and a file the `deployed_files` table already
  attributes to a mod is reconstructible from the cache). A failed capture is
  a warning, never a refusal — a backup that blocks the operation it is
  protecting is worse than no backup — but it is a warning you actually
  SEE: it is printed on stderr and carried on the operation's result, at
  any `--log-level`, because the moment lmm cannot preserve an
  irreplaceable file is not one to find out about at the restore that
  cannot put it back.

  The store is `_originals/` rather than `originals/` for a reason worth
  knowing: a snapshot name becomes a file name in the directory above it,
  and a snapshot may not start with `_`, so nothing you can type reaches
  the one thing lmm cannot re-download. Names use letters, digits, `.`,
  `_` and `-`.

  **An uninstall, purge, update, rollback, convergence or rolled-back
  install now puts the original BACK** at the moment it removes the file
  that replaced it — including an `lmm update` (or `lmm update rollback`)
  that drops a file the other version no longer ships. That is what "undo
  what lmm did" has to mean: before this, removing a mod left a hole where
  stock content had been, and the only way to get it back was
  `snapshot restore` — a whole-state operation nobody wants for one mod.
  `snapshot restore` remains the whole-state path. The manifest row
  survives until the bytes are actually back in place, so a restore that
  fails leaves both the row and the stored copy where a later
  `snapshot restore` can still find them, and the failure itself is on
  stderr and on the removal's own result.

  **Automatic snapshots are pruned.** `auto_snapshot_keep` (default 10, `0`
  for unlimited) bounds how many a game keeps: an opt-in that grows a
  directory for as long as it is on is a slow leak, and the point of the
  automatic ones is not having to think about them. Only automatic
  snapshots are ever pruned, and the originals store is never touched by
  one.

  A stored original records its file **mode** and comes back with it, so a
  stock launcher script or shipped binary is executable again rather than
  `rw-r--r--` (`core.OriginalFile` gains an additive `mode`).

  `lmm snapshot restore` is five stages in order: undeploy what is there,
  put every stored original back (checksum-verified — a stored copy that no
  longer matches is refused rather than written), write the recorded profile
  and make it the active one, install the mods it lists at their recorded
  versions, and deploy the ones the snapshot recorded as enabled —
  downgrades included, re-downloading anything the cache no longer has. A
  mod that was DISABLED when the snapshot was taken comes back disabled,
  with none of its files on disk. A
  version the source can no longer serve is a **refusal named in the
  preview, before anything is touched**; it is never a quiet partial
  restore, and a restore that fails partway reports how far it got. A
  snapshot of the CURRENT state is taken first, so a restore is itself
  reversible (`--no-safety-snapshot` to skip that).

  A restore puts back **which profile was active**, too. The listing is
  per game rather than per profile — the snapshot you want back is often
  the one you took before switching away — so restoring a snapshot taken
  under another profile undeploys the profile that is active now and makes
  the snapshot's own the active one again, rather than deploying one
  profile's mods on top of another's. The preview and the web UI's confirm
  dialog both say so first, and the safety snapshot records the profile you
  were on.

  `--dry-run` prints the whole plan and changes nothing. `--json` on each
  subcommand emits `core.SnapshotResult` / `core.SnapshotListing` /
  `core.SnapshotRestoreResult` (or `core.SnapshotRestorePlan` under
  `--dry-run`) / `core.SnapshotDeleteResult`. `auto_snapshot: true` in
  `config.yaml` records one before every deploy, profile switch and update —
  **off by default**, because hashing a large deployed tree on every deploy
  is a real cost.

  In the web UI, Mission Control gains a **Snapshots** card below the
  library. Unlike an attention card it renders whether or not it has
  anything to show, because its value is knowing the safety net is there:
  it lists the snapshots newest first, **Snapshot now** records one with no
  name to type, **Restore…** goes through the same confirm-plan modal every
  other mutation uses (with the refusals up front), and **Delete** confirms
  in place on the row and says what it keeps. Over the wire:
  `GET`/`POST /api/v1/snapshots`, `DELETE /api/v1/snapshots/{name}`, and the
  `snapshot_restore` plan kind.

- **`lmm init` — a guided first run (#351).** The web UI has had a setup
  wizard since v2; the CLI had every piece of it and no path through them, so
  a new user had to discover the order from the README. `lmm init` is that
  path: scan Steam for moddable games and add the ones you pick (paths and
  sources filled in from the install), set a default game, sign in to each
  mod source your games actually use with that source's own instructions,
  and scan the game's mod directory for mods already there.

  Every step is skippable, and a skip says how to run that step later rather
  than reading as a failure. **Re-running it is safe and does the sensible
  thing**: a configured game is marked and not added again, an authenticated
  source is not asked for a key, and a default game already set is left
  alone — so it doubles as "add the game I just installed". Nothing new
  happens in `cmd/lmm` beyond the sequencing and the prompts: every step
  calls the same core flow `lmm game detect`, `lmm game set-default`,
  `lmm auth login` and `lmm import` call. Under `--json`, or with nothing to
  read from, it refuses with `ErrInteractiveOnly` and prints the equivalent
  commands — a script wants those, not a wizard. The README's Quick Start now
  leads with it.

- **Install from an Arch `PKGBUILD`, or from a `.deb`/`.rpm`/`.apk` (#352,
  #549).** The release pipeline produced tarballs only, which is the one
  channel that asks you to place a binary by hand and leaves the man pages
  unreachable by `man`. Every release now attaches a `PKGBUILD` for
  `lmm-bin` (`makepkg -si` in a directory holding it), plus `.deb`, `.rpm`
  and `.apk` packages for `amd64` and `arm64`. All
  of them install `/usr/bin/lmm`, the full set of man pages under
  `/usr/share/man/man1`, bash/zsh/fish completions at their standard paths,
  and the README, CHANGELOG and LICENSE under `/usr/share/doc/lmm`. `p7zip`
  is recommended, never required — `.zip` extraction is native Go, and only
  `.7z`/`.rar` mods shell out. The same `PKGBUILD` is ready to publish
  to the AUR as `lmm-bin`, but AUR registration is closed for now; until
  the deploy key exists the AUR push is skipped cleanly, so turning it on
  later needs no pipeline change (#549).

- **Custom `api` sources can resolve dependencies (#122).** They reported no
  dependency capability unconditionally, because the definition had no way
  to express "ask the API what this mod needs". Declaring
  `endpoints.dependencies` (a `path` plus the `list` dot-path) and
  `mappings.dependency` (`mod_id`, plus optional `source_id` and `version`)
  turns it on, and core's existing dependency resolver reads it like any
  other source's. An entry with no mapped `source_id` refers to a mod in the
  same source, which is what a self-contained catalogue wants. A definition
  that declares neither is unchanged — still an honest capability gap.

- **Custom `api` sources can validate their API key live (#121).** Their
  keys were stored unvalidated — "validated on first use" — because a YAML
  definition had no way to say what a valid key looks like. It does now: an
  `auth.validate` block declares a probe (`method`, `path`, an optional
  exact `status`, and an optional JSON `field` that must be present), and a
  source that declares one is checked live by `lmm auth login` and the web
  UI's authentication screen, exactly as NexusMods and CurseForge are. A
  rejection (`401`/`403`) is reported as a bad key; anything else is
  reported as "could not check", which is not the same thing, and a
  rejection body is never quoted back. A definition **without** the block
  behaves exactly as before. Malformed probes fail definition validation
  (`auth.validate.path is required`, an unsupported method, an impossible
  status, or a `validate` block on a `manifest` source, which has no base
  URL to hang a probe path off).

- **CurseForge mods show a real description again (#246).** #235 stopped
  aliasing `Summary` into `Description` — honest, but it left every
  CurseForge mod's detail view with an empty Description, because the mod
  document has no full-description field. Sources can now implement the new
  optional `source.DescriptionFetcher` capability, and CurseForge does, via
  `GET /v1/mods/{modId}/description`. Only `lmm mod show` /
  `GET /api/v1/mods/{source}/{id}` consume it — never search, never an
  update check, either of which would pay a round trip per row — and only
  for a mod whose description is otherwise empty. As everywhere else, the
  raw source markup is what reaches `--json`, and the terminal runs it
  through the existing display cleaner. A failed description fetch leaves
  the field empty and logs a warning rather than failing the detail.

- **`lmm serve` Demo 3 polish: a reorder drag ghost, "Add mods ▾", and an
  omnibar clear control (#338, #339, #340).** Three owner-named follow-ups
  from the `webui` sign-off demo. The reorder modal's drag now renders a
  ghost that follows the pointer plus a dashed drop-target outline, since
  its plain-mouse-event drag (deliberate, for chromedp/keyboard parity) has
  no native browser drag image; keyboard reordering is unchanged (#338).
  Mission Control's library — both the populated toolbar and the
  empty-library state, sharing one component — gained an **Add mods ▾**
  control with Search sources… (focuses the omnibar), Import an archive…
  and Adopt untracked mods…, all landing on existing flows rather than new
  ones (#339). The omnibar gained a ✕ control (and an Esc binding) that
  clears the query, drops any "From sources" fan-out and restores the plain
  "Library (n)" heading without losing focus (#340).

- **Add a game you already have installed (#206).** Steam detection used to
  keep only the games in lmm's embedded known-games list (13 entries), so
  every other installed game had to be typed in by hand, twice — name,
  install path, mod path, source. It can now return EVERY installed app as
  a candidate: the curated ones exactly as before, the rest carrying the
  Steam manifest's name, its install path and a slug derived from that
  name, with no sources and an empty mod path (nothing on disk says where
  an uncurated game keeps its mods, so detection does not pretend to know).
  Steam's own tools — the redistributables, the Proton releases, the Linux
  runtimes — are filtered out by a small deny-list, so the list stays a
  list of games.

  `lmm game detect --include-unknown` lists those in their own section, each
  with the Steam app id that names it.
  `lmm game add --from-detected <app-id>` prefills the whole add from it:
  the display name, install path, local game id and mod path
  (`<install>/mods` when the game is uncurated), plus the curated source map
  when there is one — so a known installed game is added by app id alone.
  Every existing flag still wins field by field, and for a game with no
  curated source, `--source`
  alone searches that source's catalog by the game's own name (`--pick`
  chooses; a single entry whose name is exactly the game's name is taken
  automatically). The whole flow is non-interactive and works under
  `--json`, where `lmm game detect --include-unknown` with no selection
  flag emits the detect LISTING document (a plain `--json` scan never
  carries those rows at all — pass the flag to see them, as on a terminal).
  If a plain scan finds no known games but this machine has other installed
  Steam games with no known-games entry, it says how many and names
  `--include-unknown`, instead of reporting nothing found. `--all`/
  `--select` under `--json` in that same situation - nothing selectable, so
  nothing to add - carries a warning saying so instead of a silent
  `{"saved":[],...}`.

  On the web side, `GET /api/v1/games/detect?all=1` returns the same
  listing widened with those rows (no `known` member at all — absent means
  not in the known-games list, a curated row carries `"known": true` — and
  `index: 0`), and `POST /api/v1/games` takes an optional
  `from_steam_app_id` that applies exactly the same prefill, so the web UI
  derives no slug, mod path or source map of its own. Naming an unknown row
  in `POST /api/v1/games/detect` is a 400 pointing at that member.
  `domain.DetectedGame` gains an additive `known` flag.

  The web UI's Setup → Games "Detect games" (and the first-run flow it
  shares) scans wide too: a curated row is badged **Known** and still adds
  by ticking its checkbox, and an uncurated one is shown beside it - never
  hidden - with an **Add with details…** action in place of a checkbox (it
  has no scan index to select with). That opens the manual add form
  pre-filled from the scan for display - name, a read-only install path,
  the mod path shown as `<install path>/mods` in the field's placeholder
  and editable, the Advanced section's game id - then choosing a source
  auto-searches its catalog by the detected game's own name and highlights
  a single exact-name match without submitting anything (a click stands in
  for the CLI's own non-interactive auto-pick). The manual add form also
  gained its own **Pick an installed game…** control - the identical picker
  and prefill, reachable without going through the detect list first.
  Either path submits `from_steam_app_id` plus only the fields actually
  edited, so the browser derives no slug, mod path or source map of its
  own; a scan that has gone stale by submit time (the game was uninstalled
  in between) names itself and offers a **Rescan** instead of a dead end.

- **`lmm game edit` — change a configured game's sources (#326).** Which
  mod sources a game maps could only ever be set when the game was created,
  so a custom source added later (`lmm source add`, or the web UI's Setup →
  Custom sources editor) could not be attached to an existing game without
  hand-editing `games.yaml`. `lmm game edit <game-id>` takes a repeatable
  `--source <id>=<identifier>`, which adds or replaces one mapping, and a
  repeatable `--remove-source <id>`, which drops one; removals apply first
  (so one run can re-point an id), and the identifier may be empty for a
  source that needs none. `--json` prints the same `core.GameListEntry` row `lmm game list`
  does. The web twin is `PUT /api/v1/games/{id}` — a new capability on
  **both** sides, which is why the web UI's first-run flow used to dead-end
  for a directory-source user.

- **The last four CLI commands reach `lmm serve` (#326).** `purge`,
  `profile sync` and `mod edit` join the plan-kind table as `purge`,
  `profile_sync` and `mod_relink` — each the same Plan → confirm → job flow
  every other mutation uses, over core's existing pairs — and `mod convert`
  (the pak-conversion toggle for a compile-mode game) becomes
  `POST /api/v1/mods/{source}/{id}/convert`, a single-step write beside
  lock/unlock/update-policy. Two flags gained the wire options they were
  missing: `GET /api/v1/search` takes a repeatable `?tag=`
  (`lmm search --tag`), and the `install` plan takes `no_deps`
  (`lmm install --no-deps`), whose four-field clearing now lives in core as
  `InstallPlan.SkipDependencies` so both frontends mean the same thing by
  it.

- **`lmm serve` — a local web UI that can do everything the CLI can
  (epic #326).** `lmm serve` starts a single-page application on
  `127.0.0.1:7420` (`--addr` to change it, `--no-open` to skip opening a
  browser). There is nothing to install: the whole UI is vendored
  Preact + htm served from the binary itself, so `go build` remains the
  entire build — no Node, no npm, no bundler, and no CDN a browser has to
  reach.

  The game and profile live in the URL (`/g/{game}/{profile}`), so the
  screen can never be acting on a different game than the one it is
  showing. **Mission Control** is home: attention cards that act in place —
  Updates (tick rows, drop any at the confirm step, apply the rest as one
  batch), Health (per-finding Repair, "Repair all", when it last verified,
  and the engine's own sentence when a finding is not fixable), Conflicts
  (each naming the contenders and the winning rule, with "Resolve…"
  opening the reorder modal scrolled to that file), and Profile ("n mods in
  this profile are not installed" → `lmm profile apply`) — over the library
  table: enabled toggle, versions with their update target, badges, load
  order, per-row actions, filter/sort, and a multi-select batch bar. The
  columns widen with the display (author and install date at 1440px, source
  and link method at 1920px).

  Clicking a row opens a **slide-over** — lock and update policy editable in
  place, the mod's own findings and conflicts, a changelog preview,
  Update/Enable/Disable/Uninstall, and ←/→ to step through the list —
  and "More info →" opens the **full mod page**: description, complete
  changelog, files table, versions table with per-version install/rollback,
  dependencies, and that mod's own job history. The **omnibar** narrows the
  library as you type and fans the same text out to the game's sources on
  Enter, appending installable results in place; a **search page** is the
  escape hatch, with badges, download counts, summaries, filters, sort and
  server-side pagination.

  Every mutation goes the same way, and it is the CLI's own way: the plan is
  computed and shown first — the exact mods, files, hooks and paths
  `--dry-run` would print — and confirming runs it as a background job, at
  which point **the control you clicked becomes that job's progress** and
  its outcome resurfaces in the same place. A top-bar activity tray collects
  every job of the session (running with live phase text, queued, failed
  with its next step inline, recently finished), each expanding to its own
  phase-by-phase event stream; a completion whose control is no longer on
  screen arrives as a toast instead. Jobs run under the server's own
  context, so closing the tab never interrupts one. Every plan kind the CLI
  has is wired: deploy, install, uninstall, update batches, rollback,
  profile switch, profile apply, profile sync, profile import, purge,
  archive import, adopt, mod re-link and verify repair — plus enable/disable
  and mod lock/update-policy/pak-conversion, the single-step writes with
  nothing to preview. Each confirm step carries that command's own flags in
  an **Advanced** section (`--show-archived`, `--no-deps`, `--keep-cache`,
  `deploy <mod-id>`/`--method`/`--purge`, `--force`, `--no-hooks`); the ones
  that change what the plan SAYS re-compute it, so the preview always
  describes the mutation Confirm submits.
  **Modals**: confirm-plan (one framework, one renderer per kind), reorder
  (drag or keyboard, with a live "current vs proposed winner" preview per
  contested path), profiles (create/rename/delete/set-default/export/import,
  plus per-profile Sync… and Purge…), and a batch uninstall. Purge is the
  one mutation that asks for more than a click: its Confirm stays disabled
  until the profile's own name is typed back.

  **The admin surface is in the UI too** — the reason this is full
  bidirectional parity rather than a read-mostly dashboard. A `/setup` page
  carries Games (the configured table with its sources and a per-row
  "Edit sources…" editor, Steam detection, manual add, set/clear default),
  Authentication (per-source status, log in/out, the environment variable
  named beside the field, orphaned-token removal, and an honest
  "restart required" when a live re-key could not take effect),
  Custom sources (a line-numbered YAML editor with validate-then-save, an
  optional live probe, delete, download), Archive import (upload, optional
  source/mod-id link, confirm, conflict/Overwrite) and Adopt (scan, preview,
  confirm). With no games configured yet, `/` is the first-run flow, sharing
  its detect/add components with the Games section so the two cannot drift —
  and the custom-source editor with it, because a game can only be added
  against a source that already exists and nothing about defining one is
  game-scoped.

  It is built on `/api/v1`, whose responses are the same documents
  `lmm <cmd> --json` prints, with the CLI's own `{"error", "details"}`
  envelope on failure. Reads:
  `/api/v1/{status,mods,mods/{source}/{id},mods/{source}/{id}/{files,versions},search,updates,profiles,profiles/{name}/export,health,conflicts,games,sources,auth}`.
  Mutations: `POST /api/v1/plans/{kind}` computes a plan and returns a
  single-use `plan_id`, `POST /api/v1/jobs` redeems it and runs the Apply as
  a job, `GET /api/v1/jobs/{id}` reports its state and result, and two SSE
  streams carry progress — `GET /api/v1/jobs/{id}/events` for one job
  (replaying what it has already emitted, so a page opened mid-operation
  sees the whole run) and `GET /api/v1/events` multiplexing every job's
  lifecycle for the session. The single-step writes answer synchronously
  with the document their CLI twin prints: enable/disable, mod lock/unlock/
  update-policy, profile create/delete/rename/set-default/reorder, game
  add/detect/set-default, source save/delete/validate, and auth login/logout.
  Several core documents gained additive fields for it, all of which
  `--json` now carries too: `core.SearchReport`'s `page`/`page_size`/
  `has_more`, `core.InstallPlan`'s `file_pool`, `core.VerifyFinding`'s
  `fixable`, and `core.DeployPlanMod`'s per-mod version; and one new
  read-only core query, `GetProfileConflictsForOrder`, answers "which mod
  wins each contested path under THIS order" so the reorder preview and the
  commit share one winner rule.

  The UI follows the system's light/dark preference with a persisted
  override, both palettes meeting WCAG AA contrast; every control is
  reachable and operable by keyboard (`?` opens a shortcuts help listing
  every binding), every route renders exactly one `<h1>` and its sections
  are real headings (ratcheted, so heading navigation keeps working),
  dialogs contain focus and give it back, and `prefers-reduced-motion`
  disables every animation. The activity bell and the keyboard help are on
  every route, not only home. Desktop only (1080p and up) and localhost
  only, by design — there is no remote access, no authentication, and no
  mobile layout.

  Two correctness fixes worth naming, both found by driving the finished
  build. A re-hydration started under the profile you were leaving could
  land after the one for the profile you moved to and repaint Mission
  Control with the wrong profile's mods, health and conflicts — the
  wrong-context bug class the path-based routing exists to prevent,
  re-entering through the store instead of the URL; every route-scoped write
  now passes a monotonic fence. And an install started from the omnibar
  reported its outcome inline **and** raised a toast saying the same thing,
  because the code deciding "is the control on screen?" had itself just
  taken the control off screen; the answer is now snapshotted before
  anything can move. A finished job also hands its control back after a few
  seconds when it SUCCEEDED (failures stay pinned — they carry the next
  step), so the top bar's Deploy is never held hostage by a success
  message.

  This replaces the page-per-command web UI of epic #276 (#319/#320/#321/
  #322/#323), which converted the TUI too literally — six pages mapped to
  CLI verbs, context re-established on every one of them, actions far from
  the data they act on — and which never shipped in a release. The six old
  page URLs permanently redirect into the new scheme, and the `?sync=1`
  no-JavaScript form fallback is gone with the forms: the CLI is the
  fallback. It also closes epic #276's carried TUI intents — per-item update
  selection (#74), install version/file selection (#225), uninstall options
  (#226), full mod-detail prose (#232, #86), live deploy progress (#257) and
  mod changelog (#87) — and, unlike that epic, leaves nothing CLI-only that
  a browser could meaningfully express. What stays in the terminal is
  terminal-native: `profile reorder -i` (the web reorders by dragging the
  same load order), `gen-man`, `completion` and `help` (roff, shell scripts
  and command-tree text), `serve` itself, `--json` (the web UI _is_ the JSON
  consumer, and `/api/v1` returns the identical documents), and the
  persistent process/output flags `--config`, `--data`, `--verbose`,
  `--no-color` and `--log-level`, which configure the process rather than
  the mutation. Nothing is web-only either: every browser affordance is a
  rendering of a CLI-reachable capability. The full ledger — re-derived
  command by command — is in the design doc's Scope section.
  (#327, #328, #329, #330, #331, #332, #333, #334, epic #326)

- **`lmm serve`'s CSP pins `base-uri` and `form-action` (#326).** Neither
  is covered by `default-src`, so without them an injected `<base href>`
  could re-point the shell's relative module URLs and an injected form could
  post the page's CSRF token off-origin. Defence in depth — every DOM write
  goes through Preact and both unsafe-write ratchets are green — at one
  directive each.

- **`lmm profile reorder -i` — an interactive load-order picker (#254).**
  Setting a load order used to mean naming every mod ID positionally, which
  in practice meant running the command once to print the table, copying the
  IDs out by hand, and retyping them all. `-i`/`--interactive` prints the
  same numbered table and takes the POSITIONS instead: `1,3,2`, or `2-5,1`
  to move a block (or push one entry to the end of a long list). Positions
  you leave out keep their current relative order at the end — the same rule
  the positional-argument form already follows. Enter keeps the order as it
  stands, `q` cancels, and duplicate or out-of-range positions are rejected
  with a re-prompt rather than silently corrected. A bare
  `lmm profile reorder` still prints the load order and nothing else, and
  the existing `lmm profile reorder <id> <id> …` form is unchanged; `-i`
  under `--json` is refused with `core.ErrInteractiveOnly` (`--json` never
  reads stdin).

- **A batch update flow in core, shared by the CLI and the web UI (#324).**
  `Service.PlanUpdateBatch`/`ApplyUpdateBatch` own what `lmm update --all`
  and the web UI's per-item update selection each used to decide for
  themselves: the order items apply in, the single freshness window for the
  whole batch, what a per-item failure does to the rest (nothing — the
  remaining rows still get their update, and the failures are named), and
  how a locked ref is refused. The two frontends previously disagreed about
  that last one; both now follow the #97 rule, reporting a locked mod as
  _skipped_, with the engine's own refusal sentence, rather than as a
  failure. `lmm update --all --json` emits the new
  `core.UpdateBatchResult`.

- **`lmm verify` reports when it ran and why a finding is not fixable
  (#334).** `core.VerifyResult` gains `checked_at` (UTC, additive), so a
  surface rendering a stored result can say "last verified …" from the
  document; `core.VerifyFinding` gains `fixable_reason` (additive), the
  engine's own reason a row will not be repaired — a local source with
  nothing to re-download from, a locked ref whose version `--fix` will not
  rewrite, a conversion only a reinstall retries. Both reach
  `lmm verify --json` and `GET /api/v1/health` unchanged in every other
  respect; the web UI's Health card renders the engine's sentence instead
  of the guess it used to make client-side.

- **`app.AuthStatusReport` gains `restart_required` (#334).** A credential
  saved or removed through `lmm serve` takes effect on the running server
  immediately — but when that live swap cannot complete (the source cannot
  be rebuilt, or the mutation gate does not come free in time), the key is
  stored and the process keeps using the old one until restarted. The
  response now says so, instead of reporting "authenticated" and leaving
  the miss to a server-side log line.

- **Non-interactive `lmm game add` and `lmm auth login` (#307), and the
  `lmm serve` Setup surface's backend (#333).** Every prompt those two
  commands had gained a flag, so both now run with no terminal and under
  `--json`: `game add` takes `--source`, `--id`, `--name`, `--path`,
  `--mod-path`, and `--query`/`--pick` to search a source's game catalog
  (without `--pick` it just prints the matches, so a caller searches first
  and picks second); `auth login` takes `--key-from-env` (the source's own
  environment variable) and `--key-stdin` (one line, no prompt). A flag
  always wins and only the unanswered values are prompted for, so the
  flagless walk-through is unchanged - but the decisions inside it moved
  into core (`SearchGameCatalog`, `AddGame`, `GameDetectListing`,
  `SelectDetectedGames`), which is what lets `lmm serve` do the same things
  the same way rather than growing a second implementation.
  `game add --json` prints `core.GameListEntry` (the row
  `game list --json` already prints) or `core.GameCatalogReport`;
  `auth login --json` prints
  `app.AuthStatusReport` (the document `auth status --json` already
  prints).

  On the web side that becomes eight additive routes, all answering those
  same frozen documents: `GET/POST /api/v1/games`,
  `GET /api/v1/games/catalog`, `GET/POST /api/v1/games/detect`, and
  `GET /api/v1/auth` with `POST`/`DELETE /api/v1/auth/{source}`. An add
  answers 400 with a `{"field","value","reason"}` payload naming the input
  at fault and 409 when the game id is taken; a detect apply re-runs the
  scan itself and applies only the rows the request names, so the paths
  written to games.yaml always come from the machine. An API key is
  validated live where the source supports it and is never stored if that
  check refuses it (400) or could not be performed at all (502), and never
  reaches a log line, an error message, or a response - only its masked
  form does. A key stored or removed through the web UI takes effect
  immediately: the affected source is rebuilt with the newly resolved
  credential (the same env-var-then-stored-token precedence startup uses)
  and swapped into the running registry under core's mutation gate, so the
  next search or install uses it with no restart. Re-keying the live source
  object in place was never an option - sources set their key through an
  unsynchronised field write - which is why `source.Registry` gains
  `Unregister`/`Replace` and `core.Service` gains gated wrappers for them.
  The swap is best-effort: it waits a few seconds for any in-flight
  mutation, and if it cannot get in the key is still stored (and picked up
  at the next start), which is what the response already reports.
  `GET /api/v1/games/catalog` also splits 401 out of what used to be one
  502, so a search refused for want of a credential can be answered with
  "authenticate this source first" rather than a generic upstream error.

  The Setup surface's remaining half lands with it: the CUSTOM-SOURCE
  EDITOR, ARCHIVE IMPORT and ADOPT.

  Five source routes - `GET /api/v1/sources` (the `lmm source list --json`
  document: the full registry plus every definition that failed to load or
  construct), `GET /api/v1/sources/{id}/definition` (a user-defined
  source's raw YAML as `text/yaml`, comments intact),
  `POST /api/v1/sources/validate` (a draft that has no file yet, with
  `--probe`'s live smoke test), and `PUT`/`DELETE /api/v1/sources/{id}`,
  both answering the source list re-read. A save writes the file
  atomically and REGISTERS the source on the running server; the path id
  must equal the document's id, a built-in id is 409, and a delete is
  refused with 409 while any configured game still maps the source, naming
  those games (`core.SourceInUseError`). All of it lives in `internal/app`,
  so `lmm source add <file>` and `lmm source remove <id>` - new, and the
  CLI's answer to "edit the YAML yourself" - enforce exactly the same
  rules.

  Archive import travels as an upload, because `lmm import <archive>` takes
  a path and a browser cannot hand a server one (and a server must not
  accept one from a browser): `POST /api/v1/uploads` streams one
  multipart file part into the same staging directory downloads already
  use, capped at 2 GiB, accepted only for an extension the extractor
  handles, and answers with an opaque `{"upload_id","filename","size"}`
  handle that is never a path. Uploads expire after 30 minutes,
  `DELETE /api/v1/uploads/{id}` cancels one, a successful import reclaims
  it and a failed one keeps it for the retry. The `import_archive` plan
  kind then previews it as `core.ImportArchivePlan` and applies it with
  `{"accept_conflicts","force","skip_hooks"}` - `accept_conflicts` being
  the Overwrite answer (`ImportArchiveOptions.AcceptConflicts`), which is a
  different question from `force`.

  `adopt` is `lmm import`'s scan mode as a plan kind, previewing
  `core.AdoptPlan` (the whole local scan, one match entry per untracked
  mod, the duplicate list) with no options on the apply: previewing without
  confirming IS the dry run. Because a browser decides between the plan and
  the job, its job runs the metadata backfill and the adoption together and
  reports both in one document - `core.AdoptResult` gains an additive,
  omitzero `backfilled` member for the count, which no core method sets
  (composing the two applies in core would be the convenience wrapper v2
  Phase 3 forbids).

  Two deliberate behaviour changes come with the shared core path: a game's
  install path must now EXIST (a typo used to save silently and fail at the
  first deploy), and `game add` refuses an id that is already configured
  instead of overwriting it - `lmm game detect`'s repair path remains the
  sanctioned way to overwrite. `core.ErrInteractiveOnly` narrows to match:
  it no longer means "this command has no `--json` form" but "this VALUE
  was supplied by neither a flag nor a prompt", and names the flag that
  answers it. (#307, #333, epic #326)

- **`lmm profile rename <old> <new>`.** Renames a profile and everything
  that names it: the profile file, its mods and load order, its hooks and
  config overrides, its default-profile status, and every database row keyed
  by profile (install records, their file rows, and the deployed-file
  ownership map) - moved as one completion chain, so a cancelled rename
  never leaves the config directory and the database disagreeing. Nothing is
  re-downloaded and nothing already deployed changes. Renaming onto a name
  another profile holds is refused. `--json` prints `core.ProfileResult`.
  (#332)

- `mod show` displays a mod's changelog when its source can supply one
  (`--json`: `changelog`, additive) - NexusMods now implements the new
  `source.ChangelogProvider` optional capability via its files endpoint's
  changelog field; a source without it, or a failed live fetch, simply
  omits the section rather than failing the command (#87).

- **A mod your profile lists switched off but never downloaded is no
  longer invisible (#440).** An imported profile on a fresh machine lists
  such mods without installing them; `lmm list` now names them under its
  table (and `--json` carries them as `disabled_not_installed`), and the web
  UI's library and Profile card show each one as off and not downloaded,
  with **Install…** to download it and switch it on. The Profile card no
  longer counts them as mods **Apply profile** would install.

- **The web UI edits a game's mod path and flags one that needs repair
  (#460).** Setup → Games gains **Edit mod path…**: a rejected value is
  marked on the field, and a move refused because files are still deployed
  under the old directory lists the steps that clear it, in order. A game
  whose mod path lmm deployed into has gone now shows a warning with **Set
  mod path…** on Mission Control, in the Health card, the Games table, the
  loader panel and the game chooser; Steam detection marks it **needs
  repair** instead of "already configured". The Health card also says how
  many mods it checked, how many are Steam Workshop items checked only for
  presence, and how many have nothing recorded to compare.

- **Mod descriptions show their formatting in the web UI (#419).** The full
  mod page now renders a NexusMods description's BBCode (`[b]`, `[url=…]`,
  `[list]`, `[quote]`, `[code]`, …) and a Markdown description's headings,
  emphasis, links, lists, quotes and code blocks as formatted text, where
  it used to show the raw brackets and asterisks. It is safe by
  construction: the description is parsed into a fixed set of page
  elements, never inserted as markup; links open in a new tab, say so, and
  must be `http`/`https` (anything else stays literal text); an image
  becomes a link to the image rather than something the page loads; and a
  description's own sizes, colours and fonts are ignored. Markup lmm does
  not recognise stays as text, as does markup nested more than 32 levels
  deep, and a description over 256 KB is shown as plain text with a note
  saying so, so a hostile description cannot stall or break the page.
  `lmm mod show` is unchanged.

- `--log-level` (off|error|warn|info|debug) writes diagnostics to stderr; default off. (#281)
- `lmm deploy --dry-run` prints what a deploy would do — the mods it would touch in load order,
  the files each would link (and any stale ones it would remove), what a `--purge` pass would
  remove first, the merged-artifact readout on a compile game, and the hooks that would run —
  without changing anything. `--verbose` adds the per-file detail. (#293)
- `lmm uninstall --dry-run` prints what an uninstall would do — which mod the ID resolves to
  (with its source, so a bare ID's first-match rule is visible), how many files would leave the
  game directory, what happens to the cache, and the hooks that would run — without changing
  anything. `--verbose` lists the files. On a compile-mode game it also states what would happen
  to the profile's merged artifact — resynced, or removed once the last merge source goes — and
  says nothing at all when the uninstall would leave the artifact exactly as it is. (#293, #304)
- `lmm purge --dry-run` prints what a purge would do — the mods it would undeploy, what happens
  to their records, and the hooks that would run — without changing anything and without
  prompting. On a compile-mode game with a merged artifact deployed it also states that the
  artifact would be removed too; with nothing merged yet there is nothing to remove and the line
  is absent. (#293, #304)
- `lmm profile switch` and `lmm profile sync` gain `-y`/`--yes` to skip their confirmation
  prompt; `lmm profile import` gains `-y`/`--yes` to answer its "Download and install mods?"
  prompt without a stdin read. `lmm game detect` gains `--all` (select every not-yet-configured
  detected game — the same set the interactive "all" answer selects) and `--select <indices>`
  (the same 1-based indices the prompt accepts, including an already-configured game's index for
  a repair); the two are mutually exclusive and both skip the prompt entirely. As a side effect of
  the same prompt-reading change, `lmm game detect` on a closed/EOF stdin (no `--all`/`--select`)
  now reads that as an empty answer and prints `No games added.` exiting `0`, instead of
  `Error: reading input: EOF` exiting `1`; every other prompting command's EOF behaviour is
  unchanged. (#303)
- **`--json` on every mutating command.** `install`, `import` (archive and scan), `deploy`,
  `uninstall`, `purge`, `profile apply/switch/sync/import/create/delete/reorder`,
  `mod enable/disable/lock/unlock/set-update/convert/edit` and
  `game detect/set-default/clear-default` now emit their core result document; with `--dry-run`
  they emit the plan document instead of its rendering. Progress and per-mod status lines are
  suppressed under `--json`, so stdout holds exactly one document and stderr stays empty apart
  from `--log-level` diagnostics. Two new core documents back this: `core.ProfileResult`
  (`{profile}`) for the profile-management commands and `core.SettingsResult` (`{default_game}`)
  for `game set-default`/`clear-default`. `--json` never prompts: a confirmation with no deciding
  flag fails before mutating anything with the error envelope, and an `install --json` or
  `import <archive> --json` blocked by file conflicts reports them as `details.conflicts` (pass
  `--force` to accept). `lmm mod files` honours `--json` too, emitting `core.ModFilesReport`.
  `install`'s `files_deployed` (and plain-text `Files deployed: N`) now counts the cache entry's
  files once instead of accumulating a per-archive count, which previously over-counted mods
  installed from two or more extracted archives (e.g. 3 → 2). (#303)
- `lmm profile apply`, `lmm profile switch` and `lmm profile sync` gain `--dry-run`: they print
  the same plan preview the live run shows, under a `<Verb> plan for profile "<name>" (dry run)`
  header, and change nothing — including the profile-creating and default-switching writes a
  no-changes run would otherwise still perform. (#303)
- **`--json` on the five remaining commands.** `profile list`, `auth status`, `profile export`,
  `source validate` and `game show-default` now honour `--json` too, closing the last gap left by
  #303: `lmm profile list` emits `core.ProfileListing`; `lmm auth status` emits
  `app.AuthStatusReport`; `lmm profile export` emits `domain.ExportedProfile` (the plain path keeps
  writing the YAML document, unchanged); `lmm source validate` emits `app.SourceValidationReport`,
  with an invalid definition (or a failed `--probe`) still exiting non-zero under an error envelope
  whose `details` carries the report; `lmm game show-default` emits `core.DefaultGame` (see Ruling
  17, above, for its plain-text stream move). (#309)

### Changed

- **Setup → Games edits a game in one panel with one Save (#527).** A row
  had a pencil for its mod path, its sources and its loader, plus the row's
  own pencil that opened all three editors, each with its own Save - three
  requests, any of which could succeed while another failed. The per-field
  pencils are gone: the row's one pencil ("Edit Skyrim Special Edition")
  opens a single panel with every field the game has - name, install path
  (#528), mod path, sources and loader - and one **Save** and one
  **Cancel** (**Close** once nothing is changed). Save sends the fields you
  changed in one request, and lmm checks all of them before writing any:
  a refusal writes nothing, and is shown under the field it is about (an
  install path that does not exist, a mod path with files deployed under
  it - with the ordered steps that clear it - a source still in use, a
  loader value). After a save the panel stays open on the saved values,
  so the loader status below it, with the Steam launch option to paste,
  is re-read in place. Cancel discards the draft and puts focus back on
  the pencil. Underneath, `PUT /api/v1/games/{id}` takes the whole edit
  additively - a new `name` member, and `loader` may now share a body with
  the other fields instead of being refused - and `core.GameEdit` carries
  `Name`, `InstallPath` and the loader, so `Service.EditGame` is the one
  all-or-nothing write (`UpdateGameLoader` is a thin wrapper over it). The
  path columns take the room the pencils freed.

- **Setup's tables edit with a pencil, not a repeated "Edit…" label (#525).**
  Every Games row used to repeat "Edit mod path…", "Edit sources…", "Edit
  loader…" and "Edit…", crowding the table and duplicating its column
  headers. Each is now a pencil icon button beside the value it edits, with
  a tooltip ("Edit mod path") on hover and on keyboard focus; Escape
  dismisses it. The accessible name still says which row: "Edit mod path
  for Skyrim Special Edition", and the row's own pencil is "Edit Skyrim
  Special Edition". An open editor is announced with `aria-expanded` rather
  than a changed label. A custom source's Edit in Setup → Sources is a pencil
  the same way ("Edit source My Mods"); "Set default", Download and Delete
  stay words, since they are actions rather than edits. The tooltip is one
  shared, token-coloured element placed from the measured trigger, so it is
  never clipped by a table or the page's right edge.

- **The web UI draws every control from one system (#518).** Buttons,
  selects and text inputs share one size scale (`--control-height` and
  `--control-height-sm`, with matching padding, radius and type size), so
  controls in one row line up: the top bar and the library toolbar are all
  default size, and the Filter/Sort selects match the buttons beside them.
  Buttons come in four variants (secondary, primary, quiet, danger) plus
  link, tab and tile shapes, and pickers, menus and the activity tray use one
  menu-item style. Small buttons are kept for dense contexts (rows, cards'
  item rows, menus), never beside default-size controls. Every label is
  centred in its button and never wraps. The game/profile pickers, "Add
  mods" and the activity bell are quiet buttons instead of unstyled text;
  the theme toggle, a text-only control with no ▾, is a bordered secondary
  button, since a borderless one read as a label. The search box shows one
  clear button instead of two, and its placeholder is short enough to show
  whole at 1280px. Attention cards are at least wide enough for the widest
  footer on one line, so at 1280px they sit two across and the Updates
  card's actions fit one row. Setup's Games table sizes its columns to their
  content, with the paths ellipsised and "Edit…" in its own trailing
  column, so no cell breaks a name or a button label. Ratchets fail the
  build if a `<button>` is styled outside the system, a rule outside the
  control block reshapes one, or a quiet button has no glyph or ▾ of its
  own. Browser tests hold the top bar and library toolbar to one control
  height in both themes, and labels to centred, single-line text.

- **CI test pushes include the v2 branch (#492).** The test workflow now runs
  for pushes to `main`, `develop`, and `v2`, while preserving pull-request
  validation.

- **`lmm game show` and the web loader panel say what a BepInEx game still
  lacks (#443).** Their loader warnings now name the missing step: BepInEx
  is not installed (with the build this game needs - the Linux archive or
  the Windows pack - and that lmm does not download it), it is installed
  but not declared (with the `lmm game edit <game> --loader bepinex` that
  declares it), or it has never run (so the launch option shown above is
  the likely cause). These were an adapter "guidance" capability that
  nothing displayed; that capability is gone from the adapter contract
  (`docs/adapters.md`).
- **A Steam Workshop item lmm downloaded itself shows its revision date
  everywhere (#458).** Every document core returns for a mod now carries
  `display_version` when its version is a Workshop content id — the
  revision date, or `-` when lmm has none — whether lmm tracks the item or
  downloaded it. The web UI, the profile import and switch plan lines,
  `lmm verify`'s missing row, the locked-mod refusal and `lmm import`'s scan
  summary read it, so none of them prints the 19-digit id any more.

- **The BepInEx/adapter contradiction warning printed at startup is one
  line (#456).** A game that declares the BepInEx loader while its adapter
  is another one was reported on stderr by **every** `lmm` command in a
  ~900-character paragraph. That line now names the game, the contradiction
  and where to read more — ``warning: game "human-host" declares the
BepInEx loader, but lmm ignores it because its mod_path is not the game
root; run `lmm game show human-host` for the fix``. The full explanation and both
  remedies stay in `lmm game show`, `lmm verify`, the web loader panel and
  the output of the `lmm game edit` that creates the contradiction. The
  "set its mod_path in games.yaml" step is now the command
  `lmm game edit <id> --mod-path <path>` (with `--adapter bepinex` in the
  same command where the adapter changes too), and the purge before it is
  `lmm purge --game <id> --profile <name>` for each profile with files
  deployed, because a purge of the active profile alone left the move
  refused.

- **An empty per-source game identifier is refused rather than guessed
  (#408, #409).** `sources: {<source>: ""}` in `games.yaml` used to fall back
  to lmm's own game id. That is a guess, and for a source that keeps a local
  search index it is an expensive one: a game called `valheim` mapped to
  `thunderstore: ""` downloaded and searched the real Valheim community
  nobody had named. `lmm game add`, `lmm game edit`, `lmm game detect`,
  `lmm init`, `POST /api/v1/games` and `PUT /api/v1/games/{id}` now all
  refuse an empty identifier for any source that needs one — including when
  the map was **prefilled** from a known-games entry rather than typed — and
  a search, or an index read, against a game already in that state says
  which command fixes it. Sources whose mapped value addresses nothing — a
  directory source, `icarus` — are unaffected, and keep writing and reading
  an empty mapping exactly as before.

- **Breaking: `lmm mod edit`'s re-link flags are renamed to
  `--to-source`/`--to-source-id`, and `-s` works again (#396).** `lmm mod`'s
  persistent `-s/--source` means "which source this mod is in"; `mod edit`
  declared a local `--source` meaning "re-link it to this source", which
  replaced the group's flag outright — so `lmm mod edit alpha -s repo`
  failed with `unknown shorthand flag: 's'`, and there was no way at all to
  say which of two same-id mods to edit. The re-link target is renamed
  (there is no `--source` alias: keeping one would re-create the
  shadowing), and `mod edit` now uses `-s` to pick among same-id mods,
  refusing with the candidate sources named when it is ambiguous instead of
  silently editing whichever it found first.

  `--source-id` fails loudly (`unknown flag`), but an old
  `lmm mod edit <mod> --source <target>` cannot: it resolves to the
  group's `-s/--source` and is read as a filter. When that filter matches
  nothing, the error now names `--to-source` so the rename is visible
  rather than reading as "no such mod".

- **`lmm import` scan mode scores its source matches instead of taking the
  first hit (#27).** An untracked archive used to be adopted as whatever the
  first search-capable source returned first, so searching `skyui` could
  attach the archive to _SkyUI Flashlite_ — a different mod, with a
  different version history and a different update target, and nothing on
  screen to say so. Candidates from **every** configured source are now
  scored against the scanned name (and its parsed version, when the filename
  carries one), the best one wins, and anything that does not clear the
  confidence bar leaves the entry **untracked** — imported as local, which
  is recoverable, rather than mis-attributed, which is not. Ties break
  deterministically (version agreement, then source ID, then mod ID), and an
  exact name match ends the lookup without searching the remaining sources.
  `core.AdoptMatch` gains two additive fields, `score` and `score_class`
  (`exact`/`strong`/`probable`), and the scan readout annotates any match
  short of an exact name with its band — in the CLI and in `lmm serve`'s
  adopt plan alike. Three differences are refused outright however close the
  rest of the name is: a differing sequel number (_Sim Settlements 2_ is
  never _Sim Settlements 3_), any difference at all in a pair whose longer
  name is under twelve letters (_Vortex_ is never _Vertex_, and _SkyUI_ is
  never _SkyUI SE_), and whole extra words (_RaceMenu_ is not _RaceMenu
  Special Edition_). A subtitle set off by punctuation is the exception, so
  the common catalogue shape still adopts: _Ordinator_ matches _Ordinator -
  Perks of Skyrim_, always as a `[probable match]` so the elided subtitle is
  visible before you confirm — unless two catalogue rows hang subtitles off
  the SAME name (_Alternate Start - Live Another Life_ and
  _Alternate Start - Realm of Lorkhan_), in which case the tie is refused
  and the entry stays untracked rather than being attached to whichever mod
  sorts first.

- **An absolute `XDG_CONFIG_HOME`/`XDG_DATA_HOME` now always wins over the
  legacy directory (#297).** lmm used to prefer an existing
  `~/.config/lmm` / `~/.local/share/lmm` when the XDG location did not
  exist yet — including when the user had set the variable explicitly, so
  a script (or a test harness that set `XDG_DATA_HOME` but left `HOME`
  alone) silently read and wrote the real install instead of the sandbox
  it asked for. Setting an XDG variable to an absolute path is now an
  explicit instruction and decides the location whether or not that
  directory exists. The legacy fallback still applies when the variable is
  unset or relative (the XDG spec requires relative values be ignored),
  which is the case an install predating XDG support is actually in.
  `--config`/`--data` are unchanged and still beat both. Move the
  directory (or pass `--data`/`--config`) to keep existing data after
  setting an XDG variable. Resolving an absolute XDG value no longer consults `$HOME` at all, so a container or service account that sets `XDG_DATA_HOME` and leaves `HOME` unset starts (it used to fail on a legacy path it was never going to read).

- **`lmm search --limit N` fills against a source that reports its page
  cap (#361).** #109's paging loop stops a source that could not honour the
  page size it was asked for, because its next offset would skip the rows
  the clamp left behind. That left the headline symptom in place: the CLI
  asks for a page the size of `--limit`, CurseForge clamps 100 to 50 and
  says so, and the search came back with the one page. Core now adopts the
  size a source REPORTS on its first round as that source's own page size
  for the rest of the search — by asking for exactly the size the source
  says it will use, `page × requested` and `page × effective` become the
  same number, so the next page starts where the last one ended whichever
  of the two the source multiplies by internally. Guarded: only on a
  source's first round, only a size smaller than the one requested, and
  only when the rows returned match the size claimed. A source that clamps
  without saying so (NexusMods reports neither a clamp nor a total) still
  answers short and is still asked exactly once.

- **CurseForge update checks are one request per 50 mods, not one per mod
  (#28).** `Client.GetMods` fanned out a `GET /v1/mods/{id}` per id; it now
  posts the whole set to CurseForge's batch `POST /v1/mods` endpoint in
  chunks of 50 (`modBatchSize`, documented at its declaration), and the
  update-check path goes through it — a 200-mod profile costs 4 round trips
  instead of 200. `GetMod` is unchanged for single lookups. Partial failures
  stay partial: a chunk whose request fails does not stop the other chunks,
  and an id CurseForge omits from its answer (an unknown, delisted or
  unavailable mod) is named in the error while every mod that did come back
  is still checked — each skipped mod named once, with its own reason, and
  the batch error attached once rather than once per mod. The per-mod
  progress ticks `lmm update` renders are unchanged in count, order and
  arguments; they now fire as each mod's result is compared rather than
  before its own request.

- **`lmm search --limit N` pages its sources instead of returning one page
  each (#109).** The aggregate search asked every source for exactly one
  page and merged whatever came back, so a source whose page cap sits below
  its share of the limit decided the answer: `--limit 50` returned 30 with
  hundreds of matches left. Core now advances each source's OWN page
  cursor, round by round, until the merged hit count reaches the limit,
  every source is exhausted, or a documented max-pages guard trips
  (`maxSearchPagesPerSource`, 10 rounds). A source is paged only at a page
  size it has shown it can honour: an API that caps the page (CurseForge at
  50, NexusMods around 30) computes its next offset from the size that was
  REQUESTED, so paging it at the requested size would fetch rows 100–149
  while rows 50–99 were never returned — a strided sample with holes, which
  after ranking is indistinguishable from a complete answer. A source that
  reports the smaller size it actually served is therefore paged at THAT
  size instead (#361), which fills the limit with contiguous rows;
  a source that clamps silently is asked once, so `--limit 100` may still
  come back with fewer than 100 results, and `has_more` says
  so, but every result really is among the first ones its source had. A
  source that reports no total and hands over its whole catalogue in one
  short page cannot be told apart from one that was clamped, so `has_more`
  stays deliberately optimistic there — the safe direction, since the next
  page is merely empty. A source that fails on ANY page — its first as much
  as a later one — is reported the same way (a warning, with the hits its
  earlier pages returned kept) and no longer counts as exhausted, so a plain
  single-round search can now answer `has_more: true` where it used to claim
  the sources were exhausted. CurseForge now clamps and reports its
  own effective page size so its offsets stay contiguous. `lmm serve`
  inherits all of it through `/api/v1/search?limit=`; the search page's own
  `?page=`/`?page_size=` pagination (no `?limit=`) is deliberately
  untouched, so its cursor is never advanced behind its back.

- **`lmm update --all` applies as one batch (#324).** The command used to
  run two separate per-mod loops (auto-policy updates, then `--all`'s
  remaining ones); it now builds one selection and applies it through
  core's batch pair. Two visible consequences: the two section headers
  ("Applying N auto-update(s)…" / "Applying N remaining update(s)…") are one
  "Applying N update(s)…", the per-mod ✓/✗ lines being unchanged; and
  **`lmm update --all --json` now applies**, emitting
  `core.UpdateBatchResult`, where it previously emitted the check document
  and silently ignored the flag. A `--json` run WITHOUT `--all`, and any
  `--dry-run`, are unchanged: still the check document, still applying
  nothing. One consequence worth naming: the batch holds the service's
  single mutation slot for its **entire** duration rather than releasing it
  between items, so a toggle or deploy started from `lmm serve`'s web UI
  while a long batch is running now waits for the whole batch instead of
  slipping in between two of its items — the price of the one freshness
  window the batch checks against (see `ApplyUpdateBatch`'s doc comment).

- **`lmm search --category` against NexusMods takes a category NAME
  (#343).** It used to take a numeric category id, and NexusMods' current
  `ModsFilter` defines no id-keyed category filter at all — only
  `categoryName` — so the flag now means the category as NexusMods spells
  it (`--category Armour`). **CurseForge still takes its numeric id**; the
  flag's help, the man page and the README name both. The fix that made a
  category-filtered NexusMods search work again at all is under Fixed
  (#337, #343).

- **`lmm auth logout --json` prints a document, not prose (#335).** It emits
  the re-read `app.AuthStatusReport` — the same document
  `lmm auth status --json` prints and `lmm serve`'s
  `DELETE /api/v1/auth/{source}` already answered — restoring the
  one-document-on-stdout invariant every other `--json` command holds to.
  Plain-text output is unchanged.

- **The README says what lmm actually is, and is not (#405).** The
  repositioned README (#349) contradicted itself and the code in three
  places, all corrected: it sent Bethesda users elsewhere while using
  `skyrim-se` as its running example (the examples now use Baldur's Gate 3
  throughout, and the Skyrim guidance names the two things that are really
  missing — a FOMOD option-tree installer and LOOT integration — rather
  than implying lmm cannot deploy those games); it claimed "no LOOT-style
  plugin / load-order management" when load ordering has shipped since v1
  (`lmm profile reorder`, merge and deploy precedence, the web UI's reorder
  modal), so the non-goal is now stated as **automated** plugin sorting —
  masterlists and a generated `plugins.txt`; and it described `lmm serve`
  as "a thin frontend … not a second product", which read as a disclaimer
  for what is a full second frontend — the CLI for scripting, automation
  and SSH, the web UI for daily use, one engine underneath. BepInEx
  (#357) also moves off the non-goals list and onto the roadmap as in
  progress for 2.0.

- **The Go module path is now `github.com/DonovanMods/linux-mod-manager/v2`**
  (semantic import versioning, Ruling 14 Option A). Install with
  `go install github.com/DonovanMods/linux-mod-manager/v2/cmd/lmm@latest`;
  every intra-module import path gains the `/v2` segment. The unsuffixed
  path stays pinned to the v1.x line, so existing `@latest` installs keep
  resolving to v1.30.1.
- Building lmm now requires Go 1.27.
- Default config and data directories honor `XDG_CONFIG_HOME` / `XDG_DATA_HOME` (defaults `~/.config/lmm` and `~/.local/share/lmm`). When an XDG variable is set but its lmm directory does not exist and the legacy one does, the legacy directory is used so existing installs keep working. `--config`/`--data` and `cache_path` still override. Bootstrap (paths, directory hardening, source registration) now lives in `internal/app` so every frontend resolves identically. (#270)
- `lmm --config X --data Y` no longer requires `$HOME` to be set. (#277)
- Every I/O method on the core service takes a `context.Context`; long-running loops (downloads, deploys, verify) stop at the next iteration after cancellation, and best-effort recovery paths never inherit the caller's cancellation. (#278)
- Every `--json` document is now a core/domain type marshalled with
  `encoding/json/v2` (deterministic key order, 2-space indent, exactly one
  document on stdout with one trailing newline). The nine commands that
  supported `--json` no longer project their own view structs — those are
  deleted — so the CLI's wire shape is the same contract `internal/{core,domain,app}`'s
  recorded goldens pin, and `lmm serve` will render the same documents. **This
  is a breaking change for scripts written against the 1.x JSON**; it happens
  once, in the v2.0.0 window. The error envelope is now
  `{"error": "...", "details": {...}}`, with `details` present only for typed
  errors that carry data. See the README's "JSON output" section. (#302)

Per command:

- `lmm list` → `core.ModList`. Each `mods[]` row is the whole
  `domain.InstalledMod` plus `locked`/`locked_version`/`convert_paks`:
  `source` → `source_id`, and author, summary, description, game_id,
  category, downloads, picture_url, source_url, files, dependencies,
  updated_at, profile_name, installed_at and manual_download are now present.
- `lmm list --profiles` → `core.ProfileNames` (unchanged shape: `{game_id,
profiles}`).
- `lmm status` → `core.StatusReport`; `lmm status -g <id>` →
  `core.GameStatus`. Each game row is the whole `domain.Game` (source_ids,
  link_method_explicit, hooks, deploy_mode, convert_paks_explicit), and
  `is_default`, `installed_mod_count`, `enabled_mod_count` and
  `conversion_failures` are always present rather than omitted when zero.
  `convert_paks` is present only for `deploy_mode: compile` games, absent
  otherwise — the same tri-state convention `list --json` already used for
  mods. `lmm status -g <id> --json`'s `cache_path` also changes meaning: it
  used to be the _resolved_ cache root and is now the _configured per-game
  override_ (absent when unset); the resolved value moved to the new
  `resolved_cache_path`, which is always present.
- `lmm search` → `core.SearchReport`. Each hit is the whole `domain.Mod`
  plus `installed` (`source` → `source_id`); `warnings` is now
  `[{source_id, error}]` instead of pre-formatted strings and is always
  present; `total_results` (the untruncated count behind a `--limit`-capped
  `mods[]`) and `attempted_count` (how many sources could actually search)
  are new.
- `lmm verify` → `core.VerifyReport`. Findings and counts move under
  `result`: `files` → `result.findings`, plus `result.checked` and
  `result.has_files`. Finding keys are omitted when unset, and a finding may
  now carry `recorded`/`effective`/`version`.
- `lmm conflicts` → `core.ConflictReport`. `owner`, each `also_in` entry and
  `winner` → `load_order_winner` are now `{key, name}` objects, where `key`
  is `"<source_id>:<mod_id>"`, instead of bare display names.
- `lmm mod show` → `core.ModDetail`. The source metadata moves under `mod`:
  `{mod: {...}, installed?: {...}}`. The `installed` block is unchanged.
- `lmm source list` → `[]app.SourceInfo`. Now indented like every other
  document (it was the last compact one). `auth` is the enum
  `none|required|authenticated` (was `n/a|no|yes`) and `capabilities` is a
  string array (was a comma-joined string). An error row (a source that
  failed to construct) now omits the `auth` key entirely, rather than
  carrying it as `""`.
- `lmm game list` → `[]core.GameListEntry`. Each row is the whole
  `domain.Game` plus `default`: `sources` → `source_ids`, and link_method,
  link_method_explicit, cache_path, hooks and convert_paks_explicit are new.
  `convert_paks` is present only for `deploy_mode: compile` games, absent
  otherwise — the same tri-state `list --json` already used for mods.
- `lmm update` (bulk) → `core.UpdateCheckReport`. Each `updates[]` entry is a
  `domain.Update`: the installed mod under `installed_mod` (carrying
  `update_policy`) plus `new_version`, replacing the flat
  mod_id/name/current_version/available_version/update_policy row.
  `reason: "stale_compile"` → `recompile_reason`, carrying core's own wording.
- `lmm update <mod-id>` → `core.UpdateApplyResult`; `lmm update rollback` →
  `core.RollbackResult`. `mod_id` → `mod`, the profile reference
  `{source_id, mod_id, version, locked}`, so a document names its source;
  rollback's `name` → `mod_name`; `to_version` is always present; `warnings`
  and `notes` appear when the operation produced any.
- `core.DeployResult.Skipped`, `core.PurgeResult.Skipped` and
  `core.ProfileApplyResult.Failed` are arrays of objects
  (`{source_id, mod_id, name, version, reason}`) instead of pre-formatted
  `"<name>: <reason>"` strings — JSON carries data, never rendered text. The
  plain-text output is unchanged. (#303)
- `core.RollbackResult` gains `Mod` (a `domain.ModReference`), matching
  `UpdateApplyResult` — without it the rollback document had no way to say
  which mod, from which source, it was reporting on. (#302)
- A `false` boolean or `0` tagged `omitempty` is now emitted rather than
  omitted (`encoding/json/v2` omits only empty JSON values — `""`, `null`,
  `{}`, `[]`); `lmm update --json`'s unlocked `updates[]` entries therefore
  carry `"locked": false` explicitly.
- `encoding/json/v2` no longer HTML-escapes the angle-bracket and ampersand
  characters the way `encoding/json` did; string fields that can carry
  markup (`mod show`'s `description`, `update <mod-id>`'s `changelog`) may
  now contain those characters literally instead of as escape sequences.
  Semantically identical after decoding, but pasting lmm's JSON directly
  into an HTML/script context is no longer incidentally safe.
- `lmm profile import` now asks "Download and install mods?" **before** it saves the profile,
  not after: the prompt (and, on a decline, its "Skipped." line) precede the
  `✓ Imported profile: <name>` line. A save that fails (importing over an existing profile without `--force`) therefore
  prints the prompt first, and a prompt read failure now leaves the profile unsaved. (#303)
- `lmm install` and `lmm import` still ask before overwriting another mod's deployed files, and
  the question still comes after the download/extract step that makes the conflict detectable —
  but it now comes **before** the `install.before_all`/`install.before_each` hooks instead of
  after them, so declining costs no hook run at all. Answering "y" re-runs the operation with the
  cache already warm: `install` re-prints only "Extracting to cache…" (never a second
  "Downloading …"/"Checksum: …" block). An accepted
  conflict re-run does not re-download cached files (a same-version reinstall or a local
  directory source still refreshes its files); hooks run once. A forced hook warning (`--force`
  with a failing `install.before_all`) now prints after the download lines rather than before
  them. `--force` still skips the conflict check entirely. **`lmm import <archive>` does not
  re-run at all** — Ruling 18 below supersedes this entry's import clauses: the conflict question
  is answered from the plan, before anything is cached, so a declined import writes nothing (and
  therefore never overwrites a pre-existing entry at a reproducible identity, the residue tracked
  as #310), and an accepted one neither re-prints its readout nor re-renames its cache entry.
  (#303)
- Under `--json` the CLI never reads stdin (spec §4 / Ruling 2): any command that would otherwise
  prompt for confirmation now fails first with `confirmation required: ...` in the
  `{"error":...}` envelope, naming the flag (`-y`/`--yes`, `--force`, `-s`/`--source`) or
  positional argument that decides it non-interactively instead — never a blocking read. `lmm
game add` and `lmm auth login` have no non-interactive form yet (a flag-driven one is a
  follow-up issue) and reject `--json` outright with `this command is interactive-only and does
not support --json`; `lmm auth logout` and `lmm game detect` (via the new `--all`/`--select`)
  both already have one. (#303)
- Every lock refusal now reads the same way, with one wording per refusal _kind_. `lmm update
<mod>` (an available update, and a compile game's needed recompile), `lmm update --rollback
<mod>` and `lmm mod edit`'s re-link refusal each used to word the refusal themselves; all four
  now print the canonical text the core lock gates return. Those four gates refuse whatever
  version you name, so their remedy is "`<mod>` is locked at v`<version>` in profile
  `<profile>` - unlock with 'lmm mod unlock …' first" — moving the lock would not have helped.
  `lmm update --all`'s combined locked-skip summary reports the same `ApplyUpdate` gate for
  multiple mods at once, so it names no single mod's version and isn't this canonical sentence —
  but it dropped the same no-op "move the lock" clause, down to "`N` locked mod(s) not applied:
  `<mod>`[, `<mod>`...] - unlock to update."
  The gates that _would_ proceed at the locked version (installing, and `lmm mod edit
--version`) keep the two-remedy "move the lock with 'lmm mod lock …' or unlock with 'lmm mod
  unlock …'" wording. Where that "move the lock" remedy survives, its version argument is the
  literal placeholder `<version>`, not the concrete target version the retired "Move the lock:
  lmm mod lock -s … -p … `<mod>` 2.0" line filled in — so it is edit-then-run rather than
  paste-and-run. For the three `lmm update` branches this replaces two lines with two: a
  context line stating what is available ("Update available: 1.0 → 2.0", "Rollback available:
  2.0 → 1.0", "Recompile needed for `<mod>` (base pak updated).") followed by the refusal,
  whose own inline remedy (carrying `-s`/`-p`) supersedes the separate "Move the lock: … |
  Unlock: …" line. Those three print the refusal sentence exactly as quoted above; `lmm mod
edit` prints it as an error, so there it is prefixed with `Error: mod is locked:` the way
  every failing command's message is. The same sentence is also the `refusal` field
  (`json:"refusal,omitempty"`) on `core.UpdatePlan`/`RollbackPlan`/`RelinkPlan`, though no command
  emits those documents directly today — `lmm update --dry-run --json` on a locked mod emits its
  own hand-built result document instead, which carries no `refusal` key. (#294)
- `lmm profile apply`, `lmm profile sync`, and `lmm profile switch` no longer hide a refused or
  failed post-install/`toUpdate` profile write behind `--verbose` — today, a LOCKED profile ref
  (the record in the database moves while the profile ref does not) but also any profile
  load/save failure (e.g. the profile going missing mid-run). The warning now prints
  unconditionally to stderr as `Warning: could not update …`, and is carried on the command's
  `--json` document in `warnings` (stderr stays empty under `--json`). If the run then fails
  fatally, so that there is no result document to carry them, the `--json` error envelope
  carries them instead as `details.warnings`. It was previously a `--verbose`-only stdout note,
  so a default-verbosity run reported success with a silent database-vs-profile divergence.
  (#294)
- `lmm update --verbose`'s per-mod progress line (`n/total: <mod>`) now counts across every
  source's batch instead of restarting at 1 for each source. Checking mods from two sources used
  to print `1/3 … 3/3` then `1/2 … 2/2`; it now prints one unbroken `1/5 … 5/5`. Each source's own
  batch position (`Index`/`Total`) is unchanged internally — `UpdateCheckEvent` gains
  `GlobalIndex`/`GlobalTotal` alongside them — so only the printed numbers move; `--json` is
  unaffected (progress events are suppressed under `--json` regardless). (#283)
- Internal: `core.Service` documents and enforces a concurrency contract — query methods run
  concurrently with each other and with at most one in-flight mutation; mutations are serialized
  service-wide through a one-slot semaphore acquired with the caller's context, so a waiter is
  itself cancellable. The games map is guarded by an RWMutex and `SaveGame` replaces `AddGame`.
  (#279)
- Internal: the four ad-hoc progress mechanisms (`DeployProgress`, `DownloadProgress`, the
  `VerifyEvent` callback and the context-smuggled update-check callback) are replaced by one
  typed event stream (`EventSink`) with a fixed `{"type","data"}` wire envelope pinned by
  goldens. No user-visible change: CLI output is byte-identical. (#280)
- Internal: `internal/domain` and `internal/core`'s Plan/Result types now carry snake_case `json`
  tags, and the int enums (`LinkMethod`, `DeployMode`, `UpdatePolicy`, `VerifyTier`,
  `VerifyEventKind`, `DeployModClass`) marshal as their text names. Each type's wire shape is
  pinned by a golden (`internal/{domain,core}/testdata/json/*.golden`) so a shape change is a
  visible diff. No user-visible change: the CLI's `--json` still emits its own view structs and is
  byte-identical. (#282)
- Internal: dead `Installer.InstallBatch`/`UninstallBatch` and their result types removed;
  `ScanResult` drops its never-populated error pair; `--log-level` is now validated at flag-parse
  time (before `PersistentPreRunE`), so an invalid value is rejected on every path, including
  `--help`/`--version`/`completion`, not just paths that opened a `Service` (#284, #285)
- Internal: `core` resolves hook configuration itself — `DeployOptions`, `UninstallOptions`,
  `PurgeOptions`, `InstallOptions`, `UpdateOptions` and `RollbackOptions` no longer carry
  `Hooks`/`HookRunner`/`HookContext`; every flow resolves the merged game/profile hooks and a
  `HookRunner` from config before its first mutation. No user-visible change: CLI output is
  byte-identical. (#286)
- Internal: the file-selection policy (filter/sort by category, primary-file pick, and
  version-authoritative file resolution) existed three times - once each in `cmd/lmm/install.go`,
  `cmd/lmm/profile.go`/`deploy.go`, and `internal/core/flows.go` - hand-kept byte-identical. It now
  lives once, in `internal/core/selection.go`, exported as `core.FilterAndSortFiles` and
  `core.SelectFilesForVersion` (the primary-file pick is package-internal - see #288); the
  `cmd/lmm` copies are deleted. No user-visible change: CLI output and error text are
  byte-identical. (#287)
- Internal: `lmm install <query>`'s multi-select path no longer has an install engine of its own.
  `batchInstallMods` - 300 lines in `cmd/lmm/install.go` that hand-rolled hooks, lock gating,
  download, deploy, persistence and the merged-pak sync, bypassing `ApplyInstall` entirely - is
  replaced by `core.PlanInstallMany` plus a batch branch of `core.ApplyInstall`, sharing the
  per-mod engine the dependency path already used. `InstallPlan` gains `Batch`
  (`[]*InstallPlanEntry`), and every `ApplyInstall` now re-derives the installed-mod set its plan
  was computed against and refuses a stale one (`core.ErrStalePlan`). The install flow moved out
  of `flows.go` into `internal/core/install.go`. No user-visible change: CLI output and end state
  are byte-identical, pinned by `cmd/lmm/testdata/install_batch_golden/`. Behaviour note: because
  every mod's metadata is now fetched at plan time, `install.before_all`/`install.before_each` run
  after all of a batch's source reads rather than interleaved with them, matching the dependency
  path's existing behaviour. (#288)
- Internal: update and rollback are Plan/Apply — PlanUpdate/PlanUpdateFrom and PlanRollback compute
  lock, pin, recompile, and cache-existence gating in core; CheckGameUpdates entries carry lock
  state (loaded once per call, not once per mod); cmd no longer reads profiles for lock checks
  (#289)
- Internal: `lmm profile reorder`'s "source:modid"/bare mod-ID resolution moves into
  `core.Service.ResolveReorder`, exporting `ErrModNotInProfile`/`ErrAmbiguousModID`; `cmd/lmm`'s
  `doProfileReorder` no longer builds the mod lookup itself, and its no-args listing path reads the
  profile through `core.ProfileManager.Get` instead of `storage/config` directly. No user-visible
  change: CLI output and error text are byte-identical. (#290)
- Internal: `lmm profile apply` is Plan/Apply — the ~360-line converge engine in `cmd/lmm`
  (three-way diff, source resolution, download, deploy/replace, persistence and the merged-pak
  sync) moves into `core.PlanProfileApply`/`core.ApplyProfileApply` with a typed plan whose
  install entries are resolved against their source at plan time, an `ErrStalePlan` freshness
  guard, and progress reported through the event stream. `cmd/lmm` keeps only the prompt and the
  printed lines. No user-visible change: CLI output is byte-identical. (#290)
- Internal: `lmm profile sync` is Plan/Apply — the DB-to-profile diff engine in `cmd/lmm` (the
  add/remove/update bucket classification, the display-name lookups, and the `pm.AddMod`/
  `RemoveMod`/`UpsertMod`/merged-pak-sync application) moves into `core.PlanProfileSync`/
  `core.ApplyProfileSync`, with a missing profile.yaml recorded on the plan (`Missing`) rather than
  created at plan time, and an `ErrStalePlan` freshness guard. `cmd/lmm` keeps only the prompt and
  the printed lines. No user-visible change: CLI output is byte-identical. (#290)
- Internal: `lmm import`'s scan mode is Plan/Apply — the untracked-mod scan, the
  source-matching loop (`tryMatchSources`), the metadata backfill and the adoption engine
  (`importExistingMod`, plus a verbatim duplicate of core's own `copyFileStreaming`) move out of
  `cmd/lmm/import.go` into `core.ScanLocal`/`core.PlanAdopt`/`core.ApplyAdoptBackfill`/
  `core.ApplyAdopt`, with an `ErrStalePlan` freshness guard and progress reported through the
  event stream. The backfill is its own small apply because the pre-lift engine saved it, and
  reported its count, before the confirmation prompt and kept it on a decline. `cmd/lmm` keeps
  only the prompt and the printed lines; `Importer.ScanModPath`/`FindDuplicateMod` are now
  package-internal. No user-visible change: CLI output is byte-identical. (#291)
- Internal: `lmm import`'s archive mode is `core.ImportArchive` — the enrichment/cache-rename tail,
  the `#139` file resolution and completion marker, the `#197` retained-file fold, conflict gating,
  the `install.*` hook quartet, the deploy, the DB row, the profile ref and the merged-pak sync move
  out of `cmd/lmm/import.go` into `internal/core/import_archive.go`, with progress reported through
  the event stream. It is one mutation rather than a Plan/Apply pair because its only decision point
  (the overwrite prompt) needs a cache entry that does not exist until the archive is written, so the
  conflict confirmation stays a callback for Phase 2. `cmd/lmm/hooks.go` is deleted — its last
  callers were this tail's. No user-visible change: CLI output is byte-identical. (#291)
- Internal: `DetectedGame` moves to `internal/domain` (Steam keeps it as a type alias), with Steam
  library scanning exposed through `internal/app.DetectGames` so `internal/core` never imports a
  concrete source. `lmm game detect`'s conversion from a detected game (`gameFromDetected`) and its
  games.yaml + default-profile persistence move out of `cmd/lmm/game.go` into
  `core.GameFromDetected`/`core.ApplyGameDetect`, sharing a new
  `ProfileManager.CreateOrResetDefault` with `lmm game add`'s default-profile creation. No
  user-visible change: CLI output is byte-identical. (#292)
- Internal: `cmd/lmm`'s remaining direct `storage/config`/`source/custom` reads move behind
  `core`/`app` queries — `core.Service`/`core.ServiceConfig` gain `DefaultGame`/`SetDefaultGame`/
  `ClearDefaultGame`, `core.ProfileManager` gains `ListNames` (preserving `list --profiles`'
  tolerance of an unparseable profile that `List` would silently skip), and `SourceDefinition`
  (with its `Type*`/`*Config` types) moves from `internal/source/custom` to `internal/source`
  behind new `app.LoadSourceDefinitions`/`LoadSourceDefinitionFile`/`ConstructSource`/
  `ProbeSource` queries. `cmd/lmm`'s `boundaryAllowList` is now empty. No user-visible change: CLI
  output is byte-identical. (#292)
- Internal: the deploy flow gains a Plan/Apply pair — `core.PlanDeploy` returns a `DeployPlan`
  (per-mod link/remove file sets, the purge set, the hook list and the DeployCompile `MergePlan`)
  and `core.ApplyDeploy` carries it out, refusing a plan whose installed-mod set has moved
  (`ErrStalePlan`). `DeployProfile` stays as the Plan+Apply convenience, the flow moves out of
  `flows.go` into `internal/core/deploy.go`, and `ConvergeDeployedFiles` is unexported (verify's
  `--fix` pass was its only caller). No user-visible change to existing invocations: CLI output is
  byte-identical. (#293)
- Internal: the uninstall and purge flows gain Plan/Apply pairs — `core.PlanUninstall` resolves
  the mod (including the bare-ID first-match rule the CLI used to apply inline) and returns an
  `UninstallPlan`; `core.PlanPurge` returns the installed set the confirmation prompt counts and
  `ApplyPurge` purges that same object; both refuse a stale plan (`ErrStalePlan`).
  `UninstallMod`/`PurgeProfile` stay as the Plan+Apply conveniences, and the flows move out of
  `flows.go` into `internal/core/uninstall.go` and `internal/core/purge.go`. No user-visible change
  to existing invocations: CLI output is byte-identical. (#293)
- Internal: `SwitchPlan`/`ImportPlan` carry the stale-plan snapshot; `UpdateModVersion`/
  `ApplyModUpdate` unexported (Phase 2 close, #272)
- Internal: `core` no longer imports any concrete source package. The `file://` download gate
  (only a directory source may serve a local-file URL) now asserts a new `source.LocalFileServer`
  capability interface instead of the concrete `*custom.Directory` type; core's import-boundary
  test covers every `internal/source/*` package. No behavior change: the same sources are allowed,
  and a refusal reads the same error text. (#300)
- Internal: `Service.GetDownloadURL`, `DownloadModToCache`, `SetModFileIDs`, and `SetModVersion` —
  exported methods with zero callers anywhere in the codebase, including tests — deleted. (#301)
- Internal: core results carry structured data instead of pre-formatted display strings, so a JSON
  frontend can render them without re-parsing English. `InstallResult.Installed/Skipped/Failed`
  become `[]InstalledRef` (source ID, mod ID, name, version, reason), `InstallPlan.DependencyWarnings`
  becomes `[]DependencyWarning`, `UpdateApplyResult.Applied` splits into
  `Mod`/`Name`/`FromVersion`/`ToVersion`/`Changelog` plus a `Status` enum (`UpdateStatus`:
  `updated`, `up_to_date`, `skipped`, `recompiled`, `recompile_available`, `available`,
  `rolled_back`) and a raw `Reason`, and `RollbackResult` adopts the same `Status`/`Reason` pair.
  CLI output is byte-identical. (#301)
- Internal: the read-only commands gain core query types — `internal/core/queries.go` adds
  `ModList`/`ModListing` (`ListMods`), `StatusReport`/`GameSummary` (`Status`),
  `GameStatus`/`ProfileSummary` (`GameStatus`), `SearchReport`/`SearchHit` (`Search`),
  `GameListEntry` (`ListGameEntries`) and `VerifyReport` (`VerifyReport`), and
  `internal/app` adds `SourceInfo`/`SourceInfos` (the source-definition half of `lmm source
list` is only visible to app). Each carries snake_case json tags and a recorded golden. The
  joins `lmm list`, `lmm status`, `lmm search`, `lmm game list`, `lmm source list` and `lmm
verify` used to assemble inside the CLI now live in core, and their plain-text renderers read
  the query types; CLI output — text and JSON — is unchanged. (#301)
- Internal: the last three frontend callbacks leave `core` (spec §4 "no callbacks into the
  frontend from Apply"). `InstallOptions.ConfirmConflicts` and
  `ImportArchiveOptions.ConfirmConflicts` are replaced by `AcceptConflicts bool` (implied by
  `Force`): an unaccepted file conflict is now the typed `*core.ConflictError` (wrapping
  `domain.ErrFileConflict`, carrying `[]core.Conflict`), returned before any deploy, DB write or
  profile write, and the frontend prompts and re-runs Apply. `ProfileImportOptions.ConfirmInstall`
  becomes `Install bool`, decided from `ImportPlan.NeedsRedownload`/`Missing`. New
  `internal/core/errors.go` also adds `ErrConfirmationRequired` and `ErrInteractiveOnly`. (#303)
- Internal: `lmm mod edit`, `lmm mod files`, and `lmm mod lock`/`unlock`/`set-update`/`convert`
  get core flows instead of driving `ProfileManager`/DB writes directly from `cmd/lmm`.
  `core.PlanRelinkMod`/`ApplyRelinkMod` back `mod edit` (a metadata-only edit or a re-link to a
  different source/mod ID); `core.ModFiles` backs `mod files`; `core.Service.SetModLock`/
  `ClearModLock`/`SetModUpdatePolicy`/`SetModConvertPaks` all return a `*core.ModSettingResult`
  (the mod's full post-write lock/policy/pak-conversion snapshot). No user-visible change: CLI
  output is byte-identical. (#303)
- Internal: `internal/core/flows.go` and `flows_test.go` are gone, completing the series of moves CHANGELOG
  entries for Units H, I, J, and M already recorded. The remaining flows move into subject-named
  files: `EnableMod`/`DisableMod` (`mod_toggle.go`), `DeployPhase` and its
  `String`/`MarshalText`/`UnmarshalText` (`phases.go`), `PlanProfileSwitch`/`ApplyProfileSwitch`
  (`switch.go`), `PlanImport`/`ApplyImport` (`profile_import.go`), plus `runHook` (`hooks.go`),
  `sameFileIDSet` (`selection.go`), and `orderByProfile` (`deploy.go`). The seven
  `flows_*_test.go` files are renamed to match: `deploy_compile_readout_test.go`,
  `deploy_selfheal_test.go`, `install_directory_test.go`, `install_test.go`, `rollback_test.go`,
  `update_test.go`, `variant_exclusivity_test.go`. No user-visible change: CLI output is
  byte-identical. (#305)
- Internal: `core.Service`'s fixture-only exports resolved (Ruling 10): `DownloadMod`, `GetInstaller`, and
  `PurgeMergedPak` are unexported — production never called the exported forms, only test
  fixtures did — with `cmd/lmm` tests re-seeded through the real `PlanInstall`/`ApplyInstall`,
  `PlanDeploy`/`ApplyDeploy`, and `PurgeProfile` flows instead. `SaveInstalledMod`, `GetGameCache`,
  `SyncMergedPak`, `SaveFileChecksum`, `AvailableModVersions`, `IsSourceAuthenticated`, `ScanLocal`,
  `Logger`, `SetModLinkMethod`, `SetModDeployed`, and `DeleteInstalledMod` stay exported as
  documented test-seed APIs or frontend-facing queries, each with a doc comment stating why. No
  behavior change. (#305)
- Internal: Every exported identifier in `internal/core`, `internal/domain`, and `internal/app` now carries
  a doc comment, enforced by a `go/ast` test in each package
  (`TestExportedIdentifiersHaveDocComments`) rather than tracked as a one-time count.
  `cmd/lmm`'s import-boundary test drops its allow-list mechanism (empty since Task 1) in favor of
  asserting the hard rule directly; a new `TestDetailsTypesAreCovered` (Unit P review finding M7)
  requires every type implementing the `--json` error envelope's `Details() any` extension point
  to have a named test pinning its wire shape. No behavior change. (#305)

### Fixed

- **The `lmm source index prune` tests no longer start failing a month
  after they were written (#548).** Their fixture dated every cached index
  2026-09-16, but the prune's 30-day age rule read the wall clock, so from
  mid-October the index a game uses counted as stale and was pruned too.
  `core.ServiceConfig` gains `Now`, the clock time-based policy reads (nil
  means `time.Now`); the tests pin it, and a core test checks both sides of
  the 30-day line on the service clock.
- **A release's notes fit GitHub's limit (#547).** The release workflow
  published a version's whole CHANGELOG section as the GitHub release body,
  and 2.0.0's is over 300,000 characters; GitHub refuses a body over
  125,000, and only after every package has been built. A section can now
  open with a curated summary ended by `<!-- release-notes-end -->`: only
  the summary is published, followed by a link to the complete CHANGELOG at
  the tag. The workflow refuses an over-long body itself, and a test checks
  that the pending `[Unreleased]` section fits.
- **A release's GitHub body is its curated CHANGELOG section, not a
  generated commit list.** GoReleaser's own changelog is disabled; the
  release workflow cuts the pushed tag's `## [X.Y.Z]` section out of
  `CHANGELOG.md` and passes it as `--release-notes`, failing the release
  when the tag has no section or an empty one. The extraction reads the file
  with `awk` alone: the original `tail | awk` pipeline died of SIGPIPE under
  `pipefail` for any section that is not the file's last, which is every
  release (cherry-picked from the unreleased `v2.1-release` branch).

- **A Nexus Mods mod that was deleted or removed is reported as gone, not
  as a failed update check (#540).** The #539 fix covered Icarus and
  CurseForge; Nexus Mods still failed the whole check on the first such mod.
  Nexus Mods now reports a mod as no longer in its catalog when the API
  says it has no such mod (HTTP 404, once the game itself is confirmed, so a
  mistyped game domain is not mistaken for every mod gone) or answers with
  the status `removed` or `wastebinned`. A hidden, unpublished or
  under-moderation mod is not gone, since it can come back, and still
  reports as a failed check. `lmm update`, its `--json` `catalog_missing`
  list, the web UI's Updates card, `lmm mod show` and the full mod page then
  treat it as they do for the other sources.

- **Mods only a hand download can update are marked, and never downloaded
  automatically (#543).** A mod whose source will not serve its files through
  its API — a CurseForge author who turned off third-party downloads — is now
  recorded as manual-only: from the source's own metadata where it has some
  (CurseForge's `allowModDistribution`), or from the first download the
  source refuses, which also covers an install that failed before any row
  existed, so the `lmm install --from-file` / `lmm import <archive> --id`
  that follows records it too. `lmm update --all`, auto-update and the web
  UI's "Update all"/"Update selected" skip such a mod instead of failing on
  it — no download is attempted — and the bulk run prints its page and the
  `lmm update <id> --from-file <archive>` command that finishes it; the
  update check still reports the newer version. `lmm update` tags the row
  `[manual]`, `lmm list` gains a `MANUAL` column, and `lmm mod show` says how
  to install or update it from a file. In the web UI it carries a "Manual"
  badge on the Updates card, the library, the slide-over and the full mod
  page; on the Updates card it has no checkbox and offers its page and
  "Update from file…" on the row. A later download the source does serve
  clears the mark. On the wire: `manual_only` on a mod (domain.Mod), and on
  a skipped batch item `manual_only` plus `mod_url`, with the reason
  `core.ReasonManualDownload`. `manual_download` on an installed mod keeps
  its meaning — adopted in place by `lmm import`, which `lmm verify` reads —
  so an adopted mod its source serves is not mislabelled. The fact lives in
  a new `manual_only_mods` table (database migration 21).

- **A mod that has left its source's catalog is reported as gone, not as a
  failed update check (#539).** When a source no longer has an installed
  mod — the Icarus (Project Daedalus) catalog recreated three mods under new
  IDs on 2026-09-09 — every lookup of the old ID failed with the raw HTTP
  404, and `lmm update` (and the web UI's Updates card) failed the whole
  source's check, naming only the first such mod. Icarus now reads a 404 as
  "not in the catalog", checks every other mod, and reports every failure
  rather than the first. For any source that reports a mod it no longer
  has (Icarus, CurseForge), `lmm update` names each one with the way out —
  `lmm mod edit <id> -s <source> --to-source-id <new-id>` if it moved, or
  `lmm uninstall <id> -s <source>` — the `--json` report carries them in a
  new `catalog_missing` list, the web UI says so on the Updates card, and
  "Update selected" no longer fails because of them. `lmm update <id>` for
  such a mod, `lmm mod show`, and the full mod page's versions table say
  `mod <id> is not in <source>'s catalog` instead of the source's raw error.

- **Custom and Thunderstore sources report a mod that has left them as gone
  (#541).** Following #539, a custom `api` source whose `get_mod` endpoint
  answers 404 or 410 no longer fails the whole update check: the mod is
  listed as gone (`catalog_missing`) and every other mod is still checked.
  A `directory` or `manifest` source, and Thunderstore, used to skip an
  installed mod their listing no longer held, so it read as "up to date";
  they now report it as gone the same way. Only a listing that was actually
  read says so — a directory that could not be scanned or a manifest that
  could not be fetched is still a failed check, and a Thunderstore index
  past its refresh window (served because the refresh failed) marks
  nothing missing. `lmm mod show` and the web UI's versions table for such
  a mod say `mod <id> is not in <source>'s catalog` instead of a bare
  "mod not found".

- **Steam Workshop items Steam has already updated are no longer listed as
  updates (#538).** lmm compared Steam's newest revision of a tracked
  Workshop item against the revision it recorded when the item was adopted,
  so after Steam updated the items `lmm update` (and the web UI's Updates
  card) kept offering every one of them. The check now reads the revision
  Steam has actually installed from Steam's own workshop manifest
  (`appworkshop_<appid>.acf`), and `lmm update` and the web UI's updates view
  also record that revision — version and date — so the library, `lmm mod
show` and the web UI show what is really installed. Only those two fields
  are written; checksums and everything else on the row are untouched, and
  a profile entry follows unless it is locked. `lmm verify` reports a record
  Steam has moved past as `external_stale`, which `lmm verify --fix`
  corrects. A tracked item Steam's manifest no longer lists is never shown
  as an update: `lmm update` names it on its own line, the `--json` report
  carries it in a new `external_missing` list, and the web UI says so on
  the Updates card. If Steam's manifest cannot be read, lmm falls back to
  its recorded revision and says why (`warnings` in the `--json` report).

- **The activity bell's unread badge stays cleared (#537).** Opening the bell
  cleared the badge for a failed job, but going to another page (a mod's full
  page, search, setup) or reloading brought it back for the same failure,
  because each page's bell kept its own memory of what you had seen. The web
  UI now keeps one acknowledgement for the whole app, remembered in this
  browser's local storage (in memory only if storage is unavailable), and
  measured against the server's own finish time for the failed job rather than
  your computer's clock. A failure that finishes after you looked still raises
  the badge, and the running-job count is unchanged.

- **A failed update batch names each failed mod, and its readout no longer
  sits over the card's controls (#533).** After "Update all" with some items
  failing, the readout listed identical "This source doesn't let lmm download
  this file" entries that never said which mod was which, and it took the
  place of the Updates card's own "Update all". Every failed item now has a
  header with its name and the change that was attempted ("TrainerSpells,
  1.2 → 1.3"), and the explanation names the source and the mod ("CurseForge
  won't let lmm download the update for TrainerSpells…"); an item that failed
  for any other reason shows the engine's own text under the same header
  instead of only counting in the tally. The buttons keep their short labels
  but their accessible names carry the mod ("Update from file…: TrainerSpells",
  "Open on CurseForge: TrainerSpells"), and each acts on its own mod. The
  readout now takes a line of its own below the card's buttons - in the
  Updates and Health cards alike - and "Update all" / "Repair all" stay in
  place beside "Check again" instead of being replaced by it. `--json` / the
  `failed[]` entries of an update batch's result gain additive `from_version`
  and `to_version`.

- **Typing into a game's install path right after opening its editor no
  longer loses all but the first character (#532).** The editor panel moved
  focus to its Name field from an after-paint effect, so a field clicked into
  (or a test typing) in the first moments after the panel appeared had focus
  pulled away after one keystroke and the rest of the text went nowhere. The
  focus is now placed in the same commit that mounts the panel. This was also
  the cause of `TestE2E_FolderPicker_KeyboardOnly` timing out under `-race`.

- **A failed update's way out no longer disappears a few seconds after it
  appears (#531).** An update batch's job counts as "succeeded" even when
  every item in it failed, and the page hands a succeeded job's control back
  four seconds after it ends - taking with it the failed item's "Open on"
  link and "Update from file…" while the user was choosing the file.
  A readout that still carries something to act on or read now waits for you
  to dismiss it, exactly as a failed job's does: an update batch with a
  failed item, a repair that left a mod still failing, and a profile
  switch's recovery notice - and when you have left the page, the update
  batch's toast now reads as a failure ("1 applied / 1 failed") and stays
  too. A plain "Done" is still handed back on its own.

- **A game's install path can be changed (#528).** It was fixed once the
  game was added - a path mistyped at `lmm game add`, or a Steam library
  that moved, meant hand-editing `games.yaml`. Now
  `lmm game edit <id> --install-path <dir>` (and `install_path` in
  `PUT /api/v1/games/{id}`) sets it: "~/" is expanded, and the directory must exist. A mod path
  inside the install path moves with it, and a relative `--mod-path` in
  the same run is relative to the new one; a mod path outside it (a Proton
  prefix, Documents) stays where it is. With nothing deployed the edit is
  just a correction. With files deployed, or game files lmm replaced and
  backed up, lmm takes it only as a move of the whole folder: the old
  install path must be gone and every file it recorded - and every replaced
  file's backup target - must be at the same place under the new one; it
  then records the deployed files there, and restores the backups there.
  Anything else is refused with `GameInstallPathInUseError` (in the
  `--json` envelope's `details`: the counts, whether the old folder still
  exists, and each profile to purge first). Profile override files are not
  tracked, so after a move the next deploy writes them into the new folder;
  copies left in the old one are not removed. The same policy holds for
  every other writer of an install path: `lmm game detect`, `lmm init` and
  `POST /api/v1/games/detect` repairing a configured game found at a new
  path (a Steam library that moved) re-root it when it is a move, and
  otherwise leave that game exactly as it was and report it as a per-game
  finding - the detect result's new `refused` list, each with the same
  error and details - while the rest of the selection is still added; the
  command then exits with that error (409 on the wire).

- **The library's "Load order" heading no longer wraps, and the add-game
  toggle no longer stretches (#526).** The library table's heading read
  "LOAD / ORDER" on two lines in every font at 1280px and wider; it is now
  the one-word "ORDER" (the full "Load order" stays as its accessible name
  and hover title), which keeps the column compact. In first-run setup,
  "Add a game manually"'s "Pick an installed game…" / "Hide installed games"
  button ran the full width of the panel; it now sizes to its label, as
  "Choose archive…" does. The same form's "Add game" button now sizes to
  its label too, and its mod-loader fields (the select and, once a loader is
  chosen, version, runtime and bootstrap) take the same width as every other
  field instead of the panel's whole width. All of it is held by browser
  tests in all three stress faces.

- **The web UI holds its layout in whatever font your system uses (#521).**
  Its text is drawn in your system's own sans-serif, and the layout had only
  been checked in one of them: in a wider face (DejaVu Sans, Ubuntu's
  default, or a monospace) the omnibar's placeholder was cut off, a game's
  name, adapter and "Edit sources…"/"Edit loader…" in Setup's Games table
  broke across lines, a custom source's Download/Edit/Delete wrapped onto
  two rows, the library's heading broke across lines, and the add-game
  picker's long game names pushed its list past its box. The omnibar's instruction is now shorter ("Filter · Enter
  searches sources") and the search box never shrinks below it: where the
  top bar has no room for it — a wide font, a long game name — the bar
  wraps rather than clipping the text. Setup's tables size their columns to
  their content, so a value stays beside the button that edits it, an id is
  never split, and a table's actions are as wide as its widest row's
  buttons. The library's heading keeps its width, and a crowded toolbar
  wraps between its controls instead. The picker's game names are prose-shaped buttons that wrap
  between words, never inside one. Every layout check in the browser tests
  now also runs under a wide sans and a monospace face, so a layout that
  only fits the developer's font fails locally instead of on CI; a mod's
  slide-over test also now waits for the mod's own panel instead of reading
  its loading placeholder.

- **`lmm serve` no longer keeps serving a stale game set after a same-size
  `games.yaml` rewrite (#524).** Change detection compared only the file's
  size and modification time, so two writes inside one filesystem timestamp
  tick that left the byte count equal (swapping one path for another of the
  same length, as `lmm game edit` does) looked unchanged and were never
  reloaded; the #487 cache-path guard then reasoned over a stale
  `cache_path`. `ReloadGames` now fingerprints the file's content (SHA-256),
  at about 5 microseconds per check for a 25-game file, so it is exact with
  no timing window. The flaky hosted-CI failure of
  `TestSaveGame_CachePathChangeWithoutDeploymentAndManualEditRecovery` was
  this. Test-only, also from #524: the Setup E2E test
  `TestE2E_SetupGamesEditSourcesMapsAnExistingGame` now waits for the
  sources editor to close and the row's Sources cell to update, instead of
  text the still-open editor already satisfied.

- **Every release package now ships the third-party license notices (#522).**
  `lmm` compiles in a couple of dozen Go modules (cobra, the modernc SQLite
  stack, the YAML libraries and others) and embeds the vendored preact and
  htm browser libraries, but the archives, `.deb`/`.rpm`/`.apk` packages and
  the AUR package carried only lmm's own `LICENSE`, and the vendored files
  named no license at all. MIT, BSD and Apache-2.0 all require their notice to
  accompany a binary. A new `THIRD_PARTY_NOTICES` file at the repo root lists
  every shipped component with its version, SPDX id and full license text; it
  is generated by `make notices` from `go list -deps ./cmd/lmm` plus the
  vendored files (standard library only, no new dependency), and a drift test
  fails until it is regenerated after any dependency change. It ships at the
  archive root, at `/usr/share/doc/lmm/THIRD_PARTY_NOTICES` in the deb, rpm
  and apk packages, and at `/usr/share/licenses/lmm-bin/` in the AUR package,
  whose `license=` now names every id present. The vendored preact and htm
  files gained a license and copyright header and their upstream license text
  beside them. (htm is Apache-2.0, not MIT.)

- **Search results line up in columns (#520).** On the search page and in
  the omnibar's "From sources" rows, each row used to place its version,
  source, author and date wherever its own content left room, so a row with
  an author started its version further left than the rows around it. The
  results are now one grid: name, version, source, author, date (and, on
  the search page, downloads) and the actions each line up down the list,
  whether or not a row has an author or a date. A source whose search failed
  is a marked notice naming the source ("Search failed on …") rather than
  centred text under the list, and the search page's list uses the page's
  full width, as the library does. Four smaller layout fixes from the same
  review: navigation arrows (Prev/Next, Back to library, See all results,
  More info, the slide-over's steps) are drawn as an icon centred on their
  label instead of a fallback-font glyph that sat low; Archive import's
  "Choose archive…" is its own width instead of the panel's; the Setup tabs
  no longer change width when the bold active tab moves; and the attention
  cards' titles no longer have an extra 1em gap above them. A link drawn as
  a button (Setup's Download, "See all results") is no longer underlined.

- **Install and update times are stored as UTC RFC 3339, not Go's
  `time.String()` text (#515).** `installed_mods.installed_at` and
  `updated_at` were written as local-zone wall-clock text with the process's
  monotonic clock attached, such as
  `2026-10-01 13:30:57.086694056 -0400 EDT m=+1.598230846`.
  `ORDER BY installed_at` sorted that text, so mods
  installed from different zones or across a DST change listed out of order,
  the `m=` half leaked how long lmm had been running, and any other tool
  reading the database had to cope with the format. Both columns are now
  written as UTC with a fixed nine-digit fraction
  (`2026-10-01T17:30:57.086694056Z`), which sorts as the instant does.
  Migration 19 rewrites the existing rows on the next open, reading the
  `String()` form with or without its `m=` suffix, the zone-abbreviation
  and no-abbreviation variants, and SQLite's own `CURRENT_TIMESTAMP` text; a
  value it cannot read is left exactly as it was and logged. Reads accept
  every form, so a row the migration missed still loads. The other `DATETIME`
  columns are filled by SQLite's `CURRENT_TIMESTAMP`, already UTC and
  sortable, and are unchanged.

- **A manually downloaded mod no longer stays NO CHECKSUM forever (#514).**
  A mod whose author has turned off third-party downloads (CurseForge) is
  fetched by hand and imported, but the import recorded no checksum, and
  `lmm verify --fix` could only fill one by downloading the file again —
  which the source refuses — so every verify warned `NO CHECKSUM` and the
  repair failed every time. `lmm import <archive>` now records the archive's
  md5 for the file it resolves, as a download does, and `lmm import` scan
  mode records the adopted file's md5 in copy mode. When `--fix` meets a
  file its source won't serve, it fills the checksum from the mod's own
  complete cache entry without downloading anything and says so ("Checksum
  filled from the cached files (the source won't serve this file)"); a
  locked mod qualifies too, since its own cache entry moves no version. An
  existing install's checksum fills on the next `lmm verify --fix`. Only
  when the cache entry is missing or incomplete does the warning stand,
  and every failed verify re-download now names the mod's page ("Download
  it manually from: …", and `mod_url` on the finding in `--json`). The
  failure text no longer repeats itself: "getting download URL:" was
  added by the CurseForge client, its adapter and core, and is now added
  once, by core. Three metadata-only writes that silently dropped every
  stored checksum now keep them: `lmm import` scan mode's metadata
  backfill, `lmm mod edit` without a re-link, and `lmm profile switch`
  copying a mod's row from another profile.

- **`lmm search --limit` above a source's page cap fills the limit (#511).**
  `lmm search -g wow auctionator --limit 100` returned 51 hits with
  `has_more: true`: CurseForge serves 50 rows a page and says so, but the
  exact-name hit #503 adds in front of the first page made it 51, which the
  paging guard read as a source that cannot be paged safely, so the search
  stopped after one page. A source that names the page size it serves may
  now return extra rows on a page without ending the fill; a hit repeated on
  a later page is kept once; a page that adds nothing new stops the fill;
  and `--source` pages a limit exactly as the all-sources search does (it
  asked for one page before). Up to 10 pages are fetched per source,
  stopping at the limit or when the source has no more, the combined list
  is ordered before it is cut to the limit, and cancelling stops between
  pages. `total_results` counts the unique hits fetched and `has_more`
  stays true while any source might hold more.

- **Search ranks name matches after the exact match, and CurseForge
  relevance asks for Popularity (#509).** `lmm search -g wow auctionator`
  returned Auctionator first and then 50 add-ons that only mention it in
  their summary, in arbitrary order: measured against the live CurseForge
  API, its unsorted default put none of the 50 hits' names near the query,
  while Popularity order, descending, put Auctionator first with 18 name
  matches behind it. CurseForge's relevance search now sends
  `sortField=2&sortOrder=desc` (the explicit `--sort` values are unchanged),
  and relevance ordering in core is tiered for every source: a name that is
  the query, then names that contain it (ignoring case and punctuation, as
  the exact rule does) or contain all of its words, then everything else,
  each tier in the order the sources returned it. `--sort updated`,
  `downloads` and `popular` still lead with the exact match and are
  otherwise unchanged. #503's slug lookup still finds an exact-name mod that
  is not on the first page.

- **`lmm install <query>` orders its results like `lmm search`, and `-y` no
  longer installs a guess (#512).** The install picker listed a source's raw
  order, so the mod named exactly like your query could sit behind fuzzier
  hits, and `-y` installed whatever came first. The picker now follows
  search's ordering (the exact-name match first, then `--sort`), and
  `lmm install --sort relevance|updated|downloads|popular` is new, with the
  same completion and help as `lmm search --sort` (date sorts are newest
  first). **Behaviour change for `-y`/`--yes`:** with several results it
  installs only a mod whose name is exactly the query; when none is, it
  installs nothing and refuses (exit code for "confirmation required"), naming
  up to 10 candidates with their ids and the `--id` remedy - under `--json` as
  `details.candidates`. A single result is still installed as before, and
  `--json` without `-y` is unchanged.

- **CurseForge versions that aren't dotted no longer show as blank (#510).**
  Search, `lmm mod show` and the update check read a CurseForge file's
  version by looking for a dotted number (`1.2.3`), so a mod versioned by a
  build number or a git-describe label — Auctionator's files are `339` and
  `339-1-g23f0261` — showed an empty VERSION, and its update was never
  offered because the check skips a file it can't put a version on. A dotted
  version is still read first (`jei-1.20.1-15.3.0.4` is `15.3.0.4`). When
  there is none, the file's display name is the version if it is a bare
  label (one token, no spaces, starting with a digit or `v` and a digit),
  otherwise the label after the mod's name in the file name
  (`Auctionator-339-1-g23f0261.zip` is `339-1-g23f0261`); a prose name such
  as "Auctionator for Classic" is never taken as a version. Installs record
  the same version. Any CurseForge game gets this; nothing is specific to
  one. A mod installed before the #504 fix can still record a stale version
  (Auctionator's says `8.3.1.0`, a 2020 file, for an install of `339`); the
  next `lmm update` rewrites it.

- **CI browser tests give Chromium longer to start (#508).** On a hosted
  runner busy with the `-race` serve suite, Chromium could take more than
  chromedp's default 20 seconds to print its DevTools address, failing an
  unrelated browser test with `websocket url timeout reached`. The E2E
  harness now allows 60 seconds, the same ceiling as every browser step; a
  prompt launch is unaffected.

- **The search page forgot its tag filter after an install (#506).** The
  web UI's search page re-runs its search when a job (an install, say)
  finishes, and that re-run dropped the active tag filter — and the page
  number and category too, in one of the two places that re-ran it — so
  installing from a tag-filtered search silently widened the list. Every
  re-run now keeps the page, category, source, tags and sort being shown.

- **The NexusMods update check follows the whole file-update chain (#507).**
  When an author superseded a file more than once (A -> B -> C), the check
  mapped the installed file one hop to B: if B had since been deleted it
  advertised a file that no longer exists, and if B was merely archived it sent
  the user to a stale file instead of C. It now walks the chain and advertises
  the last file the mod still lists, never advertises an unlisted file (a mod
  whose successors are all gone only updates when its version is newer), stops
  at a cycle, and, where an update branches, follows the newest upload (highest
  file id when times are missing). The reported version and changelog come from
  that final file.
- **An update could install a different file than the one it advertised
  (#505).** When the file an update named was no longer in the source's file
  list, applying it fell back to any file carrying the new version's label,
  but one label covers several builds: CurseForge publishes the same version
  for its Forge, Fabric, NeoForge and Quilt files and for each game flavor.
  An update offering the Forge build could therefore install the Fabric one
  without a word. Now, if the source no longer lists a file the update check
  named, the update fails instead of guessing; it applies to every source and
  every game. The same happens when an installed file is gone with nothing
  naming its successor and several files under the new version could replace
  it (same category, where the source sets one). If exactly one could, it
  still installs, as before. The error names the missing file and lists
  every file under the new version. To recover, re-run `lmm update` so the
  check names a file that exists, or pick a file explicitly with
  `lmm install --source <source> --id <mod> --file <file-id>`. `--json` and
  the web UI's failed update job carry the same information as data
  (`missing_file_ids`, `advertised`, `candidates`).

- **`lmm update` offered CurseForge downgrades as updates (#504).** For
  mods whose files CurseForge classifies by game flavor (WoW Retail, Classic
  Era, a Minecraft version family, ...) or by mod loader (Forge, Fabric,
  NeoForge, Quilt, ...), the check took the first entry of CurseForge's
  `latestFiles` as "the latest" — but that list is the newest file of _each_
  flavor and loader in no particular order — and reported any version that
  merely differed, so Questie, TomTom, RareScanner and Leatrix Plus were
  "updated" to versions years older, and a Forge install could be offered a
  Fabric build. The check now picks the newest upload (ties to the higher
  file id) among the files that match the installed file on every dimension
  the mod's `latestFilesIndexes` classify by — game flavor and mod loader,
  for any CurseForge game; a loader of "Any" (or none reported) on either
  side matches everything, and games that report no loaders are unaffected —
  and calls it an update only when its file id is greater than the installed
  one; a beta or alpha is not offered over a release install. Files that
  only `latestFilesIndexes` names (CurseForge's `latestFiles` is a short
  list, so a busy multi-loader mod's newest file for one loader and game
  version is often index-only) are candidates too, at no extra request. An install
  superseded by a newer file is not listed in the index, so for a mod whose
  index spans more than one flavor or loader in that state the check makes
  one extra lookup of the installed file to learn them (a failed lookup
  reports the mod as skipped rather than guessing). An install with no
  recorded file ids is compared by version and never offered an older one.
  The update names the exact file it advertised, so applying it installs that
  file; to make that reliable the CurseForge file listing now covers every
  page of a mod's files rather than only the API's first 50 (which also fixes
  installing an older version of a mod with more than 50 files). The version
  shown by search and `mod show` follows the same newest-file rule.

- **The web UI's notifications dropdown ran off the left edge of the screen
  (#502).** On Setup, search and the full mod page the activity bell sits near
  the left of the header, and its tray was anchored to its right edge, so the
  26rem tray was cut off past the viewport. That anchor assumed the bell is at
  the far right of the top bar. Every dropdown (the activity tray, the game and
  profile pickers, "Add mods") is now placed by measuring it when it opens: it
  keeps its default side when it fits, opens toward the side with room when it
  does not, is slid inside the viewport when neither side fits, and is placed
  again if the window is resized while it is open. Menus are also capped to the
  viewport width, so a phone-width window works.

- **The web UI's search had no way to page through results (#500).** The
  omnibar's "From sources" list is capped at 20 rows and never pages, and
  the paged search page (`/g/<game>/<profile>/search?q=`) — which has
  Prev/Next — could only be reached by typing its address. The fan-out now
  ends with a "See all results" link to that page for the same query. The
  report that results did not match an edited search term could not be
  reproduced: re-submitting an edited term replaces the rows (pinned by
  an end-to-end test); a real-name mod missing from the first page is
  CurseForge's own ranking, tracked in #503.

- **The deploy indicator no longer claims "Deployed" before the page
  knows (#498).** The web top bar read "Deployed" for as long as the mod
  list was still loading, then switched to "N changes undeployed" and moved
  the Deploy button. It now shows nothing until the list has arrived.

- **Profile attention waits for the installed-mod read (#498).** The web
  card now computes profile drift only after both status and mod documents
  arrive, so slow hosted or local reads cannot briefly offer the wrong
  repair. Browser convergence checks wait for durable end state, and the
  games reload memo regression uses a reliably changed file fingerprint.

- **Final v2 stabilization recovery fixes (#497).** A same-version reinstall
  with a missing cache now reconciles old-only deployed files from recorded
  ownership after the repaired install commits, retaining records for paths
  it cannot safely remove. Public game and loader queries return independent
  nested data, and profile creation/purge recovery commands in core, CLI and
  web output explicitly name the selected game.

- **Full Trunk validation is clean again (#493).** The lint gate now checks
  write and close errors where they can affect results, removes obsolete
  helpers, and formats the web favicon. Its Pinact integration uses the
  compatible adapter/tool pairing while the adapter's v5 long-flag update is
  pending, without broad diagnostic suppression.

- **CI browser tests use a supported sandboxed Ubuntu runner (#496).** The
  test workflow runs on Ubuntu 22.04, where hosted Chromium can start with its
  normal sandbox; browser coverage and assertions remain enabled. The workflow
  also explicitly has read-only repository permissions.

- **Workshop persona lookups no longer delay mutations (#491).** Install,
  update, and re-link metadata reads use a cached author name when available;
  a live Steam Community lookup now runs only for a mod detail or search read.

- **Custom manifest and API sources can report each downloadable file's date
  (#490).** A manifest file may carry `updated_at`, and an API source may map
  `uploaded_at`; valid RFC 3339 values reach the install picker while missing
  or malformed values remain unset.

- **CLI tables align Unicode text by terminal display width (#489).** Search,
  list, update, profile, snapshot, source, and the other command tables now
  keep their later columns aligned for accented, Cyrillic, CJK, and other
  multi-byte cell text while preserving the existing ASCII layout.

- **One-mod uninstalls name files stranded by a `mod_path` move (#488).**
  When an uninstall leaves a target mod's older deployment records for the
  profile purge that can safely remove them, its preview and result now say
  how many and name `lmm purge -p <profile>`. A deploy-direction refusal for a
  missing profile file now names `lmm profile create <profile>` rather than an
  impossible switch, followed by the purge for the stale profile rows that
  still own the game directory.

- **The web purge result now names files it left behind (#478).** Finished
  purge jobs show each user-owned file lmm no longer tracks (including the
  reason and its former `mod_path`), each file another game still records,
  and the count removed under an earlier `mod_path`.

- **A partly failed profile import now exits unsuccessfully (#485).** When
  `lmm profile import` saves the profile but cannot install every requested
  mod, it keeps the completed result and its per-mod failures but returns a
  non-zero typed incomplete error. `--json` carries that same result in the
  error envelope, and the web import job now ends failed instead of claiming
  success.

- **Changing a game's `cache_path` requires a purge (#487).** `SaveGame`
  refuses the change while any profile has deployed files and names each
  profile's purge command. This keeps existing symlinks tied to their old
  cache root until they are removed. If `games.yaml` was changed manually,
  restore the old cache path, reopen lmm, purge, and then make the change.

- **Game queries cannot bypass the `mod_path` move guard (#480).** `GetGame`
  and `ListGames` now return independent copies, including source mappings
  and loader settings. `SaveGame` keeps its own copy, so later caller edits
  cannot change the live game before the deployment safety check runs.

- **`lmm profile sync` preserves explicitly disabled mods that have never
  been downloaded (#479).** An imported profile can deliberately record a
  switched-off mod with its version, selected files and load-order position
  before lmm has a local row for it. Sync now keeps that desired state rather
  than silently removing it; unmarked references with no installed row are
  still cleaned up as before.

- **Forced same-version reinstalls recover a missing cache entry (#477).** If
  an installed mod's cache entry has been removed, `lmm install --force` now
  treats it as nothing to snapshot and re-downloads it. A present cache entry
  with a real I/O error is still refused rather than silently treated as gone.

- **The web uninstall planner reports an unknown profile mod as HTTP 404
  (#484).** `POST /api/v1/plans/uninstall` now preserves the core not-found
  identity behind its established error text, so an ordinary missing mod no
  longer looks like a server failure.

- **`lmm mod edit` keeps deployed-file ownership attached when relinking a mod
  (#482).** The installed identity and its deployment records now move in one
  database transaction, preserving file fingerprints and recorded mod paths.
  Uninstalling the relinked mod removes its tracked files. A relink onto an
  already installed identity is refused. For records orphaned by an older
  relink, `lmm verify --fix` drops the records and leaves the files untouched.
- **Cancelling a purge now stops it instead of reporting a partially removed
  mod as purged (#481).** `lmm purge`, `deploy --purge`, and the other flows
  that share the purge engine return the cancellation immediately, do not run
  that mod's success path, and retain its installed/profile ownership plus the
  deployed-file rows a rerun needs to finish safely. A CLI interrupt therefore
  exits 2 rather than printing a successful purge summary.

- **A deploy no longer replaces a file or directory you put where lmm had
  deployed a symlink (#483).** Redeploy, `deploy --purge`, update, rollback,
  profile switch/apply and `verify --fix` now leave that path untouched and
  warn that lmm treats it as yours. The check uses the method recorded on
  every profile that claims the path, so a regular file another profile
  deployed by copy or hardlink is not mistaken for a replaced symlink.

- **A mod imported without a version no longer reads "vunknown", and a mod
  with no author no longer prints an empty `Author:` (#459).** `lmm import`
  records an archive whose name carries no version at the version
  `unknown`, and `lmm mod show` printed `Installed: vunknown`,
  `lmm mod set-update --pin` printed `(vunknown)`, and the `mod show`
  header ended in `Author:` with nothing after it. Every CLI line that
  labels a version now treats that placeholder as no version at all —
  `Installed (profile: default)`, a pin with no version in brackets,
  `is already up to date.` —
  and the `mod show` header leaves out a version or author it does not
  have. `lmm list` and `--json` still show `unknown`, which is what lmm
  records.

- **The web UI's install confirmation lists the dependencies it switches
  back on (#448).** Installing a mod whose dependency the profile has
  switched off turns that dependency on again; the confirmation now says so,
  by name, before you confirm — as the CLI does.

- **The web UI's Games table no longer shows `generic-files` for a game
  whose adapter lmm refuses (#449).** The cell names the configured adapter,
  marked **refused**, with lmm's reason and the command that fixes it; the
  game's loader panel shows the same.

- **The web UI's profiles modal and plans follow the active-profile rules
  (#463).** The active profile no longer offers **Delete**, and says why; a
  non-active profile's purge is **Clean up…**, previewing the files it will
  remove and each file it keeps with the reason ("kept your file; lmm no
  longer tracks it" for one that is yours). The modal shows the profile
  listing's warnings, the sync preview shows the mods it keeps and why, and
  a switch in a game with no single active profile says it only marks the
  target — before you confirm and again when it finishes, with the commands
  that complete it.

- **The web UI reports a game whose adapter lmm refuses as that refusal,
  not a server error (#461).** Deploy, install, updates, profile apply,
  profile sync, mod edit, adopt and archive import on such a game used to
  fail their plan with a 500; they answer 409 with the refusal now, and the
  confirmation dialog shows lmm's sentence and where to fix it (the
  game's `games.yaml` entry, or `lmm game edit <game> --adapter <name>`),
  with nothing to confirm.

- **A copied or hard-linked file you replaced is no longer deleted (#466).**
  Under `link_method: copy` or `hardlink`, a purge, uninstall, `lmm mod
disable`, rollback, profile switch or apply, and `lmm verify --fix` deleted
  whatever sat at a deployed path - your own file included, with no backup.
  lmm now records a checksum of every copy it deploys and compares before it
  removes anything: a file that changed is left in place and reported
  ("... was left in place: its content changed after lmm deployed it, so lmm
  treats it as yours"), and a purge stops tracking it. A deploy does not
  write over it either, and says how to take the mod's version back (delete
  the file, deploy again). `lmm verify` reports it as a new
  `deployed_modified` row, which `--fix` leaves alone. A file lmm cannot
  read to compare is kept too, with its record. Files deployed before this
  version have no checksum yet: they are compared with the mod's cached copy
  instead, and only when that copy is gone too are they removed as before,
  reported once per run as "removed unverified (deployed before checksums
  were recorded)"; they get a checksum on their next deploy. The purge's
  `--json` document carries the reason in each kept path's new `note`.
  On vfat, exFAT, NTFS and FUSE mounts (a Steam Deck SD card) lmm always
  compares content, since a size and timestamp prove nothing there. lmm no
  longer writes through a link it did not make (a copy deploy used to
  overwrite whatever your link pointed at, outside the game directory), nor
  replaces a file it could not back up first: both are left in place, said
  so, and shown by `lmm verify` as `deployed_blocked`. Redeploying a
  hard-linked mod by copy no longer empties the mod's cached file. A file a
  purge left as yours that a later deploy sets aside is reported, and `lmm
purge` puts it back. With two games sharing a directory, purging both no
  longer deletes a file you changed; `lmm import` over a file you changed
  says so and counts only the files it wrote (#476); and a hard link you
  edited in place names `lmm install --force` as the way back. A copy deploy
  now writes a new file and moves it into place, so the directory must be
  writable, and a replaced file is a new file with the mod file's
  permissions, owned by you (the old file's extended attributes and ACLs are
  not carried over).
- **Changing `mod_path` by hand no longer strands deployed files (#451).**
  lmm now records the `mod_path` each file was deployed under. After a
  `games.yaml` edit made with files deployed, `lmm game show`,
  `lmm game list`, `lmm status`, `lmm verify` and the web UI say where the
  files are and what `mod_path` is now, and every deploy refuses until you
  either set it back (`lmm game edit <game> --mod-path <old path>`) or run
  `lmm purge`, which now removes the files from where they were deployed
  (`--json`: `removed_paths`, and `mod_path` on a kept path). Before, a
  deploy there quietly took the files' records over and left the files
  behind for good. `lmm game edit --mod-path` also names the old directory
  when it refuses a move, and always allows moving back to it. The
  mod_path problem document gains `deployed_under`. `lmm purge` still
  clears those files when no mod is left installed, and its preview names
  each one (plan `--json`: `stranded`). `lmm profile apply`, and the dry
  runs of `profile switch`, `profile import`, `lmm import` and `snapshot
restore`, refuse before changing anything, and the web API answers the
  refusal with 409 instead of 500.
- **`lmm source index prune` keeps an index a truncated `games.yaml` hides
  (#468).** A `games.yaml` cut off in the middle of a Thunderstore
  community slug still reads as valid, so the index the game really uses
  looked unused and was deleted (and re-downloaded on the next search). An
  index whose name extends a mapped slug that has no index of its own is
  now kept, and the prune says why; `--all` still removes it. A cut that
  drops a game's mapping entirely, or shortens it to a slug that happens to
  have its own index, is caught too: while a game still installs mods from
  the source (or a profile lists one) and games.yaml maps it to nothing, or
  to the start of an index's name, that index is kept.
- **A downloaded BepInEx archive's layout warning reaches `--json` (#464).**
  Installing a BepInEx-shaped archive into a game whose `mod_path` is not
  its install path was never silent - with no BepInEx it is refused, and
  with BepInEx installed it deploys as packaged with a warning naming the
  steps that make lmm lay it out - but on the download path that warning
  reached only the terminal. `lmm install --json` and `lmm deploy --json`
  now carry it in `warnings`.
- **A profile that is not active no longer writes the live game directory
  (#462).** A game has one game directory, and it holds the active profile's
  mods. `lmm install`, `lmm update`, `lmm update rollback`, `lmm mod enable`,
  `lmm import` (an archive, or a scan) and `verify --fix`'s repairs that
  deploy the verified profile's own mods now refuse another profile, before
  anything changes, naming `lmm profile switch <name>` — at the plan and
  again when it is applied; the web UI answers the same refusal with `409`.
  `lmm uninstall -p <other>` and `lmm mod disable -p <other>` still work, and
  now remove only the files that profile alone recorded deploying, leaving
  anything the active profile, another profile or another game uses, or a
  copied file you changed (#466) — and say which, and why. A file that
  profile deployed under an earlier `mod_path` is left for `lmm purge`
  (#451). `lmm profile import` of a profile you are not
  switching to records its mods (downloading what the cache lacks) and
  deploys nothing; the preview, the prompt and the summary say so. `lmm
snapshot restore` no longer guesses which profile is active when none is
  marked: it refuses, as deploy does. A game whose profile files do not say
  which profile is active refuses all of these the same way.
- **Repairing a configured game with `lmm game detect` keeps its profiles
  (#465).** Selecting an already-configured game in `lmm game detect`, `lmm
init` or the web UI's detect used to reset its default profile to
  `mods: []`. A repair now changes the game's paths and sources only, and
  creates a default profile only for a game that has none.
- **A mod whose files could not be taken down is no longer reported as
  disabled (#471).** When `lmm profile apply` or `lmm profile switch` could
  not remove a mod's files, it still recorded the mod as disabled. The mod
  now keeps its record, is listed among the failures (text and `--json`),
  and the command exits non-zero; the next apply tries again.
- **Every `mod_path` "files are deployed" refusal can now be cleared by the
  commands it names (#469).** A deployed-file record of the active profile
  with no installed mod behind it is now a `lmm verify` finding
  (`orphaned_record`), and the refusal names `lmm verify --fix`, which drops
  the record and leaves the file where it is. A file you put where lmm had
  deployed a link is kept by `lmm purge`, which stops recording it and says
  so. A file another profile recorded for a mod the active profile lists at
  a version that no longer ships it is removed by that profile's purge
  instead of being kept forever, and the purge names the mod. `lmm verify`
  now also reports an installed mod whose cache entry is gone
  (`missing_cache`). `Service.SaveGame` refuses a `mod_path` move under a
  live deployment, as every other path does (#451).
- **`lmm profile import --no-install` says what it did with each mod
  (#472).** It printed "will be added" for a mod and then "Skipped
  installing" it. Each pending mod now gets one line: recorded in the
  profile, not installed or deployed.
- **`lmm mod edit` and `lmm import` report the files they left for another
  game (#476),** once, in text and in `--json` (and in the web UI's job
  result), instead of leaving the warning to surface on a later command.

- **lmm writes a profile to its own file, safely, and keeps what you wrote
  in it (#441).**
  - A profile copied by hand (`default.yaml` → `vanilla.yaml`, `name:`
    unchanged) was written back to **`default.yaml`** by every change to
    `vanilla` — overwriting default's own mods, disabled markers and
    `is_default` — and read as `default` by every command that used its
    name. A profile is now the file it lives in: lmm reads and writes it
    under its file name (and its game's directory), and `lmm profile list`
    warns while the file's `name:` says otherwise.
  - A save truncated the file before writing it, so a crash or a full disk
    could leave half a profile. Every write now goes to a temporary file
    that is renamed into place.
  - Every save rebuilt the file from scratch: comments gone, `~/` hook
    paths expanded to this machine's home directory, eight `null` hook
    keys added, flow style, indentation and the `overrides:` block
    rewritten. A save now edits the file in place, changing only the text
    of what changed, and checks that the result reads back as the intended
    profile before writing it. A layout it cannot edit that way is
    rewritten whole, as before, but the file as you wrote it is kept beside
    it as `<name>.yaml.bak` — or `.bak.1`, `.bak.2`, …: an existing backup
    is never replaced, and a `.bak` that is a link is never written through
    — and lmm prints where it kept it; a profile the YAML encoder cannot
    write so that it reads back is refused rather than saved unreadable. A
    rename keeps the file's text too. Switching a mod back on removes the
    `disabled:` key from a one-line `{…}` entry too, rather than writing
    `disabled: false` into it.
  - A writable profile in a directory lmm cannot create files in is still
    saved: in place, as before this change, with a warning that the save
    was not atomic.
  - The one-time upgrade step that records mods you disabled before the
    upgrade (#431) relied on lmm's next save rewriting a profile it could
    not edit in place. Saves keep your layout now, so it rewrites such a
    file itself — whole, with the original kept as above, naming both —
    instead of leaving it for a switch that would turn those mods back on.

- **A hand-edited config file can no longer crash lmm at startup (#452).**
  A `games.yaml`, `config.yaml` or source definition holding a construct the
  YAML decoder panicked on (a merge key over a mapping keyed by a mapping,
  found by fuzzing) stopped every command — `lmm serve` included — before
  it did anything. lmm now uses `go.yaml.in/yaml/v3`, the maintained
  continuation of `gopkg.in/yaml.v3`, which reports that construct as an
  error, and reads every YAML document — those three, profiles, a manifest
  source's document and `steam-games.yaml` — through one guard that turns
  any decoder panic into an error. The error names the file.

- **A mod listed twice in a profile reads the same everywhere (#457).** lmm
  never writes a duplicate, but a hand edit can, and every command already
  decided such a mod by its **first** entry — `lmm update`'s lock check
  included. The deploy preview reported the lock from the last entry and
  `lmm list` (and the web UI's library) from any entry, so a mod could be
  shown as locked while `lmm update` treated it as unlocked, or the other
  way round. Both now read the first entry. `lmm deploy` also deployed such
  a mod once per entry, and a load-order change moved the **last** entry
  and dropped the others — which could unlock, lock or switch the mod back
  on. A deploy now handles it once, and a reorder moves the first entry and
  keeps the rest.

- **A game always has exactly one active profile (#446).** `lmm profile
import --force` over the active profile's name cleared its
  `is_default: true`, leaving the game with no active profile, so every
  command that asks which profile is live fell back to a guess. An import
  that replaces a profile now keeps its active flag. The other ways lmm
  could leave a game with none, or two, are closed too:
  - re-running `lmm game add` or `lmm game detect` on a game whose active
    profile is not `default` resets `default` without marking it active;
  - `lmm profile delete` (and the web UI's Delete, which answers `409`)
    refuses the active profile — its mods are the ones in the game
    directory — unless it is the game's only profile and has nothing
    installed; switch to another profile first;
  - `lmm profile switch` and set-default mark the new profile before
    unmarking the old one, so a failed write never leaves none, and one
    that leaves two says so. A switch also checks, before it deploys
    anything, that it can write both profile files: one it could not write
    used to leave the new profile's files live with the old profile still
    marked active.

  A game's first profile is now created active, whether by `lmm profile
create`, `lmm profile import` or an install that makes it.

  A game a hand edit left with none marked, or several - or with a profile
  file lmm cannot read, which could be the active one - is reported by
  `lmm profile list` on stderr (and in its `--json` document's
  `warnings`). lmm no longer guesses which profile is active there: `lmm
deploy`, `lmm purge`, `lmm profile delete`, `verify --fix`'s re-links,
  a mod_path move with files deployed (`lmm game edit --mod-path`, and
  detection's repair of a configured game) and the web UI's equivalents
  (`409`) refuse, name the cause and point at `lmm profile list`. A guess is what let a typo in the active profile's
  file turn `lmm purge -p <other>` into a full purge that deleted the
  active profile's files. A game with a single profile file counts that
  profile as active, marked or not. `lmm profile switch <name>` is the way
  out: an unreadable profile file refuses it too, but with none or several
  marked it only marks `<name>` active — nothing is deployed or removed —
  and says that the game directory may still hold another profile's files:
  run `lmm profile apply <name>` to deploy its mods, then `lmm purge -p`
  for each other profile it names, which clears only the files that
  profile recorded and keeps what `<name>` uses.

- **`lmm deploy` acts for the active profile only, and `lmm purge` of
  another profile removes only what that profile put there (#445).** A game
  has one game directory, and it holds the active profile's mods.
  `lmm deploy -p <other profile>` deployed that profile's mods beside them;
  it — and the web UI's Deploy, which answers `409` — now refuses any
  profile but the active one, names the active profile and points at
  `lmm profile switch`, which makes a profile active and deploys it.
  `lmm purge -p <other profile>` removed every file that profile's mods
  could have put there, including ones the active profile deployed. It now
  removes only the files that profile recorded as deployed and nothing else
  still claims, so files a non-active profile put into the game directory
  (an `lmm import -p`, or a deploy before this fix) can still be cleared. A
  file stays — and the plan, `--dry-run` and the result all list it, with
  why — when the game hands it to you after its first deploy (a BepInEx
  config file, which such a purge deleted even where an ordinary purge
  keeps it); when another profile, or another game whose mod directory
  holds it, records it too; and when the active profile lists its mod,
  which covers the files a v1.30.1 switch between two profiles sharing a
  mod left live with no record under the new profile. Only in that last
  case does the purged profile keep its record, the file's only claim to
  be lmm's — even where another profile or game records the file as well,
  unless that record is the active profile's own or is for a mod the
  active profile lists: any other claimant's purge would not keep the
  file, so the file would be deleted from under the active profile (a
  v1.30.1 import gave each profile its own key for one archive, two mods
  can ship one file, and two games can share a directory). A config file is yours, so like an ordinary purge it stops
  tracking it ("Kept your file; lmm no longer tracks it"); a file someone
  else records stays theirs to track, and their own purge decides it. A
  record of a file that is already gone goes as well. So every purge
  `lmm game edit --mod-path` names can clear what it counts: two profiles
  recording one file used to keep it for each other, and the edit stayed
  refused with nothing left to purge. A profile whose only records are
  such files is still purged. A file it
  could not check (in a directory it cannot read, say) keeps its record
  and is reported instead of being counted as removed, and a file it
  could not remove is a warning rather than a `--verbose` note. Such a purge runs no hooks, keeps
  the mod records, and refuses `--uninstall`. The web UI's per-profile
  Purge does the same. A plan made before the active profile changed is
  refused when applied.

- **`lmm profile apply` deploys a mod another profile already has, rather
  than fetching it (#445).** A mod the profile lists with no row of its
  own was fetched from its source even when another profile of the game
  had it at the listed version in the cache. A local mod has no source, so
  the apply failed with "source not found: local" — and that apply is the
  step `lmm game edit --mod-path` names to record a file a v1.30.1 switch
  left live under another profile's record. Such a mod is now deployed
  from the cache and the profile gets its own row, with the other row's
  checksums, as `lmm profile switch` and `lmm profile import` already do.
  That row is the profile's own: its link method, the `notify` update
  policy and no update history, never the other profile's (an `auto`
  policy used to be copied across). The plan, `--dry-run` included, shows
  the version picked and whose cache it comes from
  (`+ Mod (id) v2.0, from profile survival's cache`), and the game's
  adapter has its say on such a mod as on the profile's own. A mod whose
  listed version is not in the cache, or with another version live, is
  still fetched.

- **`lmm profile apply` acts for the active profile only (#462, for
  apply).** An apply deploys, and the game directory holds the active
  profile's mods, yet `lmm profile apply <other profile>` deployed that
  profile's mods beside them — since the change above, even offline, for
  any mod another profile has in the cache. It is now refused like
  `lmm deploy -p <other profile>`: it names the active profile and points
  at `lmm profile switch`, which makes a profile active and deploys it; a
  game whose profile files do not say which profile is active is not
  applied at all. The web UI's Apply answers `409` for both. A plan made
  before the active profile changed is refused when applied.
  `lmm profile import` no longer suggests applying a profile that is not
  active to install the mods it skipped; it names `lmm profile switch`.

- **`lmm profile apply` no longer says "Applied" when a mod inside it
  failed (#470).** A mod the source could not resolve, or could not
  download, was reported on its own line and the run still ended with
  `✓ Applied profile` and exit status 0; a mod whose deploy failed as it
  was switched on was only a `--verbose` note. The apply still carries on
  with the rest, but a run with any failure now ends with
  `✗ Profile <name> was not fully applied: N mod(s) failed.`, an error
  naming each failed mod and why, and a non-zero exit status. Under `--json` the error
  envelope's `details` is the whole result, and the result gains
  `outcomes`: what the apply did with each mod — `disabled`, `enabled`,
  `installed`, `replaced` or `failed`, with the version, the reason for a
  failure, and `from_profile` for a mod deployed from another profile's
  cache. The web UI's Apply job fails with the same message.

- **lmm never removes or replaces a file another game records (#473).**
  Two games can share one mod directory. `lmm purge` of the active
  profile, `lmm uninstall`, a deploy (`lmm deploy`, a switch, an apply, an
  update) and `verify --fix` ignored the other game's records: `lmm purge
-g sky` deleted a file `sky2`'s active profile had live — under `copy`,
  the user's edited copy, for good — and the `lmm game edit --mod-path`
  refusal's own commands could do the same. Only the purge of a profile
  that is not active already kept such a file. Every removal and every
  overwrite now leaves it exactly as it is and says so: `lmm purge` lists
  it (`Left in place (still recorded by game sky2): Data/a.esp`, and in
  `--json`'s `kept`), and the other flows warn
  (`Data/a.esp was not replaced: game sky2 records it too, …`). A deploy
  still records the path for its own profile, so the other game's purge
  keeps the file in turn; a purge drops its profile's record, leaving the
  file to the other game. lmm refuses to change anything when it cannot
  read those records.

  The mod_path refusal follows. A file the active profile lists that the
  other game's **active** profile keeps (its own record, or one of a mod
  it lists) is that game's: the purge of the profile that recorded it here
  drops its record, and no `lmm profile apply` is named for it before the
  move; the refusal names one after it (`apply_after_move`), which deploys
  the mod into the new directory when the active profile has no row of it
  yet — `lmm deploy` alone deploys only rows. A file only
  another game's **non-active** profile records is named first — the
  refusal lists `lmm purge --game <other> --profile <name>`, which keeps the
  file and lets go of it, before the apply that records it here (and
  `--json`'s `release_first` lists those profiles). When lmm cannot tell
  which profile of that other game is active, the move is refused with
  that instead of naming a purge that could be the other game's whole
  deployment.

- **The mod_path refusal names `lmm profile apply` when the active
  profile's document has moved on (#445).** A file the active profile
  lists, recorded only by another profile, was treated as the active
  profile's whenever the active profile recorded the same path under any
  mod — including one its document no longer lists (you swapped one mod
  for another that ships the same file and had not applied the change).
  The refusal then named no apply, its purges cleared every record, and
  the listed mod ended the move undeployed with no warning. Such a record
  now counts only when the document lists its mod, so the refusal names
  the apply that deploys and records the listed one.

- **The mod_path refusal says what really blocks a listed version
  (#445).** For a mod the active profile lists at a version no apply can
  deploy, the refusal blamed the cache ("the cache holds it only at 1.0,
  2.0") even when the cache held the listed 2.0 and the real blocker was
  another profile's live 1.0, which an apply can only replace by
  downloading 2.0. It now says so — `(the cache holds it, but profile p has
it deployed at 1.0, which only a download of 2.0 could replace, …)` —
  and names the edit that works: list the version deployed. `--json`'s
  `listed_unavailable` entries gain `live_version` and `live_profile`.

- **`lmm uninstall` keeps a cache entry another profile still uses
  (#474).** Uninstalling a mod deleted its version's cache entry even while
  another profile's row still used it — and for a local mod that entry is
  the only copy, so the other profile was left with a mod it could never
  deploy again (its switch failed with "source not found: local"). Since
  `lmm profile apply` deploys a mod from another profile's cache, two rows
  on one entry are the ordinary state. The entry is now removed only when
  no other row has that version, or rolls back to it — in any profile of
  the game, or of another game whose `cache_path` is the same directory
  (a row of a game that is no longer configured keeps it too). The dry run
  says `Cache entry kept: profile <name> still uses it` instead of
  `Cache entry would be deleted`, the uninstall says `Cache files kept`,
  and the plan and result carry `cache_used_by`. An install that replaces
  a version clears the old version's entry under the same rule, and notes
  (`--verbose`) the one it kept.

- **`lmm profile switch` no longer says "Switched" when a mod inside it
  failed (#475).** Like `lmm profile apply` before it, a switch whose mod
  could not be fetched, downloaded or deployed printed the error on its own
  line and still ended `✓ Switched to profile` with exit status 0 — a
  deploy that failed as a mod was switched on was only a `--verbose` note.
  The switch still carries on and still makes the profile active (its
  other mods are live, the old profile's are down), but it now ends with
  `✗ Profile <name> is now active, but N mod(s) failed.`, an error naming
  each failed mod and why, and a non-zero exit status. Under `--json` the
  error envelope's `details` is the whole result, which gains `failed` and
  `outcomes` (what the switch did with each mod, as apply's result lists
  them). The web UI's Switch job fails with the same message.

- **`lmm profile apply` records the mods it switches on as deployed
  (#467).** Their rows kept saying "not deployed" while the files were
  live, so a later `lmm profile switch` that moved one of those mods to
  another version installed it beside the live one instead of replacing
  it.

- **A profile you are not using keeps its mods (#444).** Every `lmm profile
switch` marks the profile you leave as having its mods switched off —
  that is how it takes them out of the game directory — and three flows
  read that as "the user turned these off":
  - `lmm profile sync -p <other profile>` **deleted every such mod from the
    profile file**, load-order position and pinned version included. A sync
    now removes a reference only when the mod is not installed under that
    profile at all. On the active profile, a mod whose row is disabled while
    the file still lists it as enabled is kept too, with a warning naming
    `lmm mod disable` and `lmm profile apply` as the two ways to settle it.
    The plan's `--json` document and `/api/v1` carry the same warnings.
  - `lmm verify --fix`, repairing a mod's recorded version, re-linked the
    same mod in every other profile that claimed a deployment — putting a
    profile you are not using into the game directory. It now re-links only
    the active profile's enabled, not-switched-off copy, corrects the other
    profiles' records without touching the game directory, and says so. The
    BepInEx re-layout repair (#424) follows the same rule: another
    profile's copy is taken down with the old layout and not put back.
  - Restoring a snapshot of a profile that was not active when you took it
    turned off every mod that profile had been switched away from. A
    snapshot now records which profile was active, and a restore turns a
    mod off only where the profile file says so, or where the snapshot's own
    profile was the active one and the mod was neither enabled nor deployed.
    For an older snapshot that does not say, the mods stay on and the
    restore names each one it could not decide.

- **A rate-limited or stalled download no longer looks like a hang
  (#436).** Every command now says what it is waiting on, on stderr: "Rate
  limited by Thunderstore; retrying in 12s (attempt 2 of 3).", "The transfer
  from Thunderstore stalled; retrying in 1s (attempt 2 of 3).", "Not asking
  Thunderstore again until 12:04:30 (in 4m30s).", and the one-time "Building
  the Thunderstore index for … (one-time)..." - which `lmm import`'s
  scan-mode matching, `lmm install` and `lmm verify --fix` now print too,
  not only `lmm search`; a scan whose lookups could not be made says so
  without `--verbose`. In the web UI the same sentence is the progress text
  of the job that is waiting. A server's `Retry-After` is now honoured as
  the least lmm waits (it was jittered below it, so a throttled request came
  back early), in either of its two forms, including on the last attempt,
  and read as at most a day however large it is.

  For the Thunderstore index, more than a minute of waiting in one request
  is not slept through but refused at once, naming when lmm will ask again,
  and nothing is sent to Thunderstore before then - by that command or any
  later one, `lmm serve` included: the hold is kept on disk beside the
  indexes. A throttle or a server error holds every community; a community
  whose own document is missing or unreadable is held on its own ("Not
  asking Thunderstore about “community” again until …"), and three failed
  requests in a row trip either, across processes. A mod download told to
  wait more than a minute fails at once, naming the wait.

  A transfer that stops delivering bytes now fails as stalled - after 30
  seconds for the Thunderstore index, a minute for a mod download - instead
  of holding for the index's ten-minute ceiling, or, for a download,
  forever: the download client had no timeout at all. A stalled download is
  retried like any dropped connection, and a stall is reported as the
  failure it is - exit 1, with a `--json` error document - never as a
  cancellation, including over HTTP/2, which is what thunderstore.io speaks.
  The download changes apply to every source's downloads (NexusMods,
  CurseForge, custom sources), not only Thunderstore's. Thunderstore
  publishes no rate limit for the endpoints lmm uses; what the retry policy
  rests on instead is recorded in `internal/source/thunderstore`'s package
  documentation.

- **The web UI shows a loader refusal's setup steps (#423).** Installing a
  package that needs BepInEx into a game with no `loader:` block - the usual
  first install on a Thunderstore game - now shows the three steps that fix
  it, in order, with the version the package asked for, in the install
  dialog and on a failed job, instead of one line and a key/value dump. The
  plan request answers that refusal with HTTP 409 and the steps in its
  details, where it used to answer 500.

- **A warning only a download can raise now reaches you whichever command
  downloaded (#425).** #424's "BepInEx found in “path”; declare it with
  `lmm game edit <id> --loader bepinex`" and #358's "layout lmm cannot
  place" are only knowable once an archive is extracted, and every flow's
  download step dropped them — `lmm install`'s too — while an archive from a
  directory source, or a Steam Workshop item fetched with steamcmd, raised
  them with nowhere to go but the log (off by default). They now reach the
  terminal as `Warning: “mod”: “message”` on stderr from `lmm install`,
  `update`, `deploy`, `profile switch`/`apply`/`import`, `snapshot restore`
  and `import`, as a `Warning:` sub-line under the row it belongs to in
  `lmm verify --fix`, and in the web UI's job activity, a health repair's
  included. On the wire they are ordinary `warning` events with the new
  phase `download_warning`.

- **`lmm verify` no longer says "No installed mods to verify." about mods it
  simply has no checksums for (#429).** A game whose mods were all tracked
  from Steam, or all imported from disk, read as empty: the run began with
  that line because nothing was checksummed, and an item Steam no longer
  had was counted as an issue with no line saying which. The run now begins
  `Verifying N installed mod(s)...`, names each Steam Workshop item —
  `+ ModMenu - tracked from Steam - present on disk; …`, or
  `X Unsubscribed - Steam no longer has this item on disk …` — says how many
  mods lmm has no recorded files for, and still runs the game's adapter and
  loader checks, as it always did; only a profile with nothing installed
  says "No installed mods to verify." `--json` is additive: the result
  gains `mods`, `external` and `unverified` counts (absent when zero), and a
  row about a Workshop item carries `external: true` — the present item's
  row is an `ok` row, so the web Health card, which lists only rows that
  are not `ok`, does not count it as a finding.

- **Every `lmm mod` subcommand addresses an imported mod (#447).**
  `lmm import` records a mod under the `local` source, which no game maps,
  and `lmm mod lock`, `unlock`, `set-update`, `files`, `show` and `convert`
  refused `--source local` as "not configured" — so an imported mod could be
  enabled and disabled but not inspected, pinned or converted by source. All
  of them now resolve their mod one way: `--source local` is accepted, and
  with no `--source` the source is the one the installed mod carries (as
  `lmm uninstall` and `lmm mod edit` already did), so `lmm mod enable <id>`
  no longer needs `local` listed in the game's sources. An id installed
  under two sources is refused with the flag that chooses, rather than
  guessed at. `lmm mod lock` on an imported mod says it has no source to
  resolve versions against and names `lmm mod set-update … --pin`, rather
  than "source not found: local", and `lmm mod show` — like
  `GET /api/v1/mods/local/{id}` — describes an imported mod from its
  installed row instead of failing.

- **A Steam Workshop item's version is its revision date in `lmm install`,
  `lmm update` and the other commands that print it (#428).** A Workshop
  item's version is its 19-digit content id, which no human-facing surface
  is meant to print, yet `lmm install` printed
  `Selected: ModMenu v493958101155293591` while `lmm list` showed a date. The
  search listing, `Selected:`, the dependency tree, the per-mod
  `Installing:` lines and `✓ Installed:` now say `(revision of <date>)`, and
  so do `lmm update`'s lines — the dry run, the changelog header, "Update
  available", "Updating", "✓ Updated", "pinned at" and "already up to date"
  — and `lmm update rollback`'s. The rule also covers an item lmm
  **downloaded itself** (`lmm install`'s steamcmd path): it is not tracked
  from Steam, but its version is the same content id, and `lmm list`,
  `lmm mod show`, `lmm mod lock`/`set-update --pin`, the `lmm update` table
  and the `lmm snapshot restore` preview printed it. A few surfaces still
  print the id and are tracked in #458: the web UI, `lmm profile
import`/`apply`/`switch` plan lines, verify's cache-missing row and a
  locked item's update refusal. The refusal to install an lmm copy of an item Steam already
  loads now ends with the exact command that clears the way, e.g.
  ``(`lmm uninstall 3617086610 --source steamworkshop --game human-host --profile default`)``.

- **`lmm import` no longer names every BepInEx-rooted plugin package
  "BepInEx" (#450).** An archive whose only top-level entry is `BepInEx/`
  took the loader's own directory as the mod's name, so every such plugin
  imported as `BepInEx` and the imports were indistinguishable in `lmm list`.
  `BepInEx/` and its well-known subdirectories (`plugins/`, `patchers/`,
  `monomod/`, `config/`, `core/`) are now structure, not a name: the mod is
  named after the one plugin folder beneath them
  (`BepInEx/plugins/CoolFolder/…` imports as `CoolFolder`, whatever sits in
  `BepInEx/config/`), and after the archive itself otherwise
  (`Rooted-400.zip` holding `BepInEx/plugins/Rooted.dll` imports as
  `Rooted-400`; a NexusMods-style `Jotunn-1138-2-12-1-1700000000.zip` as
  `Jotunn`). The subdirectories count as structure at the archive's root
  only for a game that has BepInEx, so another game's `Core-1.0.zip`
  holding `Core/…` still imports as `Core`. The import plan and the import
  agree on the name, as before.

- **`GET /api/v1/conflicts` no longer answers 500 for a game whose adapter
  is refused (#455).** An unknown `adapter:` name, a compile game's adapter
  that cannot compile, or `adapter: bepinex` off the game root is a known
  state, not a server failure: the route now answers **409** with the
  refusal itself and `details: {game_id, adapter}`, which the web UI's
  conflicts card already renders as "Couldn't check for conflicts: …".
  `lmm conflicts` agrees — it prints the refusal as it is, rather than
  wrapped in "getting conflicts:", and `--json` carries the same details.
  Every flow's adapter refusal is now the typed `core.AdapterRefusedError`;
  its sentence is unchanged.

- **A game whose `mod_path` no longer exists is flagged, with the repair
  (#427).** A mod directory that is not there yet is how every new game
  starts — the first deploy creates it — so it is flagged only when that is
  not what is going on: lmm recorded files deployed under it (they are
  gone), the install path is gone too, or the mod path lies outside the
  install path. A path that is a file, or cannot be read, is always
  flagged. `lmm game show` and `lmm status --game` print the problem under
  the mod path (`lmm game show` notes a merely absent one quietly, as "not
  created yet"); `lmm game list` marks the cell `(needs repair)` and
  `lmm status` and `lmm game list` follow their tables with a `warning:`
  line on stderr; `lmm game detect` marks such a configured row
  ``[configured] [needs repair: see `lmm game show <id>`]`` rather than
  suggesting a re-detect, which would reset the game's default profile. Each
  names the repair: `lmm deploy` to put lmm's files back, or
  `lmm game edit <id> --mod-path <path>` — with the install path filled in
  for a game that has BepInEx, whose mods deploy into the game root.
  `lmm import`'s scan no longer fails with a bare "mod_path does not
  exist": it refuses with the same kind of sentence, and `--json` carries it
  as `{game_id, mod_path, reason, deployed_files, install_path,
install_path_missing, outside_install_path, suggested_mod_path}` (each
  after `reason` only when it applies). On the wire, the game documents
  (`lmm game list/show --json`, `lmm status --json`, `GET /api/v1/games`,
  `/games/{id}`, `/status`) and the detect listing gain an optional
  `mod_path_error`. `lmm verify` (and the web Health card) reports a
  `mod_path_missing` warning with the same sentence under the same rule.

- **lmm processes starting together on a new installation no longer fail
  with "database is locked" (#453).** Switching a brand-new database file
  into write-ahead-log mode needs the write lock, and SQLite refuses at
  once, without its usual five-second wait, when another process holds it.
  So `lmm serve` started beside a CLI command on a fresh installation could
  kill one of them at startup. That first switch now waits its turn.

- **A refused `lmm import <archive>` no longer blames installed mods.** When
  the archive or its file conflicts changed between the plan and the
  import, the refusal read "plan is stale: installed mods changed since it
  was computed: … changed since the plan was computed". It now names only
  what changed. A refusal over installed mods reads as before.

- **A mod two profiles share is no longer disabled by switching between
  them (#430).** `lmm profile switch` (and the web UI's "Switch and
  deploy…") worked out what to enable by merging the two profiles'
  installed rows and then asking whether the mod had been enabled under the
  profile it was switching **away from**. For a mod both profiles list the
  answer was yes, so the switch classified it as no work at all: the
  profile you switched **to** never got a row of its own, and the mod
  showed as disabled — or vanished from `lmm list` entirely — while its
  files sat deployed in the game directory. The question is now asked of
  the target profile: a mod is enabled and deployed under the profile you
  switched to unless that profile's own row already says both. The target
  profile's row is also what the switch now reads the mod's version and
  file list from, and what it records the deployment on, and switching back
  and forth settles instead of re-planning the same mod and asking for
  confirmation on every pass. When the two profiles hold one mod at
  different versions (an `lmm update` under one of them is enough), the
  switch replaces the version that is live with the target profile's own.
  Files only the old version shipped are removed, and the profile switched
  away from stops claiming a deployment, so switching back puts its version
  back rather than reporting nothing to do. A pinned version in the target
  profile replaces whatever is live the same way. A mod both profiles have
  a row for is listed once, not twice.

- **A mod you disabled stays disabled across a profile switch or apply
  (#431).** Disable a mod under one profile, switch away, switch back, and
  it was enabled and deployed again — `lmm profile apply` and `lmm profile
sync` each undid the intent in their own way too, sync by deleting the
  mod's reference from the profile outright, load-order position and pinned
  version included. All three now read the profile document's new
  `disabled:` marker (see Added): a switch or an apply converges **to** the
  document rather than over it, an apply undeploys a mod the document
  turned off while the database still says otherwise, and a sync treats a
  marked reference as intent rather than as a leftover. `lmm profile
import` brings the marker in with the rest of the document and does not
  download or deploy a mod it marks off.

- **The web UI's enable/disable checkbox acknowledges the click straight
  away (#432).** Enabling a mod deploys its files, which for a large mod is
  seconds of real work — and for all of it the library row looked exactly as
  it had before the click: the box kept its old value, greyed itself out,
  and only moved once the job had finished and the library had reloaded.
  Nothing said the click had landed, so people clicked again, and the
  `disabled` that was the only visible change swallowed those clicks too.
  The box now moves to what you asked for in the same frame, the row says
  **Enabling…**/**Disabling…** beside the mod's name with a spinner next to
  the box, and if the job fails the row goes back to what is actually true.
  The slide-over's and the full mod page's own Enable/Disable buttons do the
  same, and so does the batch bar: selecting forty mods and pressing
  **Disable** now moves all forty at once, rather than one row at a time as
  the sequenced batch reaches it. Each request is settled only by its own
  job — a row the batch has not reached yet stays pending even if it
  already reads the value asked for — so clicking again after a failed
  toggle is acknowledged like the first click, and a request stays
  acknowledged when the slide-over steps to another mod and back. A mod has
  at most one request in flight: the row, the slide-over and the full mod
  page all show the same one, and a new batch leaves that mod out. A job
  that ends while the page's live connection is dropped still settles its
  row once the connection is back, and a batch carries on rather than
  stalling; a job `lmm serve` no longer knows about (it restarted, say) is
  reported as **Lost track of a job**, the page re-reads what is true, and
  the batch's tally lists it as an unknown outcome rather than a failure. A
  request `lmm serve` takes and never answers is given up on after a minute:
  the page says the server did not answer and that the change may or may
  not have been applied, re-reads, and shows what the server reports once
  it answers. A row settles only once a library read taken after its change
  has actually landed — not when a newer read merely overtook it, which let a
  row flick back to its old value — and if that read fails, or brings
  nothing back within a minute while the row is on screen, a toast says the
  mod's current state could not be read and the row shows the last state
  the server reported. The in-flight row is marked with an accent bar rather than dimmed, so its
  text keeps its contrast in both themes.

- **`lmm verify`'s closing summary counts what it found, and suggests
  `--fix` only when `--fix` would act (#413).** On a profile with no mods
  the summary appeared only when there were warnings, always read
  "0 issue(s)", and ended with "Run with --fix to remove stale lmm-deployed
  files" — so a loader that had never run got an issue row and no tally,
  and a finding `--fix` cannot repair was sent to it anyway. Both summaries
  now print the run's real counts, and the `--fix` hint appears only when
  at least one finding is one `--fix` repairs (a locked version mismatch,
  which `--fix` refuses, no longer gets it either).

- **A NexusMods plugin folder installs into `BepInEx/plugins/`, not into the
  game root (#424).** Jotunn 2.30.0 from NexusMods extracts to a single
  top-level directory — `Jotunn/Jotunn.dll` plus its `.pdb`, `.xml` and the
  package's docs — which was none of the archive shapes lmm recognised, so
  on a Valheim install that declares BepInEx it deployed verbatim into the
  Steam install directory and reported success. That layout is the standard
  NexusMods Unity shape, and its own install instructions name it: drop the
  folder into `BepInEx/plugins/`. lmm now does exactly that — a root whose
  entries are all directories, each holding an assembly somewhere inside,
  none of them a name BepInEx owns, moves whole and keeps its own name, so
  the `.pdb`, `.xml` and README stay beside the assembly. A root that mixes
  a plugin folder with loose files, with a directory holding no assembly,
  with a BepInEx-owned name, or with `BepInEx/` itself is reported as a
  layout lmm cannot place,
  never guessed at, and 7 Days to Die's `Mods/<Mod>/<Mod>.dll` is untouched
  on a game that has no BepInEx. Nor is one of the game's own directories
  ever mistaken for a plugin folder: for a BepInEx game the archive root
  and the game root are one namespace, so a mod overlaying `<Game>_Data/`,
  `MonoBleedingEdge/` or `unstripped_corlib/` has exactly a plugin folder's
  signature. lmm asks the game directory instead of carrying a list of
  names — a root directory the game already has, holding anything the
  archive does not account for, is a game-root overlay and deploys where
  the archive puts it.

  Two things come with it. **BepInEx that lmm can SEE now counts as much as
  BepInEx you declared.** A game entry added before lmm's catalog declared
  the loader has the preloader sitting in its install directory and no
  `loader:` block, and every ambiguous archive shape used to fall through
  that gap — which is how the plugin reached the game root in the first
  place. lmm now reads the installation as well as the declaration, prints
  `BepInEx found in <path>; declare it with lmm game edit <id> --loader bepinex`
  when the installation is what answered, and stops refusing an
  unmistakable BepInEx archive over missing paperwork while the loader is
  on disk. A game with neither is unchanged in both directions.

  And **`lmm verify` finds the installs this already broke.** A mod with an
  assembly deployed outside `BepInEx/` on a BepInEx game is reported —
  nothing else could see it, because the cache, the deployed-file rows and
  the game directory all agree with each other and the plugin still loads
  nothing. `--fix` re-lays that mod's cache entry out through the layout
  rules and re-deploys it, in every profile that has it DEPLOYED - a profile
  where the mod is disabled is left exactly as it was rather than gaining
  deployed files for a mod its owner turned off. The
  entry is re-laid out atomically - the live entry is moved aside intact,
  the new one is built beside it, and one rename swaps them - so a failure
  partway through leaves the cache byte for byte as it was rather than a
  half-moved mixture that the next run would classify as unrepairable, and
  the entry's own bookkeeping - the per-file completion markers recording
  which members each downloaded file contributed - is re-stamped to the new
  paths rather than left naming files that have moved. When
  the entry is a layout lmm cannot place on its own, the row says so and names
  what has to change - move the files under `BepInEx/plugins/` inside the
  archive and re-import it - rather than claiming a repair it cannot make,
  or pointing at a re-import of the same archive that would lay it out the
  same way again.
  The loader tier's findings are also printed by `lmm verify` at last —
  they were counted in the summary and never shown, so a text-mode run said
  "1 issue(s)" with nothing to read.

- **`lmm game show` no longer offers BepInEx advice for games that have
  nothing to do with a mod loader (#359).** Every game printed a "Mod
  loader" section — `Declared: none`, `Runtime: unknown`,
  `Bootstrap: unknown` — followed by a warning telling you to set
  `--loader-bootstrap`. The section is now shown only for a game something
  says is loader-relevant — it declares a loader, BepInEx is actually in its
  install directory, or that directory carries a marker lmm recognises — and
  `GET /api/v1/games/{id}` gates its warning the same way. A game with
  BepInEx installed but undeclared is told exactly that, with the command to
  declare it.

- **Uninstalling or purging no longer deletes the game's own empty
  directories (#415).** The post-removal cleanup walked the whole tree under
  the game's mod folder and removed every empty directory it found, not only
  the ones lmm's own deploy created. For a game whose mod root IS its
  install root — Cyberpunk 2077 as of this release, and the existing Hearts
  of Iron IV, Euro Truck Simulator 2 and Call of Duty: Black Ops 6 entries —
  every `lmm uninstall` and every `lmm purge` swept the whole game install,
  taking the folders its loaders expect to exist (for Cyberpunk:
  `bin/x64/plugins`, `r6/scripts`, `r6/tweaks`, `archive/pc/mod`,
  `tools/redmod/mods`).
  Steam's "verify integrity of game files" does not restore an empty
  directory, so it did not heal on its own. The cleanup is now bounded to
  the directories lmm's own removals emptied: it walks up from each removed
  file, stops at the first directory that is not empty, and never reaches
  the mod root itself. A directory you symlinked elsewhere — a mod folder
  kept on another drive — stops the walk before anything is removed, so
  neither the symlink nor anything behind it is touched. Strictly smaller
  behaviour for every game.

- **`lmm game detect` recognises a game you already added under a different
  id (#406).** A curated known-games entry names its own game id, which
  need not match the one detection derived from the Steam title before that
  entry existed — six of this release's new entries do not (Cyberpunk 2077,
  No Man's Sky, The Planet Crafter, Tainted Grail, The Blood of Dawnwalker,
  LEGO Batman). A game you had already added was therefore offered again as
  a fresh add, and taking it wrote a **second** `games.yaml` game pointing
  at the same install directory while your profiles, mods and deployed
  links stayed on the first. lmm now treats one install directory as one
  game whoever named it: the row is marked `[configured]`, selecting it
  repairs the game you have rather than duplicating it — updating its paths
  and adding the curated sources, and leaving your `link_method`,
  `cache_path`, `hooks`, `deploy_mode` and the rest of the entry as you
  wrote them — and
  `lmm game add --from-detected` refuses by naming the id you already have
  instead of adding a duplicate. `lmm game add` with an explicit id and
  path is unchanged.

  A repair **says what it kept**: where the curated entry's `deploy_mode`
  is not the one on your entry, yours stays and lmm tells you the catalog
  disagrees, so a game you deliberately set to `extract` does not quietly
  become a game you think is `compile`. `lmm game detect` prints it on
  stderr and the web UI raises it as a notice, and both name the id that
  was actually written — the one you already had, not the curated slug the
  row was listed under, which is the one id a repair does not create.

- **Importing a profile no longer leaves two versions of one mod deployed
  (#404).** When a mod is installed under several profiles, the import picks
  whichever of their rows can answer "are these bytes already downloaded?" —
  and it used the same row to answer a second, unrelated question: "is an
  older version of this mod live in the game directory?". Where the two
  disagreed — one profile listing the version your document names but with
  its cache gone, another holding an older version that is actually deployed
  — the import installed the new version _alongside_ the old one instead of
  replacing it, and the game read two versions of one mod at once. What is on
  disk is now answered by every profile's row rather than by whichever one
  the download decision happened to pick, and it is answered for a mod
  installed straight from the cache too, not only for one that has to be
  re-fetched.

  A second, older half of the same fault is closed with it, and it affected
  **`lmm profile switch` as well**: on a game deployed with `copy` or
  `hardlink`, removing the obsolete version's files was skipped outright
  whenever the live deployment belonged to a _different_ profile, because lmm
  asked "is this file mine?" of the profile it was acting as rather than of
  the game. A copied or hardlinked file is a real file, so it looked like
  content lmm had never put there and was left alone — leaving both versions
  live even when the replacement was correctly planned. (Under the default
  `symlink` method the question was never reached, which is why this went
  unnoticed.) That question is now asked of the whole game: a file **any** of
  its profiles deployed is lmm's own to replace, while a file none of them
  deployed — the game's own content — is still preserved and never deleted,
  exactly as before.

- **The web UI sets a quoted command as code instead of showing raw
  backticks (#402).** core writes one error message for both frontends, and
  it is written for a terminal — "Steam Web API key required (run \`lmm auth
  login steamworkshop\`)". In a browser those backticks were literal grave
  accents the reader had to discard mentally, on the search page, which is a
  first-run surface. What they enclose is now set in the monospace face the
  rest of the UI uses for commands, on the search page's warnings and errors
  and on toast details. Nothing else is parsed — it is not markdown — and an
  unpaired backtick is left exactly as it was written.

- **The web UI no longer offers Re-link… on a locked mod (#394).** `lmm mod
edit --source/--source-id` refuses a locked mod and tells you to unlock it
  first; the full mod page offered the button anyway, so the only way to
  learn that was to open the form and be refused. It is now disabled, like
  the rollback button beside it. Both also state the remedy — and the exact
  `lmm mod unlock` command — in a line you can read, rather than only in a
  tooltip: a disabled button cannot be focused, so its tooltip never reaches
  a keyboard user.

- **The web UI no longer offers Enable/Disable on a Steam Workshop row
  (#379).** The library gated its update action and its row menu on
  Steam-owned rows, but not the **Enabled** checkbox — so on the main screen
  every Steam Workshop row carried a live, checked box that started a job
  lmm could only refuse ("unsubscribe it in Steam, or use the game's own mod
  menu"). The checkbox is now disabled on those rows and says who does own
  the item, and the batch bar's **Enable**/**Disable** — which reached the
  same doomed job in two clicks — drops Steam-owned rows the way its
  **Update** button already did.

- **The web UI's Profile card no longer counts disabled mods as missing
  from the load order (#378).** A profile's load order carries only enabled
  mods, but the card compared it against every installed row — so one
  disabled mod produced a **Profile (1)** card claiming "1 installed mod is
  not in this profile's load order", offering a **Sync…** whose own plan
  then came back with nothing to do. `lmm profile sync --dry-run` said
  "already in sync" for the same state. Disabled rows are now excluded, so
  the card is silent unless something is genuinely unlisted.

- **The web UI's API-key instructions are no longer cut off (#377).** On
  **Setup → Authentication**, each source's setup steps — where to get the
  key, and for the Steam Web API key the rule that pasting someone else's is
  not allowed — sat inside the login row beside a ~190px field, in a
  container that does not wrap. The paragraph simply ran off the right edge
  of the window at a normal desktop width (`…3. C` and then nothing), and
  squeezed the **Log in** button onto two lines. The hint and the
  instructions now take a line of their own under the controls they belong
  to, and the source's numbered steps keep their line breaks instead of
  being collapsed into one run-on sentence.

- **The web UI now sees games the CLI adds, edits or removes while it is
  running (#376).** `lmm serve` read `games.yaml` once, at startup, so a
  game added by `lmm game add`, a source mapping changed by `lmm game edit`
  and a game removed from the file were all invisible to the running server
  — the browser kept being offered the game set the process booted with. The
  delete direction was the worse half: a game you had removed stayed
  plannable in the web UI, and the next write the web UI made put it back.
  Every `/api/v1` request now re-reads `games.yaml` when the file has moved
  since it was last read (one `stat` when it has not), so the two frontends
  agree without a restart. A `games.yaml` edited into something that no
  longer parses leaves the running server on the last good game set and
  logs the problem, rather than emptying the chooser.

- **`lmm import --workshop` no longer reads as a failure and a success for
  the same item (#393).** An item Steam could not describe printed
  `! <name>: Steam does not describe this item…` and then `✓ <name>` on the
  next line. The caveat is now folded into the outcome line it qualifies.

- **`lmm list -v` no longer reports a link method for a Steam Workshop item
  (#392).** External rows showed `METHOD symlink` and `DEPLOYED yes`, but lmm
  never links or deploys one — it tracks the item where Steam put it. METHOD
  reads `-`, matching LOCKED and CONVERT, and DEPLOYED reads `Steam`.

- **A restore's counts add up, and it says what it left behind (#386).**
  `snapshot restore --dry-run` headed its list with "Will restore 3 mod(s)"
  and then printed five bullets — the count excluded the Steam Workshop items
  the list included. The header now names both ("…, and leave 2 Steam
  Workshop item(s) as Steam has them"). And a mod installed _after_ the
  snapshot is correctly undeployed and dropped from the profile, but its
  download and its database row are deliberately kept — so `lmm list` counted
  one more mod than the restored profile had, with nothing said. The restore
  summary now names them ("1 mod(s) left installed but disabled: …"), and
  `--json` carries an additive `left_installed` array.

- **Declining a prompt exits 2, whichever command asked (#382).** `lmm --help`
  documents exit code 2 as "cancelled by the user", but the same "no" exited
  2 from `purge` and `snapshot restore`, **1** from `import` (as
  `Error: import cancelled`) and **0** from `profile switch`, `profile apply`
  and `profile sync` — so `lmm profile switch p && echo switched` printed
  "switched" over a switch that never happened. Declining the same
  conflict-overwrite prompt even exited **2** from `import <archive>` and
  **1** from `install`. Every declined confirmation now returns the one
  cancellation sentinel, and a table test measures the exit code of each
  confirming command under a declining stdin. Declining a prompt prints
  `Cancelled.` on **stderr** rather than stdout, so a `--json` consumer's
  stdout stays one document. Separately, a
  locked-mod refusal from **`lmm update rollback`** exits non-zero in both
  output modes (it printed its refusal, or its `{"status":"skipped",
"reason":"locked"}` document, and exited 0 — so
  `lmm update rollback X && echo restored` printed "restored"). Not changed:
  `lmm uninstall` still performs its delete with no confirmation prompt at
  all — adding one is a behaviour change in its own right.

- **`lmm source list` can no longer claim a source `install` cannot find
  (#381).** A built-in source that failed to register was invisible: the one
  skip path in the registration pipeline reports through a writer
  `lmm source list` sets to `io.Discard`, so a process whose registry lacked
  (say) `steamworkshop` still listed it as configured and in use, while
  `install`, `mod show` and `search` in that same process answered
  "source not found: steamworkshop". Three guards close that gap: a built-in
  that does not register now says so on **stderr** whatever writer the caller
  chose; `source list` renders an **ERROR row** for a built-in a game is
  configured to use but the registry does not hold; and a test asserts every
  built-in is retrievable once registration returns. The underlying trigger
  was not reproducible and is not claimed to be fixed — what is fixed is that
  the two surfaces can no longer disagree in silence.

- **A deploy preview reports a locked mod as locked (#380).** `PlanDeploy`
  built its mod references from the installed database row, which carries no
  lock — the lock lives on the profile reference — so
  `lmm deploy --dry-run --json` and the web UI's deploy confirm-plan said
  `locked: false` for every locked mod, while `GET /api/v1/mods` said
  `locked: true` about the same one. Deploy is where a lock has teeth, which
  makes its preview the worst place for that field to be wrong. The plan now
  reads the profile reference. (The version it shows stays the installed
  one — that is what the deploy will actually link.)

- **A bulk `lmm update` no longer asks which source to use (#375).** The
  source was resolved at the top of the command, so a game with more than one
  configured source prompted — and under `--json` refused outright with
  "confirmation required" — before doing anything, even though the bulk check
  walks every installed mod against **its own** recorded source and never
  reads the answer. A cron job running `lmm update --json` on any
  Workshop-bearing game (which `lmm init` produces by default) failed for
  nothing. The prompt now belongs to the single-mod path, which is the one
  that genuinely uses it. That refusal also named three flags, two of which
  `lmm update` does not have: a prompt whose remedy is a specific flag now
  says only that ("confirmation required: pass -s/--source to select a mod
  source"). And when a bulk check does fail for want of credentials, the
  remedy names the source that refused — with no flag to read, it used to
  print `run 'lmm auth login ' to authenticate`.

- **A bare mod ID that names two mods is refused, not guessed (#373).** Mod
  IDs are unique only WITHIN a source, so the same ID can name a different
  mod in each source a game maps. `lmm uninstall <id>` and
  `lmm mod edit <id>` took the first match across sources with no warning —
  uninstall deleting the game-directory files and the cache entry of a mod
  the user never named, and `mod edit` rewriting one, silently. Both now
  collect every candidate and refuse when there is more than one, naming the
  sources and the flag that chooses (`--json`: an additive `details` object
  with `mod_id`, `profile`, `sources` and `flag`). `lmm update` already did
  this; its block is now the shared one. For `lmm mod edit` the flag that
  refusal names is the mod group's own **`-s/--source`** — which says which
  source the mod you are editing is IN, the opposite end of the move from
  `--to-source`/`--to-source-id` (#396).

- **A file lmm just downloaded is no longer reported as having no checksum
  (#372).** `install` computed and stored each downloaded file's checksum,
  but `update`, `deploy`'s cache-miss redownload, `profile apply`, `profile
switch` and `profile import` all discarded the download's result — so
  `installed_mod_files.checksum` stayed NULL and `lmm verify` reported
  `NO CHECKSUM` for a file it had fetched seconds earlier. The first update
  to any mod therefore degraded it from verifiable to unverifiable until the
  next `verify --fix`, which is how a user ends up with a `verify` that
  always warns and learns to ignore it. All five flows now record the
  checksum, after the database row it attaches to exists. A `profile import`
  that installs a mod from the cache entry another profile already has
  downloads nothing, so it copies that row's checksums instead — the same
  bytes are verifiable under both profiles.

- **`profile import` gives the imported profile its own mods (#371).** A mod
  already installed under some OTHER profile was classified "already
  installed", and the import wrote nothing for it — leaving a profile whose
  YAML listed N mods and whose database held none. `lmm list` showed nothing,
  `status` reported "3 mod(s)" and "Installed Mods: 0" on one screen, and
  `profile sync` — offered right alongside Apply, and unconditionally in the
  web UI's Profile card — then proposed erasing every ref the import had just
  written. That cross-profile hit answers "are the bytes downloaded", which
  is the right question for whether to DOWNLOAD and the wrong one for whether
  this profile has the mod, so the two are now separate: such a mod is listed
  as already downloaded and installed into the profile from the cache entry
  that is already there — no fetch and no download — while "already
  installed" is reserved for rows the profile being imported into genuinely
  has. The scan weighs EVERY other profile's row for the mod, so which one
  answers does not depend on what the profiles are called: a friend's build
  of mods you already own, held at another version by a profile that happens
  to sort first, is still recognised as downloaded. `ImportPlan` gains an
  additive `already_cached` bucket, and both
  frontends offer those mods as pending work rather than reporting a clean
  success over an empty profile. A tracked Steam Workshop item is copied as
  the tracking row it is, never fetched; `profile apply` learned the same
  rule, so a profile naming a Workshop item lmm already tracks records it
  instead of failing on a delisted one — or, worse, downloading an
  lmm-managed copy over what Steam manages. Both frontends' apply previews
  say so: such an entry reads as tracked rather than as a download, and shows
  the item's revision date instead of Steam's 19-digit content id.

- **Two overlapping reloads of the same web UI slice no longer commit out of
  order (#370).** The SPA already dropped an answer fetched for a route the
  user had left, but nothing fenced one load of a slice against another load
  of that SAME slice. Clicking a row's Enabled checkbox and then another
  row's Lock left two `/api/v1/mods` reads in flight at once, and if the
  first came back last the store took the older library: the lock badge
  never appeared and nothing re-fetched, so the page stayed stale until some
  unrelated refresh. Every load now claims a per-slice sequence number when
  it issues its requests and commits only the slices it is still the newest
  claim on, so a late answer is dropped rather than applied. A load that
  gives up without writing - a refresh whose fetch failed, an answer for a
  page you have already left - hands its slices back, so an older but
  successful answer still lands instead of being discarded for a claim that
  wrote nothing. The full mod page's own Retry on its description/versions
  reads joined the same rule: it committed whatever came back, so two
  clicks landed in arrival order and an answer that arrived after you had
  moved to another mod was written onto that one's page.

- **No surface prints a Steam Workshop content id where a version goes
  (#365, part of #269).** The profile-sync and profile-import plan previews
  render bare mod references, which carried neither an external marker nor a
  date, so a Steam Workshop item reaching either bucket showed its 19-digit
  content id as its version — on both frontends. Those references now carry
  the two display facts (additive, and absent from a profile file, so no
  export changes), and every renderer reads the shared version helper. The
  same rule reached the surface search itself opened: a Workshop search hit
  shows the item's revision date, not the content id.

- **The library's row menu no longer offers "Re-link…" for a Steam Workshop
  item (#365).** The full mod page has hidden it since tracking shipped —
  there is no link to move, and the operation is refused — so the row's menu
  and the row's own page disagreed about what the row could do.

- **A search that needs an API key you have not supplied is no longer
  reported by `lmm serve` as a server error (#346).** `GET /api/v1/search`
  answered 500 when the only source configured for the game needed a
  credential, which is the ordinary state of a Workshop-only game before you
  run `lmm auth login steamworkshop`. It answers 401 with the reason, and
  the web UI says "authentication required".

- **A verify result handed to a caller is no longer the memo's own copy
  (#366).** #336's memo cloned the result it served from a cache HIT, but
  the MISS path filed the very `*VerifyResult` it returned — so the caller
  that actually ran the verify shared the stored entry, whole struct
  included, and anything it wrote there (a renderer sorting the findings, a
  repair path annotating them) silently became the next cached answer. The
  memo now stores a deep copy on the way in as well as serving one on the
  way out.

- **`lmm game detect` lists the games your Steam Workshop subscriptions are
  for (#368).** The default listing filtered on lmm's curated known-games
  list alone, so a game whose only claim to being moddable was the thirty
  Workshop items Steam had already downloaded was hidden behind
  `--include-unknown` — a flag nobody would guess, for the two games
  Workshop tracking exists for. A detected game with Workshop items is now
  listed by default, on the terminal and in the web UI's detect list alike
  (one rule, `domain.DetectedGame.Listable`, so the two cannot disagree);
  `--include-unknown` / `?all=1` still adds everything else. A
  `--no-workshop` scan lists exactly what it always did.

  In the web UI, every detect row with Workshop items shows
  `Steam Workshop: N items`, and an uncurated one can be added straight
  through **Add with details…** with no source to pick — detection already
  mapped `steamworkshop`, and being asked to choose one anyway meant
  overruling a mapping that was already right.

- **`lmm game detect`'s prompt accepts every row it prints (#368).** The
  uncurated rows were listed unnumbered with a hint to copy their Steam app
  id, and then the prompt read `[1-2/all/none]` and rejected that app id:
  `invalid selection: "2383970"`. Every listed row is now numbered
  continuously — curated first, then uncurated — and the prompt (and
  `--select`) takes **either** a row number **or** a Steam app id, since
  the number shifts when `--include-unknown` widens the list and the app id
  never does. Picking an uncurated row runs the same prefill `lmm game add
--from-detected <app-id>` runs, source map included; a row detection
  found no source for is refused by name with that command spelled out,
  rather than writing an unusable `games.yaml` entry. Every row with
  Workshop items prints `Steam Workshop: N items`, and the invalid-selection
  error now names what is accepted. `--json` is unchanged.

  A bare number that is **both** a valid row number and another listed row's
  Steam app id is **refused** rather than resolved to one of them: Steam's
  own back catalogue occupies the low integers (Counter-Strike is app id
  `10`, Half-Life `70`, Portal `400`) and `--include-unknown` routinely
  lists that many rows, so guessing wrong configured a game you had not
  named — and on an already-configured curated row that meant replaying the
  repair path's `games.yaml` overwrite and resetting its default profile's
  mod list. The refusal names the two spellings that are never ambiguous,
  and both are accepted at all times: **`#3`** is row 3, **`app:10`** is
  Steam app id 10.

- **A detect selection means the same thing on both frontends (#368).** The
  two-path apply #368 introduced — a curated row configured from its
  known-games entry, an uncurated one added the way `lmm game add
--from-detected` adds it — lived in the CLI, so `POST /api/v1/games/detect`
  could not configure the very rows #368 had just put on its own listing, one
  user action took N+1 mutation slots instead of one (a concurrent `lmm serve`
  job could interleave between them), and the result document was assembled by
  hand. Both frontends now call one core seam that does the whole selection
  under a single slot, and a Workshop-bearing uncurated row can be selected
  over the API by slug (re-selecting a configured one answers 409 rather than
  overwriting it, matching the CLI's refusal).

- **A rejected detect selection now offers only what would have worked
  (#368).** Typing the Steam app id of a game that IS installed but is hidden
  by the default listing answered `invalid selection: "526870" (use a row
number 1-2, a Steam app id, all, or none)` — naming the spelling just used
  as accepted. It now says a Steam app id **from the list above**, and names
  `--include-unknown` as the flag that would list the row.

- **`POST /api/v1/games/detect` no longer resolves a numeric selector as a
  row number when it is another row's slug (#368).** The selector tried the
  1-based index first and only fell back to the slug map when that failed —
  the same shape as the prompt's own collision, one layer down. Since #368
  let uncurated rows through, and their slugs are derived from the Steam
  title, a numerically-named game can be slugged `2`; selecting it on a
  listing with two or more known rows silently configured known row 2
  instead. A bare selector that resolves both ways is now refused, and both
  explicit spellings are always accepted: `#2` is the index, `slug:2` the
  slug. The web UI is unaffected — it selects by index.

- **Every detect row now prints its Steam app id, not just the uncurated
  ones (#368).** The app id column was the uncurated section's alone, while
  the prompt accepts — and the ambiguity check matches — any listed row's
  app id. So a curated row's app id could be named in a refusal ("also the
  Steam app id of row 3") for something that appeared nowhere on screen, and
  "use a row number or a Steam app id **from the list above**" was not
  literally true for every spelling the prompt takes. Both are now.

- **The Setup page's Steam Workshop card no longer butts against the card
  above it (#348).** The Adopt panel is the first place in the web UI to show
  two cards in one panel, and nothing put space between them, so the "Steam
  Workshop" heading sat flush against the previous card's button row.

- **`lmm game detect --json`'s help and the README now describe what it
  actually emits (#368).** The help said a plain `--json` scan "carries the
  listing's default rows only" and the README said it "never carries those
  rows at all" — the help described a document that does not exist and the
  README contradicted it. Both now say the same true thing: the LISTING
  document requires `--include-unknown`; a plain `--json` scan emits none
  (refusing without `--all`/`--select`, and emitting the RESULT document
  with either); and what `--all`/`--select` choose from is the default
  listing, Workshop-bearing uncurated rows included.

- **The man pages no longer drop placeholders and env-var names out of the
  commands they tell you to run (#368).** `man lmm-game-detect` rendered
  "lmm game add --from-detected" with the `<app-id>` placeholder gone,
  leaving an incomplete command in the one place a user copies from — because the
  generator only escaped Markdown-active characters in each command's
  SYNOPSIS line, not in its help text. `man lmm-auth-login` lost two
  environment variable names the same way, to Markdown emphasis:
  `CURSEFORGE_API_KEY` and `LMM_<ID>_API_KEY` rendered as
  `CURSEFORGE_APIKEY` and `LMM_API_KEY`. `man lmm-game-add`'s OPTIONS lost
  one the same way: `--mod-path` announced its default as `/mods`, an
  absolute path at the filesystem root, where the flag actually says
  `<install path>/mods`. All three are fixed in the generator, which now
  escapes every string the man renderer touches — a command's SYNOPSIS line,
  its help text and each flag's usage — so it cannot recur; `--help` output
  is untouched.

- **Re-picking an already-configured uncurated detect row now says what to
  do instead (#368).** Detect refuses to overwrite a row it has no
  known-games entry for - there is nothing curated to repair it from - and
  `--help` says to change it with `lmm game edit`, but the error a user
  actually got was the bare `game already exists: space-engineers-2`, which
  names no way forward. It now names the command, with the game id filled
  in.

- **`lmm game detect --include-unknown` no longer calls every installed
  Steam game moddable (#368).** The header counted both sections, so it
  claimed rows its own next line describes as not being in the known-games
  list. With `--include-unknown` the count is now of `installed game(s)`;
  the default listing, whose every row is curated or moddable by observation
  (Workshop items), still reads `moddable game(s)`.

- **A missing Steam library no longer prints as a warning on every scan
  (#368).** `Warning: /data/Games/SteamLibrary/steamapps: open …: no such
file or directory` came from a `libraryfolders.vdf` entry whose directory
  is gone — an unplugged drive, or a library removed outside the Steam
  client. It was honest, but it is Steam's bookkeeping, nothing lmm did,
  and nothing the user can fix. It is now an **Info-level log line** naming
  `libraryfolders.vdf` as what listed the missing directory (`--log-level
info` to see it), said once per scan. A library that exists but cannot be
  **read** — permissions, a broken mount — is a different fact and stays a
  warning you see without asking.

- **The web UI no longer re-runs a full verify on every hydrate (#336).**
  Mission Control hydrates on each route change, job completion and profile
  switch, and every one of those ran the full verify tier — a source round
  trip per mod and a cache stat per file — over state that had not moved.
  It was correct and it was the one place a large install felt slow.
  `Service.Verify` now memoises its last answer per (game, profile, tier),
  keyed on a cheap fingerprint of what a run actually inspects: the
  profile's mods and locks, the installed rows, the recorded file checksums
  a run compares against, and a stat-only walk (path, size, modification
  time) of the deployed tree. The checksums are in there for the
  cross-process case: `lmm verify --fix` typed in a terminal backfills them
  and touches nothing else, so a running `lmm serve` would otherwise keep
  reporting a warning that had already been repaired. An unchanged installation
  is answered from that memo with its original `checked_at` and an additive
  `cached: true`, which the Health card renders as "Unchanged since …".
  Every mutation drops the memo; a new `VerifyOptions.Force` (the CLI's
  `lmm verify` always, the card's **Re-verify** via
  `GET /api/v1/health?force=1`) bypasses it, as does any run with `--fix`, a
  mod filter, or a caller watching progress events. Documented limit: size
  and mtime are not content, so a file rewritten at the same size with its
  timestamp preserved is not noticed until a mutation or a forced run.

- The startup notice for the one-time credential re-encryption (#79) now
  says what it is waiting for — `waiting for another lmm process to finish
with the database (re-encrypting stored credentials, up to 30s)` — so it
  cannot be mistaken for #317's `another lmm operation is in progress`,
  which is a different wait with a different remedy.

- **Two lmm processes can no longer interleave their mutations (#317).**
  Within one process `beginOp` serialized every mutation; across processes
  — a CLI command typed while `lmm serve` was mid-job, or two CLIs — only
  SQLite's own locking applied, and the deploy-tree file operations could
  interleave. Every mutation now also takes an advisory `flock` on
  `<data dir>/.oplock` (the path supplied by `internal/app` through
  `core.ServiceConfig.OpLockPath`; core resolves no paths of its own) for
  exactly as long as it holds the in-process slot. A contended mutation
  waits two seconds and then refuses with a new typed
  `core.OperationInProgressError` naming the holder: `another lmm
operation is in progress (pid 4242, since 2026-09-09T12:00:00Z)`, with
  `pid`/`started_at` in the `--json` error envelope's `details` and in
  `lmm serve`'s, where it answers `409 Conflict` — a refusal that a retry
  clears, on the job routes and the single-step write routes alike — and
  never `500`. The scope is every mutation, not only the ones that touch
  the game directory: a token write, a game or profile edit and a
  source-definition save contend too, so `lmm auth login` typed during a
  long deploy is refused rather than queued. Reads never take the lock. The lock lives in the open
  descriptor, so a killed lmm leaves nothing stale behind. This resolves
  the cross-process caveat `docs/plans/2026-08-30-serve-design.md`
  documented.

- **The web UI's "Pick an installed game…" adds a curated game by app id
  alone (#341).** `lmm game add --from-detected 489830` needs nothing else
  for a game in lmm's known-games list — core prefills the name, paths, id
  and the curated source map — and `POST /api/v1/games
{"from_steam_app_id": …}` already accepted the same. The web form,
  though, kept Submit disabled until a source and identifier were supplied,
  and then layered whatever was picked ON TOP of the curated map: extra
  work, ending in a source mapping the user never asked for. Picking a row
  badged **Known** now enables Submit immediately, names the curated map on
  screen, and treats the source fields as an optional override. An
  uncurated row is unchanged — nothing on disk supplies its source. On a curated row the source fields
  are an OPTIONAL override, and half of one is now refused rather than
  dropped: an identifier typed with no source chosen keeps Submit
  disabled instead of silently discarding what was typed.

- **`lmm profile import --json` and `lmm import --json` name the mods that
  failed, not just how many (#308).** `core.ProfileImportResult` and
  `core.AdoptResult` carried a bare `failed: N`, while the per-item reason
  existed only on the event stream the plain renderers print from — and
  `--json` suppresses events by design, so the detail never reached the
  wire. Both documents now carry an additive `failures[]` (`source_id`,
  `mod_id`, `name`, `reason`), appended at exactly the point the counter is
  bumped, with each `reason` equal to that item's event detail verbatim.
  Plain-text output is unchanged: the failure lines stay interleaved,
  printed live at the point of occurrence, and a test pins them
  byte-for-byte.

- **Mod descriptions rendered as literal HTML tags in the web UI (#342).**
  `domain.Mod.Description` carries a source's raw markup all the way to the
  wire by design (#86), and the SPA rendered it as the text it is: a
  NexusMods (and, since #246, a CurseForge) description showed the reader
  `<p>Adds bigger backpacks.</p>`, angle brackets and all. `core.ModDetail`
  now carries an additive `description_text` — the same
  `core.CleanChangelog` pass `lmm mod show` has always printed through —
  and the full mod page renders that as real paragraphs. The raw
  `description` is unchanged for `--json` consumers that want the markup,
  and `dangerouslySetInnerHTML` stays forbidden.

- **`lmm auth status` named the credential lmm was NOT using (#356).** With
  both a stored token and the source's environment variable set, every
  status surface — `lmm auth status`, `GET /api/v1/auth`, the web UI's Auth
  card — reported `via: stored`, while the source clients send the
  environment key: the one place a user goes to debug "which key is lmm
  actually sending?" gave the wrong answer. Both now derive it from one
  shared precedence function, the same one `ResolveAPIKey` applies when it
  hands a key to the source clients. The shadowed stored key is still
  reported as present but not in use — new additive `stored_key_shadowed`
  and `stored_key_fingerprint` fields on each source row (a fingerprint,
  never the key, not even masked: a stored credential is encrypted at rest
  and stays that way, #79), rendered as "(stored key present, shadowed by
  $VAR)" by the CLI and by the web card. `lmm auth login --key-from-env`'s
  own report says `via: env` for the same reason: that IS the key it will
  send.

- **The web UI's browser E2E suite no longer flakes on a wait that stopped
  asking (#367).** Thirteen waits in the suite used `chromedp.Poll`'s
  default `requestAnimationFrame` mode, so a headless page that had
  finished animating — or a tab the machine had throttled under load —
  could stop scheduling frames and the wait would simply never evaluate
  again, failing as a 30-second timeout from a test that was in fact
  green. They all poll on a timer now, through one harness helper.
  `TestE2E_LibraryRow_ToggleAndMenu` additionally waits for the browser
  (not just the service) to have a mutation's answer before issuing the
  next one; see #370 for the SPA behaviour that made the overlap matter.

- **A failed update puts back the stock file it displaced (#369).** When a
  new version ships a file the old one did not, `lmm update` preserves
  whatever the game had at that path before deploying over it. If the
  update then failed part way — a file that would not link, a cancelled
  run, a tracking write that would not land — the rollback removed lmm's
  file again but left the preserved original in the store, so the path was
  simply **empty** where the game's own file used to be. The rollback now
  releases each such path the moment lmm's own file there is removed, the
  same rule and the same ordering every other removal path already
  follows — on all three link methods.

- **An undeploy no longer deletes a file lmm did not put there (#350).**
  `Installer.Uninstall` undeployed every path the mod's CACHE ENTRY names,
  which is not the same as every path the mod actually put there — and the
  `copy` and `hardlink` link methods remove whatever is at the path. So a
  deploy (which undeploys before it installs), a `purge`, or an ordinary
  `uninstall` **silently deleted stock game content** sitting where one of
  the mod's files would go, with no way back. The `symlink` method refuses to
  remove a non-symlink, which is exactly why the default never showed it.

  An undeploy now leaves a regular file with no `deployed_files` row alone.
  lmm's own deployments are unaffected: a symlink is not a regular file, and
  a copy/hardlink deployment carries a row written by the same loop that
  created it. The **update** path had the same hole and gets the same guard:
  replacing a mod visits every path the OLD cache entry named, which is not
  the same as every path it deployed, so `lmm update` could delete stock
  content at a path the old entry listed but lmm never put anything at.

- **A relative `mod_path` now means the same thing everywhere (#363).** A
  hand-written `games.yaml` has always taken `mod_path: Data` as
  "`<install_path>/Data`", but `lmm game add`, `game add --from-detected`,
  the web UI's add-game form and `POST /api/v1/games` refused the same
  string outright ("the mod path must be absolute"), so one value meant two
  different things depending on how it reached lmm. Every write path now
  resolves it the way the loader does and records the **resolved absolute
  path**, so the file still reads back identically from any working
  directory. `~` is expanded first on both paths — including at an
  interactive prompt, where no shell did it — so `~/mods` is an absolute
  path rather than something joined onto the install path. The only refusal
  left is a relative mod path with no `install_path` to resolve it against,
  which now names `install_path` (the value that is actually missing).

- **A credential scrub that runs out of time says which file and what to do
  (#79).** The 45-second budget's own exit returned a bare
  `context deadline exceeded`, dropping the database path and the "close
  any other lmm process and run the command again" remedy that every other
  scrub failure carries. Both exits now share one message.

- **NexusMods `--tag` and `--category` work again (#337, #343).** The
  GraphQL client still sent `tagNames` and `categoryId`, neither of which
  NexusMods' `ModsFilter` defines any more, so **every** tag- or
  category-filtered NexusMods search failed outright with
  `Field is not defined on ModsFilter` — on the CLI and in the web UI's
  search page alike. They are now the schema's own `tag` and
  `categoryName`. One consequence worth naming: with no id-keyed category
  filter left in the schema, `lmm search --category` against NexusMods
  takes the category **name** as NexusMods spells it (`--category Armour`);
  CurseForge still takes its numeric id, and the flag's help, the man page
  and the README now say so. A recorded copy of the relevant part of the
  schema ships under `internal/source/nexusmods/testdata/`, and a new
  offline contract test checks every key and operator the client actually
  sends against it — the check whose absence let both fields rot unnoticed.
  No test contacts NexusMods.

- **`verify --fix` no longer writes the source's current bytes into a locked
  mod's pinned cache slot (#325).** The version repair already refused to
  move a locked record, but the missing-file repair then redownloaded
  anyway — and every download lands in the _recorded_ version's slot, so a
  mod pinned at v1.0 could end up holding v2.0's files while the database
  still said v1.0. The file repairs now fetch a locked ref's file only when
  the source can identify it as the recorded version's own; otherwise they
  refuse, leave the slot untouched, and report the finding as still
  outstanding with the "unlock it first" remedy. All three file repairs
  (missing file, missing checksum, pak re-ingest) report that as a
  `--fix skipped:` refusal rather than as a repair that _failed_ — nothing
  failed, and a retry would decline identically — and `--json`'s `note` is
  the short, machine-checkable `locked` for each. Unlocked mods are
  unchanged. `lmm serve`'s Health repair runs the same core tier and
  inherits this.

- **A refused import reports a cleanup it could not finish (#310).** The
  conflict refusal removes the cache entry it created, and a failed removal
  used to disappear into a debug log — leaving an orphaned copy of the whole
  archive with no signal at all. It now logs at warn level and rides the
  refusal itself: `*core.ConflictError` gains `CleanupWarnings`, surfaced on
  the `--json` error envelope as an additive `details.cleanup_warnings`
  (omitted entirely by every ordinary refusal, including every install one).
  The hard-error return between the cache write and the conflict gate — a
  profile whose `link_method` is unrecognised — also discards the entry it
  created, instead of leaking it, and the two refusal paths that carry no
  typed error announce their cleanup warnings as ordinary import warnings,
  so they reach the CLI's stderr and the web UI's progress stream rather
  than only a result document neither frontend reads on a failure.

- **`lmm profile apply`/`sync`/`switch`'s lock-refusal warning reads like
  every other lock refusal (#311).** `UpsertMod`'s refusal was a fifth
  hand-worded sentence, and became user-visible when that warning stopped
  being `--verbose`-only; it quoted the profile name where the canonical
  wording does not. It now goes through `core.LockedRefRefusalError` — the
  same sentence, the same remedies — keeping its own "(refusing to record
  vX)" datum for the version the write was asking for. `lmm verify --fix`'s
  own `--fix skipped:` sub-line for a locked version mismatch — the sixth
  and last hand-worded lock refusal — goes through the same builder, so it
  loses an em-dash, an interposed "the record is the lock's target" clause
  and a trailing full stop no other lock refusal carries.

- **A failed profile write is no longer invisible on `lmm install`'s plain
  output (#312).** When the mod installed but its profile ref could not be
  written (an unloadable profile YAML, EACCES, a cancelled create), core
  recorded "could not create profile" / "could not update profile" on
  `InstallResult.Notes` — but those notes are `--verbose`-only, so the
  default readout showed nothing and then claimed `Added to profile: <name>`
  for a ref that was never written. The notes now print on the readout
  without `-v`, that line becomes `NOT added to profile: <name>`, and the
  batch summary says the profile was not updated for at least one mod.
  `InstallResult` gains an additive `profile_write_failed` flag so a
  frontend branches on the datum instead of the sentence.

- **The install conflict block's per-mod groups print in a stable order
  (#315).** The `From <mod> (<id>):` groups the CLI prints before the
  overwrite prompt were built in a map and iterated, so the same conflict
  set listed its owners in a different order on every run. core now sorts a
  conflict list by owning mod then path (Ruling 4's determinism rule), so
  the groups fall out of that order — for `--json`'s `details.conflicts`
  and `lmm import --verbose`'s own conflict list too.

- **A relative `mod_path` in `games.yaml` is resolved against the game's
  install path (#313).** It used to be used verbatim, so
  `mod_path: Data` named a `Data` directory under whatever working
  directory `lmm` happened to be run from — a different directory per
  shell, and never the game's. It is now joined onto `install_path` at
  load, and lmm's own writers (`lmm game add`, `game add --from-detected`,
  `lmm game detect`, the web UI's add-game form and `POST /api/v1/games`)
  refuse a relative value outright, with a `mod_path`-named field error,
  rather than writing one. An entry that pairs a relative `mod_path` with
  no `install_path` at all has nothing to resolve against, so it is now
  refused when `games.yaml` is read, naming the game and the field, instead
  of falling back to the working-directory behaviour this fixes.

- **CI runs the test suite with the Makefile's timeout (#374).** The `test`
  workflow invoked `go test -race ./...` directly, so it kept Go's
  10-minute-per-binary default — the very limit `TEST_TIMEOUT` was added to
  raise, since `cmd/lmm`, `internal/core` and `internal/serve` each run for
  9–11 minutes under the race detector. A green branch could therefore fail
  CI with `panic: test timed out after 10m0s` and no failing assertion
  anywhere. The job now runs `make test-race`, so the gate and `make check`
  share one timeout — passing `GOCACHE_LOCAL=$(go env GOCACHE)` so it still
  uses the build cache `actions/setup-go` restores, rather than the
  project-local cache the Makefile defaults to for sandboxed runs (which
  would recompile every dependency under `-race` on each run).

- **A config.yaml lmm creates no longer contains settings v2 does not have
  (#390).** A first run wrote `keybindings: vim` — a key reserved for the
  TUI v2 removed, which nothing reads — and an empty `cache_path: ""`.
  Both keys still _parse_ (an existing config.yaml that sets `keybindings`
  loads and round-trips exactly as before, which is the documented
  compatibility contract), but neither is written out when it is unset.

- **An absent version or author no longer leaves a dangling label (#398).**
  A mod whose source reports no version printed as `✓ Installed: alpha v`,
  and one with no author as `Selected: StockOverride v1.0.0 by` with
  nothing after it — lines that read as truncated rather than as "this mod
  has no version". The
  label now goes with the value across `lmm install`'s search picker,
  its Selected/Installed lines, the per-mod batch progress line, the
  dependency tree, and `lmm import`'s scan summary (`(local, v)` →
  `(local)`).

- **The scan-import caveat names both of the modes it applies to (#388).**
  `lmm import`'s note read "Scan import for extract-mode games tracks mods
  in-place without caching", but its guard is "not copy mode" — so a
  `compile`-mode game (Icarus) got a sentence naming a mode its
  `games.yaml` does not say. It now reads "extract- and compile-mode
  games".

- **A prompt that can never be answered names the flag that answers it, in
  plain output too (#385).** Piping lmm without `--json` — `lmm mod lock
alpha < /dev/null`, the scripted/cron case the exit-code table exists for
  — reported `Error: reading input: EOF`, an implementation detail with no
  way forward, while the `--json` path for the very same prompt already
  named `-s/--source`. The source-selection prompt, `lmm auth`'s source
  picker and `lmm install`'s search picker now return the same remedy in
  both renderings. A genuine stdin failure (anything other than EOF) still
  reports as `reading input: …`.

  Every remaining prompt does the same: `lmm game add`'s source picker,
  catalogue search, match picker, name/path and identifier prompts;
  `lmm install`'s file picker; `lmm profile reorder -i`; and the piped-key
  fallback in `lmm auth login` that `lmm init` also drives. Each now
  answers a closed stdin with the flag or argument that supplies the
  value — the same error its non-interactive path returns, built once and
  shared, so the two cannot drift.

- **A source you have never signed in to no longer warns on every search
  (#383).** `lmm init` maps `steamworkshop` from the Steam prefill, which is
  right — Tier 1 (tracking and updating the items the Steam client already
  has) needs no key at all — but Tier 2 SEARCH does, so a default setup
  printed `warning: source steamworkshop: authentication required: …` above
  every `lmm search` result and rendered the same string as an orange block
  in the web UI's results list. An unauthenticated source is now left out of
  an all-sources search the way a source with no search capability already
  is. Once a credential IS stored, an authentication failure means that key
  is expired or revoked — a real problem — and stays a warning; searching
  the source directly with `-s` still reports it too.

  The skip is still reported, just not as a failure: a search that comes
  back empty names the sources it left out and how to sign in
  (`steamworkshop was skipped: not signed in (run: lmm auth login
steamworkshop)`, and the web UI's own wording pointing at Setup →
  Authentication). That matters most for the setup `lmm init` actually
  builds — a Steam game whose only mapped source is the Workshop — where
  the skip alone would have left both frontends claiming _none_ of the
  game's sources support searching. `--json` carries it as a new
  `skipped_unauthenticated` array on the search report, present only when
  something was skipped.

  "Signed in" counts a key supplied through the environment
  (`LMM_<ID>_API_KEY`, or a built-in's own variable), not just one stored
  by `lmm auth login`: such a key never reaches lmm's token store, so an
  expired or mistyped one would otherwise have been skipped silently
  instead of reported.

- **`lmm init` means it when it says a step can be skipped (#384).** The
  wizard opens with "Every step can be skipped - press Enter to take the
  default", then answered a bare Enter at the source step with
  `Nexus Mods: API key cannot be empty` — one error per configured source,
  for doing exactly what the banner said. An empty key in the wizard is now
  a skip, worded like every other skip in the run; `lmm auth login`, where
  you asked for the prompt, still reports it as an error. Two layout fixes
  in the same block: the source's instruction text no longer runs on from
  the `[Y/n]` answer, and it is indented under its step like everything
  else the wizard prints.

- **`lmm init`'s closing "What next" block lines up (#389).** The first four
  commands interpolated `--game <game-id>` and padded around it while the
  `lmm serve` line carried hard-coded spacing, so its description sat six
  columns out with a default game set and about seventeen without one. The
  block is now built as pairs and padded to the widest command.

- **`lmm --help` and `man lmm` name the Steam Workshop and the web UI
  (#391).** The description every help header and the man page carry
  listed NexusMods, CurseForge and custom sources — leaving out a built-in
  source with three shipped tiers and its own README section, and leaving
  out `lmm serve`, which is a frontend over the same engine rather than an
  extra. "Terminal-based mod manager" was, by 2.0, half the story.

- **`lmm game add` accepts an empty identifier for a source that has none
  (#387).** A directory source ignores the value `games.yaml` maps it to —
  the README says so, and `lmm game edit --source localmods=` has always
  written it empty — but `game add` printed "Local Mods has no searchable
  game catalog; enter this game's identifier with Local Mods directly" and
  then refused the empty answer with `Error: id is required`. Pressing
  Enter (or passing `--id ""`) is now accepted for a source that says the
  mapped value addresses nothing — a directory or manifest source, or an
  `api` source whose endpoints never interpolate `{game_id}` — provided
  `--game-id` gives the entry a key. Every other source still requires the
  identifier, including the ones with no catalogue to pick it from:
  NexusMods' game slug and Steam Workshop's appid are real, required
  values, and neither the prompt nor `--id ""` will write them empty. An
  add that would leave no usable game id is still refused, naming the
  identifier field.

- **The scoped `lmm source list` says how many sources it left out (#395).**
  With a game resolvable the list scopes to that game's sources, so a user
  who had just written their first `sources/*.yaml` ran `lmm source list`,
  did not see it, and had nothing on screen to say why. A one-line footer
  now reports `N more registered source(s) not mapped to <game> —
lmm source list --all` when there is more to show. `lmm game edit --help`
  pointed at `lmm source list` for "every one, built-in or custom", which
  is true only of `--all`; it now says so.

- **`lmm list` shows which mods are not live, without `-v` (#397).** The
  default view is ID / NAME / VERSION / AUTHOR, so a disabled, undeployed
  mod rendered identically to a working one and the header count included
  it — which is how the final review's orphaned row read as a normal mod.
  Row tinting already carried the state, but colour is gone under
  `--no-color`, in a pipe, and for anyone who cannot see it. A `STATE`
  column now marks `disabled` / `not deployed`, appearing only when there
  is such a mod (the rule the `EXTERNAL` column already follows), and the
  header says how many are disabled. `-v` is unchanged: its
  `ENABLED`/`DEPLOYED` pair says it in full.

- **The shipped man pages are no longer dated two months before the release
  (#401).** `genManDate` is pinned rather than `time.Now()`, so that
  regenerating without a help-text change produces identical bytes and the
  drift test stays meaningful — but nothing made the pin move, and 2.0.0's
  pages would have gone out dated "Jul 2026". A new test fails whenever the
  newest dated `CHANGELOG.md` section is later than the date the pages
  carry, so the release-prep commit that already runs `make man` bumps it
  too.

- **The web UI's browser E2E suite no longer stalls on a close it missed
  (#439, #486).** Sixty-four waits for a modal, menu or card to disappear
  used `chromedp.WaitNotPresent`, which does not reliably notice a removal
  that happens after the action before it — and in this interface nearly
  every close waits on a server answer — so a green test could sit out the
  whole 60-second budget about one run in ten. They all poll the page on a
  timer now (`waitGone`), a ratchet refuses any new `WaitNotPresent`, and
  the Setup tests' clicks wait for their button to stop moving first, so a
  late-loading section above the form can no longer take the click. The
  flakiest test, applying a profile from its Mission Control card, was also
  waiting for the card's "succeeded" line — which the card takes with it
  when the applied profile leaves nothing to report; it now waits for the
  job to be over either way.

- **Setup → Add Game uses the whole width, and a configured game is edited,
  not offered again (#421).** The manual add form was a fixed narrow
  column, so the "Pick an installed game…" list cut its install paths short
  even on a wide screen, and its game names did not line up. The form now
  follows the width of its panel, the installed-games lists (the picker and
  "Detect games…") set names and paths in aligned columns, a long path
  wraps instead of being cut off, and a very long game name wraps between
  words rather than squeezing every path beside it. Neither list offers a game you have
  already configured any more — it says how many it left out — and each
  row of the Games table has an **Edit…** button that opens its sources,
  mod path and loader editors together. A configured game whose mod path
  needs repair is still listed by "Detect games…", marked, so the scan can
  point you at it.

- **Three web UI accessibility gaps are closed (#442).** A library row's
  ⬆ update, ⇄ conflict and 🔒 lock badges now have names a screen reader
  reads out ("Update available: 2.0", "File conflict", "Locked to 1.0"),
  not just a hover tooltip. The library's activity line and each row's
  "Enabling…"/job line are always present and change their words, so the
  first thing they say is announced rather than lost. The row you are
  dragging in the reorder window is marked with an outline and a sunken
  background instead of being faded, so its name stays readable; disabled
  buttons and fields are likewise shown in muted colours rather than at
  half strength.

- **An enable/disable whose follow-up read fails no longer leaves a wrong or
  stuck control (#454).** On a mod's full page, a toggle whose library
  re-read failed kept showing the button from before the change ("Disable"
  on a mod that was now disabled); the page now shows the fresher answer it
  already had, and asks the server again a few seconds later. In the
  library, a toggle whose status read failed used to sit pending for a full
  minute and then report that the server had not answered; it now settles
  as soon as the library itself has been re-read.

- SQLite pragmas (foreign_keys, WAL, busy_timeout) now apply to every pooled connection via the DSN; `:memory:` databases use a single connection. (#271)
- An invalid `--log-level` value's error message no longer carries the misattributed
  `initializing service:` prefix (rejecting the flag never actually opened a service). It now
  reads `Error: invalid --log-level "<value>": expected off, error, warn, info, or debug`
  identically on every path (#284, #285)
- `lmm profile sync` on a profile with nothing to sync no longer touches the merged pak. Creating
  a missing profile.yaml through an otherwise-empty sync reached the merged-pak sync, whose
  zero-enabled-mods branch uninstalls the game's existing merged pak; it now stops after creating
  the profile, matching `lmm profile apply`'s no-changes behaviour. (#290)
- Profile-level hook overrides survive profile mutations (`config.SaveProfile` now serializes
  `hooks:`) (#295)
- Profile-level hook overrides survive `lmm profile export` → `lmm profile import`. The exported
  document carries a `hooks:` block in the same encoding a profile file uses, so an explicitly
  disabled hook (present but empty) stays disabled instead of coming back as "inherit from the
  game". An export of a profile with no overrides is byte-identical to before, and an export
  recorded by an earlier lmm (no `hooks:` key) still imports. (#296)
- `lmm profile reorder`'s ambiguous-mod-ID error lists the matching `source:modid` candidates
  sorted by source ID, instead of Go's randomized map iteration order. (#298)
- `lmm profile sync`'s add/remove/update buckets are listed in a fixed, deterministic order
  (additions in the order the mods were installed, updates and removals in profile order),
  instead of Go's randomized map iteration order. (#298)
- `lmm status` and `lmm game list` order games by game ID, instead of Go's randomized map
  iteration order. (#299)
- `lmm uninstall --dry-run` and `lmm purge --dry-run` no longer announce a merged-artifact effect
  that would not happen. Both plans now model it (`merged_artifact: {action, path}` under `--json`,
  the key omitted entirely when there is nothing to do — `omitzero`, phase-end review Minor 7;
  previously present as `null`), computed from the merge sources the operation would leave
  behind and whether the artifact is actually deployed, so a compile-game uninstall of a mod that
  contributes nothing to the merge — or a purge with nothing merged yet — prints no artifact line.
  `lmm import <archive> --json`'s `merged_pak_synced` is likewise set from the sync having run and
  succeeded rather than from the game's deploy mode. (#304, #306)
- `lmm status --game X --json` no longer swallows a failure to list the game's profiles into an
  empty-profiles document; it now fails loud, matching the plain-text path (which already did).
  Only reachable when the profiles directory exists but can't be read - a missing directory still
  returns no error. The plain-text path also drops one duplicated `listing profiles:` prefix
  (`ProfileManager.List` already wraps that error with it). (#301)
- Cancellation mid-mutation can no longer leave a mod in the DB but absent from its profile (or
  vice-versa). Every profile-file write that completes an already-applied database mutation —
  install, dependency install, archive import, adopt, profile import, profile switch, uninstall,
  `purge --uninstall`, and `mod edit`'s relink/version paths — now finishes even when the run is
  cancelled, and the run then stops with the cancellation instead of absorbing it into a per-mod
  warning and reporting success, with no exception among the flows above: `adopt`'s own last-match
  case initially missed this (the completing write finished, but the caller still counted the
  cancellation as a per-mod failure and reported success), closed in the same fix wave. The lock
  and profile-list gates that treat an unreadable profile
  as "no lock" / "no profiles" report a cancelled read rather than degrading open, and the lazy
  profile-existence check no longer reports "the profile is fine" for a read it could not answer.
  One non-cancelled-path exception: that same check now also catches a profile YAML that exists
  but cannot be loaded (a parse error or a permissions error), so a batch install into such a
  profile now aborts up front instead of running to completion and reporting success with per-mod
  warnings, and the single-mod/import paths gain a `Warning: could not create profile: …` line
  ahead of the pre-existing `could not update profile` warning. A cancellation between that
  profile-existence check and the DB row it completes is now reported (Skipped/Failed) instead of
  silently dropped, so a first-ever install's dependency can no longer land in the database and
  vanish from the result at once. A cancelled run also now prints `Cancelled.` to stderr in plain
  mode before exiting 2 (`--json` stays silent, as `--json` output is otherwise unaffected). No
  other output changes on any non-cancelled path. (#305)
- `lmm purge --dry-run --json` on an empty profile now emits the `PurgePlan` document instead of
  a `PurgeResult`, matching `import`/`profile switch`/`profile apply`/`profile sync`'s identical
  dry-run/json ordering (phase-end review Important 1). Plain-text `--dry-run` on an empty profile
  is unchanged. (#306)
- `lmm import <archive> --dry-run` previews the import instead of performing it. The archive form
  now has a real Plan/Apply pair (`core.ImportArchivePlan`): the archive's table of contents is
  READ — `archive/zip` natively, `7z l -slt` for `.7z`/`.rar` — never extracted, so a preview
  names the mod, its resolved version, the files it would deploy, any file it would overwrite,
  the merged-artifact effect on a compile game and the hooks that would run, while leaving no DB
  row, no deployed file, no cache entry and nothing in the staging root. `--dry-run --json` emits
  the plan document. Between the close wave and this change the flag was rejected outright with
  an error; scan-mode `--dry-run` is unaffected throughout. Sharing that listing step with the
  ingest also closes a small gap: `.7z`/`.rar` members are now screened for lmm's reserved
  namespace and zip-slip path traversal at plan time, the same as zip members always were —
  previously this check ran only after extraction, and only against reserved names, never path
  traversal. (#314)
- `lmm import <archive>`'s readout prints once per import, and the ID it prints is the ID saved
  (**Ruling 18**). Accepting a file-conflict prompt used to re-run the whole import, reprinting
  the `Fetching metadata…` / `Mod:` / `Source:` / `ID:` / `Version:` / `Files:` block between the
  prompt and `Deploying to game directory…`; for an archive with no `--id`, that re-run also
  minted a _second_ local mod ID, so the ID on screen was not the one written to the database.
  The command now plans once, prompts from the plan, and applies once. No other line changes; a
  forced or conflict-free import is byte-identical. One line does move relative to the readout,
  though: the `-v` `Warning: could not rename cache entry: …` note (raised while applying, not
  while planning) used to print before it and now prints after — old order `Fetching metadata…` /
  `Warning: could not rename cache entry: …` / `Mod: …` / `Warning: could not check conflicts: …`,
  new order `Fetching metadata…` / `Mod: …` / `Warning: could not rename cache entry: …` /
  `Warning: could not check conflicts: …`. (#314)
- The reasons an archive cannot be imported at all now report themselves without the
  `import failed:` prefix, because they are settled while planning rather than mid-ingest
  (**Ruling 18**). Exactly five lines change: `import failed: unsupported archive format: .txt` →
  `unsupported archive format: .txt`; `import failed: <compile-source resolver error>` →
  `<compile-source resolver error>`; `import failed: validating Bear_Mount.exmodz: …` →
  `validating Bear_Mount.exmodz: …`; `import failed: extracting archive: reserved name detected:
…` → `reserved name detected: …` (same for `path traversal detected: …`); and
  `import failed: extracting archive: 7z command not found: install p7zip-full to extract .7z and
.rar files` → the same sentence with neither prefix. Listing a `.7z`/`.rar` adds one new error
  class, `7z listing failed: …`. All of them still exit non-zero and render the `{"error", …}`
  envelope under `--json`. A failure of the ingest itself still reads `import failed: …`. (#314)

### Removed

- The interactive terminal UI (`lmm tui`) and the `internal/tui` package. v2's interfaces are the CLI and, in a later release, a local web UI (`lmm serve`). Design: `docs/plans/2026-08-27-v2-core-refactor-design.md`.

### Documentation

- Added the current v2.0.0 release-readiness checklist (#495): [checklist](docs/plans/2026-09-22-v2-release-checklist.md) records stabilization evidence, pending owner checks, and tag/publish steps

## [1.30.1] - 2026-08-08

### Changed

- Internal: all Unreal/Icarus format knowledge (base-pak location, pak
  fingerprinting, the `.pak` convert test, the native `.exmodz` test,
  merge-source kinds, and the merged/restored artifact filenames) moved
  out of `internal/core` and behind the `source.MergeCompiler` interface,
  which now states the complete contract a second compile-mode game would
  implement (#256). The one user-visible change: rejecting a mixed
  pak+exmodz install selection now names the two colliding files
  (e.g. `Mod_P.pak and Mod.exmodz`) instead of the generic wording.

### Fixed

- TUI: warnings emitted by successful updates in an apply-updates batch are
  now readable — they render as a trailing section (blank separator, one
  line per distinct warning) inside the same "update results" overlay that
  lists each update's ✓/✗ line, instead of being folded into an aggregate
  the overlay never showed. Identical warnings repeated across the batch
  (a merged-pak recompile re-emits the same profile-level asset-conflict
  diagnostics for every update that triggers it) are deduped on exact text,
  and the status line's one-row `(N warnings)` count matches the deduped
  section (#259).
- Deploy output on a compile-mode game (Icarus) no longer presents merged
  mods as individual deployments (#255). The header drops the misleading
  `using <method>` claim, each mod's `✓` line is labeled by how its content
  actually reaches the game directory — `(merged)` for merge participants,
  `(raw)` for a conversion-opted-out pak, unlabeled for ordinary loose-file
  mods — and a post-sync footer finally names the one artifact that really
  deployed (`Merged N mod(s) → zzz_LMM_Merged_P.pak`, with a
  `(N deployed raw)` count when conversions fell back). The TUI's deploy
  status line reports the same readout (`Deployed N mod(s) — merged N → …`).
  `Deployed: N` still counts merge participants, and non-compile deploy
  output is unchanged, byte for byte.
- TUI: a mutation that completes with two or more warnings now auto-opens a
  scrollable overlay listing every warning in full, instead of collapsing
  them to an unreadable `(N warnings)` status suffix — on merged-pak games
  (Icarus) those warnings are the only report of cross-mod asset conflicts
  anywhere in the app. The one-row `(N warnings)` summary stays on the
  status line, and a single warning still renders inline with no overlay
  (#253).
- Icarus: cache pruning no longer deletes a converted pak's deployable
  copy when a sibling file of the same mod+version is downloaded or
  re-ingested (#250). The copy is unclaimed by design while the merged
  pak carries the mod's content, but it is still the designated
  raw-fallback artifact — pruning it left a later conversion opt-out or
  merge failure deploying nothing, silently. Pruning now exempts any
  unclaimed file whose content matches a retained source, and the raw
  fallback additionally self-heals entries already damaged by released
  versions: the deployable copy is restored from the retained source
  (under its original archive name for imports, or a `<mod-id>_P.pak`
  name for catalog downloads, where the original name is unrecoverable)
  and redeployed.
- Uninstalling a mod whose cache entry is absent is now a no-op removal
  (still clearing tracking rows and sweeping empty directories) instead of
  an error. In particular, a DeployCompile profile with zero merge sources
  and no merged-pak cache entry — the steady state after disabling the
  last exmodz/pak mod, or a profile that never merged — no longer fails
  every subsequent sync/deploy/purge with a loud
  `removing merged pak: ... no such file or directory` error (#260).

## [1.30.0] - 2026-08-08

### Added

- Icarus: prebuilt `.pak` mods are now converted into the merged pak at
  merge time — rebased onto the game's current `data.pak` — instead of
  deploying raw and being shadowed by it (#221). Paks that embed a
  `data.EXMOD` manifest convert exactly; others are diff-derived against
  the current base. Irreconcilable paks produce a per-mod error and fall
  back to raw deploy.
- `lmm mod convert <mod-id> <on|off>` and a per-game `convert_paks`
  `games.yaml` setting (both on by default) control conversion — a pak
  ships raw if either is off; the TUI toggles the per-mod setting with
  `m`.
- `lmm verify` reports `conversion_failed` and `needs_reingest` statuses
  (plus `fixed_needs_reingest` once `--fix` repairs the latter); `--fix`
  re-ingests pre-existing pak installs into the conversion pipeline.
- JSON additions: `convert_paks` in `lmm list --json`, `lmm mod show
--json`, and `lmm game list --json`.
- TUI: a Health screen (screen `6`) — a Dashboard `Health: ...` signal
  line summarizing the local-tier verify scan, a full-width
  STATUS/MOD/FILE/VERSION/NOTE table combining verify findings (OK rows
  included, per checked file) with file-conflict rows
  (`CONFLICT`/`STALE CONFLICT`, tinted by severity) with a compact
  detail strip below, an
  explicit full (network) check (`c`), a batch fix (`F`) that runs the
  same repairs as `lmm verify --fix` behind a confirmation summarizing
  what it will attempt, by finding type, and `D` to deploy in place for a
  stale conflict; the standalone Conflicts screen (formerly screen `6`)
  is retired — its file-conflict reporting now lives here (#224).
  The verify engine itself (per-file/per-mod checks, `--fix` repairs, the
  deploy-convergence sweep) is now extracted into `internal/core`, shared
  unchanged between the CLI and this new TUI surface.
- TUI: a mod details view with full `lmm mod show` parity — `enter` on a mod
  in Installed Mods or Search opens it, `esc` returns. Opens instantly from
  data already on screen and fills in description, category, and links from
  the source in the background, so it stays useful offline (#86).

### Changed

- `internal/unrealpak` is now the standalone module
  [`github.com/DonovanMods/go-unrealpak`](https://github.com/DonovanMods/go-unrealpak),
  consumed as a dependency. No behavior change — the package moved verbatim,
  with its history, and gained a `unrealpak` CLI (`info`/`list`/`cat`/
  `extract`/`build`) that lmm does not use. (#170)
- `lmm mod show` now strips HTML from a mod's description before printing
  it, using the same cleaner the update flow and TUI already share — raw
  `<p>` tags and `&amp;` entities no longer reach the terminal (#86).
  `--json` output is unchanged: it stays the raw source markup.

### Fixed

- Pak-manifest reconciliation now claims only the cache member(s) actually
  belonging to the pak file ID being marked — matched by content against
  that file ID's retained source — instead of the entry-wide cache union
  (#241). A mod carrying a second pak-kind file ID (no real mod ships one
  today) would previously have had the first file ID's pak silently
  attributed to the second as well, feeding wrong provenance into
  deploy/prune decisions.
- TUI: the help panel's `+N more` collapse now drops rows by priority
  instead of purely by position, so a screen's headline action (e.g. the
  Search screen's `enter: open mod details` row, formerly last in its
  group and swallowed entirely at a normal 100x30 terminal) stays
  visible however large its group grows (#234). Only the current
  screen's (or pushed content's) group gets this treatment — other
  screens' rows still collapse positionally.
- Source adapters no longer alias `Description` to a copy of `Summary`
  (#235). CurseForge, custom `directory`, and custom `manifest` mods —
  none of which carry a full description — now leave the field empty, so
  `lmm mod show` and the TUI details view stop rendering the identical
  paragraph under both headings; custom `api` sources keep a mapped
  `description` but no longer fall back to the summary when it is
  unmapped. JSON contract change: `lmm mod show --json`'s `description`
  field is now empty for those sources instead of duplicating `summary`.
- Closed the test gap that let #237 ship: a new env-gated golden test
  (`ICARUS_GOLDEN_MOD_DIR`) compiles a real dual-form mod's `.EXMODZ`
  with the full pipeline and asserts the resulting pak's virtual paths
  match the author's own published `_P.pak` — the first check of
  compiled output against an artifact not produced by lmm itself
  (#242). Test-only; skips unless pointed at a local dual-form mod.
- Install-plan dependency resolution now fetches dependencies using the
  LMM game ID (translated through `source_ids` like every other fetch)
  instead of feeding the source's own stamped game ID back into the
  lookup (#230). The old path only worked while no configured LMM game
  ID happened to equal another game's upstream domain (e.g. a game
  literally named `skyrimspecialedition`); on such a collision,
  dependencies were silently looked up in the wrong game and reported
  missing.
- `lmm mod show` and the TUI mod details view no longer report a mod as
  not installed when the installed-state lookup fails outright (e.g. a
  locked or corrupted database) — only a genuine "no such row" omits the
  Installed section; any other database error now surfaces as an error
  (#236).
- `lmm verify --fix` now resolves a missing file's re-download URL against
  the source-mapped game, not the LMM game ID (#228). On a game whose
  `source_ids` maps to a different upstream domain (e.g. NexusMods
  `skyrim-se` → `skyrimspecialedition`), the repair previously queried the
  wrong game and failed. Sources with empty or identity mappings
  (directory, local) were unaffected.
- `lmm verify` no longer skips the deployment-convergence sweep when the
  profile has no installed mods, so stray lmm-deployed files (e.g.
  dangling cache symlinks left after uninstalling everything) are
  reported — and removed with `--fix` (#217).
- `lmm verify --json` now emits `"files": []` instead of `null` in the
  one corner where a filtered (`lmm verify <mod-id>`) run matched no
  rows, matching the empty-profile path's existing empty-array shape
  (#224).

## [1.29.1] - 2026-08-07

### Fixed

- Icarus mods that bundle prebuilt assets in their `.exmodz` now place those
  assets where the game actually looks. Every real `.exmodz` nests its
  `.uasset`/`.uexp` files in a directory named after the mod, and that wrapper
  was being carried into the compiled pak — so each bundled asset landed one
  directory below the base asset it was meant to override and the game
  silently ignored it. A mod whose entire effect is assets (no data-table
  rows) installed, deployed, and verified OK while doing nothing at all. The
  wrapper is now stripped when it matches the manifest name, leaving bundles
  that already store Content-relative paths untouched. Affects both
  single-mod compiles and the merged pak; reinstall or redeploy affected
  Icarus mods to pick up corrected artifacts. (#237)

## [1.29.0] - 2026-08-05

### Added

- Icarus mods that publish both a prebuilt pak and a mergeable `.exmodz`
  now install the `.exmodz` by default everywhere (TUI, `--yes`, batch and
  profile installs, and the CLI chooser's default), with descriptive
  chooser labels. Selecting both variants together is rejected — they are
  alternate forms of the same mod; `--file pak` remains the escape hatch
  for installing the prebuilt pak alone. (#211)
- `lmm game list` — a table of every configured game (ID, name, install path, mod path, deploy mode, and a compact `source:id` rendering of its sources), marking the default game (see `lmm game show-default`) and pointing at `lmm game add`/`lmm game detect` when nothing is configured yet. Supports `--json` like `list`/`search`/`source list` (#205)
- `make build` (and `make`) now stamp `git describe --tags --dirty` into the binary via `-ldflags -X`, so `lmm --version` on a dev build self-identifies (e.g. `1.28.0 (dev: v1.28.0-2-g140e3c6-dirty)`) instead of showing the same plain `1.28.0` as a release build — the confusion this fixed came up during the v1.28.0 cycle. A build exactly on the release tag (clean) still shows the plain version; a plain `go build`/`go test` (no ldflags) is unaffected. The static `version` var and man pages are untouched by construction (#208)
- `lmm verify` now detects stale deployments — game-directory files lmm
  deployed that no installed mod still provides, and dangling symlinks
  left pointing into the mod cache — and `verify --fix` removes them
  (provenance-gated: only lmm-attributed files are ever touched). (#168, #212)

### Changed

- `lmm game detect` now marks a game already present in `games.yaml` as `[configured]` (mirroring `search`'s `[installed]` convention) and excludes it from the default "all" selection, since it needs no re-offering. It stays listed, and naming its number explicitly still selects it — the same re-add/repair path `lmm game add` has always used unconditionally (games.yaml entry + a fresh empty default profile, replacing any existing one) (#205)

### Fixed

- Deploy no longer links cache files that no download manifest claims: stale
  per-mod paks left behind by pre-v1.28 exmodz installs were being deployed
  alongside the merged pak, double-applying their table edits. One
  `lmm deploy` cycle now removes such links, download commits prune the
  stale files, and the conflict scanner ignores them. Legacy cache entries
  without recorded manifests keep their exact previous behavior. (#210)
- Batch installs (dependencies present) now resolve and validate the primary
  mod's `--version`/`--file` pins before the `install.before_all` hook runs,
  so an unhonorable selection can no longer fire user hooks first. (#214)

## [1.28.0] - 2026-08-02

### Added

- CLI output is now colorized by default when stdout is a terminal, extending the existing `colorGreen`/`colorRed`/`colorYellow` accent mechanism (previously only used by `deploy`/`verify`) with a full 4-color palette (green/yellow/red/cyan, plus bold/dim) across `list`, `status`, `search`, `update`, `conflicts`, and `mod show`. Table headers are bold+cyan. `lmm list` tints the whole row identically with or without `-v` (the row-tint decision is a single shared helper keyed on the mod's actual state, not the display flag): green for the common enabled+deployed case, yellow for enabled-but-undeployed, dim for disabled. `search` tints an installed mod's whole row green; `update`'s POLICY column colors per row. `status`/`mod show` color their values, not just the odd count: `lmm status -g <game>`'s active profile and per-profile "(active)" marker are green, mod/profile counts are cyan, Link Method is cyan, Last Deploy is green (or dim when never deployed); `mod show`'s Version fields are cyan and its Update policy is colored per state (green for auto, yellow for pinned); `conflicts`' stale winner suffix is yellow; and the existing `✓`/`✗` success/failure markers extend to `update` and `mod`'s confirmation lines. Detection is TTY-aware (piped/redirected output stays plain) and layers on top of the existing `--no-color` flag and `NO_COLOR` env var (presence-only per no-color.org), which continue to work unchanged; `--json` output is never colored. Table color is applied only to already-tabwriter-padded text (accented headers, whole-row tints, or a table's genuinely last column) — never to interior cell values before they reach `text/tabwriter`, which pads columns by raw byte length and would misalign them (#112, #193)
- **Icarus built-in mod source** (`internal/source/icarus`): a public, unauthenticated Firestore-backed catalog (Project Daedalus) — `lmm search`/`install`/`update` work against it like NexusMods/CurseForge. A `.exmodz` mod file is validated and its row-level table diffs retained via a new, game-agnostic `internal/unrealpak` PAK reader/writer and the new `deploy_mode: compile` game setting (see the merged-pak bullet below for how it actually deploys); a plain `.pak` file from the same catalog is unaffected and deploys through the existing extract/copy pipeline unchanged. Base data tables are read directly from the installed game's own `data.pak`, so a merge always matches the installed game version and works entirely offline; `internal/unrealpak` reads both the stored and the Zlib-compressed entries that pak contains, using only the standard library (#136, #175)
- `lmm game detect` now recognizes Icarus (Steam App ID `1149460`) and generates a complete `games.yaml` entry for it (`deploy_mode: compile`, `sources: {icarus: icarus}`) — no more hand-editing `games.yaml` to get started. The known-games schema (`steam-games.yaml`, built-in or your own override) gained two optional fields, `deploy_mode` and `sources`, generalizing detection beyond NexusMods-only games; every existing entry is unaffected (#177)
- Custom `api` sources' `search` endpoint gains `{category}`/`{tags}` path placeholders, fed from `SearchQuery.Category`/`.Tags` (URL-escaped; multiple tags comma-joined) — previously these were silently dropped with no way for a declarative source to express category/tag filtering. A definition whose `search` path omits the new placeholders is unaffected: the values are computed but never substituted in, matching today's behavior exactly (#120)
- Compiled mods (`deploy_mode: compile`, e.g. Icarus) with more than one enabled `.exmodz` mod now compose correctly instead of silently shadowing each other: every enabled mod's table-row diffs are applied sequentially, in profile load order, into ONE merged `zzz_LMM_Merged_P.pak` per profile (named to mount last, so it always wins over a plain prebuilt `.pak`'s own table override) — two mods patching different fields of the same row, or entirely different rows of the same table, both survive; only a genuine same-field conflict is last-wins, and a bundled-asset path collision (which can't compose) is last-wins with a loud warning. This also fixes "the Friday problem" (a weekly base-pak refresh silently reverting a mod's patched tables, with nothing to notice): the merge regenerates whenever the enabled-mod set, load order, a mod's version, or the base pak itself changes. `lmm update` (CLI and TUI) reports a "recompile needed" row for the profile's merged pak (additive `--json` field `recompile_needed`/`reason`) alongside normal version updates; applying it regenerates and redeploys — pinned mods' diffs recompile normally, and a LOCKED mod's diff still participates in every merge (a lock pins that mod's own version, not the profile's merged pak). Installing/importing a `.exmodz` now only validates and retains it (a per-mod compiled pak is no longer generated or deployed); a plain prebuilt `.pak` mod, and every non-`deploy_mode: compile` game, is completely unaffected. `lmm verify` gains a matching "RECOMPILE NEEDED" warning row (`stale_compile`) for the profile's merged pak (#136, #175, #196, #197)

### Changed

- `lmm list` now displays mods in the profile's load order (the same order `lmm profile reorder` sets and the TUI's mod list already showed) instead of DB install order (`installed_at`) — the visible order is now the order that actually decides merge precedence for a `deploy_mode: compile` game. A mod installed but missing from the load order is still shown, never silently dropped, placed first (lowest priority). README and `docs/configuration.md` gain a "Merge precedence" paragraph explaining that later-in-load-order mods win conflicting table-row _fields_ (a per-field upsert; untouched fields from earlier mods survive) while bundled assets are whole-file last-wins with a warning, and that `lmm profile reorder` regenerates the merged pak immediately (#201)
- An unrecognized, non-empty `link_method` (`games.yaml`, profile files, imported profiles) or `deploy_mode` (`games.yaml`; also `lmm game detect`'s `steam-games.yaml`) is now a load-time error naming the field, the offending value, the owning game/profile, and the valid options — instead of silently falling back to the default (`symlink`/`extract`). **Breaking for configs that were already silently misbehaving:** a typo like `deploy_mode: compil` previously ran as `extract` with no warning; it now refuses to load until fixed. An empty/absent value is unaffected and keeps today's default exactly (#172)

### Fixed

- `lmm uninstall` left behind the now-empty per-mod cache directory (`<source>-<modID>/`) after removing a mod's last cached version — cosmetic litter that accumulated indefinitely. `Cache.Delete` now removes the container too, but only when it's actually empty (a mod with other cached versions, or `--keep-cache`, is unaffected) (#190)
- `lmm game detect` printed every stale-library warning twice on Linux installs where `~/.steam/steam` is a symlink to `~/.local/share/Steam` (or the reverse): both existed as candidate Steam roots, so the whole library scan — and every warning it produced — ran twice against the identical real directory. `FindSteamRoots` now dedups candidates by their resolved (symlink-followed) real path, keeping only the first; a genuinely separate second root is unaffected (#190)
- `internal/unrealpak`'s unsupported-compression-method refusal named a blank `CompressionMethods` table slot as `compression method "" (index N)` — an in-range but never-named slot, distinct from a genuinely out-of-range index. It now names the slot itself (`unnamed method N`), so the refusal is actionable instead of pointing at an empty string (#190)
- `lmm install` (and the TUI's equivalent progress line) announced a `.exmodz` compile step as "Extracting to cache..." — actively misleading, since compiling never extracts anything. It now prints "Compiling `<source>` → `<output>`..." instead, naming the actual archive and the compiled `_P.pak` output; a plain extract/copy install is unaffected and keeps today's exact "Extracting to cache..." text (#190)
- `Service.GetEffectiveLinkMethod` — the profile > game > global resolution behind every deploy/install/import/status/verify operation — no longer silently swallows an invalid profile `link_method`: since #172, `config.LoadProfile` fails loud on an unrecognized value, but `GetEffectiveLinkMethod` treated ANY profile-load error, including that one, as "no explicit override" and fell back to the game/global default with nothing surfaced — meaning a hand-edited profile with a typo'd `link_method` could deploy with the wrong method, no error, no warning. It now distinguishes that case (`errors.Is(err, domain.ErrInvalidLinkMethod)`) from a missing/unreadable profile file — which still degrades silently by design, since profiles are optional — and returns the validation error instead, propagated through every call site (`DeployProfile`, `EnableMod`/`DisableMod`, `ApplyInstall`/`ApplyUpdate`/`ApplyRollback`/`ApplyImport`/`ApplyProfileSwitch`, `lmm deploy`/`import`/`install`/`profile apply`/`verify --fix`). Narrow in practice — both save and load paths validate now, so only a profile hand-edited after the fact can trigger it — but it closes the one place #172's fail-loud contract didn't reach (#189)
- `lmm import` of a local `.exmodz` file for a `deploy_mode: compile` game (Icarus) now routes through the same compile step as a download: it resolves the game's mapped `source.Compiler`-capable source from the registry and compiles the archive against the installed base pak, caching the resulting `_P.pak` the same way `DownloadModToCache` does. Previously the import path extracted/copied `.exmodz` files as-is, landing an uncompiled archive in the cache instead of a deployable pak. A missing compiler-capable source or missing base pak now fails loud with an actionable error rather than silently caching the uncompiled file; non-`.exmodz` imports are unaffected (#173)
- `lmm mod disable` undeployed a mod's files and cleared `enabled`, but never cleared `deployed` — `lmm list -v` kept showing DEPLOYED yes after disable. The disable flow now clears `deployed` unconditionally after the undeploy attempt, even when the undeploy itself only partially succeeds (already a non-fatal, Note-reported condition), so the flag always reflects disable-intent rather than lagging behind a best-effort file cleanup. The symmetric enable path had the same gap — enabling a disabled mod re-deployed its files without ever setting `deployed` back to true — and is fixed the same way. Both `SetModDeployed` calls follow the same non-fatal Note convention already used by `DeployProfile`/`PurgeProfile` for this same setter: a failure to record the flag doesn't block the primary enable/disable outcome (#183)
- `lmm install`'s multi-select path (`batchInstallMods`, used whenever more than one search result is selected) never synced the profile's merged pak for a `deploy_mode: compile` game (Icarus): installing `.exmodz` mods this way validated and cached them but left the merged pak undeployed, silently, until a later `lmm update` self-healed it. A seam audit of every mutation entry point that can change a profile's enabled-exmodz set/order/versions found and closed 4 more gaps with the same shape — `lmm profile apply`/`profile sync`, `lmm mod edit --version`, and `lmm verify --fix` also never reached the merged-pak sync. All five now call the same shared `Service.SyncMergedPak` entry point the rest of the flows already used, instead of bypassing it. Separately, several flows that _did_ call the sync already (including single-mod `lmm install`) only recorded a failure in a diagnostic field their own CLI caller never read back — a sync failure could be completely silent, not even `--verbose`-gated. Sync failures now surface unconditionally on stderr everywhere the merged pak is synced (CLI and TUI). Also corrected three misleading messages this bug produced along the way: `lmm install`/`import` say "Installed (merged pak updated)" instead of a false "(0 files)" for a compile-mode mod (deploying zero files of its own is correct, not a failure); `lmm mod files` explains that such a mod participates in the profile's merged pak instead of suggesting it "may need to be redeployed"; and `lmm verify`'s "RECOMPILE NEEDED" row now names the real cause (a changed base pak vs. an artifact simply missing from disk) and points at `lmm update --all`, since this row is never auto-applied by a bare `lmm update` (#197)

## [1.27.1] - 2026-07-30

### Fixed

- Re-ingesting a directory-source mod into an existing cache entry for the same (source, mod, version) — `verify --fix`'s checksum repair, or any install that re-downloads into a retained entry — no longer keeps files that were deleted from the source directory: the ingest now replaces the cache entry outright instead of overlaying the source onto a copy of the old entry, so removed members disappear from the committed cache (and from what gets deployed) instead of persisting indefinitely. Safe because directory sources serve exactly one synthetic file (`main`) per mod, so there are never sibling-file members to preserve. The `main` marker's member manifest and the member-set digest are now derived from the staged copy that actually gets committed, which also folds in-root symlinks (materialized as regular files by the ingest's dereferencing copy) into the manifest/digest consistently with what is cached and deployed — previously such files were cached but unattributed. Note: for sources containing in-root symlinks, the stored digest changes shape once (the next re-ingest records the new value and converges) (#166)
- `lmm verify --fix` no longer reports "OK (checksum populated)" — and `--json` no longer flips the row to `"ok"` — for a repair that persisted nothing: success is only claimed when a checksum was actually written, and a re-download that yields no checksum to store keeps the NO CHECKSUM warning (counted in the summary) with an honest note saying why; the MISSING repair path gets the same honesty one step removed. The root cause is also fixed: local ingests now produce a checksum for the install/verify paths to record — the MD5 of the source file for file/archive ingests (matching the download path's MD5-of-archive), and a deterministic member-set digest (sorted relative path + content MD5 per member) for directory ingests, so re-ingesting an unchanged source reproduces the stored value and directory-source mods (file ID `main`) converge to a clean `verify` instead of warning NO CHECKSUM — and being redundantly re-copied into the cache — on every run, forever. Install-time recording benefits automatically, so newly installed directory-source mods start with checksums. Latent hardening: the checksum DB write now errors when it matches no installed-file row instead of silently no-opping (#164)

## [1.27.0] - 2026-07-30

### Added

- Bulk `lmm update --json` now marks a locked mod's `updates[]` entry with `"locked": true` (omitted when unlocked), the JSON sibling of the table's `[locked@<version>]` POLICY marker, so a JSON consumer can tell that a reported update will not be applied — even under auto policy or `--all` — until the lock moves or clears. Additive JSON-contract change (#143)
- `lmm status -g <game> --json` gains `effective_link_method` and `link_method_source` (`profile`/`game`/`global`): the JSON twin of the text output's effective Link Method line (profile > game > global, PR #151), which the JSON document previously had no way to express — a profile-level `link_method` override made the two outputs disagree. The existing `link_method` key deliberately keeps its game-level meaning (game override or global default) for contract stability. Additive JSON contract change — makes the release containing it MINOR (#155)

### Changed

- Development now flows through a `develop` integration branch (git-flow-lite): story PRs target `develop`, versions are bumped once per release batch, and `main` holds only released, tagged states. CI's test workflow additionally runs on pushes to `develop`

### Fixed

- A deploy-time cache-miss heal (stored file IDs gone upstream, re-resolved to the recorded version) now persists the healed FileIDs onto the installed row via the targeted `SetModFileIDs` setter, so `profile export` emits the live IDs instead of the dead ones and later cache misses resolve them directly instead of re-healing every time. The write is skipped when the resolved set is unchanged, preserving the rows' recorded checksums (#139)
- Source-linked imports (`lmm import --id`, and scan imports whose source match resolves the archive by exact filename) now resolve the archive against the source's file listing, stamp the cache entry's per-file completion marker (with its member manifest) and record the real FileIDs on the DB row and profile ref - so imported entries pass the file-granular cache-first guards instead of eating one redundant redownload, and provenance-based undeploy narrowing can attribute their members. Resolution is strictly non-fatal (offline/ambiguous keeps today's marker-less import), and never fires for local/unmatched imports (#139)
- TUI: per-mod import failures now survive into the completion outcome's warnings ("source:mod: reason", parity with profile switch) instead of appearing only as a transient live-progress line the completion message replaces — the reason and any remediation hint (e.g. the stored-files-gone message from #95) stay readable after the import finishes. Core's `ProfileImportResult.Warnings` (previously always empty, internal contract only — no JSON involved) now carries the lines; the CLI is unaffected, it already prints each failure live (#131)
- `lmm verify`'s VERSION UNVERIFIABLE hint now offers the same remedies as the deploy-time stored-files-gone error it shares a root cause with: "reinstall the mod or run 'lmm update' to adopt the current version" instead of just "reinstall to refresh the recorded version" (#131)
- `lmm install --file` is no longer silently ignored when the named mod has dependencies: the dependency (batch) install path now honors `--file` for the named mod — alone or combined with `--version`, resolving the ID(s) against the version's matches when both are given — downloading and recording every pinned file, while dependencies still auto-select their own primary file at latest. A file ID that doesn't resolve aborts the whole install up front, before any dependency is touched, matching `--version`'s existing loudness — never a silent fallback to the auto-picked file (#140)
- `--version` (and the new `--file` pin) is now resolved inside core on the no-dependencies install path too, instead of relying on a CLI-side override of the planned file list: the CLI's interactive/`--file` sub-selection within the version still wins unchanged, but a core caller that only sets the target version — e.g. a future TUI version picker — now gets that version installed rather than a silent latest, and the up-front mod-lock gate judges the version the resolved install actually records, so installing a locked mod at exactly its locked version via `--version` converges instead of being refused (#140)
- `lmm update rollback` on a locked mod no longer prints the optimistic "Rolling back..." header before the lock refusal surfaces: a CLI pre-check (mirroring the single-mod update path's) now refuses up front as a skip, naming both move-the-lock/unlock remedies, and `--json` emits the single-mod document with `status: "skipped", reason: "locked"` — parity with a locked `lmm update <mod-id>` — instead of the `{"error": ...}` shape and non-zero exit the core gate's error produced. The TUI's rollback key (`<`) likewise refuses a locked mod on the status line, pointing at the TUI's own `L` key, instead of opening a confirm modal whose action the core gate would then refuse (#143)
- TUI: when a locked mod's lock target no longer appears in the source's version list (removed or archived upstream), the `L` version picker no longer silently pre-selects the newest version with nothing marked — it pre-selects the trailing `unlock` row and notes "locked v\<version\> no longer listed" on it, so the vanished target is signalled instead of papered over (#143)
- TUI: the "Apply N update(s)?" batch modal now marks rows the apply will refuse with the CLI bulk table's own `[locked@<version>]` marker (lock state is now projected onto update rows by both providers), and a locked row's per-mod failure line now says "locked at v\<version\> — unlock or move the lock (L) to update" instead of leaking the core gate's CLI remedy commands (`lmm mod lock ...`) into an interface with its own `L` key (#143)
- `lmm profile import` now converges already-installed mods at import time: a mod installed at a different version than the imported profile records was previously classified as "already installed" and left deployed at the old version until the next `profile apply`/`switch` — it is now scheduled for reinstall at the profile's recorded version (downgrades included), replacing a live older deployment so files the new version doesn't serve are removed, and deploying straight from cache (skipping the download) when the recorded version is already fully cached. A version lock imported from a shared profile therefore takes effect — converged and recorded — without a second command (#138)
- `lmm mod edit` can no longer slip past a mod lock: re-linking a locked mod (`--source`/`--source-id`) previously deleted the locked profile entry and appended a fresh, unlocked one — silently dropping the lock — and `--version` on a locked mod wrote the database row before the profile-side refusal fired, leaving the database and profile silently diverged behind success output. Both shapes are now refused up front, before any state moves — `--version` with the same move-the-lock/unlock remedies the install/update gates give, re-linking with the unlock remedy (moving the lock can't help there, since a re-link would replace the locked entry). `--version` at exactly the locked version (realigning a diverged record with the lock) and metadata-only edits (`--name`/`--author`) still work (#146)
- `lmm verify --fix` re-links now honor a profile-level `link_method`: the two repair paths that re-create a symlink deployment orphaned by a version-record cache re-key (the verified profile's own row, and sibling-profile rows sharing the same cache dir) previously rebuilt their installer from the game-level method only, so a profile whose explicit `link_method` differs from the game's would be "repaired" back to the wrong method — re-introducing exactly the drift verify exists to fix. Each re-link now resolves profile > game > global for the profile it repairs (a sibling uses its own profile's method, not the verified one's) and records the effective method on the repaired row, the same as a deploy would (#152)
- A profile-level `link_method` is now honored during deploys instead of being silently ignored: every path that deploys into (or undeploys from) a profile — `lmm deploy`, `lmm profile switch`/`apply`, install/update/rollback, enable/disable/uninstall, redeploy, and `lmm import` — resolves the link method as profile > game > global default, with an explicit `--method` flag still beating all three. A profile switch spans two profiles and now uses each side's own method: the outgoing profile's for undeploying its mods, the target's for deploying. `lmm status <game>` shows the effective method with a `(per-profile)` marker alongside the existing `(per-game)`/`(global default)` ones (#81). **Upgrade note:** profiles saved before v1.14.1 may carry an unintended `link_method: symlink` line (a save bug wrote it into every profile file); it now takes effect and will silently override a per-game `hardlink`/`copy` setup. If `lmm status <game>` reports an unexpected `(per-profile)` method, delete the `link_method` line from `~/.config/lmm/games/<game-id>/profiles/<profile>.yaml`
- `lmm update rollback` (and the TUI's rollback) of a same-version file-only update no longer leaves the rolled-back-from file's contents deployed beside the restored one: the old and new files share one version-keyed cache directory, so the rollback's replace step deployed their union even after the forward update learned to narrow (#144). The rollback now applies the same member-manifest ownership rules with the file-ID transition reversed — current file IDs back to the pre-update ones — including the compensation path when a mid-rollback write fails. Cache entries from before member manifests existed keep the previous union behavior, silently (#150)
- A file-only update whose version string does not change (an author re-uploads a rebuilt file under the same version label, superseding the old file entry) no longer leaves the superseded file's contents deployed beside its replacement: the old and new files share one version-keyed cache directory, so the replace step deployed their union. Each downloaded file now records which cache members it contributed (a manifest inside its existing completion marker), and the update undeploys members owned solely by the superseded file — members the replacement also ships survive, and the deployed-file tracking rows follow. Cache entries from before this release carry no manifests and silently keep the previous union behavior until their next re-download; a same-version update that fails mid-write compensates precisely, restoring the superseded members and removing the uncommitted replacement's members (#144)
- `lmm install` (CLI and TUI alike) can no longer silently move a locked mod's version: installing a locked mod at any version other than its locked one — an explicit `--version`, or a plain reinstall that would land on a newer latest — is refused up front, before any hook, download, or deploy, with the same move-the-lock/unlock remedies the update gate gives; `ProfileManager.UpsertMod` itself now backstops the invariant by refusing (wrapping `ErrModLocked`) to record a different version onto a locked profile ref, and batch installs (dependency lists and multi-select installs alike) skip a locked mod before removing its previous installation or downloading anything, instead of deploying it and leaving the profile unrecorded. Installing at exactly the locked version (reinstall/repair) still works and preserves the lock (#143)
- Batch installs (multi-select and dependency lists) no longer remove a mod's previous installation before its file list has been fetched: a fetch failure now skips the mod with its existing deployment, cache entry, and database row intact, instead of uninstalling first and then failing (#143)
- Updating a multi-file mod from a source without file categories — every custom source (directory/manifest/api) — no longer pairs the update's replacement file with a stored file by listing order, a coin flip that could retain the stale main file deployed beside its replacement; when categories decide nothing, the primary flag now pairs a new main with the old main and leaves unchanged extras alone. Sources that mark only one file primary per listing (CurseForge) keep the previous list-order pairing when their category labels also fail to match (#144)
- The update no-op backstop — the loud error that stops an update which provably cannot advance the record from looping forever — now distinguishes its two shapes: when every file the source offers under the target version is already installed, the error names the likely source-side file labelling quirk instead of misleadingly suggesting `--file` when there is nothing else to pick; the reinstall/`--file` remedy remains for the case where other files exist. The branch also gains its first test coverage so a refactor cannot silently neuter it (#144)
- File selection for a version offering no primary file now picks the best file by category priority (MAIN, then OPTIONAL, UPDATE, MISCELLANEOUS) instead of whichever file the source happened to list first, in deploy-class flows and the update path alike; listings without categories keep their previous first-listed behavior (#144)
- `lmm update` (and the TUI's update-apply) no longer re-installs the version a mod is already on when the source still lists that version's file entries alongside the new ones and offers no file-supersede mapping — common on NexusMods when an author uploads rebuilt files rather than replacing them in place. File selection now resolves against the update's target version, with the mod's stored file IDs acting only as a tie-break among that version's files; sources that report no per-file versions, or whose file version legitimately differs from the mod-level version, keep the existing primary-file fallback. Previously the update re-downloaded and re-deployed the installed version, recorded that same version back onto the row (leaving `previous_version` equal to `version`), and the next check re-reported the identical update — repeating indefinitely with no error shown

## [1.26.0] - 2026-07-29

### Added

- `lmm mod lock <mod-id> [version]` locks a mod's entry in the current profile to an exact version — with no version argument, locks at the currently recorded version; with one, the version is resolved and validated against the source before the lock is written. Requires a source that can resolve versions; version-less sources are refused with a pointer to `lmm mod set-update --pin`. Locking is a metadata write, not a deploy: convergence happens on the next `profile apply`/`deploy`, and the success message says so when the locked version differs from what's installed. `lmm mod unlock <mod-id>` clears only the lock marker — the recorded version is left untouched, since it's the record, not the lock (#97)
- TUI: `L` on Installed Mods opens an async version picker (fetched from the source) to lock the selected mod or move an existing lock; picking a version confirms immediately, and a locked mod's picker gains a trailing "unlock" entry. The row flags column shows `lck` for a locked mod, outranking `pin` when both apply
- Lock state surfaces everywhere a mod's version does: `lmm list -v` gains a `LOCKED` column (the locked version, or `-`); `lmm mod show` gains an Installed section (version, profile, update policy, lock state); `lmm update`'s table appends `[locked@<version>]` to a locked mod's `POLICY` cell. `--json` output for `list` and `mod show` carries the same information additively (`locked`, `locked_version`); single-mod `lmm update --json` instead reports a refused apply as `status:"skipped", reason:"locked"`
- `lmm update` refuses to apply to a locked mod: a locked mod is still checked ("locked but informed") and reports available updates, but a single-mod `lmm update <id>` on a locked mod is refused with remedies (move the lock or unlock first; `--json` reports `status:"skipped", reason:"locked"`); `--all` and auto-policy mods skip locked mods and report them in a distinct summary line instead of applying to them
- `lmm verify` is lock-aware: a locked mod's version-record mismatch is still reported, but `--fix` refuses to rewrite a locked mod's record (other, unlocked mods in the same run are still fixed) since the record is the lock's target, not drift to repair; when a locked mod's installed version hasn't yet converged to the lock, `verify` prints an informational "lock pending convergence" note instead of treating it as an issue

### Changed

- `--pin` (`lmm mod set-update --pin`) is reframed everywhere — CLI help, TUI, README — as a check-mute rather than a version freeze: it stops `lmm update` from asking the source about a mod, but does not hold a version. To hold an exact version, lock it (`lmm mod lock`). `--pin` remains the only freeze available on sources that cannot resolve versions

## [1.25.0] - 2026-07-29

### Added

- `lmm install --version <version>` installs an exact-match version — archived/old files are searched automatically, no `--show-archived` needed — instead of always latest (closes #93)
- Version→file resolution (`Service.ResolveModVersion`), which resolves a named version to its file(s) whenever the mod's returned files actually carry version info (decided dynamically per call, not by a capability flag) — plus a new `versions` source capability that advertises `mod_files` endpoint support for display (`lmm source list`); mods/sources without file-level version data keep the existing file-ID behavior
- `lmm profile apply` and `profile switch` now converge each installed mod to the profile's recorded version — including downgrades — instead of only healing missing files; `profile import` honors the recorded version for mods it installs or redownloads, with drift on an already-installed mod converging on the next apply/switch

### Fixed

- Deploy-shaped flows (deploy, profile switch/import, `profile apply`) whose stored file ID(s) are gone upstream now heal to the mod's recorded version when that version is still available, instead of always hard-failing; the hard-fail from #95 now fires only when the recorded version itself is gone too, and its error distinguishes "file IDs gone upstream" from "installed files don't match the recorded version" — the latter points at `lmm verify --fix`
- Profile switch replaces a live older deployment when converging a mod to a newer or older version, instead of leaving the stale files on disk alongside the new ones; convergence preserves the mod's `Deployed` flag and update policy
- `lmm update`'s apply step now records the version of the file it actually installed, not the mod's overall "latest" version — `lmm verify` no longer flags a freshly-updated mod as a version mismatch
- `lmm profile apply` no longer fails to converge a version-drifted mod whose previous version's cache entry has been pruned — it now falls back to a plain install instead of erroring with "old mod not in cache", matching `profile switch`

### Security

- Archive extraction now rejects mod archives containing members under lmm's reserved `.lmm-` cache namespace (at any path depth, including members nested under a `.lmm-`-prefixed directory). Such a member could forge another file's cache-completion marker — making the cache-first guard skip a download that never happened and deploy the mod with a genuinely missing file, silently — or hide itself from deployment entirely. Consistent with the existing zip-slip and symlink-containment guards, the extraction fails and names the offending member

### Internal

- File-granular cache verification (`Cache.HasFileIDs`) replaces an existence-only check before deploying from cache, preventing a partial cache entry (missing one or more of a multi-file mod's files) from being silently deployed as if complete. Completeness is tracked with a zero-byte `.lmm-file-<fileID>` marker committed atomically alongside each downloaded file, so the check works for extracted archives (whose cached member names bear no relation to the downloaded file's name) instead of redundantly redownloading them. Cache entries created before this release carry no markers and are redownloaded once

## [1.24.1] - 2026-07-29

### Fixed

- Reinstalling or importing over an already-installed mod no longer silently resets its update policy to `notify` — a policy set via `lmm mod set-update` (`--pin`/`--auto`) now survives every reinstall/import path, since the database upsert preserves the existing policy when updating an existing record (#134)

## [1.24.0] - 2026-07-28

### Changed

- `lmm deploy`, profile switch, profile import, and `lmm profile apply` now **fail a mod** whose stored file ID(s) are no longer available upstream, instead of silently substituting the primary file — the error names the missing file ID(s) and points at the fix ("reinstall the mod or run `lmm update` to adopt the current version"). The failure is per-mod: other mods in the same operation continue. The "using primary file" fallback-warning lines are gone from both CLI and TUI output. Applying an update intentionally keeps the old fallback behavior — falling back to the new version's primary file is correct when a source has pruned the old file IDs (#95)

## [1.23.1] - 2026-07-28

### Fixed

- Database writes (delete/policy/enable/deploy/version/link-method updates on installed mods) no longer misreport a driver failure while checking affected rows as "mod not found" — the error is now returned wrapped with its operation's context instead of being read as zero rows affected (extends the `SetModVersion` fix from PR #128 to the remaining six sites in `internal/storage/db/mods.go`, and aligns that site's error wording with the sweep)

## [1.23.0] - 2026-07-28

### Fixed

- Installed mods now record the version of the file that was actually selected and downloaded, not the mod's overall "latest" version, across every install path (primary install, batch/dependency installs, profile switch, import, and the CLI's batch-install and profile-apply flows) — the mod cache is keyed to match, so a file pinned to an older release no longer gets stamped or cached under a newer version it isn't (#94)

### Added

- `lmm verify` now also checks each installed mod's recorded version against what its stored file ID(s) actually report upstream, surfacing `version_mismatch` (issue, fixable) and `version_unverifiable` (warning, not fixable — reinstall instead) statuses alongside the existing file checks
- `lmm verify --fix` repairs a `version_mismatch` by re-keying the cache entry to the source-reported version, correcting the DB row and active profile record, and re-linking symlink deployments (a blocked rename, when a cache entry already exists under the target version, is left alone and reported via a new additive `note` field rather than clobbered); since the mod cache is shared across profiles, a successful rename also corrects any other profile's stale record for the same mod (DB, profile record, and re-linking if deployed), surfaced as its own output line per profile in text mode or folded into the `note` field in `--json`
- `--json` verify output gains the optional `note` field carrying repair/skip detail — blocked cache renames, sibling-profile repair outcomes, and repair/re-download failure reasons

## [1.22.0] - 2026-07-28

### Changed

- **The last built-in special cases are gone** (#76, PR 2 of 2 — completes the source-registry design):
  - `lmm deploy -s` no longer defaults to `nexusmods` — like search/update, a game's sole configured source is used automatically and several prompt for a choice
  - `lmm import` scan-matching consults **every** configured source that can search (ID-sorted; `curseforge` still sorts first for typical setups) instead of CurseForge only, and reports which source matched; `--id` without `--source` resolves the same way instead of preferring CurseForge
  - `lmm game add` builds its menu from the registered sources instead of a fixed two-item list — sources with a game catalog (CurseForge) get the interactive search flow, everything else (NexusMods, custom sources) gets manual identifier entry; custom sources are now usable at game-creation time. An unauthenticated catalog source fails fast with the standard "authentication required" hint
  - The multi-source game prompt renders registry display names (`Nexus Mods (nexusmods)`)
- **Source listings are scoped to the active game** (#75): `lmm source list` shows the game's configured sources by default; `--all` shows the full registry with an `IN USE` column. With no game configured the full list is unchanged, and broken-definition rows stay visible in every view. The TUI Sources screen scopes the same way — `a` toggles between the game's sources and the full registry, and the panel title says which you're looking at
- `lmm auth status` now distinguishes a stored token whose source no longer declares auth from one whose source isn't registered at all

### Added

- `lmm source list --all --json` rows carry `"in_use": true` for the active game's sources (additive)

### Internal

- `Service.SourcesForGame` — the one game-to-registered-sources intersection, now backing aggregate search, import matching, and both listing surfaces

## [1.21.0] - 2026-07-28

### Changed

- **Built-in sources (NexusMods, CurseForge) now register and describe themselves through the same path custom sources use** (#76, PR 1 of 2). Every fact the CLI used to hard-code about them — display names, API-key env vars, auth setup instructions, live key validation, type labels, capabilities — now comes from the source itself via small optional interfaces; the hard-coded auth/instructions/validation/type-label/capability switches are gone (the remaining identity-aware sites — the multi-source game prompt's display names, deploy's default source, import matching, and `game add`'s menu — are PR 2's normalization scope). Zero configuration changes: legacy env vars (`NEXUSMODS_API_KEY`, `CURSEFORGE_API_KEY`), stored tokens, and `games.yaml` behave exactly as before.
- The interactive `lmm auth login`/`logout` picker now offers **every** registered source that declares auth — including custom sources — instead of only the two built-ins (previously custom sources had to be named explicitly)
- `lmm auth status` lines now render the display name alongside the ID, e.g. `Nexus Mods (nexusmods): not authenticated (run: lmm auth login nexusmods)`, uniformly for built-in and custom sources. Auth display names generally now come from each source's own `Name()` — NexusMods renders as "Nexus Mods" (previously "NexusMods") in login/logout/picker text

### Internal

- New `internal/source` metadata interfaces (`EnvKeyProvider`, `KeyValidator`, `AuthInstructionsProvider`, `GameCatalog`, `TypeLabeler` + `TypeLabelOf`) with conformance tests across all five source types; built-ins now declare capabilities explicitly instead of relying on the all-true default
- One registration pipeline in `cmd/lmm/root.go`; the hand-synced CLI/TUI type-label switches are gone

## [1.20.1] - 2026-07-27

### Added

- **CI test workflow** (`.github/workflows/test.yml`): gofmt check, `go vet`, and the full suite under the race detector on every push to main and every pull request — the repo previously had no CI test run at all. A matching `make test-race` target runs the same suite locally.

### Internal

- Coverage backfill across the layers furthest from their targets — all tests pin existing behavior, no production code changed: domain enum parsers/String methods (78→100%), linker deploy lifecycle incl. Undeploy/IsDeployed for all three strategies, CleanupEmptyDirs, and the deliberate deploy-over-existing-file overwrite semantics (40→77%), storage config Save/DeleteGame/ListProfiles/DeleteProfile (66→80%), db mutation setters (69→76%), cache Size (63→81%), steam VDF parsing/library discovery/DetectGames (41→81%), CurseForge and NexusMods client endpoints via mocked HTTP (63→84%, 68→74%), and `lmm conflicts` driven end-to-end through the real command path incl. `--json`
- Fixed a latent test-order landmine: a cancelled context cached on the Cobra root-command singleton by one test poisoned every later bare `Execute()` call in the binary, failing context-sensitive tests under `-shuffle=on`

## [1.20.0] - 2026-07-27

### Added

- **Man pages are now generated from the CLI's own help text** via a hidden `gen-man` command and a `make man` target, with a test that fails whenever help text changes without regeneration — ending the drift that had left every hand-written page stale since v1.0. Coverage grew from 13 pages to 49: first-ever pages for `tui`, `import`, `source`, `auth`, and `uninstall`, plus every `game`/`mod`/`profile`/`update` subcommand and the shell-completion family
- Release archives now include the man pages (`docs/man/man1/`)

### Changed

- **CLI help-text overhaul** — `--help` output was rewritten to man-page quality across every command: `lmm --help` now documents exit codes (0 success, 1 error, 2 cancelled) and file locations; `lmm update --help` documents both `--json` document shapes (bulk check vs single-mod/rollback) and the non-zero exit on a failed check; `conflicts` documents the winner/stale output and JSON fields; `verify` documents all five output states and the exact `--fix` scope; `auth login`/`logout` document that any source declaring `auth` works positionally (the interactive picker remains built-ins only); `install` documents the `--id`+`--file` skip-search workflow, `--show-archived`, and `--version`'s not-yet-supported guard; `search` documents `--category`/`--tag` source support honestly; the root `--json` flag help now lists all eight JSON-capable commands

### Fixed

- Command tests no longer corrupt the shared command tree: ~36 test sites reparented real subcommands onto throwaway roots without restoring them (Cobra's `AddCommand` never detaches from the previous parent), and one test permanently poisoned `status`'s cached inherited-flags set with a duplicate `--game` flag — invisible until the man-page generator became the first consumer to depend on the tree's integrity

### Documentation

- README currency pass: TUI search described as infinite scroll (`n`/`p` skip a paneful — the old "next/previous page" wording predated v1.19.0), dependency auto-install marked shipped in the Roadmap (contradicted the Features list), architecture tree gained `internal/tui` and the `custom`/`steam`/`httpclient` source packages, the commands table gained `import`, `game add`, `game detect`, `mod edit`, and the missing `install`/`uninstall` flags, plus new Exit Codes and Import sections, file locations for `sources/*.yaml` and the `downloads/` staging dir, and a CHANGELOG link
- `docs/configuration.md`: profile-level `link_method` is now documented as parsed-but-inert at deploy time (#81) — effective precedence is game-level then global — and the file gained a Custom Sources cross-reference it always claimed to have
- The original PRD moved to `docs/plans/archive/2026-01-22-PRD.md` with a historical banner (OAuth, a Settings screen, and its `games.yaml` schema never shipped as written)
- Repo `CLAUDE.md` architecture/file-location guidance brought current

## [1.19.0] - 2026-07-27

### Changed

- **TUI search results are now a single infinite-scrolling list — no pages.** Each search asks every source for enough rows to fill the visible results pane by itself (minimum 10 — never fewer than before — capped at 50 per source, a limit verified against the live NexusMods API); scrolling near the end quietly fetches more from every source, and keeps doing so until each is exhausted. The footer reports load status instead of a page number — "X of Y loaded" for a single source with a known total, otherwise "X loaded · more available" while more can still be fetched or "all X shown" once everything has been. `n`/`p` jump a paneful at a time instead of turning a page. The per-search fetch size is fixed at submit time; a terminal resize applies from the next search.

## [1.18.3] - 2026-07-27

### Fixed

- **Test isolation (cmd/lmm)**: a package-level `TestMain` now points the `configDir`/`dataDir` globals at throwaway temp dirs before any test runs, so every command test is hermetic in any run order or `-run` subset (#115). Previously, tests that never assigned the globals (e.g. `TestInstallCmd_NoGame`, `TestListCmd_NoGame`) fell back to the user's real `~/.config/lmm` — a subset run resolved the real default game and stalled on the interactive source-picker prompt; the full suite passed only through accidental ordering. `TestPackageGlobals_HermeticDefaults` pins the guard.

## [1.18.2] - 2026-07-27

### Fixed

- `lmm install --version` now fails with a clear "not yet supported" error (pointing at the version-resolver work) instead of silently installing the latest version
- The TUI nav bar now compresses at narrow widths — number cells, with the current screen keeping its label, then numbers only below ~44 columns — instead of truncating the last screen entry into an ellipsis at 80 columns

## [1.18.1] - 2026-07-27

### Fixed

- **Directory sources now follow symlinked mod directories.** A symlinked subdirectory used to be silently invisible to both the scanner and cache ingest (classified by raw dirent type, which never reports "directory" for a symlink); both now stat through the link. A symlink cycle is now caught and reported as a clear error instead of recursing forever, and a stat failure other than a dangling symlink propagates instead of silently dropping the entry from the scan.
- Mod names ending in a real "V" are no longer over-trimmed — `ModV-1.0` now parses as name `ModV`, version `1.0` (previously the trailing "V" was eaten and the name became `Mod`); names like `MyMod-v1.0`, where the "v" genuinely belongs to the version, still parse as before
- `ModInfo.xml` is now found case-insensitively, in both directory and archive mods
- Dependency-resolution failures during install planning (a real fetch failure, not just a source lacking the capability) are now surfaced as warnings — on the CLI's stderr and in the TUI's install-confirm modal — instead of silently degrading to "no dependencies". **A plan carrying only these warnings (no actual dependencies or conflicts) now prompts for confirmation unless `--yes` is given**, where it previously proceeded silently
- Local imports now cache files under their declared filename rather than the local path's own (often temporary) basename
- A failed staging copy during install/import no longer leaves stale `.staging` debris behind in the mod cache
- `lmm source list` reports each broken source definition once instead of twice (an init-time warning plus its own table row said the same thing twice); `--json` now emits `[]` for an empty result instead of `null`
- All-sources search pagination now stops at genuine exhaustion instead of offering a reachable, empty next page from summed per-source totals, and the aggregate pager no longer shows a misleading total-page count
- A game whose configured sources all lack search capability now says so plainly, on both the CLI and the TUI, instead of the generic "No mods found."; under `--json` the notice goes to stderr so stdout stays a single document
- Demo (`--prototype`) search now matches this same honesty: canned all-sources pages carry the same exhaustion/attempted signals as a real search, and show a sample per-source warning
- The TUI's and CLI's no-sources-configured wording now match exactly

## [1.18.0] - 2026-07-26

### Added

- **The Installed Mods list now marks mods actually updated this session.** A `*` appears in the flags column next to any mod a confirmed update apply brought current — not merely checked — distinguishing "confirmed and applied" from "checked, still pending, or failed partway through." A pinned mod that was also updated this session (a manual apply overrides the policy for one run) shows both flags together as `pin *`
- Every dashboard layout now shows a real **Last Deploy** row instead of a placeholder: never-deployed profiles read "never," a recent deploy reads as a relative age ("3h ago"), and anything a week or older falls back to an absolute date
- `lmm status <game>` gains a `Last Deploy:` line in its text output, and `--json` gains a matching `last_deploy` field — omitted entirely (not `null`) when the profile has never been deployed, so existing consumers that don't expect the key see no change

### Fixed

- **The root `--no-color` flag (and the `NO_COLOR` environment variable) now reach the TUI.** Previously only the CLI's plain-text output honored them; launching the TUI ignored both and always rendered in color
- The nav bar now marks the current screen with a `•` marker instead of relying on color alone to distinguish it — needed once `--no-color` could actually disable color in the TUI, but also a plain accessibility improvement on its own
- A picker choice (e.g. the update-policy picker) made while another action is already running, or while a confirmation modal is pending, used to vanish with no feedback; it now leaves a muted "busy — choice ignored" status hint, as long as nothing more important already owns the status line
- An input modal's error message (e.g. an invalid profile name) now clears the moment the user resumes typing, instead of lingering stale against newly-typed text until the next submit attempt
- Two status-line writes — profile purge's "nothing to do" and profile delete's "refused" messages — could previously stomp a running action's own live status or progress text; both now defer to it instead of overwriting it

## [1.17.1] - 2026-07-26

### Fixed

- **The TUI no longer overflows short terminals.** Every screen now renders within its height budget at any terminal size: dashboard panels clamp overflowing content with a `+N more` tail, and the installed-mods, profiles, sources, search-results, and conflicts lists scroll to follow the selection (with `↑/↓ N more` indicators) instead of letting the highlighted row walk invisibly off-screen while the detail pane kept tracking it
- Dashboard panels and the sources list truncate over-wide rows instead of letting long game, profile, or mod names wrap and silently grow the rendered height past the terminal
- Error and empty states (load failure, search failure, zero search results) clamp long error messages and queries for the same reason
- The search detail pane fits its fixed fields into short panes, tolerates pathologically narrow panes with zero-width value columns, and styles an `installed` status to match the results list

### Changed

- The TUI snapshot harness (`UPDATE_TUI_SNAPSHOTS=1`) now captures every screen — including a populated search — instead of only the dashboard, under the new naming `{theme}-{screen}-{width}x{height}.ansi`

## [1.17.0] - 2026-07-26

### Fixed

- **`lmm update <mod-id>` and `lmm update rollback <mod-id>` now honor `--json`.** Previously every success path printed human text and only failures produced JSON, so piping the single-mod form to a parser worked only when the command failed. Both forms now emit exactly one JSON document on stdout: `{mod_id, name, from_version, to_version, changelog, status, reason}` with `status` one of `updated`, `up_to_date`, `skipped` (with `reason` `pinned` or `local`), `available` (dry-run), or `rolled_back`. The `changelog` field is HTML-stripped like the human output, but untruncated. Failures still write no document — the error is emitted as the sole `{"error": ...}` with a non-zero exit, preserving the one-document invariant. This is distinct from the bulk `lmm update --json` document, which reports a check over many mods rather than a single applied event
- `--json --verbose` no longer leaks download/progress text onto stdout ahead of the JSON document in the single-mod update and rollback paths
- `lmm update --json` with zero installed mods printed `No mods installed.` as plain text. The bulk form now emits the standard check document with an empty `updates` array; the single-mod form reports the standard mod-not-found error as JSON. Plain-text output is unchanged

## [1.16.0] - 2026-07-25

### Changed

- **`lmm update` now exits non-zero when the update check itself fails.** Previously it exited 0 even when every source errored, so a script could not tell a completed check from a failed one. Partial results are still printed and auto-updates are still applied before the non-zero exit — the change is the exit status, not the work done. **If you script `lmm update`, check your error handling**: a run that used to appear to succeed during an outage will now fail
- `lmm update --json` gains an `error` field, set only when the check failed. The document is otherwise unchanged, and stdout still contains exactly one JSON document in the failure case

### Added

- `lmm update --json` gains a `skipped` block reporting how many installed mods were never checked, by reason (`pinned`, `local`). An empty `updates` array previously meant both "nothing to update" and "nothing was looked at", with no way to tell them apart
- The TUI's update check reports skipped mods as a `Not checked:` warning, matching what the CLI prints

### Fixed

- `lmm update` printed "All mods are up to date" when every installed mod was a local import. Local mods have no remote source and are filtered before any source is queried, so nothing was ever compared. Local and pinned mods are now reported separately, since the remedies differ — a pin can be lifted, a local mod can never be checked
- `lmm update <mod-id>` failed with "mod X not found in profile Y" (exit 1) for a local mod that _was_ in the profile. The lookup matched on source as well as ID, and the resolved source is the game's configured remote, so a local mod could never match. It now says the mod is local and exits 0; a mod genuinely absent from the profile is still an error. A mod belonging to a different configured source now names the source to retry with, instead of claiming the mod is missing
- The TUI reported a local mod as "already up to date" for the same reason, and now says it is local

## [1.15.0] - 2026-07-25

### Added

- `lmm list --verbose` gains a `POLICY` column showing each mod's update policy (`notify`, `auto`, or `pinned`), and `lmm list --json` gains a matching `update_policy` field. The field is emitted unconditionally rather than gated on `--verbose`, since a JSON consumer has no other way to see that a mod is held back from updates
- The TUI's Installed Mods rows gain a flags column marking pinned mods with `pin`. Pin state was previously discoverable only by opening the `P` policy picker on each mod one at a time

### Fixed

- `lmm update <mod-id>` reported a pinned mod as "already up to date". Pinned mods are filtered out before their source is ever queried, so no version comparison happened and a newer version may well have existed. It now says the mod is pinned, at which version, and names the command that unpins it. The TUI's equivalent message had the same problem and the same fix
- `lmm update` no longer prints "All mods are up to date" when every installed mod was skipped as pinned, and now reports how many pinned mods it skipped when there were any

## [1.14.1] - 2026-07-25

### Security

- `~/.local/share/lmm/lmm.db` is now created owner-only (`0600`), along with its `-wal`/`-shm` sidecars, and the data directory is created `0700` instead of `0755`. The database stores auth tokens in plaintext, and SQLite created it world-readable under a typical umask, so any other local user could read your NexusMods/CurseForge API keys. Permissions are re-applied on every open, so existing installs are fixed the next time `lmm` runs. This is a mitigation, not a replacement for encrypting the tokens themselves (#79)

### Fixed

- Profiles no longer accumulate a `link_method: symlink` line the user never set. `LinkMethod.String()` never returns an empty string, so the `omitempty` tag never fired and every profile mutation (create, add/remove mod, reorder, set-default, import) rewrote the file with a phantom override; exported profiles carried it to other machines too. The key is now written only when explicitly set. Note the profile-level override still has no effect at deploy time — that remains #81
- Downloads and local-archive imports are staged under `~/.local/share/lmm/downloads` (the location the PRD has always specified) instead of `$TMPDIR`. `/tmp` is tmpfs on most modern distributions, so large mod archives were being downloaded and extracted in RAM

### Changed

- Dropped the `mod_cache` table (schema v11). It was created by the v1 migration and never read or written — the cache is keyed entirely by directory layout, with no database mirror to fall out of sync

## [1.14.0] - 2026-07-24

### Added

- TUI conflicts screen (key `6`, in the screen-jump/nav rotation): lists every game-directory file two or more enabled mods provide, with the current owner, the load-order winner, every other providing mod, and a "stale" marker when the deployed copy no longer matches the winner; selecting a row shows a resolution hint. `D` deploys the active profile directly from this screen. The Dashboard's conflict count now reflects real detection instead of a placeholder
- Inline load-order reorder on Installed Mods (`J`/`K`, also `ctrl+down`/`ctrl+up`): swaps the selected mod with its neighbor and persists the new order immediately; a hint reads "order changed — deploy (`D`) to apply" until you redeploy, and the list itself now renders in load order
- Update rollback in the TUI (`<` on Installed Mods), behind a confirmation prompt — the TUI equivalent of `lmm update rollback`; a mod with no previous version is refused on the status line instead
- A changelog viewer in the update flow (`v` on the apply-updates confirmation modal): opens a scrollable overlay of the selected update's changelog, or a "View changelog" picker naming each `<mod> <from> → <to>` first when several updates are pending. `v` also works on an Installed Mods row after a check, showing that mod's changelog from the most recent results
- A per-mod "update results" overlay after a confirmed update batch finishes: one `✓ <mod> <from> → <to>` or `✗ <mod>: <error>` line per update, mirroring the CLI's per-mod output, so the applied set is visible beyond the status-line count
- Profile import in the TUI (`I` on Profiles): a "path to YAML" input, followed by a categorized preview (new mods, already-installed mods, overwrite/cross-game warnings), then downloads and installs as needed with an optional immediate switch to the imported profile
- Profile export in the TUI (`E` on Profiles): a "path to save" input prefilled with a default filename; refuses to overwrite an existing file
- `lmm conflicts` now prints a `Winner:` line per conflict (the load-order winner, with a stale marker and redeploy hint when it disagrees with the current owner); `--json` gains matching `winner`/`stale` fields
- Info overlays (deployed-files panel, changelog viewer) now scroll, instead of clipping content taller than the panel
- Core: `GetProfileConflicts`, `ApplyRollback`, `PlanImport`/`ApplyImport`, `CleanChangelog`, and `OrderByProfile` extracted into `internal/core` so the TUI and CLI share the same logic; CLI behavior is unchanged (byte-identical output) aside from the `conflicts` sorting/`Winner:` additions above

### Changed

- Multi-mod deploy paths (profile apply/switch, purge order) now iterate mods in profile load order deterministically, instead of an unspecified order — reordering and redeploying now reliably flips which mod wins a file conflict. This is a user-visible behavior change for any profile with unresolved file conflicts
- `lmm conflicts` output is now sorted by file path

### Fixed

- `lmm conflicts` could never actually detect a conflict: ownership was tracked in a single-owner deployed-files table, so a per-mod "which files does this mod provide" query could never collide with another mod's. Conflict detection now sources each enabled mod's provided files from its cache manifest, while ownership still comes from the deploy records

## [1.13.1] - 2026-07-23

### Security

- Profile names and game IDs are now validated before any filesystem access: values that are empty (or whitespace-only), contain path separators, or contain ".." are rejected with a clear "invalid profile name" / "invalid game ID" error. Previously a name like `../../../evil` passed to `lmm profile create`/`delete` — or a crafted `name`/`game_id` in a `profile import` file — would be joined into the profile path unchecked, letting profile save/delete write or remove `.yaml` files outside `~/.config/lmm/games/<game>/profiles/`. The guard lives in the storage layer, so the CLI, TUI, and profile import all share it.

### Fixed

- TUI: the new-profile modal now rejects names containing path separators or `..` inline (matching the config layer's validation), instead of only surfacing the failure after submit

## [1.13.0] - 2026-07-23

### Added

- TUI purge behind a confirmation view (`X` on Dashboard/Installed Mods), streaming per-mod progress via the shared `core.PurgeProfile` flow (#61); an empty profile short-circuits with a "no mods installed" message. The `purge --uninstall` variant deliberately remains CLI-only
- Per-mod deployed-files panel (`f` on Installed Mods), listing the files a mod has placed in the game directory
- Update-policy editing (`P` on Installed Mods): a notify/auto/pin picker with the mod's current policy marked
- In-TUI game switcher (`g`, any screen): pick from configured games to rebind the session (data providers, active profile, sources) and reload; `--prototype` demo mode gets a second canned game to switch to
- Profile create (`c`) and delete (`d`) on the Profiles screen; delete refuses the active profile, and create validates duplicate names inline
- Help overlay (`?`) restructured into per-screen key groups, with the current screen's group listed first and a height-capped "+N more" tail; the Dashboard's `enter` action is now documented

### Fixed

- TUI: an in-flight data load racing a game or profile switch could momentarily repopulate the screen with the prior game's or profile's data; loads are now generation-checked so a stale load can no longer overwrite a newer one

## [1.12.3] - 2026-07-23

### Fixed

- Flagless CLI commands now operate on the game's active profile (the one set by `lmm profile switch`) instead of always using the profile literally named "default" (#66). Affected every command that takes `-p/--profile`: `list`, `deploy`, `install`, `uninstall`, `update`, `update rollback`, `mod enable/disable/set-update/files/edit`, `import`, `search`, `conflicts`, `verify`, `purge`, and `profile reorder`. An explicit `-p` still wins, and a fresh setup with no profiles keeps the "default" convention. The TUI already resolved the active profile correctly and now shares the same resolver.

### Changed

- `--profile` flag help text now uniformly reads "(default: active profile)"; several commands previously documented the literal "default" fallback

## [1.12.2] - 2026-07-23

### Fixed

- Profile switch: enabling a mod whose install record lives under a different profile (reachable via `profile export`/`import` or hand-edited profile lists) now creates the record under the target profile, so a later switch away undeploys it — previously the files were deployed but invisible to the target profile, leaving an orphaned deployment and a spurious "failed to update … mod not found" warning (#60)

### Removed

- Dead code: `ProfileManager.Switch` and its rollback helpers — an older, unused second switch implementation superseded by `PlanProfileSwitch`/`ApplyProfileSwitch` (#60)

## [1.12.1] - 2026-07-23

### Changed

- Core: the `lmm purge` command's logic is extracted into `core.PurgeProfile`, and `deploy --purge` and `lmm purge` now share a single purge implementation (previously three slightly-diverged copies, one dead) — CLI output is byte-identical, pinned by output-fidelity tests (#61). This also readies purge for the TUI's Phase 6 confirmation view (#37).

### Fixed

- `lmm purge` and `lmm deploy --purge` now honor cancellation (Ctrl-C) between mods and report the partial result, instead of always purging the full list

### Removed

- Dead code: `purgeDeployedMods` (superseded by the core deploy flow in v1.11.0, zero call sites since)

## [1.12.0] - 2026-07-21

### Added

- TUI install-from-search (`i`): plans the selected search result first (files, resolved dependencies, conflicts, size), then confirms and streams download/extract/deploy progress; a successful install re-runs the current search so the result's installed marker updates immediately; unlike the CLI, a file conflict never blocks the TUI's single confirmation — it auto-proceeds and reports each overwritten file as a warning instead; a dependency-having install whose PRIMARY mod fails reports the shortfall (e.g. "Installed 1 of 2 mod(s)") instead of a false "Installed" success
- TUI update checking and batch apply (`u` on Dashboard/Installed Mods): checks every checkable installed mod, then confirms and applies all eligible updates sequentially with per-update download progress; the Dashboard's Updates count populates with the real number after a check
- Profile switches that need mods not yet installed now work from the TUI instead of being refused — the confirmation modal discloses what will be downloaded, and confirming downloads and installs them as part of applying the switch
- Core: install/update flows extracted (`PlanInstall`/`ApplyInstall`/`ApplyUpdate`) so the TUI and CLI share the same logic; CLI behavior preserved byte-for-byte, including the file-conflict overwrite prompt's exact position (fires after download/extract, before deploy) and decline behavior (one negligible exception: a rare batch-install checksum warning lost its leading indent)

### Changed

- TUI: quitting while an action is running now cancels it immediately but waits for the current step to finish (bounded to a few seconds) instead of exiting mid-download
- TUI: a capability gap or missing authentication now names the CLI command appropriate to the action that hit it (install vs. update), instead of always suggesting install
- TUI: hook configuration is now cached for the session and re-read on profile switch or restart; previously every action re-read hooks.yaml and config.yaml, so hand-edits mid-session had no effect until explicitly refreshing

### Fixed

- `lmm mod disable --verbose` again prints the undeploy-failure warning, dropped in v1.11.0's extraction of `DisableMod`, restored byte-identical to its pre-1.11.0 wording
- `lmm mod enable`/`lmm mod disable --verbose` no longer drop diagnostics accumulated before a later fatal error (e.g. an undeploy warning followed by a database failure)
- TUI: a data race between an in-flight search and a completing profile switch, both reading/writing the session's active profile concurrently
- TUI: a profile switch that partially fails while downloading mods now surfaces the per-mod failures as warnings instead of reporting a plain "Switched to X" success

## [1.11.0] - 2026-07-20

### Added

- TUI mutating actions behind confirmation prompts: enable/disable (`e`), uninstall (`x`), and deploy (`D`) on Installed Mods (`D` also works from the Dashboard), and profile switch (`enter` on a non-active Profiles row) with a plan preview — every action opens a confirmation modal (`y`/`enter` confirms, `n`/`esc` cancels) and reports its outcome on a status line, including a warning count when the underlying flow reported any
- `--prototype` mode demos all of the above against simulated data, including a canned profile that demonstrates the profile-switch needs-downloads refusal
- Core: mutation flows extracted from the CLI into `internal/core` (`EnableMod`/`DisableMod`, `UninstallMod`, `DeployProfile`, `PlanProfileSwitch`/`ApplyProfileSwitch`) so the TUI and CLI share the same logic; CLI behavior is unchanged

### Changed

- `lmm deploy --purge`'s per-mod `uninstall.before_each` hook-skip diagnostic now prints to stderr with the mod's name attached (was an unattributed line on stdout) — the one intentional CLI output change from this phase's core extraction

### Fixed

- TUI quit now cancels any in-flight search or action context instead of leaving it running past program exit (#42 lifecycle item)
- TUI: screen-cycling (`tab`/`shift+tab`, `↑↓`/`h`/`l`, and the direct screen-jump keys) no longer auto-focuses the search input when it lands on Search — only `/`, `3`, and selecting "Search Archives" from the Dashboard menu do (all three are explicit search intent); `Esc` still blurs. Corrects 1.10.0's Changed entry below, which described the old always-focus behavior as intentional
- TUI: Installed Mods and Profiles rows no longer misalign on long names — both now derive proportional column widths from the panel width and hard-truncate every field instead of a fixed-width column with no truncation
- TUI: the footer's opaque `e/x/D: mutate` hint is now explicit (`e: enable/disable · x: uninstall · D: deploy`), and no longer risks the footer line overflowing the terminal by one row on narrow widths

## [1.10.0] - 2026-07-18

### Added

- Aggregate search: `lmm search` without `--source` now queries every source configured for the game concurrently, with per-source failures reported as warnings
- Search results (CLI and TUI) show each mod's source; the TUI search defaults to "All sources"
- TUI Sources screen (key `5`) mirroring `lmm source list`

### Changed

- TUI: every entry path into the Search screen (`3`, tab-cycling, the dashboard menu, and `/`) now focuses the search input immediately, so typing can start right away; `Esc` unfocuses it so screen-level keys (`s` source cycling, navigation, `n`/`p` paging) work again

### Fixed

- TUI search: a long per-source warning on a zero-results all-sources search no longer wraps inside the results panel and grows it past its height budget
- `lmm search --limit -1` (or any negative value) no longer panics; a non-positive `--limit` now shows all results instead of crashing (or, for `0`, silently returning none)
- `lmm search --limit N` now requests `N` results from each source instead of always requesting a source's internal default (20) and only truncating downward; a query with more than 20 true matches was previously stuck at the first 20 with no way to see more, regardless of `--limit`

## [1.9.0] - 2026-07-15

### Added

- API source type: describe a GET+JSON REST API declaratively (endpoint templates + dot-path mappings) and use it as a mod source — search, install (including install-by-ID-only definitions), and update checks
- `lmm source validate --probe` — live smoke test for a definition (directory scan, manifest fetch, or API call; `--id` probes get_mod for search-less API definitions)

### Fixed

- API source search and file-listing endpoints no longer error on a JSON `null` list (e.g. `{"results": null}`, the standard zero-hits shape for Go-backed APIs) — it's now treated as an empty result set

## [1.8.0] - 2026-07-15

### Added

- `lmm auth status` reports auth-capable custom sources (stored token or env var, masked)
- `lmm auth status` lists stored tokens whose source is no longer registered (e.g. a removed custom-source definition file), with a `lmm auth logout` hint to remove them

### Fixed

- `lmm auth logout` works for sources whose definition file was removed
- Update checks translate installed mods to each source's mapped game ID (fixes NexusMods update checks for games whose lmm ID differs from the Nexus domain)
- Remote manifest fetches are bounded by a 30-second timeout and no longer block other operations on the same source

### Security

- Header- and query-mode manifest API keys are only sent to file downloads on the manifest's own scheme+host (a manifest pointing files at a third-party CDN no longer leaks its key there, in either form)
- Header-mode API keys are stripped before a file download follows a redirect off the original request's scheme+host (Go's HTTP client otherwise forwards custom headers across redirects)
- `maskAPIKey` fully masks keys of 8 characters or fewer instead of 7, so short keys no longer expose most of their characters

### Changed

- Download checksums (MD5 + SHA-256) are computed in a single streaming pass

## [1.7.0] - 2026-07-14

### Added

- Manifest source type: publish a JSON/YAML mod list (https URL or local file) and use it as a full source — search, install, within-source dependencies, and update checks
- Declared `sha256` checksums in manifests are verified on download
- API-key authentication for custom sources (`auth.api_key` in the definition; `LMM_<ID>_API_KEY` env var or `lmm auth login <id>`)

### Fixed

- **Manifest source installs no longer orphaned**: mods found through a source mapped to a non-empty, different value under a game's `sources:` block (the README-documented pattern for manifest `game_ids` filtering, e.g. `my-repo: skyrim`) now save with the correct game ID, so `lmm list`/`update`/`uninstall` can see them after install
- **Query-mode API keys no longer leak into error output**: a manifest source or file download using query-string authentication (`auth.api_key.in: query`) could print the API key in plain text as part of a network-failure error message; failures now redact the key
- **Honest `lmm auth login` feedback for custom sources**: custom sources no longer show a fabricated "Validating... done" (they have no generic validation endpoint) — they now report "Stored (validated on first use)." instead. The rejection for an unrecognized source name now also mentions that a registered custom source with auth declared is an option

## [1.6.0] - 2026-07-14

### Added

- `lmm source list` — list built-in and user-defined mod sources
- `lmm source validate <file>` — validate a user-defined source definition
- User-defined source definitions loaded from `~/.config/lmm/sources/*.yaml`
- Directory source type: use a local folder of mods as a first-class source

### Fixed

- **Directory source installs no longer orphaned**: mods found through a directory source mapped with the README-documented empty value (`sources: {my-mods: ""}`) now carry the correct game ID end-to-end, so `lmm list`/`update`/`uninstall` can see them after install
- **`lmm source list` shows every definition**: a definition whose source fails to construct (e.g. missing directory path) now shows as an `error` row instead of being silently dropped, and a definition colliding with a built-in source ID no longer relabels the built-in's row — the built-in stays `built-in` and the collision gets its own `error` row
- **Hidden entries ignored by directory sources**: dot-prefixed entries (`.git`, etc.) under a directory source's path are no longer listed as installable mods
- **Local file ingest restricted to directory sources**: a `file://` download URL is now only trusted from directory sources, closing a path where any other source returning `file://` could pull arbitrary local files into the cache
- Negative `page` values in directory source search no longer panic; they clamp to the first page
- **Archive mods now read embedded `ModInfo.xml` metadata**: a `.zip`/`.jar` mod in a directory source (e.g. `donovan-aio.zip` containing `donovan-aio/ModInfo.xml`) now resolves name/version/summary/author from the archived `ModInfo.xml` instead of saving an empty record with only a filename-derived name and version

## [1.5.0] - 2026-07-13

### Added

- **TUI search** — Real source search from the TUI: query input with focus-aware key routing (`/` to focus on the Search screen, or jump there from other screens; `enter` to execute the search), per-source search with cancellation (stale results discarded), installed-result markers, detail panel for the selected result, CLI-parity pagination (`n`/`p` navigation), source cycling (`s` to switch between a game's configured sources), and first-class auth-required guidance (displays the login command needed).

### Changed

- **DataProvider boundary v2** — Single-fetch `Overview`, `Sources`, and `Search(ctx, source, query, page)` replace the Phase 3 read-only methods; the Bubble Tea program context now threads into all data loads.

## [1.4.0] - 2026-07-13

### Added

- **`lmm tui` (read-only)**: The TUI now runs against real app data — Dashboard, Installed Mods, and Profiles views load the configured game, default profile, and installed mods through a narrow read-only provider. Search shows an honest placeholder until source search is wired in. `--prototype` remains as a side-effect-free demo mode.
- **TUI theme snapshots**: Committed ANSI captures of all four themes at 80x24 and 120x36 under `docs/assets/tui/`, regenerable with `UPDATE_TUI_SNAPSHOTS=1 go test ./internal/tui -run TestGenerateThemeSnapshots`.
- **Dashboard enter-to-open**: The dashboard menu is defined once, and Enter opens the selected entry's screen.

### Changed

- **TUI internals**: Key handling flows through the shared KeyMap; status text styles live in the theme; the TUI uses the terminal's alternate screen.

## [1.3.10] - 2026-04-26

### Changed

- **TODO comments converted to issues**: Two in-code `TODO`s now have tracking issues — fuzzy-matching for local imports (#27) and CurseForge batch-mods endpoint (#28). The comments themselves are reduced to one-line pointers
- **Test isolation fix**: `TestUninstallCmd_NoGame`, `TestSearchCmd_NoGame`, `TestUpdateCmd_NoGame`, and `TestUpdateRollbackCmd_NoGame` now set `configDir = t.TempDir()` so they pass in isolation. They previously relied on a previous test having already pointed `configDir` away from the user's real `~/.config/lmm`, which would otherwise leak a default-game and skew the assertion

### Notes

- Phase 6b (move per-command flag globals to scoped structs) is intentionally skipped: the existing `var (foo string; bar bool)` + `init()` binding pattern is idiomatic Cobra, and converting it would not fix the persistent root-flag globals (`gameID`, `configDir`, `dataDir`, etc.) that drive the test-isolation issue. Better to revisit if a concrete pain point appears

## [1.3.9] - 2026-04-26

### Changed

- **Shared source HTTP client**: New `internal/source/httpclient` package centralises auth-header injection (`apikey` for NexusMods, `x-api-key` for CurseForge), 401 → `domain.ErrAuthRequired` mapping, JSON decoding, and bounded error-body reads. Both source clients now compose this rather than each maintaining their own near-identical `doRequest`. Source-specific status handling (CurseForge's 403 disambiguation and 404 → `ErrModNotFound`) plugs in via the optional `ErrorMapper` callback. Recorded-response tests pass without modification, proving no behavioural change

## [1.3.8] - 2026-04-26

### Changed

- **`runInstall` decomposed**: 608-line `runInstall` split into focused helpers — `searchAndSelectMods` (paginated interactive search), `selectInstallFiles` (file picker with --file / --yes / interactive), `downloadSelectedFiles` (per-file progress + checksum), and `confirmInstallConflicts` (overwrite prompt). Top-level `doInstall` now orchestrates these in ~320 lines instead of inlining everything
- **Profile commands wrapped with `withGameService`**: All 9 `runProfileX` functions (list, create, delete, switch, export, import, sync, reorder, apply) now extract their bodies into `doProfileX` helpers and run through the lifecycle middleware. Resolves the `install.go` / `profile.go` carve-out left over from Phase 1b
- **Game subcommands**: `runGameSetDefault` now uses `withService`. Saves the same `requireGame` / `initService` boilerplate that was already removed from the rest of `cmd/lmm/`

### Notes

- Deferred: moving profile-switch / -apply / -import orchestration into `internal/core/profile.go`. Even after the wrap, the three biggest profile commands are 228–271 lines because they interleave UI prompts with state mutation; a clean split needs a designed core API and is out of scope for this phase

## [1.3.7] - 2026-04-26

### Changed

- **Service boundary tightened**: Removed the `Service.DB()` and `Service.Registry()` accessors that let CLI code reach into `*db.DB` / `*source.Registry` directly. Replaced 28+ external usages with focused service methods (`SaveInstalledMod`, `DeleteInstalledMod`, `SetModEnabled`, `SetModDeployed`, `GetDeployedFilesForMod`, `GetFileOwner`, `GetFilesWithChecksums`, `SaveFileChecksum`) and factory helpers (`Service.GetInstaller`, `Service.NewInstallerWithLinker`, `Service.NewProfileManager`, `Service.NewUpdater`). `GetFileOwner` now returns `(sourceID, modID string, found bool, err error)` so callers no longer import the `db` package
- **`core.DeployedFile`**: New service-boundary view type returned by `GetFilesWithChecksums`, replacing the leaked `db.FileWithChecksum`

## [1.3.6] - 2026-04-25

### Changed

- **Composite errors stay inspectable**: Multi-cause errors (primary + rollback / cleanup) now use a typed `domain.DeployError` whose `Unwrap() []error` exposes every cause to `errors.Is` / `errors.As`. Replaces 9 `fmt.Errorf("...%w; ...%v")` sites in `internal/core/installer.go` plus the `joinSwitchErr` helper in `profile.go` and the database-close compound in `service.go`. Output stays close to the prior format (`...; rollback failed: ...`, `...; cleanup failed: ...`)

## [1.3.5] - 2026-04-25

### Changed

- **Context propagation**: Cobra commands now run under a signal-aware context (SIGINT/SIGTERM cancel in-flight I/O). Replaced 18 mid-stack `context.Background()` calls with `cmd.Context()` so cancellation reaches all source/storage/installer calls
- **CLI lifecycle middleware**: Extracted `withService` and `withGameService` helpers in `cmd/lmm/helpers.go`, removing repeated `requireGame` + `initService` + `defer Close` boilerplate from auth, conflicts, deploy, game-add, import, list, mod, mod-edit, purge, search, status, uninstall, update, and verify commands. `install.go` and `profile.go` are deferred to a follow-up that decomposes their large RunE handlers
- **Single auth-prompt source**: New `authPromptError` helper replaces the 5 duplicated `errors.Is(err, domain.ErrAuthRequired)` formatting blocks across `search`, `install`, and `update`

## [1.3.4] - 2026-04-22

### Changed

- **List output defaults**: `lmm list` now shows a narrower default table (`ID`, `NAME`, `VERSION`, `AUTHOR`) and keeps operational fields like source, enabled state, deployment state, and link method behind verbose output

## [1.3.3] - 2026-04-21

### Fixed

- **NexusMods filename normalization**: Path-like `file_name` values from NexusMods are now sanitized to a safe basename before they reach the CLI, cache, or installer, avoiding bogus nested relative paths in file selection and cache writes
- **Archive detection without extensions**: Downloaded archives are now identified by file signature as well as filename extension, so ZIP/7z/RAR downloads still extract correctly even when the source filename is missing or malformed
- **Import path handling**: The CLI import streaming-copy helper now also creates destination parent directories before writing, matching the cache/import behavior used elsewhere

## [1.3.1] - 2026-02-12

### Changed

- **Consolidated version comparison**: `CompareVersions`, `IsNewerVersion`, and `parseVersionParts` moved to `domain/mod.go` as the single source of truth, eliminating duplication between `core/updater.go` and `source/nexusmods/nexusmods.go`
- **ModKey helper**: Added `domain.ModKey()` to replace ad-hoc `sourceID + ":" + modID` string concatenation across 6+ files
- **Deduplicated install logic**: Extracted `batchInstallMods` to replace ~400 lines of near-identical code in `installMultipleMods` and `installModsWithDeps`; extracted `selectPrimaryFile`, `truncateChecksum`, and `runInstallHook` helpers
- **Nil-safe hook accessors**: Added 10 nil-safe getter methods on `ResolvedHooks` (e.g., `GetInstallBeforeAll()`) to simplify verbose nil-check patterns in CLI code
- **Transaction safety**: Wrapped `SaveInstalledMod`, `SwapModVersions`, and `replaceModFileIDs` in database transactions to prevent partial writes
- **Streaming file copy**: `copyDir` now uses streaming I/O (`copyFileStreaming`) instead of `os.ReadFile`/`os.WriteFile` to avoid memory spikes on large mod archives
- **Reused Downloader/Extractor**: `Downloader` and `Extractor` are now persistent fields on `Service` instead of being recreated per download, improving HTTP connection reuse

## [1.3.0] - 2026-02-11

### Added

- **Search pagination**: Search results are now paginated (10 per page) with `[n] Next page` and `[p] Previous page` navigation
- **Cancel search**: Press `q` during mod selection to cancel without selecting (works in both single and multi-select modes)
- **Total result count**: CurseForge searches show total available results; NexusMods gracefully handles unknown totals

### Changed

- `ModSource.Search()` now returns `SearchResult` struct with pagination metadata (`TotalCount`, `Page`, `PageSize`)
- `Service.SearchMods()` accepts `page` and `pageSize` parameters for paginated queries

## [1.2.0] - 2026-02-10

### Added

- **Mod edit command**: `lmm mod edit <id>` to manually correct mod name, version, author after import
- **Source re-linking**: Re-link local mods to CurseForge/NexusMods with `--source` and `--source-id` (auto-fetches metadata)
- **Expanded metadata**: Store and display author, summary, and source URL for mods
- **Import with --id**: `lmm import <file> --id 12345` fetches metadata from source (defaults to CurseForge)
- **Manual download guidance**: When CurseForge blocks API downloads, shows direct URL and import command
- **Verbose list**: `lmm list -v` now includes author column

### Changed

- `--id` flag on import no longer requires `--source` (defaults to curseforge)
- `lmm mod info` now shows source URL when available

## [1.1.0] - 2026-02-05

### Added

- **Automatic source detection**: Commands auto-detect which mod source to use from game config
  - Single source configured: Uses it automatically (no `--source` flag needed)
  - Multiple sources configured: Prompts for selection
  - `-y` flag on install auto-selects first source (for scripting)
  - `--source` flag still works to explicitly specify a source

- **Better CurseForge search ranking**: Search results now prioritize name matches over description/tag matches, then sort by download count

- **Interactive game add**: `lmm game add` searches CurseForge for games by name and guides you through configuration (no need to manually find game IDs)

- **CurseForge Support**: New mod source alongside NexusMods
  - Search, download, install, and update mods from CurseForge
  - `lmm auth login curseforge` to authenticate with API key
  - `CURSEFORGE_API_KEY` environment variable support
  - Dependency detection from CurseForge file metadata
  - Configure in games.yaml: `sources: { curseforge: "432" }` (numeric game IDs or slugs like "minecraft")

## [1.0.0] - 2026-01-29

### Added

- **Steam game auto-detection**: `lmm game detect` scans Steam libraries and offers to add known moddable games to `games.yaml`
  - Parses `libraryfolders.vdf` and `appmanifest_*.acf`
  - Known games map for Skyrim SE, Starfield, Fallout 4, Elden Ring, Witcher 3, and others
  - Prompts to add selected games (e.g. 1,2 or all or none); creates default profile per game
- **JSON output**: `--json` flag on `list`, `status`, and `search` for scriptable output
- **CLI polish**: Exit codes 0=success, 1=error, 2=user cancelled; `--no-color` and `NO_COLOR` env support; `ErrCancelled` for cancelled operations
- **Verify --fix**: `lmm verify --fix --game <id>` re-downloads missing cached mod files and updates checksums (skips local mods)
- **Documentation**: Man pages (`docs/man/man1/`), configuration reference (`docs/configuration.md`), CONTRIBUTING.md

### Changed

- Verify command `--fix` now implements re-download for missing files (was placeholder)

## [0.12.0] - 2026-01-29

### Added

- **Installation Hooks**: Run user-defined scripts before/after mod operations
  - Configure hooks per-game in `games.yaml` with optional per-profile overrides
  - Hook points: `install.before_all`, `install.before_each`, `install.after_each`, `install.after_all`
  - Same pattern for `uninstall.*` hooks
  - Environment variables: `LMM_GAME_ID`, `LMM_GAME_PATH`, `LMM_MOD_PATH`, `LMM_MOD_ID`, `LMM_MOD_NAME`, `LMM_MOD_VERSION`, `LMM_HOOK`
  - Contextual failure handling: `before_*` hooks abort (unless `--force`), `after_*` hooks warn only
  - `--no-hooks` global flag to disable all hooks at runtime
  - Configurable timeout via `hook_timeout` in `config.yaml` (default 60s)
- **Batch Install/Uninstall**: New `InstallBatch` and `UninstallBatch` methods in installer

### Changed

- All mod commands now support hooks: `install`, `uninstall`, `deploy`, `purge`, `update`, `update rollback`, `import`
- Commands now have `--force` flag to continue despite hook failures

## [0.11.0] - 2026-01-28

### Added

- **Automatic dependency installation**: `lmm install` now resolves and installs mod dependencies automatically
  - Shows install plan with dependencies in topological order
  - Warns about dependencies not available on source (external deps like SKSE)
  - `--no-deps` flag to skip dependency installation
  - `-y` flag auto-confirms dependency installation

## [0.10.0] - 2026-01-28

### Added

- **Local Mod Import**: `lmm import <archive-path>` imports mods from local archive files
  - Supports ZIP, 7z, and RAR archive formats
  - Auto-detects NexusMods naming pattern (ModName-ModID-Version.ext) for update linking
  - Extracts to mod cache and deploys to game directory
  - Flags: `--profile`, `--source`, `--id`, `--force`
  - Local mods tracked with source ID "local"
- **NexusMods Filename Parsing**: Automatically extracts mod ID and version from filenames like `SkyUI-12604-5-2SE.zip`
  - Strips trailing timestamps from version strings
  - Normalizes version format (replaces dashes with dots)
  - Falls back to UUID for mods without recognizable patterns

### Changed

- `lmm list` now shows "(local)" for mods imported from local files
- Update checker skips local mods (no remote source to check)

## [0.9.0] - 2026-01-28

### Added

- **Conflict Detection**: Warns when installing mods that overwrite files from existing mods
  - Tracks file ownership in database (per profile)
  - Shows conflicts before install with prompt to continue or cancel
  - `--force` flag to skip conflict prompts: `lmm install --force`
  - Database migration V7 adds `deployed_files` table
- **Mod Files Command**: `lmm mod files <mod-id>` lists all files deployed by a mod
  - Useful for debugging and understanding mod contents
  - Shows files tracked in database (mods installed with 0.9.0+)
- **Conflicts Command**: `lmm conflicts` shows all file conflicts in current profile
  - Lists each conflicting file path
  - Shows which mod owns the file vs which mods also want it
  - Helps identify and resolve mod conflicts

### Changed

- Installer now tracks deployed files per mod in database
- Uninstall now removes file tracking records

## [0.8.0] - 2026-01-28

### Added

- **Checksum Verification**: MD5 checksums are calculated during download and stored
  - Checksums computed during download using TeeReader (zero extra I/O)
  - Stored per-file in database for integrity verification
  - Displayed after each file download (truncated for readability)
  - `--skip-verify` flag on install to skip checksum storage
- **Verify Command**: `lmm verify` checks integrity of cached mod files
  - Verifies all cached mods: `lmm verify --game skyrim-se`
  - Verify specific mod: `lmm verify 12345 --game skyrim-se`
  - Shows OK, MISSING, or NO CHECKSUM status for each file
  - `--fix` flag placeholder for future re-download functionality

### Changed

- Database schema V6: Added `checksum` column to `installed_mod_files` table
- `DownloadMod` now returns `DownloadModResult` with checksum information

## [0.7.8] - 2026-01-28

### Added

- **Deployed State Tracking**: Separate `enabled` and `deployed` states for mods
  - `enabled` = user intent (wants this mod active)
  - `deployed` = current state (files are in game directory)
  - `lmm list` now shows both ENABLED and DEPLOYED columns
  - Purge sets `deployed=false` while preserving `enabled` state
  - Deploy sets `deployed=true` without changing `enabled` state
  - Allows purging and redeploying without losing user's enabled/disabled preferences
- **Deploy All Flag**: `lmm deploy --all` deploys all mods including disabled ones
  - Useful after a purge when you want to deploy everything
  - Without `--all`, only enabled mods are deployed

### Changed

- Database schema V5: Added `deployed` column to track deployment state separately from enabled state

## [0.7.7] - 2026-01-28

### Added

- **Purge Command**: `lmm purge` removes all deployed mods from a game directory
  - Resets the game directory back to its pre-modded state
  - Mod records are preserved by default; use `lmm deploy` to restore
  - `--uninstall` flag also removes mod records from database
  - `--yes` flag skips confirmation prompt
  - Useful when mods get out of sync or you want to start fresh
- **Deploy Purge Flag**: `lmm deploy --purge` clears all deployed mods before deploying
  - Ensures a clean slate before deploying mods
  - Useful for switching deployment methods or fixing sync issues
- **Renamed Command**: `lmm redeploy` is now `lmm deploy`

## [0.7.6] - 2026-01-28

### Fixed

- **Multi-File Install**: When installing multiple files from the same mod, only the first file was being downloaded and extracted. The remaining files were skipped because the cache directory already existed. Now all selected files are properly downloaded and extracted to the cache.

## [0.7.5] - 2026-01-27

### Added

- **UpsertMod API**: New `ProfileManager.UpsertMod()` method for atomic add-or-update operations
  - Updates mod in place if it exists (preserves load order position)
  - Appends to end if mod is new
  - Single save operation instead of two
  - Replaces error-prone `RemoveMod` + `AddMod` pattern

### Changed

- **Profile Operations**: Install, update, sync, switch, apply, and import now use `UpsertMod`
  - More reliable FileID updates during re-installs
  - Cleaner code with centralized profile modification logic

## [0.7.4] - 2026-01-27

### Fixed

- **FileIDs Persistence**: FileIDs were not being written to profile YAML files
  - Added `file_ids` field to profile config format
  - Profile save/load now properly handles FileIDs

## [0.7.3] - 2026-01-27

### Added

- **Auto-Sync FileIDs**: Profile YAML now automatically stays in sync with actual file selections
  - Install: Profile updated with downloaded FileIDs
  - Update: Preserves file selections, updates both DB and profile
  - Profile switch/import/apply: Auto-sync FileIDs after installing mods
  - Profile sync: Updates FileIDs for existing mods that are missing them

## [0.7.1] - 2026-01-27

### Fixed

- **Re-install Cleanup**: When re-installing a mod (e.g., to change file selection), old files are now properly removed from the game directory before installing new files
- **Cache Cleanup**: Old cache is deleted before downloading new files during re-install, ensuring a clean slate
- **Profile Export/Import FileIDs**: File IDs are now preserved when exporting and importing profiles
  - `lmm profile export` now includes FileIDs for each mod in the exported YAML
  - `lmm profile import` uses FileIDs from the imported profile to restore exact file selections
  - `lmm profile apply` and `lmm profile switch` also respect FileIDs for new installs and re-downloads

## [0.7.0] - 2026-01-26

### Added

- **Multi-File Install**: `lmm install` now supports selecting multiple files per mod
  - Select files like mods: `1,3,5` or `1-3` or `1,3-5`
  - Useful for mods with main file + optional patches or multiple optional files
  - `--file` flag accepts comma-separated file IDs for scripting
- **File ID Tracking**: Mods now track which specific file(s) were downloaded from the source
  - When re-downloading (cache missing), restores the exact file(s) the user originally installed
  - Supports multiple files per mod (e.g., main file + optional patches)
  - New database table `installed_mod_files` stores file IDs per mod
  - Falls back to primary file if stored IDs are no longer available on the source
- **Cache-Missing Re-download**: Mods that exist in the database but are missing from cache are now automatically re-downloaded
  - `lmm profile import` - Shows "cache missing" category separately, re-downloads as needed
  - `lmm profile apply` - Detects cache-missing mods when enabling, triggers download
  - `lmm profile switch` - Detects cache-missing mods, triggers download
  - `lmm redeploy` - Re-downloads from source instead of failing when cache is missing
  - Useful when cache directory changes, files are deleted, or profile is imported on a new machine

### Changed

- **Database Schema**: Migration V4 adds `installed_mod_files` table for tracking downloaded file IDs

## [0.6.9] - 2026-01-26

### Added

- **Cache-Missing Re-download** (superseded by 0.7.0): Initial implementation without file ID tracking

## [0.6.8] - 2026-01-25

### Added

- **GitHub Releases**: Automated release builds via GitHub Actions and GoReleaser
  - Creates Linux amd64 and arm64 binaries on tag push
  - Archives include README, LICENSE, and CHANGELOG
  - Checksums provided for verification
- **Go Install Support**: `go install github.com/DonovanMods/linux-mod-manager/cmd/lmm@latest`

### Changed

- **Module Path**: Changed from `lmm` to `github.com/DonovanMods/linux-mod-manager` to enable go install

## [0.6.7] - 2026-01-24

### Added

- **Status Default Game**: `lmm status` marks the default game with `(default)` in the game list

## [0.6.6] - 2026-01-24

### Added

- **Enhanced Status Output**: More detailed game information in `lmm status`
  - Shows installed mod count per game and total across all games
  - Shows link method with indicator for per-game overrides
  - Shows cache path with indicator for per-game vs global default
  - Shows source mappings in verbose mode
  - Summary view (`lmm status -v`) shows game ID, path, and link method columns
  - `*` suffix indicates per-game overrides in summary view
- **Cache Path in List**: `lmm list -v` shows cache path in verbose header

## [0.6.5] - 2026-01-24

### Added

- **Configurable Cache Path**: Set `cache_path` in `config.yaml` to store downloaded mods in a custom location
  - Supports `~` expansion for home directory paths
  - Useful for storing mods on a separate drive or faster storage
  - Defaults to `~/.local/share/lmm/cache/` if not set
- **Per-Game Cache Path**: Override the global cache path for individual games in `games.yaml`
  - Set `cache_path` per game to store that game's mods in a custom location
  - Priority: per-game `cache_path` > global `cache_path` > default

## [0.6.4] - 2026-01-24

### Added

- **Search Command**: Shows `[installed]` marker for mods already in your profile
  - Matches the existing behavior in the install command
  - Optional `--profile` flag to check against a specific profile

## [0.6.3] - 2026-01-24

### Added

- **Deployment Method Tracking**: `lmm list` now shows a DEPLOY column indicating how each mod was deployed (symlink, hardlink, or copy)
  - Link method is saved per-mod when installing, updating, or redeploying
  - Helps identify which mods use which deployment strategy

### Changed

- Database schema V3: Added `link_method` column to track deployment method per mod

## [0.6.2] - 2026-01-24

### Fixed

- **Per-Game Link Method**: Install, update, and redeploy commands now correctly use per-game `link_method` from `games.yaml`
  - If a game specifies `link_method` in `games.yaml`, that method is used
  - If not specified, falls back to global `default_link_method` from `config.yaml`
  - Different games can now use different deployment methods (symlink, hardlink, copy)
  - Affects: `lmm install`, `lmm update`, `lmm update rollback`, and `lmm redeploy`

## [0.6.1] - 2026-01-24

### Added

- **Redeploy Command**: `lmm redeploy` to re-deploy mods from cache to game directory
  - Re-deploy all enabled mods: `lmm redeploy`
  - Re-deploy specific mod: `lmm redeploy <mod-id>`
  - `--method` flag to try different link methods (symlink, hardlink, copy)
  - Useful when changing deployment methods or refreshing mod files

## [0.6.0] - 2026-01-24

### Added

- **Profile as Source of Truth**: Profiles now fully track mod state
  - Installing a mod automatically adds it to the current profile
  - Uninstalling a mod removes it from the current profile
- **Profile Sync Command**: `lmm profile sync` updates profile YAML to match installed mods
  - Use when profile gets out of sync or migrating from pre-profile installs
- **Profile Apply Command**: `lmm profile apply` makes system match profile
  - Installs missing mods, enables/disables as needed
  - Use after manually editing a profile YAML
- **Enhanced Profile Switch**: Switching profiles now installs missing mods
  - Shows preview of changes (disable/enable/install)
  - Prompts for confirmation before making changes
- **Enhanced Profile Import**: Importing profiles can install missing mods
  - `--force` flag to overwrite existing profiles
  - `--no-install` flag to skip installing missing mods
  - Shows preview of which mods need to be downloaded

### Changed

- Profile switch now shows detailed diff before switching
- Profile import shows summary of installed vs missing mods

## [0.5.3] - 2026-01-24

### Added

- **Multi-Select Install**: Select multiple mods from search results using range syntax
  - `1,3,5` - Select specific mods by number
  - `1-3` or `1..3` - Select a range of mods
  - `1,3-5,8` - Mix both formats
  - Each mod is installed sequentially with automatic file selection

## [0.5.2] - 2026-01-24

### Added

- **Install Command**: Search results now show `[installed]` marker for mods already in your profile

## [0.5.0] - 2026-01-24

### Added

- **Mod Enable/Disable**: New commands to enable or disable mods without uninstalling
  - `lmm mod enable <mod-id>` - Redeploy mod files from cache to game directory
  - `lmm mod disable <mod-id>` - Remove mod files from game directory, keep in cache
  - Disabled mods show as "no" in the ENABLED column of `lmm list`
  - Re-enabling a mod does not require re-downloading

## [0.4.0] - 2026-01-24

### Added

- **NexusMods Update Detection**: `CheckUpdates` now queries NexusMods API for current mod versions and compares against installed versions using semantic version parsing
- **Mod Dependency Fetching**: `GetDependencies` queries NexusMods GraphQL API for mod requirements, returning dependencies as `ModReference` entries

### Fixed

- **Uninstall Cleanup**: `lmm uninstall` now properly undeploys mod files from the game directory and cleans up the mod cache (unless `--keep-cache` is specified)

### Changed

- **NexusMods OAuth**: Clarified that NexusMods uses API key authentication, not OAuth. The `ExchangeToken` method now returns a clear error message directing users to use `SetAPIKey()` or the `NEXUSMODS_API_KEY` environment variable

## [0.3.0] - 2026-01-23

### Added

- **Update Management**: Complete update workflow with policies and rollback
  - `lmm update --game <game>` - Check all mods for updates, apply auto-updates
  - `lmm update <mod-id> --game <game>` - Update specific mod
  - `lmm update --dry-run` - Preview what would update
  - `lmm update --all` - Apply all available updates (not just auto-updates)
  - `lmm update rollback <mod-id>` - Rollback to previous version
  - `lmm mod set-update <mod-id> --auto|--notify|--pin` - Set per-mod update policy
- **Per-mod Update Policies**:
  - `notify` (default) - Show available updates, require manual approval
  - `auto` - Automatically apply updates when checking
  - `pinned` - Never update this mod automatically
- **Rollback Support**: Previous version preserved in cache after updates
- **Database Migration V2**: Added `previous_version` column for rollback tracking

### Changed

- **CLI**: `lmm update` now shows update policy column in output
- **CLI**: Auto-updates are applied immediately when checking for updates

## [0.2.0] - 2026-01-23

### Added

- **Mod Download**: Complete download pipeline for installing mods
  - `lmm install "query"` - Search for mods by name and install interactively
  - `lmm install --id <mod-id>` - Install directly by mod ID (for scripting)
  - `lmm install -y` - Auto-select first/primary options (no prompts)
  - Download progress bar with size tracking
  - Archive extraction: ZIP (native Go), 7z/RAR (via system `7z` command)
  - Mod file caching with version-aware storage
  - Automatic deployment to game directory via symlinks
- **NexusMods API**: File listing and download URL generation
  - `GetModFiles()` - List available download files for a mod
  - `GetDownloadURL()` - Get CDN download URL for a specific file
- **Domain Types**: `DownloadableFile` type for files available from mod sources
- **Core Components**:
  - `Downloader` - HTTP file download with progress tracking and atomic writes
  - `Extractor` - Archive extraction with zip-slip protection
- **Authentication**: NexusMods API key authentication
  - `lmm auth login` - Authenticate with NexusMods using personal API key
  - `lmm auth logout` - Remove stored credentials
  - `lmm auth status` - Show authentication status
  - Secure token storage in SQLite database
  - Support for `NEXUSMODS_API_KEY` environment variable
  - Automatic token loading on startup
- **CLI**: Helpful error messages when authentication is required

### Fixed

- **CLI**: NexusMods source now properly registered on startup (search was failing with "source not found")
- **CLI**: Removed downloads column from search output (GraphQL doesn't return this data)

### Changed

- **CLI**: `lmm install` now accepts search query instead of mod ID (use `--id` for direct ID)
- **NexusMods**: Search now uses GraphQL v2 API for proper server-side search (no auth required for basic searches)
- **NexusMods**: REST API v1 still used for mod details, files, and downloads (requires API key)

### Removed

- **TUI**: Removed terminal UI to focus on CLI functionality first (see BACKLOG.md)

## [0.1.0] - 2026-01-23

### Added

#### Core Infrastructure

- Domain types: `Mod`, `InstalledMod`, `Game`, `Profile`, `ModReference`
- SQLite database with migrations for mod metadata and auth tokens
- YAML configuration for games and profiles
- Mod file cache with version-aware storage

#### Mod Sources

- `ModSource` interface for abstracting mod repositories
- Source registry for managing multiple mod sources
- NexusMods REST API v1 client with mod fetching and browse functionality

#### Mod Management

- Service facade orchestrating all mod operations
- Installer with download, extract, and deploy functionality
- Updater with semantic version comparison
- Dependency resolver with cycle detection (topological sort)
- Profile manager with create, delete, switch, export, and import

#### Deployment

- Linker interface with three strategies:
  - Symlink (default) - symbolic links to cached files
  - Hardlink - hard links for same-filesystem deployments
  - Copy - full file copies for maximum compatibility

#### Terminal UI (TUI)

- Bubble Tea application shell with view routing
- Game selector view with navigation
- Mod browser with search input and results display
- Installed mods view with enable/disable and reorder
- Profile management view with create/delete/switch/export
- Settings view with cycling options
- Configurable keybindings (vim and standard modes)

#### Command Line Interface (CLI)

- Cobra command structure with global flags
- `lmm` - Launch interactive TUI (default)
- `lmm search <query>` - Search for mods
- `lmm install <mod-id>` - Install a mod
- `lmm uninstall <mod-id>` - Uninstall a mod
- `lmm update [mod-id]` - Check for updates
- `lmm list` - List installed mods
- `lmm status` - Show current status
- `lmm profile list|create|delete|switch|export|import` - Profile management

### Technical Details

- Pure Go implementation (no CGO required)
- ~2500 lines of Go code
- Comprehensive test coverage for core components
- MIT License

[Unreleased]: https://github.com/DonovanMods/linux-mod-manager/compare/v2.4.0...HEAD
[2.4.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v2.3.0...v2.4.0
[2.3.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v2.2.0...v2.3.0
[2.2.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v2.1.0...v2.2.0
[2.1.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v2.0.1...v2.1.0
[2.0.1]: https://github.com/DonovanMods/linux-mod-manager/compare/v2.0.0...v2.0.1
[2.0.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.30.1...v2.0.0
[1.30.1]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.30.0...v1.30.1
[1.30.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.29.1...v1.30.0
[1.29.1]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.29.0...v1.29.1
[1.29.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.28.0...v1.29.0
[1.28.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.27.1...v1.28.0
[1.27.1]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.27.0...v1.27.1
[1.27.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.26.0...v1.27.0
[1.26.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.25.0...v1.26.0
[1.25.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.24.1...v1.25.0
[1.24.1]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.24.0...v1.24.1
[1.24.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.23.1...v1.24.0
[1.23.1]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.23.0...v1.23.1
[1.23.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.22.0...v1.23.0
[1.22.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.21.0...v1.22.0
[1.21.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.20.1...v1.21.0
[1.20.1]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.20.0...v1.20.1
[1.20.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.19.0...v1.20.0
[1.19.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.18.3...v1.19.0
[1.18.3]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.18.2...v1.18.3
[1.18.2]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.18.1...v1.18.2
[1.18.1]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.18.0...v1.18.1
[1.18.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.17.1...v1.18.0
[1.17.1]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.17.0...v1.17.1
[1.17.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.16.0...v1.17.0
[1.16.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.15.0...v1.16.0
[1.15.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.14.1...v1.15.0
[1.14.1]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.14.0...v1.14.1
[1.14.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.13.1...v1.14.0
[1.13.1]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.13.0...v1.13.1
[1.13.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.12.3...v1.13.0
[1.12.3]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.12.2...v1.12.3
[1.12.2]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.12.1...v1.12.2
[1.12.1]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.12.0...v1.12.1
[1.12.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.11.0...v1.12.0
[1.11.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.10.0...v1.11.0
[1.10.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.9.0...v1.10.0
[1.9.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.8.0...v1.9.0
[1.8.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.7.0...v1.8.0
[1.7.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.6.0...v1.7.0
[1.6.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.5.0...v1.6.0
[1.5.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.4.0...v1.5.0
[1.4.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.3.10...v1.4.0
[1.3.10]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.3.9...v1.3.10
[1.3.9]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.3.8...v1.3.9
[1.3.8]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.3.7...v1.3.8
[1.3.7]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.3.6...v1.3.7
[1.3.6]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.3.5...v1.3.6
[1.3.5]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.3.4...v1.3.5
[1.3.4]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.3.3...v1.3.4
[1.3.3]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.3.1...v1.3.3
[1.3.1]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.3.0...v1.3.1
[1.3.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.2.0...v1.3.0
[1.2.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v1.1.0...v1.2.0
[1.0.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.12.0...v1.0.0
[0.12.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.11.0...v0.12.0
[0.11.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.10.0...v0.11.0
[0.10.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.8.0...v0.9.0
[0.8.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.7.8...v0.8.0
[0.7.8]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.7.7...v0.7.8
[0.7.7]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.7.6...v0.7.7
[0.7.6]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.7.5...v0.7.6
[0.7.5]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.7.4...v0.7.5
[0.7.4]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.7.3...v0.7.4
[0.7.3]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.7.2...v0.7.3
[0.7.1]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.7.0...v0.7.1
[0.7.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.6.9...v0.7.0
[0.6.9]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.6.8...v0.6.9
[0.6.8]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.6.7...v0.6.8
[0.6.7]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.6.6...v0.6.7
[0.6.6]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.6.5...v0.6.6
[0.6.5]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.6.4...v0.6.5
[0.6.4]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.6.3...v0.6.4
[0.6.3]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.6.2...v0.6.3
[0.6.2]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.6.1...v0.6.2
[0.6.1]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.6.0...v0.6.1
[0.6.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.5.3...v0.6.0
[0.5.3]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.5.2...v0.5.3
[0.5.2]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.5.0...v0.5.2
[0.5.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/DonovanMods/linux-mod-manager/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/DonovanMods/linux-mod-manager/releases/tag/v0.1.0
