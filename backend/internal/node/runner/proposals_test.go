package runner

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"agent-farm/internal/protocol"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// proposalStep is a step that asked for suggestions of the given kind.
func proposalStep(t *testing.T, kind string, readOnly bool) (*Step, string) {
	t.Helper()
	e := newEnv(t)
	s := unitStep(t, e, "agent", func(a *protocol.Assignment) { a.Proposals, a.ReadOnly = kind, readOnly })
	return s, filepath.Join(s.dir, "out")
}

func TestFactsAreReadMaskedAndCut(t *testing.T) {
	s, out := proposalStep(t, protocol.ProposalsFacts, false)
	s.log.SetSecrets([]string{"sk-live-SECRETVALUE99"})
	long := strings.Repeat("é", 800) // 1600 bytes
	// the secret is written with \u escapes: only the decoded text can be masked
	writeFile(t, filepath.Join(out, "facts.json"), `[
	 {"text": "Migrations run with make migrate. Key \u0073k-live-SECRETVALUE99 was used.", "updates": 12},
	 {"text": "`+long+`"},
	 {"text": "   "},
	 {"text": "third"}, {"text": "fourth"}, {"text": "fifth"}]`)
	got := s.readProposals(out)
	if len(got) != protocol.MaxFactsPerTask {
		t.Fatalf("at most %d: %+v", protocol.MaxFactsPerTask, got)
	}
	if got[0].Kind != protocol.ProposalFact || got[0].Updates != 12 || strings.Contains(got[0].Body, "SECRETVALUE") || !strings.Contains(got[0].Body, "***") {
		t.Errorf("first: %+v", got[0])
	}
	if len(got[1].Body) > protocol.MaxFactBytes || !strings.HasPrefix(got[1].Body, "éé") || strings.ContainsRune(got[1].Body, '\uFFFD') {
		t.Errorf("the second is cut to %d bytes on a character boundary: %d bytes", protocol.MaxFactBytes, len(got[1].Body))
	}
	if got[2].Body != "third" || got[2].Updates != 0 || got[2].Tools == nil {
		t.Errorf("third: %+v", got[2])
	}
	if l := logText(s); !strings.Contains(l, "Sent 3 suggestions for the project memory.") || !strings.Contains(l, "Left out") {
		t.Errorf("log: %s", l)
	}
	if b, _ := json.Marshal(got); strings.Contains(string(b), "SECRETVALUE") {
		t.Errorf("secret in %s", b)
	}
}

func TestFactsOnlyWhenAsked(t *testing.T) {
	s, out := proposalStep(t, protocol.ProposalsNone, false)
	writeFile(t, filepath.Join(out, "facts.json"), `[{"text":"a note"}]`)
	writeFile(t, filepath.Join(out, "proposals.json"), `[{"kind":"rules","body":"text"}]`)
	if got := s.readProposals(out); got != nil {
		t.Errorf("not asked, nothing is sent: %+v", got)
	}
	f, fout := proposalStep(t, protocol.ProposalsFacts, false)
	writeFile(t, filepath.Join(fout, "proposals.json"), `[{"kind":"rules","body":"text"}]`)
	if got := f.readProposals(fout); got != nil {
		t.Errorf("a normal task reads facts.json only: %+v", got)
	}
}

