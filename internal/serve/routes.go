package serve

import "net/http"

// routes registers every route on the mux: the SPA's own (spa.go - the
// shell, its assets, the legacy redirects) and /api/v1. Security headers
// and the Host allow-list apply to every response, routed or not, via the
// root Handler (see New). Most routes below additionally go through wrap
// for the Origin/CSRF checks and request logging that state-changing
// methods need - the two exceptions are /static/ and /vendor/ (spa.go's
// spaRoutes), which carry no user data and accept no state-changing
// method, so they skip wrap entirely (middleware.go's wrap doc comment).
func (s *Server) routes() {
	s.spaRoutes()

	s.mux.Handle("GET /api/v1/status", s.wrap(s.handleAPIStatus))
	s.mux.Handle("GET /api/v1/mods", s.wrap(s.handleAPIMods))
	s.mux.Handle("GET /api/v1/mods/{source}/{id}", s.wrap(s.handleAPIModDetail))
	s.mux.Handle("GET /api/v1/mods/{source}/{id}/files", s.wrap(s.handleAPIModFiles))
	s.mux.Handle("GET /api/v1/mods/{source}/{id}/versions", s.wrap(s.handleAPIModVersions))
	// A FOMOD question's option images, for the installer wizard (#615,
	// api_fomod_images.go): read-only, and only what core kept.
	s.mux.Handle("GET /api/v1/fomod/images", s.wrap(s.handleAPIFomodImage))
	// The mod panel's category picker suggestions (#592, api_mod_category.go).
	s.mux.Handle("GET /api/v1/categories", s.wrap(s.handleAPICategories))
	s.mux.Handle("GET /api/v1/search", s.wrap(s.handleAPISearch))
	s.mux.Handle("GET /api/v1/search/collections", s.wrap(s.handleAPISearchCollections))
	s.mux.Handle("GET /api/v1/updates", s.wrap(s.handleAPIUpdates))
	// lmm's own release, not a mod's (#568, api_release.go).
	s.mux.Handle("GET /api/v1/updates/lmm", s.wrapNoDB(s.handleAPIReleaseStatus))
	// lmm-serve.service and the lmm binary it runs (#649, api_service.go):
	// no database, so it answers past #648's schema gate, where it says
	// which binary the service should be restarted onto.
	s.mux.Handle("GET /api/v1/service", s.wrapNoDB(s.handleAPIServiceStatus))
	// Setup > Updates' "Update automatically" switch (#586): a
	// single-step config.yaml write, answered with the status above.
	s.mux.Handle("PUT /api/v1/settings/auto-update", s.wrap(s.handleAPIAutoUpdateSetting))
	// Setup > Storage (#678, api_cache.go): the cache's size and what a
	// prune frees, and cache.keep_previous_versions - a single-step
	// config.yaml write answered with that status.
	s.mux.Handle("GET /api/v1/cache", s.wrap(s.handleAPICacheStatus))
	s.mux.Handle("PUT /api/v1/settings/cache", s.wrap(s.handleAPICacheSetting))
	// Setup > Games' "Unknown games" (#687, kind_game_prune.go): lmm's
	// records of a game id games.yaml does not list. Not under
	// /api/v1/games/, where it would shadow a game with that id.
	s.mux.Handle("GET /api/v1/unknown-games", s.wrap(s.handleAPIUnknownGames))
	// The web UI showed the automatic update's notice (#586): told once,
	// for every frontend.
	s.mux.Handle("POST /api/v1/updates/lmm/notice", s.wrapNoDB(s.handleAPIAutoUpdateNotice))
	s.mux.Handle("GET /api/v1/profiles", s.wrap(s.handleAPIProfiles))
	s.mux.Handle("GET /api/v1/health", s.wrap(s.handleAPIHealth))
	s.mux.Handle("GET /api/v1/conflicts", s.wrap(s.handleAPIConflicts))
	// The Conflicts card's "Mark as intended" and "Unmark" (#668,
	// api_known_conflicts.go): single-step profile writes, no job.
	s.mux.Handle("POST /api/v1/conflicts/mark", s.wrap(s.handleAPIConflictsMark))
	s.mux.Handle("POST /api/v1/conflicts/unmark", s.wrap(s.handleAPIConflictsUnmark))
	// The two plan-free toggles (kind_toggle.go). They are registered as
	// two literal routes rather than one {action} wildcard so the table
	// stays closed: an unknown action reaches the /api/v1/ fallback's JSON
	// 404 instead of a handler that would have to refuse it itself.
	s.mux.Handle("POST /api/v1/mods/{source}/{id}/enable", s.wrap(s.handleAPIModEnable))
	s.mux.Handle("POST /api/v1/mods/{source}/{id}/disable", s.wrap(s.handleAPIModDisable))
	// The four thin lock/policy/convert mutation routes
	// (api_mod_settings.go) - NOT jobs, unlike enable/disable above: see
	// that file's doc comment for why. "convert" is #326's C-3 addition,
	// the Icarus pak-conversion toggle `lmm mod convert` owns.
	s.mux.Handle("POST /api/v1/mods/{source}/{id}/lock", s.wrap(s.handleAPIModLock))
	s.mux.Handle("POST /api/v1/mods/{source}/{id}/unlock", s.wrap(s.handleAPIModUnlock))
	s.mux.Handle("POST /api/v1/mods/{source}/{id}/update-policy", s.wrap(s.handleAPIModUpdatePolicy))
	s.mux.Handle("POST /api/v1/mods/{source}/{id}/convert", s.wrap(s.handleAPIModConvert))
	// #592: a mod's user category - the same single-step settings shape.
	s.mux.Handle("POST /api/v1/mods/{source}/{id}/category", s.wrap(s.handleAPIModCategory))
	// #542: skip one pending update without pinning, and undo it - the
	// same single-step settings shape as the four above.
	s.mux.Handle("POST /api/v1/mods/{source}/{id}/skip-update", s.wrap(s.handleAPIModSkipUpdate))
	s.mux.Handle("POST /api/v1/mods/{source}/{id}/unskip-update", s.wrap(s.handleAPIModUnskipUpdate))
	// #684: hand a mod to another program, and take it back - the same
	// single-step settings shape (api_managed_elsewhere.go).
	s.mux.Handle("POST /api/v1/mods/{source}/{id}/managed-elsewhere", s.wrap(s.handleAPIModManagedElsewhere))
	s.mux.Handle("POST /api/v1/mods/{source}/{id}/managed-elsewhere/clear", s.wrap(s.handleAPIModManagedElsewhereClear))
	// #667: the same skip for every offered update at once, and its undo.
	s.mux.Handle("POST /api/v1/updates/skip-all", s.wrap(s.handleAPIUpdatesSkipAll))
	s.mux.Handle("POST /api/v1/updates/unskip-all", s.wrap(s.handleAPIUpdatesUnskipAll))
	// #679: Dismiss on the Updates card's informational notices - forgets
	// the server's in-memory notice, no DB write (api_notices.go).
	s.mux.Handle("POST /api/v1/updates/notices/dismiss", s.wrap(s.handleAPIUpdatesNoticesDismiss))
	// The profiles modal's write half (api_profiles.go). Each is a
	// sanctioned single-step mutation answering with the same
	// core.ProfileResult document its `lmm profile ...` twin emits; the
	// profile is named in the PATH, never taken from ?profile= (see that
	// file's doc comment).
	s.mux.Handle("POST /api/v1/profiles", s.wrap(s.handleAPIProfileCreate))
	s.mux.Handle("DELETE /api/v1/profiles/{name}", s.wrap(s.handleAPIProfileDelete))
	s.mux.Handle("GET /api/v1/profiles/{name}/export", s.wrap(s.handleAPIProfileExport))
	s.mux.Handle("GET /api/v1/profiles/{name}/bundle-candidates", s.wrap(s.handleAPIProfileBundleCandidates))
	s.mux.Handle("POST /api/v1/profiles/{name}/collection", s.wrap(s.handleAPIProfileCollection))
	s.mux.Handle("POST /api/v1/profiles/{name}/rename", s.wrap(s.handleAPIProfileRename))
	s.mux.Handle("POST /api/v1/profiles/{name}/duplicate", s.wrap(s.handleAPIProfileDuplicate))
	s.mux.Handle("POST /api/v1/profiles/{name}/set-default", s.wrap(s.handleAPIProfileSetDefault))
	s.mux.Handle("POST /api/v1/profiles/{name}/reorder", s.wrap(s.handleAPIProfileReorder))
	// The reorder modal's Plugins tab (api_plugins.go, #617): a Bethesda
	// game's effective plugin order, and `lmm plugins`'s edits to it.
	s.mux.Handle("GET /api/v1/profiles/{name}/plugins", s.wrap(s.handleAPIProfilePlugins))
	s.mux.Handle("POST /api/v1/profiles/{name}/plugins", s.wrap(s.handleAPIProfilePluginEdit))
	// The reorder modal's load-order tabs (api_loadorders.go, #620): a
	// game's file load orders (Cyberpunk 2077's archives), and `lmm
	// load-order`'s edits to them.
	s.mux.Handle("GET /api/v1/profiles/{name}/todos", s.wrap(s.handleAPIProfileTodos))
	s.mux.Handle("GET /api/v1/profiles/{name}/load-orders", s.wrap(s.handleAPIProfileLoadOrders))
	s.mux.Handle("POST /api/v1/profiles/{name}/load-orders", s.wrap(s.handleAPIProfileLoadOrderEdit))
	// The Setup surface's game half (api_games.go): the chooser's listing,
	// the add form's catalog search and its write, and the Steam detect
	// scan in its two halves. None is game-scoped - they are how a game
	// comes to exist - so none resolves a ?game= selection.
	// The folder chooser's read-only listing (#529, api_fs_dirs.go).
	s.mux.Handle("GET /api/v1/fs/dirs", s.wrap(s.handleAPIFsDirs))
	s.mux.Handle("GET /api/v1/fs/downloads", s.wrap(s.handleAPIFsDownloads))
	s.mux.Handle("GET /api/v1/games", s.wrap(s.handleAPIGames))
	s.mux.Handle("POST /api/v1/games", s.wrap(s.handleAPIGameAdd))
	// The source<->game mapping (#326, epic live review C-4): the one part
	// of games.yaml neither frontend could reach. A single-step write like
	// lock/policy, answering the same core.GameListEntry row the listing
	// carries.
	s.mux.Handle("GET /api/v1/games/{id}", s.wrap(s.handleAPIGameDetail))
	s.mux.Handle("PUT /api/v1/games/{id}", s.wrap(s.handleAPIGameSources))
	s.mux.Handle("GET /api/v1/games/catalog", s.wrap(s.handleAPIGamesCatalog))
	s.mux.Handle("GET /api/v1/games/known", s.wrap(s.handleAPIKnownGames))
	s.mux.Handle("GET /api/v1/games/detect", s.wrap(s.handleAPIGamesDetect))
	s.mux.Handle("POST /api/v1/games/detect", s.wrap(s.handleAPIGameDetectApply))
	// The Setup page's default-game set/clear (#333, added on top of task
	// A1's wire at the coordinator's direction - see api_games.go's own doc
	// comments): thin wrappers over core.Service.SetDefaultGame/
	// ClearDefaultGame, answering the same core.SettingsResult
	// `lmm game set-default`/`clear-default --json` already emit.
	s.mux.Handle("POST /api/v1/games/{id}/set-default", s.wrap(s.handleAPIGameSetDefault))
	s.mux.Handle("DELETE /api/v1/games/default", s.wrap(s.handleAPIGameClearDefault))
	// The Play button (#501, api_launch.go): a single-step call, not a job -
	// core.Service.Launch returns once the game's systemd unit has started.
	s.mux.Handle("POST /api/v1/games/{id}/launch", s.wrap(s.handleAPIGameLaunch))
	// The Setup surface's custom-source half (api_sources.go): the editor's
	// list, one definition's raw YAML, a draft's validation, and the two
	// writes - which answer with the SAME list document the GET returns,
	// re-read. Not game-scoped, like every other Setup route.
	s.mux.Handle("GET /api/v1/sources", s.wrap(s.handleAPISources))
	s.mux.Handle("POST /api/v1/sources/validate", s.wrap(s.handleAPISourceValidate))
	s.mux.Handle("GET /api/v1/sources/{id}/definition", s.wrap(s.handleAPISourceDefinition))
	s.mux.Handle("PUT /api/v1/sources/{id}", s.wrap(s.handleAPISourceSave))
	s.mux.Handle("DELETE /api/v1/sources/{id}", s.wrap(s.handleAPISourceDelete))
	// The local-index surface (api_source_index.go, #410): one game's index
	// for a source that searches a local copy (Thunderstore) and its
	// rebuild, then every index on disk and the prune - settings-class
	// single-step routes answering the core documents `lmm source index`
	// emits.
	s.mux.Handle("GET /api/v1/sources/{id}/index", s.wrap(s.handleAPISourceIndex))
	s.mux.Handle("POST /api/v1/sources/{id}/index", s.wrap(s.handleAPISourceIndexRefresh))
	s.mux.Handle("GET /api/v1/indexes", s.wrap(s.handleAPIIndexes))
	s.mux.Handle("POST /api/v1/indexes/prune", s.wrap(s.handleAPIIndexesPrune))
	// #563: a source's version types for one game, for the game editor's
	// CurseForge picker (api_version_types.go).
	s.mux.Handle("GET /api/v1/sources/{id}/version-types", s.wrap(s.handleAPISourceVersionTypes))
	// The Setup surface's credential half (api_auth.go). All three answer
	// the same app.AuthStatusReport document `lmm auth status --json`
	// emits - the writes with it RE-READ, so a mutation never needs a
	// follow-up request to see its effect.
	s.mux.Handle("GET /api/v1/auth", s.wrap(s.handleAPIAuth))
	s.mux.Handle("POST /api/v1/auth/{source}", s.wrap(s.handleAPIAuthLogin))
	s.mux.Handle("DELETE /api/v1/auth/{source}", s.wrap(s.handleAPIAuthLogout))
	// Archive uploads (api_uploads.go): the one endpoint that takes a body
	// that is not JSON. The handle it issues is what the "import_archive"
	// plan kind names the archive by - a browser cannot hand a server a
	// path, and a server must not take one from a browser.
	s.mux.Handle("POST /api/v1/uploads", s.wrap(s.handleAPIUploadCreate))
	s.mux.Handle("DELETE /api/v1/uploads/{id}", s.wrap(s.handleAPIUploadDelete))
	// The Snapshots card's three single-step routes (api_snapshots.go).
	// Not jobs: a create writes one metadata file and a delete removes
	// one, with nothing to show in flight. The destructive, five-stage
	// RESTORE is a job with a plan behind it, registered as the
	// "snapshot_restore" plan kind (kind_snapshot_restore.go). The listing
	// is game-scoped but NOT profile-scoped - snapshots belong to a game,
	// and hiding the ones taken under another profile would hide exactly
	// the one a user switched away from.
	s.mux.Handle("GET /api/v1/snapshots", s.wrap(s.handleAPISnapshots))
	s.mux.Handle("POST /api/v1/snapshots", s.wrap(s.handleAPISnapshotCreate))
	s.mux.Handle("DELETE /api/v1/snapshots/{name}", s.wrap(s.handleAPISnapshotDelete))
	s.mux.Handle("POST /api/v1/plans/{kind}", s.wrap(s.handleAPIPlan))
	s.mux.Handle("POST /api/v1/jobs", s.wrap(s.handleAPIStartJob))
	// The activity tray's index (api_activity.go). GET and POST on the same
	// path are two routes to net/http's method-aware mux, so the index sits
	// beside the mutation entry point rather than needing a path of its own.
	s.mux.Handle("GET /api/v1/jobs", s.wrapNoDB(s.handleAPIJobs))
	s.mux.Handle("GET /api/v1/jobs/{id}", s.wrapNoDB(s.handleAPIJobStatus))
	s.mux.Handle("GET /api/v1/jobs/{id}/events", s.wrapNoDB(s.handleAPIJobEvents))
	// The multiplexed session stream (api_activity.go). It sits beside the
	// per-job stream above rather than replacing it: this one summarises
	// every job's lifecycle for the tray, that one carries one job's full
	// typed events for whoever opened it.
	s.mux.Handle("GET /api/v1/events", s.wrapNoDB(s.handleAPIEvents))
	// The /api/v1/ subtree fallback must be registered LAST in spirit
	// (net/http's most-specific-pattern-wins makes the order irrelevant in
	// fact): it claims every /api/v1 path no route above took, so no API
	// request can fall through to net/http's text/plain 404. It goes
	// through requestLogging only, not wrap - a request for a path that
	// does not exist has nothing to protect with an Origin or CSRF check,
	// and running them first would answer an unknown state-changing path
	// with a text/plain 403, reintroducing exactly the non-JSON response
	// this route exists to remove.
	s.mux.Handle("/api/v1/", s.requestLogging(http.HandlerFunc(s.handleAPINotFound)))
}
