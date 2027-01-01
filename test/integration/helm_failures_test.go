package integration_test

// ADR-0241 §5: every line of its table of failures, on a real cluster of three nodes with two instances of
// each service, and how long each lasts. The durations are printed; those of the guide are copied from here.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"

	"github.com/openbastion/openbastion/pkg/mtls"
)

const seaweedImage = "chrislusf/seaweedfs:4.59"

// startRedis and startStorage are the rest of what an operator brings, for the screens.
func (l *helmLab) startRedis(t *testing.T) {
	t.Helper()
	leaf := l.leaf(t, l.public, "redis", netIPs(l.ip(labRedis)), "redis.test")
	var args []string
	for _, registry := range []string{"SSH_TERMINAL", "SHADOW_ATTACH", "TAKEOVER_ATTACH", "SCREEN_ATTACH"} {
		name := strings.ReplaceAll(strings.ToLower(registry), "_", "-")
		args = append(args, "-e", registry+"_REDIS_PASSWORD="+l.secrets["openbastion-api-gateway"][registry+"_REDIS_PASSWORD"], "-e", registry+"_REDIS_NAMESPACE=openbastion:gateway:"+name)
	}
	l.run("redis", labRedis, append(args, "--entrypoint", "sh", redisImage, "/lab/redis.sh")...)
	l.write(t, "redis/tls.crt", leaf.CertPEM)
	l.write(t, "redis/tls.key", leaf.KeyPEM)
	l.write(t, "redis/clients.crt", l.ca.CertPEM())
	c := l.network + "-redis"
	l.docker(t, "cp", filepath.Join(l.dir, "redis"), c+":/lab")
	l.docker(t, "cp", filepath.Join(repoRoot(t), "deploy/docker-compose/redis-acl.sh"), c+":/lab/redis-acl.sh")
	l.docker(t, "cp", filepath.Join(repoRoot(t), "test/integration/testdata/helm/redis.sh"), c+":/lab/redis.sh")
	l.docker(t, "start", c)
}

func (l *helmLab) startStorage(t *testing.T) (settings object) {
	t.Helper()
	const bucket = "recordings"
	leaf := l.leaf(t, l.public, "storage", netIPs(l.ip(labStorage)), "storage.test")
	recorder := [2]string{l.secrets["openbastion-video-recorder"]["S3_ACCESS_KEY"], l.secrets["openbastion-video-recorder"]["S3_SECRET_KEY"]}
	provisioner := [2]string{randomHex(t, 32), randomHex(t, 32)}
	identity := func(name string, keys [2]string, actions ...string) object {
		for i := range actions {
			actions[i] = strings.ReplaceAll(actions[i], "%", bucket)
		}
		return object{"name": name, "credentials": []object{{"accessKey": keys[0], "secretKey": keys[1]}}, "actions": actions}
	}
	config, _ := json.Marshal(object{"identities": []object{
		identity("video-recorder", recorder, "Read:%", "Read:%/*", "Write:%/*", "List:%", "GetBucketObjectLockConfiguration:%", "GetObjectRetention:%/*"),
		identity("recording-provisioner", provisioner, "GetBucketObjectLockConfiguration:%", "PutBucketObjectLockConfiguration:%")}})
	// 50 volumes, not 0: that one counts the free space by 30 GB, and a small disk gives a single volume, which
	// SeaweedFS's own files may take before the recordings.
	l.run("storage", labStorage, "-e", "SEAWEEDFS_BUCKET="+bucket, "--entrypoint", "sh", seaweedImage, "/lab/start.sh", "server", "-dir=/data", "-volume.max=50", "-ip=127.0.0.1", "-ip.bind=127.0.0.1",
		"-s3", "-s3.ip.bind=0.0.0.0", "-s3.config=/lab/s3.json", "-s3.port=0", "-s3.port.https=8333", "-s3.cert.file=/lab/tls.crt", "-s3.key.file=/lab/tls.key")
	l.write(t, "storage/tls.crt", leaf.CertPEM)
	l.write(t, "storage/tls.key", leaf.KeyPEM)
	l.write(t, "storage/s3.json", config)
	c := l.network + "-storage"
	l.docker(t, "cp", filepath.Join(l.dir, "storage"), c+":/lab")
	l.docker(t, "cp", filepath.Join(repoRoot(t), "deploy/docker-compose/seaweedfs-start.sh"), c+":/lab/start.sh")
	l.docker(t, "start", c)
	waitUntil(t, 2*time.Minute, "the bucket", func() bool {
		out, _ := dockerRun("logs", c)
		return strings.Contains(out, "bucket "+bucket+" ready")
	})
	// The retention is the operator's to set, once, with an identity the Video Recorder has not.
	id := l.leaf(t, l.ca, mtls.RecordingProvisioner, nil, mtls.RecordingProvisioner)
	l.write(t, "provisioner/tls.crt", id.CertPEM)
	l.write(t, "provisioner/tls.key", id.KeyPEM)
	l.write(t, "provisioner/ca.crt", l.ca.CertPEM())
	l.write(t, "provisioner/s3.crt", l.public.CertPEM())
	endpoint := "https://" + l.ip(labStorage) + ":8333"
	l.run("provisioner", labStorage+1, "-e", "INTERNAL_TLS=required", "-e", "TLS_TRUST_DOMAIN="+helmTrustDomain, "-e", "TLS_CERT_FILE=/lab/tls.crt", "-e", "TLS_KEY_FILE=/lab/tls.key",
		"-e", "TLS_CA_FILE=/lab/ca.crt", "-e", "S3_CA_FILE=/lab/s3.crt", "-e", "S3_ENDPOINT="+endpoint, "-e", "S3_BUCKET="+bucket, "-e", "S3_RETENTION_DAYS=1",
		"-e", "S3_ACCESS_KEY="+provisioner[0], "-e", "S3_SECRET_KEY="+provisioner[1], "--entrypoint", "/usr/local/bin/recording-provisioner", l.image)
	l.docker(t, "cp", filepath.Join(l.dir, "provisioner"), l.network+"-provisioner:/lab")
	l.docker(t, "start", "-a", l.network+"-provisioner")
	return object{"S3_ENDPOINT": endpoint, "S3_BUCKET": bucket, "S3_RETENTION_DAYS": 1}
}

