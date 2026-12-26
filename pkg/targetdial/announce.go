package targetdial

import (
	"context"
	"fmt"
	"net/netip"
	"time"
)

// maxDetailBytes is what one detail of an audit event may hold (Audit Service, ADR-0025).
const maxDetailBytes = 256

// Details are the effective exceptions and denials, for the audit: "allowed", "allowed_2"... and
// "denied", "denied_2"..., each within what a detail may hold. At most 14 for 2 x MaxPrefixes.
func (p Policy) Details() map[string]string {
	details := map[string]string{}
	add := func(key string, prefixes []netip.Prefix) {
		if len(prefixes) == 0 {
			details[key] = "none"
			return
		}
		name, value := key, ""
		n := 1
		for _, prefix := range prefixes {
			item := prefix.String()
			if value != "" && len(value)+1+len(item) > maxDetailBytes {
				details[name], value = value, ""
				n++
				name = fmt.Sprintf("%s_%d", key, n)
			}
			if value != "" {
				value += ","
			}
			value += item
		}
		details[name] = value
	}
	add("allowed", p.allowed)
	add("denied", p.denied)
	return details
}

// Announce writes the effective policy to the audit, once: it tries again, a minute apart at most,
// until emit takes it or ctx ends. The Audit Service may start after the caller, which does not
// wait for it: the policy is in force either way, and in the startup log.
func (p Policy) Announce(ctx context.Context, emit func(ctx context.Context, details map[string]string) error, logf func(format string, args ...any)) {
	for wait, first := time.Second, true; ; first = false {
		attempt, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := emit(attempt, p.Details())
		cancel()
		if err == nil {
			return
		}
		if first {
			logf("the target address policy is not on the audit trail yet, tried again until it is: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(2*wait, time.Minute)
	}
}
