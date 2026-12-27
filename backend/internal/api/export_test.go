package api

import (
	"context"

	"agent-farm/internal/store"
)

// RepoCredentialsForTest exposes the single credential function to the
// external tests.
func (a *App) RepoCredentialsForTest(ctx context.Context, r store.Repository) (user, token string, ok bool, err error) {
	return a.repoCredentials(ctx, r)
}
