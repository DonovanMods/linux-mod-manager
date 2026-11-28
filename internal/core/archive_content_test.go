package core_test

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/core"
	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Tests for #680: an archive whose name several of the source's files share
// (TradeSkillMaster names every release TradeSkillMaster.zip) is identified
// by its content - its exact size and any checksum the source declares -
// rather than reported as a mismatch, in both the install and the update
// from a file.

const tsmName = "TradeSkillMaster.zip"

// tsmArchive writes TradeSkillMaster.zip into its own directory and returns
// its path, size, MD5 and SHA-1.
func tsmArchive(t *testing.T) (path string, size int64, md5sum, sha1sum string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), tsmName)
	createImportTestZip(t, path, map[string]string{"TradeSkillMaster/TradeSkillMaster.lua": "tsm"})
	info, err := os.Stat(path)
	require.NoError(t, err)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	s := sha1.Sum(data)
	return path, info.Size(), fileMD5(t, path), hex.EncodeToString(s[:])
}

// tsmFiles is three listed releases, all named TradeSkillMaster.zip, with
// sizes and checksums none of which is the archive's; a case makes one of
// them the archive's.
func tsmFiles(size int64) []domain.DownloadableFile {
	return []domain.DownloadableFile{
		{ID: "500", FileName: tsmName, Version: "4.15.9", Category: "MAIN", IsPrimary: true, Size: size + 10, MD5: "00000000000000000000000000000500"},
		{ID: "499", FileName: tsmName, Version: "4.15.8", Category: "MAIN", Size: size + 20, MD5: "00000000000000000000000000000499"},
		{ID: "498", FileName: tsmName, Version: "4.15.7", Category: "MAIN", Size: size + 30, MD5: "00000000000000000000000000000498"},
	}
}

func tsmFile(files []domain.DownloadableFile, id string) *domain.DownloadableFile {
	for i := range files {
		if files[i].ID == id {
			return &files[i]
		}
	}
	panic("no file " + id)
}

// tsmInstallFixture is installFromFileFixture's MapUtils source relabelled
// as TradeSkillMaster (mod "43"), listing tsmFiles.
func tsmInstallFixture(t *testing.T, files []domain.DownloadableFile) *installFromFileFixture {
	t.Helper()
	f := newInstallFromFileFixture(t)
	f.src.mods["43"].Name = "TradeSkillMaster"
	f.src.mods["43"].Version = "4.15.9"
	f.src.files = files
	return f
}

// tsmUpdateFixture is an installed TradeSkillMaster 4.15.6 (file "497", mod
// "42") whose update check advertises file "500", over tsmFiles.
func tsmUpdateFixture(t *testing.T, files []domain.DownloadableFile) *fromFileFixture {
	t.Helper()
	f := newFromFileFixture(t)
	f.src.mods["42"].Name = "TradeSkillMaster"
	f.src.mods["42"].Version = "4.15.9"
	f.src.files = files
	f.src.updates = []domain.Update{{
		InstalledMod:       domain.InstalledMod{Mod: domain.Mod{ID: "42"}},
		NewVersion:         "4.15.9",
		FileIDReplacements: map[string]string{"100": "500"},
	}}
	return f
}

// --- install from a file ---

