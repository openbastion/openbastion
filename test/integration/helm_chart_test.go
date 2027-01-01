package integration_test

// The Kubernetes chart (ADR-0241 (b), (c)) as it is rendered, without a cluster: what it refuses, that its
// table of services is the code's, and that no pod nor flow is wider than the ADR says. What a cluster
// makes of it is helm_cluster_test.go and helm_failures_test.go.

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/openbastion/openbastion/pkg/mtls"
)

// helmBinary is `helm`, or the one HELM names. HELM_REQUIRED is set by the CI jobs that own these tests.
func helmBinary(t *testing.T) string {
	t.Helper()
	name := os.Getenv("HELM")
	if name == "" {
		name = "helm"
	}
	path, err := exec.LookPath(name)
	if err != nil {
		if os.Getenv("HELM_REQUIRED") != "" {
			t.Fatal(err)
		}
		t.Skip("no helm: make helm-tool installs the one CI uses")
	}
	return path
}

func chartDir(t *testing.T) string {
	return filepath.Join(repoRoot(t), "deploy", "helm", "openbastion")
}

func renderChart(t *testing.T, args ...string) (string, error) {
	t.Helper()
	data := filepath.Join(repoRoot(t), "test/integration/testdata/helm")
	cmd := exec.Command(helmBinary(t), append([]string{"template", "openbastion", chartDir(t), "--namespace", "acme", "-f", filepath.Join(data, "minimal.yaml")}, args...)...)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	err := cmd.Run()
	return out.String() + errs.String(), err
}

func fullValues(t *testing.T) []string {
	return []string{"-f", filepath.Join(repoRoot(t), "test/integration/testdata/helm/full.yaml")}
}

type object map[string]any

func (o object) at(path ...any) any {
	var v any = map[string]any(o)
	for _, step := range path {
		switch s := step.(type) {
		case string:
			m, _ := v.(map[string]any)
			v = m[s]
		case int:
			l, _ := v.([]any)
			if s >= len(l) {
				return nil
			}
			v = l[s]
		}
	}
	return v
}

func (o object) str(path ...any) string { s, _ := o.at(path...).(string); return s }

func (o object) list(path ...any) []object {
	raw, _ := o.at(path...).([]any)
	var out []object
	for _, item := range raw {
		m, _ := item.(map[string]any)
		out = append(out, m)
	}
	return out
}

// chartObjects are those of a kind, by name.
func chartObjects(t *testing.T, rendered string) map[string]map[string]object {
	t.Helper()
	byKind := map[string]map[string]object{}
	decoder := yaml.NewDecoder(strings.NewReader(rendered))
	for {
		var raw map[string]any
		if err := decoder.Decode(&raw); err == io.EOF {
			return byKind
		} else if err != nil {
			t.Fatalf("the chart renders no YAML: %v", err)
		}
		if raw == nil {
			continue
		}
		o := object(raw)
		kind, name := o.str("kind"), o.str("metadata", "name")
		if namespace := o.str("metadata", "namespace"); namespace != "" {
			name = namespace + "/" + name
		}
		if byKind[kind] == nil {
			byKind[kind] = map[string]object{}
		}
		if byKind[kind][name] != nil {
			t.Errorf("two %s are named %s", kind, name)
		}
		byKind[kind][name] = o
	}
}

func mustRender(t *testing.T, args ...string) map[string]map[string]object {
	t.Helper()
	out, err := renderChart(t, args...)
	if err != nil {
		t.Fatalf("the chart does not render: %v\n%s", err, out)
	}
	return chartObjects(t, out)
}

// workloads are the services: the StatefulSets and the Deployments together.
func workloads(objects map[string]map[string]object) map[string]object {
	all := maps.Clone(objects["Deployment"])
	maps.Copy(all, objects["StatefulSet"])
	return all
}

func environment(w object) map[string]string {
	env := map[string]string{}
	for _, e := range w.list("spec", "template", "spec", "containers", 0, "env") {
		switch {
		case e.at("valueFrom", "secretKeyRef") != nil:
			env[e.str("name")] = "secret:" + e.str("valueFrom", "secretKeyRef", "key")
		case e.at("valueFrom") != nil:
			env[e.str("name")] = "field:" + e.str("valueFrom", "fieldRef", "fieldPath")
		default:
			env[e.str("name")] = e.str("value")
		}
	}
	return env
}

