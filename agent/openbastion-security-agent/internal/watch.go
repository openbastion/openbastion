package internal

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
)

const (
	// unread ends the fact that an account has a file of keys that cannot be read.
	unread     = "/unread"
	watchFile  = "watch.json"
	watchEvery = 10 * time.Second
	// maxRead bounds a file that is read whole.
	maxRead = 4 << 20
)

// The files that say who may enter and who may become root. This list is here and nowhere else: the centre
// cannot ask for another (ADR-0251, 12). A directory is watched with what it holds.
var watchedFiles = map[string][]string{
	"linux": {"/etc/group", "/etc/passwd", "/etc/ssh/sshd_config", "/etc/ssh/sshd_config.d", "/etc/sudoers", "/etc/sudoers.d"},
	// Its accounts are not in files that change with them.
	"darwin": {"/etc/ssh/sshd_config", "/etc/ssh/sshd_config.d", "/etc/sudoers", "/etc/sudoers.d"},
	// The first holds the keys that open every administrator of a Windows host.
	"windows": {`C:\ProgramData\ssh\administrators_authorized_keys`, `C:\ProgramData\ssh\sshd_config`, `C:\ProgramData\ssh\sshd_config.d`},
}[runtime.GOOS]

// facts is what was seen of this host, one text by name. The names begin with their family, and a slash.
type facts map[string]string

// seen is what is kept of it between two looks. Since is what the centre was told; Sending, what it will
// have been once it has acknowledged the event Last.
type seen struct {
	Since   facts  `json:"since"`
	Sending *facts `json:"sending,omitempty"`
	Last    int64  `json:"last,omitempty"`
}

// watcher compares this host with what it was.
type watcher struct {
	root string // "" but in tests
	keys string // what the privileged helper wrote
	name func(uid string) string
	now  func() time.Time

	kept seen
	next time.Time
	why  map[string]string // each family that cannot be read, as it was last logged
}

// change is one difference, and what is said of it: nothing, for what was already there on the first look.
type change struct {
	fact, value string
	gone        bool
	event       *hostevents.Event
}

// loadSeen gives what was told, now that last is known to be the last event the centre holds. A file that
// cannot be read is a first look: what changed meanwhile is then not known, and the watch is said to begin.
func loadSeen(dir string, last int64) seen {
	var s seen
	text, err := os.ReadFile(filepath.Join(dir, watchFile))
	if err != nil || json.Unmarshal(text, &s) != nil || s.Since == nil {
		return seen{Since: facts{}}
	}
	if s.Sending != nil && last >= s.Last {
		s.Since = *s.Sending
	}
	return seen{Since: s.Since}
}

func (s seen) save(dir string) error {
	text, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(dir, watchFile), append(text, '\n'))
}

// look sends what changed on this host since the last time.
func (a *Agent) look(ctx context.Context) error {
	if a.watch == nil || a.now().Before(a.watch.next) {
		return nil
	}
	a.watch.next = a.now().Add(watchEvery)
	for changes := a.watch.changes(); len(changes) > 0; {
		n, err := a.tell(ctx, changes)
		if err != nil {
			return err
		}
		changes = changes[n:]
	}
	return nil
}

// tell sends the first of changes, as many as a batch holds, and says how many they are.
func (a *Agent) tell(ctx context.Context, changes []change) (int, error) {
	n, events, after := 0, []hostevents.Event(nil), maps.Clone(a.watch.kept.Since)
	for _, c := range changes {
		if c.event != nil {
			if len(events) == maxTold {
				break
			}
			events = append(events, *c.event)
		}
		if n++; c.gone {
			delete(after, c.fact)
		} else {
			after[c.fact] = c.value
		}
	}
	keep := func(s seen) {
		if err := s.save(a.State); err != nil {
			a.problem(fmt.Sprintf("what was seen of this host cannot be written: %v", err))
		}
	}
	if len(events) > 0 {
		keep(seen{Since: a.watch.kept.Since, Sending: &after, Last: a.at.Last + int64(len(events))})
		if sent, err := a.deliver(ctx, events, a.same); err != nil {
			return 0, err
		} else if sent != len(events) {
			return 0, fmt.Errorf("%d events of %d in a batch", sent, len(events))
		}
	}
	a.watch.kept = seen{Since: after}
	keep(a.watch.kept)
	return n, nil
}

