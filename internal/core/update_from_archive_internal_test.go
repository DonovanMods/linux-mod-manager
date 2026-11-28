package core

import (
	"strings"
	"testing"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/domain"

	"github.com/stretchr/testify/assert"
)

// TestNameCandidates pins #530's name rules: exact first, then
// case-insensitive, then without the suffix a browser adds to a repeated
// download - and never a match that normalisation moved from one listed file
// to another. Several files of one name are all candidates, for the
// content to tell apart (#680).
func TestNameCandidates(t *testing.T) {
	files := []domain.DownloadableFile{
		{ID: "1", FileName: "Auctionator-339-1-g23f0261.zip"},
		{ID: "2", FileName: "Mod-1.2.zip"},
		{ID: "3", FileName: "Mod-1.2-1.zip"},
		{ID: "4", FileName: "Other-2.0.zip"},
		{ID: "5", FileName: "pack-1.0.tar.gz"},
		{ID: "6", FileName: "Dupe.zip"},
		{ID: "7", FileName: "dupe.zip"},
	}
	tests := []struct {
		name       string
		archive    string
		wantID     string
		normalized bool
	}{
		{"exact", "Mod-1.2.zip", "2", false},
		{"case-insensitive", "mod-1.2.ZIP", "2", false},
		{"browser (1) on a git-describe name", "Auctionator-339-1-g23f0261 (1).zip", "1", true},
		{"browser (2) with a space", "Mod-1.2 (2).zip", "2", true},
		{"browser (3) without a space", "Other-2.0(3).zip", "4", true},
		{"a real -1 name that is listed is not stripped", "Mod-1.2-1.zip", "3", false},
		{"-1 stripped when the raw name is not listed", "Other-2.0-1.zip", "4", true},
		{"_1 likewise", "Other-2.0_1.zip", "4", true},
		{"a suffix before a double extension", "pack-1.0 (1).tar.gz", "5", true},
		{"a stripped name that is not listed matches nothing", "Unknown (1).zip", "", false},
		{"several files of one name are all candidates", "DUPE.zip", "6,7", false},
		{"the suffix alone is never a name", "(1).zip", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, normalized := nameCandidates(files, tt.archive)
			var ids []string
			for _, f := range got {
				ids = append(ids, f.ID)
			}
			if tt.wantID == "" {
				assert.Empty(t, ids)
				return
			}
			assert.Equal(t, tt.wantID, strings.Join(ids, ","))
			assert.Equal(t, tt.normalized, normalized)
		})
	}
}

// TestIdentifyByContent pins #680's content rule over files that share a
// name: a contradiction rules a file out, one checksum match wins, a size
// match counts only when it is unique and nothing is unknown, and nothing
// left is a different build rather than ambiguous.
func TestIdentifyByContent(t *testing.T) {
	d := archiveDigest{size: 100, md5: "aa", sha1: "bb", sha256: "cc"}
	tests := []struct {
		name      string
		files     []domain.DownloadableFile
		ok        bool
		wantID    string
		wantBy    string
		ambiguous bool
	}{
		{"one md5 match", []domain.DownloadableFile{{ID: "1", MD5: "AA", Size: 100}, {ID: "2", MD5: "zz", Size: 100}}, true, "1", MatchedByChecksum, false},
		{"sha256 match", []domain.DownloadableFile{{ID: "1", SHA256: "cc"}, {ID: "2", SHA256: "dd"}}, true, "1", MatchedByChecksum, false},
		{"a checksum match with a wrong size is ruled out", []domain.DownloadableFile{{ID: "1", MD5: "aa", Size: 99}, {ID: "2", Size: 100}}, true, "2", MatchedBySize, false},
		{"one checksum right and one wrong is ruled out", []domain.DownloadableFile{{ID: "1", MD5: "aa", SHA1: "xx"}, {ID: "2", Size: 100}}, true, "2", MatchedBySize, false},
		{"checksum preferred over size", []domain.DownloadableFile{{ID: "1", Size: 100}, {ID: "2", SHA1: "bb", Size: 100}}, true, "2", MatchedByChecksum, false},
		{"two checksum matches", []domain.DownloadableFile{{ID: "1", MD5: "aa"}, {ID: "2", MD5: "aa"}}, true, "", "", true},
		{"unique size", []domain.DownloadableFile{{ID: "1", Size: 100}, {ID: "2", Size: 101}}, true, "1", MatchedBySize, false},
		{"equal sizes", []domain.DownloadableFile{{ID: "1", Size: 100}, {ID: "2", Size: 100}}, true, "", "", true},
		{"a size match beside an unknown", []domain.DownloadableFile{{ID: "1", Size: 100}, {ID: "2"}}, true, "", "", true},
		{"nothing declared", []domain.DownloadableFile{{ID: "1"}, {ID: "2"}}, true, "", "", true},
		{"one unknown left is not identified by elimination", []domain.DownloadableFile{{ID: "1", Size: 5}, {ID: "2"}}, true, "", "", true},
		{"everything contradicted is a different build", []domain.DownloadableFile{{ID: "1", Size: 5}, {ID: "2", MD5: "zz"}}, true, "", "", false},
		{"an unreadable archive is ambiguous", []domain.DownloadableFile{{ID: "1", Size: 100}, {ID: "2", Size: 5}}, false, "", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var cands []*domain.DownloadableFile
			for i := range tt.files {
				cands = append(cands, &tt.files[i])
			}
			got, by, ambiguous := identifyByContent(cands, d, tt.ok)
			assert.Equal(t, tt.ambiguous, ambiguous)
			assert.Equal(t, tt.wantBy, by)
			if tt.wantID == "" {
				assert.Nil(t, got)
				return
			}
			if assert.NotNil(t, got) {
				assert.Equal(t, tt.wantID, got.ID)
			}
		})
	}
}