// withScreens starts what screens need, and gives the values for them and the onboarding of acc_screen.
func (l *helmLab) withScreens(t *testing.T) (values object, onboard func(*helmJourney)) {
	t.Helper()
	target := newFakeRFBTarget(t, "vnc-target.test", "the-vault-secret-of-the-target", fakeRFBBehavior{listen: "0.0.0.0:0"})
	l.startRedis(t)
	storage := l.startStorage(t)
	files := func(name string, data object) object {
		return object{"apiVersion": "v1", "kind": "ConfigMap", "metadata": object{"name": name, "namespace": helmNamespace}, "data": data}
	}
	l.apply(t, files("storage", object{"S3_CA_FILE": string(l.public.CertPEM())}), files("target-roots", object{"TARGET_TLS_ROOTS_FILE": string(target.certPEM)}))
	return object{
		"redis":   object{"address": l.ip(labRedis) + ":6379", "caConfigMap": "operator-ca"},
		"proxies": object{"screen": object{"enabled": true}},
		"services": object{"rdp-vnc-proxy": object{"configMap": "target-roots", "files": []string{"TARGET_TLS_ROOTS_FILE"}},
			"video-recorder": object{"configMap": "storage", "files": []string{"S3_CA_FILE"}, "settings": storage, "optionalSecretKeys": []string{"VIDEO_RECORDER_KMS_KEY_HEX"}}},
	}, func(j *helmJourney) {
		screens := screenAPI{t: t, url: j.gateway}
		if status, body := screens.call(j.admin, http.MethodPost, "/vault/accounts", object{"id": "acc_screen", "name": "acc_screen", "username": "operator", "targetHost": fmt.Sprintf("%s:%s", l.ip(1), target.address[strings.LastIndex(target.address, ":")+1:]),
			"protocol": "vnc", "rotationPolicy": "manual", "initialSecret": []byte("the-vault-secret-of-the-target")}); status != http.StatusCreated {
			t.Fatalf("onboarding the screen: %d %s", status, body)
		}
		if status, body := screens.call(j.admin, http.MethodPut, "/vault/accounts/acc_screen/tls-pin", object{"tlsCertificateSha256": target.pin().fingerprint, "targetDomain": target.pin().domain}); status != http.StatusOK {
			t.Fatalf("pinning: %d %s", status, body)
		}
	}
}

// request is one call that may fail: 0 when nothing answered.
func (l *helmLab) request(j *helmJourney, token, method, path string, body any) (int, string) {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req, err := http.NewRequest(method, j.gateway+path, bytes.NewReader(raw))
	if err != nil {
		return 0, err.Error()
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 5 * time.Second, Transport: http.DefaultClient.Transport}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(answer)
}

