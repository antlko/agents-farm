//go:build !windows

package config

import (
	"os"
	"syscall"
	"time"
)

// lockConfig takes an exclusive lock on config.yaml.lock (waits up to 30 seconds).
func lockConfig(p Paths) (func(), error) {
	if err := os.MkdirAll(p.Home, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p.ConfigFile()+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }, nil
		}
		if time.Now().After(deadline) {
			f.Close()
			return nil, err
		}
		time.Sleep(50 * time.Millisecond)
	}
}
