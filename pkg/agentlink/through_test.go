package agentlink

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/targetdial"
)

type sitesFunc func(TunnelRequest) (net.Conn, error)

func (f sitesFunc) Dial(_ context.Context, in TunnelRequest) (net.Conn, error) { return f(in) }

// A target of a site is never looked for directly, whatever happens there.
func TestThrough(t *testing.T) {
	here, there := net.Pipe()
	direct := 0
	dial := func(context.Context, string, string) (net.Conn, error) { direct++; return here, nil }
	said := func(code string) SiteDialer {
		return sitesFunc(func(TunnelRequest) (net.Conn, error) { return nil, &TunnelError{Code: code} })
	}
	for name, tc := range map[string]struct {
		sites                SiteDialer
		refused, unreachable bool
	}{
		"no Agent Control": {nil, false, true},
		"it is down":       {sitesFunc(func(TunnelRequest) (net.Conn, error) { return nil, errors.New("reset") }), false, true},
		"no agent":         {said(CodeSiteUnreachable), false, true},
		"no audit":         {said(CodeUnavailable), false, true},
		"refused there":    {said(CodeTargetRefused), true, false},
		"a closed port":    {said(CodeTargetUnreachable), false, false},
	} {
		conn, err := Through(dial, tc.sites, TunnelRequest{Site: "paris"})(t.Context(), "tcp", "db:5432")
		var local *targetdial.RefusedError
		if conn != nil || err == nil || errors.Is(err, targetdial.ErrRefused) != tc.refused || errors.Is(err, ErrSiteUnreachable) != tc.unreachable || errors.As(err, &local) {
			t.Errorf("%s: %v, %v", name, conn, err)
		}
	}
	if direct != 0 {
		t.Fatalf("connected %d times directly", direct)
	}
	var asked TunnelRequest
	sites := sitesFunc(func(in TunnelRequest) (net.Conn, error) { asked = in; return there, nil })
	in := TunnelRequest{Site: "paris", SessionID: "s", ActorID: "a", AccountID: "c"}
	conn, err := Through(dial, sites, in)(t.Context(), "tcp", "kdc:88")
	if in.Address = "kdc:88"; err != nil || conn != there || asked != in {
		t.Errorf("%v, asked %+v", err, asked)
	}
	if conn, err := Through(dial, sites, TunnelRequest{})(t.Context(), "tcp", "db:5432"); err != nil || conn != here || direct != 1 {
		t.Errorf("without a site: %v", err)
	}
}

func TestSitesFromEnv(t *testing.T) {
	rt, err := mtls.SetupWith(mtls.DatabaseProxy, mtls.Settings{Mode: mtls.Disabled})
	if err != nil {
		t.Fatal(err)
	}
	for address, want := range map[string]struct{ set, fails bool }{"": {}, "http://agent-control:8094": {true, false}, "agent-control": {false, true}} {
		sites, err := SitesFromEnv(rt, func(string) string { return address })
		if (sites != nil) != want.set || (err != nil) != want.fails {
			t.Errorf("%q: %v, %v", address, sites, err)
		}
	}
}
