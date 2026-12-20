package infrastructure_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

func TestProtocolProxyRouterRoutesVNCWithoutSSHFallback(t *testing.T) {
	ssh := &fakeInstance{name: "ssh"}
	vnc := &fakeInstance{name: "vnc"}
	sshPool, err := infrastructure.NewProxyPool([]infrastructure.ProxyInstance{{Name: "ssh", Client: ssh}})
	if err != nil {
		t.Fatal(err)
	}
	vncPool, err := infrastructure.NewProxyPool([]infrastructure.ProxyInstance{{Name: "vnc", Client: vnc}})
	if err != nil {
		t.Fatal(err)
	}
	router, err := infrastructure.NewProtocolProxyRouter(map[string]*infrastructure.ProxyPool{"ssh": sshPool, "vnc": vncPool})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := router.EstablishSession(context.Background(), "v1", "vnc", "target:5900", "operator", "scope", time.Minute, false, domain.ClipboardRights{}, domain.ScreenChoice{}); err != nil {
		t.Fatal(err)
	}
	if vnc.establishes != 1 || ssh.establishes != 0 {
		t.Fatalf("VNC calls=%d SSH calls=%d", vnc.establishes, ssh.establishes)
	}
	// RDP goes to the screen proxies, never to SSH's (ADR-0088): whether it is open is decided
	// before, by the Broker, and again by the proxy.
	if _, _, err := router.EstablishSession(context.Background(), "r1", "rdp", "target:3389", "operator", "scope", time.Minute, false, domain.ClipboardRights{}, domain.ScreenChoice{}); err != nil {
		t.Fatal(err)
	}
	if vnc.establishes != 2 || ssh.establishes != 0 {
		t.Fatalf("RDP: VNC calls=%d SSH calls=%d", vnc.establishes, ssh.establishes)
	}
}

func TestProtocolProxyRouterResolvesPrivateSSHControlEndpoint(t *testing.T) {
	sshPool, err := infrastructure.NewProxyPool([]infrastructure.ProxyInstance{{Name: "https://ssh-a.internal:8085", Client: &fakeInstance{name: "ssh-a"}}, {Name: "https://ssh-b.internal:8085", Client: &fakeInstance{name: "ssh-b"}}})
	if err != nil {
		t.Fatal(err)
	}
	vncPool, err := infrastructure.NewProxyPool([]infrastructure.ProxyInstance{{Name: "https://screen.internal:8090", Client: &fakeInstance{name: "screen"}}})
	if err != nil {
		t.Fatal(err)
	}
	router, err := infrastructure.NewProtocolProxyRouter(map[string]*infrastructure.ProxyPool{"ssh": sshPool, "vnc": vncPool})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 40; i++ {
		sessionID := fmt.Sprintf("ssh-session-%d", i)
		got, err := router.ProxyControlEndpoint("ssh", sessionID)
		if err != nil {
			t.Fatal(err)
		}
		if got != "ssh-a.internal:8085" && got != "ssh-b.internal:8085" {
			t.Fatalf("unexpected SSH control endpoint %q", got)
		}
	}
	got, err := router.ProxyControlEndpoint("rdp", "screen-session")
	if err != nil || got != "screen.internal:8090" {
		t.Fatalf("RDP control endpoint=%q err=%v", got, err)
	}
}

func TestProtocolProxyRouterShadowOnlyUsesScreenPoolForRDPAndVNC(t *testing.T) {
	ssh := &fakeInstance{name: "ssh"}
	screen := &fakeInstance{name: "screen"}
	sshPool, _ := infrastructure.NewProxyPool([]infrastructure.ProxyInstance{{Name: "ssh", Client: ssh}})
	screenPool, _ := infrastructure.NewProxyPool([]infrastructure.ProxyInstance{{Name: "screen", Client: screen}})
	router, err := infrastructure.NewProtocolProxyRouter(map[string]*infrastructure.ProxyPool{"ssh": sshPool, "vnc": screenPool})
	if err != nil {
		t.Fatal(err)
	}
	for _, protocol := range []string{"rdp", "vnc"} {
		if _, _, _, err := router.EstablishShadowAttachment(context.Background(), protocol, "session-1", "request-1", "lease_"+strings.Repeat("a", 64), 30*time.Second, 15*time.Second, time.Now().Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		if err := router.RevokeShadowAttachment(context.Background(), protocol, "session-1", "request-1"); err != nil {
			t.Fatal(err)
		}
	}
	if len(screen.shadowEstablishes) != 2 || len(screen.shadowRevokes) != 2 || len(ssh.shadowEstablishes) != 0 || len(ssh.shadowRevokes) != 0 {
		t.Fatalf("RDP/VNC Shadow used wrong pool: screen=%+v ssh=%+v", screen, ssh)
	}
	if _, _, _, err := router.EstablishShadowAttachment(context.Background(), "ssh", "session-1", "request-1", "lease_"+strings.Repeat("a", 64), 30*time.Second, 15*time.Second, time.Now().Add(time.Minute)); err == nil {
		t.Fatal("SSH Shadow unexpectedly supported")
	}
}
