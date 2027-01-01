package internal

import "github.com/openbastion/openbastion/pkg/agentlink/agenthost"

// Harden keeps the key of this process out of a core dump, and refuses a debugger.
func Harden() error { return agenthost.Harden() }
