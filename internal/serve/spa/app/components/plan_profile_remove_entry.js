// plan_profile_remove_entry.js - the confirm modal's renderer for a
// core.ProfileEntryRemovePlan (kind_profile_remove_entry.go, `lmm profile
// remove-entry`, issue 687): the one entry the removal takes out of the
// profile. Every other entry stays; no file is touched.

import { html } from "../render.js";
import { displayVersion } from "../version.js";

/** ProfileRemoveEntryPlanView renders core.ProfileEntryRemovePlan. */
export function ProfileRemoveEntryPlanView({ plan }) {
  const key = `${plan.source_id}:${plan.mod_id}`;
  const name = plan.mod_name ? `${plan.mod_name} (${key})` : key;
  const version = displayVersion(plan);
  return html`
    <div class="plan plan--remove-entry" data-testid="remove-entry-plan">
      <p class="plan__summary" data-testid="remove-entry-summary">
        This removes ${name}${version ? ` ${version}` : ""} from
        ${plan.profile}. It is not installed, so no file is touched; every other
        entry stays as it is.
      </p>
      ${
        plan.pending_install &&
        html`<p class="plan__note plan__note--warn">
          The entry is waiting for the profile to be applied, which would
          install it.
        </p>`
      }
    </div>
  `;
}