// TestSameNameNote pins #680's sentences, so a frontend that shows
// MatchNote shows these words.
func TestSameNameNote(t *testing.T) {
	same := []ArchiveFileRef{{ID: "500", FileName: "TradeSkillMaster.zip", Version: "4.15.9"}, {ID: "499", FileName: "TradeSkillMaster.zip", Version: "4.15.8"}}
	expected := &same[0]
	tests := []struct {
		name    string
		c       archiveClassification
		install bool
		want    string
	}{
		{"advertised", archiveClassification{match: ArchiveMatchAdvertised, ref: &same[0], matchedBy: MatchedByChecksum, sameName: same}, true,
			"2 of the source's files are named TradeSkillMaster.zip, and this archive's checksum identifies it as v4.15.9 (file 500), the file lmm would install"},
		{"listed", archiveClassification{match: ArchiveMatchListed, ref: &same[1], matchedBy: MatchedBySize, sameName: same}, false,
			"2 of the source's files are named TradeSkillMaster.zip, and this archive's size identifies it as v4.15.8 (file 499)"},
		{"mismatch", archiveClassification{match: ArchiveMatchMismatch, ref: &same[1], matchedBy: MatchedByChecksum, sameName: same}, true,
			"TradeSkillMaster.zip is the source's v4.15.8 (file 499), identified by its checksum among 2 files named TradeSkillMaster.zip - not v4.15.9 (file 500), the file lmm would install; it may be another flavor or loader's build"},
		{"different build, expected", archiveClassification{match: ArchiveMatchMismatch, sameName: same}, false,
			"TradeSkillMaster.zip is named like 2 of the source's files, but its content matches none of them - it is not v4.15.9 (file 500), the update the source advertised, but a different build"},
		{"different build, nothing expected", archiveClassification{match: ArchiveMatchNone, sameName: same}, false,
			"TradeSkillMaster.zip is named like 2 of the source's files, but its content matches none of them, so it is a different build"},
		{"ambiguous", archiveClassification{match: ArchiveMatchAmbiguous, sameName: same}, true,
			"2 of the source's files are named TradeSkillMaster.zip, and lmm could not tell which one this is from what the source declares about them - it may be v4.15.9 (file 500), the file lmm would install"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exp := expected
			if tt.c.match == ArchiveMatchListed || tt.c.match == ArchiveMatchNone {
				exp = nil
			}
			assert.Equal(t, tt.want, sameNameNote(tt.c, "TradeSkillMaster.zip", exp, tt.install))
		})
	}
}
