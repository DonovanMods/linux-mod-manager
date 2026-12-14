// Package clrmeta reads one thing from a .NET assembly's CLI metadata
// (ECMA-335 Partition II): the string a custom attribute was given as its
// first constructor argument (#689 review A3). A BepInEx plugin declares
// its identity as [BepInPlugin("com.author.plugin", name, version)], and
// BepInEx names the plugin's configuration file after that GUID - so the
// attribute, read properly, says which config a plugin's DLL owns, where a
// search of the DLL's bytes for a name cannot tell the plugin's own GUID
// from a dependency's, or from the loader's own name.
//
// It is a leaf: the standard library alone (debug/pe for the PE headers,
// its own reader for the metadata tables), no I/O beyond the io.ReaderAt it
// is given. The input is a stranger's file, so every offset, length and
// row count is checked against the data before it is used; a malformed
// assembly is an error, never a panic, and nothing is allocated past
// MaxMetadataSize. FuzzAttributeStrings holds it to that.
//
// Only what the attribute lookup needs is read: the tables up to and
// including CustomAttribute (0x0C), whose row sizes fix where that table
// starts, and the #Strings and #Blob heaps. An attribute's type is matched
// through its constructor's MemberRef to a TypeRef or TypeDef by namespace
// and name, and its constructor's signature must take a string first.
package clrmeta

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"unicode/utf8"
)

// MaxMetadataSize caps the metadata an assembly may declare: far past any
// plugin's (a large game assembly's is a few MiB), and the most this
// package ever reads into memory.
const MaxMetadataSize = 64 << 20

// maxStrings caps how many strings AttributeStrings returns.
const maxStrings = 1024

// maxStringLen caps one returned string, in bytes.
const maxStringLen = 4096

// ErrNotAssembly is returned for a PE file with no CLI header: a native
// DLL, which carries no attributes.
var ErrNotAssembly = errors.New("not a .NET assembly")

// Table numbers (ECMA-335 II.22).
const (
	tModule                 = 0x00
	tTypeRef                = 0x01
	tTypeDef                = 0x02
	tFieldPtr               = 0x03
	tField                  = 0x04
	tMethodPtr              = 0x05
	tMethodDef              = 0x06
	tParamPtr               = 0x07
	tParam                  = 0x08
	tInterfaceImpl          = 0x09
	tMemberRef              = 0x0A
	tConstant               = 0x0B
	tCustomAttribute        = 0x0C
	tDeclSecurity           = 0x0E
	tStandAloneSig          = 0x11
	tEvent                  = 0x14
	tProperty               = 0x17
	tModuleRef              = 0x1A
	tTypeSpec               = 0x1B
	tAssembly               = 0x20
	tAssemblyRef            = 0x23
	tFile                   = 0x26
	tExportedType           = 0x27
	tManifestResource       = 0x28
	tGenericParam           = 0x2A
	tMethodSpec             = 0x2B
	tGenericParamConstraint = 0x2C
)

// none is a coded index's unused tag.
const none = -1

// Coded index kinds (ECMA-335 II.24.2.6): the tables each tag names.
var (
	typeDefOrRef        = []int{tTypeDef, tTypeRef, tTypeSpec}
	resolutionScope     = []int{tModule, tModuleRef, tAssemblyRef, tTypeRef}
	hasConstant         = []int{tField, tParam, tProperty}
	customAttributeType = []int{none, none, tMethodDef, tMemberRef, none}
	memberRefParent     = []int{tTypeDef, tTypeRef, tModuleRef, tMethodDef, tTypeSpec}
	hasCustomAttribute  = []int{tMethodDef, tField, tTypeRef, tTypeDef, tParam, tInterfaceImpl, tMemberRef,
		tModule, tDeclSecurity, tProperty, tEvent, tStandAloneSig, tModuleRef, tTypeSpec, tAssembly,
		tAssemblyRef, tFile, tExportedType, tManifestResource, tGenericParam, tGenericParamConstraint, tMethodSpec}
)

// AttributeStrings returns the first constructor argument of every custom
// attribute in the assembly r (size bytes) whose type is namespace.name and
// whose constructor takes a string first, in table order - a null string is
// skipped. A PE file that is not an assembly is ErrNotAssembly; anything
// malformed is another error.
func AttributeStrings(r io.ReaderAt, size int64, namespace, name string) ([]string, error) {
	md, err := readMetadata(r, size)
	if err != nil {
		return nil, err
	}
	return md.attributeStrings(namespace, name)
}