func TestHelmChart_RefusesWhatIsMissingAndSaysWhich(t *testing.T) {
	full := fullValues(t)
	for _, tc := range []struct {
		name, want string
		args       []string
	}{
		{"no installation name", "installationName is required", []string{"--set", "installationName="}},
		{"a name that is not one", "installationName is required", []string{"--set", "installationName=Acme Corp"}},
		{"no trust domain", "trustDomain is required", []string{"--set", "trustDomain="}},
		{"everybody's trust domain", "openbastion.local is everybody's default", []string{"--set", "trustDomain=openbastion.local"}},
		{"no image", "image.repository is required", []string{"--set", "image.repository="}},
		{"a tag beside the digest", "neither tag nor digest", []string{"--set", "image.repository=registry.test/openbastion:latest"}},
		{"no digest", "image.digest is required", []string{"--set", "image.digest="}},
		{"a tag for a digest", "a tag alone is refused", []string{"--set", "image.digest=v1.0.0"}},
		{"no cluster ranges", "network.clusterCIDRs is required", []string{"--set", "network.clusterCIDRs=null"}},
		{"no trusted proxy", "network.trustedProxyCIDRs is required", []string{"--set", "network.trustedProxyCIDRs=null"}},
		{"no public certificate", "gateway.tlsSecret is required", []string{"--set", "gateway.tlsSecret="}},
		{"no database authority", "postgres.caConfigMap is required", []string{"--set", "postgres.caConfigMap="}},
		{"no database capacity", "postgres.maxConnections is 0", []string{"--set", "postgres.maxConnections=0"}},
		{"no issuer", "issuerRef.name is required", append(full, "--set", "certificates.certManager.issuerRef.name=")},
		{"no Redis for a shared registry", "redis.address (host:port) and redis.caConfigMap are required: SSH_TERMINAL", []string{"--set", "features.webTerminal=true"}},
		{"no Redis for the screens", "SCREEN_ATTACH is shared by the Gateways", append(full, "--set", "redis.address=", "--set", "features.webTerminal=false,features.webSFTP=false,features.shadow=false,features.takeover=false,proxies.kubernetes.enabled=false")},
		{"Kubernetes without its terminal", "proxies.kubernetes needs features.webTerminal", []string{"--set", "proxies.kubernetes.enabled=true"}},
		{"SFTP without the terminal", "features.webSFTP needs", []string{"--set", "features.webSFTP=true"}},
		{"no public address", "proxies.ssh.publicEndpoint is required", []string{"--set", "proxies.ssh.publicEndpoint="}},
		{"one address for two proxies", "proxies.ssh.publicEndpoint must hold {index}", []string{"--set", "services.ssh-proxy.replicas=2"}},
		{"one database address for two proxies", "engines.postgresql.publicEndpoint must hold {index}", append(full, "--set", "proxies.database.native.engines.postgresql.publicEndpoint=db.test:15432")},
		{"node ports for fewer proxies than there are", "one port per instance", append(full, "--set", "proxies.ssh.service.nodePorts={30022}")},
		{"no database certificate", "proxies.database.native.tlsSecret is required", append(full, "--set", "proxies.database.native.tlsSecret=")},
		{"a secret in the values", "a secret has no place in the values", []string{"--set", "services.password-vault.settings.KMS_KEY_HEX=00"}},
		{"a database password in the values", "a secret has no place in the values", []string{"--set", "services.authentication.settings.DATABASE_URL=postgres://u:p@h/db"}},
		{"an unknown secret in the values", "a secret has no place in the values", []string{"--set", "services.authorization.settings.ANY_PASSWORD=x"}},
		{"a file in the settings", "names a file", append(full, "--set", "services.authentication.settings.LDAP_CA_FILE=/x")},
		{"a setting the chart sets", "the chart sets it itself", []string{"--set", "services.ssh-proxy.settings.RECORDING_POLICY=best-effort"}},
		{"mutual TLS turned off", "the chart sets it itself", []string{"--set", "services.audit-service.settings.INTERNAL_TLS=disabled"}},
		{"a target range opened from the settings", "the chart sets it itself", []string{"--set", "services.ssh-proxy.settings.TARGET_ALLOWED_CIDRS=0.0.0.0/0"}},
		{"a secret key that is none", "is not a secret this service may have", []string{"--set", "services.authorization.optionalSecretKeys={KMS_KEY_HEX}"}},
		{"a file that is none", "is not a file this service reads", []string{"--set", "services.authorization.files={LDAP_CA_FILE}"}},
		{"files without their ConfigMap", "configMap is required", []string{"--set", "services.authentication.files={LDAP_CA_FILE}"}},
		{"no authority for the screens' targets", "files must have TARGET_TLS_ROOTS_FILE", append(full, "--set-json", "services.rdp-vnc-proxy.files=[]")},
		{"no bucket", "services.video-recorder.settings.S3_BUCKET is required", []string{"--set", "proxies.screen.enabled=true,redis.address=r:6379,redis.caConfigMap=redis-ca,services.rdp-vnc-proxy.configMap=roots,services.rdp-vnc-proxy.files={TARGET_TLS_ROOTS_FILE}"}},
		{"a Vault without a master key", "services.password-vault needs one master key", []string{"--set-json", "services.password-vault.optionalSecretKeys=[]"}},
		{"a Vault with two", "services.password-vault needs one master key", append(full, "--set", "services.password-vault.optionalSecretKeys={KMS_KEY_HEX}")},
		{"more than PostgreSQL carries", "may open 150 during an update, beside 20 reserved", []string{"--set", "postgres.maxConnections=169"}},
		{"nobody may reach the Gateway", "networkPolicies.gatewayClients is required", []string{"--set", "networkPolicies.gatewayClients=null"}},
		{"nobody may reach the SSH proxy", "networkPolicies.sshClients is required", []string{"--set", "networkPolicies.sshClients=null"}},
		{"PostgreSQL is not said", "networkPolicies.postgres.to is required", []string{"--set", "networkPolicies.postgres.to=null"}},
		{"Redis is not said", "networkPolicies.redis.to is required", append(full, "--set", "networkPolicies.redis.to=null")},
		{"the object store is not said", "networkPolicies.objectStorage.to is required", append(full, "--set", "networkPolicies.objectStorage.to=null")},
		{"Transit is not said", "networkPolicies.transit.to is required", append(full, "--set", "networkPolicies.transit.to=null")},
		{"the targets are not said", "network.targetCIDRs is required", []string{"--set", "network.targetCIDRs=null"}},
		{"the cluster's API is not said", "networkPolicies.kubernetesApi.to is required", append(full, "--set", "networkPolicies.kubernetesApi.to=null")},
		{"the agents' address is not said", "remoteSites.publicEndpoint is required", append(full, "--set", "remoteSites.publicEndpoint=")},
		{"an address that is none", "publicEndpoint", append(full, "--set", "remoteSites.publicEndpoint=https://agents.test")},
		{"nobody may reach Agent Control", "networkPolicies.agentClients is required", append(full, "--set", "networkPolicies.agentClients=null")},
		{"its drain from the settings", "the chart sets it itself", append(full, "--set", "services.agent-control.settings.PROXY_DRAIN_SECONDS=0")},
		{"the address of the hosts' agents is not said", "monitoredHosts.publicEndpoint is required", append(full, "--set", "monitoredHosts.publicEndpoint=")},
		{"nobody may reach Host Telemetry", "networkPolicies.hostClients is required", append(full, "--set", "networkPolicies.hostClients=null")},
		{"an address of OpenBastion that is none", "bastionAddresses", append(full, "--set", "monitoredHosts.bastionAddresses={nodes.example.com}")},
		{"no namespace to read", "targetDiscovery.namespaces is required", append(full, "--set", "targetDiscovery.namespaces=null")},
		{"every namespace", "namespaces/0", append(full, "--set", "targetDiscovery.namespaces={*}")},
		{"targets declared beside OpenBastion", "own namespace declares nothing", append(full, "--set", "targetDiscovery.namespaces={shop}", "--namespace", "shop")},
		{"half a cluster", "needs address, serverName and caConfigMap together", append(full, "--set", "targetDiscovery.cluster.serverName=")},
		{"declared pods and nobody to open them", "targetDiscovery.cluster needs proxies.kubernetes", append(full, "--set", "proxies.kubernetes.enabled=false")},
		{"two of target-discovery", "replicas", append(full, "--set", "services.target-discovery.replicas=2")},
		{"a service of OpenBastion opened", "own namespace, which is never a target", append(full, "--set", "targetDiscovery.namespaces={billing}", "--namespace", "shop")},
		{"the cluster's API opened", "the API of the cluster is never opened", append(full, "--set", "network.clusterServices[0].namespace=default,network.clusterServices[0].name=kubernetes", "--namespace", "acme")},
		{"a service opened without its address", "clusterIP", append(full, "--set", "network.clusterServices[0].clusterIP=null")},
		{"a service opened on every pod", "podLabels", append(full, "--set-json", "network.clusterServices[0].podLabels={}")},
		{"a service opened from the settings", "the chart sets it itself", []string{"--set", "services.ssh-proxy.settings.TARGET_CLUSTER_SERVICES=x"}},
		{"two Audit Services", "replicas", []string{"--set", "services.audit-service.replicas=2"}},
		{"a misspelt value", "instalationName", []string{"--set", "instalationName=acme"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := renderChart(t, tc.args...)
			if err == nil {
				t.Fatal("the chart renders")
			}
			if !strings.Contains(out, tc.want) {
				t.Fatalf("the refusal does not say %q:\n%s", tc.want, out)
			}
		})
	}
	// Exactly the capacity is enough: the refusal above is no margin.
	if out, err := renderChart(t, "--set", "postgres.maxConnections=170"); err != nil {
		t.Fatalf("refused at exactly its need: %v\n%s", err, out)
	}
}

