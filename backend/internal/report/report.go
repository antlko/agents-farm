// Package report parses the agent's report.md (spec 5.3). Both functions are
// pure.
package report

import (
	"regexp"
	"strings"

	"agent-farm/internal/api/dto"
)

var fenceStart = regexp.MustCompile("^\\s*(```+|~~~+)")

// Report is a parsed report.
type Report struct {
	Title   string
	Body    string // everything after the title and before "## Details"
	Details string // the text of the "## Details" section
}

type line struct {
	text    string
	inFence bool
}

func split(md string) []line {
	md = strings.ReplaceAll(strings.ReplaceAll(md, "\r\n", "\n"), "\r", "\n")
	raw := strings.Split(md, "\n")
	out := make([]line, len(raw))
	fence := ""
	for i, l := range raw {
		out[i] = line{text: l}
		if m := fenceStart.FindStringSubmatch(l); m != nil {
			mark := m[1][:1]
			out[i].inFence = true
			switch {
			case fence == "":
				fence = mark
			case fence == mark:
				fence = ""
			}
			continue
		}
		out[i].inFence = fence != ""
	}
	return out
}

func isH(l line, level int) bool {
	return !l.inFence && strings.HasPrefix(l.text, strings.Repeat("#", level)+" ")
}

func headText(l string) string { return strings.TrimSpace(strings.TrimLeft(l, "#")) }

func isDetails(l line) bool { return isH(l, 2) && strings.EqualFold(headText(l.text), "details") }

// Parse reads the title (the first "# ..." line, at most 70 characters, else
// fallbackTitle), the body and the Details section.
func Parse(md, fallbackTitle string) Report {
	ls := split(md)
	r := Report{Title: cut(fallbackTitle)}
	start := 0
	for i, l := range ls {
		if isH(l, 1) {
			if t := clean(headText(l.text)); t != "" {
				r.Title = cut(t)
			}
			start = i + 1
			break
		}
	}
	end := len(ls)
	for i := start; i < len(ls); i++ {
		if isDetails(ls[i]) {
			end = i
			var d []string
			for j := i + 1; j < len(ls); j++ {
				if isH(ls[j], 1) || isH(ls[j], 2) {
					break
				}
				d = append(d, ls[j].text)
			}
			r.Details = strings.TrimSpace(strings.Join(d, "\n"))
			break
		}
	}
	var b []string
	for _, l := range ls[start:end] {
		b = append(b, l.text)
	}
	r.Body = strings.TrimSpace(strings.Join(b, "\n"))
	return r
}

// Section returns the text of the "## name" section (case-insensitive), up to
// the next heading of level 1 or 2; "" when absent.
func Section(md, name string) string {
	ls := split(md)
	for i, l := range ls {
		if !isH(l, 2) || !strings.EqualFold(clean(headText(l.text)), name) {
			continue
		}
		var out []string
		for _, n := range ls[i+1:] {
			if isH(n, 1) || isH(n, 2) {
				break
			}
			out = append(out, n.text)
		}
		return strings.TrimSpace(strings.Join(out, "\n"))
	}
	return ""
}

func clean(s string) string {
	s = strings.NewReplacer("**", "", "__", "", "`", "", "*", "").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

func cut(s string) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) > dto.ReportTitleMax {
		return strings.TrimSpace(string(r[:dto.ReportTitleMax]))
	}
	return s
}
