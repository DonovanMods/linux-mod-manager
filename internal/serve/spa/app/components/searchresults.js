// searchresults.js - shared rendering for source search hits (issue 331): the
// omnibar's "From sources (n)" fan-out section (Mission Control) and the
// dedicated search page's result list both render the same core.SearchHit
// rows the same way, so this is the one place that shape becomes DOM.
//
// Source failures surface as a warning row, never swallowed (design doc
// §Search) - core.SearchReport.Warnings renders alongside the hits, not
// instead of them. AFTER them (M3, unit 5 fix wave): a warning ahead of a
// real hit reads as the headline result rather than a footnote, and the
// heading beside this list captions the count with warningsCaption below
// rather than leaving a failed source silently uncounted.

import { html } from "../render.js";
import { describe } from "../describe.js";
import { displayVersion } from "../version.js";
import { absoluteTime, updatedPhrase } from "../relativetime.js";
import { authorTitle, displayAuthor } from "../author.js";
import { navigate } from "../router.js";
import { codeSpans } from "../errortext.js";
import { FinishedJobReadout, InlineJob } from "./jobprogress.js";
import { ModPageLink } from "./modpagelink.js";
import { AddAPIKeyButton } from "./addapikey.js";

/** installOrigin is the stable per-mod control key an inline install job
 * morphs on - jobprogress.js's own documented convention
 * ("install:fake/123"). */
export function installOrigin(sourceID, modID) {
  return `install:${sourceID}/${modID}`;
}

/** openSearchResult annotates the current URL with ?mod=source/id - the
 * same slide-over navigation library.js#openRow uses for installed rows,
 * so a source result opens the identical panel (modpanel.js's catalog
 * branch renders it for a hit that is not yet installed). */
export function openSearchResult(hit) {
  const url = new URL(window.location.href);
  url.searchParams.set("mod", `${hit.source_id}/${hit.id}`);
  navigate(url.pathname + url.search);
}

/** formatDownloads renders a download COUNT the way the search page's own
 * "star/download counts" bullet (design doc §Search) means it: compact,
 * thousands-grouped, never a raw unformatted integer. Zero/undefined
 * renders nothing - "0 downloads" on a hit whose source never reports the
 * figure is misleading, not merely uninteresting. */
function formatDownloads(n) {
  if (!n) return "";
  return `${n.toLocaleString()} downloads`;
}

/** SourceResultRow renders one core.SearchHit: name, version, source badge,
 * author, and an inline Install control.
 *
 * The version goes through displayVersion: since Tier 2 (issue 269 W2) a hit
 * can be a Steam Workshop item, whose version field is the 19-digit content
 * id - which is why core.SearchHit carries its own `external` flag, a
 * catalog document having no installed row to read one from.
 *
 * The control reads "Installed" when the hit already is
 * (SearchHit.Installed). Install opens the confirm-plan
 * framework's install modal (plan_install.js), the same pipeline every
 * other mutation in this application uses; nothing here mutates directly.
 *
 * InlineJob ALWAYS wraps the control, regardless of hit.installed (M5, unit
 * 5 fix wave): hit.installed only decides what its CHILDREN render (the
 * Install button vs the Installed badge) once InlineJob itself has no
 * active/undismissed job for this origin to show instead. Gating InlineJob
 * itself on hit.installed - the earlier shape - meant the moment a refreshed
 * search report (main.js#refreshSearchResults) marked a hit installed, the
 * whole control (including a job still showing its own "succeeded" chip)
 * was replaced out from under it before the user ever dismissed it.
 *
 * A FINISHED install's readout takes a line of its own under the row
 * (issue 535): a failure there is a paragraph with its way out, and in the
 * row's action column it overlapped the row. While the job runs, the
 * Install control itself morphs into its progress as everywhere else.
 *
 * detailed (design doc §Search's search-PAGE bullet: "source badges, star/
 * download counts, summaries") adds the category badge, the download
 * count, and a one-line summary - the omnibar's inline fan-out stays
 * terse (its own bullet names none of these), so this is opt-in rather
 * than always-on for a component both surfaces share. */
