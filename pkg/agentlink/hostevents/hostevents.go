// Package hostevents is what a Security Agent tells Host Telemetry of its host (ADR-0251): who entered,
// who took another account's rights, and what the agent could not read. Both sides hold an event to the
// same rules, so that neither sends nor keeps anything else.
//
// An event never holds a line of the journal, an argument of a command, nor a name nobody on the host has.
package hostevents

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The bounds of a batch.
const (
	MaxEvents     = 500
	MaxBatchBytes = 256 << 10
	MaxEventBytes = 2 << 10

	// Heartbeat is how often an agent with nothing to say sends an empty batch.
	Heartbeat = time.Minute
)

// The routes of the public port, both POST.
const (
	EnrollPath = "/v1/enroll"
	BatchPath  = "/v1/batches"
)

// The kinds of event.
const (
	KindLogin        = "ssh.login"             // Account, Method, Address, Port, Key, Session
	KindLoginFailed  = "ssh.login_failed"      // a minute of them: At, Until, Account, Method, Address, Count
	KindSudo         = "sudo.command"          // Account, Target, Program, Refused
	KindRemote       = "remote.login"          // Account, Method: rdp, or network for an administrator who opens no desktop: a minute of them, Until and Count. Address
	KindRemoteFailed = "remote.login_failed"   // as ssh.login_failed
	KindStarted      = "collection.started"    // the agent started
	KindLost         = "collection.lost"       // what happened from At to Until was not read: Reason, Count
	KindUnparsed     = "collection.unparsed"   // lines of Program nobody understood: Count
	KindUnverified   = "collection.unverified" // lines that claim to be Program's, which nothing proves: Count

	KindAccountAdded    = "account.added"          // Account, UID
	KindAccountChanged  = "account.changed"        // Account, UID: the new one
	KindAccountRemoved  = "account.removed"        // Account
	KindAccountEnabled  = "account.enabled"        // Account, UID
	KindAccountDisabled = "account.disabled"       // Account, UID
	KindPasswordReset   = "account.password_reset" // Account, UID: by somebody else than its owner
	KindAccountRenamed  = "account.renamed"        // Account, UID, Target: its former name
	KindGroupJoined     = "group.joined"           // Account, Target: the group
	KindGroupLeft       = "group.left"             // Account, Target
	KindKeyAdded        = "ssh_key.added"          // Account, Key: one more key opens it
	KindKeyRemoved      = "ssh_key.removed"        // Account, Key
	KindFileChanged     = "file.changed"           // File
	KindWatchStarted    = "watch.started"          // Watch: from At on, its changes are said
	KindWatchStopped    = "watch.stopped"          // Watch: they no longer are, or not all of them for that Account
)

// Why a period was lost.
const (
	LostJournal  = "journal_erased"     // the journal no longer holds where the agent was
	LostPosition = "position_lost"      // the agent no longer knows where it was
	LostCentre   = "centre_went_back"   // Host Telemetry no longer holds what it had acknowledged
	LostSuppress = "journal_rate_limit" // the journal itself dropped lines: Count
	LostReader   = "reader_stopped"     // what reads the journal for the agent did not run
)

// What is watched beside the journal. Logins are always: only their end is said, by a host whose system no
// longer records them.
const (
	WatchLogins   = "logins"
	WatchAccounts = "accounts"
	WatchFiles    = "files"
	WatchKeys     = "keys"
)

// What became of a file.
const (
	FileCreated = "created"
	FileChanged = "changed"
	FileRemoved = "removed"
)

// File is what the system says of a watched file, never what it holds. Removed, only Path and State.
type File struct {
	Path     string    `json:"path"`
	State    string    `json:"state"`
	Owner    string    `json:"owner,omitempty"` // its number when it has no name
	Mode     string    `json:"mode,omitempty"`  // 0640
	Size     int64     `json:"size,omitempty"`
	Modified time.Time `json:"modified,omitzero"` // as a program may have set it: the event's At is the system's
	SHA256   string    `json:"sha256,omitempty"`  // when the agent may read it
}

