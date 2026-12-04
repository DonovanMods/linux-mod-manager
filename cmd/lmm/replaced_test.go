package main

import (
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"

	"github.com/stretchr/testify/assert"
)

// #683 review: a user-file keep is counted under its own cause - never
// "replaced or changed outside lmm" for a file lmm could not check or has
// no record of.
func TestKeptSummary_CountsEachCauseOnItsOwn(t *testing.T) {
	kept := []core.PurgeKeptPath{
		{Path: "a", Reason: core.PurgeKeptUserFile, Note: "lmm's link was replaced outside lmm (by you or another program, such as an addon's own updater)"},
		{Path: "b", Reason: core.PurgeKeptUserFile, Note: "its content changed after lmm deployed it"},
		{Path: "c", Reason: core.PurgeKeptUserFile, Note: "it could not be checked (permission denied)"},
		{Path: "d", Reason: core.PurgeKeptUserFile, Note: "lmm has no record of deploying it under /games/x"},
		{Path: "e", Reason: core.PurgeKeptUserFile},
		{Path: "f", Reason: core.PurgeKeptOtherGame, Games: []string{"sky2"}},
	}
	assert.Equal(t,
		"2 replaced or changed outside lmm, 1 that could not be checked, 1 lmm has no record of deploying, 1 the game hands to you, 1 recorded by another game",
		keptSummary(kept))
}
