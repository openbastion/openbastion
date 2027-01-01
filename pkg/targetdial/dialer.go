package targetdial

import (
	"context"
	"net"
	"net/netip"
	"sync"
	"syscall"
	"time"
)

// DefaultTimeout bounds a connection whose Dialer names no timeout.
const DefaultTimeout = 10 * time.Second

// Dialer opens connections to targets under a Policy. The zero value is strict and usable.
type Dialer struct {
	Policy  Policy
	Timeout time.Duration
	// Resolver is net.DefaultResolver when nil.
	Resolver *net.Resolver
	// Permits, when set, judges each address and port after Policy, and can only refuse more: the local
	// list of an agent (ADR-0250). Its refusal should be a *RefusedError. No service of the cluster is
	// opened under it.
	Permits func(netip.AddrPort) error
}

// DialContext connects to address. A service of the cluster the policy opens is reached at the address it was
// opened at. Of any other, every address its host resolves to is judged when, and only if,
// it is about to be tried, before a packet leaves. The first refusal ends the attempt: the next
// address is not tried, and a connection another address obtained meanwhile is closed. The error
// then is a *RefusedError.
func (d *Dialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	timeout := d.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if s, ok := d.Policy.serviceAt(address); ok && d.Permits == nil {
		return d.dialService(ctx, network, s)
	}

	var mu sync.Mutex // two address families may be tried at once
	var refusal error
	dialer := net.Dialer{
		Resolver: d.Resolver,
		Control: func(_, resolved string, _ syscall.RawConn) error {
			err := d.check(resolved)
			if err != nil {
				mu.Lock()
				if refusal == nil {
					refusal = err
				}
				mu.Unlock()
				cancel()
			}
			return err
		},
	}
	conn, err := dialer.DialContext(ctx, network, address)
	mu.Lock()
	defer mu.Unlock()
	if refusal != nil {
		if conn != nil {
			_ = conn.Close()
		}
		return nil, refusal
	}
	return conn, err
}

func (d *Dialer) check(address string) error {
	if err := d.Policy.checkSocket(address); err != nil || d.Permits == nil {
		return err
	}
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return &RefusedError{Category: CategoryUnreadable}
	}
	return d.Permits(netip.AddrPortFrom(ap.Addr().WithZone("").Unmap(), ap.Port()))
}

// checkSocket judges the address:port a socket is about to connect to. What it cannot read, a unix
// path included, is refused.
func (p Policy) checkSocket(address string) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return &RefusedError{Category: CategoryUnreadable}
	}
	return p.Check(ap.Addr())
}
