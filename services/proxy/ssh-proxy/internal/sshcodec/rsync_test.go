package sshcodec

// The grammar of rsync's server side through the proxy (ADR-0082): what real clients send is
// accepted, and written again as the target will run it; everything else is refused.

import (
	"strings"
	"testing"
)

// What rsync 3.2.8 sends as its remote command, captured from the client (`-e` a script that
// writes its arguments), for the options a user is likely to give.
var realRsyncCommands = []struct {
	cmd    string
	upload bool
	path   string
}{
	{`rsync --server -logDtpre.iLsfxCIvu . /dst/`, true, "/dst/"},
	{`rsync --server --sender -logDtpre.iLsfxCIvu . /src\ dir/`, false, "/src dir/"},
	{`rsync --server -vlogDtpre.iLsfxCIvu . /dst/`, true, "/dst/"},
	{`rsync --server -logDtprze.iLsfxCIvu . /dst/`, true, "/dst/"},
	{`rsync --server -logDtpre.iLsfxCIvu --delete . /dst/`, true, "/dst/"},
	{`rsync --server -logDtpre.iLsfxCIvu --partial . /dst/`, true, "/dst/"},
	{`rsync --server -nlogDtpre.iLsfxCIvu . /dst/`, true, "/dst/"},
	{`rsync --server -logDtprce.iLsfxCIvu . /dst/`, true, "/dst/"},
	{`rsync --server -tre.iLsfxCIvu . dst`, true, "dst"},
	{`rsync --server -logDtpre.iLsfxCIvu --log-format=X --partial . /dst/`, true, "/dst/"},
	{`rsync --server --sender -lHogDtpre.iLsfxCIvu . /src/`, false, "/src/"},
	{`rsync --server --sender -logDtpre.iLsfxCIvu --inplace . /src/`, false, "/src/"},
	{`rsync --server -logDtpre.iLsfxCIvu --append . /dst/`, true, "/dst/"},
	{`rsync --server -logDtpre.iLsfxCIvu --compress-level=3 . /dst/`, true, "/dst/"},
	{`rsync --server --sender -logDtpre.iLsfxCIvu --bwlimit=100 . /src/`, false, "/src/"},
	{`rsync --server -logDtpAXre.iLsfxCIvu . /dst/`, true, "/dst/"},
	{`rsync --server -logDtpre.iLsfxCIvu . backups/2026-12-06/db.sql`, true, "backups/2026-12-06/db.sql"},
	{`rsync --server -logDtpr . /dst/`, true, "/dst/"}, // an old client, without capabilities
	{`rsync --server -logDtpre31.iLsfxCIvu . /dst/`, true, "/dst/"},
}

func TestParseRsyncCommand_WhatRealClientsSend_IsAccepted(t *testing.T) {
	for _, c := range realRsyncCommands {
		got, ok := ParseRsyncCommand(c.cmd)
		if !ok {
			t.Errorf("%q refused", c.cmd)
			continue
		}
		if got.Upload != c.upload || got.Path != c.path {
			t.Errorf("%q: upload %v path %q, want %v %q", c.cmd, got.Upload, got.Path, c.upload, c.path)
		}
	}
}

func TestParseRsyncCommand_TheTargetRunsACanonicalLine_EveryWordQuoted(t *testing.T) {
	got, ok := ParseRsyncCommand(`rsync --server --sender -logDtpre.iLsfxCIvu --partial . /src\ dir/`)
	if !ok {
		t.Fatal("refused")
	}
	want := `'rsync' '--server' '--sender' '-logDtpre.iLsfxCIvu' '--partial' '.' '/src dir/'`
	if got.Line != want {
		t.Fatalf("line %s, want %s", got.Line, want)
	}
	if strings.Join(got.Options, " ") != "-logDtpre.iLsfxCIvu --partial" {
		t.Fatalf("options %q", got.Options)
	}
	if shellQuote("a'b") != `'a'\''b'` {
		t.Fatalf("a single quote is not escaped: %s", shellQuote("a'b"))
	}
}

