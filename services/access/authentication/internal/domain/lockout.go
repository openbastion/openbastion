package domain

import (
	"context"
	"time"
)

// LockoutPolicy bounds the failures of one login identifier (ADR-0181 §3): Threshold failures within
// Window lock it for Duration.
type LockoutPolicy struct {
	Threshold int
	Window    time.Duration
	Duration  time.Duration
}

// LoginFailureRepository keeps the failed logins of each identifier, known only by its MAC
// (ADR-0181 §1, §2), shared by every replica. A failure of the repository is an error, never "not
// locked": the caller fails closed.
type LoginFailureRepository interface {
	// LockedUntil is the end of the identifier's lock; zero when it is not locked at now.
	LockedUntil(ctx context.Context, mac []byte, now time.Time) (time.Time, error)
	// RecordFailure counts one failure at now. A window past its end starts again at one. At the
	// threshold, the identifier is locked until now+Duration and its count starts again; the end of
	// that lock is returned, once — zero for every failure that starts no lock.
	RecordFailure(ctx context.Context, mac []byte, now time.Time, p LockoutPolicy) (time.Time, error)
	// ClearFailures forgets the identifier: its count and its lock. True when there was something.
	ClearFailures(ctx context.Context, mac []byte) (bool, error)
	// PurgeFailures removes the identifiers whose window ended before now and that are not locked.
	PurgeFailures(ctx context.Context, now time.Time, window time.Duration) (int64, error)
}
