//go:build unix

package internal

// DefaultDir is where an installed agent has its files.
func DefaultDir() string { return "/etc/openbastion-agent" }
