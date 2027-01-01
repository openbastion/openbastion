package integration_test

// The chart on a real cluster (ADR-0241): k3s nodes in containers, with a PostgreSQL, a Redis and targets
// beside them, as an operator has them. It needs Docker, helm, and minutes: it runs with HELM_CLUSTER_TEST=1.

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openbastion/openbastion/pkg/mtls/pki"
)

const (
	coreDNSImage  = "rancher/mirrored-coredns-coredns:1.14.7"
	postgresImage = "postgres:16-alpine"
	redisImage    = "redis:8.12-alpine"

	helmNamespace   = "acme"
	helmTrustDomain = "acme.bastion.test"
	gatewayNodePort = "30443"
)

// databaseServices are the services with a database of their own; its name is theirs, with underscores.
var databaseServices = []string{"api-gateway", "authentication", "authorization", "session-broker", "workflow-service", "password-vault", "audit-service", "command-recorder", "video-recorder"}

// helmLab is a cluster and what stands beside it, on one network of the Docker engine.
type helmLab struct {
	gateway                           string // its URL, when an ingress controller stands before it
	dir, network, kubeconfig, kubectl string
	subnet                            string // its first three numbers
	nodes                             []string
	image, digest                     string
	ca, public                        *pki.CA
	secrets                           map[string]map[string]string // Secret → key → value
	run                               func(name string, host int, args ...string)
}

func (l *helmLab) ip(host int) string { return fmt.Sprintf("%s.%d", l.subnet, host) }

// Addresses beside the nodes, which are 10, 11, 12.
const (
	labPostgres = 20
	labRedis    = 21
	labStorage  = 22
	labTarget   = 30
)

func (l *helmLab) docker(t *testing.T, args ...string) string {
	t.Helper()
	out, err := dockerRun(args...)
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", strings.Join(args[:min(len(args), 4)], " "), err, out)
	}
	return out
}

func (l *helmLab) command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), "KUBECONFIG="+l.kubeconfig, "PATH="+filepath.Dir(l.kubectl)+":"+os.Getenv("PATH"), "HTTPS_PROXY=", "HTTP_PROXY=", "https_proxy=", "http_proxy=",
		"HELM_CACHE_HOME="+l.dir, "HELM_CONFIG_HOME="+l.dir, "HELM_DATA_HOME="+l.dir, "K3S_DATA_DIR="+l.dir)
	return cmd
}

