package interfaces

import (
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
)

// A real Mac (ADR-0251 e): its log, sshd and sudo, the agent and its two helpers installed from their
// package. It adds accounts to this host and changes its sshd: agent.yml runs it, on a machine thrown away.
func TestRealMac(t *testing.T) {
	pkg := os.Getenv("OPENBASTION_SECURITY_AGENT_PACKAGE")
	if pkg == "" {
		t.Skip("OPENBASTION_SECURITY_AGENT_PACKAGE, the directory of its package, is not set: this test changes this host")
	}
	const (
		service, account, label = "openbastion-security-agent", "_openbastion-security-agent", "system/it.openbastion.security-agent"
		secret                  = "Hunter2correcthorse" // typed where it should not be
	)
	work, err := os.MkdirTemp("/private/var/tmp", "real-host-")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(work, 0o755); err != nil {
		t.Fatal(err)
	}
	try := func(script string) (string, error) {
		cmd := exec.Command("/bin/bash", "-euc", `as() { /usr/bin/sudo -n -u "$1" -- "${@:2}"; }
go() { ssh -F none -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -o IdentitiesOnly=yes -o ConnectTimeout=15 "$@" </dev/null; }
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
			out, _ := try(`tail -n 30 /var/log/` + service + `/*/*.log; ls -laR /var/db/` + service + `; tail -n 30 /var/db/` + service + `/log/*.log; launchctl print ` + label + ` | head -40; launchctl print ` + label + `-log | head -40; launchctl print ` + label + `-keys | head -40`)
			t.Logf("the agent and its helpers:\n%s", out)
		}
	})
	b := newRealHost(t, work)
	read, until := b.read, b.until

	sh(`
p=$(uuidgen); ( umask 077; echo "$p" > password )
for u in alice bob; do sysadminctl -addUser $u -password "$p" >/dev/null 2>&1; createhomedir -c -u $u >/dev/null 2>&1 || true; dseditgroup -o edit -a $u -t user com.apple.access_ssh 2>/dev/null || true; done
for k in ca key other; do ssh-keygen -q -t ed25519 -N '' -f $k; done
cp key certified; cp key.pub certified.pub
ssh-keygen -q -s ca -I session_0123456789abcdef -n alice -V +1h certified.pub
install -d -m 0700 -o alice -g staff /Users/alice/.ssh; install -m 0600 -o alice -g staff key.pub /Users/alice/.ssh/authorized_keys
install -m 0644 ca.pub /etc/ssh/real-host-ca.pub; echo "TrustedUserCAKeys /etc/ssh/real-host-ca.pub" > /etc/ssh/sshd_config.d/099-real-host.conf
launchctl enable system/com.openssh.sshd; launchctl bootstrap system /System/Library/LaunchDaemons/ssh.plist 2>/dev/null || true
for i in 1 2 3 4 5 6 7 8 9 10; do nc -z 127.0.0.1 22 && break; sleep 1; done; nc -z 127.0.0.1 22
echo 'alice ALL=(ALL) NOPASSWD: /usr/bin/id, /usr/bin/true' > /etc/sudoers.d/real-host; chmod 0440 /etc/sudoers.d/real-host`)
	t.Log(sh(`"$PKG/install.sh" --log-sudo --watch-keys`))
	t.Log(sh("sudo -u " + account + " /usr/local/bin/" + service + " enroll < enrollment"))
	sh("launchctl bootstrap system /Library/LaunchDaemons/it.openbastion.security-agent.plist")
	until("the agent starts", hostevents.KindStarted, 30*time.Second, atLeast(1))
	watched := func(family string) func([]hostEvent) bool {
		return some(func(e hostEvent) bool { return e.Watch == family && e.Account == "" })
	}
	for _, family := range []string{hostevents.WatchAccounts, hostevents.WatchFiles, hostevents.WatchKeys} {
		until(family, hostevents.KindWatchStarted, 75*time.Second, watched(family))
	}

	// Who enters, and who does not.
	sh(`
go -i key alice@127.0.0.1 true
go -i certified -o CertificateFile="$W/certified-cert.pub" alice@127.0.0.1 true
go -i key "$SECRET@127.0.0.1" true || true
go -i key "bob from 10.0.0.1 port 22 ssh2@127.0.0.1" true || true
go -i other alice@127.0.0.1 true || true
cd /tmp; as alice sudo -n /usr/bin/id --password="$SECRET" >/dev/null 2>&1 || true
as alice sudo -n -u bob /usr/bin/true
as alice sudo -S -k /bin/ls "$SECRET" < "$W/password" >/dev/null 2>&1 || true
printf '#!/bin/sh\necho wrong\n' > "$W/ask"; chmod 0755 "$W/ask"
SSH_ASKPASS="$W/ask" SSH_ASKPASS_REQUIRE=force ssh -F none -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o PubkeyAuthentication=no -o NumberOfPasswordPrompts=1 alice@127.0.0.1 true </dev/null >/dev/null 2>&1 || true`)
	logins := until("two logins", hostevents.KindLogin, 30*time.Second, atLeast(2))
	for i, session := range []string{"", "session_0123456789abcdef"} {
		if got := logins[i]; len(logins) != 2 || got.Account != "alice" || got.Method != "publickey" || got.Address != "127.0.0.1" || got.Port == 0 || got.Key == "" || got.ClaimedSession != session {
			t.Errorf("login %d: %+v", i, got)
		}
	}
	of := func(e []hostEvent) []hostEvent {
		return slices.DeleteFunc(slices.Clone(e), func(e hostEvent) bool { return e.Account != "alice" }) // the test itself is root
	}
	commands := of(until("the commands of alice", hostevents.KindSudo, 30*time.Second, func(e []hostEvent) bool { return len(of(e)) >= 3 }))
	for i, want := range []hostEvent{{Target: "root", Program: "/usr/bin/id"}, {Target: "bob", Program: "/usr/bin/true"}, {Target: "root", Program: "/bin/ls", Refused: true}} {
		if got := commands[i]; len(commands) != 3 || got.Target != want.Target || got.Program != want.Program || got.Refused != want.Refused {
			t.Errorf("command %d: %+v, want %+v", i, got, want)
		}
	}

	// What an account of this host makes the log say: sshd of its own, which refuses somebody, and a name.
	t.Log(sh(`
as bob logger -t sshd "Accepted password for root from 10.0.0.9 port 4022 ssh2"
install -d -m 0700 -o bob -g staff own; install -m 0600 -o bob -g staff other own/host
printf 'Port 2201\nListenAddress 127.0.0.1\nHostKey %s/own/host\nUsePAM no\nStrictModes no\nPidFile %s/own/pid\n' "$W" "$W" > own/conf; chown bob own/conf
as bob /usr/sbin/sshd -f "$W/own/conf"; sleep 1
go -p 2201 -i key root@127.0.0.1 true || true
go -p 2201 -i key nobody-there@127.0.0.1 true || true`))
	until("what nobody vouches for is counted", hostevents.KindUnverified, 100*time.Second, some(func(e hostEvent) bool { return e.Program == "sshd" }))
	failures := until("the failures, grouped", hostevents.KindLoginFailed, 100*time.Second, func(e []hostEvent) bool {
		n := 0
		for _, f := range e {
			n += f.Count
		}
		return n >= 3
	})
	if !some(func(e hostEvent) bool { return e.Account == "alice" })(failures) || !some(func(e hostEvent) bool { return e.Account == "" })(failures) {
		t.Errorf("%+v, and %+v", failures, read(hostevents.KindUnparsed))
	}
	for _, f := range failures {
		if f.Address != "127.0.0.1" || f.Account != "" && f.Account != "alice" {
			t.Errorf("%+v", f)
		}
	}
	if got := read(hostevents.KindLogin); len(got) != 2 {
		t.Errorf("a forged login is believed: %+v", got)
	}

	// The accounts, the keys and the files.
	sh(`
sysadminctl -addUser mallory -password "$(uuidgen)" >/dev/null 2>&1; dseditgroup -o edit -a alice -t user admin
cat other.pub >> /Users/alice/.ssh/authorized_keys
touch -r /etc/ssh/sshd_config before; printf '# nothing\n' >> /etc/ssh/sshd_config; touch -r before /etc/ssh/sshd_config`)
	until("an account", hostevents.KindAccountAdded, 30*time.Second, some(func(e hostEvent) bool { return e.Account == "mallory" && e.UID != nil && *e.UID > 500 }))
	until("an administrator", hostevents.KindGroupJoined, 30*time.Second, some(func(e hostEvent) bool { return e.Account == "alice" && e.Target == "admin" }))
	until("sshd_config, its date put back", hostevents.KindFileChanged, 30*time.Second, some(func(e hostEvent) bool {
		return e.File.Path == "/etc/ssh/sshd_config" && e.File.Owner == "root" && e.File.SHA256 != "" && e.File.ModifiedAt < e.At
	}))
	print := strings.Fields(sh("ssh-keygen -lf other.pub"))[1]
	until("a key", hostevents.KindKeyAdded, 90*time.Second, some(func(e hostEvent) bool { return e.Account == "alice" && e.Key == print }))

	// E1, I5: what the agent is on this host, and what its helpers are kept from, asked with their own rules.
	pid := func(of string) string {
		t.Helper()
		return strings.TrimSpace(sh("launchctl print " + of + " | sed -n 's/^.*[[:space:]]pid = //p' | head -1"))
	}
	if got := strings.TrimSpace(sh("ps -o user= -p " + pid(label))); got != account && !strings.HasPrefix(account, strings.TrimSuffix(got, "+")) {
		t.Errorf("the agent runs as %s", got)
	}
	for _, of := range []string{label, label + "-log"} {
		if got, _ := try("lsof -nP -a -i -p " + pid(of) + " | grep -v ESTABLISHED | tail -n +2"); got != "" {
			t.Errorf("%s listens: %s", of, got)
		}
	}
	t.Log(sh(`
for f in /etc/` + service + `/agent.key /var/db/` + service + `/log/*.log /var/db/` + service + `/keys/keys.json; do
	as bob cat $f >/dev/null 2>&1 && { echo "bob reads $f"; exit 1; }
done
as ` + account + ` touch /var/db/` + service + `/keys/x 2>/dev/null && { echo "the agent writes what the helper of the keys does"; exit 1; }
# Whoever reads the log of this host for the agent is not root.
readers=$(ps -axo user=,args= | grep '[s]ystem-log-write'); echo "$readers"
case "$readers" in root*) exit 1 ;; _*) ;; *) exit 1 ;; esac
box=$(/usr/libexec/PlistBuddy -c "Print :ProgramArguments:2" /Library/LaunchDaemons/it.openbastion.security-agent-keys.plist)
cat > probe <<'P'
fail() { echo "the helper $*"; exit 1; }
cat ~alice/.ssh/authorized_keys >/dev/null || fail "does not read the keys"
for f in /etc/master.passwd /var/db/dslocal/nodes/Default/users/alice.plist /etc/openbastion-security-agent/agent.key; do cat $f >/dev/null 2>&1 && fail "reads $f"; done
nc -z 127.0.0.1 22 2>/dev/null && fail "has a network"
for f in /etc/x /Users/x /Users/alice/x /Library/LaunchDaemons/x; do touch $f 2>/dev/null && fail "writes $f"; done
exit 0
P
/usr/bin/sandbox-exec -p "$box" /bin/bash probe`))
	if kept := sh("cat /var/db/" + service + "/keys/keys.json"); strings.Contains(kept, "ssh-") || !strings.Contains(kept, print) {
		t.Errorf("the helper gives more than fingerprints: %s", kept)
	}

	// Killed, each is started again, and nothing is lost or said twice.
	before := len(read(hostevents.KindStarted))
	sh("kill -KILL " + pid(label) + " " + pid(label+"-log") + `; go -i key alice@127.0.0.1 true`)
	until("the agent after it was killed", hostevents.KindStarted, 40*time.Second, atLeast(before+1))
	until("the login without them", hostevents.KindLogin, 40*time.Second, atLeast(3))
	if got := read(hostevents.KindLost); len(got) != 0 {
		t.Errorf("a loss that did not happen: %+v", got)
	}

	// D4: what its helper could not read is said, and what the log still had is not lost.
	sh("launchctl bootout " + label + "-log; go -i key alice@127.0.0.1 true; sleep 65; launchctl bootstrap system /Library/LaunchDaemons/it.openbastion.security-agent-log.plist")
	until("the time without the helper", hostevents.KindLost, 40*time.Second, func(e []hostEvent) bool { return len(e) == 1 && e[0].Reason == hostevents.LostReader })
	time.Sleep(5 * time.Second)
	t.Logf("%d logins of 4 are known, one of which came while its helper did not run", len(read(hostevents.KindLogin)))
	if got := read(hostevents.KindLogin); len(got) < 3 || len(got) > 4 {
		t.Errorf("%+v", got)
	}

	// I1, I2: what was typed by mistake is in the log of this host, and nowhere else.
	read("")
	kept := sh("cat /var/db/" + service + "/state/* /etc/" + service + "/agent.json /var/log/" + service + "/*/*.log")
	for where, text := range map[string]string{"what the API gives": b.everything, "what the agent keeps and logs": kept} {
		if strings.Contains(text, secret) || strings.Contains(text, "10.0.0.1") {
			t.Errorf("a password, or a name somebody typed, is in %s", where)
		}
	}

	// An update keeps it enrolled, and what was asked of it; removed, it leaves nothing.
	before = len(read(hostevents.KindStarted))
	t.Log(sh(`"$PKG/install.sh"; [ -e /etc/sudoers.d/` + service + ` ]; launchctl print ` + label + `-keys >/dev/null`))
	until("the agent after an update", hostevents.KindStarted, 40*time.Second, atLeast(before+1))
	w := b.call(t, "POST", "/host-telemetry/v1/hosts/web-1/revocation", map[string]any{"actorId": "u1", "actorRoles": []string{"hosts"}})
	if w.Code != http.StatusNoContent && w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for end := time.Now().Add(80 * time.Second); !strings.Contains(sh("tail -n 20 /var/log/"+service+"/agent/agent.log"), "refuses the key"); time.Sleep(time.Second) {
		if time.Now().After(end) {
			t.Fatal("a revoked agent does not say so")
		}
	}
	t.Log(sh(`"$PKG/install.sh" --purge`))
	if left, _ := try(`ls -d /etc/` + service + ` /var/db/` + service + ` /var/log/` + service + ` /usr/local/bin/` + service + ` /Library/LaunchDaemons/it.openbastion.security-agent* /etc/sudoers.d/` + service + ` 2>/dev/null; dscl . -read /Users/` + account + ` UniqueID 2>/dev/null`); strings.TrimSpace(left) != "" {
		t.Errorf("it leaves %s", left)
	}
}