// Event is one observation. At and Until are the host's clock.
type Event struct {
	Kind    string    `json:"kind"`
	At      time.Time `json:"at"`
	Until   time.Time `json:"until,omitzero"`
	Account string    `json:"account,omitempty"` // empty after a failure: no account of that name on the host
	Target  string    `json:"target,omitempty"`  // whose rights were asked for
	Method  string    `json:"method,omitempty"`
	Address string    `json:"address,omitempty"`
	Port    int       `json:"port,omitempty"`
	Key     string    `json:"key,omitempty"`     // SHA256: and the fingerprint, as sshd writes it
	Session string    `json:"session,omitempty"` // the session an ephemeral certificate names: a claim until the Broker confirms it
	Program string    `json:"program,omitempty"`
	Refused bool      `json:"refused,omitempty"`
	Reason  string    `json:"reason,omitempty"`
	Count   int       `json:"count,omitempty"`
	UID     *int64    `json:"uid,omitempty"`
	File    *File     `json:"file,omitempty"`
	Watch   string    `json:"watch,omitempty"`
}

// Batch is what an agent sends. Its events follow one another: the first is number First, and what came
// before was acknowledged. Empty, it is a sign of life, and asks whether First is what comes next.
type Batch struct {
	First   int64   `json:"first"`
	Version string  `json:"version,omitempty"`
	Arch    string  `json:"arch,omitempty"`
	Behind  int     `json:"behind_seconds,omitempty"` // how late the agent reads the journal
	Events  []Event `json:"events,omitempty"`
}

// Ack answers a batch: 200, everything up to Last is kept; 409, First is not what comes next.
type Ack struct {
	Last   int64     `json:"last"`
	SHA256 string    `json:"sha256,omitempty"` // 409: of the last batch that held events
	LastAt time.Time `json:"last_at,omitzero"` // 409: when that one came
}

// EnrollRequest and EnrollAnswer register the key of the connection for a token.
type EnrollRequest struct {
	Token   string `json:"token"`
	Version string `json:"version,omitempty"`
	Arch    string `json:"arch,omitempty"`
}

type EnrollAnswer struct {
	Host string `json:"host"`
}