func (l *helmLab) try(stdin, name string, args ...string) (string, error) {
	cmd := l.command(name, args...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (l *helmLab) kube(t *testing.T, args ...string) string {
	t.Helper()
	out, err := l.try("", l.kubectl, append([]string{"-n", helmNamespace}, args...)...)
	if err != nil {
		t.Fatalf("kubectl %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

func (l *helmLab) apply(t *testing.T, objects ...object) {
	t.Helper()
	raw, err := json.Marshal(object{"apiVersion": "v1", "kind": "List", "items": objects})
	if err != nil {
		t.Fatal(err)
	}
	if out, err := l.try(string(raw), l.kubectl, "apply", "--server-side", "-f", "-"); err != nil {
		t.Fatalf("kubectl apply: %v\n%s", err, out)
	}
}

func (l *helmLab) write(t *testing.T, name string, content []byte) string {
	t.Helper()
	path := filepath.Join(l.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// openbastionImage is every service compiled as they are here, in an image of the shape of the
// distributed one: no shell, not root. OPENBASTION_IMAGE names one built elsewhere.
func openbastionImage(t *testing.T, dir string) string {
	t.Helper()
	if image := os.Getenv("OPENBASTION_IMAGE"); image != "" {
		return image
	}
	root := repoRoot(t)
	binaries := filepath.Join(dir, "image", "bin")
	if err := os.MkdirAll(binaries, 0o755); err != nil {
		t.Fatal(err)
	}
	packages, err := filepath.Glob(filepath.Join(root, "services/*/*/cmd/*"))
	if err != nil {
		t.Fatal(err)
	}
	packages = append(packages, filepath.Join(root, "cli/openbastion-cli"), filepath.Join(root, "test/integration/cmd/demo-ssh-target"), filepath.Join(root, "agent/openbastion-agent/cmd/openbastion-agent"))
	build := exec.Command("go", append([]string{"build", "-trimpath", "-ldflags=-s -w", "-o", binaries + "/"}, packages...)...)
	build.Dir, build.Env = root, append(os.Environ(), "CGO_ENABLED=0", "GOFLAGS=", "GOWORK="+filepath.Join(root, "go.work"))
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the services: %v\n%s", err, out)
	}
	for path, content := range map[string]string{
		"admin-ui/index.html": "<html></html>", "user-portal/index.html": "<html></html>",
		"Dockerfile": "FROM scratch\nCOPY --chown=65532:65532 agent/ /var/lib/openbastion/agent/\nCOPY bin/ /usr/local/bin/\nCOPY admin-ui/ /usr/local/share/openbastion/admin-ui/\nCOPY user-portal/ /usr/local/share/openbastion/user-portal/\nUSER 65532:65532\n",
	} {
		path = filepath.Join(dir, "image", path)
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "image", "agent"), 0o755); err != nil { // an agent's files go there, as in the distributed image
		t.Fatal(err)
	}
	const image = "openbastion-helm-test:latest"
	if out, err := dockerRun("build", "-q", "-t", image, filepath.Join(dir, "image")); err != nil {
		t.Fatalf("docker build: %v\n%s", err, out)
	}
	_ = os.RemoveAll(filepath.Join(dir, "image"))
	return image
}

func randomHex(t *testing.T, size int) string {
	t.Helper()
	raw := make([]byte, size)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(raw)
}

// startHelmLab starts the cluster, and beside it all that the chart does not install. ingress is the images of
// the Traefik that k3s brings, when it is to stand before the Gateway.
func startHelmLab(t *testing.T, nodes int, ingress ...string) *helmLab {
	t.Helper()
	if os.Getenv("HELM_CLUSTER_TEST") == "" {
		t.Skip("HELM_CLUSTER_TEST not set — skipping the chart on a real cluster (it starts k3s in Docker)")
	}
	l := &helmLab{dir: t.TempDir(), secrets: map[string]map[string]string{}}
	data := filepath.Join(repoRoot(t), "test/integration/testdata")

	l.image = openbastionImage(t, l.dir)
	images := append([]string{l.image, coreDNSImage, pauseImage, podImage}, ingress...)
	l.docker(t, append([]string{"save", "-o", filepath.Join(l.dir, "images.tar")}, images...)...)

	l.network = "helm-" + randomHex(t, 4)
	for third := 90; ; third++ {
		l.subnet = fmt.Sprintf("172.30.%d", third)
		out, err := dockerRun("network", "create", "--subnet", l.subnet+".0/24", l.network)
		if err == nil {
			break
		}
		if third == 120 {
			t.Fatalf("no free network: %s", out)
		}
	}
	var containers []string
	run := func(name string, host int, args ...string) {
		t.Helper()
		containers = append(containers, l.network+"-"+name)
		l.docker(t, append([]string{"create", "--name", l.network + "-" + name, "--hostname", name, "--network", l.network, "--ip", l.ip(host)}, args...)...)
	}
	t.Cleanup(func() {
		if t.Failed() && l.kubeconfig != "" {
			pods, _ := l.try("", l.kubectl, "-n", helmNamespace, "get", "pods", "-o", "wide")
			events, _ := l.try("", l.kubectl, "-n", helmNamespace, "get", "events", "--sort-by=.lastTimestamp")
			logs, _ := l.try("", l.kubectl, "-n", helmNamespace, "logs", "-l", "app.kubernetes.io/part-of=openbastion", "--all-containers", "--prefix", "--tail=12", "--max-log-requests=60")
			if storage, err := dockerRun("logs", "--tail", "40", l.network+"-storage"); err == nil {
				t.Logf("storage:\n%s", storage)
			}
			warnings, _ := l.try("", l.kubectl, "-n", helmNamespace, "get", "events", "--field-selector=type=Warning") // why a pod waits is cut from the rest
			t.Logf("warnings:\n%s", warnings[max(0, len(warnings)-3000):])
			t.Logf("pods:\n%s\nevents:\n%s\nlogs:\n%s", pods, events[max(0, len(events)-6000):], logs)
		}
		if t.Failed() && os.Getenv("HELM_LAB_KEEP") != "" { // to look at it; the containers are then yours to remove
			t.Logf("kept: %s", strings.Join(containers, " "))
			return
		}
		_, _ = dockerRun(append([]string{"rm", "-f", "-v"}, containers...)...)
		_, _ = dockerRun("network", "rm", l.network)
		_, _ = dockerRun("volume", "rm", l.network)
	})

	// The nodes. /shared stands for the network storage of a real cluster: the same files on each.
	token := randomHex(t, 16)
	l.docker(t, "volume", "create", l.network)
	for i := range nodes {
		name := fmt.Sprintf("node-%d", i)
		args := []string{"--privileged", "--tmpfs", "/run", "--tmpfs", "/var/run", "-v", l.network + ":/shared", "-e", "K3S_TOKEN=" + token, "--entrypoint", "sh", k3sImage, "/lab/node.sh"}
		if i == 0 {
			disabled := "metrics-server,local-storage"
			if len(ingress) == 0 {
				disabled += ",traefik,servicelb"
			}
			args = append(args, "server", "--disable", disabled, "--node-ip", l.ip(10))
			if nodes > 1 { // the services are on the others, which can then be lost without the cluster's own API
				args = append(args, "--node-taint", "node-role.kubernetes.io/control-plane=:NoSchedule")
			}
		} else {
			args = append(args, "agent", "--server", "https://"+l.ip(10)+":6443", "--node-ip", l.ip(10+i))
		}
		run(name, 10+i, args...)
		l.nodes = append(l.nodes, name)
		c := l.network + "-" + name
		l.docker(t, "cp", filepath.Join(data, "kubernetes")+"/.", c+":/lab")
		l.docker(t, "cp", filepath.Join(data, "helm", "node.sh"), c+":/lab/node.sh")
		l.docker(t, "cp", filepath.Join(l.dir, "images.tar"), c+":/lab/images.tar")
		l.docker(t, "start", c)
	}
	_ = os.Remove(filepath.Join(l.dir, "images.tar"))

	var err error
	if l.ca, err = pki.NewCA(helmTrustDomain, 24*time.Hour, time.Now()); err != nil {
		t.Fatal(err)
	}
	if l.public, err = pki.NewCA("public.test", 24*time.Hour, time.Now()); err != nil {
		t.Fatal(err)
	}
	l.run = run
	l.startPostgres(t, run)
	l.startSSHTarget(t, run)

	server := l.network + "-node-0"
	l.kubectl = filepath.Join(l.dir, "bin", "kubectl")
	_ = os.MkdirAll(filepath.Dir(l.kubectl), 0o755)
	l.docker(t, "cp", server+":/bin/k3s", l.kubectl) // the same program: it answers to the name it is given
	var ready string
	waitUntil(t, 2*time.Minute, "the cluster to be ready", func() bool {
		config, err := exec.Command("docker", "exec", server, "cat", "/etc/rancher/k3s/k3s.yaml").Output()
		if err != nil {
			return false
		}
		l.kubeconfig = l.write(t, "kubeconfig", []byte(strings.ReplaceAll(string(config), "127.0.0.1", l.ip(10))))
		ready, err = l.try("", l.kubectl, "get", "nodes", "--no-headers")
		return err == nil && len(regexp.MustCompile(`(?m) Ready `).FindAllString(ready, -1)) == nodes
	})
	// Without the DNS of the cluster no service finds another. k3s deploys it after the nodes are Ready, and
	// nothing the chart waits for depends on it.
	waitUntil(t, 2*time.Minute, "the DNS of the cluster", func() bool {
		out, _ := l.try("", l.kubectl, "-n", "kube-system", "get", "deployment", "coredns", "-o", "jsonpath={.status.readyReplicas}")
		return out == "1"
	})
	// The image by its digest, as a registry would have given it.
	for _, node := range l.nodes {
		waitUntil(t, time.Minute, "the image on "+node, func() bool {
			out, err := dockerRun("exec", l.network+"-"+node, "ctr", "-n", "k8s.io", "images", "ls", "name==docker.io/library/"+l.image)
			digest := regexp.MustCompile(`sha256:[0-9a-f]{64}`).FindString(out)
			if err != nil || digest == "" {
				return false
			}
			l.digest = digest
			_, err = dockerRun("exec", l.network+"-"+node, "ctr", "-n", "k8s.io", "images", "tag", "--force", "docker.io/library/"+l.image, "registry.test/openbastion@"+digest)
			return err == nil
		})
	}
	// Pod Security "restricted" is enforced by the cluster itself (ADR-0241 §6).
	l.apply(t, object{"apiVersion": "v1", "kind": "Namespace", "metadata": object{"name": helmNamespace, "labels": object{"pod-security.kubernetes.io/enforce": "restricted"}}},
		// Given to its claim once the pod has a node. Given at once, it leaves about one pod in a hundred Pending for
		// five minutes, its volume Bound: the scheduler of Kubernetes 1.34 does not always look at it again.
		object{"apiVersion": "storage.k8s.io/v1", "kind": "StorageClass", "metadata": object{"name": "shared"},
			"provisioner": "kubernetes.io/no-provisioner", "volumeBindingMode": "WaitForFirstConsumer"},
		object{"apiVersion": "v1", "kind": "PersistentVolume", "metadata": object{"name": "audit"}, "spec": object{"capacity": object{"storage": "10Gi"}, "accessModes": []string{"ReadWriteOnce"},
			"storageClassName": "shared", "hostPath": object{"path": "/shared/audit"}}})
	l.docker(t, "exec", server, "sh", "-c", "mkdir -p /shared/audit && chown 65532:65532 /shared/audit && chmod 2770 /shared/audit")
	l.makeSecrets(t)
	return l
}

func (l *helmLab) leaf(t *testing.T, ca *pki.CA, service string, ips []net.IP, names ...string) *pki.Leaf {
	t.Helper()
	leaf, err := ca.Issue(service, pki.IssueOptions{DNSNames: names, IPs: ips})
	if err != nil {
		t.Fatal(err)
	}
	return leaf
}

func (l *helmLab) startPostgres(t *testing.T, run func(string, int, ...string)) {
	t.Helper()
	root := repoRoot(t)
	leaf := l.leaf(t, l.public, "postgres", []net.IP{net.ParseIP(l.ip(labPostgres))}, "postgres")
	args := []string{"-e", "POSTGRES_USER=openbastion", "-e", "POSTGRES_PASSWORD=" + randomHex(t, 16), "-e", "MAX_CONNECTIONS=400", "-v", "/var/lib/postgresql/data", "--entrypoint", "sh"}
	for _, service := range databaseServices {
		role := strings.ReplaceAll(service, "-", "_")
		password := randomHex(t, 16)
		args = append(args, "-e", "PG_PASSWORD_"+strings.ToUpper(role)+"="+password)
		l.secrets["openbastion-"+service] = map[string]string{
			"DATABASE_URL": fmt.Sprintf("postgres://%s:%s@%s:5432/%s?sslmode=verify-full&sslrootcert=/postgres/ca.crt", role, password, l.ip(labPostgres), role)}
	}
	run("postgres", labPostgres, append(args, postgresImage, "/lab/postgres.sh")...)
	lab := filepath.Join(l.dir, "postgres")
	l.write(t, "postgres/tls.crt", leaf.CertPEM)
	l.write(t, "postgres/tls.key", leaf.KeyPEM)
	c := l.network + "-postgres"
	l.docker(t, "cp", lab, c+":/lab")
	l.docker(t, "cp", filepath.Join(root, "deploy/docker-compose/postgres/pg_hba.conf"), c+":/lab/pg_hba.conf")
	l.docker(t, "cp", filepath.Join(root, "deploy/docker-compose/postgres-init.sh"), c+":/docker-entrypoint-initdb.d/10-databases.sh")
	l.docker(t, "cp", filepath.Join(root, "test/integration/testdata/helm/postgres.sh"), c+":/lab/postgres.sh")
	l.docker(t, "start", c)
}

// sql runs as the superuser, in the container of PostgreSQL.
func (l *helmLab) sql(t *testing.T, database, query string) string {
	t.Helper()
	return l.docker(t, "exec", l.network+"-postgres", "psql", "-U", "openbastion", "-d", database, "-tAc", query)
}

func (l *helmLab) startSSHTarget(t *testing.T, run func(string, int, ...string)) {
	t.Helper()
	l.secrets["target"] = map[string]string{"password": randomHex(t, 16)}
	run("target", labTarget, "-e", "DEMO_TARGET_PASSWORD="+l.secrets["target"]["password"], "--entrypoint", "/usr/local/bin/demo-ssh-target", l.image)
	l.docker(t, "start", l.network+"-target")
}

// makeSecrets does what docs/deployment/kubernetes.md asks of the operator, before the chart. Whole at once: a
// node that has just started was seen to keep the first version of a Secret changed a moment later.
func (l *helmLab) makeSecrets(t *testing.T) {
	t.Helper()
	services := append([]string{"admin-cli", "target-discovery", "ssh-proxy", "rdp-vnc-proxy", "database-proxy", "kubernetes-proxy"}, databaseServices...)
	for _, service := range services {
		names := []string{service, "localhost"}
		if strings.HasSuffix(service, "-proxy") {
			names = append(names, "*."+service)
		}
		leaf := l.leaf(t, l.ca, service, []net.IP{net.IPv4(127, 0, 0, 1)}, names...)
		l.secrets["openbastion-"+service+"-tls"] = map[string]string{"tls.crt": string(leaf.CertPEM), "tls.key": string(leaf.KeyPEM), "ca.crt": string(l.ca.CertPEM())}
	}
	var ips []net.IP
	for i := range l.nodes {
		ips = append(ips, net.ParseIP(l.ip(10+i)))
	}
	gateway := l.leaf(t, l.public, "gateway", ips, "bastion.test")
	l.secrets["gateway-tls"] = map[string]string{"tls.crt": string(gateway.CertPEM), "tls.key": string(gateway.KeyPEM)}
	for service, keys := range map[string][]string{
		"authentication": {"TOKEN_SIGNING_KEY_HEX"}, "session-broker": {"SESSION_METADATA_HMAC_KEY_FILE"}, "password-vault": {"KMS_KEY_HEX"},
		"audit-service": {"AUDIT_CHAIN_KEY_HEX"}, "command-recorder": {"KMS_KEY_HEX"}, "video-recorder": {"VIDEO_RECORDER_KMS_KEY_HEX", "S3_ACCESS_KEY", "S3_SECRET_KEY"},
	} {
		for _, key := range keys {
			l.secrets["openbastion-"+service][key] = randomHex(t, 32)
		}
	}
	for _, registry := range []string{"SSH_TERMINAL", "SHADOW_ATTACH", "TAKEOVER_ATTACH", "SCREEN_ATTACH"} {
		l.secrets["openbastion-api-gateway"][registry+"_REDIS_PASSWORD"] = randomHex(t, 32)
		key, _ := hex.DecodeString(randomHex(t, 32))
		l.secrets["openbastion-api-gateway"][registry+"_REDIS_ENCRYPTION_KEY"] = base64.StdEncoding.EncodeToString(key)
	}
	objects := []object{{"apiVersion": "v1", "kind": "ConfigMap", "metadata": object{"name": "operator-ca", "namespace": helmNamespace}, "data": object{"ca.crt": string(l.public.CertPEM())}}}
	for _, name := range slices.Sorted(maps.Keys(l.secrets)) {
		if name != "target" {
			objects = append(objects, object{"apiVersion": "v1", "kind": "Secret", "metadata": object{"name": name, "namespace": helmNamespace}, "stringData": l.secrets[name]})
		}
	}
	l.apply(t, objects...)
}

// values are those of an installation on this lab; more, a merge over them.
func (l *helmLab) values(replicas int, more ...object) object {
	cidr := func(host int) []object { return []object{{"ipBlock": object{"cidr": l.ip(host) + "/32"}}} }
	lab := []object{{"ipBlock": object{"cidr": l.subnet + ".0/24"}}, {"ipBlock": object{"cidr": "10.42.0.0/16"}}}
	ports := []int{}
	for i := range replicas {
		ports = append(ports, 30022+i)
	}
	services := object{}
	for _, s := range append([]string{"ssh-proxy", "rdp-vnc-proxy", "database-proxy", "kubernetes-proxy"}, databaseServices...) {
		services[s] = object{"poolConnections": 5, "replicas": replicas}
		if strings.HasSuffix(s, "-proxy") {
			delete(services[s].(object), "poolConnections")
		}
	}
	delete(services["audit-service"].(object), "replicas")
	services["password-vault"].(object)["optionalSecretKeys"] = []string{"KMS_KEY_HEX"}
	services["command-recorder"].(object)["optionalSecretKeys"] = []string{"KMS_KEY_HEX"}
	services["api-gateway"].(object)["settings"] = object{"CLIENT_LOGIN_BURST": 20, "CLIENT_REQUEST_BURST": 10000, "CLIENT_REQUEST_RATE_PER_MINUTE": 6000,
		"SESSION_REQUEST_BURST": 1000, "SESSION_REQUEST_RATE_PER_MINUTE": 600, "SESSION_ACTION_BURST": 1000, "SESSION_ACTION_RATE_PER_MINUTE": 600}
	v := object{
		"installationName": "acme", "trustDomain": helmTrustDomain,
		"image": object{"repository": "registry.test/openbastion", "digest": l.digest},
		"network": object{"clusterCIDRs": []string{"10.42.0.0/16", "10.43.0.0/16"}, "targetCIDRs": []string{l.subnet + ".0/24"},
			"deniedTargetCIDRs": []string{l.ip(labPostgres) + "/32", l.ip(labRedis) + "/32", l.ip(labStorage) + "/32"}, "trustedProxyCIDRs": []string{l.subnet + ".0/24"}},
		"networkPolicies": object{"postgres": object{"to": cidr(labPostgres)}, "redis": object{"to": cidr(labRedis)},
			"objectStorage": object{"to": cidr(labStorage), "port": 8333}, "gatewayClients": lab, "sshClients": lab},
		"postgres": object{"caConfigMap": "operator-ca", "maxConnections": 400, "reservedConnections": 20},
		"gateway":  object{"tlsSecret": "gateway-tls", "service": object{"type": "NodePort"}},
		"proxies": object{"drainSeconds": 5, "ssh": object{"publicEndpoint": "ssh-{index}.bastion.test:2222",
			"service": object{"type": "NodePort", "nodePorts": ports}}},
		"audit":    object{"storage": object{"storageClass": "shared"}},
		"services": services,
	}
	for _, m := range more {
		mergeInto(v, m)
	}
	return v
}

func mergeInto(into, from object) {
	for k, v := range from {
		if sub, ok := v.(object); ok {
			if existing, ok := into[k].(object); ok {
				mergeInto(existing, sub)
				continue
			}
		}
		into[k] = v
	}
}

func (l *helmLab) helm(t *testing.T, verb string, values object) (string, error) {
	t.Helper()
	raw, err := json.Marshal(values)
	if err != nil {
		t.Fatal(err)
	}
	return l.try("", helmBinary(t), verb, "openbastion", chartDir(t), "-n", helmNamespace, "-f", l.write(t, "values.json", raw), "--wait", "--timeout", "4m")
}

func (l *helmLab) install(t *testing.T, verb string, values object) {
	t.Helper()
	if out, err := l.helm(t, verb, values); err != nil {
		t.Fatalf("helm %s: %v\n%s", verb, err, out)
	}
	if l.gateway != "" { // reached through an ingress controller
		return
	}
	// The Gateway's port is the cluster's to choose: the chart does not fix one.
	l.kube(t, "patch", "service", "api-gateway", "--type=json", `-p=[{"op":"replace","path":"/spec/ports/0/nodePort","value":`+gatewayNodePort+`}]`)
}

// trustPublicCA makes this package's helpers, which use http.DefaultClient, trust the Gateway's certificate.
func (l *helmLab) trustPublicCA(t *testing.T) {
	t.Helper()
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(l.public.CertPEM())
	before := http.DefaultClient
	http.DefaultClient = &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots},
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) { // the DNS an operator has
			return new(net.Dialer).DialContext(ctx, network, strings.Replace(address, "bastion.example.com:", l.ip(10)+":", 1))
		}}}
	t.Cleanup(func() { http.DefaultClient = before })
}

func (l *helmLab) cli(t *testing.T, stdin string, args ...string) string {
	t.Helper()
	out, err := l.try(stdin, "sh", append([]string{filepath.Join(repoRoot(t), "deploy/helm/admin-cli.sh"), helmNamespace}, args...)...)
	if err != nil {
		t.Fatalf("admin-cli.sh %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

// helmJourney is the administrator's first day: users, policies, one SSH account.
type helmJourney struct {
	gateway                  string
	admin, operator, auditor string // tokens
}

func (l *helmLab) begin(t *testing.T) *helmJourney {
	t.Helper()
	l.trustPublicCA(t)
	j := &helmJourney{gateway: cmp.Or(l.gateway, "https://"+l.ip(10)+":"+gatewayNodePort)}
	waitUntil(t, time.Minute, "the Gateway to answer", func() bool {
		resp, err := http.DefaultClient.Get(j.gateway + "/healthz")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	})
	for _, u := range [][3]string{{"root-admin", "root-pw-123456", "platform-admin,vault-admin"}, {"operator", "op-password-123", "dba"}, {"auditor", "aud-password-123", "session-auditor"}} {
		if out := l.cli(t, u[1]+"\n", "user", "create", "-username", u[0], "-roles", u[2]); !strings.Contains(out, "user "+u[0]+" created") {
			t.Fatalf("admin-cli.sh user create %s: %s", u[0], out)
		}
	}
	login := func(name, password string) string {
		token, status := gatewayLogin(t, j.gateway, name, password)
		if status != http.StatusOK {
			t.Fatalf("login of %s: %d", name, status)
		}
		return token
	}
	j.admin, j.operator, j.auditor = login("root-admin", "root-pw-123456"), login("operator", "op-password-123"), login("auditor", "aud-password-123")
	for _, p := range [][3]string{{"vault-admins", "vault-admin", "vault:account-admin:*"}, {"dba", "dba", "vault:account:*"}, {"auditors", "session-auditor", "recording:session:*"}} {
		if status := gatewayCreatePolicy(t, j.gateway, j.admin, p[0], p[1], p[2], "allow", "ignored"); status != http.StatusCreated {
			t.Fatalf("policy %s: %d", p[0], status)
		}
	}
	if status := l.onboard(t, j, "acc_ssh", l.ip(labTarget)+":2022"); status != http.StatusCreated {
		t.Fatalf("onboarding: %d", status)
	}
	return j
}

func (l *helmLab) onboard(t *testing.T, j *helmJourney, id, target string) int {
	t.Helper()
	_, hostKey, ok := strings.Cut(l.docker(t, "logs", l.network+"-target"), "demo-ssh-target host key: ")
	if !ok {
		t.Fatal("the target printed no host key")
	}
	return gatewayOnboardAccountWith(t, j.gateway, j.admin, map[string]any{"id": id, "name": id, "username": "root", "targetHost": target,
		"protocol": "ssh", "rotationPolicy": "manual", "initialSecret": []byte(l.secrets["target"]["password"]), "hostKey": strings.TrimSpace(strings.SplitN(hostKey, "\n", 2)[0])})
}

// nodeOf is the node a pod runs on: with externalTrafficPolicy Local, only that one answers for it.
func (l *helmLab) nodeOf(t *testing.T, pod string) string {
	t.Helper()
	return l.kube(t, "get", "pod", pod, "-o", "jsonpath={.status.hostIP}")
}

// connect is a session on an account, and the address and ticket the operator's SSH client is given.
func (l *helmLab) connect(t *testing.T, j *helmJourney, account string) (id, instance, address, ticket string) {
	t.Helper()
	sess, status := gatewayCreateSession(t, j.gateway, j.operator, "someone-else", nil, account)
	if status != http.StatusCreated {
		t.Fatalf("create session: %d", status)
	}
	endpoint, ticket, status := gatewayConnect(t, j.gateway, j.operator, sess.ID)
	if status != http.StatusOK {
		t.Fatalf("connect: %d", status)
	}
	m := regexp.MustCompile(`^ssh-(\d)\.bastion\.test:2222$`).FindStringSubmatch(endpoint)
	if m == nil {
		t.Fatalf("the operator is sent to %q, no address of an instance", endpoint)
	}
	// What the operator's DNS and load balancer do: this name is that instance.
	instance = "ssh-proxy-" + m[1]
	return sess.ID, instance, net.JoinHostPort(l.nodeOf(t, instance), fmt.Sprint(30022+int(m[1][0]-'0'))), ticket
}

// open is a session on a shell of the target, through the instance the Broker chose.
func (l *helmLab) open(t *testing.T, j *helmJourney) (id, instance string, sh *shell) {
	t.Helper()
	id, instance, address, ticket := l.connect(t, j, "acc_ssh")
	return id, instance, openShell(t, address, ticket)
}

func (l *helmLab) commandsOf(t *testing.T, j *helmJourney, id string, want ...string) {
	t.Helper()
	var page recordingPage
	waitUntil(t, 15*time.Second, "the recording of "+id, func() bool {
		status, _, pg := gatewayGetRecording(t, j.gateway, j.auditor, id, "")
		page = pg
		return status == http.StatusOK && len(pg.commands()) >= len(want)
	})
	if got := page.commands(); !slices.Equal(got, want) {
		t.Fatalf("recorded commands of %s: %q, want %q", id, got, want)
	}
}

func (l *helmLab) verifyChain(t *testing.T) {
	t.Helper()
	if out := l.cli(t, "", "audit", "verify-chain"); !strings.Contains(out, "the audit chain verifies") {
		t.Fatalf("admin-cli.sh audit verify-chain: %s", out)
	}
}

// reaches says whether a pod with these labels opens a connection there.
func (l *helmLab) probePod(t *testing.T, namespace, name string, labels object) {
	t.Helper()
	l.apply(t, object{"apiVersion": "v1", "kind": "Pod", "metadata": object{"name": name, "namespace": namespace, "labels": labels}, "spec": object{
		"terminationGracePeriodSeconds": 0,
		"securityContext":               object{"runAsNonRoot": true, "runAsUser": 65532, "seccompProfile": object{"type": "RuntimeDefault"}},
		// Never ready: it takes the labels of a service, and none of its calls.
		"containers": []object{{"name": "probe", "image": podImage, "command": []string{"sleep", "3600"}, "readinessProbe": object{"exec": object{"command": []string{"false"}}},
			"securityContext": object{"allowPrivilegeEscalation": false, "capabilities": object{"drop": []string{"ALL"}}}}}}})
	waitUntil(t, time.Minute, "the pod "+name, func() bool {
		out, _ := l.try("", l.kubectl, "-n", namespace, "get", "pod", name, "-o", "jsonpath={.status.phase}")
		return out == "Running"
	})
}

func (l *helmLab) reaches(namespace, pod, address string) bool {
	host, port, _ := net.SplitHostPort(address)
	_, err := l.try("", l.kubectl, "-n", namespace, "exec", pod, "--", "nc", "-z", "-w", "3", host, port)
	return err == nil
}

func (l *helmLab) podIP(t *testing.T, component string) string {
	t.Helper()
	return l.kube(t, "get", "pods", "-l", "app.kubernetes.io/component="+component, "--field-selector=status.phase=Running", "-o", "jsonpath={.items[0].status.podIP}")
}

// refusesTarget opens a session on an account whose target is refused, and wants the refusal in the audit.
func (l *helmLab) refusesTarget(t *testing.T, j *helmJourney, account, target string) (details string) {
	t.Helper()
	id, _, address, ticket := l.connect(t, j, account)
	defer l.tryShell(t, address, ticket).Close()
	waitUntil(t, 10*time.Second, "the refusal of "+target+" in the audit", func() bool {
		details = l.refusal(t, id)
		return details != ""
	})
	return details
}

// refusal is what the audit holds of a target refused to a session, if it was.
func (l *helmLab) refusal(t *testing.T, id string) string {
	t.Helper()
	return l.sql(t, "audit_service", "SELECT details::text FROM audit_events WHERE action = 'session.target_refused' AND resource_id = '"+id+"'")
}

// tryShell asks the proxy for a shell, and does not look at the answer. The client stays: the proxy stops
// connecting to the target of one that is gone.
func (l *helmLab) tryShell(t *testing.T, address, ticket string) *ssh.Client {
	t.Helper()
	client, err := ssh.Dial("tcp", address, &ssh.ClientConfig{User: "operator", Auth: []ssh.AuthMethod{ssh.Password(ticket)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if session, err := client.NewSession(); err == nil {
		_ = session.RequestPty("xterm", 80, 40, ssh.TerminalModes{})
		_ = session.Shell()
	}
	return client
}

func TestHelm_OneInstanceOfEachServiceOnARealCluster(t *testing.T) {
	l := startHelmLab(t, 1)
	l.install(t, "install", l.values(1))
	j := l.begin(t)

	id, _, sh := l.open(t, j)
	fmt.Fprint(sh.stdin, "whoami\r")
	sh.waitFor("out:whoami")
	l.commandsOf(t, j, id, "whoami")
	l.verifyChain(t)

	t.Run("no account reaches the cluster or its database", func(t *testing.T) {
		for i, target := range []string{l.podIP(t, "password-vault") + ":8081", l.ip(labPostgres) + ":5432"} {
			account := fmt.Sprintf("acc_inside_%d", i)
			if status := l.onboard(t, j, account, target); status != http.StatusCreated {
				t.Fatalf("onboarding %s: %d", target, status)
			}
			l.refusesTarget(t, j, account, target)
		}
	})

	t.Run("the namespace is closed but to the flows of the callers tables", func(t *testing.T) {
		component := func(name string) object {
			return object{"app.kubernetes.io/part-of": "openbastion", "app.kubernetes.io/component": name}
		}
		l.probePod(t, "default", "outsider", object{})
		l.probePod(t, helmNamespace, "unlabelled", object{})
		l.probePod(t, helmNamespace, "as-authorization", component("authorization"))
		l.probePod(t, helmNamespace, "as-ssh-proxy", component("ssh-proxy"))
		l.probePod(t, "default", "listener", object{})
		vault, audit := l.podIP(t, "password-vault")+":8081", l.podIP(t, "audit-service")+":8082"
		database, target := l.ip(labPostgres)+":5432", l.ip(labTarget)+":2022"
		for _, c := range []struct {
			namespace, pod, to, name string
			want                     bool
		}{
			{"default", "outsider", target, "the target", true}, // the network carries, and the probe sees it
			{"default", "outsider", vault, "the Vault", false},
			{"default", "outsider", audit, "the Audit Service", false},
			{helmNamespace, "unlabelled", vault, "the Vault", false},
			{helmNamespace, "unlabelled", target, "the target", false},
			{helmNamespace, "as-ssh-proxy", vault, "the Vault", true},
			{helmNamespace, "as-ssh-proxy", target, "the target", true},
			{helmNamespace, "as-ssh-proxy", l.podIP(t, "authorization") + ":8083", "Authorization", false},
			{helmNamespace, "as-authorization", audit, "the Audit Service", true},
			{helmNamespace, "as-authorization", database, "PostgreSQL", true},
			{helmNamespace, "as-authorization", vault, "the Vault", false},
			{helmNamespace, "as-authorization", target, "the target", false},
		} {
			if got := l.reaches(c.namespace, c.pod, c.to); got != c.want {
				t.Errorf("%s reaches %s: %v, want %v", c.pod, c.name, got, c.want)
			}
		}
		l.kube(t, "delete", "pod", "unlabelled", "as-authorization", "as-ssh-proxy", "--now")
	})

	// Before the search for secrets below, which so looks for the providers' too.
	t.Run("SAML, SCIM and a directory are turned on by an update", func(t *testing.T) { l.turnOnProviders(t, j) })

	t.Run("no secret is in the pods nor in their logs", func(t *testing.T) {
		pods := l.kube(t, "get", "pods,deployments,statefulsets,configmaps", "-o", "yaml")
		logs := l.kube(t, "logs", "-l", "app.kubernetes.io/part-of=openbastion", "--all-containers", "--tail=-1", "--max-log-requests=60")
		if !strings.Contains(logs, "internal mTLS on as session-broker") {
			t.Fatal("the logs read are not the installation's: nothing below would mean anything")
		}
		for name, keys := range l.secrets {
			for key, value := range keys {
				if key == "ca.crt" || key == "tls.crt" {
					continue
				}
				if strings.Contains(pods, value) || strings.Contains(logs, value) {
					t.Errorf("%s of %s is in a pod or its logs", key, name)
				}
			}
		}
	})

	t.Run("an update keeps what was there", func(t *testing.T) {
		values := l.values(1, object{"services": object{"authentication": object{"settings": object{"LOGIN_LOCKOUT_THRESHOLD": 7}}}})
		l.install(t, "upgrade", values)
		l.commandsOf(t, j, id, "whoami")
		second, _, sh := l.open(t, j)
		fmt.Fprint(sh.stdin, "id\r")
		sh.waitFor("out:id")
		l.commandsOf(t, j, second, "id")
		l.verifyChain(t)
	})
}
