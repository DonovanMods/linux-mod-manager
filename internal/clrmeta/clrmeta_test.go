package clrmeta

import (
	"bytes"
	"encoding/binary"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/DonovanMods/linux-mod-manager/v2/internal/clrmeta/clrmetatest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func attributeStrings(t *testing.T, data []byte, namespace, name string) ([]string, error) {
	t.Helper()
	return AttributeStrings(bytes.NewReader(data), int64(len(data)), namespace, name)
}

// #689 review A3, the reviewer's case: a plugin's DLL carries "BepInEx" and
// a dependency's GUID as strings too. Only the [BepInPlugin] attribute's
// GUID is the plugin's.
func TestAttributeStrings_ThePluginsOwnGUID(t *testing.T) {
	dll := clrmetatest.PE(t, clrmetatest.Metadata([]clrmetatest.Attr{clrmetatest.Dependency("com.other.lib"), clrmetatest.Plugin("com.me.mine")}, "BepInEx", "com.other.lib"))

	got, err := attributeStrings(t, dll, "BepInEx", "BepInPlugin")
	require.NoError(t, err)
	assert.Equal(t, []string{"com.me.mine"}, got)

	got, err = attributeStrings(t, dll, "BepInEx", "BepInDependency")
	require.NoError(t, err)
	assert.Equal(t, []string{"com.other.lib"}, got)

	got, err = attributeStrings(t, dll, "Other", "BepInPlugin")
	require.NoError(t, err)
	assert.Empty(t, got, "the namespace counts")
}

func TestAttributeStrings_OnlyAStringFirstArgument(t *testing.T) {
	dll := clrmetatest.PE(t, clrmetatest.Metadata([]clrmetatest.Attr{
		{Namespace: "BepInEx", Name: "BepInPlugin", Sig: clrmetatest.CtorSig(clrmetatest.ElemI4), Value: []byte{0x01, 0x00, 7, 0, 0, 0, 0, 0}},
		{Namespace: "BepInEx", Name: "BepInPlugin", Sig: clrmetatest.CtorSig(clrmetatest.ElemString), Value: clrmetatest.StringArgs(nil)},
		{Namespace: "BepInEx", Name: "BepInPlugin", Sig: clrmetatest.CtorSig(clrmetatest.ElemString), Value: []byte{0x02, 0x00, 1, 'x', 0, 0}},
		{Namespace: "BepInEx", Name: "BepInPlugin", Sig: clrmetatest.CtorSig(clrmetatest.ElemString), Value: clrmetatest.StringArgs(clrmetatest.Ptr("bad\xff"))},
		clrmetatest.Plugin("ok"),
	}))
	got, err := attributeStrings(t, dll, "BepInEx", "BepInPlugin")
	require.NoError(t, err)
	assert.Equal(t, []string{"ok"}, got, "an int argument, a null string, a bad prolog and invalid UTF-8 are skipped")
}

func TestAttributeStrings_ANativeDLLIsNoAssembly(t *testing.T) {
	_, err := attributeStrings(t, clrmetatest.PE(t, nil), "BepInEx", "BepInPlugin")
	assert.ErrorIs(t, err, ErrNotAssembly)
	_, err = attributeStrings(t, []byte("not a PE file at all"), "BepInEx", "BepInPlugin")
	assert.Error(t, err)
}

func TestAttributeStrings_RefusesWhatRunsPastItsData(t *testing.T) {
	md := clrmetatest.Metadata([]clrmetatest.Attr{clrmetatest.Plugin("com.me.mine")})
	t.Run("truncated", func(t *testing.T) {
		dll := clrmetatest.PE(t, md)
		for _, n := range []int{len(dll) - 1, len(dll) - len(md)/2, 0x210} {
			_, err := attributeStrings(t, dll[:n], "BepInEx", "BepInPlugin")
			assert.Error(t, err, "cut at %d", n)
		}
	})
	t.Run("a row count past the stream", func(t *testing.T) {
		bad := bytes.Clone(md)
		// The tables stream is first; its CustomAttribute count is its
		// fifth row count.
		tablesAt := int(binary.LittleEndian.Uint32(bad[16+12+4:]))
		binary.LittleEndian.PutUint32(bad[tablesAt+24+4*4:], 0xFFFFFFFF)
		_, err := attributeStrings(t, clrmetatest.PE(t, bad), "BepInEx", "BepInPlugin")
		assert.Error(t, err)
	})
	t.Run("metadata larger than the cap", func(t *testing.T) {
		dll := clrmetatest.PE(t, md)
		binary.LittleEndian.PutUint32(dll[0x200+12:], MaxMetadataSize+1)
		_, err := attributeStrings(t, dll, "BepInEx", "BepInPlugin")
		assert.Error(t, err)
	})
}

// The reader's promise on hostile input (package comment): an error, never
// a panic, and only valid strings. Run it for a minute with
//
//	go test ./internal/clrmeta -run '^$' -fuzz FuzzAttributeStrings -fuzztime 60s
//
// Plain `go test` runs the seeds.
func FuzzAttributeStrings(f *testing.F) {
	f.Add(clrmetatest.PE(f, clrmetatest.Metadata([]clrmetatest.Attr{clrmetatest.Plugin("com.me.mine"), clrmetatest.Dependency("com.other.lib")}, "BepInEx")))
	f.Add(clrmetatest.PE(f, clrmetatest.Metadata(nil)))
	f.Add(clrmetatest.PE(f, nil))
	f.Add(clrmetatest.Metadata([]clrmetatest.Attr{clrmetatest.Plugin("x")}))
	f.Add([]byte("MZ"))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		got, err := AttributeStrings(bytes.NewReader(data), int64(len(data)), "BepInEx", "BepInPlugin")
		if err != nil {
			if got != nil {
				t.Fatal("a refused assembly returned strings")
			}
			return
		}
		if len(got) > maxStrings {
			t.Fatalf("%d strings came back", len(got))
		}
		for _, s := range got {
			if !utf8.ValidString(s) || len(s) > maxStringLen {
				t.Fatalf("an invalid string came back: %q", s)
			}
		}
	})
}

// TestImportsOnlyTheStandardLibrary is the leaf rule (package comment).
func TestImportsOnlyTheStandardLibrary(t *testing.T) {
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	fset := token.NewFileSet()
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		require.NoError(t, err)
		for _, imp := range file.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			require.NoError(t, err)
			if first, _, _ := strings.Cut(path, "/"); strings.Contains(first, ".") {
				t.Errorf("%s imports %s: internal/clrmeta imports only the standard library", name, path)
			}
		}
	}
}