// The chart's table is a second list of who calls whom: this is what keeps it from being an older one.
func TestHelmChart_OpensTheFlowsOfTheCallersTablesAndNoOther(t *testing.T) {
	root := repoRoot(t)
	objects := mustRender(t, fullValues(t)...)
	policies := objects["NetworkPolicy"]
	files, err := filepath.Glob(filepath.Join(root, "services/*/*/internal/interfaces/callers.go"))
	if err != nil || len(files) != 14 {
		t.Fatalf("%d callers.go (%v), want 14: one is lost, or new", len(files), err)
	}
	peers := func(o object, field string) []string {
		var names []string
		for _, p := range o.list(field) {
			if labels := p.at("podSelector", "matchLabels"); labels != nil && p["namespaceSelector"] == nil {
				if p.str("podSelector", "matchLabels", "app.kubernetes.io/part-of") != "openbastion" {
					t.Errorf("a peer is not told to be OpenBastion's: %v", p)
				}
				names = append(names, p.str("podSelector", "matchLabels", "app.kubernetes.io/component"))
			}
		}
		return names
	}
	out := map[string][]string{} // caller → services, from the callers tables
	identities := mtlsConstants(t, root)
	for _, path := range files {
		service := filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(path))))
		want := callersOf(t, path, identities)
		slices.Sort(want)
		for _, caller := range want {
			out[caller] = append(out[caller], service)
		}
		policy := policies["openbastion-"+service]
		if policy == nil {
			t.Errorf("%s has no network policy", service)
			continue
		}
		var got []string
		for _, rule := range policy.list("spec", "ingress") {
			if len(rule.list("from")) == 0 || len(rule.list("ports")) == 0 {
				t.Errorf("%s: a rule that names no peer, or no port, opens to all: %v", service, rule)
			}
			got = append(got, peers(rule, "from")...)
		}
		if slices.Sort(got); !slices.Equal(got, want) {
			t.Errorf("%s: the chart admits %v, the service %v", service, got, want)
		}
	}
	for name, policy := range policies {
		if types := fmt.Sprint(policy.at("spec", "policyTypes")); types != "[Ingress Egress]" {
			t.Errorf("%s governs %s", name, types)
		}
		if name == "openbastion-default-deny" {
			if len(policy.at("spec", "podSelector").(map[string]any)) != 0 || policy.at("spec", "ingress") != nil || policy.at("spec", "egress") != nil {
				t.Errorf("the default policy does not close everything: %v", policy["spec"])
			}
			continue
		}
		service := strings.TrimPrefix(name, "openbastion-")
		var got []string
		targets, opened, cluster := false, 0, 0
		for _, rule := range policy.list("spec", "egress") {
			if len(rule.list("to")) == 0 {
				t.Errorf("%s: a rule that names no destination opens to all", name)
			}
			got = append(got, peers(rule, "to")...)
			if rule.str("to", 0, "ipBlock", "cidr") == "10.60.0.0/16" {
				targets = true
			} else if len(rule.list("ports")) == 0 {
				t.Errorf("%s: %v on every port", name, rule["to"])
			}
			if rule.str("to", 0, "namespaceSelector", "matchLabels", "kubernetes.io/metadata.name") == "shop" {
				if fmt.Sprint(rule.at("to", 0, "podSelector", "matchLabels"), rule["ports"]) != "map[app:db] [map[port:15432]]" || len(rule.list("to")) != 1 {
					t.Errorf("%s: the opened service is more than itself: %v", name, rule)
				}
				opened++
			}
			if rule.str("to", 0, "ipBlock", "cidr") == "10.50.0.9/32" {
				cluster++
			}
		}
		want := out[service]
		slices.Sort(want)
		if slices.Sort(got); !slices.Equal(got, want) {
			t.Errorf("%s may call %v, the services admit it on %v", service, got, want)
		}
		reaches := service == "password-vault" || strings.HasSuffix(service, "-proxy")
		if targets != reaches {
			t.Errorf("%s reaches the targets: %v, want %v", service, targets, reaches)
		}
		if (opened == 1) != reaches {
			t.Errorf("%s reaches the opened service: %d", service, opened)
		}
		if (cluster == 1) != (service == "target-discovery") {
			t.Errorf("%s reaches the API of the cluster: %d", service, cluster)
		}
	}
	outside := map[string]string{} // what somebody else than OpenBastion may reach, and on which ports
	for name, policy := range policies {
		for _, rule := range policy.list("spec", "ingress") {
			if len(peers(rule, "from")) != len(rule.list("from")) {
				outside[strings.TrimPrefix(name, "openbastion-")] += fmt.Sprint(rule["from"], rule["ports"])
			}
		}
	}
	if got, want := outside["agent-control"], "[map[ipBlock:map[cidr:198.51.100.0/24]]] [map[port:8443]]"; got != want {
		t.Errorf("the sites reach %s, want %s", got, want)
	}
	if got, want := outside["host-telemetry"], "[map[ipBlock:map[cidr:198.51.100.128/25]]] [map[port:8444]]"; got != want {
		t.Errorf("the hosts reach Host Telemetry by %s, want %s", got, want)
	}
	if got := slices.Sorted(maps.Keys(outside)); !slices.Equal(got, []string{"agent-control", "api-gateway", "database-proxy", "host-telemetry", "ssh-proxy"}) {
		t.Errorf("the outside reaches %v", got)
	}
	if len(policies) != 18 { // 16 services, the CLI, the default
		t.Errorf("%d network policies, want 18", len(policies))
	}
	for service, w := range workloads(objects) { // and each address it is given is one it may call
		for variable, value := range environment(w) {
			for _, address := range strings.Split(value, ",") {
				host, ok := strings.CutPrefix(address, "https://")
				if !ok || strings.HasSuffix(host, ".test") || strings.Contains(host, ".test:") {
					continue
				}
				host = host[:strings.LastIndex(host, ":")]
				if i := strings.LastIndex(host, "."); i >= 0 {
					host = host[i+1:]
				}
				if !slices.Contains(out[service], host) {
					t.Errorf("%s: %s names %s, which does not admit it", service, variable, host)
				}
			}
		}
	}
}

