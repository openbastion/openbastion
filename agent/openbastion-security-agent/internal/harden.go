package internal

import "github.com/openbastion/openbastion/pkg/processsecurity"

// Harden keeps the key of this process out of a dump, and out of another process's reach.
func Harden() error { return processsecurity.HardenSecretProcess() }
