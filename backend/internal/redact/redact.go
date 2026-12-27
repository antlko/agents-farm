// Package redact removes what must not reach a pull request or a commit
// message: known secret values, logins and addresses of the farm, and text that
// looks like a credential or a private address. It is best effort, not a
// guarantee: a person reads the text before it is used.
package redact

import (
	"net/netip"
	"regexp"
	"sort"
	"strings"

	"agent-farm/internal/node/masker"
)

// Removed is what a removed piece of text is replaced with.
const Removed = "[removed]"

// Kinds of what was removed. They name a sort of thing, never the value.
const (
	KindSecret   = "secret"
	KindLogin    = "login"
	KindAddress  = "address"
	KindEmail    = "email"
	KindToken    = "token"
	KindPassword = "password"
)

// MinSecret is the shortest known secret that is looked for; a shorter value
// would damage ordinary text.
const MinSecret = 6

// minWord is the shortest known login or address that is looked for.
const minWord = 3

// Known is what the farm knows about this task: values to remove wherever they
// appear. The zero value has nothing, so only the patterns apply.
type Known struct {
	Secrets   []string // passwords, tokens, keys: every form the log masker hides
	Logins    []string // user names: whole words
	Addresses []string // hosts, URLs, IP addresses: whole words
}

// generic are words that say nothing about a person or a place.
var generic = map[string]bool{
	"postgres": true, "postgresql": true, "root": true, "admin": true, "administrator": true, "user": true,
	"users": true, "localhost": true, "app": true, "test": true, "tests": true, "redis": true, "mysql": true,
	"mariadb": true, "mongo": true, "mongodb": true, "guest": true, "127.0.0.1": true, "0.0.0.0": true, "::1": true,
	"git": true, "main": true, "master": true, "default": true, "demo": true, "dev": true, "db": true,
	"database": true, "server": true, "host": true, "example": true, "sa": true, "public": true, "local": true,
	"password": true, "secret": true, "token": true, "true": true, "false": true, "null": true, "http": true,
	"https": true, "www": true, "foo": true, "bar": true, "bot": true, "agent": true, "farm": true,
}

// Clean replaces what must not be public with "[removed]". found lists the kinds
// that were removed, sorted and without repeats; it never holds a value. Clean
// run on its own output changes nothing.
func Clean(text string, known Known) (clean string, found []string) {
	kinds := map[string]bool{}
	s := text

	if secrets := usable(known.Secrets, MinSecret); len(secrets) > 0 {
		if out := masker.New(nil, secrets).TextWith(s, Removed); out != s {
			s = out
			kinds[KindSecret] = true
		}
	}
	s = pem(s, kinds)
	s = tokens(s, kinds)
	s = urls(s, kinds)
	s = words(s, usable(known.Logins, minWord), KindLogin, kinds)
	s = words(s, usable(known.Addresses, minWord), KindAddress, kinds)
	s = assignments(s, kinds)
	s = userArgs(s, kinds)
	s = hosts(s, kinds)
	s = ipv4(s, kinds)
	s = ipv6(s, kinds)
	s = emails(s, kinds)

	for k := range kinds {
		found = append(found, k)
	}
	sort.Strings(found)
	return s, found
}

