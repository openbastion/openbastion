package sshcodec

// rsync through the proxy (ADR-0082): the server side of rsync's remote mode, `rsync --server`
// for a push to the target and `rsync --server --sender` for a pull from it, run by an SSH exec.
// The command is read by a tokenizer of its own, never by a shell; it is accepted only within a
// closed grammar, then written again in a canonical form, every word single-quoted, which is
// what the target runs. Before the target starts it, the transfer is recorded; when it ends, its
// exit status, duration and byte counts are. The stream is relayed as it is: no file is named,
// sized or hashed in this first version (ADR-0082 § 7).

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// MaxRsyncCommand bounds the exec command read: the longest a client of the accepted grammar
// sends is a few hundred bytes.
const MaxRsyncCommand = 4096

// MaxRsyncPath bounds the path on the target.
const MaxRsyncPath = 1024

// RsyncCommand is an accepted `rsync --server [--sender] -<flags>[e<capabilities>] [options] . <path>`.
type RsyncCommand struct {
	Upload  bool     // no --sender: the client sends, the target receives
	Path    string   // the path on the target, unescaped
	Options []string // the options as received, after --server and --sender, in their order
	Line    string   // the canonical command relayed to the target, every word single-quoted
}

// rsyncShortFlags are the letters a server-mode flag cluster may hold before its `e`: archive
// (-rlptgoD), verbosity, compression, checksums, dry run, links, ACLs and extended attributes,
// and the other options whose only effect is on how the files of the named path are compared or
// written. Anything that names another file on the target (a backup, a log, a list read from it)
// is not here: such options are long, and refused below. The letters after `e` are the
// protocol's capabilities, not options (`-e.iLsfxCIvu`).
const rsyncShortFlags = "vqlogDtprzcnHAXuSWxdROJEkKLmyIi"

// rsyncLongOptions are the long options a server may be given that only change how the named
// path is compared or written. The value of each is checked by its function.
var rsyncLongOptions = map[string]func(v string, has bool) bool{
	"--delete":            noValue,
	"--delete-before":     noValue,
	"--delete-during":     noValue,
	"--delete-delay":      noValue,
	"--delete-after":      noValue,
	"--partial":           noValue,
	"--inplace":           noValue,
	"--append":            noValue,
	"--append-verify":     noValue,
	"--size-only":         noValue,
	"--ignore-existing":   noValue,
	"--existing":          noValue,
	"--numeric-ids":       noValue,
	"--compress-level":    func(v string, has bool) bool { return has && len(v) == 1 && v[0] >= '0' && v[0] <= '9' },
	"--bwlimit":           func(v string, has bool) bool { return has && digits(v, 9) },
	"--timeout":           func(v string, has bool) bool { return has && digits(v, 6) },
	"--log-format":        func(v string, has bool) bool { return has && v == "X" }, // what -P and -i send
	"--modify-window":     func(v string, has bool) bool { return has && digits(v, 3) },
	"--max-delete":        func(v string, has bool) bool { return has && digits(v, 9) },
	"--checksum-seed":     func(v string, has bool) bool { return has && digits(v, 10) },
	"--no-implied-dirs":   noValue,
	"--omit-dir-times":    noValue,
	"--omit-link-times":   noValue,
	"--preallocate":       noValue,
	"--safe-links":        noValue,
	"--keep-dirlinks":     noValue,
	"--hard-links":        noValue,
	"--fuzzy":             noValue,
	"--whole-file":        noValue,
	"--no-whole-file":     noValue,
	"--ignore-times":      noValue,
	"--update":            noValue,
	"--force":             noValue,
	"--delay-updates":     noValue,
	"--prune-empty-dirs":  noValue,
	"--one-file-system":   noValue,
	"--copy-unsafe-links": noValue,
}

func noValue(_ string, has bool) bool { return !has }

