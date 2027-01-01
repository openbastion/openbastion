package internal

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
)

// What a line comes to. Whoever connects chooses a part of it, the name they type for one: a line is read
// whole, from its end, and one that could be read in two ways is not understood.
type meaning int

const (
	notUnderstood meaning = iota // counted, never sent
	ofNoInterest                 // what this program also says: nobody entered, nobody was refused
	oneEvent
	oneFailure // to be grouped
	endedEarly // a connection left before it was let in: a failure, unless one was already counted for it
)

// SSH: "Accepted publickey for alice from 192.0.2.7 port 4022 ssh2: ED25519 SHA256:…". An account that
// exists holds no space: what follows it is sshd's own.
var (
	sshAccepted = regexp.MustCompile(`^Accepted (\S+) for (\S+) from (\S+) port (\d+) ssh2(?:: (.*))?$`)
	sshKey      = regexp.MustCompile(`^\S+ (SHA256:[A-Za-z0-9+/]{43})(?: ID (.*) \(serial \d+\) CA \S+ SHA256:[A-Za-z0-9+/]{43})?$`)
	// Here the name may be anything: the last address of the line is sshd's.
	sshFailed  = regexp.MustCompile(`^Failed (\S+) for (invalid user )?(.*) from (\S+) port (\d+) ssh2(?:: .*)?$`)
	sshInvalid = regexp.MustCompile(`^(Invalid) user (.*) from (\S+) port (\d+)$`)
	sshEnded   = regexp.MustCompile(`^(?:Connection (?:closed|reset) by|Disconnected from|Disconnecting) (authenticating|invalid) user (.*) (\S+) port (\d+)(?:: Too many authentication failures)?(?: \[preauth\])?$`)
	// The same words without their end: not to be taken for a line of no interest.
	sshOutcome = regexp.MustCompile(`^(?:Accepted|Failed|Invalid user|(?:Connection (?:closed|reset) by|Disconnected from|Disconnecting) (?:authenticating|invalid) user) `)
)

var sshOther = []string{
	"Server listening on ", "Received signal ", "Exiting on signal ", "Received disconnect from ", "error: Received disconnect from ",
	"Disconnected from ", "Connection closed by ", "Connection reset by ", "Connection from ", "Postponed ", "Partial ",
	"Starting session: ", "Close session: ", "User child is on pid ", "Transferred: ", "Closing connection to ", "subsystem request for ",
	"Changed root directory to ", "pam_", "PAM ", "error: PAM: ", "error: maximum authentication attempts exceeded for ",
	"banner exchange: ", "error: kex_exchange_identification: ", "kex_exchange_identification: ", "Unable to negotiate with ",
	"Timeout before authentication for ", "fatal: Timeout before authentication for ", "ssh_dispatch_run_fatal: ", "Bad protocol version identification ",
	"Bad packet length ", "drop connection ", "reverse mapping checking getaddrinfo for ", "Address ", "Nasty PTR record ",
	"User ", // … from … not allowed because …: the failures that follow say "invalid user"
}

// readSSH gives the event of a line of sshd, without its date. Its account is empty when sshd says that
// nobody here has that name: what was typed may be a password.
func readSSH(line string) (hostevents.Event, meaning) {
	if m := sshAccepted.FindStringSubmatch(line); m != nil {
		e := hostevents.Event{Kind: hostevents.KindLogin, Method: m[1], Account: m[2], Address: hostevents.Address(m[3]), Port: number(m[4])}
		if k := sshKey.FindStringSubmatch(m[5]); k != nil {
			e.Key = k[1]
			if hostevents.ValidSession(k[2]) { // any other identity of a certificate says nothing to OpenBastion
				e.Session = k[2]
			}
		}
		if !hostevents.ValidAccount(e.Account) || !hostevents.ValidMethod(e.Method) || e.Address == "" || e.Port == 0 {
			return hostevents.Event{}, notUnderstood
		}
		return e, oneEvent
	}
	failure := func(method, kind, name, address, port string, as meaning) (hostevents.Event, meaning) {
		e := hostevents.Event{Kind: hostevents.KindLoginFailed, Method: method, Address: hostevents.Address(address), Port: number(port)}
		if kind == "" || kind == "authenticating" {
			if e.Account = name; !hostevents.ValidAccount(name) {
				return hostevents.Event{}, notUnderstood
			}
		}
		if e.Address == "" || e.Port == 0 || method != "" && !hostevents.ValidMethod(method) {
			return hostevents.Event{}, notUnderstood
		}
		return e, as
	}
	if m := sshFailed.FindStringSubmatch(line); m != nil {
		return failure(m[1], m[2], m[3], m[4], m[5], oneFailure)
	}
	if m := sshInvalid.FindStringSubmatch(line); m != nil {
		return failure("", m[1], m[2], m[3], m[4], endedEarly)
	}
	if m := sshEnded.FindStringSubmatch(line); m != nil {
		return failure("", m[1], m[2], m[3], m[4], endedEarly)
	}
	if !sshOutcome.MatchString(line) {
		for _, prefix := range sshOther {
			if strings.HasPrefix(line, prefix) {
				return hostevents.Event{}, ofNoInterest
			}
		}
	}
	return hostevents.Event{}, notUnderstood
}

var (
	sudoLine  = regexp.MustCompile(`^ *(\S+) : (.*)$`)
	sudoField = regexp.MustCompile(`^[A-Z]+=`)
)

// readSudo gives the event of a line of sudo, without its date:
// "alice : command not allowed ; TTY=pts/0 ; PWD=/home/alice ; USER=root ; COMMAND=/usr/bin/id -u".
// The path of the program leaves the host; its arguments and the folder do not. Somebody may have named
// that folder "x ; USER=bob ; COMMAND=/bin/true": with two accounts, or the command first, it is not understood.
func readSudo(line string) (hostevents.Event, meaning) {
	if strings.HasPrefix(line, "pam_") || strings.HasPrefix(line, "PAM ") {
		return hostevents.Event{}, ofNoInterest
	}
	m := sudoLine.FindStringSubmatch(line)
	if m == nil {
		return hostevents.Event{}, notUnderstood
	}
	if strings.HasPrefix(m[2], "(command continued) ") {
		return hostevents.Event{}, ofNoInterest
	}
	const user, command = " ; USER=", " ; COMMAND="
	rest := " ; " + m[2]
	u, c := strings.Index(rest, user), strings.Index(rest, command)
	if u < 0 || c < u || strings.Count(rest, user) != 1 {
		return hostevents.Event{}, notUnderstood
	}
	target, _, _ := strings.Cut(rest[u+len(user):], " ; ")
	program, _, _ := strings.Cut(rest[c+len(command):], " ")
	e := hostevents.Event{Kind: hostevents.KindSudo, Account: m[1], Target: target, Refused: !sudoField.MatchString(m[2])}
	// A word that is not a path is what somebody typed and sudo did not find. These two are sudo's own.
	if hostevents.ValidProgram(program) && (program[0] == '/' || program == "sudoedit" || program == "list") {
		e.Program = program
	}
	if !hostevents.ValidAccount(e.Account) || !hostevents.ValidAccount(e.Target) {
		return hostevents.Event{}, notUnderstood
	}
	return e, oneEvent
}

func number(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil || n > 65535 {
		return 0
	}
	return n
}
