package interfaces

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
)

// A real host (ADR-0251 a): the real journal, sshd and sudo, real intruders on it, the agent installed as
// the documentation says, and the real port of the agents. It adds accounts to this host and erases its
// journal: scripts/ci/test-security-agent.sh runs it, on a machine that is thrown away.
func TestRealHost(t *testing.T) {
	pkg := os.Getenv("OPENBASTION_SECURITY_AGENT_PACKAGE")
	if pkg == "" {
		t.Skip("OPENBASTION_SECURITY_AGENT_PACKAGE, the directory of its package, is not set: this test changes this host")
	}
	const (
		service, dir, state = "openbastion-security-agent", "/etc/openbastion-security-agent", "/var/lib/openbastion-security-agent"
		secret              = "Hunter2correcthorse" // typed where it should not be
	)
	work, err := os.MkdirTemp("/var/tmp", "real-host-")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(work, 0o755); err != nil {
		t.Fatal(err)
	}
	// sh runs a script as root, in work; what it says is an error's text only.
	try := func(script string) (string, error) {
		cmd := exec.Command("bash", "-euc", `as() { setpriv --reuid "$1" --regid "$1" --init-groups "${@:2}"; } # without a line of sudo or su
`+script)
		cmd.Dir, cmd.Env = work, append(os.Environ(), "LC_ALL=C", "W="+work, "PKG="+pkg, "SECRET="+secret)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	sh := func(script string) string {
		t.Helper()
		out, err := try(script)
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return out
	}
	t.Cleanup(func() {
		if t.Failed() {
			out, _ := try("journalctl --no-pager -n 80 -t " + service + " -t sshd -t sudo | grep -v 203.0.113")
			t.Logf("the journal:\n%s", out)
		}
		_, _ = try(`"$PKG/install.sh" --purge; kill $(cat sshd.pid own/sshd.pid); for u in alice bob; do userdel -r $u; done; rm -f /etc/sudoers.d/openbastion-real-host /run/systemd/system/real-host-flood.service; rm -rf "$W"`)
	})

	b := newBench(t)
	w := b.call(t, "POST", "/host-telemetry/v1/hosts", map[string]any{"name": "web-1", "addresses": []string{"web-1.example"}, "actorId": "u1", "actorRoles": []string{"hosts"}})
	var declared map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &declared); err != nil || w.Code != http.StatusCreated {
		t.Fatalf("%d %s %v", w.Code, w.Body, err)
	}
	enrollment := strings.ReplaceAll(w.Body.String(), "hosts.example:8444", b.address)
	if err := os.WriteFile(filepath.Join(work, "enrollment"), []byte(enrollment), 0o644); err != nil {
		t.Fatal(err)
	}
	type event struct {
		Kind, At, Until, Account, Target, Method, Address, Program, Reason, ClaimedSession, Key, Watch string
		Port, Count                                                                                    int
		Refused                                                                                        bool
		UID                                                                                            *int64
		File                                                                                           struct{ Path, State, Owner, Mode, SHA256, ModifiedAt string }
	}
	var everything string // as the API gives it
	read := func(kind string) []event {
		t.Helper()
		var out []event
		for cursor := ""; ; {
			w := b.call(t, "POST", "/host-telemetry/v1/events/search", map[string]any{"host": "web-1", "kind": kind, "cursor": cursor, "actorId": "u1", "actorRoles": []string{"hosts"}})
			var page struct {
				Items      []event `json:"items"`
				NextCursor string  `json:"nextCursor"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || w.Code != http.StatusOK {
				t.Fatalf("%d %s %v", w.Code, w.Body, err)
			}
			everything += w.Body.String()
			out = append(out, page.Items...)
			if cursor = page.NextCursor; cursor == "" {
				slices.Reverse(out) // the oldest first
				return out
			}
		}
	}
	// until waits for the events of a kind to be as is says, and gives them.
	until := func(what, kind string, within time.Duration, is func([]event) bool) []event {
		t.Helper()
		for end := time.Now().Add(within); ; time.Sleep(200 * time.Millisecond) {
			got := read(kind)
			if is(got) {
				return got
			}
			if time.Now().After(end) {
				t.Fatalf("%s: %+v", what, got)
			}
		}
	}
	atLeast := func(n int) func([]event) bool { return func(e []event) bool { return len(e) >= n } }

	// The accounts, a server of their own port so that the one of this host keeps its settings, and the agent.
	sh(`
for u in alice bob; do useradd -m -s /bin/bash $u; echo "$u:real-password" | chpasswd; done
echo 'alice ALL=(ALL) NOPASSWD: /usr/bin/id, /usr/bin/true' > /etc/sudoers.d/openbastion-real-host; chmod 0440 /etc/sudoers.d/openbastion-real-host
for k in host ca key user-host; do ssh-keygen -q -t ed25519 -N '' -f $k; done
cp key alone # ssh offers the certificate it finds beside a key
ssh-keygen -q -s ca -I session_0123456789abcdef -n alice -V +1h key.pub
install -d -m 0700 -o alice -g alice ~alice/.ssh own; install -m 0600 -o alice -g alice key.pub ~alice/.ssh/authorized_keys
printf 'Port 2200\nListenAddress 127.0.0.1\nHostKey %s/host\nUsePAM yes\nPasswordAuthentication yes\nTrustedUserCAKeys %s/ca.pub\nPidFile %s/sshd.pid\nMaxStartups 100\n' "$W" "$W" "$W" > sshd.conf
install -d -m 0755 /run/sshd; /usr/sbin/sshd -f "$W/sshd.conf"
printf '#!/bin/sh\necho "$ANSWER"\n' > ask; chmod 0755 ask
cat > login <<'L'
#!/bin/bash
# login <password or key> <name> [options]: whether it succeeds is the journal's business
how=$1 name=$2; shift 2
SSH_ASKPASS=$W/ask SSH_ASKPASS_REQUIRE=force timeout 20 ssh -p "${PORT:-2200}" -F none -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -o IdentitiesOnly=yes \
	-o NumberOfPasswordPrompts=1 -o PreferredAuthentications=$how "$@" -l "$name" 127.0.0.1 true </dev/null >/dev/null 2>&1 || true
L
chmod 0755 login`)
	t.Log(sh(`"$PKG/install.sh"`))
	t.Log(sh("sudo -u " + service + " /usr/local/bin/" + service + ` enroll < enrollment`))
	sh("systemctl start " + service)
	until("the agent starts", hostevents.KindStarted, 15*time.Second, atLeast(1))

	// What really happens on it.
	sh(`
export W
ANSWER=real-password ./login password alice
./login publickey alice -i "$W/alone"
./login publickey alice -i "$W/key" -o CertificateFile="$W/key-cert.pub"
ANSWER=wrong ./login password bob
ANSWER=wrong ./login password "$SECRET"
ANSWER=wrong ./login password "bob from 10.0.0.1 port 22 ssh2"
cd /tmp
as alice sudo -n /usr/bin/id --password="$SECRET" >/dev/null 2>&1 || true
as alice sudo -n -u bob /usr/bin/true
mkdir -p "/var/tmp/x ; USER=bob ; COMMAND=/usr/bin/true"; cd "/var/tmp/x ; USER=bob ; COMMAND=/usr/bin/true"; as alice sudo -n /usr/bin/true; rmdir "$PWD"`)
	logins := until("three logins", hostevents.KindLogin, 15*time.Second, atLeast(3))
	for i, want := range []event{{Method: "password"}, {Method: "publickey"}, {Method: "publickey", ClaimedSession: "session_0123456789abcdef"}} {
		if got := logins[i]; len(logins) != 3 || got.Account != "alice" || got.Address != "127.0.0.1" || got.Port == 0 || got.Method != want.Method || got.ClaimedSession != want.ClaimedSession || (got.Key != "") != (want.Method == "publickey") {
			t.Errorf("login %d: %+v, want %+v", i, got, want)
		}
	}
	of := func(e []event, refused bool) []event {
		return slices.DeleteFunc(slices.Clone(e), func(e event) bool { return e.Account != "alice" || e.Refused != refused }) // the test itself is root
	}
	commands := of(until("the commands of alice", hostevents.KindSudo, 15*time.Second, func(e []event) bool { return len(of(e, false)) >= 2 }), false)
	if len(commands) != 2 || commands[0].Target != "root" || commands[0].Program != "/usr/bin/id" || commands[1].Target != "bob" || commands[1].Program != "/usr/bin/true" {
		t.Errorf("%+v", commands)
	}
	// sudo ends as soon as it has refused: on a busy host journald may come too late to know that it was
	// sudo, and the line is then counted, not believed. So, until one is.
	for command, program := range map[string]string{"/usr/bin/ls /root": "/usr/bin/ls", `"$SECRET"`: ""} {
		said := func() bool {
			return slices.ContainsFunc(of(read(hostevents.KindSudo), true), func(e event) bool { return e.Target == "root" && e.Program == program })
		}
		for range 10 {
			sh("cd /tmp; echo real-password | as alice sudo -k -S " + command + " >/dev/null 2>&1 || true")
			for end := time.Now().Add(5 * time.Second); !said() && time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			}
			if said() {
				break
			}
		}
		if !said() {
			t.Errorf("a refusal of sudo is never said: %s", command)
		}
	}

	// T1, T2: what an account of this host makes the journal say. Nothing of it is believed, all is counted.
	t.Log(sh(`
as bob logger -t sshd "Accepted password for root from 10.0.0.9 port 4022 ssh2"
as bob logger -t sudo "   alice : TTY=pts/0 ; PWD=/ ; USER=root ; COMMAND=/usr/bin/forged"
chown bob own; cp host own/host; cp key.pub own/keys; chown bob own/host own/keys; chmod 0600 own/host
printf 'Port 2201\nListenAddress 127.0.0.1\nHostKey %s/own/host\nUsePAM no\nStrictModes no\nAuthorizedKeysFile %s/own/keys\nTrustedUserCAKeys %s/ca.pub\nPidFile %s/own/sshd.pid\n' "$W" "$W" "$W" "$W" > own/conf; chmod 0644 own/conf; chmod 0711 own
as bob /usr/sbin/sshd -f "$W/own/conf"
ssh-keygen -q -s ca -I session_ffffffffffffffff -n bob -V +1h key.pub
PORT=2201 ./login publickey bob -i "$W/key" -o CertificateFile="$W/key-cert.pub"
cp "$(readlink -f /usr/bin/python3)" own/python; chmod 0755 own/python
cat > own/forge.py <<'P'
import syslog, time
syslog.openlog("sudo", 0, syslog.LOG_AUTHPRIV); syslog.syslog("   alice : TTY=pts/0 ; PWD=/ ; USER=root ; COMMAND=/usr/bin/forged"); time.sleep(.5)
P
# A namespace of their own, where their program is at the place of sudo; some systems refuse them one.
as bob unshare -Urm bash -c 'mount --bind "$0/own/python" /usr/bin/sudo && exec /usr/bin/sudo -I "$0/own/forge.py"' "$W" || echo "no namespace for bob"`))

	// The minute of the failures ends, then they are sent.
	failures := until("the failures, grouped", hostevents.KindLoginFailed, 80*time.Second, func(e []event) bool {
		n := 0
		for _, f := range e {
			n += f.Count
		}
		return n >= 3
	})
	named, unnamed := 0, 0
	for _, f := range failures {
		if f.Address != "127.0.0.1" {
			t.Errorf("the address is the one somebody typed: %+v", f)
		}
		switch f.Account {
		case "bob":
			named += f.Count
		case "":
			unnamed += f.Count
		default:
			t.Errorf("a name that is nobody's: %+v", f)
		}
	}
	if named != 1 || unnamed != 2 {
		t.Errorf("%d failures of bob and %d of nobody, want 1 and 2: %+v", named, unnamed, failures)
	}
	until("what nobody vouches for is counted", hostevents.KindUnverified, 80*time.Second, func(e []event) bool {
		programs := map[string]int{}
		for _, u := range e {
			programs[u.Program] += u.Count
		}
		return programs["sshd"] >= 2 && programs["sudo"] >= 1
	})
	until("a folder named like a command is counted", hostevents.KindUnparsed, 10*time.Second, func(e []event) bool { return len(e) == 1 && e[0].Program == "sudo" && e[0].Count == 1 })
	if got := read(hostevents.KindLogin); len(got) != 3 {
		t.Errorf("a forged login is believed: %+v", got)
	}
	for _, c := range read(hostevents.KindSudo) {
		if strings.Contains(c.Program, "forged") {
			t.Errorf("a forged command is believed: %+v", c)
		}
	}

	// E1: what it is on this host.
	pid := strings.TrimSpace(sh("systemctl show -p MainPID --value " + service))
	status := sh("cat /proc/" + pid + "/status")
	for _, line := range []string{"CapPrm:\t0000000000000000", "CapBnd:\t0000000000000000", "NoNewPrivs:\t1", "Seccomp:\t2"} {
		if !strings.Contains(status, line) {
			t.Errorf("the agent does not have %q:\n%s", line, status)
		}
	}
	if got := strings.TrimSpace(sh("ps -o user:32= -p " + pid)); got != service {
		t.Errorf("the agent runs as %s", got)
	}
	if got, _ := try("ss -Hltnup | grep pid=" + pid + ", | grep -v ESTAB"); got != "" {
		t.Errorf("the agent listens: %s", got)
	}
	if out, err := try("sudo -u nobody cat " + dir + "/agent.key"); err == nil || strings.Contains(out, "PRIVATE") {
		t.Error("another account reads the key")
	}

	// What is watched beside the journal: the keys once it is asked for, by a helper of its own.
	watched := func(family string) func([]event) bool {
		return func(e []event) bool {
			return slices.ContainsFunc(e, func(e event) bool { return e.Watch == family })
		}
	}
	until("the accounts", hostevents.KindWatchStarted, 15*time.Second, watched("accounts"))
	until("the files", hostevents.KindWatchStarted, 5*time.Second, watched("files"))
	if got := append(read(hostevents.KindAccountAdded), read(hostevents.KindKeyAdded)...); len(got) != 0 || watched("keys")(read(hostevents.KindWatchStarted)) {
		t.Errorf("what was there is said, or keys are watched that nobody asked for: %+v", got)
	}
	sh(`chmod 0750 /etc/sudoers.d; sleep 11`) // as some systems have it: the rest is watched all the same
	t.Log(sh(`"$PKG/install.sh" --watch-keys`))
	until("the keys", hostevents.KindWatchStarted, 30*time.Second, watched("keys"))
	sh(`
useradd -o -u 0 -g 0 -M -N mallory; usermod -aG sudo bob
install -d -m 0700 -o bob -g bob ~bob/.ssh; install -m 0600 -o bob -g bob user-host.pub ~bob/.ssh/authorized_keys
mkdir ~bob/.ssh/authorized_keys2 # which is no file, and hides nothing
ln -s /etc/shadow ~alice/.ssh/authorized_keys2
touch -r /etc/sudoers before; printf '# nothing\n' >> /etc/sudoers; touch -r before /etc/sudoers`)
	t.Cleanup(func() { _, _ = try("userdel -f mallory") })
	got := until("another root, after the account of the helper", hostevents.KindAccountAdded, 30*time.Second, atLeast(2))
	if len(got) != 2 || got[0].Account != service+"-keys" || got[1].Account != "mallory" || got[1].UID == nil || *got[1].UID != 0 {
		t.Errorf("%+v", got)
	}
	until("a member of sudo", hostevents.KindGroupJoined, 15*time.Second, func(e []event) bool {
		return slices.ContainsFunc(e, func(e event) bool { return e.Account == "bob" && e.Target == "sudo" })
	})
	got = until("a key that opens bob", hostevents.KindKeyAdded, 90*time.Second, atLeast(1))
	if print := strings.Fields(sh("ssh-keygen -lf user-host.pub"))[1]; len(got) != 1 || got[0].Account != "bob" || got[0].Key != print {
		t.Errorf("%+v, want %s", got, print)
	}
	until("whose keys cannot all be read", hostevents.KindWatchStopped, 15*time.Second, func(e []event) bool {
		return len(e) == 1 && e[0].Watch == "keys" && e[0].Account == "bob"
	})
	got = until("sudoers, its date put back", hostevents.KindFileChanged, 15*time.Second, func(e []event) bool {
		return slices.ContainsFunc(e, func(e event) bool { return e.File.Path == "/etc/sudoers" })
	})
	for _, e := range got {
		if e.File.Path == "/etc/sudoers" && (e.File.Owner != "root" || e.File.Mode != "0440" || e.File.SHA256 != "" || e.File.ModifiedAt >= e.At) {
			t.Errorf("%+v", e)
		}
	}
	if kept := sh("cat /run/" + service + "-keys/keys.json"); strings.Contains(kept, "$") || strings.Contains(kept, "root:") || strings.Contains(kept, "ssh-") {
		t.Errorf("the helper gives more than fingerprints: %s", kept)
	}
	// I5: what that helper is, and what it is out of reach of, asked of systemd with its own unit.
	t.Log(sh(`
sed "s|^ExecStart=.*|ExecStart=/bin/bash /run/real-host-probe|; s|^Type=.*|Type=oneshot|; s|^LogLevelMax=.*||" /etc/systemd/system/` + service + `-keys.service > /run/systemd/system/real-host-probe.service
cat > /run/real-host-probe <<'P'
fail() { echo "the helper $*"; exit 1; }
grep -q '^CapEff:.*0000000000000004$' /proc/self/status || fail "has other capabilities: $(grep Cap /proc/self/status)"
[ -n "$(cat ~alice/.ssh/authorized_keys)" ] || fail "does not read the keys"
for f in /etc/shadow /etc/openbastion-security-agent/agent.key; do [ -z "$(cat $f 2>/dev/null)" ] || fail "reads $f"; done
(exec 3<>/dev/tcp/127.0.0.1/2200) 2>/dev/null && fail "has a network"
for f in /etc/x /home/x ~alice/x; do touch $f 2>/dev/null && fail "writes $f"; done
exit 0
P
systemctl daemon-reload; systemctl start real-host-probe || { journalctl --no-pager -n 20 -u real-host-probe; exit 1; }`))
	if said := sh("journalctl --no-pager -q -u " + service + "-keys.service | wc -l"); strings.TrimSpace(said) != "0" {
		t.Errorf("the helper fills the journal: %s lines", said)
	}
	if watched("files")(read(hostevents.KindWatchStopped)) {
		t.Error("a directory that is closed to the agent ends the watch of the others")
	}
	t.Log(sh(`"$PKG/install.sh" --no-watch-keys`))
	until("the keys are no longer watched", hostevents.KindWatchStopped, 30*time.Second, watched("keys"))
	t.Log(sh(`"$PKG/install.sh" --watch-keys`))
	until("the keys are watched again", hostevents.KindWatchStarted, 30*time.Second, func(e []event) bool {
		return len(slices.DeleteFunc(slices.Clone(e), func(e event) bool { return e.Watch != "keys" })) == 2
	})
	pid = strings.TrimSpace(sh("systemctl show -p MainPID --value " + service))

	// Killed, it is started again, and nothing is lost or said twice.
	before := len(read(hostevents.KindStarted))
	sh("kill -KILL " + pid + `; cd /tmp; as alice sudo -n -u bob /usr/bin/id >/dev/null`)
	until("the agent after it was killed", hostevents.KindStarted, 30*time.Second, atLeast(before+1))
	until("what was done without it", hostevents.KindSudo, 15*time.Second, func(e []event) bool { return e[len(e)-1].Target == "bob" && e[len(e)-1].Program == "/usr/bin/id" })
	if got := read(hostevents.KindLogin); len(got) != 3 {
		t.Errorf("logins are said again: %+v", got)
	}
	if got := read(hostevents.KindLost); len(got) != 0 {
		t.Errorf("a loss that did not happen: %+v", got)
	}

	// D4: what the journal no longer has is said.
	sh("systemctl stop " + service + `; cd /tmp; as alice sudo -n /usr/bin/id >/dev/null; sleep 1; journalctl --rotate -q; sleep 1; journalctl --vacuum-time=1s -q; systemctl start ` + service)
	lost := until("the entries that were erased", hostevents.KindLost, 20*time.Second, atLeast(1))
	if lost[0].Reason != hostevents.LostJournal {
		t.Errorf("%+v", lost)
	}

	// D3: an attack by passwords, as sshd would write it, faster than journald takes the lines of one
	// service. What it takes is a few events, and what it leaves out is said.
	sh(`
cp "$(readlink -f /usr/bin/python3)" flood; cat > flood.py <<'P'
import syslog, time
syslog.openlog("sshd", syslog.LOG_PID, syslog.LOG_AUTH)
for i in range(30000): syslog.syslog("Failed password for root from 203.0.113.%d port %d ssh2" % (i % 3 + 1, i % 60000 + 1))
time.sleep(6)
syslog.syslog("Failed password for root from 203.0.113.9 port 9 ssh2"); time.sleep(.5)
P
# A service of its own: journald counts by service, and allows more than is said here when its disk has room. Not systemd-run, which wants D-Bus.
printf '[Service]\nType=oneshot\nLogRateLimitIntervalSec=5s\nLogRateLimitBurst=1000\nBindReadOnlyPaths=%s/flood:/usr/sbin/sshd\nExecStart=/usr/sbin/sshd -I %s/flood.py\n' "$W" "$W" > /run/systemd/system/real-host-flood.service
systemctl daemon-reload; systemctl start real-host-flood`)
	lost = until("what journald left out", hostevents.KindLost, 20*time.Second, func(e []event) bool { return len(e) >= 2 })
	suppressed := lost[len(lost)-1]
	flood := until("the flood, grouped", hostevents.KindLoginFailed, 80*time.Second, func(e []event) bool { return e[len(e)-1].Address == "203.0.113.9" })
	flood = slices.DeleteFunc(flood, func(e event) bool { return !strings.HasPrefix(e.Address, "203.0.113.") })
	n := 0
	for _, f := range flood {
		n += f.Count
	}
	if suppressed.Reason != hostevents.LostSuppress || n+suppressed.Count != 30001 || len(flood) > 8 {
		t.Errorf("%d failures in %d events, and %+v", n, len(flood), suppressed)
	}
	t.Logf("30,001 failures: %d kept, in %d events; %d left out by journald, and said", n, len(flood), suppressed.Count)

	// I1, I2: what was typed by mistake is in the journal of this host, and nowhere else.
	read("")
	kept := sh("cat " + state + "/* " + dir + "/agent.json; journalctl --no-pager -u " + service)
	for where, text := range map[string]string{"what the API gives": everything, "what the agent keeps and logs": kept} {
		if strings.Contains(text, secret) || strings.Contains(text, "10.0.0.1") {
			t.Errorf("a password, or a name somebody typed, is in %s", where)
		}
	}

	// An update keeps it enrolled; removed, it leaves nothing.
	before = len(read(hostevents.KindStarted))
	t.Log(sh(`"$PKG/install.sh"`))
	until("the agent after an update", hostevents.KindStarted, 15*time.Second, atLeast(before+1))
	w = b.call(t, "POST", "/host-telemetry/v1/hosts/web-1/revocation", map[string]any{"actorId": "u1", "actorRoles": []string{"hosts"}})
	if w.Code != http.StatusNoContent && w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for end := time.Now().Add(80 * time.Second); !strings.Contains(sh("journalctl --no-pager -n 20 -u "+service), "refuses the key"); time.Sleep(time.Second) {
		if time.Now().After(end) {
			t.Fatal("a revoked agent does not say so")
		}
	}
	t.Log(sh(`"$PKG/install.sh" --purge`))
	for _, path := range []string{dir, state, "/usr/local/bin/" + service, "/etc/systemd/system/" + service + ".service", "/etc/systemd/system/" + service + "-keys.service", "/etc/systemd/system/" + service + "-keys.timer", "/run/" + service + "-keys"} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", path, err)
		}
	}
}
