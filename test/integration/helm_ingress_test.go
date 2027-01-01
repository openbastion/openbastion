package integration_test

// The example of docs/deployment/kubernetes.md §4: the Traefik that k3s installs, before the Gateway. The two
// files of deploy/helm/examples are applied as they are given.

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
	"gopkg.in/yaml.v3"
)

var traefikImages = []string{"rancher/klipper-helm:v0.13.3-build20261021", "rancher/klipper-lb:v0.4.17", "rancher/mirrored-library-traefik:3.7.15"}

func TestHelmIngress_TraefikStandsBeforeTheGateway(t *testing.T) {
	l := startHelmLab(t, 1, traefikImages...)
	l.gateway = "https://bastion.example.com"
	examples := filepath.Join(repoRoot(t), "deploy/helm/examples")

	leaf := l.leaf(t, l.public, "gateway", nil, "bastion.example.com")
	l.apply(t, object{"apiVersion": "v1", "kind": "ConfigMap", "metadata": object{"name": "gateway-ca", "namespace": helmNamespace}, "data": object{"ca.crt": string(l.public.CertPEM())}},
		object{"apiVersion": "v1", "kind": "Secret", "type": "kubernetes.io/tls", "metadata": object{"name": "bastion-tls", "namespace": helmNamespace},
			"stringData": object{"tls.crt": string(leaf.CertPEM), "tls.key": string(leaf.KeyPEM)}})
	waitUntil(t, 3*time.Minute, "k3s to have its Traefik", func() bool {
		out, _ := l.try("", l.kubectl, "-n", "kube-system", "get", "deployment", "traefik", "-o", "jsonpath={.status.readyReplicas}")
		return out == "1"
	})
	if out, err := l.try("", l.kubectl, "apply", "-f", filepath.Join(examples, "traefik.yaml")); err != nil {
		t.Fatalf("traefik.yaml: %v\n%s", err, out)
	}
	for _, name := range []string{"traefik-agents.yaml", "traefik-hosts.yaml"} {
		if out, err := l.try("", l.kubectl, "apply", "-f", filepath.Join(examples, name)); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
	}
	example := l.prepareSites(t, "", object{})
	l.prepareService(t, "host-telemetry")
	for _, name := range []string{"traefik-values.yaml", "traefik-agents-values.yaml", "traefik-hosts-values.yaml"} {
		raw, err := os.ReadFile(filepath.Join(examples, name))
		if err != nil {
			t.Fatal(err)
		}
		var values object
		if err := yaml.Unmarshal(raw, &values); err != nil {
			t.Fatal(err)
		}
		mergeInto(example, values)
	}
	screens, onboardScreen := l.withScreens(t)
	l.install(t, "install", l.values(1, screens, object{"gateway": object{"service": object{"type": "ClusterIP"}}}, example))
	waitUntil(t, 2*time.Minute, "Traefik to keep the clients' addresses", func() bool {
		out, _ := l.try("", l.kubectl, "-n", "kube-system", "get", "service", "traefik", "-o", "jsonpath={.spec.externalTrafficPolicy}")
		return out == "Local"
	})
	j := l.begin(t)

	t.Run("a session and a screen", func(t *testing.T) {
		id, _, sh := l.open(t, j)
		if err := sh.answers("whoami"); err != nil {
			t.Fatal(err)
		}
		l.commandsOf(t, j, id, "whoami")
		onboardScreen(j)
		if err := l.tryScreen(j); err != nil { // its frames come over a WebSocket
			t.Fatal(err)
		}
	})

	t.Run("the agent of a remote site, on the same port", func(t *testing.T) {
		s := l.addSite(t, j, "agents.example.com:"+l.ip(10))
		s.addAgent(t, "a1")
		waitUntil(t, time.Minute, "the agent to wait", func() bool { return s.present()["a1"] == 1 })
		s.several(t, 1)
	})

	t.Run("the agent of a watched host, on the same port", func(t *testing.T) {
		for _, resource := range []string{"host-agent", "host-telemetry"} {
			if status := gatewayCreatePolicy(t, j.gateway, j.admin, resource, "vault-admin", resource+":*", "allow", "ignored"); status != http.StatusCreated {
				t.Fatalf("the policy of %s: %d", resource, status)
			}
		}
		status, enrolment := l.request(j, j.admin, http.MethodPost, "/hosts", object{"name": "web", "addresses": []string{"web.example"}})
		if status != http.StatusCreated {
			t.Fatalf("a host: %d %s", status, enrolment)
		}
		enrolHost(t, enrolment, l.ip(10)+":443").say(t, hostevents.Event{Kind: hostevents.KindLogin, At: time.Now().UTC(), Account: "root", Method: "publickey", Address: "203.0.113.9", Port: 4022})
		if kept := l.loginsOf(t, j, "web"); kept[4022] != 1 {
			t.Errorf("the login is not there: %v", kept)
		}
	})

	t.Run("nothing but Traefik reaches the Gateway", func(t *testing.T) {
		l.probePod(t, "default", "outsider", object{})
		l.probePod(t, "kube-system", "neighbour", object{})
		gateway, agents := l.podIP(t, "api-gateway")+":8443", l.podIP(t, "agent-control")+":8443"
		for _, pod := range [][2]string{{"default", "outsider"}, {"kube-system", "neighbour"}} {
			if !l.reaches(pod[0], pod[1], l.ip(labTarget)+":2022") {
				t.Fatalf("%s reaches nothing: this proves nothing", pod[1])
			}
			if l.reaches(pod[0], pod[1], gateway) {
				t.Errorf("%s reaches the Gateway", pod[1])
			}
			if l.reaches(pod[0], pod[1], agents) {
				t.Errorf("%s reaches the port of the agents", pod[1])
			}
		}
	})

	// Each client has a budget of its own, whatever it says of its address (ADR-0015).
	t.Run("the Gateway knows the address of each client", func(t *testing.T) {
		c := l.network + "-redis"
		l.docker(t, "exec", "-u", "0", c, "sh", "-c", "echo '"+l.ip(10)+" bastion.example.com' >> /etc/hosts")
		attempts := l.docker(t, "exec", c, "sh", "-c", fmt.Sprintf(`for i in $(seq 30); do wget -q -O /dev/null --no-check-certificate --header 'Content-Type: application/json' --header "X-Forwarded-For: 203.0.113.$i" \
			--post-data '{"username":"nobody-'$i'","password":"wrong"}' %s/auth/login 2>&1; done; true`, l.gateway))
		if !strings.Contains(attempts, " 401") || !strings.Contains(attempts, " 429") {
			t.Fatalf("the other client did not spend its budget:\n%s", attempts)
		}
		if _, status := gatewayLogin(t, j.gateway, "operator", "op-password-123"); status != http.StatusOK {
			t.Errorf("its budget was this client's too: %d", status)
		}
	})
}
