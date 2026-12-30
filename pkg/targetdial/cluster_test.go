package targetdial

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func env(services string, more ...string) func(string) string {
	values := map[string]string{"TARGET_ALLOWED_CIDRS": "127.0.0.0/8", "TARGET_DENIED_CIDRS": "127.0.0.0/8,10.42.0.0/16,10.43.0.0/16", "TARGET_CLUSTER_SERVICES": services,
		"POD_NAMESPACE": "acme", "KUBERNETES_SERVICE_HOST": "10.43.0.1"}
	for i := 0; i < len(more); i += 2 {
		values[more[i]] = more[i+1]
	}
	return func(name string) string { return values[name] }
}

func TestPolicyFromEnv_AServiceOfTheClusterIsNamedWhole(t *testing.T) {
	const db = "db.shop.svc.cluster.local:5432=10.43.7.9"
	p, err := PolicyFromEnv(env(" " + db + ", ssh.shop.svc.cluster.local:22=fd00:43::9"))
	if err != nil {
		t.Fatal(err)
	}
	if want := db + ",ssh.shop.svc.cluster.local:22=fd00:43::9"; p.Services() != want || p.Details()["cluster_services"] != want {
		t.Fatalf("%s, %v", p.Services(), p.Details())
	}
	if p.WithoutExceptions().Services() != "none" {
		t.Error("an SSH tunnel is given the services of the cluster")
	}
	if hostPort, ok := p.ClusterService("shop", "db", 5432); !ok || hostPort != "db.shop.svc.cluster.local:5432" {
		t.Errorf("%q %v", hostPort, ok)
	}
	for _, other := range []struct {
		namespace, name string
		port            int
	}{{"billing", "db", 5432}, {"shop", "web", 5432}, {"shop", "db", 5433}, {"shop", "db", 22}} {
		if _, ok := p.ClusterService(other.namespace, other.name, other.port); ok {
			t.Errorf("%v is opened", other)
		}
	}
	if !p.OpensHost("DB.shop.svc.cluster.local.") || p.OpensHost("web.shop.svc.cluster.local") {
		t.Error("the names of the services are not known")
	}
	// It opens no address by itself.
	if p.Check(netip.MustParseAddr("10.43.7.9")) == nil {
		t.Error("the address of the service is a target without its name")
	}
	for value, want := range map[string]string{
		"db:5432=10.43.7.9":                               "is not",
		"db.shop.svc:5432=10.43.7.9":                      "is not",
		"*.shop.svc.cluster.local:5432=10.43.7.9":         "is not",
		"db.shop.svc.cluster.local=10.43.7.9":             "is not",
		"db.shop.svc.cluster.local:0=10.43.7.9":           "is not",
		"db.shop.svc.cluster.local:5432":                  "is not",
		"db.shop.svc.cluster.local:5432=10.43.0.0/16":     "is not",
		"db.shop.svc.cluster.local:5432=::ffff:10.43.7.9": "is not",
		db + ",":      "is not",
		db + "," + db: "listed twice",
		"postgres.acme.svc.cluster.local:5432=10.43.7.9":     "own namespace",
		"kubernetes.default.svc.cluster.local:443=10.43.9.9": "API of the cluster",
		"alias.shop.svc.cluster.local:443=10.43.0.1":         "API of the cluster",
		"db.shop.svc.cluster.local:80=169.254.169.254":       "refused",
		"db.shop.svc.cluster.local:80=0.0.0.0":               "refused",
		"db.shop.svc.cluster.local:80=100.64.0.7":            "refused",
		strings.Repeat(db+",", maxServices) + db:             "at most 64",
	} {
		if _, err := PolicyFromEnv(env(value)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%.80q: %v, want %q", value, err, want)
		}
	}
	if _, err := PolicyFromEnv(env("db.shop.svc.cluster.local:80=100.64.0.7", "TARGET_ALLOWED_CIDRS", "100.64.0.0/10")); err != nil {
		t.Errorf("a cluster whose ranges are the shared address space, declared as such: %v", err)
	}
	many := make([]string, maxServices)
	for i := range many {
		many[i] = strings.Replace(db, "db", "db"+strings.Repeat("x", i%60+1)+string(rune('a'+i%26)), 1)
	}
	if p, err = PolicyFromEnv(env(strings.Join(many, ","))); err != nil {
		t.Fatal(err)
	}
	if d := p.Details()["cluster_services"]; len(d) > maxDetailBytes || !strings.HasPrefix(d, "64, sha256 ") {
		t.Errorf("the audit takes no such detail: %s", d)
	}
}

func TestDialer_AServiceOfTheClusterIsJoinedByItsNameItsPortAndItsAddressOnly(t *testing.T) {
	port, got := witness(t, "127.0.0.1:0")
	otherPort, other := witness(t, "127.0.0.1:0")
	_, moved := witness(t, "127.0.0.2:"+port)
	const host = "db.shop.svc.cluster.local"
	p, err := PolicyFromEnv(env(host + ":" + port + "=127.0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	dial := func(address string, answers ...string) error {
		conn, err := (&Dialer{Policy: p, Timeout: 2 * time.Second, Resolver: dns(t, func(int) []string { return answers })}).DialContext(context.Background(), "tcp", address)
		if conn != nil {
			_ = conn.Close()
		}
		return err
	}
	joined := int32(0)
	for _, name := range []string{host, "DB.Shop.svc.cluster.local", host + "."} {
		if err := dial(net.JoinHostPort(name, port), "127.0.0.1"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		joined++
	}
	for what, c := range map[string]struct {
		address string
		answers []string
	}{
		"its address without its name":              {"127.0.0.1:" + port, nil},
		"another port":                              {net.JoinHostPort(host, otherPort), []string{"127.0.0.1"}},
		"another service":                           {"web.shop.svc.cluster.local:" + port, []string{"127.0.0.1"}},
		"the same name in another namespace":        {"db.billing.svc.cluster.local:" + port, []string{"127.0.0.1"}},
		"a short name":                              {"db.shop.svc:" + port, []string{"127.0.0.1"}},
		"its name, that answers another address":    {net.JoinHostPort(host, port), []string{"127.0.0.2"}},
		"its name, that answers a cloud's metadata": {net.JoinHostPort(host, port), []string{"169.254.169.254"}},
	} {
		err := dial(c.address, c.answers...)
		if !errors.Is(err, ErrRefused) {
			t.Errorf("%s: %v, want a refusal", what, err)
		}
		if strings.HasPrefix(what, "its name") && category(err) != CategoryServiceMoved {
			t.Errorf("%s: %v", what, err)
		}
	}
	// Two answers, its own among them: it is its own that is joined.
	if err := dial(net.JoinHostPort(host, port), "127.0.0.2", "127.0.0.1"); err != nil {
		t.Error(err)
	}
	joined++
	if err := dial(net.JoinHostPort(host, port)); err == nil || errors.Is(err, ErrRefused) {
		t.Errorf("a name that does not resolve is no refusal, nor a connection: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if got.Load() != joined || other.Load() != 0 || moved.Load() != 0 {
		t.Fatalf("%d connections on the service, want %d; %d on another port, %d on another address", got.Load(), joined, other.Load(), moved.Load())
	}
}
