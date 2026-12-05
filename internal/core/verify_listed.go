package core

// verify_listed.go is verify's listed-not-installed pass (#687): a profile
// entry with no installed row under the profile, and nothing that says the
// entry is meant to wait for an install. An adopt before #687 left such
// entries (its row went under the source's own game id), and so can a hand
// edit; either way the profile names a mod lmm does not have, and the
// Profile card can only call it by its id.
//
// The entries meant to wait are left out: a collection profile's items
// (#660's to-dos, and the pending pins `lmm profile fill` installs, #608),
// an entry a profile import saved without installing it
// (domain.ModReference.PendingInstall: --no-install, a manual download, a
// failed install), and an entry switched off (#431), which no apply
// installs.
//
// The row is a warning that is never fixable: removing the entry and
// installing the mod are both the user's choice, and a --fix run for
// something else must not decide between them. `lmm profile apply`
// installs it; `lmm profile sync` removes it.

import (
	"fmt"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/storage/config"
)

// VerifyStatusListedNotInstalled is the status of a verify row for a mod
// the profile lists, switched on, with no installed row under the profile
// and no record that it is waiting for an install (#687). A warning, never
// fixable: `lmm profile apply` installs it, `lmm profile sync` removes the
// entry. SourceID names the mod's source.
const VerifyStatusListedNotInstalled = "listed_not_installed"

// listedNotInstalledNote is the row's Note.
const listedNotInstalledNote = "listed in the profile but not installed"

// listedNotInstalledRemedy is the row's FixableReason: both directions, by
// name, for the profile verified.
func listedNotInstalledRemedy(gameID, profile string) string {
	return fmt.Sprintf("run `lmm profile apply %s --game %s` to install it, or `lmm profile sync %s --game %s` to remove it from the profile",
		profile, gameID, profile, gameID)
}

// listedNotInstalledPass reports every entry of the verified profile that
// is listed, switched on and not installed, with no reason to wait (see
// this file's comment). A profile lmm cannot read reports nothing here:
// every other pass treats it as listing nothing, too.
func (r *verifyRun) listedNotInstalledPass(installedMods []domain.InstalledMod) {
	prof, err := config.LoadProfile(r.svc.ConfigDir(), r.game.ID, r.profile)
	if err != nil || prof == nil || prof.Collection != nil {
		return
	}
	installed := make(map[string]bool, len(installedMods))
	for _, m := range installedMods {
		installed[domain.ModKey(m.SourceID, m.ID)] = true
	}
	var elsewhere map[string][]domain.InstalledMod
	var snapshotNames map[string]string
	seen := make(map[string]bool, len(prof.Mods))
	for _, ref := range prof.Mods {
		key := domain.ModKey(ref.SourceID, ref.ModID)
		if seen[key] {
			continue // a mod listed twice is decided by its first entry
		}
		seen[key] = true
		if installed[key] || !listedAwaitsNothing(ref) ||
			(r.opts.ModFilter != "" && ref.ModID != r.opts.ModFilter) {
			continue
		}
		// Named as the drift summary names it (#686): another profile's
		// row, else a snapshot's record, else nothing - the id stands.
		if elsewhere == nil {
			elsewhere = r.svc.rowsElsewhere(r.ctx, r.svc.NewProfileManager(), r.game.ID, r.profile)
		}
		name := ""
		if rows := elsewhere[key]; len(rows) > 0 {
			name = rows[0].Name
		} else {
			if snapshotNames == nil {
				snapshotNames = r.svc.snapshotModNames(r.game.ID)
				if snapshotNames == nil {
					snapshotNames = map[string]string{}
				}
			}
			name = snapshotNames[key]
		}
		r.result.Warnings++
		r.finding(VerifyFinding{
			ModID: ref.ModID, ModName: name, SourceID: ref.SourceID, Version: ref.Version,
			Status: VerifyStatusListedNotInstalled, Note: listedNotInstalledNote,
			FixableReason: listedNotInstalledRemedy(r.game.ID, r.profile),
		}, VerifyEvent{Version: ref.Version})
	}
}

// listedAwaitsNothing reports whether a listed entry with no install has
// no reason to be waiting for one: it is switched on, and carries neither
// a collection to-do (#660) nor a profile import's pending mark (#687).
func listedAwaitsNothing(ref domain.ModReference) bool {
	return !ref.Disabled && ref.Todo == nil && !ref.PendingInstall && !ref.FromCollection
}
