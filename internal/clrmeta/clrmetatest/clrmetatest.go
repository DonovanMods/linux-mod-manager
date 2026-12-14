// Package clrmetatest builds synthetic .NET assemblies for tests: a PE32
// file with a CLI header and metadata holding a plugin class and the
// custom attributes a test asks for, in the layout internal/clrmeta reads.
// No real assembly is in the repository; every test makes its own with
// this package. It is the standard library only, and test code alone
// imports it.
package clrmetatest

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"testing"
)

// Table numbers (ECMA-335 II.22) of the tables Metadata writes.
const (
	tModule          = 0x00
	tTypeRef         = 0x01
	tTypeDef         = 0x02
	tMemberRef       = 0x0A
	tCustomAttribute = 0x0C
)

// Attr is one custom attribute a test assembly carries: its type, its
// constructor's signature blob, and its value blob.
type Attr struct {
	Namespace, Name string
	Sig, Value      []byte
}

// ctorSig is the signature of an instance constructor taking params (each
// an ELEMENT_TYPE byte).
func CtorSig(params ...byte) []byte {
	return append([]byte{0x20, byte(len(params)), 0x01}, params...)
}

// ElemString and ElemI4 are the ELEMENT_TYPE bytes of a string and an
// int32 parameter.
const ElemString, ElemI4 = 0x0E, 0x08

// StringArgs is a custom attribute value blob of string fixed arguments
// (a nil pointer is a null string) and no named arguments.
func StringArgs(args ...*string) []byte {
	b := []byte{0x01, 0x00}
	for _, a := range args {
		if a == nil {
			b = append(b, 0xFF)
			continue
		}
		b = append(b, compress(uint32(len(*a)))...)
		b = append(b, *a...)
	}
	return append(b, 0x00, 0x00)
}

// Ptr is s's address, for StringArgs.
func Ptr(s string) *string { return &s }

// Plugin is a [BepInPlugin(guid, name, version)].
func Plugin(guid string) Attr {
	return Attr{"BepInEx", "BepInPlugin", CtorSig(ElemString, ElemString, ElemString), StringArgs(Ptr(guid), Ptr("Name"), Ptr("1.0.0"))}
}

// Dependency is a [BepInDependency(guid)].
func Dependency(guid string) Attr {
	return Attr{"BepInEx", "BepInDependency", CtorSig(ElemString), StringArgs(Ptr(guid))}
}

// compress is an ECMA-335 compressed unsigned integer.
func compress(v uint32) []byte {
	switch {
	case v < 0x80:
		return []byte{byte(v)}
	case v < 0x4000:
		return []byte{byte(v>>8) | 0x80, byte(v)}
	default:
		return []byte{byte(v>>24) | 0xC0, byte(v >> 16), byte(v >> 8), byte(v)}
	}
}

// heap is a #Strings or #Blob heap being built.
type heap struct {
	data  []byte
	blobs bool
}

func newHeap(blobs bool) *heap { return &heap{data: []byte{0}, blobs: blobs} }

func (h *heap) add(b []byte) uint16 {
	i := uint16(len(h.data))
	if h.blobs {
		h.data = append(h.data, compress(uint32(len(b)))...)
		h.data = append(h.data, b...)
	} else {
		h.data = append(append(h.data, b...), 0)
	}
	return i
}

func le16(b *bytes.Buffer, v uint16) { _ = binary.Write(b, binary.LittleEndian, v) }
func le32(b *bytes.Buffer, v uint32) { _ = binary.Write(b, binary.LittleEndian, v) }

