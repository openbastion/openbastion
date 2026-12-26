package application

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// AccessDecision is an answer of the Authorization Service to a question whose policies may have
// conditions (ADR-0236).
type AccessDecision struct {
	Allowed bool
	Reason  string
	// Unmet is the kinds of conditions whose lack alone refuses the access; empty otherwise.
	Unmet []string
	// Conditional: what is known of the request decided.
	Conditional bool
	// Until is when the schedule that allows ends; zero, never.
	Until time.Time
}

// unmetError is the refusal of an access refused by its conditions; nil for any other answer.
func (d AccessDecision) unmetError() error {
	if d.Allowed || len(d.Unmet) == 0 {
		return nil
	}
	return &domain.ConditionsNotMetError{Unmet: slices.Clone(d.Unmet)}
}

// bound is end, or the end of the schedule that allows, if it comes first (ADR-0236 §9).
func (d AccessDecision) bound(end time.Time) time.Time {
	if !d.Until.IsZero() && d.Until.Before(end) {
		return d.Until
	}
	return end
}

// explain adds to details what the audit says of the conditions: which were not met, and what sess was
// judged on, only if they counted (ADR-0236 §18).
func (d AccessDecision) explain(sess *domain.Session, details map[string]string) map[string]string {
	if details == nil {
		details = map[string]string{}
	}
	if len(d.Unmet) > 0 {
		details["conditions_unmet"] = strings.Join(d.Unmet, ",")
	}
	if d.Conditional {
		accessDetails(sess.Access, details)
	}
	return details
}

// explain is that of the decision, and says what an emergency did without.
func (r *ruling) explain(sess *domain.Session, details map[string]string) map[string]string {
	details = r.AccessDecision.explain(sess, details)
	if len(r.waived) > 0 {
		accessDetails(sess.Access, details)
	}
	return r.explainWaiver(details)
}

func (r *ruling) explainWaiver(details map[string]string) map[string]string {
	if len(r.waived) == 0 {
		return details
	}
	if details == nil {
		details = map[string]string{}
	}
	details["conditions_waived"] = strings.Join(r.waived, ",")
	return details
}

func accessDetails(c domain.AccessContext, details map[string]string) map[string]string {
	if c.Taken {
		details["source_address"], details["second_factor"] = c.SourceAddress, strconv.FormatBool(c.SecondFactor)
		if c.SourceAddress == "" {
			details["source_address"] = "unknown"
		}
	}
	return details
}