// The archive's checksum is the expected file's: it is advertised, with
// that file's version and ID, and no version is asked for.
func TestInstallFromArchive_SharedName_ChecksumIdentifiesTheExpectedFile(t *testing.T) {
	archive, size, md5sum, _ := tsmArchive(t)
	files := tsmFiles(size)
	tsmFile(files, "500").Size, tsmFile(files, "500").MD5 = size, md5sum
	f := tsmInstallFixture(t, files)

	plan := f.plan(t, archive, core.ImportArchiveOptions{ExpectedFileID: "500"})
	assert.Equal(t, core.ArchiveMatchAdvertised, plan.Match)
	require.NotNil(t, plan.MatchedFile)
	assert.Equal(t, "500", plan.MatchedFile.ID)
	assert.Equal(t, "checksum", plan.MatchedBy)
	assert.Len(t, plan.SameName, 3)
	assert.Equal(t, "4.15.9", plan.Mod.Version)
	assert.Contains(t, plan.MatchNote, "3 of the source's files are named TradeSkillMaster.zip")
	assert.Contains(t, plan.MatchNote, "v4.15.9")
	assert.Empty(t, plan.Warnings)

	result, err := f.apply(t, plan, core.ImportArchiveOptions{})
	require.NoError(t, err, "an identified file needs no mismatch answer")
	assert.Equal(t, "500", result.FileID)
	assert.Equal(t, []string{"500"}, f.row(t).FileIDs)
}

// The archive's checksum is another listed release: with the install
// expecting file 500 that is a mismatch (another build sharing the name is
// what the gate is for), but its version and ID are the identified file's,
// so nothing is asked - and the refusal names both versions.
func TestInstallFromArchive_SharedName_ChecksumIdentifiesAnotherFile(t *testing.T) {
	archive, size, md5sum, _ := tsmArchive(t)
	files := tsmFiles(size)
	tsmFile(files, "499").Size, tsmFile(files, "499").MD5 = size, md5sum
	f := tsmInstallFixture(t, files)

	plan := f.plan(t, archive, core.ImportArchiveOptions{ExpectedFileID: "500"})
	assert.Equal(t, core.ArchiveMatchMismatch, plan.Match)
	require.NotNil(t, plan.MatchedFile)
	assert.Equal(t, "499", plan.MatchedFile.ID)
	assert.Equal(t, "4.15.8", plan.Mod.Version)
	assert.Contains(t, plan.MatchNote, "v4.15.8")
	assert.Contains(t, plan.MatchNote, "v4.15.9")
	assert.NotContains(t, plan.MatchNote, "not the file lmm would install (TradeSkillMaster.zip)", "the owner's report: never the same name twice")

	_, err := f.apply(t, plan, core.ImportArchiveOptions{})
	var mismatch *core.ArchiveMismatchError
	require.ErrorAs(t, err, &mismatch)
	assert.Contains(t, mismatch.Error(), "v4.15.8")
	assert.Contains(t, mismatch.Error(), "v4.15.9")

	result, err := f.apply(t, plan, core.ImportArchiveOptions{AcceptMismatch: true})
	require.NoError(t, err)
	assert.Equal(t, "499", result.FileID)
	assert.Equal(t, "4.15.8", f.row(t).Version)
}

// With no file expected, the identified release is listed.
func TestInstallFromArchive_SharedName_NothingExpected_IdentifiedFileIsListed(t *testing.T) {
	archive, size, _, sha1sum := tsmArchive(t)
	files := tsmFiles(size)
	tsmFile(files, "499").Size, tsmFile(files, "499").MD5, tsmFile(files, "499").SHA1 = size, "", sha1sum
	f := tsmInstallFixture(t, files)

	// The file the failed install tried is no longer listed: nothing is
	// expected. (SHA-1 alone identifies it, too.)
	plan := f.plan(t, archive, core.ImportArchiveOptions{ExpectedFileID: "999"})
	assert.Nil(t, plan.Expected)
	assert.Equal(t, core.ArchiveMatchListed, plan.Match)
	require.NotNil(t, plan.MatchedFile)
	assert.Equal(t, "499", plan.MatchedFile.ID)
	assert.Equal(t, "4.15.8", plan.Mod.Version)
}

