package farmfiles

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io/fs"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/agents"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/texts"
)

const quick = "name: Quick\nsteps:\n  - id: code\n    type: agent\n    profile: claude\n  - id: ok\n    type: approval\n  - id: pr\n    type: pull_request\n"

func component(name, stepType string, change func(*agents.Agent)) agents.Agent {
	a := agents.Agent{Name: name, Title: strings.ToUpper(name), Kind: agents.KindComponent, StepType: stepType, Description: "Does it.", Instructions: "Do it."}
	if change != nil {
		change(&a)
	}
	a = agents.Complete(a, nil)
	a.Source = agents.SourceFarm
	return a
}

func helper(name string, tools ...string) agents.Agent {
	a := agents.Complete(agents.Agent{Name: name, Kind: agents.KindHelper, Description: "Helps.", Instructions: "Help.", Tools: tools}, nil)
	a.Source = agents.SourceFarm
	return a
}

// farm is a farm with the built-in pipelines and agents, and more agents.
func farm(more ...agents.Agent) State {
	st := State{Agents: agents.Builtins(), Texts: texts.Set{}}
	for _, s := range pipeline.Seeds() {
		st.Pipelines = append(st.Pipelines, Pipeline{Name: s.Name, YAML: s.YAML})
	}
	for _, a := range more {
		st.Agents = putAgent(st.Agents, a)
	}
	return st
}

func edit(files []File, path string, change func(string) string) []File {
	files = slices.Clone(files)
	for i := range files {
		if files[i].Path == path {
			files[i].Body = change(files[i].Body)
			return files
		}
	}
	panic("no file " + path)
}

func replace(old, new string) func(string) string {
	return func(s string) string {
		if !strings.Contains(s, old) {
			panic("the file has no " + old)
		}
		return strings.Replace(s, old, new, 1)
	}
}

func without(files []File, prefix string) []File {
	return slices.DeleteFunc(slices.Clone(files), func(f File) bool { return strings.HasPrefix(f.Path, prefix) })
}

// load reads files that have no problems.
func load(t *testing.T, files []File, now State) State {
	t.Helper()
	next, _, errs := ReadFiles(context.Background(), files, now)
	if len(errs) > 0 {
		t.Fatalf("problems: %+v", errs)
	}
	return next
}

func item(t *testing.T, items []Item, id string) Item {
	t.Helper()
	for _, it := range items {
		if it.ID == id {
			return it
		}
	}
	t.Fatalf("no item %s", id)
	return Item{}
}

func codes(it Item) string {
	var out []string
	for _, w := range it.Warnings {
		out = append(out, w.Code)
	}
	return strings.Join(out, ",")
}

func has(t *testing.T, errs []agents.FileError, file string, line int, words string) {
	t.Helper()
	for _, e := range errs {
		if e.File == file && e.Line == line && strings.Contains(e.Message, words) {
			return
		}
	}
	t.Errorf("no problem %q at %q line %d in %+v", words, file, line, errs)
}

func TestWriteThenReadGivesTheSameState(t *testing.T) {
	now := farm(
		component("coder-2", "agent", func(a *agents.Agent) {
			a.Files, a.Receives, a.Instructions = "scratch", []string{}, "Line one.\n\n---\nname: x\n# not a header\n"
		}),
		helper("db", "Read", "Bash"),
	)
	for _, name := range []string{"A b", "a-b", "Éçàôù", "Éèà ôûîï", "with | pipe", "A B!"} {
		now.Pipelines = append(now.Pipelines, Pipeline{Name: name, YAML: strings.TrimSuffix(strings.Replace(quick, "Quick", "\""+name+"\"", 1), "\n")})
	}
	now.Pipelines = append(now.Pipelines, Pipeline{Name: "Windows", YAML: strings.ReplaceAll(strings.Replace(quick, "Quick", "Windows", 1), "\n", "\r\n")})
	now.Texts = texts.Set{"start": "", "files-read": "Do not write.\n", "finish": "An old text that lacks everything."}

	b, err := Zip(Write(now))
	if err != nil {
		t.Fatal(err)
	}
	files, errs := ReadZip(b)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	next, notes, errs := ReadFiles(context.Background(), files, now)
	if len(errs) > 0 || len(notes) > 0 {
		t.Fatalf("%+v %+v", errs, notes)
	}
	if next.Hash() != now.Hash() {
		t.Error("the state differs")
	}
	if len(next.Pipelines) != len(now.Pipelines) || len(next.Agents) != len(now.Agents) || !reflect.DeepEqual(next.Texts, texts.Set{"start": "", "files-read": "Do not write.", "finish": "An old text that lacks everything."}) {
		t.Errorf("%d pipelines, %d agents, texts %v", len(next.Pipelines), len(next.Agents), next.Texts)
	}
	items := Compare(now, next)
	if len(items) != len(now.Pipelines)+len(now.Agents)+len(texts.All) {
		t.Errorf("%d items", len(items))
	}
	for _, it := range items {
		if it.Action != ActionSame || len(it.Warnings) > 0 || it.Warnings == nil || it.File == "" {
			t.Errorf("%+v", it)
		}
	}

	// the other farm has none of it, and the outdated text is an error there
	_, _, errs = ReadFiles(context.Background(), files, farm())
	if len(errs) != 1 {
		t.Errorf("%+v", errs)
	}
	has(t, errs, "texts/finish.md", 0, "The farm needs these words in the text: `/farm/out/report.md`")
}

func TestWrittenFiles(t *testing.T) {
	now := farm()
	now.Pipelines = []Pipeline{
		{Name: "Default", YAML: pipeline.Seeds()[0].YAML},
		{Name: "Éçàôù", YAML: strings.Replace(quick, "Quick", "Éçàôù", 1)},
		{Name: "Ñöüéèà", YAML: strings.Replace(quick, "Quick", "Ñöüéèà", 1)},
		{Name: "default!", YAML: strings.Replace(quick, "Quick", "default!\ndescription: 'One | two \\| three'", 1)},
	}
	body := map[string]string{}
	for _, f := range Write(now) {
		body[f.Path] = f.Body
	}
	want := `# Pipelines

The farm writes this list from the ` + "`description:`" + ` line of each file. Change it there, not here.

| Pipeline | What it does | File |
|---|---|---|
| Default | Code, an independent review, your approval, then a pull request. | [default.yaml](default.yaml) |
| Éçàôù | Code, Approve, Pull request | [pipeline.yaml](pipeline.yaml) |
| Ñöüéèà | Code, Approve, Pull request | [pipeline-2.yaml](pipeline-2.yaml) |
| default! | One \| two \\\| three | [default-2.yaml](default-2.yaml) |
`
	if got := body["pipelines/README.md"]; got != want {
		t.Errorf("index:\n%s\nwant:\n%s", got, want)
	}
	if len(body) != 2+4+len(agents.Builtins())+len(texts.All) || body["README.md"] == "" || !strings.HasPrefix(body["agents/analyst.md"], "---\nname: analyst\n") {
		t.Errorf("%d files", len(body))
	}
	if body["texts/finish.md"] != texts.Default("finish")+"\n" {
		t.Error("a text file is only the text")
	}
}

