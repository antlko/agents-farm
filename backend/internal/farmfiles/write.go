package farmfiles

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"agent-farm/internal/agents"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/texts"
)

// The folders of the farm files.
const (
	folderPipelines = "pipelines"
	folderAgents    = "agents"
	folderTexts     = "texts"
)

var folders = []string{folderPipelines, folderAgents, folderTexts}

// readme is the name of the files the farm writes for people and never reads.
const readme = "README.md"

const readmeText = `# Farm files

This folder describes how an Agent Farm works:

- ` + "`pipelines/`" + `: one YAML file for each pipeline. ` + "`pipelines/README.md`" + ` lists them.
- ` + "`agents/`" + `: one file for each component (the main agent of a step) and each helper.
- ` + "`texts/`" + `: the shared texts that the farm adds to prompts.

To load it, open Pipelines, Files in the dashboard and choose this folder as a ZIP file or its repository. The farm
compares first. Nothing changes before you apply the changes you want.

The files hold the names of secrets, never their values. The farm writes this file and does not read it.
`

// Write returns the whole farm as files, also what nobody changed, so that the
// folder is a full description of it. The YAML of a pipeline is written as it is.
func Write(st State) []File {
	used := map[string]bool{}
	var list []File
	var rows strings.Builder
	for _, p := range st.Pipelines {
		slug := slugOf(p.Name)
		name := slug
		for n := 2; used[name]; n++ {
			name = fmt.Sprintf("%s-%d", slug, n)
		}
		used[name] = true
		what := ""
		if spec, _ := pipeline.Read(p.YAML); spec != nil {
			if what = spec.Description; strings.TrimSpace(what) == "" {
				steps := make([]string, len(spec.Steps))
				for i, s := range spec.Steps {
					steps[i] = s.Name
				}
				what = strings.Join(steps, ", ")
			}
		}
		fmt.Fprintf(&rows, "| %s | %s | [%s.yaml](%s.yaml) |\n", cell(p.Name), cell(what), name, name)
		list = append(list, File{folderPipelines + "/" + name + ".yaml", endLine(p.YAML)})
	}
	index := "# Pipelines\n\nThe farm writes this list from the `description:` line of each file. Change it there, not here.\n\n" +
		"| Pipeline | What it does | File |\n|---|---|---|\n" + rows.String()
	out := append([]File{{readme, readmeText}, {folderPipelines + "/" + readme, index}}, list...)
	for _, a := range st.Agents {
		out = append(out, File{folderAgents + "/" + a.Name + ".md", agents.Render(a)})
	}
	for _, t := range texts.All {
		out = append(out, File{folderTexts + "/" + t.Key + ".md", st.text(t.Key) + "\n"})
	}
	return out
}

// Hash identifies the pipelines, agents and texts of the farm: two states with
// the same hash have the same files.
func (s State) Hash() string {
	b, _ := json.Marshal(Write(s)) // strings: it cannot fail
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// text is the shared text of a key as the user wrote it, also one that this
// version of the farm does not use because it lacks something, else the built-in
// one.
func (s State) text(key string) string {
	if body, ok := s.Texts[key]; ok {
		return plain(body)
	}
	return plain(texts.Default(key))
}

// plain is a shared text without what a file adds to it: line ends of Windows and
// the line break at the end.
func plain(s string) string { return strings.TrimRight(lineEnds(s), "\n") }

// lineEnds turns the line ends of Windows into plain ones. A checkout of a
// repository on Windows has them in every file.
func lineEnds(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

func endLine(s string) string {
	if strings.HasSuffix(s, "\n") {
		return s
	}
	return s + "\n"
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

// slugOf is the file name of a pipeline; a name without a Latin letter or digit
// becomes "pipeline".
func slugOf(name string) string {
	if s := strings.Trim(notSlug.ReplaceAllString(strings.ToLower(name), "-"), "-"); s != "" {
		return s
	}
	return "pipeline"
}

var cellEscapes = strings.NewReplacer(`\`, `\\`, `|`, `\|`, `[`, `\[`, `]`, `\]`, `<`, `&lt;`)

// cell is a text for one cell of a Markdown table.
func cell(s string) string { return cellEscapes.Replace(strings.Join(strings.Fields(s), " ")) }

// Zip packs files into an archive.
func Zip(files []File) ([]byte, error) {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	now := time.Now()
	for _, f := range files {
		h := &zip.FileHeader{Name: f.Path, Method: zip.Deflate, Modified: now}
		h.SetMode(0o644)
		e, err := w.CreateHeader(h)
		if err != nil {
			return nil, err
		}
		if _, err := e.Write([]byte(f.Body)); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
