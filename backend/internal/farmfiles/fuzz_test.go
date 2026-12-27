package farmfiles

import (
	"context"
	"strings"
	"testing"

	"agent-farm/internal/protocol"
)

// Whatever an archive holds: no crash, no hidden character in a message, and what
// is read without a problem can be compared and written again.
func FuzzReadZip(f *testing.F) {
	now := farm()
	for _, files := range [][]File{
		{{"pipelines/a.yaml", quick}, {"texts/start.md", "Go."}, {"agents/a.md", "---\nname: a\ndescription: \"\\u202E\"\n---\nx"}},
		{{"farm/pipelines/a.yaml", "name: \x00\nsteps: [\xff"}, {"farm/../x", ""}, {"farm/agents/\u202E.md", "---\n---\n"}},
	} {
		b, err := Zip(files)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b, files[0].Body)
	}
	f.Fuzz(func(t *testing.T, archive []byte, body string) {
		files, errs := ReadZip(archive)
		for _, path := range []string{"pipelines/z.yaml", "agents/z.md", "texts/ask.md"} {
			files = append(files, File{path, body})
		}
		next, notes, more := ReadFiles(context.Background(), files, now)
		for _, e := range append(errs, more...) {
			if strings.ContainsFunc(e.File+e.Field+e.Message, protocol.Hidden) {
				t.Errorf("%q", e)
			}
		}
		for _, n := range notes {
			if strings.ContainsFunc(n.File+n.Message, protocol.Hidden) {
				t.Errorf("%q", n)
			}
		}
		if len(more) == 0 {
			Compare(now, next)
			again, _, errs := ReadFiles(context.Background(), Kept(files), now)
			if len(errs) > 0 || again.Hash() != next.Hash() {
				t.Errorf("%q", errs)
			}
		}
	})
}
