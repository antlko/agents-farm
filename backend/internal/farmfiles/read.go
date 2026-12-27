package farmfiles

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"agent-farm/internal/agents"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/texts"
)

// Limits of what is loaded. The size of one file is the limit of its kind.
const (
	MaxEntries    = 500     // files and folders of an archive, or of one folder of a repository
	MaxTotalBytes = 8 << 20 // all files together, counted while they are read
	maxProblems   = 200     // problems listed; a broken file can have one on every line
	maxMessage    = 1000    // characters of one message; it may quote the file
)

const (
	msgManyEntries = "There are too many files (at most 500)."
	msgTotal       = "The files are too large together (at most 8 MB)."
	msgLink        = "This is a link. Replace it with the file it points to."
)

// problems collects what is wrong with the files. A message may quote what
// somebody else wrote, so it is made safe to show first.
type problems struct {
	list    []agents.FileError
	more    int
	stopped bool // the files after that were not read
}

func (p *problems) add(file string, line int, field, message string) {
	if len(p.list) >= maxProblems {
		p.more++
		return
	}
	p.list = append(p.list, agents.FileError{File: clean(file), Line: line, Field: clean(field), Message: clean(message)})
}

// done returns the list, never nil.
func (p *problems) done() []agents.FileError {
	out := append([]agents.FileError{}, p.list...)
	if p.more > 0 {
		msg := fmt.Sprintf("%d more problems are not listed", p.more)
		if p.stopped {
			msg += ", and not every file was read"
		}
		out = append(out, agents.FileError{Message: msg + ". Fix these first."})
	}
	return out
}