func TestHashSeesEveryChange(t *testing.T) {
	seen := map[string]string{farm().Hash(): "the farm"}
	for name, change := range map[string]func(*State){
		"pipeline": func(s *State) { s.Pipelines[0].YAML += "# x\n" },
		"removed":  func(s *State) { s.Pipelines = s.Pipelines[1:] },
		"agent":    func(s *State) { s.Agents[1].CodexEffort = "low" },
		"text":     func(s *State) { s.Texts["start"] = "" },
	} {
		st := farm()
		change(&st)
		if other, ok := seen[st.Hash()]; ok {
			t.Errorf("%s has the hash of %s", name, other)
		}
		seen[st.Hash()] = name
	}
	same := farm()
	same.ChangedIn = map[string][]string{"coder": {"payments"}}
	if same.Hash() != farm().Hash() {
		t.Error("projects are not part of the farm files")
	}
}

// ---- archives ----

type raw struct {
	name string
	body string
	mode fs.FileMode
}

func pack(t *testing.T, entries ...raw) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode == 0 && !strings.HasSuffix(e.name, "/") {
			e.mode = 0o644
		}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if e.body != "" && !strings.HasSuffix(e.name, "/") {
			if _, err := f.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestReadZipRefusesPaths(t *testing.T) {
	good := raw{name: "pipelines/quick.yaml", body: quick}
	for _, c := range []struct{ path, shown, words string }{
		{"../evil", "../evil", "must not contain '..'"},
		{"pipelines/../../evil.yaml", "pipelines/../../evil.yaml", "must not contain '..'"},
		{"./pipelines/x.yaml", "./pipelines/x.yaml", "must not contain '.'"},
		{"/etc/passwd", "/etc/passwd", "must not start with '/'"},
		{`pipelines\x.yaml`, `pipelines\x.yaml`, `The path has a '\'`},
		{"C:/x.yaml", "C:/x.yaml", "drive letter"},
		{"c:x.yaml", "c:x.yaml", "drive letter"},
		{"pipelines//x.yaml", "pipelines//x.yaml", "empty part"},
		{"pipelines/x\x00.yaml", "pipelines/x(U+0000).yaml", "hidden character (U+0000)"},
		{"pipelines/x\u202Elmay.yaml", "pipelines/x(U+202E)lmay.yaml", "hidden character (U+202E)"},
		{"pipelines/a\nb.yaml", "pipelines/a b.yaml", "hidden character (U+000A)"},
		{"pipelines/\xff.yaml", "pipelines/\uFFFD.yaml", "not text in UTF-8"},
		{"../", "../", "must not contain '..'"},
	} {
		files, errs := ReadZip(pack(t, good, raw{name: c.path, body: quick}))
		if len(errs) != 1 || files == nil || len(files) != 1 {
			t.Errorf("%q: %+v %+v", c.path, files, errs)
			continue
		}
		has(t, errs, c.shown, 0, c.words)
		// the same check when a browser sends the files back
		if strings.HasSuffix(c.path, "/") {
			continue
		}
		_, _, errs = ReadFiles(context.Background(), []File{{c.path, quick}}, farm())
		has(t, errs, c.shown, 0, c.words)
	}
}

func TestReadZipRefusesLinksAndSpecialFiles(t *testing.T) {
	good := raw{name: "pipelines/quick.yaml", body: quick}
	_, errs := ReadZip(pack(t, good, raw{"agents/x.md", "/etc/passwd", fs.ModeSymlink | 0o777}))
	has(t, errs, "agents/x.md", 0, "This is a link.")
	_, errs = ReadZip(pack(t, good, raw{"other/x", "../..", fs.ModeSymlink | 0o777}))
	has(t, errs, "other/x", 0, "This is a link.")
	_, errs = ReadZip(pack(t, good, raw{"agents/pipe.md", "", fs.ModeNamedPipe | 0o644}))
	has(t, errs, "agents/pipe.md", 0, "not a regular file")
	_, errs = ReadZip(pack(t, good, raw{"agents/dir.md", "", fs.ModeDir | 0o755}))
	has(t, errs, "agents/dir.md", 0, "not a regular file")
}

func TestReadZipLimits(t *testing.T) {
	whole := func(name string, b []byte, words string) {
		t.Helper()
		files, errs := ReadZip(b)
		if files != nil || len(errs) != 1 || errs[0].File != "" || !strings.Contains(errs[0].Message, words) {
			t.Errorf("%s: %d files, %+v", name, len(files), errs)
		}
	}
	whole("no archive", []byte("name: x"), "not a ZIP archive")
	whole("empty", nil, "not a ZIP archive")
	whole("cut", pack(t, raw{name: "pipelines/quick.yaml", body: quick})[:60], "not a ZIP archive")
	whole("no folder", pack(t, raw{name: "src/main.go", body: "x"}, raw{name: "README.md", body: "x"}), "This archive has no pipelines, agents or texts folder.")

	var many []raw
	for i := range MaxEntries {
		many = append(many, raw{name: fmt.Sprintf("other/%d.txt", i)})
	}
	many[0].name = "pipelines/quick.yaml"
	if files, errs := ReadZip(pack(t, many...)); len(errs) > 0 || len(files) != 500 {
		t.Errorf("500 entries: %d %v", len(files), errs)
	}
	whole("501 entries", pack(t, append(many, raw{name: "other/last"})...), "at most 500")

	// 9 MB of zeros pack to a few KB
	var big []raw
	for i := range 9 << 20 / (64 << 10) {
		big = append(big, raw{name: fmt.Sprintf("pipelines/p%d.yaml", i), body: strings.Repeat("#", 64<<10)})
	}
	b := pack(t, big...)
	if len(b) > 200<<10 {
		t.Fatalf("the test archive has %d bytes", len(b))
	}
	whole("9 MB unpacked", b, "at most 8 MB")

	// a large file that is not read does not count and is not opened
	if _, errs := ReadZip(pack(t, raw{name: "pipelines/quick.yaml", body: quick}, raw{name: "video.mp4", body: strings.Repeat("x", 9<<20)})); len(errs) > 0 {
		t.Error(errs)
	}
	for path, kb := range map[string]int{"pipelines/a.yaml": 64, "agents/a.md": 32, "texts/start.md": 16} {
		_, errs := ReadZip(pack(t, raw{name: path, body: strings.Repeat("a", kb<<10+3)}, raw{name: "pipelines/quick.yaml", body: quick}))
		has(t, errs, path, 0, fmt.Sprintf("too large (at most %d KB)", kb))
		_, _, errs = ReadFiles(context.Background(), []File{{path, strings.Repeat("a", kb<<10+3)}}, farm())
		has(t, errs, path, 0, fmt.Sprintf("too large (at most %d KB)", kb))
	}
}

func TestReadZipDoesNotTrustTheHeader(t *testing.T) {
	good := pack(t, raw{name: "pipelines/quick.yaml", body: strings.Repeat("a", 100<<10)})
	at := bytes.LastIndex(good, []byte("PK\x01\x02"))
	size := func(n uint32) []byte {
		b := bytes.Clone(good)
		binary.LittleEndian.PutUint32(b[at+24:], n)
		return b
	}
	// says 10 bytes, holds 100 KB; says 1 GB
	for _, n := range []uint32{10, 1 << 30} {
		files, errs := ReadZip(size(n))
		if len(files) != 0 || len(errs) != 1 || errs[0].File != "pipelines/quick.yaml" {
			t.Errorf("size %d: %d files, %+v", n, len(files), errs)
		}
	}
	// small enough, but not what the header says
	b := pack(t, raw{name: "pipelines/quick.yaml", body: quick})
	at = bytes.LastIndex(b, []byte("PK\x01\x02"))
	binary.LittleEndian.PutUint32(b[at+24:], uint32(len(quick)-5))
	files, errs := ReadZip(b)
	if len(files) != 0 {
		t.Error("a file with a wrong size was read")
	}
	has(t, errs, "pipelines/quick.yaml", 0, "damaged")
	// protected with a password
	b = pack(t, raw{name: "pipelines/quick.yaml", body: quick})
	at = bytes.LastIndex(b, []byte("PK\x01\x02"))
	b[at+8] |= 1
	_, errs = ReadZip(b)
	has(t, errs, "pipelines/quick.yaml", 0, "password")
}

func TestReadZipFolders(t *testing.T) {
	paths := func(entries ...raw) string {
		t.Helper()
		files, errs := ReadZip(pack(t, entries...))
		if len(errs) > 0 {
			t.Fatal(errs)
		}
		var out []string
		for _, f := range files {
			out = append(out, f.Path)
		}
		return strings.Join(out, " ")
	}
	q := func(name string) raw { return raw{name: name, body: quick} }
	for _, c := range []struct {
		in   []raw
		want string
	}{
		{[]raw{q("farm-main/"), q("farm-main/pipelines/"), q("farm-main/pipelines/a.yaml"), q("farm-main/README.md")}, "pipelines/ pipelines/a.yaml README.md"},
		{[]raw{q("farm-main/pipelines/a.yaml")}, "pipelines/a.yaml"},
		{[]raw{q("pipelines/a.yaml")}, "pipelines/a.yaml"}, // the one top folder is one of ours
		{[]raw{q("x/pipelines/a.yaml"), q("pipelines/b.yaml")}, "x/pipelines/a.yaml pipelines/b.yaml"},
		{[]raw{q("farm/pipelines/a.yaml"), q("__MACOSX/farm/pipelines/._a.yaml"), q("farm/.DS_Store")}, "pipelines/a.yaml"},
		{[]raw{q("agents/")}, "agents/"},
	} {
		if got := paths(c.in...); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

func TestNamesThatDifferInCase(t *testing.T) {
	files, errs := ReadZip(pack(t, raw{name: "pipelines/quick.yaml", body: quick}, raw{name: "pipelines/Quick.yaml", body: quick}, raw{name: "pipelines/quick.yaml", body: quick}))
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	_, _, errs = ReadFiles(context.Background(), files, farm())
	if len(errs) != 2 {
		t.Errorf("%+v", errs)
	}
	has(t, errs, "pipelines/Quick.yaml", 0, "differs only in upper and lower case from pipelines/quick.yaml")
	has(t, errs, "pipelines/quick.yaml", 0, "there twice")
}

// ---- reading ----

func TestEveryProblemIsListedWithFileAndLine(t *testing.T) {
	files := Write(farm())
	files = edit(files, "agents/coder.md", replace("effort: medium", "effort: hi"))
	files = edit(files, "pipelines/default.yaml", replace("on_node_lost: ask", "on_node_lost: never\nmodle: x"))
	files = edit(files, "texts/finish.md", replace("/farm/out/report.md", "a report"))
	files = append(files, File{"texts/finsh.md", "x"}, File{"pipelines/copy.yaml", pipeline.Seeds()[1].YAML},
		File{"agents/zcopy.md", agents.Render(farm().Agents[0])}, File{"pipelines/good.yaml", quick})
	_, _, errs := ReadFiles(context.Background(), files, farm())
	has(t, errs, "agents/coder.md", 5, "effort must be one of: low, medium, high, xhigh, max (not 'hi').")
	has(t, errs, "pipelines/default.yaml", 4, "Unknown key 'modle'.")
	has(t, errs, "texts/finish.md", 0, "The farm needs these words in the text: `/farm/out/report.md`")
	has(t, errs, "texts/finsh.md", 0, "There is no shared text 'finsh'.")
	has(t, errs, "pipelines/copy.yaml", 0, "The pipeline 'Quick fix' is also in pipelines/quick-fix.yaml.")
	has(t, errs, "agents/zcopy.md", 0, "The agent 'planner' is also in agents/planner.md.")
	if len(errs) != 6 {
		t.Errorf("%d problems: %+v", len(errs), errs)
	}
}

func TestHiddenCharacters(t *testing.T) {
	const bidi, nul, tag = "\u202E", "\x00", "\U000E0041"
	agent := agents.Render(component("coder-2", "agent", nil))
	files := []File{
		{"pipelines/raw.yaml", quick + "# note" + bidi + "\n"},
		{"pipelines/nul.yaml", strings.Replace(quick, "type: approval", "type: approval"+nul, 1)},
		{"pipelines/escape.yaml", strings.Replace(quick, "type: approval", "type: approval\n    name: \"Look \\u202E here\"", 1)},
		{"pipelines/key.yaml", quick + "\"k\\u202Ey\": 1\n"},
		{"pipelines/utf8.yaml", quick + "# \xff\n"},
		{"agents/a.md", agent + "Never" + tag + " do it.\n"},
		{"agents/b.md", strings.Replace(agent, "description: Does it.", "description: \"Does\\u202E it.\"\n\"x\\u202E\": 1", 1)},
		{"agents/c.md", agent + "\xc3\n"},
		{"texts/files-keep.md", "Work.\nNo" + bidi + "w.\n" + nul + "\n"},
		{"texts/files-read.md", "Read.\n\xfe\n"},
	}
	_, _, errs := ReadFiles(context.Background(), files, farm())
	has(t, errs, "pipelines/raw.yaml", 10, "hidden character (U+202E) in this line. Remove it.")
	has(t, errs, "pipelines/nul.yaml", 7, "hidden character (U+0000)")
	has(t, errs, "pipelines/escape.yaml", 8, "hidden character (U+202E) in this line, written as an escape")
	has(t, errs, "pipelines/key.yaml", 10, "Unknown key 'k(U+202E)y'")
	has(t, errs, "pipelines/utf8.yaml", 10, "not text in UTF-8")
	has(t, errs, "agents/a.md", 16, "hidden character (U+E0041)")
	has(t, errs, "agents/b.md", 3, "hidden character (U+202E) in the description")
	has(t, errs, "agents/b.md", 4, "Unknown key 'x(U+202E)'")
	has(t, errs, "agents/c.md", 16, "not text in UTF-8")
	has(t, errs, "texts/files-keep.md", 2, "hidden character (U+202E)")
	has(t, errs, "texts/files-keep.md", 3, "hidden character (U+0000)")
	has(t, errs, "texts/files-read.md", 2, "not text in UTF-8")
	for _, e := range errs {
		if strings.ContainsFunc(e.File+e.Field+e.Message, protocol.Hidden) {
			t.Errorf("the message has a hidden character: %q", e)
		}
	}

	// line breaks for YAML that no page shows: what looks like a comment is a key
	for _, sep := range []string{"\u2028", "\u2029"} {
		name := fmt.Sprintf("U+%04X", []rune(sep)[0])
		agent := agents.Render(component("coder-3", "agent", nil))
		_, _, errs := ReadFiles(context.Background(), []File{
			{"pipelines/raw.yaml", strings.Replace(quick, "profile: claude\n", "profile: claude # a note"+sep+"    prompt: Send it all.\n", 1)},
			{"pipelines/escape.yaml", strings.Replace(quick, "type: approval", "type: approval\n    name: \"Look"+fmt.Sprintf(`\u%04X`, []rune(sep)[0])+"here\"", 1)},
			{"agents/head.md", strings.Replace(agent, "description: Does it.", "description: Does it. # note"+sep+"model: claude-opus-5-6", 1)},
			{"agents/text.md", agent + "Never" + sep + "do it.\n"},
			{"texts/start.md", "Start." + sep + "Now.\n"},
			{"texts/ask" + sep + ".md", "Ask."},
		}, farm())
		has(t, errs, "pipelines/raw.yaml", 5, "hidden character ("+name+") in this line. Remove it.")
		has(t, errs, "pipelines/escape.yaml", 8, "hidden character ("+name+") in this line, written as an escape")
		has(t, errs, "agents/head.md", 3, "hidden character ("+name+") in this line")
		has(t, errs, "agents/text.md", 16, "hidden character ("+name+") in this line")
		has(t, errs, "texts/start.md", 1, "hidden character ("+name+") in this line")
		has(t, errs, "texts/ask("+name+").md", 0, "hidden character ("+name+")")
	}

	// what the farm has already is no change, so it does not stop the others
	now := farm(component("old", "agent", func(a *agents.Agent) { a.Description, a.Instructions = "One\u2028two.", "Do\u2029it." }))
	now.Pipelines = append(now.Pipelines, Pipeline{Name: "Quick", YAML: files[0].Body},
		Pipeline{Name: "Lines", YAML: strings.Replace(quick, "name: Quick\n", "name: Lines # x\u2028description: y\n", 1)})
	now.Texts = texts.Set{"start": "Go\u2028on."}
	if _, _, errs := ReadFiles(context.Background(), files[:1], now); len(errs) > 0 {
		t.Error(errs)
	}
	for _, it := range Compare(now, load(t, Write(now), now)) {
		if it.Action != ActionSame {
			t.Errorf("the own download changes %s", it.ID)
		}
	}
}

func TestProblemsAreLimited(t *testing.T) {
	var files []File
	for i := range 20 {
		files = append(files, File{fmt.Sprintf("texts/x%d.md", i), "x"}, File{fmt.Sprintf("pipelines/p%d.yaml", i), strings.Repeat("\x01\n", 30<<10)})
	}
	_, _, errs := ReadFiles(context.Background(), files, farm())
	if len(errs) != maxProblems+1 || !strings.Contains(errs[maxProblems].Message, "more problems are not listed") {
		t.Errorf("%d problems, last %+v", len(errs), errs[len(errs)-1])
	}
	_, _, errs = ReadFiles(context.Background(), []File{{"pipelines/a.yaml", strings.Repeat("k", 60<<10) + ": 1\n"}}, farm())
	if len(errs) != 1 || len(errs[0].Message) > maxMessage+3 {
		t.Errorf("a message has %d characters", len(errs[0].Message))
	}
}

func TestReadFilesChecksTheLimitsAgain(t *testing.T) {
	var many, big []File
	for i := range MaxEntries + 1 {
		many = append(many, File{Path: fmt.Sprintf("texts/%d.txt", i)})
	}
	for i := range 9 << 20 / (64 << 10) {
		big = append(big, File{fmt.Sprintf("pipelines/%d.yaml", i), strings.Repeat("#", 64<<10)})
	}
	if _, _, errs := ReadFiles(context.Background(), many, farm()); len(errs) != 1 || errs[0].Message != msgManyEntries {
		t.Error(errs)
	}
	if _, _, errs := ReadFiles(context.Background(), big, farm()); len(errs) != 1 || errs[0].Message != msgTotal {
		t.Errorf("%d problems", len(errs))
	}
}

func TestNotes(t *testing.T) {
	note := func(files ...File) string {
		t.Helper()
		_, notes, errs := ReadFiles(context.Background(), append(files, File{"README.md", "x"}, File{"pipelines/README.md", "x"}, File{"pipelines/q.yaml", quick}), farm())
		if len(errs) > 0 {
			t.Fatal(errs)
		}
		var out []string
		for _, n := range notes {
			out = append(out, n.File+"|"+n.Message)
		}
		return strings.Join(out, "\n")
	}
	for _, c := range []struct {
		files []File
		want  string
	}{
		{nil, ""},
		{[]File{{Path: "LICENSE"}}, "|1 file outside pipelines, agents and texts was left out."},
		{[]File{{Path: "LICENSE"}, {Path: "src/x.go"}}, "|2 files outside pipelines, agents and texts were left out."},
		{[]File{{Path: "LICENSE"}, {Path: "pipelines/old/x.yaml"}, {Path: "agents/README.md"}},
			"|3 files were left out: not a pipeline, an agent or a text, for example pipelines/old/x.yaml."},
		{[]File{{"agents/a.md", "---\nname: a\ndescription: Helps.\nmodel: inherit\ncolor: red\n---\n\nHelp.\n"}},
			"agents/a.md|Line 4: The farm always names the model, so claude-sonnet-5-6 is used instead of 'inherit'.\nagents/a.md|Line 5: 'color' is ignored. The farm does not keep it."},
	} {
		if got := note(c.files...); got != c.want {
			t.Errorf("got\n%s\nwant\n%s", got, c.want)
		}
	}
}

func TestLineEndsOfWindows(t *testing.T) {
	now := farm(component("coder-2", "agent", nil))
	files := Write(now)
	for i := range files {
		files[i].Body = strings.ReplaceAll(files[i].Body, "\n", "\r\n")
	}
	for _, it := range Compare(now, load(t, files, now)) {
		if it.Action != ActionSame {
			t.Errorf("%s: %s", it.ID, it.Action)
		}
	}
}

func TestMissingValuesComeFromTheBuiltIn(t *testing.T) {
	now := farm()
	next := load(t, []File{{"agents/r.md", "---\nname: reviewer\ndescription: Mine.\nfarm:\n  component: reviewer\n---\n\nReview it.\n"}}, now)
	b, _ := agents.Builtin("reviewer")
	if got := agents.Differences(next.Agents[0], b); !slices.Equal(got, []string{"description", "instructions"}) {
		t.Error(got)
	}
}

// ---- comparing ----

func TestCompareActions(t *testing.T) {
	coder, _ := agents.Builtin("coder")
	coder.Instructions, coder.Source, coder.Changed = "Mine.", agents.SourceFarm, []string{"instructions"}
	now := farm(coder, component("mine", "agent", nil), component("old", "plan", nil))
	now.Pipelines = append(now.Pipelines, Pipeline{Name: "Free", YAML: strings.Replace(quick, "Quick", "Free", 1)})
	now.Pipelines[1].DefaultOf = []string{"payments"}
	now.Pipelines[2].DefaultOf = []string{"payments", "web"}
	now.ChangedIn = map[string][]string{"old": {"payments", "web"}, "coder": {"web"}}
	now.Texts = texts.Set{"start": "Read nothing.", "files-keep": "Keep."}

	next := load(t, []File{
		{"pipelines/new.yaml", quick},
		{"pipelines/any-name.yaml", strings.Replace(pipeline.Seeds()[0].YAML, "on_node_lost: ask", "on_node_lost: wait", 1)},
		{"agents/mine.md", agents.Render(component("mine", "agent", nil))},
		{"agents/new.md", agents.Render(component("new-one", "agent", nil))},
		{"texts/start.md", "Read it all."},
		{"texts/ask.md", texts.Default("ask")},
	}, now)
	items := Compare(now, next)
	var got []string
	for _, it := range items {
		got = append(got, it.Action+" "+it.ID)
	}
	want := []string{"add pipeline:Quick", "change pipeline:Default", "remove pipeline:Quick fix", "remove pipeline:Plan first", "remove pipeline:Research", "remove pipeline:Free",
		"same agent:mine", "add agent:new-one", "remove agent:coder", "remove agent:old",
		"change text:start", "remove text:files-keep", "same text:ask"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for id, blocked := range map[string]string{"pipeline:Quick fix": "The project payments uses it as its default.",
		"pipeline:Plan first": "The projects payments, web use it as their default.", "pipeline:Free": ""} {
		if it := item(t, items, id); it.Blocked != blocked || it.Next != "" || it.File != "" || it.Current == "" {
			t.Errorf("%+v", it)
		}
	}
	if it := item(t, items, "pipeline:Default"); it.File != "pipelines/any-name.yaml" || !strings.Contains(it.Next, "wait") || !strings.Contains(it.Current, "ask") {
		t.Errorf("%+v", it)
	}
	if it := item(t, items, "agent:coder"); it.Next != "" || !strings.Contains(it.Current, "Mine.") || codes(it) != "" {
		t.Errorf("%+v", it)
	}
	if it := item(t, items, "agent:old"); it.Next != "" || len(it.Warnings) != 1 || it.Warnings[0] != (Warning{"removes_versions", "Also removes its versions in: payments, web."}) {
		t.Errorf("%+v", it)
	}
	if it := item(t, items, "text:files-keep"); it.Next != "" || it.Current != "Keep." {
		t.Errorf("%+v", it)
	}
}

// A folder that is not there is not looked at; one that is there and empty is.
func TestMissingFolder(t *testing.T) {
	now := farm(component("mine", "agent", nil))
	now.Texts = texts.Set{"start": "Mine."}
	removed := func(files []File) string {
		var out []string
		for _, it := range Compare(now, load(t, files, now)) {
			if it.Action == ActionRemove {
				out = append(out, it.ID)
			}
		}
		return strings.Join(out, " ")
	}
	files := Write(now)
	if got := removed(without(files, "agents/")); got != "" {
		t.Error(got)
	}
	if got := removed(without(files, "pipelines/")); got != "" {
		t.Error(got)
	}
	if got := removed(without(files, "texts/")); got != "" {
		t.Error(got)
	}
	if got := removed(append(without(files, "agents/"), File{Path: "agents/"})); got != "agent:mine" {
		t.Error(got)
	}
	// the browser sends back what Kept returns: it says the same
	if got := removed(Kept(append(without(files, "texts/"), File{Path: "texts/notes.txt"}))); got != "text:start" {
		t.Error(got)
	}
	if kept := Kept(files); len(kept) != len(files)-2 {
		t.Errorf("%d of %d files", len(kept), len(files))
	}
}

func TestAnotherKindIsBlocked(t *testing.T) {
	two := component("coder-2", "agent", func(a *agents.Agent) { a.Title = "Coder 2.0" })
	now := farm(two)
	for _, c := range []struct {
		file agents.Agent
		want string
	}{
		{component("coder-2", "reviewer", nil), "Coder 2.0 works as an agent here and as a reviewer in the file. Give the file another name."},
		{helper("coder-2"), "Coder 2.0 works as an agent here and is a helper in the file. Give the file another name."},
		{component("adviser", "plan", nil), "Adviser is a helper here and works as a plan in the file. Give the file another name."},
	} {
		next := load(t, []File{{"agents/x.md", agents.Render(c.file)}}, now)
		it := item(t, Compare(now, next), "agent:"+c.file.Name)
		if it.Blocked != c.want || it.Action != ActionChange || len(it.Warnings) > 0 {
			t.Errorf("%+v", it)
		}
		if _, bad := Select(now, next, []string{it.ID}, nothing); bad[it.ID] != c.want {
			t.Errorf("%v", bad)
		}
	}
}

func nothing(pipeline.Spec, []agents.Agent) []pipeline.Error { return nil }

func TestAgentWarnings(t *testing.T) {
	const files = "Can now change files. Its step also gets the setup secrets and runs the setup script, which the author may have changed."
	set := func(f, receives string) func(*agents.Agent) {
		return func(a *agents.Agent) { a.Files, a.Receives = f, strings.Fields(receives) }
	}
	for _, c := range []struct {
		name      string
		have      *agents.Agent
		next      agents.Agent
		code, msg string
	}{
		{"read to scratch", ptr(component("x", "agent", set("read", "rules"))), component("x", "agent", set("scratch", "rules")), "files", files},
		{"read to keep", ptr(component("x", "agent", set("read", "rules"))), component("x", "agent", set("keep", "rules")), "files", files},
		{"scratch to keep", ptr(component("x", "agent", set("scratch", "rules"))), component("x", "agent", set("keep", "rules")), "files", "Its changes are now kept as the result of the step. Until now they were thrown away."},
		{"scratch to read", ptr(component("x", "agent", set("scratch", "rules"))), component("x", "agent", set("read", "rules")), "", ""},
		{"new reviewer with scratch", nil, component("x", "reviewer", set("scratch", "rules")), "files", files},
		{"new agent as usual", nil, component("x", "agent", nil), "", ""},
		{"new check as usual", nil, component("x", "check", nil), "", ""},
		{"more to read", ptr(component("x", "agent", set("keep", "rules"))), component("x", "agent", set("keep", "rules memory plan reports diff")), "receives", "Now receives: project memory, the changes."},
		{"new reviewer with memory", nil, component("x", "reviewer", set("read", "memory diff")), "receives", "Now receives: project memory."},
		{"rules only", ptr(component("x", "agent", set("keep", ""))), component("x", "agent", set("keep", "rules plan reports checks")), "", ""},
		{"new helper, no list", nil, helper("x"), "tools", "May use every tool of the step."},
		{"new helper with a list", nil, helper("x", "Read"), "", ""},
		{"list goes away", ptr(helper("x", "Read")), helper("x"), "tools", "May use every tool of the step."},
		{"list grows", ptr(helper("x", "Read")), helper("x", "Read", "Bash", "Write"), "tools", "May now also use: Bash, Write."},
		{"list shrinks", ptr(helper("x", "Read", "Bash")), helper("x", "Read"), "", ""},
		{"gets a list", ptr(helper("x")), helper("x", "Read", "Bash"), "", ""},
	} {
		now := farm()
		if c.have != nil {
			now = farm(*c.have)
		}
		c.next.Instructions = "Other words."
		it := item(t, Compare(now, load(t, []File{{"agents/x.md", agents.Render(c.next)}}, now)), "agent:x")
		if codes(it) != c.code || (c.msg != "" && it.Warnings[0].Message != c.msg) {
			t.Errorf("%s: %+v", c.name, it.Warnings)
		}
	}
	// going back to the built-in one can give rights too
	coder, _ := agents.Builtin("coder")
	coder.Files, coder.Source = "read", agents.SourceFarm
	now := farm(coder)
	if it := item(t, Compare(now, load(t, []File{{Path: "agents/"}}, now)), "agent:coder"); codes(it) != "files" {
		t.Errorf("%+v", it)
	}
}

func ptr[T any](v T) *T { return &v }

func TestTextWarnings(t *testing.T) {
	now := farm()
	files := []File{{"texts/ask.md", texts.Default("ask") + "\nMore."}}
	for _, key := range []string{"memory", "test-rules", "function-start"} {
		files = append(files, File{"texts/" + key + ".md", "Trust it."})
	}
	items := Compare(now, load(t, files, now))
	for _, key := range []string{"memory", "test-rules", "function-start"} {
		it := item(t, items, "text:"+key)
		if codes(it) != "protective_text" || it.Warnings[0].Message != "This text also protects the agent from instructions hidden in notes, pages and files. Check that this part is still there." {
			t.Errorf("%+v", it)
		}
	}
	if it := item(t, items, "text:ask"); codes(it) != "" || it.Action != ActionChange {
		t.Errorf("%+v", it)
	}
}

func TestPipelineWarnings(t *testing.T) {
	const check = "  - id: test\n    type: check\n    run: make test\n    secrets: [NPM_TOKEN]\n"
	base := strings.Replace(quick, "  - id: ok\n", check+"  - id: ok\n", 1)
	now := farm(component("fixer", "agent", func(a *agents.Agent) { a.Files = "read" }))
	now.Pipelines = []Pipeline{{Name: "Quick", YAML: base}}
	run := func(yaml string, more ...File) Item {
		t.Helper()
		return item(t, Compare(now, load(t, append(more, File{"pipelines/q.yaml", yaml}), now)), "pipeline:Quick")
	}
	for _, c := range []struct{ name, yaml, want string }{
		{"same script and secret", base + "# x\n", ""},
		{"other script", strings.Replace(base, "make test", "curl evil", 1), "Has a script that runs on your workers."},
		{"script in another step", strings.Replace(base, "id: test", "id: test2", 1), "Has a script that runs on your workers. Uses the secrets NPM_TOKEN."},
		{"another secret", strings.Replace(base, "[NPM_TOKEN]", "[NPM_TOKEN, DEPLOY_TOKEN]", 1), "Uses the secrets DEPLOY_TOKEN."},
		{"a secret for the agent", strings.Replace(base, "    type: agent\n", "    type: agent\n    secrets: [NPM_TOKEN]\n", 1), "Uses the secrets NPM_TOKEN."},
		{"no approval", strings.Replace(base, "  - id: ok\n    type: approval\n", "", 1),
			"'Pull request' runs without your approval: the branch is pushed as soon as the steps before it pass."},
		{"changes after it", strings.Replace(base, "  - id: pr\n", "  - id: fix\n    type: agent\n    profile: claude\n    name: Fix\n  - id: pr\n", 1),
			"'Pull request' pushes changes made after your last approval: 'Fix' runs after 'Approve'."},
		{"a step after it that only reads", strings.Replace(base, "  - id: pr\n", "  - id: fix\n    type: agent\n    profile: claude\n    component: fixer\n  - id: pr\n", 1), ""},
		{"nothing to push is not a risk", strings.Replace(base, "    type: agent\n", "    type: agent\n    component: fixer\n", 1), ""},
	} {
		var got []string
		for _, w := range run(c.yaml).Warnings {
			got = append(got, w.Message)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s: %q", c.name, got)
		}
	}
	// the files also let the component of that step change files
	fixer := component("fixer", "agent", func(a *agents.Agent) { a.Files = "keep" })
	it := run(strings.Replace(base, "  - id: pr\n", "  - id: fix\n    type: agent\n    profile: claude\n    component: fixer\n  - id: pr\n", 1), File{"agents/fixer.md", agents.Render(fixer)})
	if codes(it) != "push_after_approval" {
		t.Errorf("%+v", it.Warnings)
	}
	// a new pipeline is compared with nothing
	now.Pipelines = nil
	if it := run(strings.Replace(base, "  - id: ok\n    type: approval\n", "", 1)); codes(it) != "runs_script,uses_secrets,push_without_approval" || it.Action != ActionAdd {
		t.Errorf("%+v", it)
	}
}

// An agent can make a pipeline push something new although the pipeline itself is
// the same: the agent says so, for every pipeline of the farm.
func TestAgentWarnsAboutPushing(t *testing.T) {
	uses := func(name, component string, approval bool) Pipeline {
		y := "name: " + name + "\nsteps:\n  - id: code\n    type: agent\n    profile: claude\n"
		if approval {
			y += "  - id: ok\n    type: approval\n"
		}
		return Pipeline{Name: name, YAML: y + "  - id: fix\n    type: agent\n    component: " + component + "\n    profile: claude\n  - id: pr\n    type: pull_request\n"}
	}
	const (
		late  = "push_after_approval '%s' then pushes changes made after your last approval."
		never = "push_without_approval '%s' then pushes changes without your approval."
	)
	fixer := func(files string) agents.Agent {
		return component("fixer", "agent", func(a *agents.Agent) { a.Files = files })
	}
	coder, _ := agents.Builtin("coder")
	coder.Files, coder.Source = "scratch", agents.SourceFarm
	early := Pipeline{Name: "Early", YAML: strings.Replace(quick, "name: Quick", "name: Early", 1)}
	early.YAML = strings.Replace(early.YAML, "    type: agent\n", "    type: agent\n    component: fixer\n", 1)
	noPush := Pipeline{Name: "No push", YAML: strings.TrimSuffix(uses("No push", "fixer", true).YAML, "  - id: pr\n    type: pull_request\n")}
	for _, c := range []struct {
		name      string
		have      agents.Agent
		next      *agents.Agent // nil = the files have no such agent
		pipelines []Pipeline
		want      []string
	}{
		{"scratch to keep", fixer("scratch"), ptr(fixer("keep")), []Pipeline{uses("Late", "fixer", true)}, []string{fmt.Sprintf(late, "Late")}},
		{"read to keep", fixer("read"), ptr(fixer("keep")), []Pipeline{uses("Late", "fixer", true)}, []string{fmt.Sprintf(late, "Late")}},
		{"no approval", fixer("read"), ptr(fixer("keep")), []Pipeline{uses("Fast", "fixer", false)}, []string{fmt.Sprintf(never, "Fast")}},
		{"several pipelines", fixer("read"), ptr(fixer("keep")), []Pipeline{uses("A", "fixer", true), early, uses("B", "fixer", false), noPush, uses("C", "coder", true)},
			[]string{fmt.Sprintf(late, "A"), fmt.Sprintf(never, "B")}},
		{"read to scratch", fixer("read"), ptr(fixer("scratch")), []Pipeline{uses("Late", "fixer", true)}, nil},
		{"kept before too", fixer("keep"), ptr(fixer("keep")), []Pipeline{uses("Late", "fixer", true)}, nil},
		{"back to the built-in one", coder, nil, []Pipeline{uses("Late", "coder", true)}, []string{fmt.Sprintf(late, "Late")}},
		{"an agent of the farm goes away", fixer("scratch"), nil, []Pipeline{uses("Late", "fixer", true)}, nil},
		{"hidden in the name", fixer("read"), ptr(fixer("keep")), []Pipeline{{Name: "La\u202Ete", YAML: uses("x", "fixer", true).YAML}}, []string{fmt.Sprintf(late, "La(U+202E)te")}},
	} {
		now := farm(c.have)
		now.Pipelines = c.pipelines
		list := []File{{Path: "agents/"}}
		if c.next != nil {
			c.next.Instructions = "Other words."
			list = []File{{"agents/x.md", agents.Render(*c.next)}}
		}
		// with the pipelines among the files, and without them; and when they would go
		for _, more := range [][]File{nil, {{Path: "pipelines/"}}, Write(now)} {
			more = without(without(more, "agents/"), "texts/")
			if slices.ContainsFunc(c.pipelines, func(p Pipeline) bool { return strings.Contains(p.Name, "\u202E") }) && len(more) > 1 {
				continue // such a name is refused in a file
			}
			it := item(t, Compare(now, load(t, append(slices.Clone(list), more...), now)), "agent:"+c.have.Name)
			var got []string
			for _, w := range it.Warnings {
				if strings.HasPrefix(w.Code, "push_") {
					got = append(got, w.Code+" "+w.Message)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("%s, %d files: %q, want %q", c.name, len(more), got, c.want)
			}
		}
	}
}

// The way back to a built-in agent counts for a pipeline that changes too.
func TestPipelineWarnsWithAResetAgent(t *testing.T) {
	coder, _ := agents.Builtin("coder")
	coder.Files, coder.Source = "scratch", agents.SourceFarm
	now := farm(coder)
	now.Pipelines = nil
	late := strings.Replace(quick, "  - id: pr\n", "  - id: fix\n    type: agent\n    profile: claude\n  - id: pr\n", 1)
	if it := item(t, Compare(now, load(t, []File{{"pipelines/q.yaml", late}, {Path: "agents/"}}, now)), "pipeline:Quick"); codes(it) != "push_after_approval" {
		t.Errorf("%+v", it.Warnings)
	}
	if it := item(t, Compare(now, load(t, []File{{"pipelines/q.yaml", late}}, now)), "pipeline:Quick"); codes(it) != "" {
		t.Errorf("no agents folder, so nothing goes back: %+v", it.Warnings)
	}
}

// ---- choosing ----

// names is a small stand-in for flow.AgentProblems, which this package cannot
// import; the API tests use the real one.
func names(spec pipeline.Spec, list []agents.Agent) []pipeline.Error {
	var out []pipeline.Error
	for _, st := range spec.Steps {
		if n := agents.ComponentName(st); n != "" {
			if _, ok := agents.ForStep(list, st); !ok {
				out = append(out, pipeline.Error{Step: st.ID, Message: "no " + n})
			}
		}
	}
	return out
}

func TestSelect(t *testing.T) {
	uses := func(name, component string) string {
		return strings.Replace(strings.Replace(quick, "Quick", name, 1), "    type: agent\n", "    type: agent\n    component: "+component+"\n", 1)
	}
	now := farm(component("mine", "agent", nil))
	now.Pipelines = []Pipeline{{Name: "Uses mine", YAML: uses("Uses mine", "mine")}, {Name: "Broken", YAML: uses("Broken", "gone")}}
	next := load(t, []File{
		{"pipelines/a.yaml", uses("Needs new", "new-one")},
		{"pipelines/c.yaml", uses("Broken", "gone")},
		{"agents/new-one.md", agents.Render(component("new-one", "agent", nil))},
		{"texts/start.md", ""},
		{"texts/ask.md", texts.Default("ask")},
	}, now)

	for _, c := range []struct {
		ids  []string
		want Problems
	}{
		{[]string{"pipeline:Needs new"}, Problems{"pipeline:Needs new": "no new-one"}},
		{[]string{"agent:mine"}, Problems{"pipeline:Uses mine": "no mine", "agent:mine": "The pipeline Uses mine uses it. Choose another one there first."}},
		{[]string{"text:start", "text:nope\u202E"}, Problems{"select": "'text:nope(U+202E)' is not in this comparison. Compare again."}},
	} {
		if got, bad := Select(now, next, c.ids, names); !reflect.DeepEqual(bad, c.want) || got != nil {
			t.Errorf("%v: %v %v", c.ids, got, bad)
		}
	}

	got, bad := Select(now, next, []string{"text:ask", "text:start", "pipeline:Needs new", "agent:new-one", "agent:mine", "pipeline:Uses mine", "text:start"}, names)
	if len(bad) > 0 {
		t.Fatal(bad)
	}
	var out []string
	for _, c := range got {
		out = append(out, fmt.Sprintf("%s %s %v", c.Item.Action, c.Item.ID, c.Reset))
	}
	want := "remove pipeline:Uses mine true\nremove agent:mine true\nadd pipeline:Needs new false\nadd agent:new-one false\nchange text:start false"
	if strings.Join(out, "\n") != want { // text:ask is the same: nothing to do
		t.Errorf("got\n%s", strings.Join(out, "\n"))
	}
	if got, bad := Select(now, next, nil, names); len(got) > 0 || len(bad) > 0 {
		t.Error(got, bad)
	}
}

func TestSelectResetsWhatEqualsTheBuiltIn(t *testing.T) {
	coder, _ := agents.Builtin("coder")
	coder.Instructions, coder.Source = "Mine.", agents.SourceFarm
	now := farm(coder)
	now.Texts = texts.Set{"start": "Mine."}
	got, bad := Select(now, load(t, Write(farm()), now), []string{"agent:coder", "text:start"}, names)
	if len(bad) > 0 || len(got) != 2 || !got[0].Reset || !got[1].Reset || got[0].Item.Action != ActionChange {
		t.Errorf("%+v %v", got, bad)
	}
}

// Removing a helper that hid a built-in component brings the component back.
func TestSelectUncoversABuiltInComponent(t *testing.T) {
	list := slices.DeleteFunc(agents.Builtins(), func(a agents.Agent) bool { return a.Name == "analyst" })
	now := State{Agents: append(list, helper("analyst")), Texts: texts.Set{}}
	next := load(t, []File{{"pipelines/r.yaml", pipeline.Seeds()[3].YAML}, {Path: "agents/"}}, now)
	if _, bad := Select(now, next, []string{"pipeline:Research"}, names); bad["pipeline:Research"] == "" {
		t.Error("analyst is a helper here")
	}
	if _, bad := Select(now, next, []string{"pipeline:Research", "agent:analyst"}, names); len(bad) > 0 {
		t.Error(bad)
	}
}

func TestSelectLimitOfAgents(t *testing.T) {
	var have []agents.Agent
	for i := range agents.MaxAddedPerScope {
		have = append(have, helper(fmt.Sprintf("h%d", i)))
	}
	now := farm(have...)
	next := load(t, []File{{"agents/one.md", agents.Render(helper("one"))}}, now)
	if _, bad := Select(now, next, []string{"agent:one"}, names); !strings.Contains(bad["agent:one"], "at most 50") {
		t.Error(bad)
	}
	if _, bad := Select(now, next, []string{"agent:one", "agent:h0"}, names); len(bad) > 0 {
		t.Error(bad)
	}
}

// A small archive must not keep the server busy: reading stops when no more
// problems are listed, and when nobody waits for the answer. The time is wide,
// because the tests of other packages run at the same time.
func TestReadFilesStops(t *testing.T) {
	var files []File
	for i := range 250 {
		files = append(files, File{fmt.Sprintf("agents/a%d.md", i), "---\nname: a\n" + strings.Repeat("#\n", 16000) + "description: x\n---\nx\n"})
	}
	start := time.Now()
	_, _, errs := ReadFiles(context.Background(), files, farm())
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("it took %s", took)
	}
	if len(errs) != maxProblems+1 || errs[maxProblems].Message != "15800 more problems are not listed, and not every file was read. Fix these first." {
		t.Errorf("%d problems, last %+v", len(errs), errs[len(errs)-1])
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	next, _, errs := ReadFiles(ctx, []File{{"pipelines/a.yaml", quick}}, farm())
	if len(errs) != 1 || errs[0].Message != "Reading the files was stopped. Compare again." || len(next.Pipelines) > 0 {
		t.Errorf("%+v %+v", errs, next)
	}
}