func TestParseRsyncCommand_EverythingElse_IsRefused(t *testing.T) {
	long := "rsync --server -logDtpre.iLsfxCIvu . /" + strings.Repeat("a", MaxRsyncPath)
	for _, cmd := range []string{
		"", "rsync", "rsync --server", "rsync --server -a .",
		// another program, or rsync in another role
		`sh -c 'rsync --server -a . /x'`, `bash -c id`, `/usr/bin/rsync --server -a . /x`,
		`rsync -a . /x`, `rsync --daemon`, `rsync --server --daemon .`, `rsync --server -a . rsync://h/m`,
		`scp -t /x`,
		// the server side, but with what ADR-0082 refuses
		`rsync --server -logDtpre.iLsfxCIvu --rsync-path=/tmp/evil . /x`,
		`rsync --server -slogDtpre.iLsfxCIvu`,                         // --secluded-args: the path is in the stream
		`rsync --server -slogDtpre.iLsfxCIvu . /x`,                    // the same, with a path
		`rsync --server -logDtpre.iLsfxCIvu --secluded-args . /x`,     // spelled long
		`rsync --server -logDtpre.iLsfxCIvu --log-file=/tmp/l . /x`,   // names another file
		`rsync --server -logDtpre.iLsfxCIvu --temp-dir=/tmp . /x`,     // names another file
		`rsync --server -logDtpre.iLsfxCIvu --partial-dir=/x . /y`,    // names another file
		`rsync --server -logDtpre.iLsfxCIvu --backup-dir=/x . /y`,     // names another file
		`rsync --server -logDtpre.iLsfxCIvu --link-dest=/etc . /y`,    // names another file
		`rsync --server -logDtpre.iLsfxCIvu --files-from=/etc/x . /y`, // reads a list on the target
		`rsync --server --sender -logDtpre.iLsfxCIvu --remove-source-files . /x`,
		`rsync --server -blogDtpre.iLsfxCIvu . /x`, // -b: backups
		`rsync --server -TlogDtpre.iLsfxCIvu . /x`, // -T: temp dir
		`rsync --server -logDtpre.iLsfxCIvu --unknown . /x`,
		`rsync --server -logDtpre.iLsfxCIvu --compress-level=10 . /x`,
		`rsync --server -logDtpre.iLsfxCIvu --bwlimit=1m . /x`,
		`rsync --server -logDtpre.iLsfxCIvu --log-format=%f . /x`,
		`rsync --server -logDtpre.iLsfxCIvu --delete=x . /x`,
		`rsync --server -llogDtpre.iLsfxCIvu . /x`, // a flag twice
		`rsync --server -logDtpre.iL5 . /x`,        // a digit in the capabilities
		`rsync --server -logDtpre1234.iL . /x`,
		`rsync --server --sender --sender -a . /x`,
		`rsync --server -logDtpre.iLsfxCIvu --sender . /x`, // --sender out of place
		// several paths, no ".", the path out of place
		`rsync --server --sender -logDtpre.iLsfxCIvu . /a /b`,
		`rsync --server -logDtpre.iLsfxCIvu /x`,
		`rsync --server -logDtpre.iLsfxCIvu . . /x`,
		`rsync --server -logDtpre.iLsfxCIvu /x .`,
		// what a shell would read
		`rsync --server -logDtpre.iLsfxCIvu . /x;id`, `rsync --server -logDtpre.iLsfxCIvu . /x&&id`,
		`rsync --server -logDtpre.iLsfxCIvu . /x|id`, "rsync --server -logDtpre.iLsfxCIvu . `id`",
		`rsync --server -logDtpre.iLsfxCIvu . $(id)`, `rsync --server -logDtpre.iLsfxCIvu . $HOME`,
		`rsync --server -logDtpre.iLsfxCIvu . '/x'`, `rsync --server -logDtpre.iLsfxCIvu . "/x"`,
		`rsync --server -logDtpre.iLsfxCIvu . /x>/etc/passwd`, `rsync --server -logDtpre.iLsfxCIvu . /x<y`,
		`rsync --server -logDtpre.iLsfxCIvu . /x*`, `rsync --server -logDtpre.iLsfxCIvu . /x?`,
		`rsync --server -logDtpre.iLsfxCIvu . /[ab]`, `rsync --server -logDtpre.iLsfxCIvu . /x#y`,
		`rsync --server -logDtpre.iLsfxCIvu . {a,b}`, `rsync --server -logDtpre.iLsfxCIvu . !x`,
		"rsync --server -logDtpre.iLsfxCIvu . /x\nid", "rsync --server -logDtpre.iLsfxCIvu . /x\rid",
		"rsync --server -logDtpre.iLsfxCIvu . /x\x00", "rsync --server\t-logDtpre.iLsfxCIvu . /x",
		`rsync --server -logDtpre.iLsfxCIvu . /x\`, `rsync --server -logDtpre.iLsfxCIvu . /x\y`,
		`rsync --server -logDtpre.iLsfxCIvu . /x\\ y`,
		`rsync --server -logDtpre.iLsfxCIvu . /a\\bc`, // a backslash escapes only a space
		// a command over MaxRsyncCommand, every word within its own bounds
		"rsync --server -logDtpre.iLsfxCIvu" + strings.Repeat(" --delete", MaxRsyncCommand/9) + " . /x",
		// spaces a client does not write
		` rsync --server -logDtpre.iLsfxCIvu . /x`, `rsync --server -logDtpre.iLsfxCIvu . /x `,
		`rsync  --server -logDtpre.iLsfxCIvu . /x`,
		// paths
		`rsync --server -logDtpre.iLsfxCIvu . ../etc`, `rsync --server -logDtpre.iLsfxCIvu . /a/../etc`,
		`rsync --server -logDtpre.iLsfxCIvu . /a/..`, `rsync --server -logDtpre.iLsfxCIvu . -x`,
		`rsync --server -logDtpre.iLsfxCIvu . ~/x`, `rsync --server -logDtpre.iLsfxCIvu . \ x`,
		`rsync --server -logDtpre.iLsfxCIvu . /x\ `,
		"rsync --server -logDtpre.iLsfxCIvu . /\xff", "rsync --server -logDtpre.iLsfxCIvu . /é",
		long,
		"rsync --server -logDtpre.iLsfxCIvu . /" + strings.Repeat("a/", MaxRsyncCommand/2),
	} {
		if _, ok := ParseRsyncCommand(cmd); ok {
			t.Errorf("%q accepted", cmd)
		}
	}
	// The limits are where they say: a path of exactly MaxRsyncPath bytes is accepted.
	if _, ok := ParseRsyncCommand("rsync --server -logDtpre.iLsfxCIvu . /" + strings.Repeat("a", MaxRsyncPath-1)); !ok {
		t.Error("a path of MaxRsyncPath bytes refused")
	}
	if _, ok := ParseRsyncCommand(`rsync --server -e.iLsfxCIvu . /x`); !ok {
		t.Error("a cluster of capabilities only refused")
	}
	// A path with "." parts that are not ".." is a path.
	if _, ok := ParseRsyncCommand(`rsync --server -logDtpre.iLsfxCIvu . ./a/.b/..c/x..y`); !ok {
		t.Error("dots that are not a parent refused")
	}
}

func TestRsync_TheRecordedLines_NameTheTransfer_AndCannotBeForged(t *testing.T) {
	c, ok := ParseRsyncCommand(`rsync --server --sender -logDtpre.iLsfxCIvu --partial . /src\ dir/`)
	if !ok {
		t.Fatal("refused")
	}
	if got, want := rsyncDescription(c), `rsync download from "/src dir/" (options "-logDtpre.iLsfxCIvu" "--partial")`; got != want {
		t.Fatalf("start %s, want %s", got, want)
	}
	if got, want := rsyncEnd(c, 23, 1500*1e6, 10, 2048), `rsync download from "/src dir/" ended: exit 23, 1.5s, stream 10 bytes client to target, 2048 bytes target to client`; got != want {
		t.Fatalf("end %s, want %s", got, want)
	}
	up, _ := ParseRsyncCommand(`rsync --server -logDtpre.iLsfxCIvu . /dst/`)
	if !strings.HasPrefix(rsyncDescription(up), "rsync upload to ") {
		t.Fatalf("an upload says %s", rsyncDescription(up))
	}
}

// FuzzParseRsyncCommand: whatever the client sends, an accepted command runs one rsync server, on
// one path, and its line holds nothing a shell would read outside single quotes.
func FuzzParseRsyncCommand(f *testing.F) {
	for _, c := range realRsyncCommands {
		f.Add(c.cmd)
	}
	f.Add(`rsync --server -logDtpre.iLsfxCIvu . /x;id`)
	f.Fuzz(func(t *testing.T, cmd string) {
		c, ok := ParseRsyncCommand(cmd)
		if !ok {
			return
		}
		if !strings.HasPrefix(c.Line, `'rsync' '--server' `) {
			t.Fatalf("%q: line %s", cmd, c.Line)
		}
		if !rsyncPath(c.Path) || strings.ContainsAny(c.Line, "\n\r\x00;&|`$<>*?\"\\") {
			t.Fatalf("%q: line %s", cmd, c.Line)
		}
		// Outside the quotes, only single spaces.
		inside := false
		for _, r := range c.Line {
			if r == '\'' {
				inside = !inside
			} else if !inside && r != ' ' {
				t.Fatalf("%q: %q outside the quotes in %s", cmd, r, c.Line)
			}
		}
	})
}
