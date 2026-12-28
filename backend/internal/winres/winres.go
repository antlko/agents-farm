// Package winres makes the version resource of a Windows program: what Explorer
// shows under Properties, Details (name, version, publisher). The Go linker takes it
// from a .syso file (a COFF object) beside the main package. It is not a signature:
// anybody can write any publisher here.
package winres

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Info is the text of the resource. Version is a git tag or "git describe" ("v1.2.3",
// "v1.2.3-4-gabc1234-dirty", "dev").
type Info struct {
	Company, Product, Description, Name, License, Version string
}

var versionRE = regexp.MustCompile(`^v?(\d+)\.(\d+)(?:\.(\d+))?(?:-(\d+)-g[0-9a-f]+)?(?:[-+].*)?$`)

// Numbers is the version as Windows wants it: four numbers, the last one is the count
// of commits after the tag. A version that is not of this form is 0.0.0.0.
func Numbers(version string) [4]uint16 {
	var out [4]uint16
	m := versionRE.FindStringSubmatch(version)
	if m == nil {
		return out
	}
	for i, s := range m[1:] {
		if s == "" {
			continue
		}
		n, err := strconv.ParseUint(s, 10, 16)
		if err != nil {
			return [4]uint16{}
		}
		out[i] = uint16(n)
	}
	return out
}

func utf16z(s string) []byte {
	var b []byte
	for _, u := range append(utf16.Encode([]rune(s)), 0) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return b
}

func pad4(b []byte) []byte {
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

// block is one node of the version tree: length, value length, type, key, value,
// children, each part on a 4-byte boundary. text: the value length counts UTF-16
// units, not bytes.
func block(key string, value []byte, text bool, children ...[]byte) []byte {
	b := pad4(append(make([]byte, 6), utf16z(key)...))
	b = append(b, value...)
	for _, c := range children {
		b = append(pad4(b), c...)
	}
	n, kind := len(value), 0
	if text {
		n, kind = len(value)/2, 1
	}
	binary.LittleEndian.PutUint16(b[0:], uint16(len(b)))
	binary.LittleEndian.PutUint16(b[2:], uint16(n))
	binary.LittleEndian.PutUint16(b[4:], uint16(kind))
	return b
}

func versionInfo(in Info) []byte {
	n := Numbers(in.Version)
	hi, lo := uint32(n[0])<<16|uint32(n[1]), uint32(n[2])<<16|uint32(n[3])
	// VS_FIXEDFILEINFO: signature, structure version, file version, product version,
	// flags mask, flags, OS (NT, Windows 32), type (program), subtype, date
	var fixed []byte
	for _, v := range []uint32{0xFEEF04BD, 0x00010000, hi, lo, hi, lo, 0x3F, 0, 0x00040004, 1, 0, 0, 0} {
		fixed = binary.LittleEndian.AppendUint32(fixed, v)
	}
	var strs [][]byte
	for _, kv := range [][2]string{
		{"CompanyName", in.Company},
		{"FileDescription", in.Description},
		{"FileVersion", fmt.Sprintf("%d.%d.%d.%d", n[0], n[1], n[2], n[3])},
		{"InternalName", in.Name},
		{"LegalCopyright", in.License},
		{"OriginalFilename", in.Name + ".exe"},
		{"ProductName", in.Product},
		{"ProductVersion", in.Version},
	} {
		strs = append(strs, block(kv[0], utf16z(kv[1]), true))
	}
	// 0409 04B0: US English, Unicode
	return block("VS_VERSION_INFO", fixed, false,
		block("StringFileInfo", nil, true, block("040904B0", nil, true, strs...)),
		block("VarFileInfo", nil, true, block("Translation", []byte{0x09, 0x04, 0xB0, 0x04}, false)))
}

// Syso is the COFF object for windows/amd64 with the version resource in it.
func Syso(in Info) ([]byte, error) {
	for _, s := range []string{in.Company, in.Product, in.Description, in.Name, in.License, in.Version} {
		if s == "" || len(s) > 200 || strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r == 0x7F }) {
			return nil, fmt.Errorf("winres: bad text %q: 1 to 200 bytes, no control characters", s)
		}
	}
	data := versionInfo(in)

	// The section: three directories (type, name, language) with one entry each, the
	// data entry, the data. Numbers are offsets in the section; the top bit says
	// "another directory".
	const (
		dirSize   = 16 + 8
		entryAt   = 3 * dirSize
		dataAt    = entryAt + 16
		rtVersion = 16
	)
	var sec bytes.Buffer
	w := func(b *bytes.Buffer, vs ...any) {
		for _, v := range vs {
			_ = binary.Write(b, binary.LittleEndian, v) // a bytes.Buffer does not fail
		}
	}
	dir := func(id, off uint32) { w(&sec, uint32(0), uint32(0), uint32(0), uint16(0), uint16(1), id, off) }
	dir(rtVersion, 1<<31|dirSize)
	dir(1, 1<<31|2*dirSize)
	dir(0x0409, entryAt)
	w(&sec, uint32(dataAt), uint32(len(data)), uint32(0), uint32(0)) // the relocation adds the section's address
	sec.Write(pad4(data))

	const secAt = 20 + 40 // after the file header and one section header
	relAt := uint32(secAt + sec.Len())
	var out bytes.Buffer
	w(&out, uint16(0x8664), uint16(1), uint32(0), relAt+10, uint32(1), uint16(0), uint16(0)) // amd64, 1 section, 1 symbol
	name := [8]byte{'.', 'r', 's', 'r', 'c'}
	w(&out, name, uint32(0), uint32(0), uint32(sec.Len()), uint32(secAt), relAt, uint32(0), uint16(1), uint16(0), uint32(0x40000040)) // read, data
	out.Write(sec.Bytes())
	w(&out, uint32(entryAt), uint32(0), uint16(3))                    // relocation: ADDR32NB (address in the image) of symbol 0
	w(&out, name, uint32(0), int16(1), uint16(0), uint8(3), uint8(0)) // symbol: static, section 1
	w(&out, uint32(4))                                                // empty string table
	return out.Bytes(), nil
}
