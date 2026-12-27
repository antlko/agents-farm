package redact

import (
	"slices"
	"strings"
	"testing"
)

func TestCleanPatterns(t *testing.T) {
	cases := []struct {
		name, in string
		kinds    []string // nil = the text stays as it is
	}{
		// positives
		{"github token", "use ghp_" + strings.Repeat("a1B2", 6) + " here", []string{"token"}},
		{"github pat", "github_pat_" + strings.Repeat("Ab1_", 8), []string{"token"}},
		{"gitlab token", "glpat-abcdefghijklmnop1234", []string{"token"}},
		{"anthropic key", "key sk-ant-api03-abcdefghij", []string{"token"}},
		{"openai key", "sk-" + strings.Repeat("x9", 12), []string{"token"}},
		{"aws key", "AKIAABCDEFGHIJKLMNOP is it", []string{"token"}},
		{"slack token", "xoxb-1234567890-abcdefgh", []string{"token"}},
		{"jwt", "eyJhbGciOiJIUzI1.eyJzdWIiOiIxMjM0.SflKxwRJSMeKKF2QT4", []string{"token"}},
		{"bearer", "Authorization: Bearer abcdefghijklmnopqrstuvwxyz0123", []string{"token"}},
		{"pem", "-----BEGIN RSA PRIVATE KEY-----\nMIIabc\n-----END RSA PRIVATE KEY-----\nafter", []string{"secret"}},
		{"pem cut", "-----BEGIN PRIVATE KEY-----\nMIIabc", []string{"secret"}},
		{"password equals", "DB_PASSWORD=hunter", []string{"password"}},
		{"password colon digit", "password: hunter2", []string{"password"}},
		{"password json", `{"password": "correct horse"}`, []string{"password"}},
		{"token query", "https://example.com/x?token=abc", []string{"token"}},
		{"api_key", "api_key = zzzz", []string{"secret"}},
		{"userinfo url", "clone https://alice:pw@example.com/org/repo.git now", []string{"password"}},
		{"userinfo login", "https://alice@example.com/org/repo", []string{"login"}},
		{"ip url", "see http://192.0.2.10:8080/status", []string{"address"}},
		{"no dot url", "http://db:5432/x", []string{"address"}},
		{"localhost url", "http://localhost:3000/", []string{"address"}},
		{"local url", "https://farm.local/tasks/1", []string{"address"}},
		{"internal host", "connect to db.internal:5432 first", []string{"address"}},
		{"lan host", "nas.lan is down", []string{"address"}},
		{"test host", "visit app.test now", []string{"address"}},
		{"home arpa", "printer.home.arpa", []string{"address"}},
		{"ipv4", "server 192.0.2.7 fails", []string{"address"}},
		{"ipv4 port", "server 198.51.100.9:22 fails", []string{"address"}},
		{"ipv6", "host 2001:db8::1 is up", []string{"address"}},
		{"ipv6 full", "2001:db8:0:0:0:0:0:2", []string{"address"}},
		{"ipv6 link", "fe80::1 neighbour", []string{"address"}},
		{"email", "ask jane.doe@example.org about it", []string{"email"}},
		{"email plus", "jane+x@mail.example.com", []string{"email"}},
		{"basic auth", "Authorization: Basic dXNlcjpwYXNzd29yZDEyMzQ1Ng==", []string{"token"}},
		{"curl user", "run curl -u admin:s3cret http://x.example.com", []string{"password"}},
		{"corp host", "see wiki.corp now and host.corp:8080", []string{"address"}},
		{"ts.net host", "ssh box.tail1234.ts.net", []string{"address"}},
		// negatives
		{"hyphen prose", "Fix token: refresh-flow handling and secret: user-facing text", nil},
		{"basic prose", "Basic configuration and Basic documentation", nil},
		{"plain prose", "Reset password: the form now validates input", nil},
		{"prose token", "The token: a short string explained below", nil},
		{"public url", "see https://go.dev/doc and https://github.com/org/repo", nil},
		{"clone url", "git clone git@github.com:org/repo.git", nil},
		{"ssh url", "ssh://git@github.com/org/repo.git", nil},
		{"module version", "go get golang.org/x/net@v0.20.0 and pkg@v1.2.3-beta.1", nil},
		{"loopback bare", "listen on 127.0.0.1 or 0.0.0.0", nil},
		{"loopback v6", "listen on ::1", nil},
		{"version", "release 1.2.3.4.5 and v1.2.3", nil},
		{"rust path", "use std::collections::HashMap; use a::b; let x = ab::c1;", nil},
		{"cpp", "std::vector<int> v; Foo::Bar::baz();", nil},
		{"time", "at 12:30:45 and 10:00", nil},
		{"mac", "aa:bb:cc:dd:ee:ff", nil},
		{"file name", "run foo.test.js and index.test", []string{"address"}}, // index.test alone is a name
		{"method", "call this.test(1)", nil},
		{"token words", "tokenizer, secretary, the password field", nil},
		{"variable ref", "password=${DB_PASSWORD} and token=$TOKEN and pass=%s", nil},
		{"compare", "if token == nil || password != x", nil},
		{"assign op", "token := getToken()", nil},
		{"code call", "password = os.Getenv(\"X\")", nil},
		{"task word", "task-force-with-many-words-in-the-slug", nil},
		{"template url", "https://{host}/path and https://<host>", nil},
		{"bare scheme", "use http:// for private hosts", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, kinds := Clean(c.in, Known{})
			if c.kinds == nil {
				if out != c.in || len(kinds) != 0 {
					t.Fatalf("changed to %q (kinds %v)", out, kinds)
				}
				return
			}
			if !slices.Equal(kinds, c.kinds) {
				t.Fatalf("kinds %v, want %v (text %q)", kinds, c.kinds, out)
			}
			if !strings.Contains(out, Removed) {
				t.Fatalf("nothing removed: %q", out)
			}
			again, k2 := Clean(out, Known{})
			if again != out || len(k2) != 0 {
				t.Fatalf("not idempotent: %q -> %q (%v)", out, again, k2)
			}
		})
	}
}