// readMetadata finds and reads the assembly's metadata.
func readMetadata(r io.ReaderAt, size int64) (*metadata, error) {
	f, err := pe.NewFile(io.NewSectionReader(r, 0, size))
	if err != nil {
		return nil, fmt.Errorf("reading the PE headers: %w", err)
	}
	defer func() { _ = f.Close() }()
	var dirs []pe.DataDirectory
	switch oh := f.OptionalHeader.(type) {
	case *pe.OptionalHeader32:
		dirs = oh.DataDirectory[:min(int(oh.NumberOfRvaAndSizes), len(oh.DataDirectory))]
	case *pe.OptionalHeader64:
		dirs = oh.DataDirectory[:min(int(oh.NumberOfRvaAndSizes), len(oh.DataDirectory))]
	default:
		return nil, ErrNotAssembly
	}
	const comDescriptor = 14
	if len(dirs) <= comDescriptor || dirs[comDescriptor].VirtualAddress == 0 || dirs[comDescriptor].Size < 16 {
		return nil, ErrNotAssembly
	}
	cli, err := readRVA(f, r, size, dirs[comDescriptor].VirtualAddress, 16)
	if err != nil {
		return nil, fmt.Errorf("reading the CLI header: %w", err)
	}
	mdRVA, mdSize := binary.LittleEndian.Uint32(cli[8:]), binary.LittleEndian.Uint32(cli[12:])
	if mdRVA == 0 || mdSize == 0 || mdSize > MaxMetadataSize || int64(mdSize) > size {
		return nil, fmt.Errorf("the CLI header names metadata of %d bytes", mdSize)
	}
	data, err := readRVA(f, r, size, mdRVA, mdSize)
	if err != nil {
		return nil, fmt.Errorf("reading the metadata: %w", err)
	}
	return parseMetadata(data)
}

// readRVA reads n bytes at the relative virtual address rva, which must lie
// within one section's raw data.
func readRVA(f *pe.File, r io.ReaderAt, size int64, rva, n uint32) ([]byte, error) {
	for _, s := range f.Sections {
		va, raw := uint64(s.VirtualAddress), uint64(s.Size)
		if uint64(rva) < va || uint64(rva)-va >= raw {
			continue
		}
		off := uint64(s.Offset) + uint64(rva) - va
		if uint64(rva)-va+uint64(n) > raw || off+uint64(n) > uint64(size) {
			return nil, errors.New("it runs past its section")
		}
		buf := make([]byte, n)
		if _, err := r.ReadAt(buf, int64(off)); err != nil {
			return nil, err
		}
		return buf, nil
	}
	return nil, errors.New("no section holds it")
}

// metadata is a parsed metadata root: the heaps and tables
// attributeStrings reads.
type metadata struct {
	strings, blob []byte
	tables        []byte
	rows          [64]uint32
	// offsets and rowSize are each table's start in tables and its row
	// size, for the tables up to CustomAttribute.
	offsets, rowSize [tCustomAttribute + 1]uint64
	strIdx, blobIdx  int
	// coded index widths.
	typeDefOrRefW, memberRefParentW, customAttributeTypeW, hasCustomAttributeW int
}

// parseMetadata parses the metadata root (ECMA-335 II.24.2.1) in data.
func parseMetadata(data []byte) (*metadata, error) {
	if len(data) < 20 || binary.LittleEndian.Uint32(data) != 0x424A5342 {
		return nil, errors.New("no metadata signature")
	}
	verLen := binary.LittleEndian.Uint32(data[12:])
	if verLen > 255 || 16+uint64(verLen)+4 > uint64(len(data)) {
		return nil, errors.New("a bad metadata version length")
	}
	p := 16 + int(verLen)
	nStreams := int(binary.LittleEndian.Uint16(data[p+2:]))
	p += 4
	md := &metadata{}
	var tables []byte
	for range nStreams {
		if p+8 > len(data) {
			return nil, errors.New("a stream header runs past the metadata")
		}
		off, sz := binary.LittleEndian.Uint32(data[p:]), binary.LittleEndian.Uint32(data[p+4:])
		p += 8
		end := bytes.IndexByte(data[p:min(p+32, len(data))], 0)
		if end < 0 {
			return nil, errors.New("a stream name is not terminated")
		}
		streamName := string(data[p : p+end])
		p += (end + 4) &^ 3
		if uint64(off)+uint64(sz) > uint64(len(data)) {
			return nil, fmt.Errorf("stream %q runs past the metadata", streamName)
		}
		body := data[off : off+sz]
		switch streamName {
		case "#~", "#-":
			tables = body
		case "#Strings":
			md.strings = body
		case "#Blob":
			md.blob = body
		}
	}
	if tables == nil {
		return nil, errors.New("no tables stream")
	}
	if err := md.parseTables(tables); err != nil {
		return nil, err
	}
	return md, nil
}