func TestHelmChart_EveryPodIsConfinedAndNoSecretIsInIt(t *testing.T) {
	for name, args := range map[string][]string{"minimal": nil, "full": fullValues(t)} {
		t.Run(name, func(t *testing.T) {
			objects := mustRender(t, args...)
			if len(objects["Secret"]) != 0 || len(objects["ConfigMap"]) != 0 {
				t.Error("the chart makes a Secret or a ConfigMap: it only names them")
			}
			for kind := range objects {
				if strings.Contains(kind, "Role") && (kind == "ClusterRole" || kind == "ClusterRoleBinding" || name != "full") {
					t.Errorf("the chart asks for a %s", kind)
				}
			}
			for service, w := range workloads(objects) {
				pod := object(w.at("spec", "template", "spec").(map[string]any))
				if pod.at("automountServiceAccountToken") != false || pod.at("enableServiceLinks") != false {
					t.Errorf("%s: a token of the cluster, or the variables of its services, enter the pod", service)
				}
				if pod.at("securityContext", "runAsNonRoot") != true || pod.str("securityContext", "seccompProfile", "type") != "RuntimeDefault" {
					t.Errorf("%s: %v", service, pod["securityContext"])
				}
				for _, field := range []string{"hostNetwork", "hostPID", "hostIPC"} {
					if pod[field] != nil {
						t.Errorf("%s: %s", service, field)
					}
				}
				// ADR-0242 §5: one service speaks to the cluster, under an identity of its own.
				account := map[bool]string{true: "openbastion-target-discovery", false: "openbastion"}[service == "target-discovery"]
				if got := pod.str("serviceAccountName"); got != account {
					t.Errorf("%s runs as %s, want %s", service, got, account)
				}
				if projected := fmt.Sprint(pod["volumes"]); strings.Contains(projected, "serviceAccountToken") != (service == "target-discovery") {
					t.Errorf("%s: a token of the cluster: %s", service, projected)
				}
				secretVolumes := map[string]bool{}
				for _, v := range pod.list("volumes") {
					if v["hostPath"] != nil {
						t.Errorf("%s mounts a directory of the node", service)
					}
					if v["secret"] != nil {
						secretVolumes[v.str("name")] = true
					}
					if v.str("name") == "keys" && v.str("emptyDir", "medium") != "Memory" {
						t.Errorf("%s copies its private keys on a disk", service)
					}
				}
				for _, c := range append(pod.list("containers"), pod.list("initContainers")...) {
					context := object(c.at("securityContext").(map[string]any))
					if context["allowPrivilegeEscalation"] != false || context["readOnlyRootFilesystem"] != true || fmt.Sprint(context.at("capabilities", "drop")) != "[ALL]" || context["privileged"] != nil {
						t.Errorf("%s: %v", service, context)
					}
					if image := c.str("image"); !regexp.MustCompile(`^[^:@]+@sha256:[0-9a-f]{64}$`).MatchString(image) {
						t.Errorf("%s runs %s", service, image)
					}
					for _, m := range c.list("volumeMounts") {
						// Rule 7: a private key is read from the copy, never from the Secret a group can read.
						if m.str("name") == "secret" && c.str("name") != "copy-keys" {
							t.Errorf("%s reads its private keys in the Secret itself", service)
						}
						if secretVolumes[m.str("name")] && m["readOnly"] != true {
							t.Errorf("%s may write in %s", service, m.str("mountPath"))
						}
					}
				}
				env := environment(w)
				for variable, value := range env {
					if regexp.MustCompile(`(_HEX|PASSWORD|ENCRYPTION_KEY|DATABASE_URL|SECRET_KEY)$`).MatchString(variable) && value != "secret:"+variable {
						t.Errorf("%s: %s is written in the pod", service, variable)
					}
				}
				if env["INTERNAL_TLS"] != "required" || env["INSTALLATION_NAME"] != "acme" || env["TLS_TRUST_DOMAIN"] != "acme.bastion.test" {
					t.Errorf("%s: transport or installation: %v", service, env)
				}
				if _, targets := env["TARGET_DENIED_CIDRS"]; targets && !strings.HasPrefix(env["TARGET_DENIED_CIDRS"], "10.42.0.0/16,10.43.0.0/16") {
					t.Errorf("%s: the cluster can be a target: %q", service, env["TARGET_DENIED_CIDRS"])
				}
			}
		})
	}
}

