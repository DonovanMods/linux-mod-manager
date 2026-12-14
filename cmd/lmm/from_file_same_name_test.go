package main

import (
	"context"
	"crypto/md5"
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

// Tests for #680 in the CLI: an archive whose name several listed files
// share (TradeSkillMaster.zip) is told apart by its content, and each
// outcome is worded honestly - never "not the file lmm would install
// (TradeSkillMaster.zip)" for an archive of exactly that name.

// sameNameArchive writes TradeSkillMaster.zip into dir and returns its path,
// size and MD5.
func sameNameArchive(t *testing.T, dir string) (string, int64, string) {
	t.Helper()
	path := filepath.Join(dir, "TradeSkillMaster.zip")
	createTestArchive(t, path, map[string]string{"TradeSkillMaster.lua": "tsm"})
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	sum := md5.Sum(data)
	return path, int64(len(data)), hex.EncodeToString(sum[:])
}

// sameNameFiles is two releases named TradeSkillMaster.zip; the archive's
// content is neither until a test says otherwise.
func sameNameFiles(size int64) []domain.DownloadableFile {
	return []domain.DownloadableFile{
		{ID: "tsm-9", FileName: "TradeSkillMaster.zip", Version: "4.15.9", Category: "MAIN", IsPrimary: true, Size: size + 1},
		{ID: "tsm-8", FileName: "TradeSkillMaster.zip", Version: "4.15.8", Category: "MAIN", Size: size + 2},
	}
}

func setupSameNameInstall(t *testing.T, files func(size int64, md5sum string) []domain.DownloadableFile) (*core.Service, *domain.Game) {
	t.Helper()
	svc, game, src, dir := setupInstallFromFileTest(t)
	archive, size, md5sum := sameNameArchive(t, dir)
	src.AddMod(&domain.Mod{ID: "mod1", SourceID: "test-src", Name: "TradeSkillMaster", Version: "4.15.9", GameID: "g1"}, files(size, md5sum))
	installFromFile = archive
	oldFileID, oldVersion := installFileID, installVersion
	t.Cleanup(func() { installFileID, installVersion = oldFileID, oldVersion })
	installFileID, installVersion = "tsm-9", ""
	return svc, game
}

func TestDoInstall_FromFile_SameName_ChecksumIdentifiesTheExpectedFile(t *testing.T) {
	svc, game := setupSameNameInstall(t, func(size int64, md5sum string) []domain.DownloadableFile {
		files := sameNameFiles(size)
		files[0].Size, files[0].MD5 = size, md5sum
		return files
	})

	out := captureStdout(t, func() error { return doInstall(context.Background(), svc, game, nil) })
	assert.Contains(t, out, "2 of the source's files are named TradeSkillMaster.zip, and this archive's checksum identifies it as v4.15.9 (file tsm-9), the file lmm would install")
	assert.Contains(t, out, "✓ Installed: TradeSkillMaster 4.15.9")
}

func TestDoInstall_FromFile_SameName_AnotherFileIsAMismatchNamingBothVersions(t *testing.T) {
	svc, game := setupSameNameInstall(t, func(size int64, md5sum string) []domain.DownloadableFile {
		files := sameNameFiles(size)
		files[1].Size, files[1].MD5 = size, md5sum
		return files
	})

	var err error
	stderr, _ := captureStderrErr(t, func() error {
		captureStdout(t, func() error { err = doInstall(context.Background(), svc, game, nil); return nil })
		return nil
	})
	var mismatch *core.ArchiveMismatchError
	require.ErrorAs(t, err, &mismatch)
	assert.Contains(t, stderr, "Warning: TradeSkillMaster.zip is the source's v4.15.8 (file tsm-8), identified by its checksum among 2 files named TradeSkillMaster.zip - not v4.15.9 (file tsm-9), the file lmm would install")
	assert.NotContains(t, stderr, "(TradeSkillMaster.zip)")
}

func TestDoInstall_FromFile_SameName_Ambiguous(t *testing.T) {
	svc, game := setupSameNameInstall(t, func(size int64, _ string) []domain.DownloadableFile {
		files := sameNameFiles(size)
		files[0].Size, files[1].Size = size, size
		return files
	})

	var err error
	captureStdout(t, func() error { err = doInstall(context.Background(), svc, game, nil); return nil })
	var need *core.ArchiveVersionRequiredError
	require.ErrorAs(t, err, &need)
	assert.Contains(t, err.Error(), "2 of the source's files are named TradeSkillMaster.zip, and lmm could not tell which one this is")
	assert.Contains(t, err.Error(), "give it with --version")

	installVersion = "4.15.9"
	stderr, _ := captureStderrErr(t, func() error {
		captureStdout(t, func() error { err = doInstall(context.Background(), svc, game, nil); return nil })
		return nil
	})
	require.NoError(t, err, "ambiguous is not a mismatch: no --accept-mismatch needed")
	assert.Contains(t, stderr, "Warning: 2 of the source's files are named TradeSkillMaster.zip, and lmm could not tell which one this is from what the source declares about them - it may be v4.15.9 (file tsm-9), the file lmm would install; no file ID is recorded, so future update checks compare versions only\n")
	assert.NotContains(t, stderr, "not the file lmm would install")
	assert.Equal(t, 1, strings.Count(stderr, "no file ID is recorded"), "said once, not again as a second warning: %s", stderr)
}

func TestDoInstall_FromFile_SameName_ContentMatchesNone(t *testing.T) {
	svc, game := setupSameNameInstall(t, func(size int64, _ string) []domain.DownloadableFile { return sameNameFiles(size) })
	installVersion = "5.0-beta"

	var err error
	stderr, _ := captureStderrErr(t, func() error {
		captureStdout(t, func() error { err = doInstall(context.Background(), svc, game, nil); return nil })
		return nil
	})
	var mismatch *core.ArchiveMismatchError
	require.ErrorAs(t, err, &mismatch)
	assert.Contains(t, stderr, "Warning: TradeSkillMaster.zip is named like 2 of the source's files, but its content matches none of them - it is not v4.15.9 (file tsm-9), the file lmm would install, but a different build")
}

func setupSameNameUpdate(t *testing.T, files func(size int64, md5sum string) []domain.DownloadableFile) (*core.Service, *domain.Game) {
	t.Helper()
	svc, game, src := setupDoUpdateTest(t)
	seedInstalledForUpdate(t, svc, game, "test-src", "mod1", "TradeSkillMaster", "4.15.6", []string{"old-1"}, map[string][]byte{"tsm-old.lua": []byte("old")})
	dir := t.TempDir()
	archive, size, md5sum := sameNameArchive(t, dir)
	src.AddMod(&domain.Mod{ID: "mod1", SourceID: "test-src", Name: "TradeSkillMaster", Version: "4.15.9", GameID: "g1"}, files(size, md5sum))
	src.replacements["mod1"] = map[string]string{"old-1": "tsm-9"}

	oldFrom, oldVersion, oldAccept, oldDry := updateFromFile, updateVersion, updateAcceptMismatch, updateDryRun
	t.Cleanup(func() {
		updateFromFile, updateVersion, updateAcceptMismatch, updateDryRun = oldFrom, oldVersion, oldAccept, oldDry
	})
	updateFromFile, updateVersion, updateAcceptMismatch, updateDryRun = archive, "", false, true
	return svc, game
}

func TestDoUpdate_FromFile_SameName_ChecksumIdentifiesTheAdvertisedFile(t *testing.T) {
	svc, game := setupSameNameUpdate(t, func(size int64, md5sum string) []domain.DownloadableFile {
		files := sameNameFiles(size)
		files[0].Size, files[0].MD5 = size, md5sum
		return files
	})

	out := captureStdout(t, func() error { return doUpdate(context.Background(), svc, game, []string{"mod1"}) })
	assert.Contains(t, out, "Updating TradeSkillMaster 4.15.6 → 4.15.9 from TradeSkillMaster.zip")
	assert.Contains(t, out, "2 of the source's files are named TradeSkillMaster.zip, and this archive's checksum identifies it as v4.15.9 (file tsm-9), the update the source advertised")
}

func TestDoUpdate_FromFile_SameName_Ambiguous(t *testing.T) {
	svc, game := setupSameNameUpdate(t, func(size int64, _ string) []domain.DownloadableFile {
		files := sameNameFiles(size)
		files[0].Size, files[1].Size = 0, 0
		return files
	})

	err := doUpdate(context.Background(), svc, game, []string{"mod1"})
	var need *core.ArchiveVersionRequiredError
	require.ErrorAs(t, err, &need)
	assert.Contains(t, err.Error(), "lmm could not tell which one this is")

	updateVersion = "4.15.9"
	var out string
	stderr := captureStderr(t, func() {
		out = captureStdout(t, func() error { return doUpdate(context.Background(), svc, game, []string{"mod1"}) })
	})
	assert.Contains(t, out, "Updating TradeSkillMaster 4.15.6 → 4.15.9 from TradeSkillMaster.zip")
	assert.Contains(t, stderr, "Warning: 2 of the source's files are named TradeSkillMaster.zip, and lmm could not tell which one this is from what the source declares about them - it may be v4.15.9 (file tsm-9), the update the source advertised")
	assert.Equal(t, 1, strings.Count(stderr, "no file ID is recorded"), "said once, not again as a second warning: %s", stderr)
}

// #680 review: the expected release ruled out by its size, two others
// tying - one of those, not the file lmm would install: the mismatch gate.
func TestDoInstall_FromFile_SameName_ExpectedRuledOutIsAMismatch(t *testing.T) {
	svc, game := setupSameNameInstall(t, func(size int64, _ string) []domain.DownloadableFile {
		files := sameNameFiles(size)
		files = append(files, domain.DownloadableFile{ID: "tsm-7", FileName: "TradeSkillMaster.zip", Version: "4.15.7", Category: "MAIN", Size: size})
		files[1].Size = size
		return files
	})
	installVersion = "4.15.8"

	var err error
	stderr, _ := captureStderrErr(t, func() error {
		captureStdout(t, func() error { err = doInstall(context.Background(), svc, game, nil); return nil })
		return nil
	})
	var mismatch *core.ArchiveMismatchError
	require.ErrorAs(t, err, &mismatch)
	assert.Contains(t, stderr, "Warning: TradeSkillMaster.zip is one of 2 of the source's files named TradeSkillMaster.zip that its content cannot tell apart, and none of them is v4.15.9 (file tsm-9), the file lmm would install")
	assert.NotContains(t, stderr, "it may be v4.15.9")
}

// #680: the version-required refusal of a name several files share carries
// them and the reason on --json's envelope.
func TestReportError_JSON_ArchiveVersionRequiredError_SameName(t *testing.T) {
	withJSONOutput(t)
	err := &core.ArchiveVersionRequiredError{ArchiveName: "TradeSkillMaster.zip", SourceID: "curseforge", ModID: "4000",
		SameName: []core.ArchiveFileRef{{ID: "5001", FileName: "TradeSkillMaster.zip", Version: "4.15.9"}, {ID: "5000", FileName: "TradeSkillMaster.zip", Version: "4.15.8"}},
		Note:     "2 of the source's files are named TradeSkillMaster.zip, and lmm could not tell which one this is from what the source declares about them"}
	out := captureStdout(t, func() error { reportError(err); return nil })
	assert.Equal(t, "{\n"+
		"  \"error\": \"cannot tell which version TradeSkillMaster.zip is: 2 of the source's files are named TradeSkillMaster.zip, and lmm could not tell which one this is from what the source declares about them; its name carries no version - give it with --version\",\n"+
		"  \"details\": {\n"+
		"    \"archive_name\": \"TradeSkillMaster.zip\",\n"+
		"    \"source_id\": \"curseforge\",\n"+
		"    \"mod_id\": \"4000\",\n"+
		"    \"version_required\": true,\n"+
		"    \"same_name\": [\n"+
		"      {\n"+
		"        \"id\": \"5001\",\n"+
		"        \"file_name\": \"TradeSkillMaster.zip\",\n"+
		"        \"version\": \"4.15.9\"\n"+
		"      },\n"+
		"      {\n"+
		"        \"id\": \"5000\",\n"+
		"        \"file_name\": \"TradeSkillMaster.zip\",\n"+
		"        \"version\": \"4.15.8\"\n"+
		"      }\n"+
		"    ],\n"+
		"    \"note\": \"2 of the source's files are named TradeSkillMaster.zip, and lmm could not tell which one this is from what the source declares about them\"\n"+
		"  }\n"+
		"}\n", out)
}

// #680: a mismatch the content identified carries the same-named files and
// how it was told on --json's envelope.
func TestReportError_JSON_ArchiveMismatchError_SameName(t *testing.T) {
	withJSONOutput(t)
	same := []core.ArchiveFileRef{{ID: "5001", FileName: "TradeSkillMaster.zip", Version: "4.15.9"}, {ID: "5000", FileName: "TradeSkillMaster.zip", Version: "4.15.8"}}
	err := &core.ArchiveMismatchError{ArchiveName: "TradeSkillMaster.zip", Advertised: same[0], Matched: &same[1], Install: true,
		SameName: same, MatchedBy: core.MatchedByChecksum}
	out := captureStdout(t, func() error { reportError(err); return nil })
	assert.Contains(t, out, "\"error\": \"TradeSkillMaster.zip is the source's v4.15.8 (file 5000), identified by its checksum among 2 files named TradeSkillMaster.zip - not v4.15.9 (file 5001), the file lmm would install; it may be another flavor or loader's build; install from it anyway with --accept-mismatch\"")
	assert.Contains(t, out, "\"same_name\": [")
	assert.Contains(t, out, "\"matched_by\": \"checksum\"")
}