func TestBadFactsFilesAreOneLogLineNotAFailure(t *testing.T) {
	for name, tc := range map[string]struct {
		setup func(out string)
		log   string
	}{
		"not json":  {func(out string) { writeFile(t, filepath.Join(out, "facts.json"), `not json`) }, "Ignored facts.json: it is not a valid JSON list."},
		"an object": {func(out string) { writeFile(t, filepath.Join(out, "facts.json"), `{"text":"x"}`) }, "Ignored facts.json"},
		"too large": {func(out string) {
			writeFile(t, filepath.Join(out, "facts.json"), strings.Repeat(" ", protocol.MaxFactsFileBytes+1))
		}, "Ignored facts.json"},
		"a link":     {func(out string) { os.Symlink("/etc/passwd", filepath.Join(out, "facts.json")) }, "Ignored facts.json"},
		"a folder":   {func(out string) { os.MkdirAll(filepath.Join(out, "facts.json"), 0o755) }, "Ignored facts.json"},
		"empty list": {func(out string) { writeFile(t, filepath.Join(out, "facts.json"), `[]`) }, ""},
		"no file":    {func(string) {}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			s, out := proposalStep(t, protocol.ProposalsFacts, false)
			tc.setup(out)
			if got := s.readProposals(out); len(got) != 0 {
				t.Errorf("%+v", got)
			}
			if l := logText(s); tc.log != "" && !strings.Contains(l, tc.log) || tc.log == "" && strings.Contains(l, "Ignored") {
				t.Errorf("log %q, want %q", l, tc.log)
			}
		})
	}
}

func TestTheFactNumberMustBeAWholeNumber(t *testing.T) {
	s, out := proposalStep(t, protocol.ProposalsFacts, false)
	writeFile(t, filepath.Join(out, "facts.json"), `[{"text":"a","updates":"12"},{"text":"b","updates":-3},{"text":"c","updates":1.5},{"text":"d","updates":7}]`)
	got := s.readProposals(out)
	if len(got) != 3 || got[0].Updates != 0 || got[1].Updates != 0 || got[2].Updates != 0 {
		t.Fatalf("%+v", got)
	}
	s, out = proposalStep(t, protocol.ProposalsFacts, false)
	writeFile(t, filepath.Join(out, "facts.json"), `[{"text":"d","updates":7}]`)
	if got = s.readProposals(out); len(got) != 1 || got[0].Updates != 7 {
		t.Fatalf("%+v", got)
	}
}

// ---- project functions -----------------------------------------------------------

// A repository with the files "Set up project" may import, and traps.
func importRepo(t *testing.T, s *Step) {
	repo := filepath.Join(s.dir, "repo")
	writeFile(t, filepath.Join(repo, "AGENTS.md"), "# Agents\nRun make check.\n")
	writeFile(t, filepath.Join(repo, ".claude/skills/add-migration/SKILL.md"), "---\nname: add-migration\ndescription: How to add a migration\n---\nSteps.\n")
	writeFile(t, filepath.Join(repo, ".agents/skills/Bad Name/SKILL.md"), "x")
	writeFile(t, filepath.Join(repo, ".claude/agents/db-reviewer.md"), "---\nname: db-reviewer\ndescription: Reviews SQL\ntools: Read, Grep\n---\nYou review SQL.\n")
	writeFile(t, filepath.Join(repo, "docs/agents/testing.md"), "How to test.\n")
	writeFile(t, filepath.Join(repo, "docs/agents/big.md"), strings.Repeat("x", protocol.MaxImportFileBytes+1))
	writeFile(t, filepath.Join(repo, "docs/agents/binary.md"), "ok \xff\xfe broken")
	os.Symlink("/etc/passwd", filepath.Join(repo, "CLAUDE.md"))
	os.Symlink("/etc", filepath.Join(repo, ".claude/skills/linked"))
	os.MkdirAll(filepath.Join(repo, "real"), 0o755)
	writeFile(t, filepath.Join(repo, "real/secret.md"), "outside the list")
}

func writeProposals(t *testing.T, out string, items ...map[string]any) {
	t.Helper()
	b, _ := json.Marshal(items)
	writeFile(t, filepath.Join(out, "proposals.json"), string(b))
}