// Rule 5: the right to list the declarations of the namespaces named, and nothing else.
func TestHelmChart_TargetDiscoveryMayListTheDeclarationsOfItsNamespacesOnly(t *testing.T) {
	objects := mustRender(t, append(fullValues(t), "--namespace", "acme")...)
	if len(objects["Role"]) != 2 || len(objects["RoleBinding"]) != 2 {
		t.Fatalf("%d roles, %d bindings, want one of each in two namespaces", len(objects["Role"]), len(objects["RoleBinding"]))
	}
	for _, namespace := range []string{"shop", "billing"} {
		name := namespace + "/openbastion-target-discovery-acme"
		if rules := fmt.Sprint(objects["Role"][name].at("rules")); rules != "[map[apiGroups:[openbastion.com] resources:[openbastiontargets] verbs:[list]]]" {
			t.Errorf("%s: %s", name, rules)
		}
		if to := fmt.Sprint(objects["RoleBinding"][name].at("subjects")); to != "[map[kind:ServiceAccount name:openbastion-target-discovery namespace:acme]]" {
			t.Errorf("%s: %s", name, to)
		}
	}
	if out := mustRender(t, append(fullValues(t), "--set", "targetDiscovery.createRoles=false")...); len(out["Role"])+len(out["RoleBinding"]) != 0 {
		t.Error("createRoles=false writes a role in the namespaces of others")
	}
	off := mustRender(t)
	if workloads(off)["target-discovery"] != nil || off["ServiceAccount"]["openbastion-target-discovery"] != nil {
		t.Error("target-discovery is there without being asked for")
	}
	if off["CustomResourceDefinition"] != nil || objects["CustomResourceDefinition"] != nil {
		t.Error("the chart installs the type: its withdrawal would delete what teams declared")
	}
}

