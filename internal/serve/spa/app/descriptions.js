// descriptions.js - the descriptions (describe.js) more than one button
// shares (issue 686): the Profile card's two directions and its Import
// collection, which the profile menu offers too, and every plan's Confirm.

/** APPLY_LABEL and SYNC_LABEL name the Profile card's two directions - and
 * the profiles list's Update, which is the same command:
 * `lmm profile apply` makes the GAME match the profile, `lmm profile sync`
 * makes the PROFILE match the game - "Apply profile…" and "Sync…" said
 * neither. The card's own explanation quotes them, without the ellipsis
 * the buttons add. */
export const APPLY_LABEL = "Apply to game";
export const SYNC_LABEL = "Update from game";

/** APPLY_DESCRIPTION describes a button that opens `lmm profile apply`'s
 * plan. */
export const APPLY_DESCRIPTION =
  "Shows a plan to make the game match this profile - installing, reinstalling, enabling and disabling mods - then does it on Confirm (lmm profile apply).";

/** SYNC_DESCRIPTION describes a button that opens `lmm profile sync`'s
 * plan. */
export const SYNC_DESCRIPTION =
  "Shows a plan to make this profile match the game - adding the mods installed and removing the ones that are not - then saves it on Confirm (lmm profile sync).";

/** IMPORT_COLLECTION_DESCRIPTION describes a button that opens the
 * collection import. */
export const IMPORT_COLLECTION_DESCRIPTION =
  "Imports a collection - an .lmmc file or link, or a NexusMods collection - as a new profile (lmm profile import).";

/** CONFIRM_DESCRIPTIONS describes each plan kind's Confirm: what the click
 * does now that the plan above it says what will change, and the command
 * that does the same. Every kind the server registers has one
 * (TestEveryPlanKindDescribesItsConfirm). */
export const CONFIRM_DESCRIPTIONS = {
  adopt:
    "Starts tracking the chosen mods already in the mod folder, as listed above (lmm import).",
  cache_prune:
    "Deletes the cached versions listed above; installed ones stay (lmm cache prune).",
  collection_finish:
    "Installs or records the collection items as answered above (lmm profile finish).",
  collection_update:
    "Updates this profile to the collection's newer revision, as listed above (lmm profile sync --collection).",
  deploy:
    "Puts this profile's enabled mods into the game folder, as listed above (lmm deploy).",
  game_prune:
    "Deletes lmm's records of the game ids listed above; no file is touched (lmm game prune).",
  import_archive:
    "Installs the mod from the archive, as listed above (lmm import <archive>).",
  install: "Downloads and installs the mod, as listed above (lmm install).",
  mod_copy:
    "Adds the mod to the other profile, as listed above (lmm mod copy).",
  mod_fomod:
    "Reinstalls the mod with the installer choices above (lmm mod fomod).",
  mod_relink:
    "Points the mod at the source and page above, keeping its files (lmm mod edit).",
  mod_reinstall:
    "Installs the mod again, as listed above - resetting its installation, it first sets aside the files listed (lmm mod reinstall).",
  mod_restore_set_aside:
    "Moves the set-aside files listed above back where they were (lmm mod restore-set-aside).",
  mod_restore:
    "Puts the mod's own files back, as listed above (lmm mod restore).",
  profile_apply:
    "Makes the game match this profile - every install, reinstall and disable listed above (lmm profile apply).",
  profile_fill:
    "Installs the pending mods from your downloaded archives, as listed above (lmm profile fill).",
  profile_import:
    "Creates the profile and installs its mods, as listed above (lmm profile import).",
  profile_remove_entry:
    "Removes this one entry from the profile; every other entry stays, and no file is touched (lmm profile remove-entry).",
  profile_sync:
    "Saves this profile to match the game - every addition and removal listed above (lmm profile sync).",
  purge:
    "Removes every deployed file listed above from the game folder (lmm purge).",
  rollback: "Reinstalls the mod's previous version (lmm update rollback).",
  snapshot_restore:
    "Puts the game's mods back as the snapshot recorded them, as listed above (lmm snapshot restore).",
  switch:
    "Makes this the active profile and deploys its mods, as listed above (lmm profile switch).",
  uninstall:
    "Removes the mod's files from the game and this profile (lmm uninstall).",
  update_from_archive:
    "Updates the mod from the archive, as listed above (lmm update --from-file).",
  updates: "Downloads and installs every update listed above (lmm update).",
  verify_fix: "Repairs every finding listed above (lmm verify --fix).",
  workshop_adopt:
    "Starts tracking the Steam Workshop items listed above (lmm import --workshop).",
};