// newSession asks for a session and its connection: it goes through the Gateway, Authentication, the
// Broker, Authorization, the Vault, the proxy and the Audit Service.
func (l *helmLab) newSession(j *helmJourney) (id string, err error) {
	if id, err = l.sessionOn(j, "acc_ssh"); err != nil {
		return "", err
	}
	if status, body := l.request(j, j.operator, http.MethodPost, "/sessions/"+id+"/connect", nil); status != http.StatusOK {
		return id, fmt.Errorf("connect: %d %.120s", status, body)
	}
	return id, nil
}

func (l *helmLab) sessionOn(j *helmJourney, account string) (id string, err error) {
	status, body := l.request(j, j.operator, http.MethodPost, "/sessions", object{"targetAccountId": account, "protocol": "ssh", "justification": "bench", "durationMinutes": 60})
	if status != http.StatusCreated {
		return "", fmt.Errorf("create: %d %.120s", status, body)
	}
	var session struct{ ID string }
	err = json.Unmarshal([]byte(body), &session)
	return session.ID, err
}

// prober opens sessions one after the other, and remembers when one opened.
type prober struct {
	mu       sync.Mutex
	opened   []time.Time
	failures []string
	stop     chan struct{}
	done     chan struct{}
}

func (l *helmLab) probe(j *helmJourney) *prober {
	return probeWith(func() error { _, err := l.newSession(j); return err })
}

func probeWith(open func() error) *prober {
	p := &prober{stop: make(chan struct{}), done: make(chan struct{}), opened: []time.Time{time.Now()}}
	go func() {
		defer close(p.done)
		for {
			err := open()
			p.mu.Lock()
			if err == nil {
				p.opened = append(p.opened, time.Now())
			} else {
				p.failures = append(p.failures, err.Error())
			}
			p.mu.Unlock()
			select {
			case <-p.stop:
				return
			case <-time.After(150 * time.Millisecond):
			}
		}
	}()
	return p
}

// steady waits until n sessions in a row have opened, stops, and gives the longest time without one.
func (p *prober) steady(t *testing.T, n int, limit time.Duration) (longest time.Duration, failures []string) {
	t.Helper()
	failed, since := -1, 0
	waitUntil(t, limit, fmt.Sprintf("%d sessions in a row", n), func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		if len(p.failures) != failed {
			failed, since = len(p.failures), len(p.opened)
		}
		return len(p.opened)-since >= n
	})
	close(p.stop)
	<-p.done
	for i := 1; i < len(p.opened); i++ {
		longest = max(longest, p.opened[i].Sub(p.opened[i-1]))
	}
	return longest.Round(100 * time.Millisecond), p.failures
}

// crash kills a service's process on a node, as a fault would: no signal it can answer.
func (l *helmLab) crash(t *testing.T, node, service string) {
	t.Helper()
	l.docker(t, "exec", l.network+"-"+node, "killall", "-9", service)
}

func (l *helmLab) nodeNamed(t *testing.T, pod string) string {
	t.Helper()
	return l.kube(t, "get", "pod", pod, "-o", "jsonpath={.spec.nodeName}")
}

func (s *shell) answers(command string) error { return s.answersWithin(command, 5*time.Second) }

func (s *shell) answersWithin(command string, limit time.Duration) error {
	if _, err := fmt.Fprint(s.stdin, command+"\r"); err != nil {
		return err
	}
	for deadline := time.Now().Add(limit); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if strings.Contains(s.output(), "out:"+command) {
			return nil
		}
		select {
		case <-s.closed:
			return errors.New("the shell is closed")
		default:
		}
	}
	return errors.New("no answer")
}

