package serve_test

// The button-description ratchets (#686). An action button says what it
// does, and the command it runs where there is one, through ONE component:
// describe.js's describe(), which gives the button an aria-describedby (so
// assistive technology announces the words) and a data-tooltip (so the
// shared tooltip shows them on hover and on keyboard focus, and Escape
// dismisses them). Two halves:
//
//   - TestActionButtonsAreDescribed: every <button> in the components the
//     owner could not read - the attention cards, the library toolbar and
//     row menus, the top bar, and the plan/confirm dialogs - spreads
//     describe(...), unless its label is on describedButtonAllowList,
//     which names the self-explanatory ones ("Cancel", "Close").
//   - TestNoTitleOnButtons: no <button> anywhere in the SPA explains itself
//     through a title attribute, which keyboard and touch users never see
//     and screen readers announce unreliably; describe() replaced them all.
//
// Text scanning, like control_system_test.go (whose openingTagsIn reads the
// tags): the failure it prevents is one more button nobody explained.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// describedButtonFiles are the components whose every action button is
// described: the attention cards, the library (toolbar, row menu, batch
// bar) and its Add mods menu, the top bar and its Play, the plan and
// confirm dialogs, the mod panel, search results' Install, the profiles
// list, the reorder modal and the FOMOD wizard.
var describedButtonFiles = []string{
	"components/cards.js",
	"components/library.js",
	"components/addmodsmenu.js",
	"components/topbar.js",
	"components/playbutton.js",
	"components/confirmplan.js",
	"components/plan_*.js",
	"components/modpanel.js",
	"components/searchresults.js",
	"components/profilesmodal.js",
	"components/reordermodal.js",
	"components/fomodwizard.js",
}

// describedButtonAllowList is every button label in those files that says
// all there is to say on its own, with the reason. A label is the text
// between the tag and its </button>, whitespace collapsed; an entry needs
// a reason a reviewer accepts.
var describedButtonAllowList = map[string]string{
	"Cancel":                     "closes the dialog and changes nothing",
	"Close":                      "closes the dialog",
	"Retry":                      "re-reads the card that failed to load, beside the error it retries",
	"Select all":                 "ticks every row of the list it heads",
	"Select none":                "clears every tick of the list it heads",
	"✕":                          "the omnibar's clear: its aria-label is \"Clear search\"",
	"${g.name}":                  "a game picker's item: picking a game shows it",
	"${p.name}":                  "a profile picker's item: picking a profile shows it",
	"${row.name}":                "a library row's name: it opens that mod's details, as every name link does",
	"${p.text}":                  "a plan's count link: it scrolls to the section it counts",
	"×":                          "a slide-over's close: its aria-label is \"Close\"",
	"<${Arrow} dir=\"left\" />":  "the mod panel's previous-mod step: its aria-label is \"Previous mod\"",
	"<${Arrow} dir=\"right\" />": "the mod panel's next-mod step: its aria-label is \"Next mod\"",
	"${hit.name}":                "a search result's name: it opens that mod's details, as every name link does",
	"${label}":                   "a reorder-modal tab (role=tab): it shows the list it names",
	"Back":                       "the installer wizard's previous page",
}

// buttonLabels pairs every <button opening tag in src with its label.
func buttonLabels(file, src string) []describedButton {
	var out []describedButton
	cursor := 0
	for _, tag := range openingTagsIn(file, src, "button") {
		at := strings.Index(src[cursor:], tag.tag)
		if at < 0 {
			continue
		}
		start := cursor + at + len(tag.tag)
		end := strings.Index(src[start:], "</button>")
		if end < 0 {
			end = 0
		}
		cursor = start
		out = append(out, describedButton{
			buttonTag: tag,
			label:     strings.Join(strings.Fields(src[start:start+end]), " "),
		})
	}
	return out
}

// describedButton is one <button> tag and its label.
type describedButton struct {
	buttonTag
	label string
}

// describeCall matches a spread of describe(...), or of refusal(...) - a
// refusable button's describe() - in a tag.
var describeCall = regexp.MustCompile(`\.\.\.\$\{\s*(describe|refusal)\(`)

// describedViolations is TestActionButtonsAreDescribed's check over one
// module's source.
func describedViolations(file, src string) []string {
	var out []string
	for _, b := range buttonLabels(file, src) {
		if describeCall.MatchString(b.tag) {
			continue
		}
		if _, ok := describedButtonAllowList[b.label]; ok {
			continue
		}
		out = append(out, fmt.Sprintf("%s:%d: the button %q says nothing about what it does - spread ...${describe(\"<one sentence> (lmm <command>).\")} into it (spa/app/describe.js), or, if its label says it all, add the label to describedButtonAllowList with why",
			filepath.ToSlash(b.file), b.line, b.label))
	}
	return out
}

// TestActionButtonsAreDescribed fails on any button in describedButtonFiles
// with no describe() and no allow-listed label.
func TestActionButtonsAreDescribed(t *testing.T) {
	checked := 0
	for _, pattern := range describedButtonFiles {
		files, err := filepath.Glob(filepath.Join("spa", "app", pattern))
		require.NoError(t, err)
		require.NotEmpty(t, files, "%s matches no module - the list is stale", pattern)
		for _, file := range files {
			data, err := os.ReadFile(file)
			require.NoError(t, err)
			checked += len(buttonLabels(file, string(data)))
			for _, v := range describedViolations(file, string(data)) {
				t.Error(v)
			}
		}
	}
	require.Greater(t, checked, 50, "the scan found too few buttons - it is reading the wrong place")
}

// titleAttr matches a title attribute.
var titleAttr = regexp.MustCompile(`(^|\s)title=`)

// TestNoTitleOnButtons fails on any <button> in the SPA with a title
// attribute: describe() is the one way a button explains itself.
func TestNoTitleOnButtons(t *testing.T) {
	for _, b := range buttonTags(t) {
		if titleAttr.MatchString(b.tag) {
			t.Errorf("%s:%d: a <button> with a title - a title reaches neither the keyboard nor touch; spread ...${describe(...)} instead (spa/app/describe.js)",
				filepath.ToSlash(b.file), b.line)
		}
	}
}

// TestDescribedScan_ReadsLabelsAndCalls pins the scanner's reach: a
// described multi-line button, an allow-listed one, and an undescribed one
// whose label is an interpolation.
func TestDescribedScan_ReadsLabelsAndCalls(t *testing.T) {
	src := "html`<button\n  type=\"button\"\n  class=\"button\"\n  ...${describe(\"Deploys it (lmm deploy).\")}\n  onClick=${() => go()}\n>\n  Deploy\n</button>\n" +
		"<button class=\"button\" onClick=${close}>Cancel</button>\n" +
		"<button class=\"button\" onClick=${() => a > b}>${`Update ${n}`}</button>`"
	labels := buttonLabels("x.js", src)
	require.Len(t, labels, 3)
	assert.Equal(t, "Deploy", labels[0].label)
	assert.Equal(t, "Cancel", labels[1].label)
	assert.Equal(t, "${`Update ${n}`}", labels[2].label)
	got := describedViolations("x.js", src)
	require.Len(t, got, 1, strings.Join(got, "\n"))
	assert.Contains(t, got[0], "x.js:10:")
	assert.True(t, titleAttr.MatchString(`<button title="x"`))
	assert.False(t, titleAttr.MatchString(`<button data-title="x"`))
}
