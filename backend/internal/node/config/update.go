package config

import (
	"errors"
	"fmt"
)

// Clone copies the config, so a map of profiles is not shared with the original.
func (c Config) Clone() Config {
	out := c
	out.Profiles = make(map[string]Profile, len(c.Profiles))
	for k, v := range c.Profiles {
		out.Profiles[k] = v
	}
	return out
}

// Update changes config.yaml under a file lock: it reads the file as it is now, lets fn
// change it and writes it back atomically. Everything that writes the file while a
// worker may be running goes through it (the daemon, setup, set-server), so one never
// undoes the change of another. A missing file starts from the defaults.
func Update(p Paths, fn func(*Config) error) error {
	unlock, err := lockConfig(p)
	if err != nil {
		return fmt.Errorf("cannot lock %s: %w", p.ConfigFile(), err)
	}
	defer unlock()
	c, err := Load(p)
	if errors.Is(err, ErrNotSetUp) {
		c, err = Default(), nil
	}
	if err != nil {
		return err
	}
	if err := fn(&c); err != nil {
		return err
	}
	return Save(p, c)
}

// SaveMerged writes what a command changed (the difference between before, the config
// it started from, and after) onto the file as it is now, so a profile added by the
// farm meanwhile, for instance while setup waited for an answer, is kept.
func SaveMerged(p Paths, before, after Config) error {
	return Update(p, func(c *Config) error {
		if after.Server != before.Server {
			c.Server = after.Server
		}
		if after.Name != before.Name {
			c.Name = after.Name
		}
		if after.Slots != before.Slots {
			c.Slots = after.Slots
		}
		if after.MinFreeDiskGB != before.MinFreeDiskGB {
			c.MinFreeDiskGB = after.MinFreeDiskGB
		}
		if after.AllowLocalRepos != before.AllowLocalRepos {
			c.AllowLocalRepos = after.AllowLocalRepos
		}
		if after.Runner != before.Runner {
			c.Runner = after.Runner
		}
		if after.Retention != before.Retention {
			c.Retention = after.Retention
		}
		if after.NoService != before.NoService {
			c.NoService = after.NoService
		}
		if c.Profiles == nil {
			c.Profiles = map[string]Profile{}
		}
		for n, pr := range after.Profiles {
			if old, had := before.Profiles[n]; !had || old != pr {
				c.Profiles[n] = pr
			}
		}
		for n := range before.Profiles {
			if _, kept := after.Profiles[n]; !kept {
				delete(c.Profiles, n)
			}
		}
		return nil
	})
}