// maxTold events always fit in one batch.
const maxTold = (hostevents.MaxBatchBytes - 1024) / (hostevents.MaxEventBytes + 1)

// changes compares this host with what it was. A family that cannot be read is said not to be watched any
// more, and is compared again with the same facts once it can.
func (w *watcher) changes() []change {
	var out []change
	now := w.now().UTC()
	for _, family := range []struct {
		name string
		read func() (facts, error)
		said func(fact, value string, before *string) hostevents.Event
	}{
		{hostevents.WatchAccounts, w.accounts, saidOfAccount},
		{hostevents.WatchFiles, w.files, saidOfFile},
		{hostevents.WatchKeys, w.authorized, saidOfKey},
	} {
		on, known := "on/"+family.name, "known/"+family.name // on: it can be read; known: it once was
		is, err := family.read()
		_, was := w.kept.Since[on]
		w.explain(family.name, err)
		if err != nil {
			if was {
				out = append(out, change{fact: on, gone: true, event: &hostevents.Event{Kind: hostevents.KindWatchStopped, At: now, Watch: family.name}})
			}
			continue
		}
		_, first := w.kept.Since[known]
		first = !first
		if !was {
			out = append(out, change{fact: on, event: &hostevents.Event{Kind: hostevents.KindWatchStarted, At: now, Watch: family.name}})
		}
		if first {
			out = append(out, change{fact: known})
		}
		say := func(fact, value string, before *string) *hostevents.Event {
			if first && (family.name != hostevents.WatchKeys || !strings.HasSuffix(fact, unread)) {
				return nil
			}
			e := family.said(strings.TrimPrefix(fact, family.name+"/"), value, before)
			if e.At.IsZero() {
				e.At = now
			}
			return &e
		}
		names := slices.Collect(maps.Keys(is))
		for fact := range w.kept.Since {
			if _, still := is[fact]; !still && strings.HasPrefix(fact, family.name+"/") {
				names = append(names, fact)
			}
		}
		slices.Sort(names)
		for _, fact := range names {
			value, there := is[fact]
			before, had := w.kept.Since[fact]
			switch {
			case !there:
				out = append(out, change{fact: fact, gone: true, event: say(fact, before, nil)})
			case !had:
				none := ""
				out = append(out, change{fact: fact, value: value, event: say(fact, value, &none)})
			case value != before:
				out = append(out, change{fact: fact, value: value, event: say(fact, value, &before)})
			}
		}
	}
	return out
}

// explain logs why a family is not watched, once.
func (w *watcher) explain(family string, err error) {
	if err == nil || errors.Is(err, errElsewhere) || family == hostevents.WatchKeys && errors.Is(err, fs.ErrNotExist) { // nobody asked for it
		delete(w.why, family)
		return
	}
	if w.why == nil {
		w.why = map[string]string{}
	}
	if why := err.Error(); w.why[family] != why {
		w.why[family] = why
		log.Printf("openbastion-security-agent: what it watches of the %s cannot be read: %v", family, err)
	}
}

// errElsewhere: the changes of these are read in the journal.
var errElsewhere = errors.New("the accounts of this system are followed in its log")

// The three below say one difference: before is nil when it is gone, and points to "" when it is new.

