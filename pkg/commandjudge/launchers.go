package commandjudge

import "strings"

// launchers is the closed list of programs whose own command is judged too (ADR-0228 § 3). What a
// launcher runs is judged besides the launcher itself, never instead of it.
var launchers map[string]func(a *analysis, c command, depth int)

func init() { // the list refers to functions that refer to it
	launchers = map[string]func(*analysis, command, int){
		"builtin": launcher{}.launch,
		"busybox": launcher{ends: "--list --list-full --install --help"}.launch,
		"chroot":  launcher{long: "--skip-chdir", longValue: "--userspec --groups", skip: 1}.launch,
		"command": launcher{short: "p", ends: "-v -V"}.launch,
		"doas":    launcher{short: "Lns", value: "aCu"}.launch,
		"env":     launcher{short: "i0v", value: "uC", long: "--ignore-environment --null --debug", longValue: "--unset --chdir", assigns: true}.launch,
		"exec":    launcher{short: "cl", value: "a"}.launch,
		"ionice":  launcher{short: "t", value: "cn", long: "--ignore", longValue: "--class --classdata", ends: "-p -P -u --pid --pgid --uid"}.launch,
		"nice":    launcher{short: "0123456789", value: "n", longValue: "--adjustment"}.launch,
		"nohup":   launcher{}.launch,
		"setsid":  launcher{short: "cfw", long: "--ctty --fork --wait"}.launch,
		"stdbuf":  launcher{value: "ioe", longValue: "--input --output --error"}.launch,
		"sudo": launcher{
			short: "AbBEHiKknPSsVvel", value: "CDghpRTtUur", assigns: true,
			long:      "--askpass --background --bell --preserve-env --set-home --login --remove-timestamp --reset-timestamp --no-update --non-interactive --preserve-groups --stdin --shell --validate --edit --list",
			longValue: "--close-from --chdir --group --host --prompt --chroot --command-timeout --type --other-user --user --role",
		}.launch,
		"time":    launcher{short: "apvqV", value: "fo", long: "--append --portability --verbose --quiet", longValue: "--format --output"}.launch,
		"timeout": launcher{short: "fpv", value: "ks", long: "--foreground --preserve-status --verbose", longValue: "--kill-after --signal", skip: 1}.launch,
		"xargs":   launchXargs,
		"find":    launchFind,
		"eval":    launchEval,
		"trap":    launchTrap,
		"su":      launchSu,
		"fc":      launchFc,
	}
	for _, shell := range []string{"bash", "sh", "dash", "ash", "ksh", "rbash", "zsh"} {
		launchers[shell] = launchShell
	}
}

// launcher describes the options of a program that runs the command written after them. An option
// that is not described makes the line unreadable: the command cannot be told from a value.
type launcher struct {
	short, value    string // letters without, and with, a value
	long, longValue string // the same, written out
	ends            string // options after which nothing is run
	assigns         bool   // NAME=value may come before the command
	skip            int    // words before the command that are not options
}

func (l launcher) launch(a *analysis, c command, depth int) {
	if rest := l.command(a, c.args); len(rest) > 0 {
		a.run(rest, c.more, depth)
	}
}

// command returns the words of the command, none if the launcher runs nothing or cannot be read.
func (l launcher) command(a *analysis, args []word) []word {
	skip, options := l.skip, true
	for len(args) > 0 {
		w := args[0]
		if !w.known {
			// Computed, but surely one word that is not the command: a duration, a directory.
			if skip > 0 && w.one {
				skip, options, args = skip-1, false, args[1:]
				continue
			}
			a.cannotRead(ComputedName)
			return nil
		}
		switch {
		case options && w.text == "--":
			options, args = false, args[1:]
		case options && len(w.text) > 1 && w.text[0] == '-':
			used, ok := l.option(w.text)
			if !ok {
				if !listed(l.ends, w.text) && w.text != "--help" && w.text != "--version" {
					a.cannotRead(UnknownOption)
				}
				return nil
			}
			if used > len(args) {
				return nil // its value is missing: the launcher refuses the line
			}
			if used == 2 && !args[1].one {
				a.cannotRead(ComputedName)
				return nil
			}
			args = args[used:]
		case l.assigns && strings.IndexByte(w.text, '=') > 0:
			options, args = false, args[1:]
		case skip > 0:
			skip, options, args = skip-1, false, args[1:]
		default:
			return args
		}
	}
	return nil
}

// option returns how many words the option takes, itself included.
func (l launcher) option(text string) (int, bool) {
	if strings.HasPrefix(text, "--") {
		name, _, valued := strings.Cut(text, "=")
		switch {
		case listed(l.longValue, name):
			if valued {
				return 1, true
			}
			return 2, true
		case listed(l.long, name):
			return 1, true
		}
		return 0, false
	}
	for i := 1; i < len(text); i++ {
		if strings.IndexByte(l.value, text[i]) >= 0 {
			if i == len(text)-1 {
				return 2, true
			}
			return 1, true
		}
		if strings.IndexByte(l.short, text[i]) < 0 {
			return 0, false
		}
	}
	return 1, true
}

func listed(list, name string) bool {
	for _, item := range strings.Fields(list) {
		if item == name {
			return true
		}
	}
	return false
}