// Content matching none of the same-named files is a different build, said
// plainly - not "the file lmm tried to download" by the same name. Its name
// carries no version, so the version is asked for, with that reason.
func TestInstallFromArchive_SharedName_ContentMatchesNone(t *testing.T) {
	archive, size, _, _ := tsmArchive(t)
	f := tsmInstallFixture(t, tsmFiles(size))

	_, err := f.svc.PlanImportArchive(context.Background(), f.game, "default", archive, installFromFileOpts(core.ImportArchiveOptions{ExpectedFileID: "500"}))
	var need *core.ArchiveVersionRequiredError
	require.ErrorAs(t, err, &need)
	assert.Contains(t, need.Error(), "content matches none")
	assert.Len(t, need.SameName, 3)

	plan := f.plan(t, archive, core.ImportArchiveOptions{ExpectedFileID: "500", Version: "4.16-beta"})
	assert.Equal(t, core.ArchiveMatchMismatch, plan.Match)
	assert.Nil(t, plan.MatchedFile)
	assert.Contains(t, plan.MatchNote, "named like 3 of the source's files, but its content matches none of them")
	assert.Equal(t, "4.16-beta", plan.Mod.Version)
}

// No checksum declared and one size shared by two releases: lmm cannot tell
// which it is. That is ambiguous, not a mismatch - Apply needs no answer
// for it - and the version is asked for, saying why and that it may be the
// file the install expected.
func TestInstallFromArchive_SharedName_EqualSizesNoChecksums_IsAmbiguous(t *testing.T) {
	archive, size, _, _ := tsmArchive(t)
	files := tsmFiles(size)
	for i := range files {
		files[i].MD5 = ""
	}
	tsmFile(files, "500").Size, tsmFile(files, "499").Size = size, size
	f := tsmInstallFixture(t, files)

	_, err := f.svc.PlanImportArchive(context.Background(), f.game, "default", archive, installFromFileOpts(core.ImportArchiveOptions{ExpectedFileID: "500"}))
	var need *core.ArchiveVersionRequiredError
	require.ErrorAs(t, err, &need)
	assert.Contains(t, need.Error(), "3 of the source's files are named TradeSkillMaster.zip; this archive's content rules out 1 of them, and lmm could not tell which of the other 2 this is")
	assert.Contains(t, need.Error(), "it may be v4.15.9")
	assert.NotContains(t, need.Error(), "no file ID", "the consequence is the plan's, not the question's")

	plan := f.plan(t, archive, core.ImportArchiveOptions{ExpectedFileID: "500", Version: "4.15.9"})
	assert.Equal(t, core.ArchiveMatchAmbiguous, plan.Match)
	assert.Nil(t, plan.MatchedFile)
	assert.Len(t, plan.SameName, 3)
	assert.Equal(t, []string{"500", "499"}, refIDs(plan.Candidates), "the files the content did not rule out")
	assert.Contains(t, plan.MatchNote, "it may be v4.15.9")
	assert.True(t, strings.HasSuffix(plan.MatchNote, "; no file ID is recorded, so future update checks compare versions only"))
	assert.Empty(t, plan.Warnings, "the note says it once - no second warning")

	result, err := f.apply(t, plan, core.ImportArchiveOptions{})
	require.NoError(t, err, "ambiguous is not a mismatch")
	assert.Empty(t, result.FileID)
	assert.Equal(t, "4.15.9", f.row(t).Version)
}

// A source that declares neither sizes nor checksums gives nothing to
// compare: ambiguous.
func TestInstallFromArchive_SharedName_NothingDeclared_IsAmbiguous(t *testing.T) {
	archive, size, _, _ := tsmArchive(t)
	files := tsmFiles(size)
	for i := range files {
		files[i].MD5, files[i].Size = "", 0
	}
	f := tsmInstallFixture(t, files)

	plan := f.plan(t, archive, core.ImportArchiveOptions{ExpectedFileID: "500", Version: "4.15.9"})
	assert.Equal(t, core.ArchiveMatchAmbiguous, plan.Match)
}

