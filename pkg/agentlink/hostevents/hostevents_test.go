package hostevents

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

var at = time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)

func samples() map[string]Event {
	return map[string]Event{
		KindLogin:       {Kind: KindLogin, At: at, Account: "alice", Method: "publickey", Address: "192.0.2.7", Port: 4022, Key: "SHA256:" + strings.Repeat("a", 43), Session: "session_0123456789abcdef"},
		KindLoginFailed: {Kind: KindLoginFailed, At: at, Until: at.Add(time.Minute), Method: "password", Address: "2001:db8::1", Count: 12},
		KindSudo:        {Kind: KindSudo, At: at, Account: `CORP\bénédicte`, Target: "root", Program: "/usr/bin/id", Refused: true},
		KindStarted:     {Kind: KindStarted, At: at},
		KindLost:        {Kind: KindLost, At: at, Until: at.Add(time.Hour), Reason: LostJournal},
		KindUnparsed:    {Kind: KindUnparsed, At: at, Until: at, Program: "sshd", Count: 1},
		KindUnverified:  {Kind: KindUnverified, At: at, Until: at, Program: "sudo", Count: 3},

		KindAccountAdded:   {Kind: KindAccountAdded, At: at, Account: "bob", UID: new(int64(0))},
		KindAccountChanged: {Kind: KindAccountChanged, At: at, Account: "bob", UID: new(int64(1<<32 - 1))},
		KindAccountRemoved: {Kind: KindAccountRemoved, At: at, Account: "bob"},
		KindGroupJoined:    {Kind: KindGroupJoined, At: at, Account: "bob", Target: "sudo"},
		KindGroupLeft:      {Kind: KindGroupLeft, At: at, Account: "bob", Target: "sudo"},
		KindKeyAdded:       {Kind: KindKeyAdded, At: at, Account: "bob", Key: "SHA256:" + strings.Repeat("a", 43)},
		KindKeyRemoved:     {Kind: KindKeyRemoved, At: at, Account: "bob", Key: "SHA256:" + strings.Repeat("a", 43)},
		KindFileChanged:    {Kind: KindFileChanged, At: at, File: &File{Path: "/etc/sudoers", State: FileChanged, Owner: "root", Mode: "0440", Size: 12, Modified: at, SHA256: strings.Repeat("a", 64)}},

		KindRemote:          {Kind: KindRemote, At: at, Account: `CORP\Jean de la Tour`, Method: "rdp", Address: "192.0.2.7"},
		KindRemoteFailed:    {Kind: KindRemoteFailed, At: at, Until: at, Account: "Administrator", Method: "network", Address: "192.0.2.7", Count: 2},
		KindAccountEnabled:  {Kind: KindAccountEnabled, At: at, Account: "bob", UID: new(int64(1001))},
		KindAccountDisabled: {Kind: KindAccountDisabled, At: at, Account: "bob", UID: new(int64(1001))},
		KindPasswordReset:   {Kind: KindPasswordReset, At: at, Account: "bob", UID: new(int64(1001))},
		KindAccountRenamed:  {Kind: KindAccountRenamed, At: at, Account: "bob", Target: "Old name", UID: new(int64(1001))},

		KindWatchStarted: {Kind: KindWatchStarted, At: at, Watch: WatchKeys},
		KindWatchStopped: {Kind: KindWatchStopped, At: at, Watch: WatchKeys},
	}
}

func TestEvent_EveryKindIsSentAndReadBack(t *testing.T) {
	if len(samples()) != len(fields) {
		t.Fatalf("%d kinds tried, %d exist", len(samples()), len(fields))
	}
	b := Batch{First: 1, Version: "1", Arch: "amd64", Behind: 3}
	for _, e := range samples() {
		b.Events = append(b.Events, e)
	}
	data, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decode(data)
	if err != nil || len(got.Events) != len(b.Events) || got.First != 1 || got.Behind != 3 {
		t.Fatalf("%+v %v", got, err)
	}
	for i := range b.Events {
		if !reflect.DeepEqual(got.Events[i], b.Events[i]) {
			t.Errorf("%+v became %+v", b.Events[i], got.Events[i])
		}
	}
}

