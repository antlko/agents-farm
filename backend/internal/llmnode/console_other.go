//go:build !windows

package llmnode

// prepareConsole has nothing to do outside Windows.
func prepareConsole() string { return "" }
