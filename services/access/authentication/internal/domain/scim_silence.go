package domain

// A provider that no longer calls (ADR-0252): its departures no longer arrive.

import "time"

// Why a provider is silent, from a suspicion to a certainty.
const (
	SCIMNoRequest     = "no_request"     // for longer than its threshold: a quiet company, or a fault
	SCIMSecretRefused = "secret_refused" // one revoked or ended is still used, and none in force is
	SCIMNoSecret      = "no_secret"      // none is in force: whatever it sends is refused
)

// SCIMSilenceGrace is how long a provider has to use its new secret, or an administrator to make it.
const SCIMSilenceGrace = time.Hour

var scimSilenceRank = map[string]int{SCIMNoRequest: 1, SCIMSecretRefused: 2, SCIMNoSecret: 3}

// SCIMSilence is a silence that was told.
type SCIMSilence struct {
	Provider, Reason string
	Since            *time.Time // the last request with a secret in force; nil: there never was one
	RefusedToken     string     // of SCIMSecretRefused, when it is told
	HeardAt          *time.Time // the request that ended it
}

// SCIMCalls is what the secrets of a provider say of its calls.
type SCIMCalls struct {
	Now          time.Time
	First        time.Time  // when its first secret was made
	Last         *time.Time // its last request with a secret in force
	Refused      *time.Time // the last with one that no longer was
	RefusedToken string
	InForce      bool
	Ended        time.Time // when the last of its secrets ended, if none is in force
}

// SCIMSilenceRule is how long a provider may say nothing; zero: as long as it likes.
type SCIMSilenceRule struct {
	Provider string
	Quiet    time.Duration
	// TooSoon: this service was not there to hear it, or hardly. What is certain is told even so.
	TooSoon bool
}

func (c SCIMCalls) quiet(r SCIMSilenceRule) bool {
	from := c.First
	if c.Last != nil {
		from = *c.Last
	}
	return r.Quiet > 0 && from.Before(c.Now.Add(-r.Quiet))
}

func (c SCIMCalls) reason(r SCIMSilenceRule) string {
	switch {
	case !c.InForce && c.Ended.Before(c.Now.Add(-SCIMSilenceGrace)):
		return SCIMNoSecret
	case c.Refused != nil && (c.Last == nil || c.Refused.After(c.Last.Add(SCIMSilenceGrace))):
		return SCIMSecretRefused
	case !r.TooSoon && c.quiet(r):
		return SCIMNoRequest
	}
	return ""
}

// Silence is what becomes of told, the silence already told of a provider or nil: what to keep of it
// now, nil when it is over, and whether that is news. It is over when the provider calls, or, for a
// mere suspicion, when its threshold no longer suspects it, which is no news.
func (c SCIMCalls) Silence(told *SCIMSilence, r SCIMSilenceRule) (now *SCIMSilence, news bool) {
	if told != nil {
		if c.Last != nil && (told.Since == nil || c.Last.After(*told.Since)) {
			return nil, true
		}
		if told.Reason == SCIMNoRequest && !c.quiet(r) && c.reason(r) == "" {
			return nil, false
		}
	}
	reason := c.reason(r)
	if reason == "" || told != nil && scimSilenceRank[reason] <= scimSilenceRank[told.Reason] {
		return told, false
	}
	s := &SCIMSilence{Provider: r.Provider, Reason: reason, Since: c.Last}
	if reason == SCIMSecretRefused {
		s.RefusedToken = c.RefusedToken
	}
	return s, true
}
