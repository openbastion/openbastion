package judge

import (
	"cmp"
	"slices"
	"strings"
)

// launcher is how a program that runs another one is told which. Only what is needed to find the
// command is described: which options take the next word. An option that is not described is taken
// both ways, so that a new one hides nothing.
type launcher struct {
	flags  string // short options that take nothing
	values string // short options that take a value, attached or in the next word
	stuck  string // short options whose value, if any, is attached
	text   string // short options whose value is a text for a shell
	split  string // short options that build the command in a way this package does not read
	idle   string // short options with which nothing is launched

	longFlags, longValues, longText, longSplit []string

	assigns bool // NAME=value may stand before the command
	skip    int  // words before the command: a duration, a directory
	joined  bool // the command is the text of the remaining words, given to a shell
	appends bool // words read elsewhere are added to the command
	inserts bool // -I, -i and --replace name a text that words read elsewhere replace in the command
	only    bool // only the options give a command: the other words are no command
}

// launchers is the closed list of ADR-0228 § 3; docs/administration/privileged-accounts.md gives it.
var launchers = map[string]launcher{
	"sudo": {flags: "ABbEHiKklnNPSsVv", values: "CcDghpRrTtUu", idle: "e", assigns: true,
		longFlags:  []string{"askpass", "bell", "background", "preserve-env", "set-home", "login", "remove-timestamp", "reset-timestamp", "list", "non-interactive", "no-update", "preserve-groups", "stdin", "shell", "validate"},
		longValues: []string{"close-from", "chdir", "group", "host", "prompt", "chroot", "role", "command-timeout", "type", "other-user", "user"}},
	"doas": {flags: "Lns", values: "aCu", assigns: true},
	"env": {flags: "i0v", values: "uC", split: "S", assigns: true,
		longFlags: []string{"ignore-environment", "null", "debug"}, longValues: []string{"unset", "chdir"}, longSplit: []string{"split-string"}},
	"nohup":  {},
	"setsid": {flags: "cfw", longFlags: []string{"ctty", "fork", "wait"}},
	"nice":   {flags: "0123456789", values: "n", longValues: []string{"adjustment"}},
	"ionice": {flags: "t", values: "cn", idle: "pPu", longFlags: []string{"ignore"}, longValues: []string{"class", "classdata"}},
	"chrt":   {flags: "abdfioRrv", values: "TPD", idle: "pm", skip: 1},
	"timeout": {flags: "fpv", values: "ks", skip: 1,
		longFlags: []string{"foreground", "preserve-status", "verbose"}, longValues: []string{"kill-after", "signal"}},
	"stdbuf": {values: "ioe", longValues: []string{"input", "output", "error"}},
	"time":   {flags: "apqvV", values: "fo", longFlags: []string{"append", "portability", "quiet", "verbose"}, longValues: []string{"format", "output"}},
	"xargs": {flags: "0rtpxo", values: "adEILnPs", stuck: "eil", appends: true, inserts: true,
		longFlags:  []string{"null", "no-run-if-empty", "verbose", "interactive", "exit", "open-tty", "eof", "replace", "max-lines"},
		longValues: []string{"arg-file", "delimiter", "max-args", "max-procs", "max-chars", "process-slot-var"}},
	"watch": {flags: "bCcegprtwx", values: "nq", stuck: "d", joined: true,
		longFlags:  []string{"beep", "color", "no-color", "differences", "errexit", "chgexit", "precise", "no-rerun", "no-title", "no-wrap", "exec"},
		longValues: []string{"interval", "equexit"}},
	"exec":    {flags: "cl", values: "a"},
	"command": {flags: "p", idle: "vV"},
	"builtin": {},
	"busybox": {},
	"chroot":  {skip: 1, longFlags: []string{"skip-chdir"}},
	"flock": {flags: "esxnuoFv", values: "wE", text: "c", skip: 1,
		longFlags:  []string{"shared", "exclusive", "nonblock", "nb", "unlock", "close", "no-fork", "verbose"},
		longValues: []string{"timeout", "wait", "conflict-exit-code"}, longText: []string{"command"}},
	"su": {flags: "lmpfP", values: "gGswT", text: "c", only: true,
		longFlags:  []string{"login", "preserve-environment", "fast", "pty"},
		longValues: []string{"group", "supp-group", "shell", "whitelist-environment"}, longText: []string{"command", "session-command"}},
}

var shells = []string{"sh", "bash", "dash", "ash", "zsh", "ksh", "mksh"}

// launched judges what a program runs, when it is a launcher.
func (r *reading) launched(program string, args []word, depth int) {
	if depth >= maxDepth {
		r.unreadable(UnreadableNesting)
		return
	}
	switch {
	case program == "eval":
		if len(args) > 0 && args[0].known && args[0].text == "--" {
			args = args[1:]
		}
		if len(args) > 0 {
			r.text(join(args), depth)
		}
	case program == "find":
		for i, a := range args {
			if a.known && slices.Contains([]string{"-exec", "-execdir", "-ok", "-okdir"}, a.text) && i+1 < len(args) {
				r.command(insertInto(args[i+1:], "{}"), depth+1)
			}
		}
	case program == "trap":
		r.trap(args, depth)
	case program == "fc": // it runs a command of the history again, unless it only lists them
		if len(args) == 0 || !args[0].known || !strings.HasPrefix(args[0].text, "-l") {
			r.unreadable(UnreadableHistory)
		}
	case slices.Contains(shells, program):
		r.shell(args, depth)
	default:
		if l, ok := launchers[program]; ok {
			r.launch(l, args, depth)
		}
	}
}