// With no checksum declared, a size that only one of the files has
// identifies it.
func TestInstallFromArchive_SharedName_UniqueSizeIdentifies(t *testing.T) {
	archive, size, _, _ := tsmArchive(t)
	files := tsmFiles(size)
	for i := range files {
		files[i].MD5 = ""
	}
	tsmFile(files, "500").Size = size
	f := tsmInstallFixture(t, files)

	plan := f.plan(t, archive, core.ImportArchiveOptions{ExpectedFileID: "500"})
	assert.Equal(t, core.ArchiveMatchAdvertised, plan.Match)
	assert.Equal(t, "size", plan.MatchedBy)
	assert.Equal(t, "4.15.9", plan.Mod.Version)
}

// A checksum match is preferred over a size match on a file that declares
// no checksum.
func TestInstallFromArchive_SharedName_ChecksumBeatsSize(t *testing.T) {
	archive, size, md5sum, _ := tsmArchive(t)
	files := tsmFiles(size)
	tsmFile(files, "499").Size, tsmFile(files, "499").MD5 = size, md5sum
	tsmFile(files, "500").Size, tsmFile(files, "500").MD5 = size, ""
	f := tsmInstallFixture(t, files)

	plan := f.plan(t, archive, core.ImportArchiveOptions{ExpectedFileID: "500"})
	require.NotNil(t, plan.MatchedFile)
	assert.Equal(t, "499", plan.MatchedFile.ID)
	assert.Equal(t, "checksum", plan.MatchedBy)
}

// --- update from a file ---

func TestUpdateFromArchive_SharedName_ChecksumIdentifiesTheAdvertisedFile(t *testing.T) {
	archive, size, md5sum, _ := tsmArchive(t)
	files := tsmFiles(size)
	tsmFile(files, "500").Size, tsmFile(files, "500").MD5 = size, md5sum
	f := tsmUpdateFixture(t, files)

	plan := f.plan(t, archive, core.UpdateFromArchiveOptions{})
	assert.Equal(t, core.ArchiveMatchAdvertised, plan.Match)
	assert.Equal(t, "4.15.9", plan.ToVersion)
	assert.Equal(t, []string{"500"}, plan.FileIDs)
	assert.Equal(t, "checksum", plan.MatchedBy)
	assert.Len(t, plan.SameName, 3)
	assert.Contains(t, plan.MatchNote, "3 of the source's files are named TradeSkillMaster.zip")
	assert.Empty(t, plan.Warnings)

	_, err := f.svc.ApplyUpdateFromArchive(context.Background(), f.game, plan, core.UpdateFromArchiveOptions{}, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"500"}, f.row(t).FileIDs)
}

func TestUpdateFromArchive_SharedName_ChecksumIdentifiesAnotherFile(t *testing.T) {
	archive, size, md5sum, _ := tsmArchive(t)
	files := tsmFiles(size)
	tsmFile(files, "499").Size, tsmFile(files, "499").MD5 = size, md5sum
	f := tsmUpdateFixture(t, files)

	plan := f.plan(t, archive, core.UpdateFromArchiveOptions{})
	assert.Equal(t, core.ArchiveMatchMismatch, plan.Match)
	assert.Equal(t, "4.15.8", plan.ToVersion)
	assert.Equal(t, []string{"499"}, plan.FileIDs)
	assert.Contains(t, plan.MatchNote, "v4.15.8")
	assert.Contains(t, plan.MatchNote, "the update the source advertised")

	_, err := f.svc.ApplyUpdateFromArchive(context.Background(), f.game, plan, core.UpdateFromArchiveOptions{}, nil)
	var mismatch *core.ArchiveMismatchError
	require.ErrorAs(t, err, &mismatch)
	assert.Contains(t, mismatch.Error(), "v4.15.8")
}

