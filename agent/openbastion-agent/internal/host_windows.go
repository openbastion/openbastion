package internal

import (
	"os"
	"path/filepath"

	"github.com/openbastion/openbastion/pkg/agentlink/agenthost"
)

// DefaultDir is where an installed agent has its files.
func DefaultDir() string { return filepath.Join(os.Getenv("ProgramData"), "OpenBastion Agent") }

// Harden keeps the key of this process out of a crash report.
func Harden() error { return agenthost.Harden() }