func saidOfAccount(fact, value string, before *string) hostevents.Event {
	if member, in := strings.CutPrefix(fact, "member/"); in {
		group, account, _ := strings.Cut(member, "/")
		kind := hostevents.KindGroupJoined
		if before == nil {
			kind = hostevents.KindGroupLeft
		}
		return hostevents.Event{Kind: kind, Account: account, Target: group}
	}
	e := hostevents.Event{Kind: hostevents.KindAccountChanged, Account: strings.TrimPrefix(fact, "is/")}
	if before == nil {
		e.Kind = hostevents.KindAccountRemoved
		return e
	}
	if *before == "" {
		e.Kind = hostevents.KindAccountAdded
	}
	uid, _ := strconv.ParseUint(value, 10, 32) // accounts read it so
	e.UID = new(int64(uid))
	return e
}

func saidOfFile(path, value string, before *string) hostevents.Event {
	if before == nil {
		return hostevents.Event{Kind: hostevents.KindFileChanged, File: &hostevents.File{Path: path, State: hostevents.FileRemoved}}
	}
	var f struct {
		hostevents.File
		Changed time.Time `json:"changed"`
	}
	_ = json.Unmarshal([]byte(value), &f) // files wrote it
	f.Path, f.State = path, hostevents.FileChanged
	if *before == "" {
		f.State = hostevents.FileCreated
	}
	return hostevents.Event{Kind: hostevents.KindFileChanged, At: f.Changed, File: &f.File}
}

func saidOfKey(fact, _ string, before *string) hostevents.Event {
	if account, is := strings.CutSuffix(fact, unread); is { // whoever makes their own unreadable is named
		kind := hostevents.KindWatchStopped
		if before == nil {
			kind = hostevents.KindWatchStarted
		}
		return hostevents.Event{Kind: kind, Watch: hostevents.WatchKeys, Account: account}
	}
	account, key, _ := strings.Cut(fact, "/")
	kind := hostevents.KindKeyAdded
	if before == nil {
		kind = hostevents.KindKeyRemoved
	}
	return hostevents.Event{Kind: kind, Account: account, Key: key}
}

// accounts reads the local accounts and who is in which group, the primary one included. Nothing else of
// these files is kept. A name no event can hold is left out.
func (w *watcher) accounts() (facts, error) {
	list, groupList, err := hostAccounts(w.root)
	if err != nil {
		return nil, err
	}
	out, groups := facts{}, map[string]string{}
	in := func(group, account string) {
		if hostevents.ValidAccount(group) && hostevents.ValidAccount(account) {
			out[hostevents.WatchAccounts+"/member/"+group+"/"+account] = ""
		}
	}
	for _, g := range groupList {
		if _, named := groups[g.gid]; !named {
			groups[g.gid] = g.name
		}
		for _, account := range g.members {
			in(g.name, account)
		}
	}
	for _, p := range list {
		out[hostevents.WatchAccounts+"/is/"+p.name] = p.uid
		in(groups[p.gid], p.name)
	}
	if len(list) == 0 {
		return nil, errors.New("this host has no account") // its file is being written, or is not what it should be
	}
	return out, nil
}

type account struct{ name, uid, gid, home string }

type accountGroup struct {
	name, gid string
	members   []string
}

// fileAccounts reads the accounts and the groups of a system that keeps them in files.
func fileAccounts(root string) ([]account, []accountGroup, error) {
	passwd, err := readWhole(root + "/etc/passwd")
	if err != nil {
		return nil, nil, err
	}
	text, err := readWhole(root + "/etc/group")
	if err != nil {
		return nil, nil, err
	}
	var groups []accountGroup
	for line := range strings.Lines(string(text)) {
		if f := strings.Split(strings.TrimSpace(line), ":"); len(f) == 4 {
			groups = append(groups, accountGroup{name: f[0], gid: f[2], members: strings.Split(f[3], ",")})
		}
	}
	return readPasswd(passwd), groups, nil
}