func TestHelmChart_TheInstancesAndTheAddressesOfEachService(t *testing.T) {
	objects := mustRender(t, fullValues(t)...)
	all := workloads(objects)
	if len(all) != 16 {
		t.Fatalf("%d services, want 16", len(all))
	}
	for service, w := range all {
		replicas := w.at("spec", "replicas").(int)
		proxy := strings.HasSuffix(service, "-proxy")
		if (w.str("kind") == "StatefulSet") != (proxy || service == "audit-service") {
			t.Errorf("%s is a %s", service, w.str("kind"))
		}
		if want := map[bool]int{true: 1, false: 2}[service == "audit-service" || service == "target-discovery"]; replicas != want {
			t.Errorf("%s has %d instances, want %d", service, replicas, want)
		}
		budget := objects["PodDisruptionBudget"][service]
		if (budget != nil) != (replicas > 1) {
			t.Errorf("%s has %d instances, and a disruption budget: %v", service, replicas, budget != nil)
		}
		if replicas > 1 && budget.at("spec", "maxUnavailable") != 1 {
			t.Errorf("%s: %v", service, budget["spec"])
		}
		if spread := fmt.Sprint(w.at("spec", "template", "spec", "affinity")); strings.Contains(spread, "topologyKey:kubernetes.io/hostname") != (replicas > 1) {
			t.Errorf("%s spreads on the nodes: %s", service, spread)
		}
		drain, _ := strconv.Atoi(environment(w)["PROXY_DRAIN_SECONDS"])
		if grace := w.at("spec", "template", "spec", "terminationGracePeriodSeconds").(int); (proxy || service == "agent-control") && (drain != 300 || grace < drain+30) {
			t.Errorf("%s drains for %d s and is killed after %d s (rule 17)", service, drain, grace)
		}
		if service == "target-discovery" { // it listens on nothing
			if objects["Service"][service] != nil || w.at("spec", "template", "spec", "containers", 0, "ports") != nil || w.at("spec", "template", "spec", "containers", 0, "readinessProbe") != nil {
				t.Errorf("%s has a port, or is asked for one", service)
			}
		} else if service != "api-gateway" {
			probe := fmt.Sprint(w.at("spec", "template", "spec", "containers", 0, "readinessProbe", "exec", "command"))
			// Not /readyz: a dependency they share would take every instance out at once.
			if probe != "[/usr/local/bin/"+service+" probe --path /healthz]" {
				t.Errorf("%s: readiness: %s", service, probe)
			}
		}
	}
	broker := environment(all["session-broker"])
	for variable, service := range map[string]string{"SSH_PROXY_URLS": "ssh-proxy", "RDP_VNC_PROXY_URLS": "rdp-vnc-proxy", "DATABASE_PROXY_URLS": "database-proxy", "KUBERNETES_PROXY_URLS": "kubernetes-proxy"} {
		port := objects["Service"][service].at("spec", "ports", 0, "port")
		if want := fmt.Sprintf("https://%[1]s-0.%[1]s:%[2]v,https://%[1]s-1.%[1]s:%[2]v", service, port); broker[variable] != want {
			t.Errorf("%s=%s, want %s", variable, broker[variable], want)
		}
		if s := objects["Service"][service]; s.str("spec", "clusterIP") != "None" || s.at("spec", "publishNotReadyAddresses") != true {
			t.Errorf("%s: its instances have no name of their own, or lose it while they drain: %v", service, s["spec"])
		}
	}
	// Rule 12: an address for each instance, never one before several.
	public := 0
	for name, s := range objects["Service"] {
		component := s.str("spec", "selector", "app.kubernetes.io/component")
		index := s.str("spec", "selector", "apps.kubernetes.io/pod-index")
		if s.at("spec", "type") == nil || component == "api-gateway" {
			if index != "" {
				t.Errorf("%s: %v", name, s["spec"])
			}
			continue
		}
		if component == "agent-control" || component == "host-telemetry" { // but for the agents, which join every instance by one address (ADR-0250, ADR-0251)
			if name != component+"-public" || index != "" || s.str("spec", "externalTrafficPolicy") != "Local" || s.str("spec", "ports", 0, "targetPort") != "agents" {
				t.Errorf("%s: %v", name, s["spec"])
			}
			continue
		}
		public++
		if name != component+"-public-"+index || s.str("spec", "externalTrafficPolicy") != "Local" {
			t.Errorf("%s stands before %v, traffic %s", name, s.at("spec", "selector"), s.str("spec", "externalTrafficPolicy"))
		}
	}
	if public != 4 {
		t.Errorf("%d addresses for native clients, want 4: two SSH proxies, two database proxies", public)
	}
	if e := environment(all["agent-control"]); e["AGENT_PUBLIC_ENDPOINT"] != "agents.bastion.test:443" || e["AGENT_CONTROL_INSTANCE"] != "$(POD_NAME)" {
		t.Errorf("Agent Control: %v", e)
	}
	if e := environment(all["host-telemetry"]); e["HOST_AGENT_PUBLIC_ENDPOINT"] != "hosts.bastion.test:443" || e["HOST_AGENT_LISTEN"] != ":8444" || e["HOST_TELEMETRY_BASTION_ADDRESSES"] != "10.0.0.0/24,lyon=10.60.0.5" {
		t.Errorf("Host Telemetry: %v", e)
	}
	// Each of the two off, nobody is told of a service that is not there, and nothing is opened to it.
	for family, off := range map[string][2]string{"remoteSites": {"agent-control", "AGENT_CONTROL_URL"}, "monitoredHosts": {"host-telemetry", "HOST_TELEMETRY_URL"}} {
		without := mustRender(t, append(fullValues(t), "--set", family+".enabled=false")...)
		for service, w := range workloads(without) {
			if e, ok := environment(w)[off[1]]; ok || service == off[0] {
				t.Errorf("%s: %s=%s without %s", service, off[1], e, family)
			}
		}
		if without["NetworkPolicy"]["openbastion-"+off[0]] != nil {
			t.Errorf("a policy for %s, which is not there", off[0])
		}
	}
	if e := environment(all["ssh-proxy"])["SSH_PUBLIC_ENDPOINT"]; e != "ssh-$(POD_INDEX).bastion.test:2222" {
		t.Errorf("SSH_PUBLIC_ENDPOINT=%s", e)
	}
	gateway := environment(all["api-gateway"])
	for _, store := range []string{"WEB_SSH_TERMINAL_STORE", "WEB_SHADOW_ATTACH_STORE", "WEB_TAKEOVER_ATTACH_STORE", "WEB_SCREEN_ATTACH_STORE"} {
		if gateway[store] != "redis" { // rule 16
			t.Errorf("two Gateways with %s=%q", store, gateway[store])
		}
	}
	if gateway["PUBLIC_TLS_CERT_FILE"] == "" || gateway["TRUSTED_PROXY_CIDRS"] != "10.42.0.0/16" {
		t.Errorf("the Gateway's own TLS and its proxies: %v", gateway)
	}
	certificates := objects["Certificate"]
	if len(certificates) != 17 { // 16 services and the CLI
		t.Errorf("%d certificates, want 17", len(certificates))
	}
	for name, c := range certificates {
		service := strings.TrimPrefix(name, "openbastion-")
		id, err := mtls.SPIFFEID("acme.bastion.test", service)
		if err != nil {
			t.Fatal(err)
		}
		if uris := fmt.Sprint(c.at("spec", "uris")); uris != "["+id.String()+"]" {
			t.Errorf("%s names %s", name, uris)
		}
		names := fmt.Sprint(c.at("spec", "dnsNames"))
		if strings.Contains(names, "*.") != strings.HasSuffix(service, "-proxy") {
			t.Errorf("%s answers to %s", name, names)
		}
	}
}

