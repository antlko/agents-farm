//go:build windows

package config

// lockConfig does nothing on Windows: farm-node does not run there (only farm-llm shares this package).
func lockConfig(Paths) (func(), error) { return func() {}, nil }