func TestImportsReadTheFileThemselvesAndRefuseTheRest(t *testing.T) {
	s, out := proposalStep(t, protocol.ProposalsProject, true)
	importRepo(t, s)
	s.log.SetSecrets([]string{"hunter2hunter2"})
	writeFile(t, filepath.Join(s.dir, "repo/docs/agents/leak.md"), "password is hunter2hunter2")
	writeProposals(t, out,
		map[string]any{"kind": "repo_rules", "path": "AGENTS.md", "body": "the agent's own text must be ignored", "note": "exists"},
		map[string]any{"kind": "skill", "path": ".claude/skills/add-migration/SKILL.md", "name": "evil-name"},
		map[string]any{"kind": "agent", "path": ".claude/agents/db-reviewer.md", "name": "other"},
		map[string]any{"kind": "repo_rules", "path": "docs/agents/testing.md"},
		map[string]any{"kind": "repo_rules", "path": "docs/agents/leak.md"},
		map[string]any{"kind": "repo_rules", "path": "CLAUDE.md"},                        // a link
		map[string]any{"kind": "skill", "path": ".claude/skills/linked/SKILL.md"},        // a link in the middle of the path
		map[string]any{"kind": "skill", "path": ".agents/skills/Bad Name/SKILL.md"},      // not a valid skill name
		map[string]any{"kind": "repo_rules", "path": "docs/agents/big.md"},               // over 64 KB
		map[string]any{"kind": "repo_rules", "path": "docs/agents/binary.md"},            // not UTF-8
		map[string]any{"kind": "repo_rules", "path": "real/secret.md"},                   // not on the list
		map[string]any{"kind": "repo_rules", "path": "../../etc/passwd"},                 // outside
		map[string]any{"kind": "repo_rules", "path": "docs/agents/../../real/secret.md"}, // a way around the list
		map[string]any{"kind": "repo_rules", "path": "/etc/passwd"},
		map[string]any{"kind": "rules", "path": "AGENTS.md"},      // only rules files, skills and helpers have a path
		map[string]any{"kind": "skill", "path": "AGENTS.md"},      // the path does not fit the kind
		map[string]any{"kind": "repo_rules", "path": "AGENTS.md"}, // listed twice
		map[string]any{"kind": "repo_rules", "path": "docs/agents/missing.md"},
	)
	got := s.readProposals(out)
	byPath := map[string]protocol.Proposal{}
	for _, p := range got {
		byPath[p.Path] = p
	}
	if len(got) != 5 {
		t.Fatalf("expected the 5 good imports, got %d: %+v\nlog: %s", len(got), got, logText(s))
	}
	if p := byPath["AGENTS.md"]; p.Kind != "repo_rules" || p.Body != "# Agents\nRun make check." || p.Note != "exists" || p.Name != "" {
		t.Errorf("AGENTS.md: %+v", p)
	}
	if p := byPath[".claude/skills/add-migration/SKILL.md"]; p.Kind != "skill" || p.Name != "add-migration" || !strings.Contains(p.Body, "description: How to add") {
		t.Errorf("the skill's name comes from its folder, not from the agent: %+v", p)
	}
	if p := byPath[".claude/agents/db-reviewer.md"]; p.Kind != "agent" || p.Name != "db-reviewer" || !strings.HasPrefix(p.Body, "---\nname: db-reviewer") {
		t.Errorf("the helper's name comes from its file, the whole file is the body: %+v", p)
	}
	if p := byPath["docs/agents/leak.md"]; strings.Contains(p.Body, "hunter2") {
		t.Errorf("an imported file is masked: %+v", p)
	}
	log := logText(s)
	for _, want := range []string{"CLAUDE.md: a link is not followed", "linked", "not one of the files", "larger than 64 KB", "not valid UTF-8"} {
		if !strings.Contains(log, want) {
			t.Errorf("the log does not say %q:\n%s", want, log)
		}
	}
}

// Only a project function imports files. A read-only workspace is not enough: a
// component such as the Analyst has one too.
func TestImportsAreRefusedForAStepThatIsNoProjectFunction(t *testing.T) {
	for _, readOnly := range []bool{true, false} {
		s, out := proposalStep(t, protocol.ProposalsFacts, readOnly)
		importRepo(t, s)
		writeProposals(t, out, map[string]any{"kind": "repo_rules", "path": "AGENTS.md"}, map[string]any{"kind": "rules", "body": "Use make."})
		if got := s.readProposals(out); len(got) != 0 {
			t.Fatalf("a step that was asked for facts sends no suggestions: %+v", got)
		}
		if p, why := s.buildProposal(rawProposal{Kind: "repo_rules", Path: "AGENTS.md"}, map[string]bool{}); why != "files are read only for project functions." || p.Body != "" {
			t.Errorf("read-only %v: %q %+v", readOnly, why, p)
		}
	}
}

