package internal

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/targetdial"
)

// What Agent Control asks for is opened only if the site allows it, whatever Agent Control says.
func TestTunnel_TheSiteDecides(t *testing.T) {
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	reached := make(chan struct{}, 8)
	go func() {
		for {
			c, err := target.Accept()
			if err != nil {
				return
			}
			reached <- struct{}{}
			_, _ = c.Write([]byte("banner"))
			_ = c.Close()
		}
	}()
	port := target.Addr().(*net.TCPAddr).Port
	list := "127.0.0.0/8:" + target.Addr().String()[len("127.0.0.1:"):] + "\n"
	loopback, err := targetdial.ParsePolicy("127.0.0.0/8", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		what, list     string
		policy         targetdial.Policy
		open           int
		want, category string
	}{
		{"no list", "", loopback, 0, agentlink.TypeRefused, agentlink.RefusedNotAllowed},
		{"a list that cannot be read", "everything\n", loopback, 0, agentlink.TypeRefused, agentlink.RefusedNotAllowed},
		{"another port", "127.0.0.0/8:1\n", loopback, 0, agentlink.TypeRefused, agentlink.RefusedNotAllowed},
		{"more tunnels than it may", list, loopback, agentlink.MaxTunnels, agentlink.TypeRefused, agentlink.RefusedTooMany},
		{"what the site allows", list, loopback, agentlink.MaxTunnels - 1, agentlink.TypeOpened, ""},
	} {
		t.Run(c.what, func(t *testing.T) {
			dir := t.TempDir()
			if c.list != "" {
				if err := os.WriteFile(filepath.Join(dir, AllowedFile), []byte(c.list), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			control, link := net.Pipe()
			defer control.Close()
			_ = control.SetDeadline(time.Now().Add(5 * time.Second))
			a := &Agent{Dir: dir, Policy: c.policy, tunnels: c.open}
			ended := make(chan struct{})
			go func() {
				defer close(ended)
				defer link.Close()
				a.tunnel(t.Context(), link, agentlink.Message{Type: agentlink.TypeOpen, Tunnel: "t", Host: "127.0.0.1", Port: port})
			}()
			m, err := agentlink.Read(control)
			if err != nil || m.Type != c.want || m.Category != c.category {
				t.Fatalf("answered %+v, %v", m, err)
			}
			if c.want == agentlink.TypeOpened {
				if got, _ := io.ReadAll(control); string(got) != "banner" {
					t.Errorf("read %q", got)
				}
				<-reached
			}
			<-ended
			if a.tunnels != c.open {
				t.Errorf("%d tunnels are counted afterwards, %d before", a.tunnels, c.open)
			}
			if len(reached) != 0 {
				t.Error("the target was reached")
			}
		})
	}
}
