// Package questions parses the agent's question.md into structured questions
// (spec 5.2). Parse is a pure function.
package questions

import (
	"regexp"
	"strings"

	"agent-farm/internal/api/dto"
)

var (
	optionsLine = regexp.MustCompile(`(?i)^\s*(?:\*\*|__)?options(?:\*\*|__)?\s*:?\s*(?:\*\*|__)?\s*$`)
	listItem    = regexp.MustCompile(`^\s*(?:[-*+]|\d{1,3}[.)])\s+(.*)$`)
	// The escaped alternatives are the Russian for "I recommend" and "recommended".
	recommended = regexp.MustCompile(`(?i)\s*\((?:recommended|\x{0440}\x{0435}\x{043a}\x{043e}\x{043c}\x{0435}\x{043d}\x{0434}\x{0443}\x{044e}|\x{0440}\x{0435}\x{043a}\x{043e}\x{043c}\x{0435}\x{043d}\x{0434}\x{0443}\x{0435}\x{0442}\x{0441}\x{044f})\)\s*$`)
	fenceStart  = regexp.MustCompile("^\\s*(```+|~~~+)")
)

// Parse splits question.md into questions. Blank text gives no questions.
func Parse(md string) []dto.Question {
	md = strings.ReplaceAll(strings.ReplaceAll(md, "\r\n", "\n"), "\r", "\n")
	if strings.TrimSpace(md) == "" {
		return []dto.Question{}
	}
	lines := strings.Split(md, "\n")

	// find headings outside code fences
	var heads []int
	fence := ""
	for i, l := range lines {
		if m := fenceStart.FindStringSubmatch(l); m != nil {
			mark := m[1][:1]
			switch {
			case fence == "":
				fence = mark
			case fence == mark:
				fence = ""
			}
			continue
		}
		if fence == "" && strings.HasPrefix(l, "## ") {
			heads = append(heads, i)
		}
	}

	if len(heads) == 0 {
		return []dto.Question{single(md)}
	}

	preamble := strings.TrimSpace(strings.Join(lines[:heads[0]], "\n"))
	var qs []dto.Question
	for n, h := range heads {
		end := len(lines)
		if n+1 < len(heads) {
			end = heads[n+1]
		}
		q := parseBlock(lines[h][3:], lines[h+1:end])
		qs = append(qs, q)
	}
	if preamble != "" {
		qs[0].Details = joinText(preamble, qs[0].Details)
	}
	if len(qs) > dto.MaxAnswerQuestions {
		var rest []string
		for n := dto.MaxAnswerQuestions; n < len(heads); n++ {
			end := len(lines)
			if n+1 < len(heads) {
				end = heads[n+1]
			}
			rest = append(rest, strings.TrimSpace(strings.Join(lines[heads[n]:end], "\n")))
		}
		last := &qs[dto.MaxAnswerQuestions-1]
		last.Details = joinText(last.Details, strings.Join(rest, "\n\n"))
		qs = qs[:dto.MaxAnswerQuestions]
	}
	return qs
}

func joinText(a, b string) string {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + "\n\n" + b
}

func parseBlock(heading string, body []string) dto.Question {
	q := dto.Question{Title: Title(heading), Options: []string{}}
	var details []string
	for i := 0; i < len(body); i++ {
		if !optionsLine.MatchString(body[i]) {
			details = append(details, body[i])
			continue
		}
		// the list that follows; blank lines between items are allowed
		j := i + 1
		var opts []string
		last := i
		for ; j < len(body); j++ {
			if strings.TrimSpace(body[j]) == "" {
				continue
			}
			m := listItem.FindStringSubmatch(body[j])
			if m == nil {
				break
			}
			opts = append(opts, strings.TrimSpace(m[1]))
			last = j
		}
		if len(opts) == 0 {
			details = append(details, body[i])
			continue
		}
		for _, o := range opts {
			rec := recommended.MatchString(o)
			o = strings.TrimSpace(recommended.ReplaceAllString(o, ""))
			if o == "" {
				continue
			}
			if rec && q.Recommended == nil {
				idx := len(q.Options)
				q.Recommended = &idx
			}
			q.Options = append(q.Options, o)
		}
		i = last
	}
	q.Details = strings.TrimSpace(strings.Join(details, "\n"))
	return q
}

func single(md string) dto.Question {
	first := ""
	for _, l := range strings.Split(md, "\n") {
		if strings.TrimSpace(l) != "" {
			first = l
			break
		}
	}
	q := dto.Question{Title: Title(first), Options: []string{}}
	text := strings.TrimSpace(md)
	if strings.TrimSpace(first) != text {
		q.Details = text
	}
	return q
}

// Title strips markdown marks from a heading and cuts it to 80 characters.
func Title(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimLeft(s, "#> ")
	s = strings.TrimSpace(s)
	s = strings.NewReplacer("**", "", "__", "", "`", "", "*", "").Replace(s)
	s = strings.TrimSpace(strings.TrimRight(s, "#"))
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > dto.QuestionTitleMax {
		s = strings.TrimSpace(string(r[:dto.QuestionTitleMax]))
	}
	return s
}
