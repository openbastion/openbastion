package agentlink

import (
	"context"
	"errors"
	"fmt"
	"net"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/targetdial"
)

// SiteDialer opens a connection to a target of a remote site (ADR-0250).
type SiteDialer interface {
	Dial(ctx context.Context, in TunnelRequest) (net.Conn, error)
}

// DialFunc connects to an address.
type DialFunc = func(ctx context.Context, network, address string) (net.Conn, error)

// ErrSiteUnreachable: the connection to the target was not even tried.
var ErrSiteUnreachable = errors.New("agentlink: the site of the target cannot be reached")

// Through is how to connect for in: direct without a site, and otherwise through the agents of the site or
// not at all, since the address is the site's and may be another machine's here. in.Address is the
// address asked each time.
func Through(direct DialFunc, sites SiteDialer, in TunnelRequest) DialFunc {
	if in.Site == "" {
		return direct
	}
	return func(ctx context.Context, _, address string) (net.Conn, error) {
		if sites == nil {
			return nil, &SiteError{errors.New("no Agent Control is configured (AGENT_CONTROL_URL)")}
		}
		asked := in
		asked.Address = address
		conn, err := sites.Dial(ctx, asked)
		if err != nil {
			return nil, &SiteError{err}
		}
		return conn, nil
	}
}

// SiteError is why there is no connection to a target of a site. It is targetdial.ErrRefused when the
// agent refused the address, without the details of a *targetdial.RefusedError: Agent Control has already
// written that refusal to the audit.
type SiteError struct{ Err error }

func (e *SiteError) Error() string { return e.Err.Error() }
func (e *SiteError) Unwrap() error { return e.Err }

func (e *SiteError) Is(target error) bool {
	var said *TunnelError
	heard := errors.As(e.Err, &said)
	switch target {
	case targetdial.ErrRefused:
		return heard && said.Code == CodeTargetRefused
	case ErrSiteUnreachable:
		return !heard || said.Code != CodeTargetRefused && said.Code != CodeTargetUnreachable
	}
	return false
}

// SitesFromEnv is the way to the remote sites that AGENT_CONTROL_URL names, or nil without it.
func SitesFromEnv(rt *mtls.Runtime, getenv func(string) string) (SiteDialer, error) {
	address := getenv("AGENT_CONTROL_URL")
	if address == "" {
		return nil, nil
	}
	if _, err := rt.Origin(mtls.Peer{URL: address, Service: mtls.AgentControl}); err != nil {
		return nil, fmt.Errorf("AGENT_CONTROL_URL: %w", err)
	}
	return &Dialer{Runtime: rt, Address: address}, nil
}