func TestHelm_EveryFailureOfTheTableOnThreeNodes(t *testing.T) {
	l := startHelmLab(t, 3)
	// k3s has one DNS pod: with the node that has it, every name is lost. The guide asks for two.
	l.kube(t, "-n", "kube-system", "scale", "deployment/coredns", "--replicas=2")
	several, onboardScreen := l.withScreens(t)
	several["features"], several["proxies"].(object)["drainSeconds"] = object{"webTerminal": true, "webSFTP": true, "shadow": true}, 20
	l.install(t, "install", l.values(2, several))
	j := l.begin(t)
	report := func(what string, d time.Duration, failures []string) {
		kinds := map[string]int{}
		for _, f := range failures {
			kinds[regexp.MustCompile(`Post ".*?": |: dial tcp .*?: connect`).ReplaceAllString(strings.TrimSpace(f), "")]++
		}
		t.Logf("MEASURED | %s | %s | %d refusals %v", what, d.Round(100*time.Millisecond), len(failures), kinds)
	}

	t.Run("two instances of each service, on two nodes", func(t *testing.T) {
		nodes := map[string][]string{}
		for _, line := range strings.Split(l.kube(t, "get", "pods", "-o", `jsonpath={range .items[*]}{.metadata.labels.app\.kubernetes\.io/component} {.spec.nodeName}{"\n"}{end}`), "\n") {
			if f := strings.Fields(line); len(f) == 2 {
				nodes[f[0]] = append(nodes[f[0]], f[1])
			}
		}
		for service, on := range nodes {
			slices.Sort(on)
			if want := []string{"node-1", "node-2"}; service != "audit-service" && !slices.Equal(on, want) {
				t.Errorf("%s is on %v, want %v", service, on, want)
			}
		}
		if len(nodes) != 11 {
			t.Errorf("%d services, want 11: %v", len(nodes), nodes)
		}
	})

	// A session on each SSH proxy, to see which ones a failure cuts.
	onEach := func(t *testing.T) (shells map[string]*shell, ids map[string]string) {
		t.Helper()
		shells, ids = map[string]*shell{}, map[string]string{}
		for range 24 {
			id, instance, sh := l.open(t, j)
			if shells[instance] == nil {
				shells[instance], ids[instance] = sh, id
			}
			if len(shells) == 2 {
				return shells, ids
			}
		}
		t.Fatalf("24 sessions, all through %v", ids)
		return nil, nil
	}

	screens := screenAPI{t: t, url: j.gateway}
	onboardScreen(j)
	screen := func(t *testing.T) (id string) {
		t.Helper()
		api := screens.in(t)
		status, body := api.call(j.operator, http.MethodPost, "/sessions", object{"targetAccountId": "acc_screen", "protocol": "vnc", "justification": "bench", "durationMinutes": 10})
		if status != http.StatusCreated {
			t.Fatalf("screen session: %d %s", status, body)
		}
		id = jsonField(t, body, "id")
		conn := dialScreen(t, j.gateway, api.connect(j.operator, id))
		defer conn.CloseNow()
		if hello := readScreen(t, conn); hello.helloSession != id {
			t.Fatalf("first message: %+v", hello)
		}
		if len(readFrame(t, conn).png) == 0 {
			t.Fatal("an empty frame")
		}
		if status, body := api.call(j.operator, http.MethodDelete, "/sessions/"+id, nil); status/100 != 2 {
			t.Fatalf("terminate: %d %s", status, body)
		}
		return id
	}

	t.Run("an SSH session and a screen, end to end", func(t *testing.T) {
		id, _, sh := l.open(t, j)
		if err := sh.answers("whoami"); err != nil {
			t.Fatal(err)
		}
		l.commandsOf(t, j, id, "whoami")
		for range 6 { // each step of an opening, on either Gateway (rule 16)
			id = screen(t)
		}
		waitUntil(t, 20*time.Second, "the video to be readable", func() bool {
			status, _ := l.request(j, j.auditor, http.MethodGet, "/sessions/"+id+"/recording/video/segments/1", nil)
			return status == http.StatusOK
		})
	})

	for _, service := range []string{"api-gateway", "authentication", "authorization", "session-broker", "password-vault", "command-recorder"} {
		t.Run("a crash of "+service, func(t *testing.T) {
			p := l.probe(j)
			time.Sleep(time.Second)
			l.crash(t, "node-1", service)
			longest, failures := p.steady(t, 25, time.Minute)
			report("crash of one "+service, longest, failures)
			if longest > 15*time.Second {
				t.Errorf("no session opened for %s", longest)
			}
		})
	}

	t.Run("a crash of an SSH proxy cuts its sessions and no other", func(t *testing.T) {
		shells, ids := onEach(t)
		p := l.probe(j)
		start := time.Now()
		l.crash(t, l.nodeNamed(t, "ssh-proxy-0"), "ssh-proxy")
		shells["ssh-proxy-0"].waitClosed()
		if err := shells["ssh-proxy-1"].answers("still-here"); err != nil {
			t.Errorf("the session of the other proxy: %v", err)
		}
		waitUntil(t, time.Minute, "a termination of the family", func() bool {
			status, _ := l.request(j, j.operator, http.MethodDelete, "/sessions/"+ids["ssh-proxy-1"], nil)
			return status/100 == 2
		})
		back := time.Since(start)
		// The Broker gives sessions to the restarted proxy before the cluster opens its address again. That of
		// the dead one may still lead there for an instant, then close: it has answered once it does without a gap.
		address := net.JoinHostPort(l.nodeOf(t, "ssh-proxy-0"), "30022")
		waitUntil(t, time.Minute, "the restarted proxy to be ready", func() bool {
			return l.kube(t, "get", "pod", "ssh-proxy-0", "-o", "jsonpath={.status.containerStatuses[0].restartCount} {.status.containerStatuses[0].ready}") == "1 true"
		})
		var since time.Time
		waitUntil(t, time.Minute, "the address of the restarted proxy", func() bool {
			conn, err := net.DialTimeout("tcp", address, time.Second)
			if err != nil {
				since = time.Time{}
				return false
			}
			conn.Close()
			if since.IsZero() {
				since = time.Now()
			}
			return time.Since(since) > 3*time.Second
		})
		report("crash of one ssh-proxy: its address answers again", since.Sub(start), nil)
		shells["ssh-proxy-1"].waitClosed()
		longest, failures := p.steady(t, 25, time.Minute)
		report("crash of one ssh-proxy: a termination of the family", back, nil)
		report("crash of one ssh-proxy: no new session", longest, failures)
	})

	t.Run("a crash of the Audit Service", func(t *testing.T) {
		_, _, atRest := l.open(t, j)
		id, _, typing := l.open(t, j)
		p := l.probe(j)
		time.Sleep(time.Second)
		l.crash(t, l.nodeNamed(t, "audit-service-0"), "audit-service")
		typed := time.Now()
		if err := typing.answersWithin("typed-during-the-crash", 35*time.Second); err != nil { // ADR-0245
			t.Errorf("the command typed meanwhile: %v", err)
		}
		report("crash of the audit-service: a command typed meanwhile runs", time.Since(typed), nil)
		l.commandsOf(t, j, id, "typed-during-the-crash")
		longest, failures := p.steady(t, 25, 2*time.Minute)
		report("crash of the audit-service", longest, failures)
		if len(failures) == 0 {
			t.Error("sessions opened without the Audit Service")
		}
		if err := atRest.answers("after-its-return"); err != nil {
			t.Errorf("the session at rest: %v", err)
		}
		l.verifyChain(t)
	})

	for name, container := range map[string]string{"PostgreSQL": "postgres", "Redis": "redis", "the object store": "storage"} {
		t.Run(name+" stops and comes back", func(t *testing.T) {
			_, sshErr := l.newSession(j)
			if sshErr != nil {
				t.Fatal(sshErr)
			}
			l.docker(t, "stop", "-t", "2", l.network+"-"+container)
			_, err := l.newSession(j)
			if refused := err != nil; refused != (container == "postgres") {
				t.Errorf("an SSH session without %s: %v", name, err)
			}
			if opened := l.tryScreen(j); opened == nil {
				t.Errorf("a screen opens without %s", name)
			} else {
				t.Logf("a screen without %s: %v", name, opened)
			}
			start := time.Now()
			l.docker(t, "start", l.network+"-"+container)
			waitUntil(t, 2*time.Minute, "a session and a screen", func() bool {
				_, err := l.newSession(j)
				return err == nil && l.tryScreen(j) == nil
			})
			report(name+" is back: a session and a screen", time.Since(start), nil)
		})
	}

	t.Run("an update lets the open sessions go on", func(t *testing.T) {
		// upgrade returns once the first proxy is leaving, and waits for its session.
		leaving := func() bool {
			return l.kube(t, "get", "pod", "ssh-proxy-1", "--ignore-not-found", "-o", "jsonpath={.metadata.deletionTimestamp}") != ""
		}
		upgrade := func(more ...object) chan error {
			done := make(chan error, 1)
			go func() {
				out, err := l.helm(t, "upgrade", l.values(2, append([]object{several, {"proxies": object{"drainSeconds": 45}}}, more...)...))
				if err != nil {
					err = fmt.Errorf("%w: %s", err, out)
				}
				done <- err
			}()
			waitUntil(t, time.Minute, "ssh-proxy-1 to be leaving", leaving)
			return done
		}

		// The proxies alone: whoever is working goes on working.
		shells, _ := onEach(t)
		done := upgrade()
		time.Sleep(12 * time.Second) // well into the drain: a proxy that does not wait has left by now
		for instance, sh := range shells {
			if err := sh.answers("during-the-update"); err != nil {
				t.Errorf("the session of %s: %v", instance, err)
			}
		}
		if !leaving() {
			t.Error("ssh-proxy-1 is no longer leaving: this proves nothing")
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}

		// Every service. The Audit Service is alone: a command typed before each node reaches it again waits
		// for it (ADR-0245). One session types each second, and one that rests goes on.
		var typing []*shell
		for range 12 {
			_, _, sh := l.open(t, j)
			typing = append(typing, sh)
		}
		shells, _ = onEach(t)
		// Transfers too (ADR-0246): each client puts small files one after the other, until the update is past.
		files := t.TempDir()
		_, port, _ := net.SplitHostPort(startTransferTargetOn(t, "0.0.0.0:0", "root", "the-secret-of-the-files"))
		if got := gatewayOnboardAccount(t, j.gateway, j.admin, "acc_files", "acc_files", "root", net.JoinHostPort(l.ip(1), port), "the-secret-of-the-files"); got != http.StatusCreated {
			t.Fatalf("onboarding the files: %d", got)
		}
		const clients = 4
		var past atomic.Bool
		var transfers sync.WaitGroup
		slowest, moved := make([]time.Duration, clients), make([]int, clients)
		var putters []*sftp.Client
		for range clients {
			_, _, address, ticket := l.connect(t, j, "acc_files")
			putters = append(putters, openTransfer(t, address, ticket, "").sftp(t))
		}
		// And the file explorer of the portal (ADR-0247). Its connection goes through a Gateway, which is
		// replaced as well: it is then opened again, and nothing but the Gateways may ask for it.
		remote := t.TempDir()
		_, port, _ = net.SplitHostPort(startTransferTargetOn(t, "0.0.0.0:0", "root", "the-secret-of-the-portal", remote))
		if got := gatewayOnboardAccount(t, j.gateway, j.admin, "acc_portal_files", "acc_portal_files", "root", net.JoinHostPort(l.ip(1), port), "the-secret-of-the-portal"); got != http.StatusCreated {
			t.Fatalf("onboarding the portal's files: %d", got)
		}
		if status, raw := l.request(j, j.admin, http.MethodPut, "/vault/accounts/acc_portal_files/browser-sftp-policy",
			object{"browserSftpPolicy": object{"uploadEnabled": true, "downloadEnabled": true}}); status/100 != 2 {
			t.Fatalf("the policy of the portal's files: %d %s", status, raw)
		}
		explore := func() (*portalFiles, error) {
			id, err := l.sessionOn(j, "acc_portal_files")
			if err != nil {
				return nil, err
			}
			return openPortalFiles(j.gateway, j.operator, id)
		}
		explorers, explored, opened := make([]*portalFiles, 3), make([]int, 3), make([][]string, 3)
		for i := range explorers {
			var err error
			if explorers[i], err = explore(); err != nil {
				t.Fatal(err)
			}
			opened[i] = []string{explorers[i].session}
		}
		p := l.probe(j)
		start := time.Now()
		for i, f := range explorers {
			transfers.Go(func() {
				for ; !past.Load(); explored[i]++ {
					name := fmt.Sprintf("%d-%d", i, explored[i])
					err := f.put(name, name)
					if got, _ := os.ReadFile(filepath.Join(remote, name)); err == nil && string(got) != name {
						t.Errorf("explorer %d said that file %d was sent: the target has %q", i, explored[i], got)
					}
					for err != nil {
						if time.Since(start) > 3*time.Minute {
							t.Errorf("explorer %d, file %d: %v", i, explored[i], err)
							return
						}
						t.Logf("explorer %d, %s after the start: %v (%v)", i, time.Since(start).Round(100*time.Millisecond), err, f.ends.why.Load())
						time.Sleep(500 * time.Millisecond)
						var again *portalFiles
						if again, err = explore(); err == nil {
							f, opened[i] = again, append(opened[i], again.session)
						}
					}
				}
				_ = f.ws.CloseNow()
			})
		}
		for i, client := range putters {
			transfers.Go(func() {
				for ; !past.Load(); moved[i]++ {
					path := filepath.Join(files, fmt.Sprintf("%d-%d", i, moved[i]))
					begun := time.Now()
					f, err := client.Create(path)
					if err == nil {
						_, err = io.WriteString(f, path)
						err = errors.Join(err, f.Close())
					}
					if got, _ := os.ReadFile(path); err != nil || string(got) != path {
						t.Errorf("transfer %d, file %d, %s after the start: %v, %q", i, moved[i], time.Since(start), err, got)
						return
					}
					slowest[i] = max(slowest[i], time.Since(begun).Round(100*time.Millisecond))
				}
			})
		}
		done = upgrade(object{"gateway": object{"service": object{"annotations": object{"x": "y"}}}, "nodeSelector": object{"kubernetes.io/os": "linux"}})
		took := make([]time.Duration, len(typing))
		var answered sync.WaitGroup
		for i, sh := range typing {
			answered.Go(func() {
				time.Sleep(time.Duration(i) * time.Second)
				typed := time.Now()
				if err := sh.answersWithin("typed-during-the-update", 35*time.Second); err != nil {
					t.Errorf("the session that typed %d s after the start: %v", i, err)
				}
				took[i] = time.Since(typed).Round(100 * time.Millisecond)
			})
		}
		l.kube(t, "rollout", "status", "statefulset/audit-service", "--timeout=60s")
		answered.Wait()
		t.Logf("each second, a command waited %v", took)
		report("an update of every service: the longest wait of a command", slices.Max(took), nil)
		time.Sleep(5 * time.Second)
		past.Store(true)
		transfers.Wait()
		t.Logf("%v files were put, the slowest of each client in %v", moved, slowest)
		report("an update of every service: the longest wait of a transfer", slices.Max(slowest), nil)
		t.Logf("%v files were sent by the explorers, over sessions %v", explored, opened)
		for i, sessions := range opened {
			if explored[i] < 10 || len(sessions) > 1+2 {
				t.Errorf("explorer %d sent %d files over %d sessions: two Gateways were replaced", i, explored[i], len(sessions))
			}
			// The proxy settles what a cut left once the session is over: one start, one end.
			var last string
			waitUntil(t, time.Minute, "one end for each start of explorer "+fmt.Sprint(i), func() bool {
				last = l.sql(t, "audit_service", `SELECT count(*) FROM (SELECT details::jsonb ->> 'transfer_id' FROM audit_events WHERE action LIKE 'session.sftp_transfer%'
					AND resource_id IN ('`+strings.Join(sessions, "','")+`') GROUP BY 1
					HAVING count(*) FILTER (WHERE action = 'session.sftp_transfer_started') <> 1 OR count(*) <> 2) t`)
				return strings.TrimSpace(last) == "0"
			})
		}
		for instance, sh := range shells {
			select {
			case <-sh.closed:
				t.Errorf("the session of %s, at rest, is closed", instance)
			default:
			}
		}
		if !leaving() {
			t.Error("ssh-proxy-1 is no longer leaving: this proves nothing")
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		report("an update of every service, 45 s of drain", time.Since(start), nil)
		longest, failures := p.steady(t, 25, 2*time.Minute)
		report("an update of every service: no new session", longest, failures)
		l.verifyChain(t)
	})

	t.Run("a node is lost, until a person says it is stopped", func(t *testing.T) {
		shells, ids := onEach(t)
		node := l.nodeNamed(t, "audit-service-0")
		lost, kept := "ssh-proxy-0", "ssh-proxy-1"
		if l.nodeNamed(t, lost) != node {
			lost, kept = kept, lost
		}
		start := time.Now()
		l.docker(t, "kill", l.network+"-"+node)
		// The cluster notices, and what has two instances answers again: a token checked, a list read.
		waitUntil(t, 3*time.Minute, "ten answers in a row", func() bool {
			for range 10 {
				if status, _ := l.request(j, j.operator, http.MethodGet, "/me/sessions", nil); status != http.StatusOK {
					return false
				}
			}
			return true
		})
		report("a lost node: what has two instances answers again", time.Since(start), nil)
		// Fail-closed, and for as long as nobody has decided.
		for range 6 {
			if _, err := l.newSession(j); err == nil {
				t.Fatal("a session opens without the Audit Service")
			}
			if status, _ := l.request(j, j.operator, http.MethodDelete, "/sessions/"+ids[kept], nil); status/100 == 2 {
				t.Fatal("a termination is confirmed while a proxy of the family is silent (ADR-0018)")
			}
			time.Sleep(5 * time.Second)
		}
		for _, pod := range []string{lost, "audit-service-0"} {
			if now := l.nodeNamed(t, pod); now != node {
				t.Fatalf("%s started again on %s: nobody said %s was stopped", pod, now, node)
			}
		}
		// The decision, as the guide writes it.
		decided := time.Now()
		l.kube(t, "taint", "node", node, "node.kubernetes.io/out-of-service=nodeshutdown:NoExecute")
		p := l.probe(j)
		longest, failures := p.steady(t, 25, 4*time.Minute)
		_ = longest
		report("the node is marked out of service: sessions open", p.opened[1].Sub(decided), failures)
		// The session of the other node, at rest all this time, goes on: nothing was typed that the Audit
		// Service could not confirm, which would have cut it.
		if err := shells[kept].answers("on-the-other-node"); err != nil {
			t.Errorf("the session of the other node: %v", err)
		}
		l.commandsOf(t, j, ids[kept], "on-the-other-node")
		waitUntil(t, time.Minute, "the termination", func() bool {
			status, _ := l.request(j, j.operator, http.MethodDelete, "/sessions/"+ids[kept], nil)
			return status/100 == 2
		})
		l.verifyChain(t)

		// Its return.
		l.docker(t, "start", l.network+"-"+node)
		waitUntil(t, 2*time.Minute, "the node to be back", func() bool {
			out, _ := l.try("", l.kubectl, "get", "node", node, "--no-headers")
			return strings.Contains(out, " Ready ")
		})
		l.kube(t, "taint", "node", node, "node.kubernetes.io/out-of-service-")
		if _, err := l.newSession(j); err != nil {
			t.Errorf("after the return: %v", err)
		}
	})

	t.Run("a node is emptied for its maintenance", func(t *testing.T) {
		node := l.nodeNamed(t, "audit-service-0")
		p := l.probe(j)
		start := time.Now()
		l.kube(t, "drain", node, "--ignore-daemonsets", "--delete-emptydir-data", "--force", "--timeout=3m")
		longest, failures := p.steady(t, 25, 3*time.Minute)
		report("a node is emptied", time.Since(start), nil)
		report("a node is emptied: no new session", longest, failures)
		if now := l.nodeNamed(t, "audit-service-0"); now == node {
			t.Errorf("the Audit Service is still on %s", node)
		}
		l.verifyChain(t)
	})
}

// tryScreen opens a screen up to its first image, or says what stopped it.
func (l *helmLab) tryScreen(j *helmJourney) error {
	status, body := l.request(j, j.operator, http.MethodPost, "/sessions", object{"targetAccountId": "acc_screen", "protocol": "vnc", "justification": "bench", "durationMinutes": 10})
	if status != http.StatusCreated {
		return fmt.Errorf("create: %d %.120s", status, body)
	}
	var session struct{ ID string }
	if err := json.Unmarshal([]byte(body), &session); err != nil {
		return err
	}
	defer l.request(j, j.operator, http.MethodDelete, "/sessions/"+session.ID, nil)
	return firstImage(j.gateway, j.operator, session.ID)
}

// firstImage takes the steps of screenAPI.connect and dialScreen, each of which may fail.
func firstImage(gateway, token, id string) error {
	post := func(path, body, cookie string) (*http.Response, string, error) {
		req, err := http.NewRequest(http.MethodPost, gateway+"/sessions/"+id+path, strings.NewReader(body))
		if err != nil {
			return nil, "", err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Cookie", cookie)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, "", err
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			return nil, "", fmt.Errorf("%s: %d %.120s", path, resp.StatusCode, raw)
		}
		return resp, string(raw), nil
	}
	resp, body, err := post("/connect", "", "")
	if err != nil {
		return err
	}
	var opening struct{ Attach, AttachID, Ticket string }
	if err := json.Unmarshal([]byte(body), &opening); err != nil {
		return err
	}
	attach := screenAttachment{path: opening.Attach}
	for _, c := range resp.Cookies() {
		attach.cookie = c.Value
	}
	if _, body, err = post("/attach-ticket", `{"attachId":"`+opening.AttachID+`"}`, "ob_session_attach="+attach.cookie); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(body), &opening); err != nil {
		return err
	}
	attach.ticket = opening.Ticket
	conn, err := tryDialScreen(gateway, attach)
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for {
		_, data, err := conn.Read(ctx)
		switch {
		case err != nil:
			return err
		case len(data) > 36 && data[1] == 3:
			return fmt.Errorf("the screen ended: %s", data[36:])
		case len(data) > 32 && data[1] == 1:
			return nil
		}
	}
}

func netIPs(addresses ...string) (ips []net.IP) {
	for _, a := range addresses {
		ips = append(ips, net.ParseIP(a))
	}
	return ips
}