func TestUpdateFromArchive_SharedName_NothingAdvertised_IdentifiedFileIsListed(t *testing.T) {
	archive, size, md5sum, _ := tsmArchive(t)
	files := tsmFiles(size)
	tsmFile(files, "499").Size, tsmFile(files, "499").MD5 = size, md5sum
	f := tsmUpdateFixture(t, files)
	f.src.updates = nil

	plan := f.plan(t, archive, core.UpdateFromArchiveOptions{})
	assert.Equal(t, core.ArchiveMatchListed, plan.Match)
	assert.Equal(t, "4.15.8", plan.ToVersion)
	assert.Equal(t, []string{"499"}, plan.FileIDs)
}

func TestUpdateFromArchive_SharedName_ContentMatchesNone(t *testing.T) {
	archive, size, _, _ := tsmArchive(t)
	f := tsmUpdateFixture(t, tsmFiles(size))

	_, err := f.svc.PlanUpdateFromArchive(context.Background(), f.game, "default", "msrc", "42", archive, core.UpdateFromArchiveOptions{})
	var need *core.ArchiveVersionRequiredError
	require.ErrorAs(t, err, &need)
	assert.Contains(t, need.Error(), "content matches none")

	plan := f.plan(t, archive, core.UpdateFromArchiveOptions{Version: "4.16-beta"})
	assert.Equal(t, core.ArchiveMatchMismatch, plan.Match)
	assert.Nil(t, plan.MatchedFile)
	assert.Contains(t, plan.MatchNote, "content matches none of them")
	assert.Empty(t, plan.FileIDs)
}

// With nothing advertised, content matching none is "none": no file ID,
// and the warning says why.
func TestUpdateFromArchive_SharedName_NothingAdvertised_ContentMatchesNone(t *testing.T) {
	archive, size, _, _ := tsmArchive(t)
	f := tsmUpdateFixture(t, tsmFiles(size))
	f.src.updates = nil

	plan := f.plan(t, archive, core.UpdateFromArchiveOptions{Version: "4.16-beta"})
	assert.Equal(t, core.ArchiveMatchNone, plan.Match)
	assert.Contains(t, plan.MatchNote, "content matches none of them")
	assert.Contains(t, plan.MatchNote, "no file ID is recorded")
	assert.Empty(t, plan.Warnings, "the note says it once - no second warning")
}

func TestUpdateFromArchive_SharedName_EqualSizesNoChecksums_IsAmbiguous(t *testing.T) {
	archive, size, _, _ := tsmArchive(t)
	files := tsmFiles(size)
	for i := range files {
		files[i].MD5, files[i].Size = "", size
	}
	f := tsmUpdateFixture(t, files)

	_, err := f.svc.PlanUpdateFromArchive(context.Background(), f.game, "default", "msrc", "42", archive, core.UpdateFromArchiveOptions{})
	var need *core.ArchiveVersionRequiredError
	require.ErrorAs(t, err, &need)
	assert.Contains(t, need.Error(), "could not tell which one this is")
	assert.Contains(t, need.Error(), "the update the source advertised")

	plan := f.plan(t, archive, core.UpdateFromArchiveOptions{Version: "4.15.9"})
	assert.Equal(t, core.ArchiveMatchAmbiguous, plan.Match)
	assert.Empty(t, plan.FileIDs)
	assert.Contains(t, plan.MatchNote, "no file ID is recorded")
	assert.Empty(t, plan.Warnings, "the note says it once - no second warning")

	_, err = f.svc.ApplyUpdateFromArchive(context.Background(), f.game, plan, core.UpdateFromArchiveOptions{}, nil)
	require.NoError(t, err, "ambiguous is not a mismatch")
	assert.Equal(t, "4.15.9", f.row(t).Version)
}

func refIDs(refs []core.ArchiveFileRef) []string {
	var ids []string
	for _, r := range refs {
		ids = append(ids, r.ID)
	}
	return ids
}

// --- review cases: the content rules the expected file out ---