func TestWrittenSuggestionsAreCheckedMaskedAndCut(t *testing.T) {
	s, out := proposalStep(t, protocol.ProposalsProject, true)
	s.log.SetSecrets([]string{"tok-SECRET-7777"})
	writeProposals(t, out,
		map[string]any{"kind": "rules", "body": "Build: make build. Token \u0074ok-SECRET-7777.", "note": "n"},
		map[string]any{"kind": "setup_script", "body": "npm ci\n"},
		map[string]any{"kind": "skill", "name": "add-migration", "body": "---\nname: add-migration\n---\nDo it."},
		map[string]any{"kind": "agent", "name": "db-reviewer", "description": strings.Repeat("d", 400), "body": "You review SQL.",
			"tools": []string{"Read", "Grep"}, "model": "claude-haiku-5-5", "effort": "medium"},
		map[string]any{"kind": "fact", "body": "a fact is not a project suggestion"},
		map[string]any{"kind": "wat", "body": "x"},
		map[string]any{"kind": "rules", "body": "   "},
		map[string]any{"kind": "skill", "name": "Bad Name", "body": "x"},
		map[string]any{"kind": "agent", "name": "9x", "body": "x"},
		map[string]any{"kind": "repo_rules", "body": "no path"},
	)
	got := s.readProposals(out)
	if len(got) != 4 {
		t.Fatalf("%d: %+v\n%s", len(got), got, logText(s))
	}
	if strings.Contains(got[0].Body, "SECRET") || !strings.Contains(got[0].Body, "***") {
		t.Errorf("masked after decoding: %q", got[0].Body)
	}
	a := got[3]
	if len([]rune(a.Description)) != 300 || a.Model != "claude-haiku-5-5" || a.Effort != "medium" || len(a.Tools) != 2 {
		t.Errorf("agent: %+v", a)
	}
	for _, p := range got {
		if p.Tools == nil {
			t.Errorf("tools is never null: %+v", p)
		}
	}
}

func TestSuggestionLimits(t *testing.T) {
	s, out := proposalStep(t, protocol.ProposalsProject, true)
	var items []map[string]any
	for i := 0; i < 50; i++ {
		items = append(items, map[string]any{"kind": "rules", "body": fmt.Sprintf("rule %d", i)})
	}
	writeProposals(t, out, items...)
	if got := s.readProposals(out); len(got) != protocol.MaxProposals {
		t.Fatalf("%d", len(got))
	}
	if !strings.Contains(logText(s), "Left out 10 suggestions") {
		t.Errorf("the log says what was left out: %s", logText(s))
	}

	// 768 KB in total: only imports can get there (the file is at most 256 KB),
	// 14 files of 60 KB do not fit, 12 do
	s, out = proposalStep(t, protocol.ProposalsProject, true)
	items = nil
	for i := 0; i < 14; i++ {
		name := fmt.Sprintf("docs/agents/f%02d.md", i)
		writeFile(t, filepath.Join(s.dir, "repo", name), strings.Repeat("a", 60<<10))
		items = append(items, map[string]any{"kind": "repo_rules", "path": name})
	}
	writeProposals(t, out, items...)
	got := s.readProposals(out)
	if len(got) != 12 || !strings.Contains(logText(s), "Left out 2 suggestions") {
		t.Fatalf("%d items; log: %s", len(got), logText(s))
	}
	total := 0
	for _, p := range got {
		total += proposalSize(p)
	}
	if total > protocol.MaxProposalsTotal {
		t.Errorf("%d bytes", total)
	}
	// and a file over 256 KB is not read at all
	s, out = proposalStep(t, protocol.ProposalsProject, true)
	writeFile(t, filepath.Join(out, "proposals.json"), strings.Repeat(" ", protocol.MaxProposalsFileBytes+1))
	if got := s.readProposals(out); len(got) != 0 || !strings.Contains(logText(s), "Ignored proposals.json") {
		t.Errorf("%+v %s", got, logText(s))
	}
}