// Every variable of the chart is one its program reads: a renamed one would be set for nobody.
func TestHelmChart_EveryVariableIsReadByItsService(t *testing.T) {
	root := repoRoot(t)
	directories, err := filepath.Glob(filepath.Join(root, "services/*/*/cmd"))
	if err != nil {
		t.Fatal(err)
	}
	source := func(dir string) string {
		var all strings.Builder
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err == nil && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
				raw, _ := os.ReadFile(path)
				all.Write(raw)
			}
			return err
		})
		return all.String()
	}
	common := source(filepath.Join(root, "pkg"))
	raw, err := os.ReadFile(filepath.Join(chartDir(t), "services.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var table map[string]struct {
		Settings, Required, Files []string
		Secrets                   map[string][]string
	}
	if err := yaml.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	all := workloads(mustRender(t, fullValues(t)...))
	seen := 0
	for _, dir := range directories {
		service := filepath.Base(filepath.Dir(dir))
		if all[service] == nil {
			t.Errorf("%s is not in the chart", service)
			continue
		}
		seen++
		code := source(filepath.Dir(dir))
		row := table[service]
		names := slices.Concat(row.Settings, row.Required, row.Files, row.Secrets["required"], row.Secrets["optional"], slices.Collect(maps.Keys(environment(all[service]))))
		slices.Sort(names)
		for _, name := range slices.Compact(names) {
			if name == "POD_NAME" || name == "POD_INDEX" { // for the chart's own use
				continue
			}
			if strings.Contains(code, `"`+name+`"`) || strings.Contains(common, `"`+name+`"`) {
				continue
			}
			// LoadScreenAttachRedisConfig reads the terminal's names under its own prefix.
			if rest, ok := strings.CutPrefix(name, "SCREEN_ATTACH_REDIS_"); ok && strings.Contains(code, `"SCREEN_ATTACH_REDIS_"`) && strings.Contains(code, `"SSH_TERMINAL_REDIS_`+rest+`"`) {
				continue
			}
			t.Errorf("%s: nothing reads %s", service, name)
		}
	}
	if seen != len(all) || seen != 16 {
		t.Errorf("%d services checked, the chart has %d", seen, len(all))
	}
}