// parseTables reads the tables stream's header (ECMA-335 II.24.2.6) and
// lays out the tables up to CustomAttribute.
func (md *metadata) parseTables(t []byte) error {
	if len(t) < 24 {
		return errors.New("the tables stream is too short")
	}
	heapSizes := t[6]
	valid := binary.LittleEndian.Uint64(t[8:])
	p := 24
	for i := range 64 {
		if valid&(1<<i) == 0 {
			continue
		}
		if p+4 > len(t) {
			return errors.New("the row counts run past the tables stream")
		}
		md.rows[i] = binary.LittleEndian.Uint32(t[p:])
		p += 4
	}
	if heapSizes&0x40 != 0 {
		p += 4 // extra data some writers add after the row counts
	}
	if p > len(t) {
		return errors.New("the tables stream ends in its header")
	}
	md.tables = t[p:]
	md.strIdx, md.blobIdx = 2, 2
	guidIdx := 2
	if heapSizes&0x01 != 0 {
		md.strIdx = 4
	}
	if heapSizes&0x02 != 0 {
		guidIdx = 4
	}
	if heapSizes&0x04 != 0 {
		md.blobIdx = 4
	}
	md.typeDefOrRefW = md.coded(typeDefOrRef)
	md.memberRefParentW = md.coded(memberRefParent)
	md.customAttributeTypeW = md.coded(customAttributeType)
	md.hasCustomAttributeW = md.coded(hasCustomAttribute)
	s, b, g := md.strIdx, md.blobIdx, guidIdx
	sizes := [tCustomAttribute + 1]int{
		tModule:          2 + s + 3*g,
		tTypeRef:         md.coded(resolutionScope) + 2*s,
		tTypeDef:         4 + 2*s + md.typeDefOrRefW + md.simple(tField) + md.simple(tMethodDef),
		tFieldPtr:        md.simple(tField),
		tField:           2 + s + b,
		tMethodPtr:       md.simple(tMethodDef),
		tMethodDef:       8 + s + b + md.simple(tParam),
		tParamPtr:        md.simple(tParam),
		tParam:           4 + s,
		tInterfaceImpl:   md.simple(tTypeDef) + md.typeDefOrRefW,
		tMemberRef:       md.memberRefParentW + s + b,
		tConstant:        2 + md.coded(hasConstant) + b,
		tCustomAttribute: md.hasCustomAttributeW + md.customAttributeTypeW + b,
	}
	var off uint64
	for i, sz := range sizes {
		md.offsets[i], md.rowSize[i] = off, uint64(sz)
		off += uint64(md.rows[i]) * uint64(sz)
		if off > uint64(len(md.tables)) {
			return fmt.Errorf("table 0x%02x runs past the tables stream", i)
		}
	}
	return nil
}

// simple is the width of an index into table t.
func (md *metadata) simple(t int) int {
	if md.rows[t] < 1<<16 {
		return 2
	}
	return 4
}

// coded is the width of a coded index over tables.
func (md *metadata) coded(tables []int) int {
	tagBits := bits.Len(uint(len(tables) - 1))
	var most uint32
	for _, t := range tables {
		if t != none {
			most = max(most, md.rows[t])
		}
	}
	if most < 1<<(16-tagBits) {
		return 2
	}
	return 4
}

// row returns row i (1-based) of table t, or nil when there is none.
func (md *metadata) row(t int, i uint32) []byte {
	if i == 0 || i > md.rows[t] {
		return nil
	}
	start := md.offsets[t] + uint64(i-1)*md.rowSize[t]
	return md.tables[start : start+md.rowSize[t]]
}

// index reads a width-byte index at b[*p], advancing *p.
func index(b []byte, p *int, width int) uint32 {
	var v uint32
	if width == 2 {
		v = uint32(binary.LittleEndian.Uint16(b[*p:]))
	} else {
		v = binary.LittleEndian.Uint32(b[*p:])
	}
	*p += width
	return v
}

// str is the #Strings heap's string at i, "" when i is out of range or the
// string is not terminated.
func (md *metadata) str(i uint32) string {
	if uint64(i) >= uint64(len(md.strings)) {
		return ""
	}
	rest := md.strings[i:]
	end := bytes.IndexByte(rest[:min(len(rest), maxStringLen+1)], 0)
	if end < 0 {
		return ""
	}
	return string(rest[:end])
}

