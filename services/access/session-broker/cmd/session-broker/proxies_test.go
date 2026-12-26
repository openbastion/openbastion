package main

import (
	"testing"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

// A proxy keeps its name, which a live session finds it by (ADR-0046), however its port is
// written; on a socket it is the socket, and the Gateway is sent there (ADR-0235).
func TestProxyInstances_NamesAndPlaces(t *testing.T) {
	plain, err := mtls.SetupWith(mtls.SessionBroker, mtls.Settings{Mode: mtls.Disabled})
	if err != nil {
		t.Fatal(err)
	}
	const socket = "unix:///run/openbastion/rdp-vnc-proxy/internal.sock"
	upstream := func(address, service string) mtls.Upstream {
		if address == socket { // what a runtime under mutual TLS answers
			return mtls.Upstream{Address: socket, BaseURL: "https://" + service}
		}
		u, err := plain.Upstream(service, address)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	for address, want := range map[string]struct{ name, base, place string }{
		"http://127.0.0.1:8090": {"http://127.0.0.1:8090", "http://127.0.0.1:8090", "127.0.0.1:8090"},
		"tcp://127.0.0.1:8090":  {"http://127.0.0.1:8090", "http://127.0.0.1:8090", "127.0.0.1:8090"},
		socket:                  {socket, "https://rdp-vnc-proxy", socket},
	} {
		got := proxyInstances([]string{address}, mtls.RDPVNCProxy, upstream)
		client := got[0].Client.(*infrastructure.ProxyClientHTTPClient)
		if got[0].Name != want.name || client.BaseURL != want.base || client.ScreenEndpoint() != want.place {
			t.Errorf("%s: name %q, called at %q, screens at %q; want %+v", address, got[0].Name, client.BaseURL, client.ScreenEndpoint(), want)
		}
		pool, err := infrastructure.NewProxyPool(got)
		if err != nil {
			t.Fatal(err)
		}
		if place, err := pool.ControlEndpoint("session"); err != nil || place != want.place {
			t.Errorf("%s: the Gateway is sent to %q, %v; want %q", address, place, err, want.place)
		}
	}
}
