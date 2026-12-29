package domain

import "github.com/openbastion/openbastion/pkg/cmdpolicy"

// AccountCommands is the command policy of an account (ADR-0228), as a proxy that is told nothing else of
// the account receives it. The zero value is that of an account whose protocol has none.
type AccountCommands struct {
	AccountID string
	Policy    cmdpolicy.Policy
}
