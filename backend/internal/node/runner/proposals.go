package runner

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
)

// Suggestions of the agent for the project memory (spec 7.4). The agent writes
// /farm/out/facts.json or /farm/out/proposals.json; the worker decodes it,
// masks every text, cuts it to the limits and sends it with the result. The
// server checks everything again and shows the user each item to approve.

// Limits of the texts of one suggestion (the server checks them again).
const (
	maxNameBytes     = 64
	maxNoteBytes     = 600
	maxDescChars     = 300
	maxAgentBody     = 16 << 10
	maxModelBytes    = 100
	maxEffortBytes   = 16
	maxToolCount     = 16
	maxToolBytes     = 32
	maxSuggestionLog = 12 // how many skipped items are explained one by one
)

// readProposals returns the suggestions of a step that passed. It never fails
// the step: a file that cannot be read or decoded is one log line.
func (s *Step) readProposals(outDir string) []protocol.Proposal {
	var list []protocol.Proposal
	switch s.a.Proposals {
	case protocol.ProposalsFacts:
		list = s.readFacts(outDir)
	case protocol.ProposalsProject:
		list = s.readProjectProposals(outDir)
	default:
		return nil
	}
	if len(list) == 0 {
		return nil
	}
	noun := "suggestions"
	if len(list) == 1 {
		noun = "suggestion"
	}
	s.log.Line(fmt.Sprintf("[farm] Sent %d %s for the project memory.", len(list), noun))
	return list
}

// cleanField makes one text of a suggestion fit to send: control characters of
// the log format and invalid UTF-8 removed, the characters the server removes
// too (stripHidden) removed, masked, then trimmed. The hidden characters go
// before the last masking: the server removes them again, which would join a
// secret that had one inside it and was left in clear.
func (s *Step) cleanField(t string) string {
	t = s.log.Mask(protocol.StripLogMark(protocol.CleanText(t))) // a secret that holds such a character itself
	return strings.TrimSpace(s.log.Mask(stripHidden(t)))
}

// stripHidden removes what the server removes from a suggestion (flow.hidden):
// control characters except newline and tab, line and paragraph
// separators, bidirectional overrides, tag characters, zero-width marks and the blank letters. Keep the two in step
// (TestHiddenCharactersAreTheSameOnTheWorkerAndTheServer compares them).
func stripHidden(s string) string {
	return strings.Map(func(r rune) rune {
		if hiddenRune(r) {
			return -1
		}
		return r
	}, s)
}

func hiddenRune(r rune) bool {
	switch {
	case r == '\n' || r == '\t':
		return false
	case r < 0x20, r >= 0x7f && r <= 0x9f:
		return true
	case r >= 0x2028 && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
		return true
	case r >= 0xE0000 && r <= 0xE007F, r >= 0xE0100 && r <= 0xE01EF:
		return true
	case r == 0x115F, r == 0x1160, r == 0x17B4, r == 0x17B5, r == 0x3164, r == 0xFFA0:
		return true // blank letters (flow.Invisible)
	case r == 0x200C || r == 0x200D:
		return false // emoji sequences use them
	case r == 0x200B, r == 0x200E, r == 0x200F, r == 0x061C, r == 0x2060, r == 0xFEFF:
		return true
	}
	return !unicode.IsPrint(r) && !unicode.IsSpace(r)
}

// decodeList reads a file the agent wrote as a JSON list. A missing file is
// (nil, false) without a message: the agent had nothing to say.
func (s *Step) decodeList(outDir, name string, max int64) ([]json.RawMessage, bool) {
	b, err := ReadOutFile(outDir, name, max)
	if err != nil {
		s.log.Line("[farm] Ignored " + name + ": " + err.Error())
		return nil, false
	}
	if b == nil {
		return nil, false
	}
	var items []json.RawMessage
	if err := json.Unmarshal(b, &items); err != nil {
		s.log.Line("[farm] Ignored " + name + ": it is not a valid JSON list.")
		return nil, false
	}
	return items, true
}

type rawFact struct {
	Text    string          `json:"text"`
	Updates json.RawMessage `json:"updates"`
}

// readFacts reads facts.json: [{"text": "...", "updates": 12}], at most 3.
func (s *Step) readFacts(outDir string) []protocol.Proposal {
	items, ok := s.decodeList(outDir, protocol.FileFacts, protocol.MaxFactsFileBytes)
	if !ok {
		return nil
	}
	out := []protocol.Proposal{}
	for _, raw := range items {
		var f rawFact
		if json.Unmarshal(raw, &f) != nil {
			continue
		}
		text := s.cleanField(f.Text) // decode, then mask, then cut
		if text == "" {
			continue
		}
		if len(out) >= protocol.MaxFactsPerTask {
			s.log.Line(fmt.Sprintf("[farm] Left out %d notes: at most %d are taken.", len(items)-len(out), protocol.MaxFactsPerTask))
			break
		}
		out = append(out, protocol.Proposal{Kind: protocol.ProposalFact, Body: strings.TrimSpace(cutUTF8(text, protocol.MaxFactBytes)),
			Tools: []string{}, Updates: updatesID(f.Updates)})
	}
	return out
}