// shell finds the text of "sh -c text". A script is not read: it is only its name.
func (r *reading) shell(args []word, depth int) {
	command := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !a.known {
			if command || i+1 < len(args) {
				r.unreadable(UnreadableText)
			}
			return
		}
		switch t := a.text; {
		case t == "--rcfile" || t == "--init-file":
			i++
		case t == "--":
			if command && i+1 < len(args) {
				r.text(args[i+1], depth)
			}
			return
		case strings.HasPrefix(t, "--"):
		case t != "" && (t[0] == '-' || t[0] == '+'):
			command = command || t[0] == '-' && strings.Contains(t, "c")
			if strings.ContainsAny(t, "oO") {
				i++
			}
		default:
			if command {
				r.text(a, depth)
			}
			return
		}
	}
}

// trap reads the text that the shell keeps for a signal, or for its end.
func (r *reading) trap(args []word, depth int) {
	if len(args) > 0 && args[0].known {
		switch args[0].text {
		case "--":
			args = args[1:]
		case "-", "-l", "-p":
			return
		}
	}
	// A single known word is a signal to reset; a computed one may be several.
	if len(args) > 1 || len(args) == 1 && !args[0].known {
		r.text(args[0], depth)
	}
}

// insertInto returns the words, those that hold mark not known: something read elsewhere takes its
// place.
func insertInto(words []word, mark string) []word {
	out := slices.Clone(words)
	for i := range out {
		if strings.Contains(out[i].text, mark) {
			out[i].known = false
		}
	}
	return out
}

func (r *reading) launch(l launcher, args []word, depth int) {
	if l.appends {
		args = append(slices.Clone(args), word{})
	}
	skip, options, perhapsValue := l.skip, true, false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !a.known {
			if l.appends && i == len(args)-1 {
				return // no command: xargs runs echo
			}
			r.unreadable(UnreadableLauncher)
			return
		}
		t := a.text
		switch {
		case options && t == "--":
			if l.only && i+1 < len(args) { // su gives what follows to the shell it starts
				r.unreadable(UnreadableLauncher)
				return
			}
			options, perhapsValue = false, false
			continue
		case options && strings.HasPrefix(t, "--"):
			name, value, attached := strings.Cut(t[2:], "=")
			perhapsValue = false
			if l.inserts && name == "replace" {
				args = insertInto(args, cmp.Or(value, "{}"))
			}
			switch {
			case slices.Contains(l.longSplit, name):
				r.unreadable(UnreadableLauncher)
				return
			case slices.Contains(l.longText, name):
				if attached {
					r.text(word{text: value, known: true}, depth)
				} else if i++; i < len(args) {
					r.text(args[i], depth)
				}
			case attached, slices.Contains(l.longFlags, name):
			case slices.Contains(l.longValues, name):
				i++
			default:
				perhapsValue = true
			}
			continue
		case options && len(t) > 1 && t[0] == '-':
			perhapsValue = false
			for k := 1; k < len(t); k++ {
				c, rest := t[k:k+1], t[k+1:]
				if strings.Contains(l.idle, c) {
					return
				}
				if strings.Contains(l.split, c) {
					r.unreadable(UnreadableLauncher)
					return
				}
				if l.inserts && (c == "I" || c == "i") {
					mark := word{text: rest, known: true}
					if c == "i" {
						mark.text = cmp.Or(rest, "{}")
					} else if rest == "" {
						if i++; i >= len(args) {
							return
						}
						mark = args[i]
					}
					if !mark.known {
						r.unreadable(UnreadableLauncher)
						return
					}
					args = insertInto(args, mark.text)
					break
				}
				if strings.Contains(l.stuck, c) {
					break
				}
				if text := strings.Contains(l.text, c); text || strings.Contains(l.values, c) {
					value := word{text: rest, known: true}
					if rest == "" {
						if i++; i >= len(args) {
							return
						}
						value = args[i]
					}
					if text {
						r.text(value, depth)
					}
					break
				}
				perhapsValue = perhapsValue || !strings.Contains(l.flags, c)
			}
			continue
		case l.only || l.assigns && assignment(t):
			continue
		case perhapsValue:
			perhapsValue = false
			r.command(args[i:], depth+1)
			continue
		case skip > 0:
			skip--
			continue
		case l.joined:
			r.text(join(args[i:]), depth)
			return
		}
		r.command(args[i:], depth+1)
		return
	}
}

func assignment(t string) bool {
	name, _, ok := strings.Cut(t, "=")
	return ok && name != "" && !strings.ContainsAny(name, "/ ")
}

// join is the text a program makes of several words before giving it to a shell.
func join(words []word) word {
	out := word{known: true}
	texts := make([]string, len(words))
	for i, w := range words {
		texts[i], out.known = w.text, out.known && w.known
	}
	out.text = strings.Join(texts, " ")
	return out
}
