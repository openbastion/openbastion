package internal

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	// DefaultKeys is where the privileged helper leaves what it read, for this agent's group only.
	DefaultKeys = "/run/openbastion-security-agent-keys/keys.json"

	// keysStale is how old it may be: the helper runs every minute.
	keysStale = 5 * time.Minute
)

// authorizedKeys is all that the helper gives: for each account, the fingerprints of the keys that open it.
type authorizedKeys struct {
	At       time.Time           `json:"at"`
	Accounts map[string][]string `json:"accounts"`
	Unread   []string            `json:"unread,omitempty"` // accounts with a file that could not be read, or not to its end
}

// WriteAuthorizedKeys is the privileged helper (ADR-0251, 26). It may read any file of this host, so it
// takes no input, has no network, and gives nothing but fingerprints of public keys: a line that is not
// one leaves nothing behind, were a user to put /etc/shadow where their keys should be.
func WriteAuthorizedKeys(path string) error { return writeAuthorizedKeys("", path, time.Now()) }

func writeAuthorizedKeys(root, path string, now time.Time) error {
	passwd, err := readWhole(root + "/etc/passwd")
	if err != nil {
		return err
	}
	patterns := keyFiles(root)
	out := authorizedKeys{At: now.UTC(), Accounts: map[string][]string{}}
	for _, a := range readPasswd(passwd) {
		keys, unread := map[string]bool{}, false
		for _, pattern := range patterns {
			file := strings.NewReplacer("%%", "%", "%h", a.home, "%u", a.name, "%U", a.uid).Replace(pattern)
			if !filepath.IsAbs(file) {
				file = filepath.Join(a.home, file)
			}
			text, err := readWhole(filepath.Join(root, file))
			if err != nil {
				unread = unread || !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR)
			}
			for line := range strings.Lines(string(text)) {
				if key := fingerprint(line); key != "" {
					keys[key] = true
				}
			}
		}
		if unread { // which hides nothing of what could be read
			out.Unread = append(out.Unread, a.name)
		}
		if len(keys) > 0 {
			out.Accounts[a.name] = slices.Sorted(maps.Keys(keys))
		}
	}
	text, err := json.Marshal(out)
	if err != nil {
		return err
	}
	beside := path + ".new"
	if err := os.WriteFile(beside, text, 0o640); err != nil {
		return err
	}
	return os.Rename(beside, path)
}

// keyFiles reads in the configuration of sshd where the keys are: every place it names, whomever it names
// it for. Too many places are read rather than too few.
func keyFiles(root string) []string {
	var out []string
	named := false // for everybody: the default no longer holds
	var read func(path string, matched bool, depth int) bool
	read = func(path string, matched bool, depth int) bool {
		text, err := readWhole(path)
		if err != nil || depth > 16 {
			return matched
		}
		for line := range strings.Lines(string(text)) {
			words := strings.FieldsFunc(strings.ReplaceAll(line, `"`, ""), func(r rune) bool { return strings.ContainsRune(" \t\r\n=", r) })
			if len(words) < 2 {
				continue
			}
			switch strings.ToLower(words[0]) {
			case "match":
				matched = !strings.EqualFold(words[1], "all")
			case "authorizedkeysfile":
				named = named || !matched
				for _, w := range words[1:] {
					if w != "none" && !strings.HasPrefix(w, "#") && !slices.Contains(out, w) {
						out = append(out, w)
					}
				}
			case "include":
				for _, pattern := range words[1:] {
					if !filepath.IsAbs(pattern) {
						pattern = "/etc/ssh/" + pattern
					}
					files, _ := filepath.Glob(root + pattern)
					for _, f := range files {
						read(f, matched, depth+1) // a Match ends with its file
					}
				}
			}
		}
		return matched
	}
	read(root+"/etc/ssh/sshd_config", false, 0)
	if !named {
		out = append(out, ".ssh/authorized_keys", ".ssh/authorized_keys2")
	}
	return out
}

// fingerprint gives that of the key a line of authorized_keys holds, as sshd writes it, or nothing.
func fingerprint(line string) string {
	line = strings.TrimSpace(line)
	if line == "" || line[0] == '#' {
		return ""
	}
	if key := keyAt(line); key != "" {
		return key
	}
	// Options come first, and a space between quotes does not end them.
	quoted := false
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case c == '\\' && i+1 < len(line) && line[i+1] == '"':
			i++
		case c == '"':
			quoted = !quoted
		case (c == ' ' || c == '\t') && !quoted:
			return keyAt(strings.TrimLeft(line[i:], " \t"))
		}
	}
	return ""
}

func keyAt(text string) string {
	words := strings.Fields(text)
	if len(words) < 2 {
		return ""
	}
	blob, err := base64.StdEncoding.DecodeString(words[1])
	if err != nil || len(blob) < 4 {
		return ""
	}
	// The key says its own type: what merely looks like one does not.
	if n := binary.BigEndian.Uint32(blob); uint64(n) != uint64(len(words[0])) || len(blob) <= 4+len(words[0]) || string(blob[4:4+n]) != words[0] {
		return ""
	}
	sum := sha256.Sum256(blob)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}
