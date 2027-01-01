package engine

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/targetdial"
)

type sites struct {
	asked []agentlink.TunnelRequest
	left  time.Duration
	err   error
}

func (s *sites) Dial(ctx context.Context, in agentlink.TunnelRequest) (net.Conn, error) {
	ends, _ := ctx.Deadline()
	s.asked, s.left = append(s.asked, in), time.Until(ends)
	return nil, s.err
}

// ADR-0250: the database of a site is asked of its agents for this session, and never looked for directly.
func TestADatabaseOfASite(t *testing.T) {
	for name, open := range map[string]func(agentlink.DialFunc, agentlink.SiteDialer, *x509.CertPool) Engine{
		"postgresql": func(d agentlink.DialFunc, s agentlink.SiteDialer, r *x509.CertPool) Engine {
			return &PostgreSQL{Roots: r, Dial: d, Sites: s, Timeout: time.Second}
		},
		"mysql": func(d agentlink.DialFunc, s agentlink.SiteDialer, r *x509.CertPool) Engine {
			return &MySQL{Roots: r, Dial: d, Sites: s, Timeout: time.Second}
		},
		"redis": func(d agentlink.DialFunc, s agentlink.SiteDialer, r *x509.CertPool) Engine {
			return &Redis{Roots: r, Dial: d, Sites: s, Timeout: time.Second}
		},
		"mongodb": func(d agentlink.DialFunc, s agentlink.SiteDialer, r *x509.CertPool) Engine {
			return &MongoDB{Roots: r, Dial: d, Sites: s, Timeout: time.Second}
		},
		"sqlserver": func(d agentlink.DialFunc, s agentlink.SiteDialer, r *x509.CertPool) Engine {
			return &SQLServer{Roots: r, Dial: d, Sites: s, Timeout: time.Second}
		},
	} {
		for said, want := range map[string]string{"": CodeSiteUnreachable, agentlink.CodeSiteUnreachable: CodeSiteUnreachable, agentlink.CodeTargetRefused: CodeAddressRefused, agentlink.CodeTargetUnreachable: CodeUnreachable} {
			cred, err := proxycore.NewCredentialFetcher(vault{proxycore.Fetched{Type: "password", Material: []byte("x"), TargetHost: "db.site:5432", Site: "paris", TargetUser: "app", TargetDatabase: "0",
				DatabaseMode: ReadOnly, TLSCertificateSHA256: strings.Repeat("ab", 32), TargetDomain: "db.site"}}, "database-proxy").Fetch(context.Background(), "scope")
			if err != nil {
				t.Fatal(err)
			}
			cred.SessionID, cred.ActorID, cred.AccountID = "s1", "alice", "acc"
			fake := &sites{err: &agentlink.TunnelError{Code: said}}
			if said == "" {
				fake.err = errors.New("Agent Control is down")
			}
			_, err = open(func(context.Context, string, string) (net.Conn, error) {
				t.Errorf("%s: connected directly", name)
				return nil, errors.New("no")
			}, fake, x509.NewCertPool()).Open(context.Background(), cred)
			if got := failureCode(err); got != want {
				t.Errorf("%s, %q: %q, %v", name, said, got, err)
			}
			if len(fake.asked) != 1 || fake.asked[0] != (agentlink.TunnelRequest{Site: "paris", Address: "db.site:5432", SessionID: "s1", ActorID: "alice", AccountID: "acc"}) {
				t.Errorf("%s asked %+v", name, fake.asked)
			}
			if fake.left < agentlink.OpenTimeout {
				t.Errorf("%s leaves %s to Agent Control, which answers within %s", name, fake.left, agentlink.OpenTimeout)
			}
			if said == agentlink.CodeTargetRefused {
				if local := new(targetdial.RefusedError); errors.As(err, &local) {
					t.Errorf("%s: a refusal written by Agent Control would be written again", name)
				}
			}
		}
	}
}
