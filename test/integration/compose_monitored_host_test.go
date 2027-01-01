package integration_test

// Hosts that are watched on a Docker Compose installation (ADR-0251 d), as deploy/docker-compose/README.md adds
// them: to an installation that exists, from before Host Telemetry.

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
)

func TestCompose_AWatchedHostAddedToAnInstallation(t *testing.T) {
	if os.Getenv("COMPOSE_TEST") == "" {
		t.Skip("COMPOSE_TEST not set — skipping the docker-compose test (it builds and starts the whole stack)")
	}
	s := newComposeStack(t, "obcompose-hosts", 18982, 18924, "monitored-hosts", "PG_PASSWORD_HOST_TELEMETRY")
	s.up()
	const gatewayURL = "http://127.0.0.1:18982"
	s.run("root-pw-123456\n", "run", "--rm", "-T", "cli", "user", "create", "-authn", "unix:///run/openbastion/authentication/internal.sock", "-username", "root-admin", "-roles", "platform-admin,host-admin")
	admin, _ := gatewayLogin(t, gatewayURL, "root-admin", "root-pw-123456")
	for _, resource := range []string{"host-agent", "host-telemetry"} {
		if status := gatewayCreatePolicy(t, gatewayURL, admin, resource, "host-admin", resource+":*", "allow", "ignored"); status != http.StatusCreated {
			t.Fatalf("policy %s: %d", resource, status)
		}
	}
	api := func(method, path string, body any) (int, string) {
		t.Helper()
		return gatewayJSONRequest(t, gatewayURL, method, path, admin, body, nil)
	}
	web := map[string]any{"name": "web", "addresses": []string{"web.example"}}
	if status, answer := api(http.MethodPost, "/hosts", web); status != http.StatusNotImplemented {
		t.Fatalf("a host without Host Telemetry: %d %s", status, answer)
	}

	s.add("HOST_AGENT_PUBLIC_ENDPOINT=127.0.0.1:18944\nOB_HOSTS_PORT=18944\nHOST_TELEMETRY_BASTION_ADDRESSES=192.0.2.7\n")
	waitUntil(t, 30*time.Second, "the Gateway to know the hosts", func() bool {
		time.Sleep(time.Second) // each client has a budget of requests (ADR-0014)
		status, _ := api(http.MethodGet, "/hosts", nil)
		return status == http.StatusOK
	})
	status, enrolment := api(http.MethodPost, "/hosts", web)
	if status != http.StatusCreated {
		t.Fatalf("a host: %d %s", status, enrolment)
	}
	login := func(port int, address, session string) hostevents.Event {
		return hostevents.Event{Kind: hostevents.KindLogin, At: time.Now().UTC(), Account: "root", Method: "publickey", Address: address, Port: port, Session: session}
	}
	// One from OpenBastion, one from elsewhere, and a session the Session Broker, once asked, does not know.
	enrolHost(t, enrolment).say(t, login(1, "192.0.2.7", ""), login(2, "203.0.113.9", ""), login(3, "192.0.2.7", "session_0000000000000000"))
	waitUntil(t, 45*time.Second, "what each login is", func() bool {
		time.Sleep(2 * time.Second)
		_, answer := api(http.MethodGet, "/host-events?host=web", nil)
		var page struct {
			Items []struct {
				Port   int
				Origin string
			}
		}
		_ = json.Unmarshal([]byte(answer), &page)
		got := map[int]string{}
		for _, e := range page.Items {
			got[e.Port] = e.Origin
		}
		return len(got) == 3 && got[1] == "bastion" && got[2] == "outside" && got[3] == "outside"
	})
}