// (a) The expected file's declared size contradicts the archive, and two
// other releases tie on size: the archive is one of those, so it is not
// the expected file - a mismatch, gated, never "it may be v4.15.9".
func TestInstallFromArchive_SharedName_ExpectedRuledOut_OthersTie_IsAMismatch(t *testing.T) {
	archive, size, _, _ := tsmArchive(t)
	files := tsmFiles(size)
	for i := range files {
		files[i].MD5 = ""
	}
	tsmFile(files, "499").Size, tsmFile(files, "498").Size = size, size
	f := tsmInstallFixture(t, files)

	plan := f.plan(t, archive, core.ImportArchiveOptions{ExpectedFileID: "500", Version: "4.15.8"})
	assert.Equal(t, core.ArchiveMatchMismatch, plan.Match)
	assert.Nil(t, plan.MatchedFile)
	assert.Equal(t, []string{"499", "498"}, refIDs(plan.Candidates))
	assert.Equal(t, "TradeSkillMaster.zip is one of 2 of the source's files named TradeSkillMaster.zip that its content cannot tell apart, and none of them is v4.15.9 (file 500), the file lmm would install - it may be another flavor or loader's build", plan.MatchNote)
	assert.NotContains(t, plan.MatchNote, "may be v4.15.9")

	_, err := f.apply(t, plan, core.ImportArchiveOptions{Version: "4.15.8"})
	var mismatch *core.ArchiveMismatchError
	require.ErrorAs(t, err, &mismatch)
	assert.Equal(t, []string{"499", "498"}, refIDs(mismatch.Candidates))
}

// (b) The expected file has another name; two older releases share the
// archive's and tie: still a mismatch, as on develop.
func TestInstallFromArchive_SharedName_ExpectedNamedOtherwise_IsAMismatch(t *testing.T) {
	archive, size, _, _ := tsmArchive(t)
	files := tsmFiles(size)
	for i := range files {
		files[i].MD5, files[i].Size = "", size
	}
	tsmFile(files, "500").FileName = "TradeSkillMaster-4.15.9.zip"
	f := tsmInstallFixture(t, files)

	plan := f.plan(t, archive, core.ImportArchiveOptions{ExpectedFileID: "500", Version: "4.15.8"})
	assert.Equal(t, core.ArchiveMatchMismatch, plan.Match)
	assert.Len(t, plan.SameName, 2)
	assert.Equal(t, []string{"499", "498"}, refIDs(plan.Candidates))

	_, err := f.apply(t, plan, core.ImportArchiveOptions{Version: "4.15.8"})
	var mismatch *core.ArchiveMismatchError
	require.ErrorAs(t, err, &mismatch)
}

// Identical bytes listed under several file IDs, the expected one among
// them: the archive IS the expected file's bytes, so it is advertised.
func TestInstallFromArchive_SharedName_IdenticalCopiesIncludingTheExpected_IsAdvertised(t *testing.T) {
	archive, size, md5sum, _ := tsmArchive(t)
	files := tsmFiles(size)
	for _, id := range []string{"500", "499"} {
		tsmFile(files, id).Size, tsmFile(files, id).MD5 = size, md5sum
	}
	f := tsmInstallFixture(t, files)

	plan := f.plan(t, archive, core.ImportArchiveOptions{ExpectedFileID: "500"})
	assert.Equal(t, core.ArchiveMatchAdvertised, plan.Match)
	require.NotNil(t, plan.MatchedFile)
	assert.Equal(t, "500", plan.MatchedFile.ID)
	assert.Equal(t, "4.15.9", plan.Mod.Version)
}

// Identical copies, none of them expected: lmm cannot tell which of them
// it is, and none is the expected file - a mismatch.
func TestInstallFromArchive_SharedName_IdenticalCopiesWithoutTheExpected_IsAMismatch(t *testing.T) {
	archive, size, md5sum, _ := tsmArchive(t)
	files := tsmFiles(size)
	for _, id := range []string{"499", "498"} {
		tsmFile(files, id).Size, tsmFile(files, id).MD5 = size, md5sum
	}
	f := tsmInstallFixture(t, files)

	plan := f.plan(t, archive, core.ImportArchiveOptions{ExpectedFileID: "500", Version: "4.15.8"})
	assert.Equal(t, core.ArchiveMatchMismatch, plan.Match)
	assert.Equal(t, []string{"499", "498"}, refIDs(plan.Candidates))
}