func TestCleanKeepsNeighbours(t *testing.T) {
	out, _ := Clean("before DB_PASSWORD=hunter and mail a@example.org, then https://go.dev/x.", Known{})
	if out != "before DB_PASSWORD=[removed] and mail [removed], then https://go.dev/x." {
		t.Fatalf("got %q", out)
	}
	out, _ = Clean("see (http://10.0.0.5/x).", Known{})
	if out != "see ([removed])." {
		t.Fatalf("got %q", out)
	}
}

func TestCleanKnown(t *testing.T) {
	k := Known{
		Secrets:   []string{"s3cr3t-value", "abc", "multi\nline-secret-value"},
		Logins:    []string{"alice", "ab", "postgres", "Root"},
		Addresses: []string{"db.example.com", "localhost"},
	}
	in := "x s3cr3t-value y abc; alice and Alice's, xalicex, postgres at db.example.com, localhost, root; " +
		"json \"s3cr3t-value\" and s3cr3t%2Dvalue and line-secret-value"
	out, kinds := Clean(in, k)
	for _, bad := range []string{"s3cr3t-value", "line-secret-value", "; alice", "Alice's", "db.example.com"} {
		if strings.Contains(out, bad) {
			t.Errorf("%q still in %q", bad, out)
		}
	}
	for _, keep := range []string{"abc", "xalicex", "postgres", "localhost", "root"} {
		if !strings.Contains(out, keep) {
			t.Errorf("%q was removed from %q", keep, out)
		}
	}
	if !slices.Equal(kinds, []string{"address", "login", "secret"}) {
		t.Errorf("kinds %v", kinds)
	}
	again, k2 := Clean(out, k)
	if again != out || len(k2) != 0 {
		t.Errorf("not idempotent: %q", again)
	}
}

func TestHyphenValuesStillGoWithAnEquals(t *testing.T) {
	for _, in := range []string{"token=abc-def", "token: abc-def9", "secret: refresh-flow2"} {
		if out, k := Clean(in, Known{}); !strings.Contains(out, Removed) || len(k) == 0 {
			t.Errorf("%q stayed: %q", in, out)
		}
	}
}

func TestKnownValueInsideTheMarkerDoesNotNest(t *testing.T) {
	k := Known{Secrets: []string{"removed", "moved"}, Logins: []string{"removed"}, Addresses: []string{"Removed"}}
	out, kinds := Clean("DB_PASSWORD=hunter and the file was removed", k)
	if strings.Contains(out, "[[") || strings.Contains(out, "]]") {
		t.Fatalf("nested: %q", out)
	}
	if out2, _ := Clean(out, k); out2 != out {
		t.Fatalf("not idempotent: %q", out2)
	}
	_ = kinds
}

func TestFoundNeverHoldsValues(t *testing.T) {
	_, kinds := Clean("password=hunter22 mail me@example.org", Known{Secrets: []string{"hunter22"}})
	for _, k := range kinds {
		if strings.Contains(k, "hunter") || strings.Contains(k, "example") {
			t.Errorf("a kind holds a value: %q", k)
		}
	}
}

func TestEmpty(t *testing.T) {
	if out, k := Clean("", Known{}); out != "" || len(k) != 0 {
		t.Fatal(out, k)
	}
}
