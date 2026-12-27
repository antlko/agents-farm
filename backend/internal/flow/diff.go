package flow

import (
	"path"
	"strings"

	"agent-farm/internal/api/dto"
)

// IsTestPath is the spec's heuristic: _test.go, .test., .spec., test_*.py, or
// a test|tests|__tests__|e2e path segment.
func IsTestPath(p string) bool {
	base := path.Base(p)
	if strings.HasSuffix(base, "_test.go") || strings.Contains(base, ".test.") || strings.Contains(base, ".spec.") {
		return true
	}
	if strings.HasPrefix(base, "test_") && strings.HasSuffix(base, ".py") {
		return true
	}
	for _, seg := range strings.Split(p, "/") {
		switch seg {
		case "test", "tests", "__tests__", "e2e":
			return true
		}
	}
	return false
}

func unquote(p string) string {
	if len(p) >= 2 && p[0] == '"' && p[len(p)-1] == '"' {
		p = p[1 : len(p)-1]
	}
	return p
}

func stripPrefix(p string) string {
	p = unquote(p)
	if strings.HasPrefix(p, "a/") || strings.HasPrefix(p, "b/") {
		return p[2:]
	}
	return p
}

// ParseDiff splits a `git diff --binary --full-index` patch into files. Each
// file's patch is cut at MaxDiffBytesPerFile on a line boundary.
func ParseDiff(patch []byte) []dto.DiffFile {
	files := []dto.DiffFile{}
	if len(patch) == 0 {
		return files
	}
	lines := strings.Split(string(patch), "\n")
	var cur *dto.DiffFile
	var buf strings.Builder
	inHunk := false
	var oldPath, newPath, renameFrom, renameTo string
	flush := func() {
		if cur == nil {
			return
		}
		switch {
		case renameTo != "":
			cur.Path = renameTo
			o := renameFrom
			cur.OldPath = &o
			cur.Status = dto.FileRenamed
		case newPath != "" && newPath != "/dev/null":
			cur.Path = newPath
		case oldPath != "":
			cur.Path = oldPath
		}
		if cur.Status == dto.FileDeleted && oldPath != "" {
			cur.Path = oldPath
		}
		cur.IsTest = IsTestPath(cur.Path)
		text := buf.String()
		if len(text) > dto.MaxDiffBytesPerFile {
			cut := strings.LastIndex(text[:dto.MaxDiffBytesPerFile], "\n")
			if cut < 0 {
				cut = dto.MaxDiffBytesPerFile
			}
			text, cur.Truncated = text[:cut+1], true
		}
		cur.Patch = text
		files = append(files, *cur)
		cur = nil
	}
	for i, ln := range lines {
		if strings.HasPrefix(ln, "diff --git ") {
			flush()
			buf.Reset()
			inHunk = false
			oldPath, newPath, renameFrom, renameTo = "", "", "", ""
			cur = &dto.DiffFile{Status: dto.FileModified}
			rest := strings.TrimPrefix(ln, "diff --git ")
			if j := strings.Index(rest, " b/"); j > 0 {
				oldPath, newPath = stripPrefix(rest[:j]), stripPrefix(rest[j+1:])
			} else if j := strings.Index(rest, ` "b/`); j > 0 {
				oldPath, newPath = stripPrefix(rest[:j]), stripPrefix(rest[j+1:])
			}
		}
		if cur == nil {
			continue
		}
		last := i == len(lines)-1 && ln == ""
		if !last {
			buf.WriteString(ln)
			buf.WriteByte('\n')
		}
		if inHunk {
			if strings.HasPrefix(ln, "+") {
				cur.Additions++
			} else if strings.HasPrefix(ln, "-") {
				cur.Deletions++
			}
			continue
		}
		switch {
		case strings.HasPrefix(ln, "@@"):
			inHunk = true
		case strings.HasPrefix(ln, "new file mode"):
			cur.Status = dto.FileAdded
		case strings.HasPrefix(ln, "deleted file mode"):
			cur.Status = dto.FileDeleted
		case strings.HasPrefix(ln, "rename from "):
			renameFrom = unquote(strings.TrimPrefix(ln, "rename from "))
		case strings.HasPrefix(ln, "rename to "):
			renameTo = unquote(strings.TrimPrefix(ln, "rename to "))
		case strings.HasPrefix(ln, "--- "):
			if p := stripPrefix(strings.TrimPrefix(ln, "--- ")); p != "/dev/null" {
				oldPath = p
			}
		case strings.HasPrefix(ln, "+++ "):
			if p := stripPrefix(strings.TrimPrefix(ln, "+++ ")); p != "/dev/null" {
				newPath = p
			}
		case strings.HasPrefix(ln, "GIT binary patch"), strings.HasPrefix(ln, "Binary files "):
			cur.Binary = true
		}
	}
	flush()
	return files
}

// TestsChanged reports whether the patch touches a test file.
func TestsChanged(patch []byte) bool {
	for _, f := range ParseDiff(patch) {
		if f.IsTest {
			return true
		}
	}
	return false
}
