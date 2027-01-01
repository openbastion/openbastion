package internal

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
)

const print43 = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQ"

// The lines are those of OpenSSH 9.6 and sudo 1.9.15, as their journal had them on 1 January 2027.
func TestReadSSH(t *testing.T) {
	key := "SHA256:" + print43
	for line, want := range map[string]hostevents.Event{
		"Accepted password for alice from 192.0.2.7 port 4022 ssh2":                                                                                      {Kind: "ssh.login", Account: "alice", Method: "password", Address: "192.0.2.7", Port: 4022},
		"Accepted keyboard-interactive/pam for alice from 2001:db8::1 port 4022 ssh2":                                                                    {Kind: "ssh.login", Account: "alice", Method: "keyboard-interactive/pam", Address: "2001:db8::1", Port: 4022},
		"Accepted publickey for alice from 192.0.2.7 port 4022 ssh2: ED25519 " + key:                                                                     {Kind: "ssh.login", Account: "alice", Method: "publickey", Address: "192.0.2.7", Port: 4022, Key: key},
		"Accepted publickey for alice from 192.0.2.7 port 4022 ssh2: ED25519-CERT " + key + " ID session_0123456789abcdef (serial 42) CA ED25519 " + key: {Kind: "ssh.login", Account: "alice", Method: "publickey", Address: "192.0.2.7", Port: 4022, Key: key, Session: "session_0123456789abcdef"},
		// Another authority may sign any identity: it says nothing, and does not move the address.
		"Accepted publickey for alice from 192.0.2.7 port 4022 ssh2: ED25519-CERT " + key + " ID Bony K. from 10.0.0.1 port 22 ssh2 (serial 1) CA ED25519 " + key: {Kind: "ssh.login", Account: "alice", Method: "publickey", Address: "192.0.2.7", Port: 4022, Key: key},
		"Accepted gssapi-with-mic for alice from ::ffff:192.0.2.7 port 4022 ssh2: alice@EXAMPLE.ORG":                                                              {Kind: "ssh.login", Account: "alice", Method: "gssapi-with-mic", Address: "192.0.2.7", Port: 4022},
		"Failed password for alice from 192.0.2.7 port 4022 ssh2":                                                                                                 {Kind: "ssh.login_failed", Account: "alice", Method: "password", Address: "192.0.2.7", Port: 4022},
		"Failed password for invalid user Hunter2 from 192.0.2.7 port 4022 ssh2":                                                                                  {Kind: "ssh.login_failed", Method: "password", Address: "192.0.2.7", Port: 4022},
		"Failed password for invalid user  from 192.0.2.7 port 4022 ssh2":                                                                                         {Kind: "ssh.login_failed", Method: "password", Address: "192.0.2.7", Port: 4022},
		"Failed password for invalid user root from 10.0.0.1 port 22 ssh2 from 192.0.2.7 port 4022 ssh2":                                                          {Kind: "ssh.login_failed", Method: "password", Address: "192.0.2.7", Port: 4022},
		"Failed password for invalid user root from 10.0.0.1 port 22 ssh2: x from 192.0.2.7 port 4022 ssh2":                                                       {Kind: "ssh.login_failed", Method: "password", Address: "192.0.2.7", Port: 4022},
		"Invalid user root from 10.0.0.1 port 22 ssh2 from 192.0.2.7 port 4022":                                                                                   {Kind: "ssh.login_failed", Address: "192.0.2.7", Port: 4022},
		"Connection closed by invalid user authenticating user root 10.0.0.1 port 22 [preauth] 192.0.2.7 port 4022 [preauth]":                                     {Kind: "ssh.login_failed", Address: "192.0.2.7", Port: 4022},
		"Connection closed by authenticating user alice 192.0.2.7 port 4022 [preauth]":                                                                            {Kind: "ssh.login_failed", Account: "alice", Address: "192.0.2.7", Port: 4022},
		"Disconnecting authenticating user alice 192.0.2.7 port 4022: Too many authentication failures [preauth]":                                                 {Kind: "ssh.login_failed", Account: "alice", Address: "192.0.2.7", Port: 4022},
	} {
		got, m := readSSH(line)
		if got != want || m == notUnderstood || m == ofNoInterest {
			t.Errorf("%s\n got %d %+v\nwant   %+v", line, m, got, want)
		}
	}
	for _, line := range []string{
		"Accepted password for alice from 192.0.2.7 port 4022",           // another version
		"Accepted password for john smith from 192.0.2.7 port 4022 ssh2", // a name we cannot tell from what follows
		"Accepted password for alice from UNKNOWN port 65535 ssh2",       //
		"Accepted password for alice from 192.0.2.7 port 99999 ssh2",     //
		"Failed password for john smith from 192.0.2.7 port 4022 ssh2",   //
		"Failed password for alice\x1b[2J from 192.0.2.7 port 4022 ssh2", //
		"Failed password for invalid user " + strings.Repeat("a", 900),   // cut by sshd
		"Connection closed by authenticating user alice 192.0.2.7",       //
		"Disconnecting invalid user a 192.0.2.7 port 4022: Change of username or service not allowed: (a,ssh-connection) -> (b 10.0.0.1 port 22: z,ssh-connection) [preauth]",
		"Logged in: alice", "", "alice from 192.0.2.7 port 4022 ssh2",
	} {
		if got, m := readSSH(line); m != notUnderstood || got != (hostevents.Event{}) {
			t.Errorf("%q is understood: %d %+v", line, m, got)
		}
	}
	for _, line := range []string{"Server listening on 0.0.0.0 port 22.", "pam_unix(sshd:auth): check pass; user unknown", "Received disconnect from 192.0.2.7 port 4022:11: disconnected by user",
		"Disconnected from user alice 192.0.2.7 port 4022", "Connection closed by 192.0.2.7 port 4022 [preauth]", "User bob from 127.0.0.1 not allowed because listed in DenyUsers"} {
		if _, m := readSSH(line); m != ofNoInterest {
			t.Errorf("%q: %d", line, m)
		}
	}
}