func usable(in []string, min int) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range in {
		t := strings.TrimSpace(v)
		if len(t) < min || seen[t] || (min == minWord && generic[strings.ToLower(t)]) || strings.Contains(Removed, strings.ToLower(t)) {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	// longest first, so a long value is not cut by a shorter one inside it
	sort.SliceStable(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

// sub is one replacement found by a scan: s[from:to] becomes text.
type sub struct {
	from, to int
	text     string
}

// apply makes the replacements (sorted, not overlapping).
func apply(s string, subs []sub) string {
	if len(subs) == 0 {
		return s
	}
	var b strings.Builder
	at := 0
	for _, x := range subs {
		if x.from < at {
			continue
		}
		b.WriteString(s[at:x.from])
		b.WriteString(x.text)
		at = x.to
	}
	b.WriteString(s[at:])
	return b.String()
}

func isWord(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

func isAlnum(c byte) bool { return isWord(c) && c != '_' }

// ---- private keys ----

var pemRe = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----(?:[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----|[\s\S]*)`)

func pem(s string, kinds map[string]bool) string {
	if !strings.Contains(s, "-----BEGIN") {
		return s
	}
	return replaceAll(pemRe, s, KindSecret, kinds)
}

// replaceAll replaces every match of re.
func replaceAll(re *regexp.Regexp, s, kind string, kinds map[string]bool) string {
	var subs []sub
	for _, m := range re.FindAllStringIndex(s, -1) {
		subs = append(subs, sub{m[0], m[1], Removed})
		kinds[kind] = true
	}
	return apply(s, subs)
}

// ---- token shapes ----

var tokenRes = []*regexp.Regexp{
	regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{15,}`),
	regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{10,}`),
	regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`),
	regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]{20,}`),
	regexp.MustCompile(`(?i)\bBasic\s+[A-Za-z0-9+/]{20,}={0,2}`),
}

func tokens(s string, kinds map[string]bool) string {
	for _, re := range tokenRes {
		s = replaceAll(re, s, KindToken, kinds)
	}
	return s
}

// ---- URLs ----

var urlRe = regexp.MustCompile("[A-Za-z][A-Za-z0-9+.-]*://[^\\s<>\"'`]+")

// privateSuffixes are the ends of names that cannot be public.
var privateSuffixes = []string{".local", ".lan", ".internal", ".home.arpa", ".test", ".localdomain", ".ts.net", ".corp"}

func privateName(host string) bool {
	h := strings.ToLower(host)
	for _, x := range privateSuffixes {
		if strings.HasSuffix(h, x) {
			return true
		}
	}
	return false
}

func urls(s string, kinds map[string]bool) string {
	if !strings.Contains(s, "://") {
		return s
	}
	var subs []sub
	for _, m := range urlRe.FindAllStringIndex(s, -1) {
		raw := s[m[0]:m[1]]
		// trailing punctuation of the sentence is not part of the address
		trimmed := strings.TrimRight(raw, ".,;:!?)]}")
		kind, bad := badURL(trimmed)
		if !bad {
			continue
		}
		subs = append(subs, sub{m[0], m[0] + len(trimmed), Removed})
		kinds[kind] = true
	}
	return apply(s, subs)
}

// badURL says whether a URL must be removed, and what it is.
func badURL(u string) (kind string, bad bool) {
	rest := u[strings.Index(u, "://")+3:]
	end := strings.IndexAny(rest, "/?#")
	auth := rest
	if end >= 0 {
		auth = rest[:end]
	}
	user := ""
	if i := strings.LastIndex(auth, "@"); i >= 0 {
		user, auth = auth[:i], auth[i+1:]
	}
	host := auth
	if strings.HasPrefix(host, "[") {
		if i := strings.Index(host, "]"); i > 0 {
			host = host[1:i]
		}
	} else if i := strings.LastIndex(host, ":"); i >= 0 {
		host = host[:i]
	}
	if host == "" {
		if strings.HasPrefix(u, "file://") {
			return KindAddress, true
		}
		return "", false
	}
	for i := 0; i < len(host); i++ { // a template such as https://{host} is not an address
		if !isAlnum(host[i]) && host[i] != '.' && host[i] != '-' && host[i] != ':' && host[i] != '_' {
			return "", false
		}
	}
	if host == Removed {
		return "", false
	}
	_, ipErr := netip.ParseAddr(host)
	isIP := ipErr == nil
	private := isIP || !strings.Contains(host, ".") || privateName(host)
	if user != "" {
		if user == "git" && !private {
			return "", false // git@host in a clone address of a public host
		}
		if strings.Contains(user, ":") {
			return KindPassword, true
		}
		return KindLogin, true
	}
	if private {
		return KindAddress, true
	}
	return "", false
}

// ---- known words ----

func words(s string, list []string, kind string, kinds map[string]bool) string {
	for _, w := range list {
		if !strings.Contains(strings.ToLower(s), strings.ToLower(w)) {
			continue
		}
		re := regexp.MustCompile(`(?i)(^|[^A-Za-z0-9_])` + regexp.QuoteMeta(w) + `($|[^A-Za-z0-9_])`)
		var subs []sub
		for at := 0; at <= len(s); {
			m := re.FindStringSubmatchIndex(s[at:])
			if m == nil {
				break
			}
			from, to := at+m[3], at+m[4] // inside the two boundary groups
			subs = append(subs, sub{from, to, Removed})
			kinds[kind] = true
			if to <= at {
				break
			}
			at = to // the boundary after may start the next match
		}
		s = apply(s, subs)
	}
	return s
}

// ---- password and token assignments ----

var assignRe = regexp.MustCompile(`(?i)\b([\w.-]*(?:password|passwd|token|secret|api[_-]?key)[\w.-]*["']?)([ \t]*[=:][ \t]*)("[^"\n]*"|'[^'\n]*'|[^\s,;=][^\s,;]*)`)

func assignments(s string, kinds map[string]bool) string {
	if !assignHint.MatchString(s) {
		return s
	}
	var subs []sub
	for _, m := range assignRe.FindAllStringSubmatchIndex(s, -1) {
		key, sep, val := s[m[2]:m[3]], s[m[4]:m[5]], s[m[6]:m[7]]
		if !secretValue(sep, val) {
			continue
		}
		subs = append(subs, sub{m[6], m[7], Removed})
		kinds[kindOfKey(key)] = true
	}
	return apply(s, subs)
}

var assignHint = regexp.MustCompile(`(?i)password|passwd|token|secret|api[_-]?key`)

func kindOfKey(key string) string {
	k := strings.ToLower(key)
	switch {
	case strings.Contains(k, "pass"):
		return KindPassword
	case strings.Contains(k, "token"):
		return KindToken
	}
	return KindSecret
}

// secretValue says whether the text after a key looks like a secret. After "="
// nearly everything is one; after ":" a plain word is prose ("password: the form
// now ...") and stays.
func secretValue(sep, val string) bool {
	v := strings.Trim(val, `"'`)
	if v == "" || strings.HasPrefix(v, Removed) || strings.HasPrefix(v, "[removed") {
		return false
	}
	switch v[0] { // a reference to a variable, a format verb or a placeholder
	case '$', '%', '{', '<', '*', '(', '[', '@':
		return false
	}
	if strings.Contains(sep, "=") {
		// a call or a field read in code is not a value
		return !strings.ContainsAny(v, "()") && !strings.HasPrefix(v, "os.") && !strings.HasPrefix(v, "process.")
	}
	quoted := val != v
	if !quoted && !strings.ContainsFunc(v, func(r rune) bool { return r >= '0' && r <= '9' }) && !strings.ContainsAny(v, "!@#$%^&*+/\\") {
		return false
	}
	if strings.HasSuffix(v, ":") || strings.Contains(v, "::") {
		return false
	}
	return true
}

// ---- command line credentials ----

var userArgRe = regexp.MustCompile(`(^|\s)(?:-u|--user)[ =]+([^\s:]+:[^\s]+)`)

func userArgs(s string, kinds map[string]bool) string {
	var subs []sub
	for _, m := range userArgRe.FindAllStringSubmatchIndex(s, -1) {
		if strings.HasPrefix(s[m[4]:m[5]], Removed) {
			continue
		}
		subs = append(subs, sub{m[4], m[5], Removed})
		kinds[KindPassword] = true
	}
	return apply(s, subs)
}

// ---- names that cannot be public ----

var hostRe = regexp.MustCompile(`(?i)\b[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)*\.(?:local|lan|internal|home\.arpa|localdomain|test|corp|ts\.net)\b(?::\d{1,5})?`)

func hosts(s string, kinds map[string]bool) string {
	var subs []sub
	for _, m := range hostRe.FindAllStringIndex(s, -1) {
		from, to := m[0], m[1]
		if from > 0 && (s[from-1] == '.' || s[from-1] == '/' || s[from-1] == '@' || s[from-1] == '-') {
			continue // part of a path, a file name or an address handled elsewhere
		}
		if to < len(s) {
			c := s[to]
			if c == '(' || c == '_' || (c == '.' && to+1 < len(s) && isAlnum(s[to+1])) {
				continue // foo.test(), foo.test.js
			}
		}
		subs = append(subs, sub{from, to, Removed})
		kinds[KindAddress] = true
	}
	return apply(s, subs)
}

// ---- IP addresses ----

var ipv4Re = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}\b(?::\d{1,5})?`)

func ipv4(s string, kinds map[string]bool) string {
	var subs []sub
	for _, m := range ipv4Re.FindAllStringIndex(s, -1) {
		from, to := m[0], m[1]
		addr := s[from:to]
		if i := strings.Index(addr, ":"); i >= 0 {
			addr = addr[:i]
		}
		a, err := netip.ParseAddr(addr)
		if err != nil || !a.Is4() || addr == "127.0.0.1" || addr == "0.0.0.0" {
			continue
		}
		if from > 0 && (s[from-1] == '.' || s[from-1] == '-') && from > 1 && isAlnum(s[from-2]) {
			continue // 1.2.3.4.5, a version
		}
		if end := from + len(addr); end+1 < len(s) && s[end] == '.' && isAlnum(s[end+1]) {
			continue
		}
		subs = append(subs, sub{from, to, Removed})
		kinds[KindAddress] = true
	}
	return apply(s, subs)
}

func isHexOrColon(c byte) bool {
	return c == ':' || c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// ipv6 finds runs of hex digits and colons that are an IPv6 address. Code such as
// a::b, Foo::Bar or a time of day is not one.
func ipv6(s string, kinds map[string]bool) string {
	if strings.Count(s, ":") < 2 {
		return s
	}
	var subs []sub
	for i := 0; i < len(s); {
		if !isHexOrColon(s[i]) {
			i++
			continue
		}
		j := i
		for j < len(s) && isHexOrColon(s[j]) {
			j++
		}
		tok := s[i:j]
		if ok := ipv6Token(s, i, j, tok); ok {
			subs = append(subs, sub{i, j, Removed})
			kinds[KindAddress] = true
		}
		i = j
	}
	return apply(s, subs)
}

func ipv6Token(s string, from, to int, tok string) bool {
	if strings.Count(tok, ":") < 2 || tok == "::" || tok == "::1" {
		return false
	}
	if from > 0 && (isWord(s[from-1]) || s[from-1] == '.' || s[from-1] == '-') {
		return false // Foo::abc1, a name
	}
	if to < len(s) && (isWord(s[to]) || s[to] == '.' && to+1 < len(s) && isAlnum(s[to+1])) {
		return false
	}
	a, err := netip.ParseAddr(tok)
	if err != nil || !a.Is6() {
		return false
	}
	if !strings.ContainsFunc(tok, func(r rune) bool { return r >= '0' && r <= '9' }) {
		return false // dead::beef, a::b
	}
	groups := 0
	for _, g := range strings.Split(tok, ":") {
		if g != "" {
			groups++
		}
	}
	// a compressed form of two short groups (ab::c1) is more often code than an address (fe80::1)
	if strings.Contains(tok, "::") && groups <= 2 {
		long := false
		for _, g := range strings.Split(tok, ":") {
			long = long || len(g) == 4
		}
		if !long {
			return false
		}
	}
	return true
}

// ---- e-mail addresses ----

var emailRe = regexp.MustCompile(`[A-Za-z0-9._%+-]+@(?:[A-Za-z0-9-]+\.)+[A-Za-z]{2,}\b`)

func emails(s string, kinds map[string]bool) string {
	if !strings.Contains(s, "@") {
		return s
	}
	var subs []sub
	for _, m := range emailRe.FindAllStringIndex(s, -1) {
		from, to := m[0], m[1]
		e := s[from:to]
		at := strings.Index(e, "@")
		local, domain := e[:at], e[at+1:]
		if local == "git" { // git@github.com:org/repo.git
			continue
		}
		if len(domain) > 1 && (domain[0] == 'v' || domain[0] == 'V') && domain[1] >= '0' && domain[1] <= '9' {
			continue // module@v1.2.3
		}
		if from > 0 && isWord(s[from-1]) {
			continue
		}
		if to < len(s) && s[to] == '.' && to+1 < len(s) && isAlnum(s[to+1]) {
			continue
		}
		subs = append(subs, sub{from, to, Removed})
		kinds[KindEmail] = true
	}
	return apply(s, subs)
}