func TestEvent_WhatIsNotOneIsRefusedWithoutBeingRepeated(t *testing.T) {
	const secret = "hunter2 secret"
	for name, change := range map[string]func(map[string]Event) Event{
		"an unknown kind":                 func(s map[string]Event) Event { e := s[KindSudo]; e.Kind = "session.started"; return e },
		"a login without an account":      func(s map[string]Event) Event { e := s[KindLogin]; e.Account = ""; return e },
		"a login without an address":      func(s map[string]Event) Event { e := s[KindLogin]; e.Address = ""; return e },
		"an account with a space":         func(s map[string]Event) Event { e := s[KindLogin]; e.Account = secret; return e },
		"an account with a line feed":     func(s map[string]Event) Event { e := s[KindLogin]; e.Account = "a\nb"; return e },
		"an account too long":             func(s map[string]Event) Event { e := s[KindLogin]; e.Account = strings.Repeat("a", 65); return e },
		"an address that is a name":       func(s map[string]Event) Event { e := s[KindLogin]; e.Address = "host"; return e },
		"an address written otherwise":    func(s map[string]Event) Event { e := s[KindLogin]; e.Address = "::ffff:192.0.2.7"; return e },
		"a port out of range":             func(s map[string]Event) Event { e := s[KindLogin]; e.Port = 70000; return e },
		"a key that is none":              func(s map[string]Event) Event { e := s[KindLogin]; e.Key = "MD5:00"; return e },
		"a session that is none":          func(s map[string]Event) Event { e := s[KindLogin]; e.Session = "bony kiss"; return e },
		"a program with its arguments":    func(s map[string]Event) Event { e := s[KindSudo]; e.Program = "/bin/x --password=" + secret; return e },
		"a field of another kind":         func(s map[string]Event) Event { e := s[KindSudo]; e.Address = "192.0.2.7"; return e },
		"a loss without a reason":         func(s map[string]Event) Event { e := s[KindLost]; e.Reason = ""; return e },
		"a loss with a reason of its own": func(s map[string]Event) Event { e := s[KindLost]; e.Reason = secret; return e },
		"a negative count":                func(s map[string]Event) Event { e := s[KindLoginFailed]; e.Count = -1; return e },
		"an account without its number":   func(s map[string]Event) Event { e := s[KindAccountAdded]; e.UID = nil; return e },
		"a number no account has":         func(s map[string]Event) Event { e := s[KindAccountAdded]; e.UID = new(int64(1 << 32)); return e },
		"a family nobody watches":         func(s map[string]Event) Event { e := s[KindWatchStarted]; e.Watch = "homes"; return e },
		"a file elsewhere":                func(s map[string]Event) Event { e := s[KindFileChanged]; e.File.Path = "etc/x"; return e },
		"a file without a path":           func(s map[string]Event) Event { e := s[KindFileChanged]; *e.File = File{}; return e },
		"a file with what it holds":       func(s map[string]Event) Event { e := s[KindFileChanged]; e.File.SHA256 = secret; return e },
		"a file of nobody":                func(s map[string]Event) Event { e := s[KindFileChanged]; e.File.Owner = ""; return e },
		"a mode that is none":             func(s map[string]Event) Event { e := s[KindFileChanged]; e.File.Mode = "rw-r"; return e },
		"a file that became something":    func(s map[string]Event) Event { e := s[KindFileChanged]; e.File.State = "read"; return e },
		"a removed file with an owner":    func(s map[string]Event) Event { e := s[KindFileChanged]; e.File.State = FileRemoved; return e },
		"a Linux file without an owner":   func(s map[string]Event) Event { e := s[KindFileChanged]; e.File.Owner, e.File.Mode = "", ""; return e },
		"a name of Windows too long":      func(s map[string]Event) Event { e := s[KindRemote]; e.Account = strings.Repeat("é", 129); return e },
		"one that ends with a space":      func(s map[string]Event) Event { e := s[KindRemote]; e.Account = "hunter2 "; return e },
		"one with a line feed":            func(s map[string]Event) Event { e := s[KindRemote]; e.Account = "a b\n"; return e },
		"a desktop from nowhere":          func(s map[string]Event) Event { e := s[KindRemote]; e.Address = ""; return e },
		"a password in place of a method": func(s map[string]Event) Event { e := s[KindRemote]; e.Method = secret; return e },
		"no date":                         func(s map[string]Event) Event { e := s[KindLogin]; e.At = time.Time{}; return e },
	} {
		err := change(samples()).Validate()
		if err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestDecode_IsStrictAndBounded(t *testing.T) {
	event := `{"kind":"collection.started","at":"2027-01-01T10:00:00Z"}`
	if _, err := Decode([]byte(`{"first":1,"events":[` + event + `]}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := Decode([]byte(`{"first":0}`)); err != nil {
		t.Fatalf("an agent that does not know where it was may ask: %v", err)
	}
	for name, in := range map[string]string{
		"a host in the batch":     `{"first":1,"host":"other","events":[` + event + `]}`,
		"a host in an event":      `{"first":1,"events":[{"host":"other","kind":"collection.started","at":"2027-01-01T10:00:00Z"}]}`,
		"two batches":             `{"first":1}{"first":2}`,
		"events without a number": `{"events":[` + event + `]}`,
		"a negative number":       `{"first":-1}`,
		"one event too many":      `{"first":1,"events":[` + strings.TrimSuffix(strings.Repeat(event+",", MaxEvents+1), ",") + `]}`,
		"an event too large":      `{"first":1,"events":[{"kind":"collection.started",` + strings.Repeat(" ", MaxEventBytes) + `"at":"2027-01-01T10:00:00Z"}]}`,
		"a batch too large":       `{"first":1}` + strings.Repeat(" ", MaxBatchBytes),
		"a list":                  `[]`,
		"nothing":                 ``,
	} {
		if _, err := Decode([]byte(in)); err == nil {
			t.Errorf("%s is accepted", name)
		}
	}
}

// Windows has files without a mode, and nothing else has.
func TestFile_OfWindows(t *testing.T) {
	e := Event{Kind: KindFileChanged, At: at, File: &File{Path: `C:\ProgramData\ssh\sshd_config`, State: FileChanged, Size: 12, Modified: at}}
	if err := e.Validate(); err != nil {
		t.Error(err)
	}
	e.File.Path = `C:\Users\hunter two\x`
	if e.Validate() == nil {
		t.Error("a path with a space")
	}
}

func TestAddress(t *testing.T) {
	for in, want := range map[string]string{"192.0.2.7": "192.0.2.7", "::ffff:192.0.2.7": "192.0.2.7", "fe80::1%eth0": "fe80::1", "2001:DB8::1": "2001:db8::1", "UNKNOWN": "", "host": "", "": ""} {
		if got := Address(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// Whatever an agent sends is refused, or is events that hold to their rules.
func FuzzDecode(f *testing.F) {
	for _, e := range samples() {
		data, _ := json.Marshal(Batch{First: 1, Events: []Event{e}})
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		b, err := Decode(data)
		if err != nil {
			return
		}
		for _, e := range b.Events {
			if err := e.Validate(); err != nil {
				t.Fatalf("%+v: %v", e, err)
			}
		}
	})
}

// The longest events that Validate admits are ones that Decode takes: otherwise whoever makes one on a
// host, with a name it chose, would silence its agent.
func TestEncode_WhateverIsValidIsTaken(t *testing.T) {
	now := time.Date(2027, 1, 1, 1, 1, 1, 123456789, time.UTC)
	for _, c := range []string{"&", "<", "\"", "\\", "a", "windows"} {
		long := Event{Kind: KindSudo, At: now, Account: strings.Repeat("\U00020000", 64), Target: strings.Repeat("\\", 64), Refused: true, Program: "/" + strings.Repeat(c, 255/len(c))}
		if c == "windows" {
			long = Event{Kind: KindGroupJoined, At: now, Account: strings.Repeat("\\", 256), Target: strings.Repeat("&", 256)}
		}
		b := Batch{First: 1, Version: strings.Repeat("v", 64), Arch: "amd64", Behind: 1 << 30}
		for range MaxEvents + 10 {
			b.Events = append(b.Events, long)
		}
		for sent := 0; len(b.Events) > 0; {
			data, n, err := b.Encode()
			if err != nil || n == 0 {
				t.Fatalf("%q: %d events: %v", c, n, err)
			}
			got, err := Decode(data)
			if err != nil || len(got.Events) != n || got.Events[0] != long {
				t.Fatalf("%q, after %d: %v", c, sent, err)
			}
			b.Events, sent = b.Events[n:], sent+n
		}
	}
}