// updatesID reads the fact number the note corrects; anything else is "new".
func updatesID(raw json.RawMessage) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

type rawProposal struct {
	Kind        string   `json:"kind"`
	Name        string   `json:"name"`
	Path        string   `json:"path"`
	Body        string   `json:"body"`
	Note        string   `json:"note"`
	Description string   `json:"description"`
	Model       string   `json:"model"`
	Effort      string   `json:"effort"`
	Tools       []string `json:"tools"`
}

// readProjectProposals reads proposals.json of a project function.
func (s *Step) readProjectProposals(outDir string) []protocol.Proposal {
	items, ok := s.decodeList(outDir, protocol.FileProposals, protocol.MaxProposalsFileBytes)
	if !ok {
		return nil
	}
	out := []protocol.Proposal{}
	total, skipped, left := 0, 0, 0
	seenPath := map[string]bool{}
	note := func(format string, args ...any) {
		skipped++
		if skipped <= maxSuggestionLog {
			s.log.Line("[farm] " + fmt.Sprintf(format, args...))
		}
	}
	for i, raw := range items {
		if len(out) >= protocol.MaxProposals {
			left = len(items) - i
			break
		}
		var r rawProposal
		if err := json.Unmarshal(raw, &r); err != nil {
			note("Skipped suggestion %d: it is not in the expected form.", i+1)
			continue
		}
		p, why := s.buildProposal(r, seenPath)
		if why != "" {
			note("Skipped suggestion %d (%s): %s", i+1, shortName(r.Kind), why)
			continue
		}
		size := proposalSize(p)
		if total+size > protocol.MaxProposalsTotal {
			left = len(items) - i
			break
		}
		total += size
		out = append(out, p)
	}
	if skipped > maxSuggestionLog {
		s.log.Line(fmt.Sprintf("[farm] %d more suggestions were skipped for the same kind of reason.", skipped-maxSuggestionLog))
	}
	if left > 0 {
		s.log.Line(fmt.Sprintf("[farm] Left out %d suggestions: at most %d items and %d KB are taken.", left, protocol.MaxProposals, protocol.MaxProposalsTotal>>10))
	}
	return out
}

func proposalSize(p protocol.Proposal) int {
	n := len(p.Kind) + len(p.Name) + len(p.Body) + len(p.Path) + len(p.Note) + len(p.Description) + len(p.Model) + len(p.Effort)
	for _, t := range p.Tools {
		n += len(t)
	}
	return n
}

var projectKinds = map[string]bool{
	protocol.ProposalRules: true, protocol.ProposalRepoRules: true, protocol.ProposalSkill: true,
	protocol.ProposalAgent: true, protocol.ProposalSetupScript: true,
}

// buildProposal turns one decoded item into a suggestion, or says why not.
func (s *Step) buildProposal(r rawProposal, seenPath map[string]bool) (protocol.Proposal, string) {
	kind := strings.TrimSpace(r.Kind)
	if !projectKinds[kind] {
		return protocol.Proposal{}, "this kind is not accepted here."
	}
	p := protocol.Proposal{Kind: kind, Tools: []string{}}
	p.Note = cutUTF8(s.cleanField(r.Note), maxNoteBytes)
	if kind == protocol.ProposalSkill || kind == protocol.ProposalAgent {
		p.Name = cutUTF8(s.cleanField(r.Name), maxNameBytes)
	}
	if kind == protocol.ProposalAgent {
		p.Description = cutRunes(s.cleanField(r.Description), maxDescChars)
		p.Model = cutUTF8(s.cleanField(r.Model), maxModelBytes)
		p.Effort = cutUTF8(s.cleanField(r.Effort), maxEffortBytes)
		for _, t := range r.Tools {
			if t = cutUTF8(s.cleanField(t), maxToolBytes); t != "" && len(p.Tools) < maxToolCount {
				p.Tools = append(p.Tools, t)
			}
		}
	}
	if strings.TrimSpace(r.Path) != "" {
		return s.importProposal(p, strings.TrimSpace(r.Path), seenPath)
	}
	limit := protocol.MaxImportFileBytes
	if kind == protocol.ProposalAgent {
		limit = maxAgentBody
	}
	p.Body = strings.TrimSpace(cutUTF8(s.cleanField(r.Body), limit))
	switch {
	case kind == protocol.ProposalRepoRules:
		return p, "a copy of a repository file needs its path."
	case p.Body == "":
		return p, "it has no text."
	case kind == protocol.ProposalSkill && !pipeline.SkillNamePattern.MatchString(p.Name):
		return p, "the name must be lowercase letters, digits and dashes."
	case kind == protocol.ProposalAgent && !pipeline.SubagentNamePattern.MatchString(p.Name):
		return p, "the name must be lowercase letters, digits and dashes."
	}
	return p, ""
}

