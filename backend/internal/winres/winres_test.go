package winres

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"unicode/utf16"
)

func TestNumbers(t *testing.T) {
	for in, want := range map[string][4]uint16{
		"v1.2.3": {1, 2, 3, 0}, "1.2.3": {1, 2, 3, 0}, "v0.4": {0, 4, 0, 0},
		"v1.2.3-4-gabc1234": {1, 2, 3, 4}, "v1.2.3-4-gabc1234-dirty": {1, 2, 3, 4}, "v1.2.3-dirty": {1, 2, 3, 0},
		"v1.2.3-rc1": {1, 2, 3, 0}, "dev": {}, "7b9b1b6": {}, "7b9b1b6-dirty": {}, "v1.2.70000": {}, "": {},
	} {
		if got := Numbers(in); got != want {
			t.Errorf("%q: %v, want %v", in, got, want)
		}
	}
}

func TestSysoRefusesBadText(t *testing.T) {
	good := Info{"a", "b", "c", "d", "e", "v1"}
	if _, err := Syso(good); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"", "v1\x00", "v1\n"} {
		bad := good
		bad.Version = v
		if _, err := Syso(bad); err == nil {
			t.Errorf("%q is accepted", v)
		}
	}
}

// The whole way: the Go linker takes the object, and the program has a resource
// Windows can walk (type 16, name 1, US English) with the texts in it.
func TestTheLinkedProgramHasTheVersion(t *testing.T) {
	dir := t.TempDir()
	b, err := Syso(Info{"Agent Farm", "Agent Farm", "Agent Farm LLM node", "farm-llm", "MIT License", "v1.2.3-4-gabc1234"})
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"go.mod": []byte("module x\n\ngo 1.26\n"), "main.go": []byte("package main\n\nfunc main() {}\n"), "rsrc_windows_amd64.syso": b,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	exe := filepath.Join(dir, "x.exe")
	cmd := exec.Command("go", "build", "-ldflags", "-s -w", "-o", exe, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0", "GOWORK=off", "GOFLAGS=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	f, err := pe.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sec := f.Section(".rsrc")
	if sec == nil {
		t.Fatal("no .rsrc section")
	}
	raw, err := sec.Data()
	if err != nil {
		t.Fatal(err)
	}
	// the header of the program must point at the section, or Windows does not look
	if d := f.OptionalHeader.(*pe.OptionalHeader64).DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_RESOURCE]; d.VirtualAddress != sec.VirtualAddress || d.Size == 0 {
		t.Errorf("resource directory %+v, section at %#x", d, sec.VirtualAddress)
	}
	u32 := func(b []byte, at uint32) uint32 { return binary.LittleEndian.Uint32(b[at:]) }
	at := uint32(0)
	for i, id := range []uint32{16, 1, 0x0409} {
		if n := binary.LittleEndian.Uint16(raw[at+14:]); n != 1 || u32(raw, at+16) != id {
			t.Fatalf("level %d: %d entries, id %d", i, n, u32(raw, at+16))
		}
		next := u32(raw, at+20)
		if (next>>31 == 1) != (i < 2) {
			t.Fatalf("level %d: %#x", i, next)
		}
		at = next &^ (1 << 31)
	}
	start, size := u32(raw, at)-sec.VirtualAddress, u32(raw, at+4)
	ver := raw[start : start+size]

	key, val, kids := parse(t, ver)
	if key != "VS_VERSION_INFO" || len(val) != 52 || u32(val, 0) != 0xFEEF04BD || u32(val, 8) != 1<<16|2 || u32(val, 12) != 3<<16|4 {
		t.Fatalf("%q % x", key, val)
	}
	if len(kids) != 2 {
		t.Fatalf("%d children", len(kids))
	}
	_, _, tables := parse(t, kids[0])
	lang, _, strs := parse(t, tables[0])
	if lang != "040904B0" {
		t.Error(lang)
	}
	got := map[string]string{}
	for _, s := range strs {
		k, v, _ := parse(t, s)
		got[k] = text(v)
	}
	for k, want := range map[string]string{"CompanyName": "Agent Farm", "ProductName": "Agent Farm", "FileDescription": "Agent Farm LLM node",
		"FileVersion": "1.2.3.4", "ProductVersion": "v1.2.3-4-gabc1234", "OriginalFilename": "farm-llm.exe", "InternalName": "farm-llm", "LegalCopyright": "MIT License"} {
		if got[k] != want {
			t.Errorf("%s = %q, want %q", k, got[k], want)
		}
	}
	_, _, vars := parse(t, kids[1])
	if k, v, _ := parse(t, vars[0]); k != "Translation" || !bytes.Equal(v, []byte{0x09, 0x04, 0xB0, 0x04}) {
		t.Errorf("%s % x", k, v)
	}
}

func text(b []byte) string {
	var u []uint16
	for ; len(b) >= 2; b = b[2:] {
		if c := binary.LittleEndian.Uint16(b); c != 0 {
			u = append(u, c)
		}
	}
	return string(utf16.Decode(u))
}

// parse reads one node of the version tree, by the lengths written in it.
func parse(t *testing.T, b []byte) (key string, value []byte, children [][]byte) {
	t.Helper()
	align := func(n int) int { return (n + 3) &^ 3 }
	size, vlen := int(binary.LittleEndian.Uint16(b)), int(binary.LittleEndian.Uint16(b[2:]))
	if binary.LittleEndian.Uint16(b[4:]) == 1 {
		vlen *= 2
	}
	end := 6
	for binary.LittleEndian.Uint16(b[end:]) != 0 {
		end += 2
	}
	key = text(b[6:end])
	at := align(end + 2)
	value = b[at : at+vlen]
	for at = align(at + vlen); at < size; {
		n := int(binary.LittleEndian.Uint16(b[at:]))
		if n == 0 {
			t.Fatalf("%s: a child with no length", key)
		}
		children = append(children, b[at:at+n])
		at = align(at + n)
	}
	return key, value, children
}
