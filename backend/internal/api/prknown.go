package api

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"

	"agent-farm/internal/crypt"
	"agent-farm/internal/redact"
	"agent-farm/internal/store"
)

// prKnown collects what must not appear in the pull request text of a task: the
// secrets of its project, of the project's services and of the worker services it
// switched on, the token of its repository, the logins and addresses of the
// services and the git account, and the host of the farm. Any value that cannot be
// decrypted fails the call, so a text is never made with a part of the list.
func (a *App) prKnown(ctx context.Context, q store.Q, task store.Task) (redact.Known, error) {
	var k redact.Known
	secrets, err := q.ListSecrets(ctx, task.ProjectID)
	if err != nil {
		return k, err
	}
	for _, s := range secrets {
		v, err := a.Box.Open(s.ValueEnc, crypt.SecretAAD(s.ProjectID, s.Name))
		if err != nil {
			return k, err
		}
		k.Secrets = append(k.Secrets, v)
	}
	if err := a.serviceKnown(ctx, q, task, &k); err != nil {
		return k, err
	}
	repo, err := q.RepositoryByID(ctx, task.RepositoryID)
	if err != nil {
		return k, err
	}
	if len(repo.TokenEnc) > 0 {
		v, err := a.Box.Open(repo.TokenEnc, crypt.RepoAAD(repo.ProjectID, repo.URL))
		if err != nil {
			return k, err
		}
		k.Secrets = append(k.Secrets, v)
	}
	if repo.GitAccountID != nil {
		acc, err := q.GitAccountByID(ctx, *repo.GitAccountID)
		if err == nil {
			tok, err := a.accountToken(acc)
			if err != nil {
				return k, err
			}
			k.Secrets = append(k.Secrets, tok)
			k.Logins = append(k.Logins, acc.Username)
		} else if !errors.Is(err, store.ErrNotFound) {
			return k, err
		}
	}
	if u, err := url.Parse(a.Cfg.PublicURL); err == nil && u.Hostname() != "" {
		k.Addresses = append(k.Addresses, u.Hostname())
	}
	return k, nil
}

// serviceKnown adds the values of the services of the task's project and of the
// worker services the project switched on.
func (a *App) serviceKnown(ctx context.Context, q store.Q, task store.Task, k *redact.Known) error {
	all, err := q.AllServices(ctx)
	if err != nil || len(all) == 0 {
		return err
	}
	on, err := q.AllProjectWorkerServices(ctx)
	if err != nil {
		return err
	}
	switched := map[string]bool{}
	for _, o := range on {
		if o.ProjectID == task.ProjectID {
			switched[o.Name] = true
		}
	}
	var ids []int64
	var mine []store.Service
	for _, s := range all {
		if (s.ProjectID != nil && *s.ProjectID == task.ProjectID) || (s.WorkerID != nil && switched[s.Name]) {
			mine = append(mine, s)
			ids = append(ids, s.ID)
		}
	}
	if len(mine) == 0 {
		return nil
	}
	sealed, err := q.ServiceSecretsOf(ctx, ids)
	if err != nil {
		return err
	}
	for _, s := range sealed {
		v, err := a.Box.Open(s.ValueEnc, crypt.ServiceAAD(s.ServiceID, s.Key))
		if err != nil {
			return err
		}
		k.Secrets = append(k.Secrets, v)
	}
	for _, s := range mine {
		for _, f := range s.Fields() {
			if f.Secret || strings.TrimSpace(f.Value) == "" {
				continue
			}
			addServiceField(k, f)
		}
	}
	return nil
}

// addServiceField puts a field value in the list its name says it belongs to:
// passwords and tokens are secrets, user names are logins, hosts and addresses
// are addresses. Other fields (a port, a database name) are not private.
func addServiceField(k *redact.Known, f store.ServiceFieldRec) {
	name := strings.ToLower(f.Key + " " + f.Env)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(name, w) {
				return true
			}
		}
		return false
	}
	v := strings.TrimSpace(f.Value)
	switch {
	case has("pass", "secret", "token", "key", "credential"):
		k.Secrets = append(k.Secrets, v)
	case has("user", "login", "account"):
		k.Logins = append(k.Logins, v)
	case has("host", "url", "uri", "addr", "endpoint", "server", "dsn", "domain"):
		k.Addresses = append(k.Addresses, v)
		if u, err := url.Parse(v); err == nil && u.Hostname() != "" {
			k.Addresses = append(k.Addresses, u.Hostname())
			if u.User != nil {
				k.Logins = append(k.Logins, u.User.Username())
				if p, ok := u.User.Password(); ok {
					k.Secrets = append(k.Secrets, p)
				}
			}
		} else if h, _, err := net.SplitHostPort(v); err == nil {
			k.Addresses = append(k.Addresses, h)
		}
	}
}
