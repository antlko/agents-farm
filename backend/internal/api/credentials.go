package api

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/crypt"
	"agent-farm/internal/store"
)

// origin is scheme, host and port of an address. A saved token may only be
// sent to the origin it was saved for (spec 5.10, amendment 5).
type origin struct{ scheme, host, port string }

// originOf parses an http(s) address. www.github.com counts as github.com.
func originOf(raw string) (origin, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return origin{}, false
	}
	o := origin{scheme: strings.ToLower(u.Scheme), host: strings.ToLower(u.Hostname()), port: u.Port()}
	if o.scheme != "https" && o.scheme != "http" {
		return origin{}, false
	}
	if o.host == "www.github.com" {
		o.host = "github.com"
	}
	if o.port == "" {
		o.port = map[string]string{"https": "443", "http": "80"}[o.scheme]
	}
	return o, true
}

// sameOrigin is true when both addresses have the same scheme, host and port.
func sameOrigin(a, b string) bool {
	oa, ok1 := originOf(a)
	ob, ok2 := originOf(b)
	return ok1 && ok2 && oa == ob
}

// gitUser is the user name that goes with a token in basic auth.
func gitUser(provider string) string {
	switch provider {
	case dto.ProviderGitHub:
		return "x-access-token"
	case dto.ProviderGitLab:
		return "oauth2"
	}
	return "git"
}

// accountToken decrypts a git account's token.
func (a *App) accountToken(acc store.GitAccount) (string, error) {
	return a.Box.Open(acc.TokenEnc, crypt.GitAccountAAD(acc.ID))
}

// repoCredentials is THE function that resolves the git credential of a
// repository (spec 5.10). The worker credential call, Check access and PR
// creation all use it, so the three can never disagree: the repository's own
// token first, then the token of its git account. The account token is used
// only when the repository address has the same scheme, host and port as the
// account's address, checked here at use time and not only when linking.
// ok is false (no error) when there is nothing to send.
func (a *App) repoCredentials(ctx context.Context, repo store.Repository) (user, token string, ok bool, err error) {
	if len(repo.TokenEnc) > 0 {
		tok, err := a.Box.Open(repo.TokenEnc, crypt.RepoAAD(repo.ProjectID, repo.URL))
		if err != nil {
			return "", "", false, err
		}
		return gitUser(repo.Provider), tok, true, nil
	}
	if repo.GitAccountID == nil {
		return "", "", false, nil
	}
	acc, err := a.St.Q().GitAccountByID(ctx, *repo.GitAccountID)
	if errors.Is(err, store.ErrNotFound) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	if !sameOrigin(repo.URL, acc.BaseURL) {
		return "", "", false, nil
	}
	tok, err := a.accountToken(acc)
	if err != nil {
		return "", "", false, err
	}
	return gitUser(acc.Provider), tok, true, nil
}

// msgTokenOverHTTP is the field error for a repository with its own token on
// plain http to a public host: the token would travel in the clear.
const msgTokenOverHTTP = "A repository with its own token needs an https:// address. http:// is allowed only for a private or tailnet host."

// tokenOverPlainHTTP reports whether a repository address (already cleaned)
// uses http:// on a host that may be public. It is asked whenever a token is
// present, the same rule as for git accounts.
func tokenOverPlainHTTP(repoURL string) bool {
	u, err := url.Parse(repoURL)
	return err == nil && u.Scheme == "http" && !privateHost(u.Hostname())
}

// privateHost reports whether http:// may be used for a host: a loopback,
// private or tailnet address, or a name that cannot be public (no dot, or
// .local, .lan, .internal, .ts.net).
func privateHost(host string) bool {
	host = strings.ToLower(host)
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
			return true
		}
		if v4 := ip.To4(); v4 != nil && v4[0] == 100 && v4[1]&0xC0 == 64 { // 100.64.0.0/10, tailnet
			return true
		}
		return false
	}
	if !strings.Contains(host, ".") {
		return true
	}
	for _, s := range []string{".local", ".lan", ".internal", ".home.arpa", ".ts.net"} {
		if strings.HasSuffix(host, s) {
			return true
		}
	}
	return false
}