// launchXargs: the words xargs adds are read from its input, so they are not known.
func launchXargs(a *analysis, c command, depth int) {
	l := launcher{
		short: "0rtpxo", value: "adEILnPs",
		long:      "--null --no-run-if-empty --verbose --interactive --exit --open-tty --show-limits",
		longValue: "--arg-file --delimiter --max-lines --max-args --max-procs --max-chars --process-slot-var",
	}
	rest := l.command(a, c.args)
	if len(rest) == 0 {
		return
	}
	replaced := ""
	for i, w := range c.args[:len(c.args)-len(rest)] {
		if at := strings.IndexByte(w.text, 'I'); at > 0 && w.text[0] == '-' && w.text[1] != '-' {
			if replaced = w.text[at+1:]; replaced == "" {
				replaced = c.args[i+1].text
			}
			if replaced == "" || !w.known || !c.args[i+1].known && at == len(w.text)-1 {
				a.cannotRead(ComputedName)
				return
			}
		}
	}
	if replaced != "" {
		rest = append([]word(nil), rest...)
		for i := range rest {
			if strings.Contains(rest[i].text, replaced) {
				rest[i].known = false
			}
		}
	}
	a.run(rest, true, depth)
}

// launchFind reads the commands of -exec and its like, up to their ; or +.
func launchFind(a *analysis, c command, depth int) {
	for i := 0; i < len(c.args); i++ {
		if !c.args[i].known || !listed("-exec -execdir -ok -okdir", c.args[i].text) {
			continue
		}
		var run []word
		for i++; i < len(c.args) && !(c.args[i].known && (c.args[i].text == ";" || c.args[i].text == "+")); i++ {
			w := c.args[i]
			if strings.Contains(w.text, "{}") {
				w.known = false
			}
			run = append(run, w)
		}
		if len(run) > 0 {
			a.run(run, false, depth)
		}
	}
}

func launchEval(a *analysis, c command, depth int) {
	args := c.args
	if len(args) > 0 && args[0].known && args[0].text == "--" {
		args = args[1:]
	}
	text := word{known: true}
	for i, w := range args {
		if i > 0 {
			text.text += " "
		}
		text.text += w.text
		text.known = text.known && w.known
	}
	a.runText(text, depth)
}

// launchFc: fc runs a command of the history, edited or not, unless it only lists them.
func launchFc(a *analysis, c command, _ int) {
	if len(c.args) == 0 || !c.args[0].known || !strings.HasPrefix(c.args[0].text, "-l") {
		a.cannotRead(HistoryRecall)
	}
}

func launchTrap(a *analysis, c command, depth int) {
	args := c.args
	if len(args) > 0 && args[0].known {
		switch args[0].text {
		case "--":
			args = args[1:]
		case "-", "-l", "-p", "-lp", "-pl":
			return
		}
	}
	if len(args) > 1 {
		a.runText(args[0], depth)
	} else if len(args) == 1 && !args[0].one {
		a.cannotRead(ComputedText)
	}
}

// launchShell reads the text of -c. Without it, the shell runs a script, which is not judged, or
// reads its lines from the terminal, where each is judged as it is submitted.
func launchShell(a *analysis, c command, depth int) {
	args, text := c.args, false
	for len(args) > 0 {
		w := args[0]
		if !w.known {
			if text || !w.one {
				a.cannotRead(ComputedText)
			}
			return
		}
		switch {
		case w.text == "--" || w.text == "-":
			args = args[1:]
			if text && len(args) > 0 {
				a.runText(args[0], depth)
			}
			return
		case strings.HasPrefix(w.text, "--"):
			switch {
			case listed("--login --noediting --noprofile --norc --posix --restricted --verbose --debugger --dump-strings --dump-po-strings --help --version", w.text):
				args = args[1:]
			case listed("--rcfile --init-file", w.text) && len(args) > 1 && args[1].one:
				args = args[2:]
			default:
				a.cannotRead(UnknownOption)
				return
			}
		case w.text != "" && (w.text[0] == '-' || w.text[0] == '+'):
			text = text || w.text[0] == '-' && strings.Contains(w.text, "c")
			args = args[1:]
			for range strings.Count(w.text, "o") + strings.Count(w.text, "O") {
				if len(args) == 0 {
					return
				}
				if !args[0].one {
					a.cannotRead(ComputedText)
					return
				}
				args = args[1:]
			}
		case text:
			a.runText(w, depth)
			return
		default:
			return
		}
	}
}

// launchSu reads the text of -c wherever it is: su takes its options after the user too.
func launchSu(a *analysis, c command, depth int) {
	l := launcher{
		short: "lmpfPTh", value: "cgGsw",
		long:      "--login --preserve-environment --fast --pty --no-pty --help --version",
		longValue: "--command --session-command --group --supp-group --shell --whitelist-environment",
	}
	for args := c.args; len(args) > 0; {
		w := args[0]
		if !w.known {
			if !w.one {
				a.cannotRead(ComputedText)
				return
			}
			args = args[1:]
			continue
		}
		if len(w.text) < 2 || w.text[0] != '-' {
			args = args[1:]
			continue
		}
		used, ok := l.option(w.text)
		if !ok { // -- included: what follows goes to the shell su starts
			if w.text != "--" || len(args) > 1 {
				a.cannotRead(UnknownOption)
			}
			return
		}
		if used > len(args) {
			return
		}
		value := args[used-1]
		if used == 1 {
			_, value.text, _ = strings.Cut(w.text, "=")
		}
		name, _, _ := strings.Cut(w.text, "=")
		at := strings.IndexByte(w.text, 'c')
		switch {
		case listed("--command --session-command", name):
			a.runText(value, depth)
		case strings.HasPrefix(name, "--") || at < 0 || strings.ContainsAny(w.text[:at], "gGsw"):
		case used == 1:
			a.runText(word{text: w.text[at+1:], known: true}, depth)
		default:
			a.runText(value, depth)
		}
		if used == 2 && !value.one {
			a.cannotRead(ComputedText)
			return
		}
		args = args[used:]
	}
}