func TestReadSudo(t *testing.T) {
	for line, want := range map[string]hostevents.Event{
		"   alice : TTY=pts/0 ; PWD=/home/alice ; USER=root ; COMMAND=/usr/bin/mysql --password=hunter2": {Kind: "sudo.command", Account: "alice", Target: "root", Program: "/usr/bin/mysql"},
		"   alice : PWD=/run/alice ; USER=bob ; GROUP=adm ; COMMAND=/usr/bin/id":                         {Kind: "sudo.command", Account: "alice", Target: "bob", Program: "/usr/bin/id"},
		"   alice : command not allowed ; PWD=/run/alice ; USER=bob ; COMMAND=/usr/bin/ls":               {Kind: "sudo.command", Account: "alice", Target: "bob", Program: "/usr/bin/ls", Refused: true},
		"bob : user NOT in sudoers ; TTY=pts/1 ; PWD=/ ; USER=root ; COMMAND=/usr/bin/id":                {Kind: "sudo.command", Account: "bob", Target: "root", Program: "/usr/bin/id", Refused: true},
		"bob : 3 incorrect password attempts ; TTY=pts/1 ; PWD=/ ; USER=root ; COMMAND=Hunter2":          {Kind: "sudo.command", Account: "bob", Target: "root", Refused: true},
		"    root : PWD=/run/alice ; USER=root ; COMMAND=/run/alice/my#040dir/a#040b":                    {Kind: "sudo.command", Account: "root", Target: "root", Program: "/run/alice/my#040dir/a#040b"},
		"alice : PWD=/ ; USER=root ; COMMAND=sudoedit /etc/hosts":                                        {Kind: "sudo.command", Account: "alice", Target: "root", Program: "sudoedit"},
	} {
		if got, m := readSudo(line); got != want || m != oneEvent {
			t.Errorf("%s\n got %d %+v\nwant   %+v", line, m, got, want)
		}
	}
	for _, line := range []string{
		"alice : PWD=/run/alice/d ; USER=nobody ; COMMAND=/usr/bin/true ; USER=root ; COMMAND=/usr/bin/id", // the folder has that name
		"alice : PWD=/run/alice/d ; COMMAND=/usr/bin/true ; USER=root ; COMMAND=/usr/bin/id",
		"alice : PWD=/run/alice/d ; USER=nobody ; USER=root ; COMMAND=/usr/bin/id",
		"alice : unknown user Hunter3 ; PWD=/run/alice ; USER=Hunter3 ;", "alice : a word", "", "no colon",
		"alice : PWD=/ ; COMMAND=/usr/bin/id ; USER=root", "alice : PWD=/ ; USER=a b ; COMMAND=/usr/bin/id",
	} {
		if got, m := readSudo(line); m != notUnderstood || got != (hostevents.Event{}) {
			t.Errorf("%q is understood: %d %+v", line, m, got)
		}
	}
	for _, line := range []string{"pam_unix(sudo:session): session opened for user root(uid=0) by (uid=1000)", "alice : (command continued) ; USER=bob ; COMMAND=/x"} {
		if _, m := readSudo(line); m != ofNoInterest {
			t.Errorf("%q: %d", line, m)
		}
	}
}

