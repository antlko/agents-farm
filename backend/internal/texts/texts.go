// Package texts holds the shared texts: what the farm adds to prompts around a
// component's own instructions. The built-in texts live
// here, in code; the table shared_texts holds only what the user changed. The
// prompt builder, the dashboard API, the project functions and the farm files
// all read them from this package.
package texts

import (
	"fmt"
	"slices"
	"strings"
)

// Keys of the shared texts.
const (
	KeyStart           = "start"
	KeyMemory          = "memory"
	KeySkillsRequired  = "skills-required"
	KeySkillsOffered   = "skills-offered"
	KeyServices        = "services"
	KeyFilesKeep       = "files-keep"
	KeyFilesRead       = "files-read"
	KeyFilesScratch    = "files-scratch"
	KeyAsk             = "ask"
	KeyAskPlan         = "ask-plan"
	KeyCannotAsk       = "cannot-ask"
	KeyHelpers         = "helpers"
	KeyReportsNote     = "reports-note"
	KeyWorkDone        = "work-done"
	KeyFinish          = "finish"
	KeyFinishText      = "finish-text"
	KeyFinishPlan      = "finish-plan"
	KeyVerdictReview   = "verdict-review"
	KeyVerdictTest     = "verdict-test"
	KeyTestRules       = "test-rules"
	KeyTestScript      = "test-script"
	KeyTestBrowser     = "test-browser"
	KeyFacts           = "facts"
	KeyFactsFormat     = "facts-format"
	KeyFunctionStart   = "function-start"
	KeyFunctionSetup   = "function-setup"
	KeyFunctionAnalyse = "function-analyse"
)

// Placeholders the prompt builder replaces with a list it makes. Other braces
// in a text stay as they are.
const (
	SkillsPlaceholder   = "{skills}"
	HelpersPlaceholder  = "{helpers}"
	ServicesPlaceholder = "{services}"
)

// MaxBytes is the size limit of one text.
const MaxBytes = 16 << 10

// Token is a piece of a text the program depends on, with the reason in words
// that fit after the token: "/farm/out/report.md (the farm reads ...)".
type Token struct {
	Text string
	Why  string
}

// Text is one shared text.
type Text struct {
	Key        string
	Group      string // heading of the list on the page
	Title      string
	When       string // "Steps whose changes are kept.": printed after "Used in:"
	Default    string // the built-in text, without a line break at its end
	Required   []Token
	MayBeEmpty bool
}

// Find returns the text with the key.
func Find(key string) (Text, bool) {
	for _, t := range All {
		if t.Key == key {
			return t, true
		}
	}
	return Text{}, false
}

// Default returns the built-in text of a key ("" for an unknown one).
func Default(key string) string {
	t, _ := Find(key)
	return t.Default
}

// Check returns the tokens the program needs that body lacks. An empty body of
// a text that may not be empty lacks all of them; Problem has the words for it.
func Check(key, body string) []Token {
	t, ok := Find(key)
	if !ok {
		return nil
	}
	var missing []Token
	for _, tok := range t.Required {
		if !strings.Contains(body, tok.Text) {
			missing = append(missing, tok)
		}
	}
	return missing
}

// Problem says why body cannot be saved for key, in words for the user, or ""
// when it can: it is too long, empty, or lacks a token.
func Problem(key, body string) string {
	t, ok := Find(key)
	switch {
	case !ok:
		return "There is no shared text '" + key + "'."
	case len(body) > MaxBytes:
		return fmt.Sprintf("The text is too long (at most %d KB).", MaxBytes>>10)
	case strings.TrimSpace(body) == "" && !t.MayBeEmpty:
		return "The text cannot be empty. Write it or reset it to the built-in text."
	}
	missing := Check(key, body)
	if len(missing) == 0 {
		return ""
	}
	parts := make([]string, len(missing))
	for i, m := range missing {
		parts[i] = "`" + m.Text + "` (" + m.Why + ")"
	}
	return "The farm needs these words in the text: " + strings.Join(parts, ", ") + ". Put them back or reset the text."
}

// Set holds what the user changed: key to text. A nil Set is the built-in texts.
type Set map[string]string

// Get returns the user's text, else the built-in one. A changed text that lacks
// something this version of the farm needs is not used: the program could not
// work with it. The result has no line breaks at its end.
func (s Set) Get(key string) string {
	if body, ok := s[key]; ok && Problem(key, body) == "" {
		return strings.TrimRight(body, "\r\n")
	}
	return Default(key)
}

// Outdated lists the changed texts, in display order, that Get does not use
// because they lack something this version of the farm needs.
func (s Set) Outdated() []string {
	out := []string{}
	for _, t := range All {
		if body, ok := s[t.Key]; ok && Problem(t.Key, body) != "" {
			out = append(out, t.Key)
		}
	}
	return out
}

// Keys returns the keys in display order.
func Keys() []string {
	out := make([]string, len(All))
	for i, t := range All {
		out[i] = t.Key
	}
	return out
}

// Protective reports whether the text also protects the agent from instructions
// hidden in notes, pages and files, so a change of it deserves a second look.
func Protective(key string) bool {
	return slices.Contains([]string{KeyMemory, KeyTestRules, KeyFunctionStart}, key)
}