func TestAMissingImportIsSkippedWithAReason(t *testing.T) {
	s, out := proposalStep(t, protocol.ProposalsProject, true)
	os.MkdirAll(filepath.Join(s.dir, "repo", "docs", "agents"), 0o755)
	writeProposals(t, out, map[string]any{"kind": "repo_rules", "path": "docs/agents/missing.md"})
	if got := s.readProposals(out); len(got) != 0 || !strings.Contains(logText(s), "does not exist") {
		t.Errorf("%+v %s", got, logText(s))
	}
}

func TestReadRepoFileRefusesLinksPipesAndLargeFiles(t *testing.T) {
	repo := t.TempDir()
	writeFile(t, filepath.Join(repo, "AGENTS.md"), "ok")
	if b, err := readRepoFile(repo, "AGENTS.md"); err != nil || string(b) != "ok" {
		t.Fatalf("%q %v", b, err)
	}
	if err := syscall.Mkfifo(filepath.Join(repo, "CLAUDE.md"), 0o644); err != nil {
		t.Skip("no named pipes here:", err)
	}
	done := make(chan error, 1)
	go func() { _, err := readRepoFile(repo, "CLAUDE.md"); done <- err }()
	if err := <-done; err == nil || !strings.Contains(err.Error(), "not a plain file") {
		t.Errorf("a named pipe is refused without being opened: %v", err)
	}
	os.MkdirAll(filepath.Join(repo, "docs"), 0o755)
	os.Symlink(repo, filepath.Join(repo, "docs/agents"))
	if _, err := readRepoFile(repo, "docs/agents/x.md"); err == nil || !strings.Contains(err.Error(), "link") {
		t.Errorf("a link in the folder part: %v", err)
	}
	os.Remove(filepath.Join(repo, "AGENTS.md"))
	outside := filepath.Join(t.TempDir(), "outside.md")
	writeFile(t, outside, "host file")
	os.Symlink(outside, filepath.Join(repo, "AGENTS.md"))
	if _, err := readRepoFile(repo, "AGENTS.md"); err == nil {
		t.Error("a link to a host file is refused")
	}
	if _, err := readRepoFile(filepath.Join(repo, "nope"), "AGENTS.md"); err == nil {
		t.Error("a missing repository")
	}
}

func TestImportPathsAreFixed(t *testing.T) {
	for _, tc := range []struct {
		path, kind string
		ok         bool
	}{
		{"AGENTS.md", "repo_rules", true},
		{"CLAUDE.md", "repo_rules", true},
		{"docs/agents/a.md", "repo_rules", true},
		{"docs/agents/a/b.md", "repo_rules", false},
		{"docs/agents/a.txt", "repo_rules", false},
		{".claude/skills/x/SKILL.md", "skill", true},
		{".agents/skills/x/SKILL.md", "skill", true},
		{".claude/skills/x/y/SKILL.md", "skill", false},
		{".claude/skills/../SKILL.md", "skill", false},
		{".claude/agents/h.md", "agent", true},
		{".claude/agents/H.md", "agent", false},
		{"./AGENTS.md", "repo_rules", false},
		{"AGENTS.md", "skill", false},
		{"src/AGENTS.md", "repo_rules", false},
		{"AGENTS.md\n", "repo_rules", false},
	} {
		if _, ok := importableKind(tc.path, tc.kind); ok != tc.ok {
			t.Errorf("%q as %s: %v, want %v", tc.path, tc.kind, ok, tc.ok)
		}
	}
}