// clean makes a text safe to show: a hidden character becomes its number, the
// text one line of a sensible length.
func clean(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range strings.ToValidUTF8(s, "\uFFFD") {
		if n++; n > maxMessage {
			b.WriteString("...")
			break
		}
		switch {
		case r == '\n' || r == '\t':
			b.WriteByte(' ')
		case protocol.Hidden(r):
			fmt.Fprintf(&b, "(U+%04X)", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

var driveLetter = regexp.MustCompile(`^[A-Za-z]:`)

// pathProblem says what is wrong with the path of a file, or "". Nothing is ever
// written to a disk under such a path; a path with these parts is still a sign
// that the files are not what they seem.
func pathProblem(p string) string {
	if !utf8.ValidString(p) {
		return "The name of this file is not text in UTF-8."
	}
	for _, r := range p {
		if protocol.Hidden(r) || unicode.IsControl(r) {
			return fmt.Sprintf("The name of this file has a hidden character (U+%04X).", r)
		}
	}
	switch {
	case strings.Contains(p, `\`):
		return `The path has a '\'. Use '/' between folders.`
	case strings.HasPrefix(p, "/"):
		return "The path must not start with '/'."
	case driveLetter.MatchString(p):
		return "The path must not start with a drive letter."
	}
	for _, part := range strings.Split(p, "/") {
		switch part {
		case "":
			return "The path has an empty part."
		case ".", "..":
			return "The path must not contain '" + part + "'."
		}
	}
	return ""
}

// FolderProblem says what is wrong with the folder of a repository, or "". The
// empty folder is the top of the repository.
func FolderProblem(folder string) string {
	if folder == "" {
		return ""
	}
	return strings.Replace(pathProblem(folder), "The name of this file", "The name of this folder", 1)
}

// wanted says whether the file with this path is read, and the size limit of its
// kind. Everything else is never opened.
func wanted(path string) (folder string, limit int, ok bool) {
	folder, name, found := strings.Cut(path, "/")
	if !found || strings.Contains(name, "/") || name == readme {
		return "", 0, false
	}
	switch {
	case folder == folderPipelines && (strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml")):
		return folder, pipeline.MaxYAMLBytes, true
	case folder == folderAgents && strings.HasSuffix(name, ".md"):
		return folder, agents.MaxFileBytes, true
	case folder == folderTexts && strings.HasSuffix(name, ".md"):
		return folder, texts.MaxBytes, true
	}
	return "", 0, false
}

// lineBreak is how much longer than its limit a file may be: the farm ends every
// file with a line break, also one that has the full length without it.
const lineBreak = 2

func tooLarge(limit int) string {
	return fmt.Sprintf("The file is too large (at most %d KB).", limit>>10)
}

// folderOf returns which of the three folders a path is in, or "".
func folderOf(path string) string {
	if f, _, ok := strings.Cut(path, "/"); ok && slices.Contains(folders, f) {
		return f
	}
	return ""
}

// ReadZip unpacks an archive in memory. A file that the farm does not read comes
// back with its path only, a folder without files as "agents/". nil files: the
// archive as a whole cannot be used, and the one problem says why. Otherwise the
// problems are about single files, and the others are still returned, so that
// ReadFiles can name what is wrong with them too.
func ReadZip(b []byte) ([]File, []agents.FileError) {
	whole := func(msg string) ([]File, []agents.FileError) { return nil, []agents.FileError{{Message: msg}} }
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) { // the paths are checked below
		return whole("This file is not a ZIP archive, or it is damaged.")
	}
	if len(zr.File) > MaxEntries {
		return whole(msgManyEntries)
	}
	type entry struct {
		path string
		dir  bool
		f    *zip.File
	}
	var p problems
	var list []entry
	for _, f := range zr.File {
		path, dir := strings.CutSuffix(f.Name, "/")
		if msg := pathProblem(path); msg != "" {
			p.add(f.Name, 0, "", msg)
			continue
		}
		if mode := f.Mode(); mode.IsDir() != dir || (!dir && !mode.IsRegular()) {
			if mode&fs.ModeSymlink != 0 {
				p.add(path, 0, "", msgLink)
			} else {
				p.add(path, 0, "", "This is not a regular file.")
			}
			continue
		}
		if leftByMac(path) {
			continue
		}
		list = append(list, entry{path, dir, f})
	}

	// GitHub and most programs pack a folder with its name around the files
	top := ""
	for i, e := range list {
		first, _, inside := strings.Cut(e.path, "/")
		if (!inside && !e.dir) || (i > 0 && first != top) {
			top = ""
			break
		}
		top = first
	}
	if top != "" && !slices.Contains(folders, top) {
		for i := range list {
			list[i].path = strings.TrimPrefix(strings.TrimPrefix(list[i].path, top), "/")
		}
	}

	files := []File{}
	total := 0
	for _, e := range list {
		if e.dir {
			if f := folderOf(e.path + "/"); f != "" && !slices.Contains(files, File{Path: f + "/"}) {
				files = append(files, File{Path: f + "/"})
			}
			continue
		}
		_, limit, ok := wanted(e.path)
		if !ok {
			files = append(files, File{Path: e.path})
			continue
		}
		body, msg := unpack(e.f, limit+lineBreak)
		if total += len(body); total > MaxTotalBytes {
			return whole(msgTotal)
		}
		if msg != "" {
			p.add(e.path, 0, "", msg)
			continue
		}
		files = append(files, File{e.path, string(body)})
	}
	if len(p.list) == 0 && !slices.ContainsFunc(files, func(f File) bool { return folderOf(f.Path) != "" }) {
		return whole("This archive has no pipelines, agents or texts folder.")
	}
	return files, p.done()
}

// leftByMac is true for what the Finder adds to every archive.
func leftByMac(path string) bool {
	return path == "__MACOSX" || strings.HasPrefix(path, "__MACOSX/") || path == ".DS_Store" || strings.HasSuffix(path, "/.DS_Store")
}

// unpack reads one file of at most max bytes. The size in the archive is not
// trusted: it stops after max+1 bytes, whatever the header says.
func unpack(f *zip.File, max int) (body []byte, problem string) {
	if f.Flags&1 != 0 {
		return nil, "The file is protected with a password."
	}
	r, err := f.Open()
	if err != nil {
		return nil, "The file cannot be unpacked."
	}
	defer r.Close()
	body, err = io.ReadAll(io.LimitReader(r, int64(max)+1))
	switch {
	case len(body) > max:
		return body, tooLarge(max)
	case err != nil:
		return body, "The file cannot be unpacked: it is damaged."
	}
	return body, ""
}

// Kept returns the files of a comparison that are needed to apply it: the ones
// that are read, and for a folder without any its name ("agents/"), because a
// folder that does not exist means something else.
func Kept(files []File) []File {
	out := []File{}
	has := map[string]bool{}
	for _, f := range files {
		if folder, _, ok := wanted(f.Path); ok {
			has[folder] = true
			out = append(out, f)
		}
	}
	for _, f := range files {
		if folder := folderOf(f.Path); folder != "" && !has[folder] {
			has[folder] = true
			out = append(out, File{Path: folder + "/"})
		}
	}
	return out
}

// ReadFiles reads files as the state they describe. now is the farm: what a file
// leaves out comes from the built-in agents, and a file that says exactly what the
// farm has already is accepted as it is. It changes nothing, so the farm's own
// download can always be loaded, also when an old text in it lacks something this
// version needs.
//
// The files are untrusted, also when a browser sends them back: paths, number and
// sizes are checked here again. With any problem the state must not be used. It
// stops when more problems are found than are listed, and when ctx ends (that is a
// problem too).
func ReadFiles(ctx context.Context, files []File, now State) (State, []Note, []agents.FileError) {
	next := State{Texts: texts.Set{}, files: map[string]string{}, folders: map[string]bool{}}
	r := reader{now: now, next: &next, notes: []Note{}}
	if len(files) > MaxEntries {
		return next, r.notes, []agents.FileError{{Message: msgManyEntries}}
	}
	total := 0
	for _, f := range files {
		if _, _, ok := wanted(f.Path); ok {
			total += len(f.Body)
		}
	}
	if total > MaxTotalBytes {
		return next, r.notes, []agents.FileError{{Message: msgTotal}}
	}
	seen := map[string]string{}
	outside, inside, example := 0, 0, ""
	for _, f := range files {
		if ctx.Err() != nil {
			return next, r.notes, []agents.FileError{{Message: "Reading the files was stopped. Compare again."}}
		}
		if r.p.more > 0 {
			r.p.stopped = true
			break
		}
		path := strings.TrimSuffix(f.Path, "/")
		if msg := pathProblem(path); msg != "" {
			r.p.add(f.Path, 0, "", msg)
			continue
		}
		fold := strings.ToLower(strings.ToUpper(path))
		if other, ok := seen[fold]; ok {
			msg := "The name differs only in upper and lower case from " + other + ". Rename or remove one of them."
			if other == path {
				msg = "This file is there twice. Remove one of them."
			}
			r.p.add(path, 0, "", msg)
			continue
		}
		seen[fold] = path
		folder := folderOf(f.Path)
		if folder != "" {
			next.folders[folder] = true
		} else if path != f.Path {
			continue // some other folder
		}
		if folder+"/" == f.Path || f.Path == readme || f.Path == folderPipelines+"/"+readme {
			continue
		}
		_, limit, ok := wanted(f.Path)
		switch {
		case !ok && folder == "":
			outside++
			continue
		case !ok:
			if inside++; example == "" {
				example = f.Path
			}
			continue
		case len(f.Body) > limit+lineBreak:
			r.p.add(f.Path, 0, "", tooLarge(limit))
			continue
		}
		r.file(folder, f.Path, f.Body)
	}
	switch n := outside + inside; {
	case inside > 0:
		r.note("", counted(n, "")+" left out: not a pipeline, an agent or a text, for example "+example+".")
	case n > 0:
		r.note("", counted(n, " outside pipelines, agents and texts")+" left out.")
	}
	return next, r.notes, r.p.done()
}

// counted is "1 file<which> was" or "2 files<which> were".
func counted(n int, which string) string {
	if n == 1 {
		return "1 file" + which + " was"
	}
	return fmt.Sprintf("%d files%s were", n, which)
}

type reader struct {
	p     problems
	notes []Note
	now   State
	next  *State
}

func (r *reader) note(file, message string) {
	if len(r.notes) < maxProblems {
		r.notes = append(r.notes, Note{File: clean(file), Message: clean(message)})
	}
}

// claim notes the file of an item; false = another file has the same item.
func (r *reader) claim(kind, name, path string) bool {
	id := kind + ":" + name
	if other, ok := r.next.files[id]; ok {
		r.p.add(path, 0, "name", "The "+kind+" '"+name+"' is also in "+other+". Rename or remove one of them.")
		return false
	}
	r.next.files[id] = path
	return true
}

func (r *reader) file(folder, path, body string) {
	body = lineEnds(body)
	switch folder {
	case folderPipelines:
		for _, p := range r.now.Pipelines {
			if endLine(body) == yamlOf(p) {
				if r.claim(KindPipeline, p.Name, path) {
					r.next.Pipelines = append(r.next.Pipelines, Pipeline{Name: p.Name, YAML: p.YAML})
				}
				return
			}
		}
		if spec := r.pipeline(path, body); spec != nil {
			if name := strings.TrimSpace(spec.Name); r.claim(KindPipeline, name, path) {
				r.next.Pipelines = append(r.next.Pipelines, Pipeline{Name: name, YAML: endLine(body)})
			}
		}
	case folderAgents:
		for _, a := range r.now.Agents {
			if endLine(body) == agents.Render(a) {
				if r.claim(KindAgent, a.Name, path) {
					r.next.Agents = append(r.next.Agents, a)
				}
				return
			}
		}
		if line := badUTF8(body); line > 0 {
			r.p.add(path, line, "", msgUTF8)
			return
		}
		a, notes, errs := agents.Parse(body)
		for _, e := range errs {
			r.p.add(path, e.Line, e.Field, e.Message)
		}
		for _, n := range notes {
			r.note(path, n)
		}
		if len(errs) == 0 && r.claim(KindAgent, a.Name, path) {
			r.next.Agents = append(r.next.Agents, agents.Complete(a, agents.Below(nil, false, a.Name, a.Kind)))
		}
	case folderTexts:
		key := strings.TrimSuffix(strings.TrimPrefix(path, folderTexts+"/"), ".md")
		if _, ok := texts.Find(key); !ok {
			r.p.add(path, 0, "", "There is no shared text '"+key+"'.")
			return
		}
		body = plain(body)
		if body != r.now.text(key) {
			before := len(r.p.list) + r.p.more
			body = r.readable(path, body)
			if msg := texts.Problem(key, body); msg != "" {
				r.p.add(path, 0, "", msg)
			}
			if len(r.p.list)+r.p.more > before {
				return
			}
		}
		if r.claim(KindText, key, path) && body != plain(texts.Default(key)) {
			r.next.Texts[key] = body
		}
	}
}

const msgUTF8 = "This line is not text in UTF-8."

// badUTF8 returns the line of the first byte that is not UTF-8, 0 = none.
func badUTF8(s string) int {
	line := 1
	for i, r := range s {
		if r == utf8.RuneError {
			if _, n := utf8.DecodeRuneInString(s[i:]); n == 1 {
				return line
			}
		}
		if r == '\n' {
			line++
		}
	}
	return 0
}

// utf8 reports bytes that are not UTF-8 and returns the text without them, so that
// the other problems of the file can be found too.
func (r *reader) utf8(path, body string) (valid string, bad bool) {
	line := badUTF8(body)
	if line == 0 {
		return body, false
	}
	r.p.add(path, line, "", msgUTF8)
	return strings.ToValidUTF8(body, "?"), true
}

// readable is utf8, and the same for the characters that nobody sees.
func (r *reader) readable(path, body string) string {
	body, _ = r.utf8(path, body)
	found := false
	line := 0
	for l := range strings.SplitSeq(body, "\n") {
		line++
		if i := strings.IndexFunc(l, protocol.Hidden); i >= 0 {
			c, _ := utf8.DecodeRuneInString(l[i:])
			r.p.add(path, line, "", fmt.Sprintf("There is a hidden character (U+%04X) in this line. Remove it.", c))
			found = true
		}
	}
	if !found {
		return body
	}
	return strings.Map(func(c rune) rune {
		if protocol.Hidden(c) {
			return -1
		}
		return c
	}, body)
}

// pipeline reads the YAML of a pipeline like the editor does; nil = it has a
// problem.
func (r *reader) pipeline(path, body string) *pipeline.Spec {
	body, bad := r.utf8(path, body)
	body, hidden := pipeline.Hidden(body)
	spec, errs := pipeline.Parse(body)
	for _, e := range append(hidden, errs...) {
		r.p.add(path, e.Line, e.Field, e.Message)
	}
	if bad || len(hidden) > 0 {
		return nil
	}
	return spec
}
