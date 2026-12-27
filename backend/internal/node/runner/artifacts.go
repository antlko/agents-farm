package runner

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"agent-farm/internal/node/client"
	"agent-farm/internal/protocol"
)

// artifactName is the server's rule (spec 5.8): safe characters, an image extension.
var artifactName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,79}$`)

var (
	pngMagic  = []byte("\x89PNG\r\n\x1a\n")
	jpegMagic = []byte("\xff\xd8\xff")
)

// artifactFile is one screenshot that passed every check.
type artifactFile struct {
	name string
	data []byte
}

// imageMatches reports whether the extension of name agrees with the magic bytes.
func imageMatches(name string, data []byte) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png":
		return bytes.HasPrefix(data, pngMagic)
	case ".jpg", ".jpeg":
		return bytes.HasPrefix(data, jpegMagic)
	}
	return false
}

// collectArtifacts reads the screenshots an agent left in <outDir>/artifacts.
// Everything in there is untrusted:
//   - the folder itself must be a real directory (a symlink to a host folder is
//     refused, and the folder is opened with O_NOFOLLOW);
//   - only regular files directly in it count (no symlinks, no subfolders);
//   - the name, the size and the magic bytes must be right, at most
//     protocol.MaxArtifacts files and protocol.MaxArtifactsTotal bytes.
//
// A bad file is skipped and explained through logf; this never returns an error.
func collectArtifacts(outDir string, logf func(string)) []artifactFile {
	dir := filepath.Join(outDir, protocol.DirArtifacts)
	fi, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		logf("[farm] Screenshots were not read: " + err.Error())
		return nil
	}
	if !fi.IsDir() { // includes a symlink: Lstat does not follow it
		logf("[farm] The artifacts folder is not a real folder (a link is not followed), so no screenshots were taken.")
		return nil
	}
	d, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		logf("[farm] The artifacts folder cannot be opened safely, so no screenshots were taken.")
		return nil
	}
	defer d.Close()
	entries, err := d.ReadDir(-1)
	if err != nil {
		logf("[farm] Screenshots were not read: " + err.Error())
		return nil
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var out []artifactFile
	var total int64
	for _, e := range entries {
		name := e.Name()
		show := shortName(name)
		switch {
		case !e.Type().IsRegular():
			logf("[farm] Skipped " + show + ": only plain files are taken, not links or folders.")
			continue
		case !artifactName.MatchString(name) || !hasImageExt(name):
			logf("[farm] Skipped " + show + ": the name must use letters, digits, dot, dash or underscore and end in .png, .jpg or .jpeg.")
			continue
		case len(out) >= protocol.MaxArtifacts:
			logf("[farm] Skipped " + show + ": at most " + strconv.Itoa(protocol.MaxArtifacts) + " screenshots are taken.")
			continue
		}
		b, err := ReadOutFile(dir, name, protocol.MaxArtifactBytes)
		if err != nil || b == nil {
			logf("[farm] Skipped " + show + ": it is a link or larger than 5 MB.")
			continue
		}
		if !imageMatches(name, b) {
			logf("[farm] Skipped " + show + ": the content is not a PNG or JPEG image that matches the name.")
			continue
		}
		if total+int64(len(b)) > protocol.MaxArtifactsTotal {
			logf("[farm] Skipped " + show + ": the screenshots together may not exceed 20 MB.")
			continue
		}
		total += int64(len(b))
		out = append(out, artifactFile{name, b})
	}
	return out
}

func hasImageExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg":
		return true
	}
	return false
}

func shortName(n string) string {
	n = protocol.StripLogMark(protocol.CleanText(n))
	return cutUTF8(n, 80)
}

// uploadArtifacts sends the screenshots of an agent step. A failed upload never
// fails the step: it is logged and the rest is still tried (not after a stale attempt).
func (s *Step) uploadArtifacts(ctx context.Context, outDir string) {
	files := collectArtifacts(outDir, s.log.Line)
	for _, f := range files {
		if ctx.Err() != nil {
			return
		}
		err := s.r.Client.PutArtifact(ctx, s.a.StepID, s.a.Attempt, f.name, f.data)
		if err == nil {
			s.log.Line("[farm] Uploaded screenshot " + f.name + ".")
			continue
		}
		if ctx.Err() != nil {
			return
		}
		s.log.Line("[farm] Could not upload " + shortName(f.name) + ": " + s.log.Mask(err.Error()))
		if client.IsStale(err) {
			return
		}
	}
}
