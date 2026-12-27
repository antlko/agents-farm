package protocol_test

import (
	"testing"

	"agent-farm/internal/protocol"
)

func TestMirrorName(t *testing.T) {
	// the name is a frozen contract: workers keep their mirrors under it
	if got, want := protocol.MirrorName("https://github.com/acme/shop.git"), "d8221488deded493.git"; got != want {
		t.Fatalf("MirrorName = %q, want %q", got, want)
	}
	if protocol.MirrorName("a") == protocol.MirrorName("a ") {
		t.Fatal("the name must depend on every byte of the URL")
	}
	for _, bad := range []string{"", "..", "../x.git", "abcd.git", "0123456789abcdef", "0123456789ABCDEF.git", "0123456789abcdef.git/", "0123456789abcdef.git.deleting", "/0123456789abcdef.git"} {
		if protocol.ValidMirrorName(bad) {
			t.Errorf("%q must not be a valid mirror name", bad)
		}
	}
}
