package proxycore

import (
	"context"
	"errors"
)

// ErrNoWaiver: the session of a database or of a pod is recorded, or is not opened (ADR-0237 §21,
// ADR-0238).
var ErrNoWaiver = errors.New("proxycore: this session cannot waive its recording")

// ServeRecorded runs one connection that is always recorded, to a database or to a pod, through the lifecycle of every session:
// admission by the recorder, a one-use credential, then relay, which ends at the deadline or at a
// revocation. relay may purge the credential as soon as the target has accepted it.
func (l *Listener) ServeRecorded(ctx context.Context, meta SessionMetadata, relay func(ctx context.Context, cred *Credential) error) error {
	if meta.BreakGlass {
		return ErrNoWaiver
	}
	return l.serveWithRelay(ctx, meta, nil, func(relayCtx, _ context.Context, cred *Credential) error { return relay(relayCtx, cred) })
}
