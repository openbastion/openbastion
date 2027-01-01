package interfaces

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
)

// installation is what the administrator of a site types, on each system.
type installation struct {
	install, uninstall, purge []string // in the directory of the package
	enroll, start, stop       []string
	dir, program              string
	account                   string // that the agent runs under
	accountOf                 []string
	kill                      []string
	openKey, closeKey         []string // gives an ordinary account the key, then takes it back
	readAsAnother             []string // what such an account would type
	journal                   []string
}

func installations() map[string]installation {
	unix := func(i installation, account, group string) installation {
		i.install, i.uninstall, i.purge = []string{"./install.sh"}, []string{"./install.sh", "--uninstall"}, []string{"./install.sh", "--purge"}
		i.dir, i.program, i.account = "/etc/openbastion-agent", "/usr/local/bin/openbastion-agent", account
		i.enroll = []string{"sudo", "-u", account, i.program, "enroll"}
		i.accountOf = []string{"sh", "-c", "ps -axo user=" + strings.Repeat("u", 32) + ",args= | grep '[o]penbastion-agent run'"}
		i.kill = []string{"pkill", "-KILL", "-f", "openbastion-agent run"}
		i.openKey, i.closeKey = []string{"chmod", "0644", i.dir + "/agent.key"}, []string{"chmod", "0600", i.dir + "/agent.key"}
		i.readAsAnother = []string{"sudo", "-u", "nobody", "cat", i.dir + "/agent.key"}
		return i
	}
	powershell := func(script string) []string {
		return []string{"powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", "$ErrorActionPreference='Stop'; " + script}
	}
	program, data := filepath.Join(os.Getenv("ProgramFiles"), "OpenBastion Agent", "openbastion-agent.exe"), filepath.Join(os.Getenv("ProgramData"), "OpenBastion Agent")
	key := filepath.Join(data, "agent.key")
	return map[string]installation{
		"linux": unix(installation{start: []string{"systemctl", "start", "openbastion-agent"}, stop: []string{"systemctl", "stop", "openbastion-agent"},
			journal: []string{"journalctl", "-u", "openbastion-agent", "--no-pager", "-n", "60"}}, "openbastion-agent", "openbastion-agent"),
		"darwin": unix(installation{start: []string{"launchctl", "bootstrap", "system", "/Library/LaunchDaemons/it.openbastion.agent.plist"},
			stop:    []string{"launchctl", "bootout", "system/it.openbastion.agent"},
			journal: []string{"tail", "-n", "60", "/var/log/openbastion-agent/agent.log"}}, "_openbastion-agent", "_openbastion-agent"),
		"windows": {install: powershell(`.\install.ps1`), uninstall: powershell(`.\install.ps1 -Uninstall`), purge: powershell(`.\install.ps1 -Purge`),
			enroll: []string{program, "enroll"}, start: powershell("Start-Service openbastion-agent"), stop: powershell("Stop-Service openbastion-agent"),
			dir: data, program: program, account: "openbastion-agent",
			accountOf: powershell(`Get-CimInstance Win32_Process -Filter "Name='openbastion-agent.exe'" | Invoke-CimMethod -MethodName GetOwner | ForEach-Object User`),
			kill:      []string{"taskkill", "/F", "/IM", "openbastion-agent.exe"},
			openKey:   []string{"icacls", key, "/grant", "*S-1-5-32-545:R"}, closeKey: []string{"icacls", key, "/remove", "*S-1-5-32-545"},
			journal: powershell(`Get-Content -Tail 60 "$env:ProgramData\OpenBastion Agent\log\agent.log"`)},
	}
}

