package infrastructure

import (
	"context"
	"errors"
	"testing"
)

func TestSSHTerminalDialerRejectsMissingRuntimeOrTicket(t *testing.T) {
	for _, tc := range []struct {
		name             string
		dialer           *SSHTerminalWebSocketDialer
		endpoint, ticket string
	}{
		{name: "nil dialer"},
		{name: "nil runtime", dialer: &SSHTerminalWebSocketDialer{}, endpoint: "ssh-proxy:8085", ticket: "secret"},
		{name: "missing ticket", dialer: &SSHTerminalWebSocketDialer{}, endpoint: "ssh-proxy:8085"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var d *SSHTerminalWebSocketDialer
			if tc.dialer != nil {
				d = tc.dialer
			}
			_, err := d.Dial(context.Background(), tc.endpoint, tc.ticket)
			if !errors.Is(err, ErrSSHTerminalDialInvalid) {
				t.Fatalf("error=%v", err)
			}
		})
	}
}

func TestSSHTerminalDialerRejectsUntrustedEndpointShapes(t *testing.T) {
	d := &SSHTerminalWebSocketDialer{}
	for _, endpoint := range []string{"", "ssh-proxy", "ssh-proxy:8085/path", "user@ssh-proxy:8085", "ssh-proxy:8085?x=y", "ssh-proxy:8085#fragment", "https://ssh-proxy:8085"} {
		t.Run(endpoint, func(t *testing.T) {
			_, err := d.Dial(context.Background(), endpoint, "secret-ticket")
			if !errors.Is(err, ErrSSHTerminalDialInvalid) {
				t.Fatalf("endpoint %q error=%v", endpoint, err)
			}
		})
	}
}
