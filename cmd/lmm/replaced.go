package main

import (
	"fmt"
	"strings"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"
)

// printReplacedFiles prints each mod's files replaced outside lmm (#683)
// as a plan or a result states them: one line per mod, core's sentence.
// The full list is the --json document's, or `lmm mod restore --dry-run`'s.
func printReplacedFiles(indent string, groups []core.ReplacedFiles) {
	for _, g := range groups {
		fmt.Printf("%s%s %s\n", indent, colorYellow("⚠"), g.Note)
	}
}

// replacedCount is how many files groups name.
func replacedCount(groups []core.ReplacedFiles) int {
	n := 0
	for _, g := range groups {
		n += g.Count()
	}
	return n
}

// keptSummary says, in one clause, why a removal leaves kept: "2 replaced
// or changed outside lmm, 1 that could not be checked, 1 recorded by
// another game" - each user-file keep under its own cause (#683 review).
func keptSummary(kept []core.PurgeKeptPath) string {
	const (
		otherGame    = "recorded by another game"
		otherProfile = "recorded by another profile"
	)
	counts := map[string]int{}
	for _, k := range kept {
		switch k.Reason {
		case core.PurgeKeptUserFile:
			counts[keptCauseLabel(k.UserFileCause())]++
		case core.PurgeKeptOtherGame:
			counts[otherGame]++
		default:
			counts[otherProfile]++
		}
	}
	var parts []string
	for _, what := range []string{
		keptCauseLabel(core.KeptCauseReplaced),
		keptCauseLabel(core.KeptCauseUnchecked),
		keptCauseLabel(core.KeptCauseUnrecorded),
		keptCauseLabel(core.KeptCauseYours),
		keptCauseLabel(core.KeptCauseHanded),
		otherGame,
		otherProfile,
	} {
		if counts[what] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[what], what))
		}
	}
	return strings.Join(parts, ", ")
}

// keptCauseLabel is a user-file keep's cause as keptSummary counts it.
func keptCauseLabel(c core.KeptCause) string {
	switch c {
	case core.KeptCauseReplaced:
		return "replaced or changed outside lmm"
	case core.KeptCauseUnchecked:
		return "that could not be checked"
	case core.KeptCauseUnrecorded:
		return "lmm has no record of deploying"
	case core.KeptCauseHanded:
		return "the game hands to you"
	}
	return "kept as yours"
}

// printRemovalKept prints the files a removal plan keeps: a count with why,
// and under --verbose each path.
func printRemovalKept(indent string, kept []core.PurgeKeptPath) {
	if len(kept) == 0 {
		return
	}
	fmt.Printf("%sWould keep %d file(s) in place (%s)\n", indent, len(kept), keptSummary(kept))
	if verbose {
		for _, k := range kept {
			fmt.Printf("%s  = %s (%s)\n", indent, domain.DisplayDeployPath(k.Root, k.Path), keptReason(k))
		}
	}
}

// restoreHint names the command that puts groups' files back: the one
// command for one mod, else the general form.
func restoreHint(groups []core.ReplacedFiles) string {
	if len(groups) == 1 {
		return fmt.Sprintf("`lmm mod restore %s -s %s` puts lmm's back", groups[0].ModID, groups[0].SourceID)
	}
	return "`lmm mod restore <mod-id>` puts each mod's back"
}