// The package of this system, installed as the documentation says by its real service manager, against the
// real port of the agents (ADR-0250 d). It changes this host: the workflow runs it, on machines of its own.
func TestInstalledAgent(t *testing.T) {
	pkg := os.Getenv("OPENBASTION_AGENT_PACKAGE")
	if pkg == "" {
		t.Skip("OPENBASTION_AGENT_PACKAGE, the directory of an unpacked package, is not set: this test installs a service on this host")
	}
	on, ok := installations()[runtime.GOOS]
	if !ok {
		t.Fatalf("no package for %s", runtime.GOOS)
	}
	try := func(stdin string, command []string) (string, error) {
		cmd := exec.Command(command[0], command[1:]...)
		cmd.Dir, cmd.Stdin = pkg, strings.NewReader(stdin)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	do := func(stdin string, command []string) string {
		t.Helper()
		out, err := try(stdin, command)
		if err != nil {
			t.Fatalf("%s: %v\n%s", strings.Join(command, " "), err, out)
		}
		return out
	}
	t.Cleanup(func() {
		if t.Failed() {
			out, _ := try("", on.journal)
			t.Logf("the journal of the agent:\n%s", out)
		}
		_, _ = try("", on.purge)
	})

	b := newBench(t)
	go b.agents.Hub.Run(t.Context())
	go func() { // the trail is another test's
		for {
			select {
			case <-b.trail:
			case <-t.Context().Done():
				return
			}
		}
	}()
	if w := b.call(t, "POST", "/agents/v1/sites", by("sites", "paris")); w.Code != http.StatusCreated {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	w := b.call(t, "POST", "/agents/v1/sites/paris/agents", by("sites", "agent-1"))
	var declared struct {
		Enrollment map[string]string `json:"enrollment"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &declared); err != nil || w.Code != http.StatusCreated {
		t.Fatalf("%d %s %v", w.Code, w.Body, err)
	}
	declared.Enrollment["server"] = b.address
	whole, _ := json.Marshal(declared.Enrollment)
	text := base64.StdEncoding.EncodeToString(whole)
	var pasted strings.Builder // as the screen shows it
	for ; len(text) > 76; text = text[76:] {
		pasted.WriteString(text[:76] + "\n")
	}
	pasted.WriteString(text + "\n")

	target := echo(t)
	// open asks for the target until the answer is want: "" for a tunnel that works.
	open := func(what, want string) {
		t.Helper()
		got := "nothing"
		for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
			tunnel, err := b.agents.Hub.Open(t.Context(), agentlink.TunnelRequest{Site: "paris", Address: target, SessionID: "s1", ActorID: "u1", AccountID: "a1"})
			if err != nil {
				got = err.Error()
				var refused *agentlink.TunnelError
				if errors.As(err, &refused) && want != "" && refused.Category == want {
					return
				}
				continue
			}
			_ = tunnel.Conn.SetDeadline(time.Now().Add(5 * time.Second))
			_, _ = io.WriteString(tunnel.Conn, "hello\n")
			line, err := bufio.NewReader(tunnel.Conn).ReadString('\n')
			_ = tunnel.Conn.Close()
			tunnel.Done(0, 0)
			if want == "" && line == "hello\n" {
				return
			}
			got = fmt.Sprintf("%q %v", line, err)
		}
		t.Fatalf("%s: %s, want %q", what, got, want)
	}

	t.Log(do("", on.install))
	t.Log(do(pasted.String(), on.enroll))
	do("", on.start)
	open("before the site permits anything", agentlink.RefusedNotAllowed)

	host, port, _ := net.SplitHostPort(target)
	list := filepath.Join(on.dir, "allowed-targets")
	if err := os.WriteFile(list, []byte(host+":"+port+"\r\n"), 0o644); err != nil { // as Notepad writes it
		t.Fatal(err)
	}
	open("what the site permits", "")
	if out := do("", on.accountOf); len(strings.Fields(out)) == 0 || strings.Fields(out)[0] != on.account {
		t.Errorf("the agent runs as %q, not as %s", out, on.account)
	}
	if on.readAsAnother != nil {
		if out, err := try("", on.readAsAnother); err == nil || strings.Contains(out, "PRIVATE KEY") {
			t.Error("another account reads the key")
		}
	}

	do("", on.kill)
	open("after the agent is killed", "")

	// A key that an ordinary account may read: it does not start, and its journal says why.
	do("", on.stop)
	do("", on.openKey)
	_, _ = try("", on.start)
	said := ""
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end) && !strings.Contains(said, "can be read by others"); time.Sleep(time.Second) {
		said, _ = try("", on.journal)
	}
	if !strings.Contains(said, "can be read by others") {
		t.Errorf("a key others can read is accepted:\n%s", said)
	}
	_, _ = try("", on.stop)
	do("", on.closeKey)

	// An update, over the agent that runs.
	_, _ = try("", on.start)
	open("with its key its own again", "")
	t.Log(do("", on.install))
	open("after an update", "")

	// Killed, it is about to be started again when the next update comes.
	do("", on.kill)
	do("", on.install)
	open("after an update of an agent that had just failed", "")

	t.Log(do("", on.uninstall))
	if _, err := os.Stat(on.program); !os.IsNotExist(err) {
		t.Errorf("the program is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(on.dir, "agent.key")); err != nil {
		t.Errorf("the key is gone with the program: %v", err)
	}
	if out, err := try("", on.accountOf); err == nil && strings.TrimSpace(out) != "" {
		t.Errorf("the agent still runs: %s", out)
	}
	t.Log(do("", on.purge))
	if _, err := os.Stat(on.dir); !os.IsNotExist(err) {
		t.Errorf("its directory is still there: %v", err)
	}
}

// echo is a target that repeats what it reads, at an address of this host that is not the loopback: the
// agent refuses that one.
func echo(t *testing.T) string {
	t.Helper()
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range addresses {
		ip, _, err := net.ParseCIDR(a.String())
		if err != nil || ip.To4() == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
			continue
		}
		ln, err := net.Listen("tcp", net.JoinHostPort(ip.String(), "0"))
		if err != nil {
			continue
		}
		t.Cleanup(func() { _ = ln.Close() })
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
			}
		}()
		return ln.Addr().String()
	}
	t.Fatal("this host has no address but its loopback")
	return ""
}
