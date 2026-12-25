package engine

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
)

// rdpOpeningWait is how long a connection waits for the one before it at most: its opening, then
// what rdpLogonGrace leaves it. Past that it opens all the same: an account is never locked by a
// target that does not answer.
const rdpOpeningWait = 10 * time.Second

// rdpOpenings makes the connections to one Windows account open one after the other (ADR-0232).
// Windows gives a new connection the session of the one before it, and cuts that one off: cut
// before Windows said the session is open, it leaves it black for both. An operator who reloads
// the tab right after opening does exactly that, and Leave cannot help: the first connection is
// still being left when the second arrives.
//
// One for the process, not a field of the codec: a codec built without it would lose the guarantee
// without a word. Another replica of the proxy has its own.
var rdpOpenings = &rdpOpeningQueue{last: map[string]*rdpOpening{}}

type rdpOpeningQueue struct {
	mu   sync.Mutex
	last map[string]*rdpOpening
}

// rdpOpening is one connection, from its request until another may take its session over.
type rdpOpening struct {
	queue   *rdpOpeningQueue
	account string
	settled chan struct{}
	once    sync.Once
}

// rdpOpeningAccount names the Windows session a connection gets: the machine, by the certificate
// pinned for it whatever the address it is reached at, and the user, whose case Windows ignores.
func rdpOpeningAccount(cred *proxycore.Credential) string {
	return strings.ToLower(cred.TLSCertificateSHA256 + "/" + cred.TargetUser)
}

// enter waits for its turn on the account, limit at most, and holds it until settle.
func (q *rdpOpeningQueue) enter(ctx context.Context, account string, limit time.Duration) (*rdpOpening, error) {
	opening := &rdpOpening{queue: q, account: account, settled: make(chan struct{})}
	q.mu.Lock()
	before := q.last[account]
	q.last[account] = opening
	q.mu.Unlock()
	if before == nil {
		return opening, nil
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case <-before.settled:
	case <-timer.C:
		log.Printf("rdp-vnc-proxy: the connection before this one to the same account is not settled after %v: opening all the same", limit)
	case <-ctx.Done():
		// Those behind still wait for the one before, not for this one, which never opened.
		go func() { <-before.settled; opening.settle() }()
		return nil, ctx.Err()
	}
	return opening, nil
}

// settle lets the next connection to the account open. Settling twice is settling once.
func (o *rdpOpening) settle() {
	o.once.Do(func() {
		o.queue.mu.Lock()
		if o.queue.last[o.account] == o {
			delete(o.queue.last, o.account)
		}
		o.queue.mu.Unlock()
		close(o.settled)
	})
}

// settleOnceOpen settles when Windows says the user's session is open, when the connection has
// ended, or at the deadline: a target that never says it.
func (o *rdpOpening) settleOnceOpen(target rdpScreenSession, ended <-chan struct{}, deadline time.Time) {
	defer o.settle()
	teller, ok := target.(rdpLogonTeller)
	if !ok {
		return
	}
	limit := time.NewTimer(time.Until(deadline))
	defer limit.Stop()
	poll := time.NewTicker(rdpLogonPoll)
	defer poll.Stop()
	for !teller.LogonNotified() {
		select {
		case <-ended:
			return
		case <-limit.C:
			return
		case <-poll.C:
		}
	}
}