// Metadata is a metadata root holding attrs on one plugin class, with
// extra strings in its #Strings heap (where a byte search would find them).
func Metadata(attrs []Attr, extra ...string) []byte {
	strs, blobs := newHeap(false), newHeap(true)
	for _, e := range extra {
		strs.add([]byte(e))
	}
	var tables bytes.Buffer
	// Module
	le16(&tables, 0)
	le16(&tables, strs.add([]byte("Plugin.dll")))
	le16(&tables, 1)
	le16(&tables, 0)
	le16(&tables, 0)
	// TypeRef: one per attribute type
	for _, a := range attrs {
		le16(&tables, 6) // an AssemblyRef scope; never resolved
		le16(&tables, strs.add([]byte(a.Name)))
		le16(&tables, strs.add([]byte(a.Namespace)))
	}
	// TypeDef: <Module> and the plugin class
	for _, n := range []string{"<Module>", "Plugin"} {
		le32(&tables, 0)
		le16(&tables, strs.add([]byte(n)))
		le16(&tables, strs.add([]byte("Mine")))
		le16(&tables, 0)
		le16(&tables, 1)
		le16(&tables, 1)
	}
	// MemberRef: each attribute's constructor
	for i, a := range attrs {
		le16(&tables, uint16(i+1)<<3|1)
		le16(&tables, strs.add([]byte(".ctor")))
		le16(&tables, blobs.add(a.Sig))
	}
	// CustomAttribute: each on the plugin class
	for i, a := range attrs {
		le16(&tables, 2<<5|3)
		le16(&tables, uint16(i+1)<<3|3)
		le16(&tables, blobs.add(a.Value))
	}
	n := uint32(len(attrs))
	var stream bytes.Buffer
	le32(&stream, 0)
	stream.Write([]byte{2, 0, 0, 1})
	valid := uint64(1)<<tModule | 1<<tTypeRef | 1<<tTypeDef | 1<<tMemberRef | 1<<tCustomAttribute
	_ = binary.Write(&stream, binary.LittleEndian, valid)
	_ = binary.Write(&stream, binary.LittleEndian, uint64(0))
	for _, rows := range []uint32{1, n, 2, n, n} {
		le32(&stream, rows)
	}
	stream.Write(tables.Bytes())

	type namedStream struct {
		name string
		data []byte
	}
	pad := func(b []byte) []byte {
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
		return b
	}
	streams := []namedStream{
		{"#~", pad(stream.Bytes())}, {"#Strings", pad(strs.data)}, {"#Blob", pad(blobs.data)}, {"#GUID", make([]byte, 16)},
	}
	version := pad([]byte("v4.0.30319\x00"))
	headerLen := 16 + len(version) + 4
	for _, s := range streams {
		headerLen += 8 + len(pad([]byte(s.name+"\x00")))
	}
	var root bytes.Buffer
	le32(&root, 0x424A5342)
	le16(&root, 1)
	le16(&root, 1)
	le32(&root, 0)
	le32(&root, uint32(len(version)))
	root.Write(version)
	le16(&root, 0)
	le16(&root, uint16(len(streams)))
	off := headerLen
	for _, s := range streams {
		le32(&root, uint32(off))
		le32(&root, uint32(len(s.data)))
		root.Write(pad([]byte(s.name + "\x00")))
		off += len(s.data)
	}
	for _, s := range streams {
		root.Write(s.data)
	}
	return root.Bytes()
}

// PE wraps metadata in a PE32 file with a CLI header, or - when
// metadata is nil - a native DLL with none.
func PE(tb testing.TB, metadata []byte) []byte {
	tb.Helper()
	const sectionRVA, rawOffset = 0x2000, 0x200
	var section bytes.Buffer
	if metadata != nil {
		le32(&section, 72)
		le16(&section, 2)
		le16(&section, 5)
		le32(&section, sectionRVA+72)
		le32(&section, uint32(len(metadata)))
		section.Write(make([]byte, 72-16))
		section.Write(metadata)
	} else {
		section.Write(make([]byte, 64))
	}
	var out bytes.Buffer
	dos := make([]byte, 0x40)
	copy(dos, "MZ")
	binary.LittleEndian.PutUint32(dos[0x3C:], 0x40)
	out.Write(dos)
	out.WriteString("PE\x00\x00")
	must := func(err error) {
		if err != nil {
			tb.Fatal(err)
		}
	}
	must(binary.Write(&out, binary.LittleEndian, pe.FileHeader{Machine: pe.IMAGE_FILE_MACHINE_I386, NumberOfSections: 1, SizeOfOptionalHeader: 224, Characteristics: 0x2102}))
	oh := pe.OptionalHeader32{Magic: 0x10b, SectionAlignment: 0x2000, FileAlignment: 0x200, SizeOfImage: 0x4000, SizeOfHeaders: rawOffset, NumberOfRvaAndSizes: 16}
	if metadata != nil {
		oh.DataDirectory[14] = pe.DataDirectory{VirtualAddress: sectionRVA, Size: 72}
	}
	must(binary.Write(&out, binary.LittleEndian, oh))
	var name [8]uint8
	copy(name[:], ".text")
	must(binary.Write(&out, binary.LittleEndian, pe.SectionHeader32{
		Name: name, VirtualSize: uint32(section.Len()), VirtualAddress: sectionRVA,
		SizeOfRawData: uint32(section.Len()), PointerToRawData: rawOffset, Characteristics: 0x60000020,
	}))
	out.Write(make([]byte, rawOffset-out.Len()))
	out.Write(section.Bytes())
	return out.Bytes()
}