// Whatever the line, what is understood of it may be sent, and says nothing that was typed.
func FuzzLines(f *testing.F) {
	for _, s := range []string{"Accepted password for alice from 192.0.2.7 port 4022 ssh2", "Failed password for invalid user x from 192.0.2.7 port 1 ssh2",
		"Connection closed by invalid user x 192.0.2.7 port 1 [preauth]", "alice : TTY=pts/0 ; PWD=/ ; USER=root ; COMMAND=/bin/x y"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, line string) {
		for _, read := range []func(string) (hostevents.Event, meaning){readSSH, readSudo} {
			e, m := read(line)
			if m == notUnderstood || m == ofNoInterest {
				if e != (hostevents.Event{}) {
					t.Fatalf("%q gives %+v, and is not understood", line, e)
				}
				continue
			}
			e.At = time.Unix(1, 0).UTC()
			if e.Kind == hostevents.KindLoginFailed {
				e.Port, e.Until, e.Count = 0, e.At, 1
			}
			if err := e.Validate(); err != nil {
				t.Fatalf("%q gives %+v: %v", line, e, err)
			}
		}
	})
}

// The name somebody types is theirs to choose, but neither the address nor the outcome.
func FuzzTypedName(f *testing.F) {
	for _, s := range []string{"Hunter2", "root from 10.0.0.1 port 22 ssh2", "x from 10.0.0.1 port 22 ssh2: y", "a 10.0.0.1 port 22 [preauth]", "a : USER=root ; COMMAND=/x", " ", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		if strings.ContainsAny(name, "\n\r") { // sshd writes them \n and \r
			return
		}
		for _, line := range []string{"Failed password for invalid user " + name + " from 192.0.2.7 port 4022 ssh2", "Invalid user " + name + " from 192.0.2.7 port 4022",
			"Connection closed by invalid user " + name + " 192.0.2.7 port 4022 [preauth]"} {
			e, m := readSSH(line)
			if m == notUnderstood {
				continue
			}
			if e.Kind != hostevents.KindLoginFailed || e.Address != "192.0.2.7" || e.Port != 4022 || e.Account != "" {
				data, _ := json.Marshal(e)
				t.Fatalf("%q is read %s", line, data)
			}
		}
	})
}

// What journald writes of a sender that is ending (systemd 255): its name and its capabilities, without its
// path. A program without the capabilities of root may call itself as it likes.
func TestParseEntry_WhoWrote(t *testing.T) {
	for fields, want := range map[string][2]string{
		`"_EXE":"/usr/bin/sudo","_COMM":"sudo","_CAP_EFFECTIVE":"1fffeffffff"`: {"/usr/bin/sudo", ""},
		`"_COMM":"sudo","_CAP_EFFECTIVE":"1fffeffffff"`:                        {"", "sudo"},
		`"_COMM":"sudo","_CAP_EFFECTIVE":"0"`:                                  {"", ""},
		`"_COMM":"sudo"`:                                                       {"", ""},
	} {
		e, err := parseEntry([]byte(`{"__CURSOR":"c","__REALTIME_TIMESTAMP":"1","MESSAGE":"m",` + fields + `}`))
		if err != nil || e.Program != want[0] || e.Ending != want[1] {
			t.Errorf("%s: %+v %v", fields, e, err)
		}
	}
}
