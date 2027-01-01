//go:build unix

package internal

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestAuthorizedKeys_GivesFingerprintsAndNothingElse(t *testing.T) {
	accountsInFiles(t)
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
