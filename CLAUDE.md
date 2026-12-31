# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Workflow

**Work is tracked via GitHub Issues.** All development tasks should reference or originate from a GitHub issue. When starting work, check for relevant open issues first.

**Branch model (git-flow-lite):** `main` holds released, tagged states only. `develop` is the integration branch — story branches (`feat/…`, `fix/…`) fork from `develop` and merge back into it **locally, without a PR**: `git merge --no-ff <branch>` on `develop`, then push (since 2026-10-30; the PR round trip into `develop` cost time and bought only Copilot review, which is rate-limited). Before that merge the branch passes `make test`, and gets an independent review (a subagent reading the diff, in Copilot's place); CI runs on the push to `develop`, and a red run is fixed forward. A **documentation-only** branch (prose such as `README.md`, `CHANGELOG.md`, `CLAUDE.md`, `docs/**/*.md`; not code, generated output like `docs/man`, or config) needs neither a test first nor a local `make test`: the commit history is how a prose change is reviewed and undone. A few suites do read prose: `cmd/lmm/guide_test.go` (commands and flags the guide names) and `cmd/lmm/release_workflow_test.go` (the newest released `CHANGELOG.md` section). So the CI run on `develop` is what catches a prose edit that breaks one; it is fixed forward like any red run, usually with another doc edit. Releases still PR into `main`. `main` is protected by PRs, Copilot review and no force-push/deletion; `develop` only by no force-push/deletion, with a repository-admin bypass kept for (last resort) history repair. Full release and hotfix flows are documented in [docs/plans/2026-07-30-develop-branch-workflow-design.md](docs/plans/2026-07-30-develop-branch-workflow-design.md).

**v2 line (2026-08-27 to v2.0.0, ended):** the core refactor was built on a long-lived `v2` branch, cut from `develop` at 9729783, with story branches merged back locally by `git merge --no-ff`. v2.0.0 merged `v2` into `main`, so `main` and `develop` carry v2 now and work merges into `develop` again, as above. The `v1` tag marks the last 1.x state (v1.30.1). The `v2` branch itself was deleted on 2026-11-14 (with its "Protect v2" ruleset): every commit on it is in `main` and `develop`, and its last commit (0b7080e9) is the second parent of the `v2.0.0` merge, so the protected release tags keep the whole line.

**Remotes:** GitHub is the primary (`origin`): rulesets, Copilot review, CI and releases all live there. The homelab Forgejo at git.nerdwerx.io is a read-only pull mirror of GitHub that syncs hourly. Never push to it.

**Issues close on merge into `develop`, not at release.** The tracker answers "what's left to build," so an issue whose work is merged is done — holding it open until the release tag would surface finished work on every "check for relevant open issues first" pass. Release traceability lives in `CHANGELOG.md` instead: entries carry their issue number and move from `[Unreleased]` into a dated `vX.Y.Z` section at release, which makes it a complete issue→release index. Don't duplicate that in issue state or milestones.

A merge into `develop` never auto-closes an issue (there is no PR, and `Fixes #N` in a commit only closes on the default branch, `main`) — **close the issue manually**, with a comment naming the merge commit and noting it is merged but not yet released (e.g. "Merged to `develop` as 2a791cb. Ships with the next release batch."). Revisit this policy if the project starts taking bug reports from other people: for an external reporter, "closed" reads as "I can go download it," and closing at the `develop` merge sends them hunting through a release that doesn't have the fix.

## Before Development

**ALWAYS orchestrate subagents through Orca's `orchestration` skill** — invoke it by name; it ships with the `orca` binary. Orca is the dispatch mechanism and `superpowers:subagent-driven-development` is the review policy layered on top, so they compose rather than compete. Create worktrees with `orca-ide worktree create --base-branch develop --issue <n>`: Orca has no adopt/import, so a worktree made with plain `git worktree add` can never be dispatched into.

## Project Overview

**lmm** (Linux Mod Manager) is a native, terminal-first Linux mod manager focused on reproducible profiles, multiple mod sources, and scriptable game-mod deployment — with a full local web UI (`lmm serve`) over the same engine — two first-class frontends, not a CLI plus a viewer. A profile is desired state: `lmm profile apply` converges the installation to it, downgrades included, and locks are enforced at converge time. NexusMods, CurseForge, Steam Workshop and Icarus ship as built-in sources, and user-defined custom sources (directory, manifest, api) extend that further without writing code — see the README's Custom Sources section. FOMOD installers are supported for every game (#354: core runs them, recorded choices replay, and both frontends answer the questions; design in docs/plans/2026-11-10-collections-design.md §4). The profile's plugin list, its deterministic sort and the `Plugins.txt` write ship (#616; the `lmm plugins` commands and the web Plugins tab are #617). Collections ship on the same design: lmm's own shareable format (`.lmmc`, #621; spec in docs/collection-format.md) exports and imports from a file or an https URL (#622) with bundled files (#623), a NexusMods collection imports as a profile (#597: `lmm profile import --nexus-collection`, with its FOMOD answers, plugin order, archive order, exact file lists and BSDIFF40 patches), a free account installs the pending mods from its own downloads (`lmm profile fill`, #608), and a collection profile updates from its origin (`lmm profile sync --collection`, #613). A collection that needs something lmm cannot do is refused with nothing written (Witcher 3's DLC and menu mod types, the REDmod order, a non-BSDIFF40 patch); LOOT masterlist suggestions (#619) and signed collections (#624) are later, demand-gated work. Load ordering itself ships (`lmm profile reorder`, merge/deploy precedence, the web reorder modal), and so does Cyberpunk 2077's archive order (#620: `lmm load-order`, the reorder modal's Archives tab, a collection's `fbLoadOrders`) and Baldur's Gate 3's pak order, which lmm writes to modsettings.lsx to enable the paks (#646: the same commands and tab, a collection's top-level `loadOrder`); BepInEx Tiers 1-3 (#357) and a formal game-adapter seam (#353, design in docs/plans/2026-09-10-game-adapter-design.md) are both in scope for 2.0.

## Build Commands

```bash
# Build the binary
go build -o lmm ./cmd/lmm

# Run all tests (make, not a bare `go test`: the suite needs the Makefile's
# TEST_TIMEOUT - Go's 10-minute per-binary default is shorter than cmd/lmm,
# internal/core and internal/serve each take under -race)
make test
make test-race

# CI's two parallel test jobs (#576), which together are exactly make test-race:
# `test` runs everything but internal/serve's headless-browser tests, `e2e`
# runs only those. They split on the name: every browser test is TestE2E*,
# and nothing else is - name a new one accordingly.
make test-race-no-e2e
make test-race-e2e

# Run tests for a specific package (pass -timeout for a slow one)
go test ./internal/storage/db/... -v

# Format code
go fmt ./...

# Vet code
go vet ./...

# Lint with trunk
trunk check
trunk fmt

# Regenerate THIRD_PARTY_NOTICES (after any go.mod or vendored-SPA change; shipped in every package, #522)
make notices
```

## Architecture

Layered monolith with interface-based extensibility:

```text
cmd/lmm/main.go           # Entry point, CLI (Cobra); imports exactly app/core/domain/source (hard rule, no allow-list)
internal/
├── app/                  # Composition root: app.Open resolves paths (XDG), prepares dirs, opens core, registers sources
├── domain/               # Core types (Mod, Profile, Game) - NO external deps
├── source/               # ModSource interface + implementations
│   ├── source.go         # Interface definition
│   ├── registry.go       # Source registry
│   ├── nexusmods/        # NexusMods GraphQL client
│   ├── curseforge/       # CurseForge API client
│   ├── custom/           # User-defined sources (directory, manifest, api)
│   ├── steamworkshop/    # Steam Workshop (#269): Tier 1 tracks the Steam client's own items, Tier 3 downloads them (legacy file_url, or an anonymous steamcmd shell-out in steamcmd.go)
│   ├── steam/            # Steam library scanning (for 'lmm game detect')
│   ├── battlenet/        # Battle.net games in Wine/Proton prefixes (#545): prefix discovery, system.reg Uninstall keys, .build.info product codes, battlenet-games.yaml, the anti-cheat deny-list
│   └── httpclient/       # Shared HTTP client (timeouts, size caps, redirects)
├── storage/
│   ├── db/               # SQLite (mod metadata, auth tokens)
│   ├── config/           # YAML parsing (games, profiles)
│   └── cache/            # Central mod file cache
├── fomod/                # FOMOD installer evaluator (#604): Locate/Parse/Evaluate, Vortex semantics, stdlib only; core runs its ops (fomod_resolve.go)
├── larian/               # #646: stdlib-only LSPK (.pak v15/16/18) reader - file list + Mods/*/meta.lsx only, LZ4 block + zlib, zstd/solid refused - and the modsettings.lsx codec; fuzzed; lariantest/ builds synthetic paks for tests
├── clrmeta/              # #689: stdlib-only ECMA-335 (.NET) metadata reader - a custom attribute's string arguments (BepInPlugin's GUID) via debug/pe; capped, fuzzed; clrmetatest/ builds synthetic assemblies for tests
├── notices/              # THIRD_PARTY_NOTICES generator + drift test (`make notices`, go run ./tools/notices; stdlib only, dev-time, #522)
├── safeyaml/             # The one YAML decode every reader uses: a decoder panic is an error, never a crash (#452)
├── releasesig/           # ed25519 sign/verify of a release's checksums.txt (#569); tools/releasekey is its maintainer CLI, docs/release-signing.md the key
├── linker/               # Deploy strategies (symlink, hardlink, copy)
├── core/                 # Business logic orchestration (flat package, 57 files); frontends never reach past it
    ├── service.go         # Service facade: construction, ServiceConfig, the query/mutation concurrency contract
    ├── ops.go             # beginOp: the Service's single mutation-serialization slot
    ├── schema.go          # #648: CheckSchema/SchemaUpgradedError - a newer lmm migrated the DB under a running one; beginOp and serve's /api/v1 gate refuse (wrapNoDB spares the job/activity/release routes); SchemaTooNewError is the open's refusal with the same details
    ├── plan.go            # ErrStalePlan + installedSnapshot: the freshness precondition every Apply re-checks
    ├── errors.go          # Typed errors a frontend branches on: ConflictError, ErrConfirmationRequired, ErrInteractiveOnly
    ├── fetch.go           # The source.Fetcher half of a download - staging, containment, WorkshopFetchError (#269 Tier 3)
    ├── events.go          # EventSink wire envelope + the Op/EventType/FlowPhase vocabulary
    ├── queries.go         # Read-only query types: ModList, StatusReport, SearchReport, GameListEntry, VerifyReport
    ├── moddetail.go       # ModDetail: mod metadata + local install state for `lmm mod show` (#86)
    ├── settings.go        # SettingsResult: `lmm game set-default`/`clear-default`'s --json document
    ├── phases.go          # DeployPhase vocabulary shared by deploy/switch/apply progress events
    ├── hooks.go           # HookContext/HookResult + hook script execution (runHook)
    ├── hooks_resolve.go   # Resolves a flow's merged game/profile hook config into a HookRunner
    ├── selection.go       # File-selection policy: filter/sort by category, primary-file pick, sameFileIDSet
    ├── resolve.go         # ResolveVersionFiles: version -> file matching against a source's file list
    ├── conflicts.go       # File-conflict detection: ConflictModRef/ConflictReport for `lmm conflicts`
    ├── converge.go        # convergeDeployedFiles: remove-only reconciliation of deployed state (#168/#212)
    ├── deployable.go      # deployableFiles: the deploy-direction file resolver (#210)
    ├── overrides.go       # applyProfileOverrides: profile config-override files written to the game dir
    ├── merged_pak.go      # DeployCompile merged-artifact sync (singleton synthetic mod per game/profile, #197)
    ├── downloader.go      # HTTP downloads with retry/backoff + checksum verification
    ├── extractor.go       # Archive extraction (.zip native, .7z/.rar via system tools)
    ├── dependencies.go    # DependencyResolver: mod dependency ordering + cycle detection
    ├── filename_parser.go # NexusMods-style filename parsing (name/mod ID/version)
    ├── changelog.go       # CleanChangelog: strips HTML markup from changelog text for terminal display
    ├── staging.go         # Staging directory resolution for in-flight downloads/extraction
    ├── installer.go       # Installer: low-level cache/link/DB engine behind install & update flows
    ├── importer.go        # Importer: low-level cache/extract engine behind the archive-import flow
    ├── updater.go         # Updater: source-registry update-check primitives (CheckUpdates)
    │
    ├── install.go         # install flow: PlanInstall/ApplyInstall (`lmm install`)
    ├── deploy.go          # deploy flow: DeployOptions/PlanDeploy/ApplyDeploy/DeployProfile (`lmm deploy`)
    ├── uninstall.go       # uninstall flow: PlanUninstall/UninstallMod (`lmm uninstall`)
    ├── purge.go           # purge flow: the shared purgeSpec/purgeMods loop + PurgeProfile (`lmm purge`)
    ├── update.go          # update flow: PlanUpdate/ApplyUpdate (`lmm update`)
    ├── rollback.go        # rollback flow: PlanRollback/ApplyRollback (`lmm update rollback`)
    ├── update_from_archive.go # update-from-file flow: PlanUpdateFromArchive/ApplyUpdateFromArchive (`lmm update --from-file`, #530)
    ├── switch.go          # profile-switch flow: PlanProfileSwitch/ApplyProfileSwitch (`lmm profile switch`)
    ├── profile_apply.go   # profile-apply flow: PlanProfileApply/ApplyProfileApply (`lmm profile apply`)
    ├── profile_sync.go    # profile-sync flow: PlanProfileSync/ApplyProfileSync (`lmm profile sync`)
    ├── profile_import.go  # profile-import flow: ImportPlan/PlanImport/ApplyImport (`lmm profile import`)
    ├── profile_reorder.go # profile-reorder flow: ReorderProfileMods/ResolveReorder (`lmm profile reorder`)
    ├── profile.go         # ProfileManager: ctx-threaded profile CRUD (Ruling 11) + ProfileResult
    ├── profile_duplicate.go # DuplicateProfile: a faithful profile clone with its rows (`lmm profile duplicate`, #438)
    ├── row_copy.go        # copyRowToProfile: the one per-profile installed-row mint (switch/apply/import/duplicate/copy)
    ├── adopt.go           # adopt flow: ScanLocal/PlanAdopt/ApplyAdopt (`lmm import` scan mode)
    ├── import_archive.go  # archive-import flow: PlanImportArchive/ApplyImportArchive (`lmm import <archive>`)
    ├── archive_listing.go # archive listing + the member normalisation the plan and the ingest share
    ├── game_detect.go     # game-detect flow: GameFromDetected/GameSpecFromDetected/ApplyGameDetect (`lmm game detect`, `game add --from-detected`, #206)
    ├── release_check.go   # ReleaseChecker/ReleaseStatus: the once-a-day GitHub check for a newer lmm, cached under the data dir (`lmm version`, the after-command notice, GET /api/v1/updates/lmm, #568)
    ├── install_method.go  # DetectInstallMethod/InstallProbe: package (dpkg/rpm/apk/pacman owner query) vs self-managed vs dev (#568; #569 self-update reads it)
    ├── game_version_types.go # GameVersionTypes/ResolveGameVersionTypes: a source's version types for a game, by slug or id (`lmm game version-types`, #563)
    ├── game_edit.go       # UpdateGameSources: the source<->game mapping (`lmm game edit`, PUT /api/v1/games/{id}, #326)
    ├── mod_toggle.go      # mod enable/disable flow: EnableMod/DisableMod
    ├── mod_edit.go        # mod-edit flow: PlanRelinkMod/ApplyRelinkMod (`lmm mod edit`)
    ├── mod_copy.go        # mod-copy flow: PlanCopyMod/ApplyCopyMod (`lmm mod copy`, #437)
    ├── mod_settings.go    # mod lock/unlock/set-update/convert flows -> ModSettingResult
    ├── mod_files.go       # `lmm mod files`: ModFileEntry/ModFilesReport
    ├── verify.go          # verify engine: VerifyTier/VerifyResult (`lmm verify`)
    ├── verify_helpers.go  # verify engine internals: retained-source / mismatch detection
    ├── source_index.go    # the local-index surface (#360/#410): SourceIndexStatus/RefreshSourceIndex, IndexStatus/IndexReport
    ├── source_index_prune.go # ListSourceIndexes/PruneSourceIndexes (`lmm source index --all`/`prune`): the fail-closed prune policy
    ├── user_units.go      # UserUnits: lmm-serve.service (+ #569's lmm-update.timer/.service under --auto-update) install/uninstall/status behind a systemctl/loginctl seam (`lmm service`, #567); needs no Service
    ├── self_update.go     # SelfUpdater: `lmm self-update` (#569) - trusted release keys, signature then checksum verification, atomic binary replace (never a serve restart: serve restarts itself, #586); needs no Service
    ├── auto_update.go     # automatic updates (#586): RunAuto (lock, verified Plan/Apply, step-asides incl. a running mutation via the op lock + serve's Quiesce; replaces the binary, never restarts serve), RestartServeWhenIdle (serve restarting itself, Quiesce only, no op lock), AutoUpdateDue's back-offs (install failures and release-check failures, kept apart), <data>/auto-update.json (the update to announce once, the failure), AutoUpdateStatus, SetAutoUpdate
    ├── plugins_header.go  # ReadPluginHeader/ClassifyPlugin: the stdlib TES4 plugin header reader (flags, MAST masters) and an adapter.PluginSpec applied to it (#606)
    ├── plugins_sort.go    # sortPlugins: the deterministic plugin sort (masters first, after own masters, rules/groups, stable tiebreak) + PluginOrderCycleError (#616)
    ├── plugins_list.go    # Plugins.txt/loadorder.txt codec: asterisk/textfile formats, Windows-1252, line endings (#616)
    ├── plugins_prefix.go  # list-file reads/writes inside the prefix: CheckUserDir re-check, no-follow walk, case-insensitive names (#616)
    ├── plugins_sync.go    # syncPluginList (run by syncMergedPak, the choke point), PluginListResult/PluginFinding, external-plugin preservation, purge's restorePluginList (#616)
    ├── plugins_originals.go # originals-prefix.json: the list file lmm first replaced, beside the originals store, which older binaries never read (#616)
    ├── loadorder_sync.go  # file-based load orders (#620): the adapter.FileLoadOrderer list (Cyberpunk 2077's modlist.txt) synced beside Plugins.txt, P3's ownership rules, originals-loadorders.json, purge/reset restore
    ├── loadorder_report.go # FileLoadOrders/FileLoadOrderReport: `lmm load-order list`'s document and the web UI's load-order tab (#620)
    ├── loadorder_edit.go  # PlanFileLoadOrderEdit/ApplyFileLoadOrderEdit: move and reset (`lmm load-order`, #620)
    ├── modsettings_sync.go # #646: Baldur's Gate 3's modsettings.lsx - the FileListModSettings load order computeLoadOrder/writeLoadOrder/restoreLoadOrderRow hand over: each deployed pak's modules (internal/larian, cached by file identity), lmm owns only its paks' entries, Gustav first, foreign entries kept byte for byte, never creates the list
    ├── verify_plugins.go  # verify's plugin tier: the sort's findings as rows, plugin_drift for lmm's own plugins, --fix rewrites (#616)
    ├── adapter_suggest.go # SuggestedAdapter/SetCatalogAdapters: the Steam catalog's adapter for a game that uses the identity - verify's adapter_suggested note, GameStatus.suggested_adapter (#606)
    ├── source_notices.go  # WithSourceNotices: a source's throttle/suspension/cold-build notices as events (#436)
    ├── fomod_resolve.go   # the FOMOD resolve step (#614): after extract, before the adapter; executes internal/fomod's ops, the ask/refuse policy, fomodVariant
    ├── fomod_errors.go    # FomodChoicesRequiredError (the question document, answerable through the acquire engine) and FomodInstallError
    ├── fomod_acquire.go   # per-flow FOMOD inputs (Options.Fomod answers, else the ref's recorded choices), unifyFomod, fomodDrift for converge
    ├── fomod_filestates.go # fileDependency answers from the profile: present = in the mod dir or deployed by the profile; active = present until P5
    ├── fomod_images.go    # a FOMOD question's option images, kept from the extracted archive (hash-named, capped, raster only) for FomodImage (#615)
    ├── fomod_reconfigure.go # PlanFomodReconfigure/ApplyFomodReconfigure: `lmm mod fomod`, re-ask an installed mod's installer (#615)
    ├── cache_key.go       # modCacheKey/previousCacheKey: an installed mod's cache entry, variant included (#614)
    ├── shared_handoff.go  # #633: a removal hands a shared path to the next enabled mod in load order (pathHeirsFor, Installer.uninstallHandingOff, replace's end); each removal re-reads its heirs while heirFlow caches their file listings per mutation; the hand-off ledger reports each path's final owner at the flow's drain; the original stays set aside until none is left
    ├── handoff_plan.go    # #638: HandOff/HandOffMod - a plan names the heir per shared path, walking the flow's removals through shared_handoff.go's own functions (newHandOff, handOff.resolve, heirFor, heirPlaceable) with Apply's Installer wiring (applyHeirs, wireSwitchHeirs); a heirScope reads each heir profile once and tracks the walk's removals and replaced versions; heirFlow's path index (shippers) serves plan and Apply alike; final owners, as the ledger reports them
    ├── override_converge.go # #631: switch/apply converge the profile's overrides on game files (deploy's pass, non-mod paths), and switch/apply/deploy put back what an override the profile no longer sets replaced (originals store; override_writes proves lmm's write); OverrideChange, both plans' overrides preview
    ├── deploy_root.go     # #629: game-root deploys - deployItem (domain.DeployPath + cache member) routing, gameRootPath, rootLinker's contained openat writes/removals
    ├── mod_checks.go      # #672: the per-mod check record (db mod_checks) - an update check or verify answers a mod its source.ChangeTracker says is unchanged from the record, fetching only changed mods' file lists; refresh bypasses it; UnchangedSummary is both frontends' sentence
    ├── verify_cache_complete.go # #642: lostCacheFiles - a cache entry judged against the row's recorded files (cache_incomplete), and the convergence guard that keeps a lost member's deployed copy
    ├── dir_baseline.go    # #689: the deploy-time baseline - the names a directory held before lmm first deployed into it, and the mod whose deploy created it, marked shared for good once another mod deploys under it (db dir_baselines, v33), once, late for a directory deployed into before; removeEmptyDirs, the one directory removal that drops it (dir_baseline_ratchet_test.go)
    ├── leftovers.go       # #689: AttributeLeftovers - which files lmm did not deploy are a mod's own (by baseline only inside a directory created for that mod that no other mod or game sharing the path deploys or ever deployed under, never a folder where mods install (adapter.StructuralDirs, file load order dirs) or mod content; elsewhere only an adapter.LeftoverAttributor convention); a primitive any flow can call
    ├── edits.go           # #702: keeps what the user edited through a symlink, which is the cache entry itself (cache.Edits, by the entry's .lmm-sums checksums): keepLinkedEdits makes it a file of its own before a flow replaces or leaves the entry, setAsideEdits copies it to the set-aside store (purpose "edited") before an entry is deleted
    ├── set_aside.go       # #689: the purpose-keyed set-aside store (<data>/set-aside/<game>/<stamp>-<source>-<mod>/ + manifest.json): moves, never deletes; restore works from the manifest alone; a reset installation's purpose is "reset" (#694; the older "fresh-install" still reads as it)
    ├── set_aside_restore.go # #689: PlanRestoreSetAside/ApplyRestoreSetAside (`lmm mod restore-set-aside`): the newest set-aside a reset installation made back, refused while anything is in the way
    ├── reinstall.go       # #689: PlanReinstall/ApplyReinstall (`lmm mod reinstall [--reset]`, `lmm update --reset`): from the cache, or a reset installation (#694; what mod authors call a fresh install) - set aside (edited files included, put back over lmm's own copy if it fails), FOMOD as on a first install, files from a copy proven pristine (a verified cache, else a download; else the cache, saying edits may come back)
    └── verify_repair.go   # verify --fix repair actions: redownload, checksum backfill
└── serve/                # `lmm serve` local web UI: an SPA over /api/v1; imports only app/core/domain (boundary_test.go)
    ├── server.go          # Package doc; New/Listen/Serve/Close, graceful shutdown, CSRF guard
    ├── middleware.go      # Host allow-list (DNS-rebinding guard), Origin/CSRF checks, security headers, request logging
    ├── routes.go          # Registers the SPA routes (spa.go) and every /api/v1 route on the mux
    ├── spa.go             # The SPA shell (a template: it carries the CSRF token), its embedded asset trees, the CSP hash, the legacy 301s
    ├── spa/               # index.html shell (+ skip link, the one inline theme script) + app.css (Launcher tokens dark+light, motion tokens, prefers-reduced-motion) + app/*.js (ES modules: render/router/store/api/sse/theme/main, activity+progress+failures+jobhistory+jobresult for the job layer, fomod/modrows/navigation/verify/unchanged/deploypath/conflicts/shortcuts/relativetime/motion/timers/focustrap/dismiss/slicefence/version/indexnotice, + components/: app, missioncontrol, topbar, awaybar, arrow, cards, library, gamechooser, modpanel, fullmodpage, searchpage, omnibarresults, searchresults, tray, modal, confirmplan, errordetails, planrenderers, planoptions, planoverrides, planhandoffs, plan_{deploy,install,uninstall,rollback,updates,verify_fix,profile_import,import_archive,update_from_archive,adopt,switch,profile_apply,purge,profile_sync,mod_relink,mod_copy,mod_fomod,mod_reinstall,mod_restore_set_aside}, fomodwizard, updatefromfile, addapikey, reordermodal, profilesmodal, shortcutsmodal, uninstallbatchmodal, setup{,adopt,auth,games,import,sources,updates}, sourceindexes, sourcesmap, gameadd, documentview, jobprogress, toasts, releasebanner, schemabanner, adaptersuggestion, pluginlistresult, loadordertab, loadorderresult)
    ├── vendor/            # preact.module.js, hooks.module.js, htm.module.js + the UI fonts (Inter, JetBrains Mono .woff2, OFL-1.1, provenance + sha256 in FONTS.md, #523) - pinned, doc-commented, NEVER fetched by any build
    ├── selection.go       # ?game/?profile resolution shared by every scoped /api/v1 endpoint and the 301s
    ├── api.go             # GET /api/v1/{status,mods,updates,profiles,health,conflicts,search,mods/{source}/{id}}
    ├── api_jobs.go        # POST /api/v1/plans/{kind}, POST /api/v1/jobs, GET .../jobs/{id}[/events]
    ├── activity.go        # the tray's surface: jobSummary/jobsIndex/jobProgressFrame + the registry's activity bus & frame vocabulary
    ├── api_activity.go    # GET /api/v1/jobs (index), GET /api/v1/events (one multiplexed lifecycle stream)
    ├── jobtally.go        # jobTally: a finished batch job's outcome count (updates/profile_import), carried on jobSummary/jobStatus (#364)
    ├── plans.go           # Server-side plan store: single-use Take, ~10-min TTL sweep
    ├── jobs.go            # Job registry: goroutine-per-Apply on the server's own ctx, event ring buffer, SSE fanout
    ├── sse.go             # SSE framing: one JSON frame per core event, ~15s heartbeats, terminal "done" frame
    ├── plankinds.go       # Closed table of mutation "kind" strings the job API accepts
    ├── kind_toggle.go     # enable/disable - the one sanctioned non-Plan job path, incl. their two POST /api/v1 routes
    ├── kind_install.go    # install: version/file selection, conflict Overwrite round-trip (#225)
    ├── kind_uninstall.go  # uninstall: keep-cache/skip-hooks/force options (#226)
    ├── kind_updates.go    # per-item update batch plan (#74)
    ├── kind_switch.go     # `lmm profile switch` as a job (SPA: the profile picker's "Switch and deploy…")
    ├── kind_profile_apply.go # `lmm profile apply` as a job (SPA: Mission Control's profile card)
    ├── kind_profile_sync.go # `lmm profile sync` as a job (#326)
    ├── kind_purge.go      # `lmm purge` as a job (#326)
    ├── kind_mod_relink.go # `lmm mod edit` as a job - core's PlanRelinkMod/ApplyRelinkMod (#326)
    ├── kind_mod_fomod.go  # `lmm mod fomod` as a job (SPA: "Reconfigure installer…", #615)
    ├── kind_mod_copy.go   # `lmm mod copy` as a job (SPA: "Copy to profile…" in the row menu and mod panel, #437)
    ├── kind_mod_reinstall.go # `lmm mod reinstall [--reset]` / `lmm update --reset` as a job (SPA: "Reinstall…"/"Reset installation…", the update confirmation's Reset installation option, #689/#694)
    ├── kind_mod_restore_set_aside.go # `lmm mod restore-set-aside` as a job (SPA: the mod page's "Restore set-aside files…", #689)
    ├── kind_profile_import.go # `lmm profile import` as a job (SPA: the profiles modal)
    ├── kind_rollback.go   # `lmm update rollback` as a job (SPA: the full mod page's versions table)
    ├── kind_import_archive.go # `lmm import <archive>` as a job, over an upload (#333)
    ├── kind_update_from_archive.go # `lmm update --from-file` as a job, over an upload (#530)
    ├── kind_adopt.go      # `lmm import` scan mode as a job (#333)
    ├── kind_deploy.go     # deploy with live SSE phases (#257)
    ├── kind_verify_fix.go # `lmm verify --fix` as a job
    ├── api_profiles.go    # profile CRUD/duplicate/reorder/export - the sanctioned single-step writes
    ├── api_games.go       # game add/detect/set-default (#307/#333) + PUT /api/v1/games/{id} sources (#326)
    ├── api_auth.go        # per-source credential store + the live re-key (restart_required)
    ├── api_sources.go     # the custom-source editor: list/definition/validate/save/delete
    ├── api_release.go     # GET /api/v1/updates/lmm (core.ReleaseStatus, + #569's installed: a newer binary replaced under this server, + #586's auto_update) + the running server's background release refresh, in-process automatic update and self-restart onto a newer installed binary (#568/#586) + PUT /api/v1/settings/auto-update
    ├── api_version_types.go # GET /api/v1/sources/{id}/version-types?game=: the game editor's CurseForge picker (#563)
    ├── api_source_index.go # the local-index routes (#410): GET/POST /api/v1/sources/{id}/index, GET /api/v1/indexes, POST /api/v1/indexes/prune
    ├── api_loadorders.go  # GET/POST /api/v1/profiles/{name}/load-orders: the reorder modal's load-order tabs (#620)
    ├── api_mod_settings.go # mod lock/unlock/update-policy/convert - single DB writes, no job
    ├── api_notices.go     # POST /api/v1/updates/notices/dismiss (#679): forgets a remembered #627/#590 Updates-card notice (manual_only_cleared.go, auto_relink.go), in memory only
    ├── api_fomod_images.go # GET /api/v1/fomod/images: a FOMOD question's kept option images, read-only (#615)
    ├── api_mod_files.go   # GET /api/v1/mods/{source}/{id}/{files,versions}
    ├── uploads.go         # streamed archive uploads into the real staging dir (2 GiB cap, 30-min TTL)
    └── api_uploads.go     # POST /api/v1/uploads, DELETE /api/v1/uploads/{id}
packaging/
└── systemd/              # lmm-serve.service (#567): the one unit source - nfpm/AUR install it as is, core embeds it (go:embed) for `lmm service install`; systemd_test.go keeps .goreleaser.yaml shipping it
```

**Data Flow**: CLI → app.Open → Core Service → Source Registry + Storage → Linker → Game Directory; `lmm serve` → app.Open → Core Service → same Source Registry + Storage → Linker (a second frontend over the identical core)

**Key Interfaces**:

- `ModSource`: Abstraction for mod repositories (NexusMods, CurseForge, and user-defined custom sources — directory, manifest, api)
- `Linker`: Deploy strategies (symlink, hardlink, copy)

## Key Dependencies

- `github.com/spf13/cobra` - CLI framework
- `github.com/hasura/go-graphql-client` - GraphQL client for NexusMods API
- `modernc.org/sqlite` - Pure Go SQLite (no CGO)
- `go.yaml.in/yaml/v3` - YAML parsing (the maintained continuation of `gopkg.in/yaml.v3`); every read goes through `internal/safeyaml`, which turns a decoder panic into an error (#452)
- `github.com/stretchr/testify` - Test assertions

## File Locations

- **SQLite database**: `$XDG_DATA_HOME/lmm/lmm.db` (default `~/.local/share/lmm/lmm.db`)
- **Mod cache**: `$XDG_DATA_HOME/lmm/cache/<game-id>/<source-id>-<mod-id>/<version>/` (default `~/.local/share/lmm`; a per-game `cache_path` drops the `<game-id>` segment)
- **Download staging**: `$XDG_DATA_HOME/lmm/downloads/` (default `~/.local/share/lmm`)
- **Config**: `$XDG_CONFIG_HOME/lmm/config.yaml` (default `~/.config/lmm`)
- **Games config**: `$XDG_CONFIG_HOME/lmm/games.yaml` (default `~/.config/lmm`)
- **Custom sources**: `$XDG_CONFIG_HOME/lmm/sources/*.yaml` (default `~/.config/lmm`)
- **Profiles**: `$XDG_CONFIG_HOME/lmm/games/<game-id>/profiles/<profile>.yaml` (default `~/.config/lmm`)

## Testing Strategy

| Layer                | Approach                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| -------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Domain               | Pure unit tests, no mocks                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| Source               | Mock HTTP client, recorded responses                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| Storage              | In-memory SQLite, temp directories                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| Core                 | Mock sources/storage, test logic                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| Linker               | Temp directories for file operations                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| JSON contract        | Every `--json`-emitting type has a golden under `internal/{core,domain,app}/testdata/json/` (`internal/{core,domain,app}/json_golden_test.go`) plus a CLI-facing golden under `cmd/lmm/testdata/json_golden/` (`cmd/lmm/json_golden_test.go`); each rewrites from live output behind its own `-update-*` flag (`-update-json-goldens`, `-update-app-json-goldens`, `-update-json-cli`, and per-command flags like `-update-deploy-dry-run`) rather than a shared one, so a re-record touches only the goldens you meant to change. `internal/serve`'s own wire-only types (job status, plan/job-start request-response, the error envelope) get the same treatment under `internal/serve/testdata/json/` (`internal/serve/json_golden_test.go`, `-update-serve-json-goldens`), plus a go/ast coverage ratchet (`json_contract_coverage_test.go`'s `TestJSONWireContractCoverage`) that fails the build if a serve type gains `json` tags without gaining a golden; `/api/v1`'s own documents are the frozen core types verbatim, so the core goldens above ARE that half of the contract                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| Boundary             | `cmd/lmm/boundary_test.go`'s `TestImportBoundary` enforces the hard rule directly (via a live `go list` of `cmd/lmm`'s actual imports) — `cmd/lmm` may import only `internal/{app,core,domain,source,serve}` — with no allow-list escape hatch; a new dependency either belongs in that list or the logic it needs moves into `internal/core`. `TestCheckBoundary` in the same file is a plain unit test of the `checkBoundary` helper the ratchet is built on, not the ratchet itself — it exercises the helper's logic against hand-built import lists and does not read the real package's imports, so it stays green even with a real violation present. `internal/serve/boundary_test.go` mirrors `TestImportBoundary` one layer down: `internal/serve` may import only `internal/{app,core,domain}`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| Doc comments         | One `go/ast` ratchet, `internal/testutil/doccomment_test.go`'s `TestExportedIdentifiersHaveDocComments` (a table over `internal/{core,domain,app,serve,adapter,adapter/bepinex,adapter/bethesda,adapter/cyberpunk2077,adapter/d2r,adapter/icarus,adapter/modtypes,fomod,wineprefix,larian,clrmeta,clrmeta/clrmetatest}`, built on `internal/testutil.UndocumentedExports`), fails the build if any exported identifier in a listed package's non-test files has no doc comment; a new package joins by gaining a row                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| `Details()` coverage | `cmd/lmm/details_coverage_test.go`'s `TestDetailsTypesAreCovered` walks `internal/core`, `cmd/lmm`, and `internal/serve` for every type implementing the `--json` error envelope's `Details() any` extension point and requires a named test pinning its wire shape — an implementer with no entry (or a stale one) fails the build; `internal/serve` currently defines none of its own (it only consumes core's via the shared envelope writer) but stays in scope for the day it does                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| Cancellation         | `internal/core/cancellation_ruling16_test.go` and `..._internal_test.go` assert that cancelling mid-mutation always finishes a DB write's paired profile write rather than splitting the two (Ruling 16); `internal/serve/jobs.go`'s `jobRegistry.Start` extends this structurally, not per-flow — its `run` callback is never handed a request-scoped context at all, only the registry's own `rootCtx` (derived once, at server construction, from the server's root context) — so a closed browser tab cannot reach a running Apply to cancel it; `TestJobRegistry_ShutdownCancelsJobsOnceTheGraceExpires` and `TestServer_ServeCancelsJobsOnceTheGraceExpires` cover the one context a job DOES respond to: the server's own shutdown, after `jobCancelGrace`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| Serve (a11y/visual)  | Two ratchets over `spa/app.css` itself: `no_hardcoded_color_test.go` (no literal colour outside the three token blocks) and `contrast_test.go`'s `TestThemeTokenContrast` (every token pair to WCAG 2.1 AA - 4.5:1 text, 3:1 for the SC 1.4.11 indicators) + `TestDarkTokenSetsAgree` (the `prefers-color-scheme` and `[data-theme="dark"]` blocks must define identical values). `control_system_test.go` holds every `<button>` to the control system (class `button` or `menu-item`) and refuses any rule outside app.css's control block that reshapes one (height/padding/border/radius/font-size), and any `button--quiet` that is neither `button--icon` nor a `picker__trigger`; `e2e_controls_test.go` holds the top bar and library toolbar to one control height in both themes, and `e2e_control_centring_test.go` holds labels to vertically centred, single-line text at 1280px (plus one-row card footers and a whole omnibar placeholder). Keyboard traversal, the modal/slide-over focus trap, Escape-returns-focus and the reduced-motion behaviour are E2E, because they are claims about what a BROWSER computes                                                                                                                                                                                                                                                                                                                                                                                                                               |
| Serve (HTTP)         | `httptest` against a `Service` seeded with the existing fake-source fixtures, sandboxed HOME/XDG as everywhere else; `/api/v1` is asserted semantically (status, decoded JSON, CSRF refusals) — never byte-golden. Every mutation flow is exercised end to end through the entry point the SPA drives (`POST /api/v1/plans/{kind}` then `POST /api/v1/jobs`) with its assertions on the END STATE — the DB row, the profile, the deployed tree, the cache — in `api_flow_*_internal_test.go`; SSE framing/replay/heartbeat use a fake-clock seam; the job registry's ring buffer and eviction are `-race`-sensitive and run under it. Ratchets: `no_unsafe_html_test.go`'s `TestNoUnsafeTemplateCasts` (no `template.HTML`/`template.JS` casts anywhere in the package), `no_unsafe_dom_test.go`'s `TestNoUnsafeDOMWrites` (no `dangerouslySetInnerHTML`/`.innerHTML`/`document.write`/`eval` anywhere under `spa/`) and `TestSPAModulesLoadVendorByPinnedPath` (no network imports), and `spa_internal_test.go`'s `TestSPAModuleGraphResolvesOverHTTP` — there is no bundler by design, so nothing else would catch a bad import path before a browser did. **Browser E2E**: `e2e_test.go` + `e2e_harness_test.go` drive a real headless Chrome/Chromium with `chromedp` (a TEST-ONLY dependency — `go list -deps ./cmd/lmm` names none of it), skipping when no browser is on PATH (the 7z pattern). It is the only thing that EXECUTES the SPA, so it is the only thing that can see a CSP refusal, a token set that resolves to nothing, or a module that 404s |

Use `:memory:` for SQLite tests and `t.TempDir()` for filesystem tests.

## Domain Types

Core types in `internal/domain/` have no external dependencies: they import only the standard library and `internal/fomod` (a stdlib-only leaf whose choice types are the profile's recorded FOMOD choices, #614), enforced by `internal/domain/imports_test.go`:

- `Mod`: Mod from any source with metadata
- `InstalledMod`: Mod installed in a profile with update policy
- `Game`: Moddable game with paths and source mappings
- `Profile`: Collection of mods with load order
- `LinkMethod`: symlink (default), hardlink, copy
- `UpdatePolicy`: notify (default), auto, pinned

## Versioning

**This project uses [Semantic Versioning](https://semver.org/).** Versions are bumped **at release time, not per story**:

- **Story merges into `develop`**: no version bump. Add CHANGELOG entries under `[Unreleased]`. When a change alters something the user guide in `docs/guide/` describes (a command, a flag, a web UI control or flow), update the guide on the same branch; `cmd/lmm/guide_test.go` catches a command or flag that no longer exists, but not a changed behaviour. The `version` variable in `cmd/lmm/root.go` stays at the last released version between releases.
- **Releases (develop → main)**: cut `release/vX.Y.Z` from `develop` with a single prep commit — bump `version` in `cmd/lmm/root.go`, bump `genManDate` in `cmd/lmm/genman.go` to the release date, move `[Unreleased]` to a dated `vX.Y.Z` section, add the comparison link, and run `make man` and `make notices` (the genman drift test enforces the man regeneration, and `internal/notices`' drift test the regenerated `THIRD_PARTY_NOTICES` when a dependency changed; nothing checks the `genManDate` bump, so it rests on this checklist). PR it into `main` titled `release: vX.Y.Z`, merge with a merge commit, tag `vX.Y.Z` on the merge commit, then fast-forward develop (`git push origin main:develop`) and delete the release branch.
- **Hotfixes**: branch from `main`, PR back into `main` with its own PATCH bump + `genManDate` bump + CHANGELOG section + `make man` + `make notices`, tag on the merge commit, then merge `main` back into `develop`.

**Version increment rules** (judged by the whole release batch):

- **MAJOR** (X.0.0): Breaking changes to CLI interface or config format
- **MINOR** (0.X.0): New features, new commands, significant enhancements
- **PATCH** (0.0.X): Bug fixes, minor improvements, documentation updates

When in doubt, bump MINOR for a batch containing any new functionality, PATCH for a fixes-only batch.

## Implementation Plans

In-flight plan documents live in `docs/plans/`; completed plans are kept for historical reference in [docs/plans/archive/](docs/plans/archive/) (the original v1.0 implementation plan is [2026-01-22-lmm-implementation.md](docs/plans/archive/2026-01-22-lmm-implementation.md)). Follow TDD: write failing test → implement → verify pass (documentation-only changes excepted; see the branch model under Workflow).

**Frontends are thin adapters over `internal/core`.** The CLI and `lmm serve` (`internal/serve`, shipping in v2.0.0 — the first public v2 release; the 2026-08-30 v2.0.0 tag was retracted on 2026-09-09) are the two frontends on the v2 line, both over the identical `core.Service`. `lmm serve` is a vendored-Preact SPA over `/api/v1` — no Node, no npm, no bundler, ever: `go build` is the whole build and every asset is `go:embed`-ed (`docs/plans/2026-08-31-serve-spa-design.md`). New behaviour goes into core as a method with tests; a frontend only parses input (flags, or an HTTP request), calls core, and renders — every mutation is a Plan/Apply pair, or (for a handful of single-step flows with nothing to preview, e.g. `EnableMod`/`DisableMod`, the mod lock/unlock/set-update/convert settings) a single beginOp-gated call — and Apply never calls back into the frontend (no confirmation callbacks; a mid-flight decision is a typed error the caller answers by re-running Apply with the matching Options field, per v2 Phase 3 Ruling 1). The full rationale and the phase plan are in `docs/plans/2026-08-27-v2-core-refactor-design.md`; `lmm serve`'s backend design (the API, jobs and SSE) is in `docs/plans/2026-08-30-serve-design.md`, and the SPA that replaced its server-rendered page layer is in `docs/plans/2026-08-31-serve-spa-design.md`. `cmd/lmm` imports exactly `internal/app`, `internal/core`, `internal/domain`, `internal/source`, and `internal/serve` — enforced as a hard rule by `cmd/lmm/boundary_test.go` (no allow-list escape hatch); `internal/serve` itself imports only `internal/app`, `internal/core`, and `internal/domain`, enforced the same way by its own `internal/serve/boundary_test.go`.
