package domain

import (
	"strings"

	"github.com/openbastion/openbastion/pkg/accesscontext"
)

// AccessContext is what the Gateway knew of the last request of a session's holder that conditions of
// access could judge (ADR-0236 §7). Taken false: nothing was kept.
type AccessContext struct {
	Taken         bool
	SourceAddress string
	SecondFactor  bool
}

// TakeAccessContext is f as a session keeps it.
func TakeAccessContext(f accesscontext.Facts) AccessContext {
	return AccessContext{Taken: true, SourceAddress: f.JSON().SourceAddress, SecondFactor: f.SecondFactor}
}

// Facts is c as the Authorization Service is asked with it.
func (c AccessContext) Facts() accesscontext.Facts {
	return accesscontext.JSON{SourceAddress: c.SourceAddress, SecondFactor: c.SecondFactor}.Facts()
}

// ConditionsNotMetError refuses an access that a policy would give if its conditions were met. Unmet is
// the kinds of those that are not (time, network, second_factor), and nothing more: neither the
// schedule, nor the networks, nor the policy (ADR-0236 §14). It is an ErrForbidden.
type ConditionsNotMetError struct{ Unmet []string }

// CodeConditionsNotMet is what a client reads to tell this refusal from the others.
const CodeConditionsNotMet = "access_conditions_not_met"

func (e *ConditionsNotMetError) Error() string {
	return CodeConditionsNotMet + ": " + strings.Join(e.Unmet, ", ")
}
func (e *ConditionsNotMetError) Unwrap() error { return ErrForbidden }