func digits(v string, max int) bool {
	if v == "" || len(v) > max {
		return false
	}
	for _, r := range v {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// ParseRsyncCommand accepts exactly the server side of rsync's remote mode, in the grammar of
// ADR-0082, and nothing a shell on the target could read as anything else. Refused, among
// others: another program, the daemon (`--daemon`, rsync://), --rsync-path, --secluded-args
// (-s, which hides the path in the stream), options that name another file on the target
// (--log-file, --temp-dir, --partial-dir, --backup-dir, --*-dest, --files-from…),
// --remove-source-files, several paths, wildcards, "..", control characters, and any quoting
// other than a backslash before a space.
func ParseRsyncCommand(cmd string) (RsyncCommand, bool) {
	if len(cmd) > MaxRsyncCommand || !utf8.ValidString(cmd) {
		return RsyncCommand{}, false
	}
	words, ok := rsyncWords(cmd)
	if !ok || len(words) < 5 || words[0] != "rsync" || words[1] != "--server" {
		return RsyncCommand{}, false
	}
	var c RsyncCommand
	c.Upload = true
	rest := words[2:]
	if rest[0] == "--sender" {
		c.Upload = false
		rest = rest[1:]
	}
	// The flag cluster comes first, then the long options, then ".", then the one path.
	if len(rest) < 3 || !rsyncCluster(rest[0]) {
		return RsyncCommand{}, false
	}
	c.Options = append(c.Options, rest[0])
	i := 1
	for ; i < len(rest) && rest[i] != "."; i++ {
		name, value, has := strings.Cut(rest[i], "=")
		check, known := rsyncLongOptions[name]
		if !known || !check(value, has) {
			return RsyncCommand{}, false
		}
		c.Options = append(c.Options, rest[i])
	}
	if i != len(rest)-2 || rest[i] != "." {
		return RsyncCommand{}, false
	}
	p := rest[len(rest)-1]
	if !rsyncPath(p) {
		return RsyncCommand{}, false
	}
	c.Path = p
	line := []string{"rsync", "--server"}
	if !c.Upload {
		line = append(line, "--sender")
	}
	line = append(line, c.Options...)
	line = append(line, ".", p)
	for j, w := range line {
		line[j] = shellQuote(w)
	}
	c.Line = strings.Join(line, " ")
	return c, true
}

// rsyncWords splits the command on single spaces. A backslash is accepted only before a space,
// which it keeps in the word (how rsync 3.2.4 and later protect a path with spaces); any other
// backslash, any quote, any other blank, any control character refuses the command.
func rsyncWords(cmd string) ([]string, bool) {
	var words []string
	var w strings.Builder
	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		switch {
		case ch == ' ':
			if w.Len() == 0 {
				return nil, false // two spaces, or a leading one: not what a client writes
			}
			words = append(words, w.String())
			w.Reset()
		case ch == '\\':
			if i+1 >= len(cmd) || cmd[i+1] != ' ' {
				return nil, false
			}
			w.WriteByte(' ')
			i++
		// Defense in depth: every word is checked again below (a closed list of options, a path
		// of a closed alphabet), so no test can tell this line is here; it stays so that a word
		// a later change lets through is still never one a shell reads.
		case ch < 0x20 || ch == 0x7f || strings.IndexByte("'\"`$;&|<>(){}*?[]!#\t", ch) >= 0:
			return nil, false
		default:
			w.WriteByte(ch)
		}
	}
	if w.Len() == 0 {
		return nil, false // a trailing space, or nothing
	}
	return append(words, w.String()), true
}

// rsyncCluster accepts `-<flags>` or `-<flags>e<capabilities>`: flags from rsyncShortFlags, at
// least one, each once; capabilities an optional protocol number, a dot and letters. A cluster
// that holds `s` before its `e` asks for --secluded-args, and is refused.
func rsyncCluster(w string) bool {
	if len(w) < 2 || w[0] != '-' || w[1] == '-' {
		return false
	}
	flags, caps, hasCaps := strings.Cut(w[1:], "e")
	if flags == "" && !hasCaps {
		return false
	}
	seen := map[rune]bool{}
	for _, r := range flags {
		if !strings.ContainsRune(rsyncShortFlags, r) || seen[r] {
			return false
		}
		seen[r] = true
	}
	if !hasCaps {
		return true
	}
	num, letters, dot := strings.Cut(caps, ".")
	if !dot || len(num) > 3 || len(letters) > 32 || (num != "" && !digits(num, 3)) {
		return false
	}
	for _, r := range letters {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return true
}

// rsyncPath accepts the path on the target: letters, digits, ._/-+@~,=: and spaces, no "..",
// no leading "-" (it would read as an option), no leading "~" (quoted, no shell expands it: a
// path relative to the home directory is written without it), at most MaxRsyncPath bytes. Wildcards are refused:
// the sender would expand them on the target.
func rsyncPath(p string) bool {
	if p == "" || len(p) > MaxRsyncPath || p[0] == '-' || p[0] == '~' || p[0] == ' ' || strings.HasSuffix(p, " ") {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".." {
			return false
		}
	}
	for _, r := range p {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._/-+@~,=: ", r)) {
			return false
		}
	}
	return true
}

// shellQuote is w in single quotes, as a POSIX shell reads it: the grammar admits no single
// quote, so none needs escaping, but one would be escaped all the same.
func shellQuote(w string) string {
	return "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
}

// rsyncDescription is what the recording says of a transfer: its direction, the path, and the
// options, each quoted (a path does not forge a line in the recording).
func rsyncDescription(c RsyncCommand) string {
	way := map[bool]string{true: "upload to", false: "download from"}[c.Upload]
	opts := make([]string, len(c.Options))
	for i, o := range c.Options {
		opts[i] = q(o)
	}
	return fmt.Sprintf("rsync %s %s (options %s)", way, q(c.Path), strings.Join(opts, " "))
}

// countingWriter counts the bytes written through it.
type countingWriter struct {
	w io.Writer
	n atomic.Int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n.Add(int64(n))
	return n, err
}

// rsyncEnd is the line recorded when the transfer ends: its exit status, how long it ran, and the
// bytes of the rsync stream each way. They are counts of the encoded stream, never sizes of files
// (ADR-0082 § 7).
func rsyncEnd(c RsyncCommand, exit int, took time.Duration, up, down int64) string {
	way := map[bool]string{true: "upload to", false: "download from"}[c.Upload]
	return fmt.Sprintf("rsync %s %s ended: exit %d, %s, stream %d bytes client to target, %d bytes target to client",
		way, q(c.Path), exit, took.Round(time.Millisecond), up, down)
}

// rsyncCutRecordTimeout bounds the recording of a cut transfer's end: the session is over, and
// its end must not wait on a recorder that does not answer.
const rsyncCutRecordTimeout = 2 * time.Second

// rsyncCutEnd is the line recorded when the session is cut (revoked or expired) in the middle of a
// transfer: no exit status (the target's rsync was stopped, not finished), the duration and the
// stream counts up to the cut.
func rsyncCutEnd(c RsyncCommand, took time.Duration, up, down int64) string {
	way := map[bool]string{true: "upload to", false: "download from"}[c.Upload]
	return fmt.Sprintf("rsync %s %s cut by the end of the session, after %s, stream %d bytes client to target, %d bytes target to client",
		way, q(c.Path), took.Round(time.Millisecond), up, down)
}

// errRsyncNotRecorded: the start of the transfer was not acknowledged; the target did not start.
var errRsyncNotRecorded = errors.New("rsync: the transfer was not recorded; the target did not start it")

// recordRsyncStart records the transfer before the target starts it (ADR-0082 § 5).
func recordRsyncStart(ctx context.Context, events EventRecorder, c RsyncCommand) error {
	if err := recordBefore(ctx, events, rsyncDescription(c)); err != nil {
		return fmt.Errorf("%w: %w", errRsyncNotRecorded, err)
	}
	return nil
}

// exitStatusOf is the status a target's Wait gave, as an SSH server sends it.
func exitStatusOf(err error) int {
	if err == nil {
		return 0
	}
	type statuser interface{ ExitStatus() int }
	var s statuser
	if errors.As(err, &s) {
		return s.ExitStatus()
	}
	return 255
}