// importProposal reads a repository file for an item with a path (spec 7.4).
func (s *Step) importProposal(p protocol.Proposal, rel string, seenPath map[string]bool) (protocol.Proposal, string) {
	if s.a.Proposals != protocol.ProposalsProject {
		return p, "files are read only for project functions."
	}
	if p.Kind != protocol.ProposalRepoRules && p.Kind != protocol.ProposalSkill && p.Kind != protocol.ProposalAgent {
		return p, "only rules, skills and helpers can be imported from a file."
	}
	name, ok := importableKind(rel, p.Kind)
	if !ok {
		return p, "the path " + shortName(rel) + " is not one of the files that can be imported."
	}
	if seenPath[rel] {
		return p, "the path " + shortName(rel) + " was listed twice."
	}
	b, err := readRepoFile(filepath.Join(s.dir, "repo"), rel)
	if err != nil {
		return p, shortName(rel) + ": " + err.Error()
	}
	seenPath[rel] = true
	p.Path = rel
	if p.Kind != protocol.ProposalRepoRules {
		p.Name = name // the name comes from the folder or the file, never from the agent
	}
	p.Body = strings.TrimSpace(s.cleanField(string(b)))
	if p.Body == "" {
		return p, shortName(rel) + " is empty."
	}
	return p, ""
}

// importPaths are the only repository files an import may read.
var importPaths = []struct {
	re   *regexp.Regexp
	kind string
}{
	{regexp.MustCompile(`^(AGENTS\.md|CLAUDE\.md)$`), protocol.ProposalRepoRules},
	{regexp.MustCompile(`^docs/agents/([^/]+)\.md$`), protocol.ProposalRepoRules},
	{regexp.MustCompile(`^\.claude/skills/([^/]+)/SKILL\.md$`), protocol.ProposalSkill},
	{regexp.MustCompile(`^\.agents/skills/([^/]+)/SKILL\.md$`), protocol.ProposalSkill},
	{regexp.MustCompile(`^\.claude/agents/([^/]+)\.md$`), protocol.ProposalAgent},
}

// importableKind says whether rel is an allowed path for the kind, and the name
// to give a skill or a helper (the folder or the file name).
func importableKind(rel, kind string) (string, bool) {
	if filepath.ToSlash(filepath.Clean(rel)) != rel || strings.ContainsAny(rel, "\\\x00") {
		return "", false
	}
	for _, c := range importPaths {
		m := c.re.FindStringSubmatch(rel)
		if m == nil || c.kind != kind {
			continue
		}
		name := ""
		if len(m) > 1 {
			name = m[1]
		}
		switch kind {
		case protocol.ProposalSkill:
			if !pipeline.SkillNamePattern.MatchString(name) {
				return "", false
			}
		case protocol.ProposalAgent:
			if !pipeline.SubagentNamePattern.MatchString(name) {
				return "", false
			}
		case protocol.ProposalRepoRules:
			if name == "." || name == ".." {
				return "", false
			}
			name = ""
		}
		return name, true
	}
	return "", false
}

// readRepoFile reads rel (a path already checked against importPaths) from the
// clone in repo, safely: opened below the clone with os.Root, no link in any
// part of the path, a regular file of at most protocol.MaxImportFileBytes of
// valid UTF-8. A named pipe is refused before it is opened, so nothing blocks.
func readRepoFile(repo, rel string) ([]byte, error) {
	root, err := os.OpenRoot(repo)
	if err != nil {
		return nil, errors.New("the repository is not readable.")
	}
	defer root.Close()
	parts := strings.Split(rel, "/")
	for i := range parts {
		sub := strings.Join(parts[:i+1], "/")
		fi, err := root.Lstat(sub)
		switch {
		case errors.Is(err, os.ErrNotExist):
			return nil, errors.New("the file does not exist.")
		case err != nil:
			return nil, errors.New("the path cannot be read safely.")
		case fi.Mode()&os.ModeSymlink != 0:
			return nil, errors.New("a link is not followed.")
		case i < len(parts)-1 && !fi.IsDir():
			return nil, errors.New("a part of the path is not a folder.")
		case i == len(parts)-1:
			if !fi.Mode().IsRegular() {
				return nil, errors.New("it is not a plain file.")
			}
			if fi.Size() > protocol.MaxImportFileBytes {
				return nil, fmt.Errorf("it is larger than %d KB.", protocol.MaxImportFileBytes>>10)
			}
		}
	}
	f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errors.New("it cannot be opened safely.")
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, errors.New("it is not a plain file.")
	}
	b, err := io.ReadAll(io.LimitReader(f, protocol.MaxImportFileBytes+1))
	if err != nil {
		return nil, errors.New("it cannot be read.")
	}
	if len(b) > protocol.MaxImportFileBytes {
		return nil, fmt.Errorf("it is larger than %d KB.", protocol.MaxImportFileBytes>>10)
	}
	if !utf8.Valid(b) {
		return nil, errors.New("it is not valid UTF-8 text.")
	}
	return b, nil
}

// cutRunes cuts s to at most n characters.
func cutRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