// The shape of each text. None admits a control character or a double quote: a name that holds one is not
// sent, and the line is counted. Only Windows has spaces in its names: read from a line, one never holds any.
var (
	windowsShape = regexp.MustCompile(`^[\pL\pN_.@\\$+#()&'-]+( [\pL\pN_.@\\$+#()&'-]+)*$`)
	accountShape = regexp.MustCompile(`^[\pL\pN_.@\\$+#-]{1,64}$`)
	methodShape  = regexp.MustCompile(`^[a-z][a-z0-9/-]{0,31}$`)
	keyShape     = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`)
	sessionShape = regexp.MustCompile(`^session_[0-9a-f]{16}$`)
	programShape = regexp.MustCompile(`^[!-~]{1,256}$`)
	pathShape    = regexp.MustCompile(`^(?:/|[A-Z]:\\)[!-~]{1,255}$`)
	modeShape    = regexp.MustCompile(`^[0-7]{4}$`)
	sha256Shape  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// ValidAccount and the others say whether a text may be sent.
func ValidAccount(s string) bool { return accountShape.MatchString(s) }
func ValidName(s string) bool { // an account or a group of Windows, its domain first, or of any other system
	return ValidAccount(s) || len(s) <= maxName && windowsShape.MatchString(s)
}
func ValidMethod(s string) bool  { return methodShape.MatchString(s) }
func ValidKey(s string) bool     { return keyShape.MatchString(s) }
func ValidSession(s string) bool { return sessionShape.MatchString(s) }
func ValidProgram(s string) bool { return programShape.MatchString(s) }
func ValidPath(s string) bool    { return pathShape.MatchString(s) }

const maxName = 256 // bytes

// The fields of each kind, by their name in JSON: those it must hold, then those it may. Any other is refused.
var fields = map[string][2][]string{
	KindLogin:        {{"account", "method", "address", "port"}, {"key", "session"}},
	KindLoginFailed:  {{"until", "address", "count"}, {"account", "method"}},
	KindSudo:         {{"account", "target"}, {"program", "refused"}},
	KindRemote:       {{"account", "method", "address"}, {"until", "count"}},
	KindRemoteFailed: {{"until", "address", "count"}, {"account", "method"}},
	KindStarted:      {{}, {}},
	KindLost:         {{"until", "reason"}, {"count"}},
	KindUnparsed:     {{"until", "program", "count"}, {}},
	KindUnverified:   {{"until", "program", "count"}, {}},

	KindAccountAdded:    {{"account", "uid"}, {}},
	KindAccountChanged:  {{"account", "uid"}, {}},
	KindAccountRemoved:  {{"account"}, {}},
	KindAccountEnabled:  {{"account", "uid"}, {}},
	KindAccountDisabled: {{"account", "uid"}, {}},
	KindPasswordReset:   {{"account", "uid"}, {}},
	KindAccountRenamed:  {{"account", "uid", "target"}, {}},
	KindGroupJoined:     {{"account", "target"}, {}},
	KindGroupLeft:       {{"account", "target"}, {}},
	KindKeyAdded:        {{"account", "key"}, {}},
	KindKeyRemoved:      {{"account", "key"}, {}},
	KindFileChanged:     {{"file"}, {}},
	KindWatchStarted:    {{"watch"}, {"account"}},
	KindWatchStopped:    {{"watch"}, {"account"}},
}

var reasons = []string{LostJournal, LostPosition, LostCentre, LostSuppress, LostReader}

// ValidKind says whether events of that kind exist.
func ValidKind(s string) bool { _, known := fields[s]; return known }

// IsLogin says whether events of that kind are of somebody who entered, from an address.
func IsLogin(kind string) bool { return kind == KindLogin || kind == KindRemote }

// Validate says why e is not an event, or nil.
func (e Event) Validate() error {
	allowed, known := fields[e.Kind]
	if !known {
		return errors.New("unknown kind")
	}
	set := map[string]bool{"until": !e.Until.IsZero(), "account": e.Account != "", "target": e.Target != "", "method": e.Method != "",
		"address": e.Address != "", "port": e.Port != 0, "key": e.Key != "", "session": e.Session != "", "program": e.Program != "",
		"refused": e.Refused, "reason": e.Reason != "", "count": e.Count != 0, "uid": e.UID != nil, "file": e.File != nil, "watch": e.Watch != ""}
	for _, name := range allowed[0] {
		if !set[name] {
			return fmt.Errorf("%s: no %s", e.Kind, name)
		}
	}
	for name, is := range set {
		if is && !slices.Contains(allowed[0], name) && !slices.Contains(allowed[1], name) {
			return fmt.Errorf("%s: %s does not belong there", e.Kind, name)
		}
	}
	name := ValidName
	if strings.HasPrefix(e.Kind, "ssh") || e.Kind == KindSudo { // read from a line, where a space would end it
		name = ValidAccount
	}
	for name, ok := range map[string]bool{
		"at":      plausible(e.At),
		"until":   e.Until.IsZero() || plausible(e.Until),
		"account": e.Account == "" || name(e.Account),
		"target":  e.Target == "" || name(e.Target),
		"method":  e.Method == "" || ValidMethod(e.Method),
		"address": e.Address == "" || validAddress(e.Address),
		"port":    e.Port >= 0 && e.Port <= 65535,
		"key":     e.Key == "" || ValidKey(e.Key),
		"session": e.Session == "" || ValidSession(e.Session),
		"program": e.Program == "" || ValidProgram(e.Program),
		"reason":  e.Reason == "" || slices.Contains(reasons, e.Reason),
		"count":   e.Count >= 0 && e.Count <= 1<<30,
		"uid":     e.UID == nil || *e.UID >= 0 && *e.UID < 1<<32,
		"file":    e.File == nil || e.File.valid(),
		"watch":   e.Watch == "" || slices.Contains([]string{WatchLogins, WatchAccounts, WatchFiles, WatchKeys}, e.Watch),
	} {
		if !ok {
			return fmt.Errorf("%s: unusable %s", e.Kind, name) // never the value
		}
	}
	return nil
}

func (f File) valid() bool {
	if f.State == FileRemoved {
		return f == File{Path: f.Path, State: f.State} && ValidPath(f.Path)
	}
	// Windows has neither a mode nor, for who may not read the access list, an owner.
	owned := ValidAccount(f.Owner) && modeShape.MatchString(f.Mode) || f.Owner == "" && f.Mode == "" && !strings.HasPrefix(f.Path, "/")
	return ValidPath(f.Path) && (f.State == FileCreated || f.State == FileChanged) && owned &&
		f.Size >= 0 && plausible(f.Modified) && (f.SHA256 == "" || sha256Shape.MatchString(f.SHA256))
}

// plausible: a host whose clock is wrong is still heard, a date no database keeps is not.
func plausible(t time.Time) bool { return t.Year() >= 1970 && t.Year() <= 9999 }

func validAddress(s string) bool {
	a, err := netip.ParseAddr(s)
	return err == nil && a.String() == s && !a.Is4In6() && a.Zone() == ""
}

// Address is how an event writes an address, or "" for what is none.
func Address(s string) string {
	a, err := netip.ParseAddr(s)
	if err != nil {
		return ""
	}
	return a.Unmap().WithZone("").String()
}

// Encode writes the batch of the first events that fit in one, and says how many they are.
func (b Batch) Encode() ([]byte, int, error) {
	const around = 512 // more than the rest of a batch
	n, size := 0, around
	for n < min(len(b.Events), MaxEvents) {
		one, err := plain(b.Events[n])
		if err != nil {
			return nil, 0, err
		}
		if size += len(one) + 1; size > MaxBatchBytes {
			break
		}
		n++
	}
	b.Events = b.Events[:n]
	data, err := plain(b)
	return data, n, err
}

// plain leaves & and the like as they are: escaped, a path of them would be six times as long.
func plain(v any) ([]byte, error) {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	err := enc.Encode(v)
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), err
}

// Decode reads a batch strictly: a field nobody defined, a host for one, refuses it whole. Its errors say
// no value.
func Decode(data []byte) (Batch, error) {
	if len(data) > MaxBatchBytes {
		return Batch{}, errors.New("the batch is too large")
	}
	var raw struct {
		First   int64             `json:"first"`
		Version string            `json:"version"`
		Arch    string            `json:"arch"`
		Behind  int               `json:"behind_seconds"`
		Events  []json.RawMessage `json:"events"`
	}
	if err := strict(data, &raw); err != nil {
		return Batch{}, errors.New("not a batch")
	}
	if raw.First < 0 || raw.First > 1<<60 || raw.Behind < 0 || raw.Behind > 1<<30 || len(raw.Events) > MaxEvents || len(raw.Events) > 0 && raw.First == 0 {
		return Batch{}, errors.New("a batch out of bounds")
	}
	b := Batch{First: raw.First, Version: raw.Version, Arch: raw.Arch, Behind: raw.Behind, Events: make([]Event, len(raw.Events))}
	for i, r := range raw.Events {
		if len(r) > MaxEventBytes {
			return Batch{}, fmt.Errorf("event %d is too large", i)
		}
		if err := strict(r, &b.Events[i]); err != nil {
			return Batch{}, fmt.Errorf("event %d is not one", i)
		}
		if err := b.Events[i].Validate(); err != nil {
			return Batch{}, fmt.Errorf("event %d: %w", i, err)
		}
	}
	return b, nil
}

func strict(data []byte, into any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("more than one value")
	}
	return nil
}