// blobAt is the #Blob heap's blob at i, nil when it is malformed.
func (md *metadata) blobAt(i uint32) []byte {
	if uint64(i) >= uint64(len(md.blob)) {
		return nil
	}
	n, used, ok := compressed(md.blob[i:])
	if !ok || uint64(i)+uint64(used)+uint64(n) > uint64(len(md.blob)) {
		return nil
	}
	start := int(i) + used
	return md.blob[start : start+int(n)]
}

// compressed decodes an ECMA-335 II.23.2 compressed unsigned integer.
func compressed(b []byte) (v uint32, used int, ok bool) {
	switch {
	case len(b) >= 1 && b[0]&0x80 == 0:
		return uint32(b[0]), 1, true
	case len(b) >= 2 && b[0]&0xC0 == 0x80:
		return uint32(b[0]&0x3F)<<8 | uint32(b[1]), 2, true
	case len(b) >= 4 && b[0]&0xE0 == 0xC0:
		return uint32(b[0]&0x1F)<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3]), 4, true
	}
	return 0, 0, false
}

// attributeStrings walks the CustomAttribute table.
func (md *metadata) attributeStrings(namespace, name string) ([]string, error) {
	out := []string{}
	for i := uint32(1); i <= md.rows[tCustomAttribute]; i++ {
		row := md.row(tCustomAttribute, i)
		p := md.hasCustomAttributeW
		typ := index(row, &p, md.customAttributeTypeW)
		value := index(row, &p, md.blobIdx)
		if typ&7 != 3 { // only a MemberRef constructor: an attribute from another assembly
			continue
		}
		sig, ok := md.memberRefOf(typ>>3, namespace, name)
		if !ok || !takesStringFirst(sig) {
			continue
		}
		s, ok := firstStringArg(md.blobAt(value))
		if !ok {
			continue
		}
		out = append(out, s)
		if len(out) == maxStrings {
			break
		}
	}
	return out, nil
}

// memberRefOf reports whether MemberRef i is a constructor (.ctor) of the
// type namespace.name, a TypeRef or TypeDef, with its signature.
func (md *metadata) memberRefOf(i uint32, namespace, name string) (sig []byte, ok bool) {
	row := md.row(tMemberRef, i)
	if row == nil {
		return nil, false
	}
	p := 0
	class := index(row, &p, md.memberRefParentW)
	memberName := index(row, &p, md.strIdx)
	sigIdx := index(row, &p, md.blobIdx)
	if md.str(memberName) != ".ctor" {
		return nil, false
	}
	var typeRow []byte
	q := 0
	switch class & 7 {
	case 0: // TypeDef: Flags, TypeName, TypeNamespace
		typeRow, q = md.row(tTypeDef, class>>3), 4
	case 1: // TypeRef: ResolutionScope, TypeName, TypeNamespace
		typeRow, q = md.row(tTypeRef, class>>3), md.coded(resolutionScope)
	}
	if typeRow == nil {
		return nil, false
	}
	typeName := md.str(index(typeRow, &q, md.strIdx))
	typeNamespace := md.str(index(typeRow, &q, md.strIdx))
	if typeName != name || typeNamespace != namespace {
		return nil, false
	}
	return md.blobAt(sigIdx), true
}

// takesStringFirst reports whether a MethodRefSig (II.23.2.2) is an
// instance method returning void whose first parameter is a string.
func takesStringFirst(sig []byte) bool {
	const hasThis, generic, elementVoid, elementString = 0x20, 0x10, 0x01, 0x0E
	if len(sig) < 1 || sig[0]&hasThis == 0 || sig[0]&generic != 0 {
		return false
	}
	n, used, ok := compressed(sig[1:])
	if !ok || n == 0 || 1+used+2 > len(sig) {
		return false
	}
	return sig[1+used] == elementVoid && sig[1+used+1] == elementString
}

// firstStringArg reads a custom attribute value blob's (II.23.3) prolog and
// its first fixed argument as a SerString. A null string is not ok.
func firstStringArg(b []byte) (string, bool) {
	if len(b) < 3 || binary.LittleEndian.Uint16(b) != 0x0001 || b[2] == 0xFF {
		return "", false
	}
	n, used, ok := compressed(b[2:])
	if !ok || n > maxStringLen || 2+used+int(n) > len(b) {
		return "", false
	}
	s := b[2+used : 2+used+int(n)]
	if !utf8.Valid(s) {
		return "", false
	}
	return string(s), true
}