func TestUpdateFromArchive_SharedName_ExpectedRuledOut_OthersTie_IsAMismatch(t *testing.T) {
	archive, size, _, _ := tsmArchive(t)
	files := tsmFiles(size)
	for i := range files {
		files[i].MD5 = ""
	}
	tsmFile(files, "499").Size, tsmFile(files, "498").Size = size, size
	f := tsmUpdateFixture(t, files)

	_, err := f.svc.PlanUpdateFromArchive(context.Background(), f.game, "default", "msrc", "42", archive, core.UpdateFromArchiveOptions{})
	var need *core.ArchiveVersionRequiredError
	require.ErrorAs(t, err, &need)
	assert.Contains(t, need.Error(), "none of them is v4.15.9 (file 500), the update the source advertised")

	plan := f.plan(t, archive, core.UpdateFromArchiveOptions{Version: "4.15.8"})
	assert.Equal(t, core.ArchiveMatchMismatch, plan.Match)
	assert.Equal(t, []string{"499", "498"}, refIDs(plan.Candidates))
	assert.NotContains(t, plan.MatchNote, "may be v4.15.9")
	_, err = f.svc.ApplyUpdateFromArchive(context.Background(), f.game, plan, core.UpdateFromArchiveOptions{}, nil)
	var mismatch *core.ArchiveMismatchError
	require.ErrorAs(t, err, &mismatch)
}

func TestUpdateFromArchive_SharedName_ExpectedNamedOtherwise_IsAMismatch(t *testing.T) {
	archive, size, _, _ := tsmArchive(t)
	files := tsmFiles(size)
	for i := range files {
		files[i].MD5, files[i].Size = "", size
	}
	tsmFile(files, "500").FileName = "TradeSkillMaster-4.15.9.zip"
	f := tsmUpdateFixture(t, files)

	plan := f.plan(t, archive, core.UpdateFromArchiveOptions{Version: "4.15.8"})
	assert.Equal(t, core.ArchiveMatchMismatch, plan.Match)
	assert.Equal(t, []string{"499", "498"}, refIDs(plan.Candidates))
	_, err := f.svc.ApplyUpdateFromArchive(context.Background(), f.game, plan, core.UpdateFromArchiveOptions{}, nil)
	var mismatch *core.ArchiveMismatchError
	require.ErrorAs(t, err, &mismatch)
}

func TestUpdateFromArchive_SharedName_IdenticalCopiesIncludingTheAdvertised_IsAdvertised(t *testing.T) {
	archive, size, md5sum, _ := tsmArchive(t)
	files := tsmFiles(size)
	for _, id := range []string{"500", "499"} {
		tsmFile(files, id).Size, tsmFile(files, id).MD5 = size, md5sum
	}
	f := tsmUpdateFixture(t, files)

	plan := f.plan(t, archive, core.UpdateFromArchiveOptions{})
	assert.Equal(t, core.ArchiveMatchAdvertised, plan.Match)
	assert.Equal(t, []string{"500"}, plan.FileIDs)
}

// A cancelled plan stops reading the archive and says so.
func TestUpdateFromArchive_SharedName_CancelledWhileReading(t *testing.T) {
	archive, size, md5sum, _ := tsmArchive(t)
	files := tsmFiles(size)
	tsmFile(files, "500").Size, tsmFile(files, "500").MD5 = size, md5sum
	f := tsmUpdateFixture(t, files)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := f.svc.PlanUpdateFromArchive(ctx, f.game, "default", "msrc", "42", archive, core.UpdateFromArchiveOptions{})
	assert.ErrorIs(t, err, context.Canceled)
}