func readPasswd(text []byte) []account {
	var out []account
	for line := range strings.Lines(string(text)) {
		f := strings.Split(strings.TrimRight(line, "\r\n"), ":")
		if len(f) != 7 || !hostevents.ValidAccount(f[0]) {
			continue
		}
		if _, err := strconv.ParseUint(f[2], 10, 32); err == nil {
			out = append(out, account{name: f[0], uid: f[2], gid: f[3], home: f[5]})
		}
	}
	return out
}

// files reads what the system says of the watched files: among its dates, the one no program chooses.
func (w *watcher) files() (facts, error) {
	out := facts{}
	add := func(path string) (fs.FileInfo, error) {
		info, err := os.Stat(w.root + path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		uid, mode, changed, err := describe(w.root+path, info)
		if err != nil {
			return nil, err
		}
		f := struct {
			hostevents.File
			Changed time.Time `json:"changed"`
		}{hostevents.File{Mode: mode, Size: info.Size(), Modified: info.ModTime().UTC()}, changed.UTC()}
		if uid != "" {
			f.Owner = w.name(uid)
		}
		if info.Mode().IsRegular() {
			if text, err := readWhole(w.root + path); err == nil {
				sum := sha256.Sum256(text)
				f.SHA256 = hex.EncodeToString(sum[:])
			}
		}
		text, err := json.Marshal(f)
		out[hostevents.WatchFiles+"/"+path] = string(text)
		return info, err
	}
	for _, path := range watchedFiles {
		info, err := add(path)
		if err != nil {
			return nil, err
		}
		if info == nil || !info.IsDir() {
			continue
		}
		in, err := os.ReadDir(w.root + path) // sudoers.d is closed on some systems: it is then watched alone
		if err != nil && !errors.Is(err, fs.ErrPermission) {
			return nil, err
		}
		for _, one := range in {
			if p := filepath.Join(path, one.Name()); hostevents.ValidPath(p) {
				if _, err := add(p); err != nil {
					return nil, err
				}
			}
		}
	}
	return out, nil
}

// authorized reads what the privileged helper last wrote, where it is installed and works.
func (w *watcher) authorized() (facts, error) {
	text, err := readWhole(w.keys)
	if err != nil {
		return nil, err
	}
	var k authorizedKeys
	if err := json.Unmarshal(text, &k); err != nil {
		return nil, err
	}
	if age := w.now().Sub(k.At); age > keysStale || age < -keysStale {
		return nil, errors.New("the helper that reads the authorized keys does not work any more")
	}
	out := facts{}
	for account, keys := range k.Accounts {
		for _, key := range keys {
			if hostevents.ValidAccount(account) && hostevents.ValidKey(key) {
				out[hostevents.WatchKeys+"/"+account+"/"+key] = ""
			}
		}
	}
	for _, account := range k.Unread { // some of their keys may be out of sight: none is said to be gone
		if !hostevents.ValidAccount(account) {
			continue
		}
		out[hostevents.WatchKeys+"/"+account+unread] = ""
		for fact := range w.kept.Since {
			if strings.HasPrefix(fact, hostevents.WatchKeys+"/"+account+"/") {
				out[fact] = ""
			}
		}
	}
	return out, nil
}

// readWhole reads a file that is one. Too long, it gives its beginning with the error.
func readWhole(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|dontWait, 0) // a pipe put there would wait for ever
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, errors.Join(err, errors.New("not a file"))
	}
	var text bytes.Buffer
	if n, err := io.Copy(&text, io.LimitReader(f, maxRead+1)); err != nil || n > maxRead {
		return text.Bytes(), errors.Join(err, errors.New("unreadable, or too long"))
	}
	return text.Bytes(), nil
}

func newWatcher(n names) *watcher {
	return &watcher{keys: DefaultKeys, now: time.Now, kept: seen{Since: facts{}}, name: func(uid string) string {
		if name, known := n.byUID(uid); known && hostevents.ValidAccount(name) {
			return name
		}
		return uid
	}}
}
