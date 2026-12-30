package integration_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// ADR-0242 on a real cluster: a team declares, an administrator adopts, an operator opens a session on a
// service of the cluster. Then all that must not be: the token that reads more, the declaration that
// disappears because the cluster does not answer, the service nobody opened.
func TestHelmDiscovery_ATargetDeclaredInTheClusterIsAdoptedAndOpened(t *testing.T) {
	l := startHelmLab(t, 1)
	l.startRedis(t)
	root := repoRoot(t)
	admin := func(args ...string) string { // as the administrator of the cluster
		t.Helper()
		out, err := l.try("", l.kubectl, args...)
		if err != nil {
			t.Fatalf("kubectl %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return out
	}
	const opened, closed, moved = "10.43.77.1", "10.43.77.2", "10.43.77.3"
	pod := func(namespace, name string) object {
		return object{"apiVersion": "v1", "kind": "Pod", "metadata": object{"name": name, "namespace": namespace, "labels": object{"app": name}}, "spec": object{
			"terminationGracePeriodSeconds": 0, "containers": []object{{"name": "sshd", "image": "registry.test/openbastion@" + l.digest, "command": []string{"/usr/local/bin/demo-ssh-target"},
				"env": []object{{"name": "DEMO_TARGET_PASSWORD", "value": l.secrets["target"]["password"]}}}}}}
	}
	service := func(namespace, name, ip string) object {
		return object{"apiVersion": "v1", "kind": "Service", "metadata": object{"name": name, "namespace": namespace},
			"spec": object{"clusterIP": ip, "selector": object{"app": name}, "ports": []object{{"port": 22, "targetPort": 2022}}}}
	}
	namespace := func(name string) object {
		return object{"apiVersion": "v1", "kind": "Namespace", "metadata": object{"name": name}}
	}
	l.apply(t, namespace("shop"), namespace("billing"), namespace("other"))
	waitUntil(t, time.Minute, "the namespace to be whole", func() bool {
		_, err := l.try("", l.kubectl, "-n", "shop", "get", "serviceaccount", "default")
		return err == nil
	})
	l.apply(t, pod("shop", "ssh"), pod("shop", "web"), service("shop", "ssh", opened), service("shop", "web", closed))
	admin("apply", "--server-side", "-f", filepath.Join(root, "deploy/helm/openbastiontarget.yaml"))
	admin("wait", "--for=condition=Established", "crd/openbastiontargets.openbastion.com", "--timeout=60s")

	l.install(t, "install", l.values(1, object{
		"redis":    object{"address": l.ip(labRedis) + ":6379", "caConfigMap": "operator-ca"},
		"features": object{"webTerminal": true}, "proxies": object{"kubernetes": object{"enabled": true}},
		"targetDiscovery": object{"enabled": true, "namespaces": []string{"shop", "billing"}, "cluster": object{"address": l.ip(10) + ":6443", "serverName": "kubernetes"}},
		"networkPolicies": object{"kubernetesApi": object{"to": []object{{"ipBlock": object{"cidr": l.ip(10) + "/32"}}}}},
		"network":         object{"clusterServices": []object{{"namespace": "shop", "name": "ssh", "port": 22, "clusterIP": opened, "podLabels": object{"app": "ssh"}, "podPort": 2022}}},
		"services":        object{"target-discovery": object{"settings": object{"TARGET_DISCOVERY_INTERVAL_SECONDS": 5}}},
	}))
	j := l.begin(t)

	type space struct{ Namespace, ReadAt, Problem string }
	type declaration struct{ Namespace, Name, Status, Problem, Digest, TargetHost, AccountID string }
	var read struct {
		Namespaces []space
		Items      []declaration
	}
	reload := func() {
		t.Helper()
		status, raw := l.request(j, j.admin, http.MethodGet, "/vault/target-declarations?pageSize=100", nil)
		read.Namespaces, read.Items = nil, nil
		if err := json.Unmarshal([]byte(raw), &read); err != nil || status != http.StatusOK {
			t.Fatalf("the declarations: %d %s", status, raw)
		}
	}
	of := func(name string) declaration {
		if i := slices.IndexFunc(read.Items, func(d declaration) bool { return d.Name == name }); i >= 0 {
			return read.Items[i]
		}
		return declaration{}
	}
	about := func(name string) space {
		i := slices.IndexFunc(read.Namespaces, func(s space) bool { return s.Namespace == name })
		if i < 0 {
			t.Fatalf("%s is not watched: %+v", name, read.Namespaces)
		}
		return read.Namespaces[i]
	}
	becomes := func(what string, cond func() bool) {
		t.Helper()
		start := time.Now()
		waitUntil(t, 90*time.Second, what, func() bool { reload(); return cond() })
		t.Logf("MEASURED %s: %.1f s", what, time.Since(start).Seconds())
	}
	declare := func(as, name, spec string) (string, error) {
		text := `{"apiVersion":"openbastion.com/v1alpha1","kind":"OpenBastionTarget","metadata":{"name":"` + name + `","namespace":"shop"},"spec":` + spec + `}`
		return l.try(text, l.kubectl, "apply", "--as", as, "--as-group", as+"-team", "--as-group", "system:authenticated", "-f", "-")
	}
	ann := map[string]string{} // a member of the team, once it is given the right

	t.Run("nobody declares without the right, and the type refuses what is not one target", func(t *testing.T) {
		const good = `{"protocol":"ssh","service":{"name":"ssh","port":22},"username":"root","description":"the shop"}`
		if out, err := declare("shop", "ssh", good); err == nil || !strings.Contains(out, "forbidden") {
			t.Fatalf("a team without the right declares: %s", out)
		}
		example, err := os.ReadFile(filepath.Join(root, "deploy/helm/examples/openbastiontargets.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if out, err := l.try(string(example), l.kubectl, "apply", "--server-side", "--dry-run=server", "-f", "-"); err != nil {
			t.Fatalf("the example of the guide: %v\n%s", err, out)
		}
		right, _, _ := strings.Cut(string(example), "---\n# A machine")
		if out, err := l.try(right, l.kubectl, "apply", "-f", "-"); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		for name, spec := range map[string]string{
			"two-forms":  `{"protocol":"ssh","address":"a:22","service":{"name":"ssh","port":22},"username":"root"}`,
			"no-form":    `{"protocol":"ssh","username":"root"}`,
			"pods-ssh":   `{"protocol":"ssh","username":"root","pods":{"labels":{"app":"web"},"container":"sshd"}}`,
			"a-secret":   `{"protocol":"ssh","address":"a:22","username":"root","password":"x"}`,
			"a-host-key": `{"protocol":"ssh","address":"a:22","username":"root","hostKey":"ssh-ed25519 AAAA"}`,
			"no-user":    `{"protocol":"ssh","address":"a:22"}`,
		} {
			if out, err := declare("shop", name, spec); err == nil {
				t.Errorf("%s is accepted: %s", name, out)
			}
		}
		for name, spec := range map[string]string{
			"ssh": good, "web": `{"protocol":"ssh","service":{"name":"web","port":22},"username":"root"}`,
			"machine": `{"protocol":"ssh","address":"` + l.ip(labTarget) + `:2022","username":"root"}`,
			"by-name": `{"protocol":"ssh","address":"ssh.shop.svc.cluster.local:22","username":"root"}`,
			"by-ip":   `{"protocol":"ssh","address":"` + opened + `:22","username":"root"}`,
			"shell":   `{"username":"shell","pods":{"labels":{"app":"web"},"container":"sshd"}}`,
		} {
			if out, err := declare("shop", name, spec); err != nil {
				t.Fatalf("%s: %v\n%s", name, err, out)
			}
			ann[name] = spec
		}
	})

	t.Run("an administrator adopts it, and a session opens on the service", func(t *testing.T) {
		becomes("a declaration to be proposed", func() bool { return len(read.Items) == len(ann) })
		for name, want := range map[string]string{
			"ssh": "proposed  ssh.shop.svc.cluster.local:22", "machine": "proposed  " + l.ip(labTarget) + ":2022", "shell": "proposed  " + l.ip(10) + ":6443",
			"web": "refused service_closed ", "by-name": "refused address_refused ", "by-ip": "refused address_refused ",
		} {
			if d := of(name); d.Status+" "+d.Problem+" "+d.TargetHost != want {
				t.Errorf("%s: %+v, want %s", name, d, want)
			}
		}
		if s := about("billing"); s.Problem != "" || s.ReadAt == "" {
			t.Errorf("a namespace that declares nothing: %+v", s)
		}
		_, hostKey, _ := strings.Cut(admin("-n", "shop", "logs", "ssh"), "demo-ssh-target host key: ")
		status, raw := l.request(j, j.admin, http.MethodPost, "/vault/target-declarations/shop/ssh/adoption", object{"digest": of("ssh").Digest, "id": "acc_shop", "name": "shop",
			"rotationPolicy": "manual", "initialSecret": []byte(l.secrets["target"]["password"]), "hostKey": strings.TrimSpace(strings.SplitN(hostKey, "\n", 2)[0])})
		if status != http.StatusCreated {
			t.Fatalf("the adoption: %d %s", status, raw)
		}
		id, _, address, ticket := l.connect(t, j, "acc_shop")
		sh := openShell(t, address, ticket)
		fmt.Fprint(sh.stdin, "whoami\r")
		sh.waitFor("out:whoami")
		l.commandsOf(t, j, id, "whoami")
	})

	t.Run("its token lists the declarations of two namespaces, and nothing else", func(t *testing.T) {
		can := func(account, verb, resource, namespace string) bool {
			out, _ := l.try("", l.kubectl, "auth", "can-i", verb, resource, "-n", namespace, "--as", "system:serviceaccount:"+helmNamespace+":"+account)
			return strings.HasSuffix(out, "yes")
		}
		const own, type_ = "openbastion-target-discovery", "openbastiontargets.openbastion.com"
		for _, namespace := range []string{"shop", "billing"} {
			if !can(own, "list", type_, namespace) || can("openbastion", "list", type_, namespace) {
				t.Errorf("%s: read by %v, by the other services %v", namespace, can(own, "list", type_, namespace), can("openbastion", "list", type_, namespace))
			}
			for _, right := range [][2]string{{"get", type_}, {"watch", type_}, {"create", type_}, {"update", type_}, {"delete", type_}, {"list", "pods"}, {"get", "pods/log"},
				{"create", "pods/exec"}, {"list", "secrets"}, {"get", "secrets"}, {"list", "configmaps"}, {"list", "services"}, {"create", "serviceaccounts/token"}} {
				if can(own, right[0], right[1], namespace) {
					t.Errorf("it may %s %s in %s", right[0], right[1], namespace)
				}
			}
		}
		for _, namespace := range []string{"other", "default", "kube-system", helmNamespace} {
			for _, resource := range []string{type_, "pods", "secrets"} {
				if can(own, "list", resource, namespace) {
					t.Errorf("it may list %s in %s", resource, namespace)
				}
			}
		}
		if can(own, "list", "namespaces", "") {
			t.Error("it may list the namespaces")
		}
		// Kubernetes puts a token at this path in every pod that is not told otherwise.
		for _, component := range []string{"password-vault", "api-gateway", "ssh-proxy"} {
			if raw := l.kube(t, "get", "pods", "-l", "app.kubernetes.io/component="+component, "-o", "yaml"); strings.Contains(raw, "serviceAccountToken") {
				t.Errorf("%s holds a token of the cluster", component)
			}
		}
	})

	before := func() string {
		var lines []string
		for _, d := range read.Items {
			lines = append(lines, fmt.Sprintf("%+v", d))
		}
		slices.Sort(lines)
		return strings.Join(lines, "\n")
	}

	t.Run("a cluster that does not answer makes nothing disappear", func(t *testing.T) {
		reload()
		was := before()
		// Its way to the API is cut: for target-discovery, the cluster is down.
		policy := func(cidr string) {
			l.kube(t, "patch", "networkpolicy", "openbastion-target-discovery", "--type=json", "-p", `[{"op":"replace","path":"/spec/egress/2/to/0/ipBlock/cidr","value":"`+cidr+`"}]`)
		}
		policy("192.0.2.1/32")
		becomes("an outage to be told", func() bool {
			return about("shop").Problem == "unreadable" && about("billing").Problem == "unreadable"
		})
		if got := before(); got != was {
			t.Fatalf("after the outage:\n%s\nbefore:\n%s", got, was)
		}
		id, _, address, ticket := l.connect(t, j, "acc_shop")
		sh := openShell(t, address, ticket)
		fmt.Fprint(sh.stdin, "id\r")
		sh.waitFor("out:id")
		l.commandsOf(t, j, id, "id")
		policy(l.ip(10) + "/32")
		becomes("the cluster to be read again", func() bool { return about("shop").Problem == "" && about("billing").Problem == "" })

		// Its right is withdrawn in one namespace: the other is still read.
		binding := "openbastion-target-discovery-" + helmNamespace
		saved := admin("-n", "shop", "get", "rolebinding", binding, "-o", "json")
		admin("-n", "shop", "delete", "rolebinding", binding)
		becomes("a withdrawn right to be told", func() bool { return about("shop").Problem == "unreadable" })
		if got := before(); got != was || about("billing").Problem != "" {
			t.Fatalf("%+v\n%s\nbefore:\n%s", about("billing"), got, was)
		}
		if out, err := l.try(saved, l.kubectl, "create", "-f", "-"); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		becomes("the right to be back", func() bool { return about("shop").Problem == "" })
		if got := before(); got != was {
			t.Fatalf("after the outages:\n%s\nbefore:\n%s", got, was)
		}
	})

	t.Run("no other service, no other port, no other way", func(t *testing.T) {
		for account, target := range map[string]string{
			"acc_other_service": "web.shop.svc.cluster.local:22", "acc_other_port": "ssh.shop.svc.cluster.local:2022", "acc_by_address": opened + ":22",
			"acc_short_name": "ssh.shop.svc:22", "acc_vault": "password-vault." + helmNamespace + ".svc.cluster.local:8081", "acc_api": "kubernetes.default.svc.cluster.local:443",
		} {
			if status := l.onboard(t, j, account, target); status != http.StatusCreated {
				t.Fatalf("onboarding %s: %d", target, status)
			}
			if details := l.refusesTarget(t, j, account, target); !strings.Contains(details, "denied") {
				t.Errorf("%s: %s", target, details)
			}
		}
		// The network says the same as the proxy.
		l.probePod(t, helmNamespace, "as-ssh-proxy", object{"app.kubernetes.io/part-of": "openbastion", "app.kubernetes.io/component": "ssh-proxy"})
		l.probePod(t, helmNamespace, "as-discovery", object{"app.kubernetes.io/part-of": "openbastion", "app.kubernetes.io/component": "target-discovery"})
		address := func(name string) string {
			return admin("-n", "shop", "get", "pod", name, "-o", "jsonpath={.status.podIP}") + ":2022"
		}
		for _, c := range []struct {
			pod, to, name string
			want          bool
		}{
			{"as-ssh-proxy", address("ssh"), "the opened service", true}, {"as-ssh-proxy", address("web"), "another", false},
			{"as-ssh-proxy", l.ip(10) + ":10250", "the node", true}, // a target range, here: the lab's own network
			{"as-discovery", l.ip(10) + ":6443", "the API", true}, {"as-discovery", address("ssh"), "the opened service", false},
			{"as-discovery", l.ip(labTarget) + ":2022", "a target", false}, {"as-discovery", l.ip(labPostgres) + ":5432", "PostgreSQL", false},
			{"as-discovery", l.podIP(t, "password-vault") + ":8081", "the Vault", true}, {"as-discovery", l.podIP(t, "audit-service") + ":8082", "the Audit Service", false},
		} {
			if got := l.reaches(helmNamespace, c.pod, c.to); got != c.want {
				t.Errorf("%s reaches %s: %v, want %v", c.pod, c.name, got, c.want)
			}
		}
	})

	t.Run("a name that answers another address is not followed", func(t *testing.T) {
		// The team recreates its service, with the same name: only its address tells it from the one opened.
		admin("-n", "shop", "delete", "service", "ssh")
		l.apply(t, service("shop", "ssh", moved))
		waitUntil(t, time.Minute, "the refusal of the new address", func() bool { // the DNS of the cluster keeps an answer for a while
			id, _, address, ticket := l.connect(t, j, "acc_shop")
			defer l.tryShell(t, address, ticket).Close()
			time.Sleep(time.Second)
			return strings.Contains(l.refusal(t, id), "cluster_service_moved")
		})
	})

	t.Run("a declaration withdrawn leaves its account", func(t *testing.T) {
		admin("-n", "shop", "delete", "openbastiontarget", "ssh", "web")
		becomes("a withdrawal to be read", func() bool { return of("ssh").Status == "withdrawn" || of("ssh").Name == "" })
		if account, status := gatewayGetAccount(t, j.gateway, j.admin, "acc_shop"); status != http.StatusOK {
			t.Fatalf("the account followed its declaration: %d %v", status, account)
		}
		if of("machine").Status != "proposed" {
			t.Errorf("the others changed: %+v", of("machine"))
		}
		l.verifyChain(t)
	})

	if t.Failed() { // its logs are worth more than its withdrawal
		return
	}
	t.Run("the installation withdrawn leaves what teams declared", func(t *testing.T) {
		if out, err := l.try("", helmBinary(t), "uninstall", "openbastion", "-n", helmNamespace, "--wait", "--timeout", "3m"); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if got := admin("-n", "shop", "get", "openbastiontargets", "-o", "name"); strings.Count(got, "openbastiontarget.openbastion.com/") != len(ann)-2 {
			t.Errorf("left: %s", got)
		}
		if got := admin("-n", "shop", "get", "rolebindings", "-o", "name"); strings.Contains(got, "openbastion-target-discovery") {
			t.Errorf("a right is left behind: %s", got)
		}
	})
}
