package api

import (
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
)

func TestOriginComparison(t *testing.T) {
	same := [][2]string{
		{"https://github.com/a/b", "https://github.com"},
		{"https://www.github.com/a/b", "https://github.com"},
		{"https://GitHub.com:443/a/b", "https://github.com"},
		{"http://127.0.0.1:8080/x", "http://127.0.0.1:8080"},
	}
	for _, c := range same {
		if !sameOrigin(c[0], c[1]) {
			t.Errorf("%v should match", c)
		}
	}
	other := [][2]string{
		{"http://github.com/a/b", "https://github.com"}, // clear text must never get the token
		{"https://github.com:8443/a/b", "https://github.com"},
		{"https://github.com.evil.example/a/b", "https://github.com"},
		{"https://evilgithub.com/a/b", "https://github.com"},
		{"https://gitlab.com/a/b", "https://github.com"},
		{"file:///srv/x", "https://github.com"},
		{"http://127.0.0.1:1/x", "http://127.0.0.1:2"},
		{"", "https://github.com"},
	}
	for _, c := range other {
		if sameOrigin(c[0], c[1]) {
			t.Errorf("%v must not match", c)
		}
	}
}

func TestAccountBaseRules(t *testing.T) {
	ok := map[string][2]string{
		"github empty":    {dto.ProviderGitHub, ""},
		"github slash":    {dto.ProviderGitHub, "https://github.com/"},
		"gitlab https":    {dto.ProviderGitLab, "https://GitLab.com/"},
		"gitlab subpath":  {dto.ProviderGitLab, "https://h.example/gitlab/"},
		"gitlab loopback": {dto.ProviderGitLab, "http://127.0.0.1:8929"},
		"gitlab tailnet":  {dto.ProviderGitLab, "http://100.101.102.103"},
		"gitlab ts.net":   {dto.ProviderGitLab, "http://git.tail1234.ts.net"},
		"gitlab single":   {dto.ProviderGitLab, "http://gitlab"},
		"gitlab 10/8":     {dto.ProviderGitLab, "http://10.1.2.3"},
		"gitlab 192.168":  {dto.ProviderGitLab, "http://192.168.1.5:8080"},
	}
	for name, c := range ok {
		if _, err := normalizeAccountBase(c[0], c[1]); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got, _ := normalizeAccountBase(dto.ProviderGitLab, "https://H.example/gitlab/"); got != "https://h.example/gitlab" {
		t.Errorf("normalised: %q", got)
	}
	bad := map[string][2]string{
		"github other":       {dto.ProviderGitHub, "https://ghe.example.com"},
		"gitlab public http": {dto.ProviderGitLab, "http://gitlab.com"},
		"gitlab 100.63":      {dto.ProviderGitLab, "http://100.63.0.1"},
		"gitlab 172.32":      {dto.ProviderGitLab, "http://172.32.0.1"},
		"user info":          {dto.ProviderGitLab, "https://u:p@gitlab.com"},
		"query":              {dto.ProviderGitLab, "https://gitlab.com/?x=1"},
		"fragment":           {dto.ProviderGitLab, "https://gitlab.com/#x"},
		"empty":              {dto.ProviderGitLab, ""},
		"ftp":                {dto.ProviderGitLab, "ftp://gitlab.com"},
		"provider":           {"gitea", "https://x.example"},
	}
	for name, c := range bad {
		if _, err := normalizeAccountBase(c[0], c[1]); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestSkillDescription(t *testing.T) {
	long := strings.Repeat("é", 300)
	for body, want := range map[string]string{
		"---\ndescription: How we write code\n---\n# Style\n":  "How we write code",
		"---\nname: x\ndescription: \"Quoted one\"\n---\nBody": "Quoted one",
		"---\nname: x\n---\n\n# Style guide\ntext":             "Style guide",
		"\n\nFirst line here\nsecond":                          "First line here",
		"---\nnever closed\ntext":                              "never closed",
		"":                                                     "",
		"description: " + long:                                 "description: " + strings.Repeat("é", 200-len("description: ")),
	} {
		if got := skillDescription(body); got != want {
			t.Errorf("%q: got %q want %q", body, got, want)
		}
	}
	if got := skillDescription("---\ndescription: " + long + "\n---\nx"); len([]rune(got)) != dto.SkillDescriptionMax {
		t.Errorf("cut to %d runes", len([]rune(got)))
	}
}
