package domain

import (
	"testing"
	"time"
)

// ADR-0252: what is certain, what is suspected, and what is neither.
func TestSCIMCalls_ASilenceIsToldForWhatItIs(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	const day = 24 * time.Hour
	week := SCIMSilenceRule{Provider: "corp", Quiet: 7 * day}
	calls := func(last, refused *time.Time) SCIMCalls {
		return SCIMCalls{Now: now, First: now.Add(-90 * day), Last: last, Refused: refused, RefusedToken: "old", InForce: true}
	}
	ended := func(last *time.Time, since time.Duration) SCIMCalls {
		c := calls(last, nil)
		c.InForce, c.Ended = false, now.Add(-since)
		return c
	}
	fresh := calls(nil, nil)
	fresh.First = now.Add(-6 * day)
	for name, c := range map[string]struct {
		calls SCIMCalls
		rule  SCIMSilenceRule
		want  string
	}{
		"calls":                                           {calls(ago(time.Minute), nil), week, ""},
		"quiet for six days":                              {calls(ago(6*day), nil), week, ""},
		"quiet for eight":                                 {calls(ago(8*day), nil), week, SCIMNoRequest},
		"quiet for eight, and it may":                     {calls(ago(8*day), nil), SCIMSilenceRule{Provider: "corp"}, ""},
		"quiet for eight, but we just came back":          {calls(ago(8*day), nil), SCIMSilenceRule{Provider: "corp", Quiet: 7 * day, TooSoon: true}, ""},
		"never called, its secret is of six days":         {fresh, week, ""},
		"never called, its secret is old":                 {calls(nil, nil), week, SCIMNoRequest},
		"its old secret, a last time after the new one":   {calls(ago(time.Hour), ago(59*time.Minute)), week, ""},
		"its old secret, and no other for an hour":        {calls(ago(3*time.Hour), ago(time.Minute)), week, SCIMSecretRefused},
		"its old secret, though it may be quiet":          {calls(ago(3*time.Hour), ago(time.Minute)), SCIMSilenceRule{TooSoon: true}, SCIMSecretRefused},
		"its old secret, long ago, and the new one since": {calls(ago(time.Minute), ago(day)), week, ""},
		"a secret never in use but once refused":          {calls(nil, ago(time.Second)), week, SCIMSecretRefused},
		"no secret for half an hour":                      {ended(ago(time.Hour), 30*time.Minute), week, ""},
		"no secret for two hours":                         {ended(ago(3*time.Hour), 2*time.Hour), week, SCIMNoSecret},
		"no secret, though we just came back":             {ended(ago(3*time.Hour), 2*time.Hour), SCIMSilenceRule{TooSoon: true}, SCIMNoSecret},
	} {
		t.Run(name, func(t *testing.T) {
			got, news := c.calls.Silence(nil, c.rule)
			if c.want == "" {
				if got != nil || news {
					t.Fatalf("told: %+v", got)
				}
				return
			}
			if got == nil || !news || got.Reason != c.want || got.Since != c.calls.Last || (got.RefusedToken != "") != (c.want == SCIMSecretRefused) {
				t.Fatalf("%+v %v", got, news)
			}
			// The same a moment later is no news.
			if again, news := c.calls.Silence(got, c.rule); again != got || news {
				t.Fatalf("told twice: %+v", again)
			}
		})
	}

	// Once told, only what is more certain is news.
	last := ago(8 * day)
	told := func(reason string) *SCIMSilence { return &SCIMSilence{Provider: "corp", Reason: reason, Since: last} }
	if got, news := calls(last, ago(time.Minute)).Silence(told(SCIMNoRequest), week); !news || got.Reason != SCIMSecretRefused {
		t.Errorf("a suspicion, then a certainty: %+v %v", got, news)
	}
	if got, news := ended(last, day).Silence(told(SCIMSecretRefused), week); !news || got.Reason != SCIMNoSecret {
		t.Errorf("and the last: %+v %v", got, news)
	}
	if got, news := calls(last, nil).Silence(told(SCIMNoSecret), week); news || got.Reason != SCIMNoSecret {
		t.Errorf("a new secret is not a request: %+v %v", got, news)
	}
	// Over with a request; a suspicion also when the threshold no longer has it, without a word.
	for _, reason := range []string{SCIMNoRequest, SCIMSecretRefused, SCIMNoSecret} {
		if got, news := calls(ago(time.Minute), nil).Silence(told(reason), week); got != nil || !news {
			t.Errorf("%s, and it calls: %+v %v", reason, got, news)
		}
		got, news := calls(last, nil).Silence(told(reason), SCIMSilenceRule{Provider: "corp"})
		if news || (got == nil) != (reason == SCIMNoRequest) {
			t.Errorf("%s, and the threshold is lifted: %+v %v", reason, got, news)
		}
	}
	if got, news := calls(ago(time.Minute), nil).Silence(&SCIMSilence{Reason: SCIMNoRequest}, week); got != nil || !news {
		t.Errorf("the first request ever: %+v %v", got, news)
	}
	if got, news := calls(last, nil).Silence(told(SCIMNoRequest), SCIMSilenceRule{Quiet: 7 * day, TooSoon: true}); got == nil || news {
		t.Errorf("a restart forgets what was told: %+v %v", got, news)
	}
}
