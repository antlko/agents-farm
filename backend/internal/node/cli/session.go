package cli

import (
	"errors"

	"agent-farm/internal/node/client"
	"agent-farm/internal/node/config"
	"agent-farm/internal/node/state"
)

// session is an opened worker home.
type session struct {
	paths config.Paths
	cfg   config.Config
	key   string
	st    *state.DB
}

func (s *session) Close() {
	if s.st != nil {
		s.st.Close()
	}
}

func notSetUp() *userError {
	return fail(ExitNotSetUp, "This machine is not set up as a worker.",
		"Run: farm-node setup --server URL --token reg_...\n(The dashboard shows the exact command: Control room > Connect worker.)")
}

// open loads config, key and state.db of a set-up worker.
func (a *app) open() (*session, error) {
	paths, err := a.paths()
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(paths)
	if errors.Is(err, config.ErrNotSetUp) {
		return nil, notSetUp()
	}
	if err != nil {
		return nil, fail(ExitError, capitalize(err.Error()), "")
	}
	key, err := config.LoadKey(paths)
	if errors.Is(err, config.ErrNotSetUp) || key == "" {
		return nil, fail(ExitNotSetUp, "The worker key is missing ("+paths.KeyFile()+").",
			"Reconnect with a new token: farm-node setup --server "+cfg.Server+" --token reg_...")
	}
	if err != nil {
		return nil, fail(ExitError, capitalize(err.Error()), "")
	}
	st, err := state.Open(paths.StateDB())
	if err != nil {
		return nil, fail(ExitError, "Cannot open "+paths.StateDB()+": "+err.Error(), "Check the folder permissions, then run: farm-node doctor")
	}
	return &session{paths: paths, cfg: cfg, key: key, st: st}, nil
}

func (a *app) newClient(s *session) *client.Client {
	c := client.New(s.cfg.Server, s.key, a.env.Version)
	if a.env.HTTP != nil {
		c.HTTP = a.env.HTTP
	}
	return c
}
