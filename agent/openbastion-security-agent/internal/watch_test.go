package internal

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
)

// place is a host of files only.
func newPlace(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for path, text := range map[string]string{
		"/etc/passwd":          "root:x:0:0::/root:/bin/bash\nalice:x:1000:1000:Alice Real Name:/home/alice:/bin/bash\n",
		"/etc/group":           "root:x:0:\nsudo:x:27:alice\nalice:x:1000:\n",
		"/etc/ssh/sshd_config": "PermitRootLogin no\n",
		"/etc/sudoers":         "secret rule\n",
		"/etc/shadow":          "root:$6$hash:1::::::\n",
	} {
		write(t, root+path, text)
	}
	return root
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (w *world) watching(a *Agent, root string) *Agent {
	a.watch = newWatcher(a.names)
	a.watch.root, a.watch.keys, a.watch.now = root, root+"/keys.json", a.now
	return a
}

// looked gives what a look at the host makes the agent say.
func looked(t *testing.T, w *world, a *Agent) (said []string) {
	t.Helper()
	before := len(w.events)
	w.now = w.now.Add(watchEvery)
	if err := a.look(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, e := range w.events[before:] {
		text := strings.TrimSpace(strings.Join([]string{e.Kind, e.Account, e.Target, e.Watch}, " "))
		if e.UID != nil {
			text += fmt.Sprint(" ", *e.UID)
		}
		if e.File != nil {
			text += " " + e.File.State + " " + e.File.Path
		}
		said = append(said, strings.Join(strings.Fields(text), " "))
	}
	return said
}

func want(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

func TestWatch_SaysWhatChangesAndNotWhatWasThere(t *testing.T) {
	w, root, state := newWorld(), newPlace(t), t.TempDir()
	a := w.watching(w.agent(state), root)
	if err := a.begin(t.Context()); err != nil {
		t.Fatal(err)
	}
	want(t, "the first look", looked(t, w, a), "watch.started accounts", "watch.started files")
	want(t, "nothing changed", looked(t, w, a))
	passwd, group := root+"/etc/passwd", root+"/etc/group"
	write(t, passwd, "root:x:0:0::/root:/bin/bash\nalice:x:0:1000::/home/alice:/bin/bash\nbob:x:1001:27::/home/bob:/bin/bash\n")
	want(t, "an account, its group, and another root", looked(t, w, a), "account.changed alice 0", "account.added bob 1001", "group.joined bob sudo", "file.changed changed /etc/passwd")
	write(t, group, "root:x:0:\nsudo:x:27:\nalice:x:1000:\n")
	want(t, "a member less", looked(t, w, a), "group.left alice sudo", "file.changed changed /etc/group")
	write(t, root+"/etc/ssh/sshd_config.d/00.conf", "PermitRootLogin yes\n")
	want(t, "a file in a directory", looked(t, w, a), "file.changed created /etc/ssh/sshd_config.d", "file.changed created /etc/ssh/sshd_config.d/00.conf")
	if err := os.Remove(root + "/etc/sudoers"); err != nil {
		t.Fatal(err)
	}
	want(t, "a file less", looked(t, w, a), "file.changed removed /etc/sudoers")

	// Half written, or gone: that is no news of its accounts.
	write(t, passwd, "")
	said := looked(t, w, a)
	want(t, "no account at all", said, "watch.stopped accounts", "file.changed changed /etc/passwd")

	// Stopped meanwhile, it says what changed without it.
	write(t, passwd, "root:x:0:0::/root:/bin/bash\n")
	a = w.watching(w.agent(state), root)
	if err := a.begin(t.Context()); err != nil {
		t.Fatal(err)
	}
	want(t, "after a stop", looked(t, w, a), "watch.started accounts", "account.removed alice", "account.removed bob", "group.left alice alice", "group.left bob sudo", "file.changed changed /etc/passwd")
	for _, e := range w.events {
		if err := e.Validate(); err != nil {
			t.Errorf("%+v: %v", e, err)
		}
	}
	sent, _ := json.Marshal(w.events)
	kept, _ := os.ReadFile(filepath.Join(state, watchFile))
	for _, text := range []string{string(sent), string(kept)} {
		for _, secret := range []string{"Real Name", "hash", "shadow", "secret rule", "PermitRoot"} {
			if strings.Contains(text, secret) {
				t.Errorf("%q leaves the host, or is kept", secret)
			}
		}
	}
}

// T6: whoever edits a file and puts its date back does not choose the other one.
func TestWatch_ADatePutBackIsSeen(t *testing.T) {
	w, root := newWorld(), newPlace(t)
	a := w.watching(begun(t, w), root)
	looked(t, w, a)
	path := root + "/etc/sudoers"
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	write(t, path, "secret RULE\n") // as long as before
	if err := os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	want(t, "the same date and size", looked(t, w, a), "file.changed changed /etc/sudoers")
	e := w.events[len(w.events)-1]
	if !e.File.Modified.Equal(before.ModTime()) || !e.At.After(before.ModTime()) || time.Since(e.At) > time.Minute {
		t.Errorf("at %v, modified %v, was %v", e.At, e.File.Modified, before.ModTime())
	}
}

func TestWatch_TheKeysOfTheHelper(t *testing.T) {
	w, root := newWorld(), newPlace(t)
	a := w.watching(begun(t, w), root)
	looked(t, w, a)
	key := func(c string) string { return "SHA256:" + strings.Repeat(c, 43) }
	give := func(k authorizedKeys) {
		k.At = w.now
		text, _ := json.Marshal(k)
		write(t, a.watch.keys, string(text))
	}
	give(authorizedKeys{Accounts: map[string][]string{"alice": {key("a")}, "bob": {key("b")}}})
	want(t, "the helper begins", looked(t, w, a), "watch.started keys")
	give(authorizedKeys{Accounts: map[string][]string{"alice": {key("a"), key("c"), "not a key"}}, Unread: []string{"bob"}})
	want(t, "a key more, and bob's home does not answer", looked(t, w, a), "ssh_key.added alice", "watch.stopped bob keys")
	if got := w.events[len(w.events)-2].Key; got != key("c") {
		t.Error(got)
	}
	give(authorizedKeys{Accounts: map[string][]string{"alice": {key("c")}}})
	want(t, "keys less", looked(t, w, a), "ssh_key.removed alice", "ssh_key.removed bob", "watch.started bob keys")
	// Whoever makes one of their files unreadable hides none of the others.
	give(authorizedKeys{Accounts: map[string][]string{"alice": {key("c"), key("e")}}, Unread: []string{"alice"}})
	want(t, "a key more beside a file that cannot be read", looked(t, w, a), "ssh_key.added alice", "watch.stopped alice keys")
	give(authorizedKeys{Accounts: map[string][]string{"alice": {key("c")}}})
	want(t, "readable again", looked(t, w, a), "ssh_key.removed alice", "watch.started alice keys")
	w.now = w.now.Add(keysStale)
	want(t, "the helper works no more", looked(t, w, a), "watch.stopped keys")
	want(t, "said once", looked(t, w, a))
	give(authorizedKeys{Accounts: map[string][]string{"alice": {key("c"), key("d")}}})
	want(t, "it works again", looked(t, w, a), "watch.started keys", "ssh_key.added alice")
}

// Whatever answers are lost, and wherever the agent is killed, each change is said once.
func TestWatch_StoppedAnywhereItLosesAndRepeatsNothing(t *testing.T) {
	for seed := range uint64(40) {
		r, w, root, state := rand.New(rand.NewPCG(seed, 1)), newWorld(), newPlace(t), t.TempDir()
		a := w.watching(w.agent(state), root)
		if err := a.begin(t.Context()); err != nil {
			t.Fatal(err)
		}
		looked(t, w, a)
		lines, added := "root:x:0:0::/root:/bin/bash\n", 0
		for range 8 {
			for range r.IntN(300) { // some do not fit in one batch
				lines += fmt.Sprintf("u%d:x:%d:9:::\n", added, 2000+added)
				added++
			}
			write(t, root+"/etc/passwd", lines)
			// Killed while it sends one of them, which the centre then holds or not.
			left, post := r.IntN(3), a.post
			a.post = func(ctx context.Context, body []byte) (reply, hostevents.Ack, error) {
				if left--; left != 0 {
					return post(ctx, body)
				}
				if r.IntN(2) == 0 {
					_, _, _ = post(ctx, body)
				}
				panic("killed")
			}
			w.now = w.now.Add(watchEvery)
			func() {
				defer func() {
					if recover() != nil {
						a = w.watching(w.agent(state), root)
						if err := a.begin(t.Context()); err != nil {
							t.Fatal(err)
						}
					}
				}()
				if err := a.look(t.Context()); err != nil {
					t.Fatal(err)
				}
				a.post = post
			}()
		}
		looked(t, w, a)
		seen := map[string]int{}
		for _, e := range w.events {
			if e.Kind == hostevents.KindAccountAdded {
				seen[e.Account]++
			}
		}
		if len(seen) != added {
			t.Fatalf("seed %d: %d accounts said, %d added", seed, len(seen), added)
		}
		for name, n := range seen {
			if n != 1 {
				t.Fatalf("seed %d: %s is said %d times", seed, name, n)
			}
		}
	}
}

func TestAuthorizedKeys_GivesFingerprintsAndNothingElse(t *testing.T) {
	root := newPlace(t)
	make := func(name string) (public, print string) {
		path := filepath.Join(t.TempDir(), name)
		kind := "ed25519"
		if name == "rsa" {
			kind = "rsa"
		}
		if out, err := exec.Command("ssh-keygen", "-q", "-t", kind, "-N", "", "-C", "who@where", "-f", path).CombinedOutput(); err != nil {
			t.Skipf("ssh-keygen: %v %s", err, out)
		}
		public = read(t, path+".pub")
		out, err := exec.Command("ssh-keygen", "-l", "-f", path+".pub").Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(public), strings.Fields(string(out))[1]
	}
	plain, plainPrint := make("plain")
	rsa, rsaPrint := make("rsa")
	other, otherPrint := make("other")
	write(t, root+"/etc/passwd", "root:x:0:0::/root:/bin/bash\nalice:x:1000:1000::/home/alice:/bin/bash\nbob:x:1001:1001::/home/bob:/bin/bash\ncarol:x:1002:1::/home/carol:/bin/bash\ndave:x:1003:1::/home/dave:/bin/bash\n")
	write(t, root+"/home/alice/.ssh/authorized_keys", "# "+other+"\n\n"+plain+"\n"+`command="say \"hi there\"; `+other+`",no-pty `+rsa+"\nssh-ed25519 AAAA nonsense\n"+strings.Replace(other, "ssh-ed25519", "ssh-ed25518", 1)+"\nhunter2 hunter2\n")
	write(t, root+"/home/bob/.ssh/keep", "")
	if err := os.Symlink(root+"/etc/shadow", root+"/home/bob/.ssh/authorized_keys"); err != nil {
		t.Fatal(err)
	}
	write(t, root+"/home/carol/.ssh/keep", "")
	if err := syscall.Mkfifo(root+"/home/carol/.ssh/authorized_keys", 0o644); err != nil {
		t.Fatal(err)
	}
	write(t, root+"/home/dave/.ssh/authorized_keys", other+"\n"+strings.Repeat("#\n", maxRead))
	now, path := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), filepath.Join(t.TempDir(), "keys.json")
	if err := writeAuthorizedKeys(root, path, now); err != nil {
		t.Fatal(err)
	}
	prints := []string{plainPrint, rsaPrint}
	slices.Sort(prints)
	expected, _ := json.Marshal(authorizedKeys{At: now, Accounts: map[string][]string{"alice": prints, "dave": {otherPrint}}, Unread: []string{"carol", "dave"}})
	if got := read(t, path); got != string(expected) {
		t.Errorf("\n got %s\nwant %s", got, expected)
	}

	// Where sshd is told to look, for everybody or for some.
	write(t, root+"/etc/ssh/sshd_config", "Include conf.d/*.conf\nMatch User bob\n  AuthorizedKeysFile /etc/keys/%u .ssh/%U%%\n")
	write(t, root+"/etc/ssh/conf.d/a.conf", "Match User x\nAuthorizedKeysFile none\n")
	write(t, root+"/etc/keys/bob", other+"\n")
	write(t, root+"/home/bob/.ssh/1001%", plain+"\n")
	both := []string{plainPrint, otherPrint}
	slices.Sort(both)
	if err := writeAuthorizedKeys(root, path, now); err != nil {
		t.Fatal(err)
	}
	if got := read(t, path); !strings.Contains(got, `"bob":["`+strings.Join(both, `","`)+`"]`) || !strings.Contains(got, `"alice":[`) {
		t.Errorf("a file for some takes the place of the default, or is not read: %s", got)
	}
	if got := keyFiles(root); !slices.Equal(got, []string{"/etc/keys/%u", ".ssh/%U%%", ".ssh/authorized_keys", ".ssh/authorized_keys2"}) {
		t.Errorf("%q", got)
	}
	write(t, root+"/etc/ssh/conf.d/a.conf", "AuthorizedKeysFile=\"%h/only\"\n")
	if got := keyFiles(root); !slices.Equal(got, []string{"%h/only", "/etc/keys/%u", ".ssh/%U%%"}) {
		t.Errorf("%q", got)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

// Whatever a user puts there, what comes out is a fingerprint or nothing.
func FuzzFingerprint(f *testing.F) {
	f.Add("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl x")
	f.Add(`command="a b" ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAAA`)
	f.Fuzz(func(t *testing.T, line string) {
		if got := fingerprint(line); got != "" && !hostevents.ValidKey(got) {
			t.Fatalf("%q: %q", line, got)
		}
	})
}