export function SourceResultRow({ hit, state, actions, detailed }) {
  const origin = installOrigin(hit.source_id, hit.id);
  const downloads = detailed ? formatDownloads(hit.downloads) : "";
  // Issue 433: when the source last changed the mod - an age, with the exact
  // moment on hover. The cell renders empty for an undated hit, so the
  // columns still line up down the list.
  const updated = updatedPhrase(hit.updated_at);

  return html`
    <li
      class="search-result ${detailed ? "search-result--detailed" : ""}"
      data-mod=${`${hit.source_id}/${hit.id}`}
    >
      <div class="search-result__row">
        <button
          type="button"
          class="button button--link search-result__name"
          onClick=${() => openSearchResult(hit)}
        >
          ${hit.name}
        </button>
        <span class="mono search-result__version">${displayVersion(hit)}</span>
        <span class="search-result__badges">
          <span class="badge search-result__source" title="Source"
            >${hit.source_id}</span
          >
          ${
            detailed &&
            hit.category &&
            html`<span class="badge search-result__category"
              >${hit.category}</span
            >`
          }
        </span>
        <span
          class="search-result__author"
          title=${displayAuthor(hit) ? authorTitle(hit) : undefined}
          >${displayAuthor(hit)}</span
        >
        <span
          class="search-result__updated"
          data-testid="search-result-updated"
          title=${updated ? absoluteTime(hit.updated_at) : undefined}
          >${updated}</span
        >
        ${
          detailed &&
          html`<span class="search-result__downloads">${downloads}</span>`
        }
        <span class="search-result__actions">
          <${ModPageLink}
            className="search-result__page"
            url=${hit.source_url}
            sourceID=${hit.source_id}
            modName=${hit.name}
          />
          <${InlineJob}
            origin=${origin}
            state=${state}
            actions=${actions}
            readoutElsewhere
          >
            ${
              hit.installed
                ? html`<span class="badge badge--good">Installed</span>`
                : html`<button
                    ...${describe("Shows a plan to download and install this mod, then installs it on Confirm (lmm install).")}
                    type="button"
                    class="button button--small search-result__install"
                    onClick=${() =>
                      actions.openPlan({
                        kind: "install",
                        origin,
                        title: `Install ${hit.name}`,
                        confirmLabel: "Install",
                        options: { source_id: hit.source_id, mod_id: hit.id },
                      })}
                  >
                    Install
                  </button>`
            }
          <//>
        </span>
      </div>
      ${
        detailed &&
        hit.summary &&
        html`<p class="search-result__summary">${hit.summary}</p>`
      }
      <${FinishedJobReadout}
        origin=${origin}
        state=${state}
        actions=${actions}
      />
    </li>
  `;
}

/** warningsCaption is the short " · N source(s) failed" suffix a heading
 * appends beside its hit count (M3, unit 5 fix wave): the count alone
 * ("From sources (1)") counts hits only, leaving a warning row silently
 * uncounted - a caller renders this next to that count so failed sources are
 * never just an uncaptioned row a reader has to notice on their own. Empty
 * when there is nothing to caption. */
export function warningsCaption(warnings) {
  const n = (warnings ?? []).length;
  if (n === 0) return "";
  return ` · ${n} source${n === 1 ? "" : "s"} failed`;
}

/** skippedSignInNotice is issue 383's one line for a searchable source that was
 * left out because no key is stored for it. core reports the skip apart from
 * both warnings and the attempted count, so without this a game whose only
 * searchable source is the Workshop renders "none of this game's sources
 * support searching" - false, and the opposite of actionable. Empty when
 * nothing was skipped. The destination is Setup > Authentication, which is
 * where a browser user stores the key. */
export function skippedSignInNotice(skipped) {
  const ids = skipped ?? [];
  if (ids.length === 0) return "";
  const verb = ids.length === 1 ? "was" : "were";
  const them = ids.length === 1 ? "it" : "them";
  return `${ids.join(", ")} ${verb} skipped: not signed in. Add a key in Setup → Authentication to search ${them}.`;
}

/** SourceResultsList renders every hit, THEN per-source warnings (M3: a
 * warning ahead of the real hits it sits beside read as the headline result,
 * not a footnote about one source among several). detailed forwards to
 * SourceResultRow - see its own doc comment.
 *
 * Issue 520: the list is ONE grid, and each row lays its cells into the
 * list's own named columns (app.css, .search-results), so a column is as
 * wide as its widest cell down the whole list and a row with an author
 * starts its version where a row without one does. Every cell is always
 * rendered - an absent author or date is an empty cell, never a missing
 * one - so a row never shifts the columns after it. The detailed list adds
 * a downloads column, hence its own modifier.
 *
 * A failed source is a notice region spanning the whole row, named for the
 * source ("Search failed on flaky"), so a screen reader's landmark list
 * says which source it is about and it reads as a notice, not as a result. */
export function SourceResultsList({
  hits,
  warnings,
  state,
  actions,
  detailed,
}) {
  return html`
    <ul class="search-results ${detailed ? "search-results--detailed" : ""}">
      ${hits.map(
        (hit) => html`
          <${SourceResultRow}
            key=${`${hit.source_id}/${hit.id}`}
            hit=${hit}
            state=${state}
            actions=${actions}
            detailed=${detailed}
          />
        `,
      )}
      ${(warnings ?? []).map(
        (w) => html`
          <li
            key=${`warn-${w.source_id}`}
            class="search-result search-result--warning"
          >
            <${SearchWarning} warning=${w} state=${state} />
          </li>
        `,
      )}
    </ul>
  `;
}

/** SearchWarning is one source's search failure, as a labelled notice. The
 * id is per source: one list never names the same source twice, and the two
 * lists that render warnings (the omnibar's fan-out, the search page) are
 * never on screen together. */
function SearchWarning({ warning, state }) {
  const titleID = `search-warning-${warning.source_id}`;
  return html`
    <section class="search-warning" aria-labelledby=${titleID}>
      <p class="search-warning__title" id=${titleID}>
        Search failed on${" "}
        <span class="badge badge--warn">${warning.source_id}</span>
      </p>
      <p class="search-warning__detail">${codeSpans(warning.error)}</p>
      ${
        // issue 582: the source refused for want of a key (or rejected the
        // one it has) - link to where that key is set.
        warning.auth_required &&
        html`<${AddAPIKeyButton}
          state=${state}
          sourceID=${warning.source_id}
        />`
      }
    </section>
  `;
}
