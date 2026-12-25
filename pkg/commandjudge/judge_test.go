package commandjudge

import (
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/commandpolicy"
)

func rule(outcome commandpolicy.Outcome, command string) commandpolicy.Rule {
	words := strings.Fields(command)
	return commandpolicy.Rule{Program: words[0], Words: words[1:], Outcome: outcome}
}

func judge(t testing.TB, fallback commandpolicy.Outcome, rules ...commandpolicy.Rule) *Judge {
	t.Helper()
	j, err := New(commandpolicy.Policy{Default: fallback, Rules: rules})
	if err != nil {
		t.Fatal(err)
	}
	return j
}

// Every way of writing a refused command that a line shows in clear is the same command.
func TestLine_ARefusedCommandIsFoundWhereverItIs(t *testing.T) {
	for _, line := range []string{
		"rm x", "rm", "  rm x", "/bin/rm x", "./rm x", "~/bin/rm x", `'rm' x`, `"rm" x`, `r\m x`, `r""m x`, `\rm x`, `'/bin/'rm x`,
		"ls; rm x", "ls && rm x", "ls || rm x", "ls | rm x", "ls & rm x", "! rm x", "rm x # why not", "rm {", "eval rm {", "rm x > log", "> log rm x",
		"echo $(rm x)", "echo `rm x`", `echo "$(rm x)"`, "cat <(rm x)", "X=$(rm x)", "X=1 rm x", "echo ${X:-$(rm x)}", "echo $((1 + $(rm x)))",
		"[[ $(rm x) ]]", "export X=$(rm x)", "a=($(rm x))", "case $(rm x) in *) ;; esac", "cat <<< $(rm x)",
		"f() { rm x; }", "function f { rm x; }", "(rm x)", "{ rm x; }", "if rm x; then ls; fi", "while rm x; do ls; done", "for i in 1; do rm $i; done",
		"time rm x", "time -p rm x", "coproc rm x", "select i in 1; do rm x; done",
		"sudo rm x", "sudo -u root rm x", "sudo -uroot rm x", "sudo --user=root rm x", "sudo --user root -n rm x", "sudo -- rm x", "sudo A=1 rm x", "sudo -nu root /bin/rm x", `sudo -u "$U" rm x`,
		"sudo sudo rm x", "sudo env A=1 rm x", "doas -u root rm x", "env rm x", "env -i A=1 B=2 rm x", "env -u A rm x", "nohup rm x &", "nice rm x", "nice -n 5 rm x", "nice -5 rm x",
		"ionice -c 3 rm x", "ionice -c3 rm x", "setsid -w rm x", "stdbuf -oL rm x", "timeout 5 rm x", "timeout -s KILL 5 rm x", "timeout -k 1 5 rm x", `timeout "$T" rm x`, `\time -f %e rm x`,
		"chroot /srv rm x", "busybox rm x", "command rm x", "command -p rm x", "builtin command rm x", "exec rm x", "exec -a ls rm x",
		"ls | xargs rm", "ls | xargs -n 1 rm", "ls | xargs -0 -I{} rm {}", "ls | xargs -I % rm %", "ls | xargs -d '\\n' rm",
		"find . -name x -exec rm {} \\;", "find . -exec ls {} + -exec rm {} +", "find . -execdir rm '{}' ';'",
		"bash -c 'rm x'", "sh -c 'ls; rm x'", "bash -ec 'rm x'", "bash -o pipefail -c 'rm x'", "bash --norc -c 'rm x' arg", "bash -c -e 'rm x'", "bash -c + 'rm x'", `bash -c "rm x"`, `bash -c "bash -c 'rm x'"`, "/bin/sh -c rm",
		"sudo bash -c 'rm x'", "su -c 'rm x'", "su - root -c 'rm x'", "su root -lc 'rm x'", "su --command='rm x' root", "su root --command 'rm x'", "su '-crm x'",
		"eval rm x", "eval 'rm x'", "eval ls ';' rm x", "trap 'rm x' EXIT", "trap -- 'rm x' EXIT",
	} {
		if v := judge(t, commandpolicy.Allow, rule(commandpolicy.Allow, "ls"), rule(commandpolicy.Deny, "rm")).Line(Line{Text: line}); v.Outcome != commandpolicy.Deny || v.Rule != 2 || v.Program != "rm" {
			t.Errorf("%q: %+v", line, v)
		}
	}
}

func TestLine_AnUnreadableLineIsRefusedOnlyByABlockingPolicy(t *testing.T) {
	for line, why := range map[string]Unreadable{
		"$X y": ComputedName, "$(echo r)m x": ComputedName, "`echo rm` x": ComputedName, `"$X" y`: ComputedName, "$HOME/bin/x": ComputedName, "/bin/r? x": ComputedName, "{rm,x}": ComputedName, `{r"m",x}`: ComputedName, `{"rm",x}`: ComputedName, `$'\x72m' x`: ComputedName, "@(rm) x": ComputedName,
		"sudo $X": ComputedName, "sudo -u $U ls": ComputedName, "env $X ls": ComputedName, "timeout $T ls": ComputedName, "ls | xargs -I{} {} x": ComputedName, "ls | xargs -I% sudo %": ComputedName, "find . -exec {} \\;": ComputedName,
		`eval "$X"`: ComputedText, "eval ls $X": ComputedText, `bash -c "$X"`: ComputedText, "bash -c $X": ComputedText, "bash $X": ComputedText, `su -c "$X"`: ComputedText, `trap "$X" EXIT`: ComputedText,
		"sudo --unknown ls": UnknownOption, "sudo --us root ls": UnknownOption, "env -S 'ls'": UnknownOption, "bash --odd -c ls": UnknownOption, "su root -- -c ls": UnknownOption,
		"fi": InvalidSyntax, "ls )": InvalidSyntax, "a\x80 b": InvalidSyntax, "bash -c 'ls ('": InvalidSyntax, "bash -c 'ls \"'": InvalidSyntax, ">log if ls": InvalidSyntax, "ls <<$X": InvalidSyntax, "coproc 2>&1 rm x": InvalidSyntax,
		"!ls": HistoryRecall, "!!": HistoryRecall, "sudo !!": HistoryRecall, "ls !$": HistoryRecall, "^ls^cd": HistoryRecall, `echo "a !ls"`: HistoryRecall, "!1": HistoryRecall, "ls !?x": HistoryRecall, "echo '!a' !b": HistoryRecall, `!x "`: HistoryRecall,
		"fc -s rm": HistoryRecall, "fc": HistoryRecall, "command fc -s": HistoryRecall, "fc $X": HistoryRecall,
		"ls " + strings.Repeat("a", MaxTextBytes):  TooLong,
		strings.Repeat("nice ", maxDepth+1) + "ls": ComputedText,
	} {
		if v := judge(t, commandpolicy.Allow, rule(commandpolicy.Deny, "rm")).Line(Line{Text: line}); v.Outcome != commandpolicy.Deny || v.Unreadable != why || v.Rule != 0 || v.Program != "" {
			t.Errorf("%.40q: %+v, want %s", line, v, why)
		}
		if v := judge(t, commandpolicy.Allow, rule(commandpolicy.Alert, "rm")).Line(Line{Text: line}); v.Outcome != commandpolicy.Allow || v.Unreadable != why {
			t.Errorf("%.40q under a policy that only alerts: %+v", line, v)
		}
		// At a password prompt the same line is somebody's password.
		if v := judge(t, commandpolicy.Allow, rule(commandpolicy.Deny, "rm")).Line(Line{Text: line, Secret: true}); v.Outcome != commandpolicy.Allow || v.Unreadable != "" {
			t.Errorf("%.40q at a password prompt: %+v", line, v)
		}
	}
	if v := judge(t, commandpolicy.Allow, rule(commandpolicy.Deny, "rm")).Line(Line{Text: "ls", Truncated: true}); v.Unreadable != TooLong || v.Outcome != commandpolicy.Deny {
		t.Errorf("a truncated line: %+v", v)
	}
	if v := judge(t, commandpolicy.Allow, rule(commandpolicy.Deny, "rm")).Line(Line{Text: "rm x", Secret: true}); v.Outcome != commandpolicy.Deny || v.Rule != 1 {
		t.Errorf("a refused command at a password prompt: %+v", v)
	}
}

func TestLine_OrdinaryLinesPassADenyList(t *testing.T) {
	for _, line := range []string{
		"", "   ", "# rm x", "ls -la", "echo rm x", "echo 'rm x'", "grep rm file", "rmdir x", "ls rm", "man rm", "echo \"it's done!\"", "echo 'hi !x'", "echo hi!", "[ ! -f x ] && ls", "[[ a != b ]]", "! ls", "A=1", "PATH=$PATH:/opt ls",
		"command -v rm", "echo $X", "ls $DIR/*.log", "ls {a,b}", "cp a.{txt,bak}", "for f in *.log; do gzip \"$f\"; done", "sudo -v", "sudo --help", "sudo", "env", "bash", "bash script.sh", "bash -x script.sh $X", "su -", "su - root", "trap - INT", "trap", "exec 2>log",
		"find . -name '*.log' -delete", "ls | xargs", "ls | xargs -n1 echo", "timeout 5", "kill $!", "ps aux | awk '{print $1}'", "(cd /tmp && ls)", "cat <<< text", "echo \\!ls",
	} {
		if v := judge(t, commandpolicy.Allow, rule(commandpolicy.Deny, "rm"), rule(commandpolicy.Deny, "systemctl stop")).Line(Line{Text: line}); v != (Verdict{Outcome: commandpolicy.Allow}) {
			t.Errorf("%q: %+v", line, v)
		}
	}
}

func TestLine_TheFirstWordsOfARule(t *testing.T) {
	const denied, allowed, unreadable = "denied", "allowed", "unreadable"
	for line, want := range map[string]string{
		"systemctl stop nginx": denied, "systemctl stop": denied, "systemctl 'stop' nginx": denied, "systemctl --no-pager stop nginx": denied, "systemctl -H host stop nginx": denied, "systemctl --user --now stop x": denied, "sudo systemctl stop nginx": denied,
		"systemctl start nginx": allowed, "systemctl": allowed, "systemctl status stop": allowed, "systemctl start $X": allowed, "echo systemctl stop": allowed,
		"systemctl $X nginx": unreadable, "systemctl s{top,tart} x": unreadable, "systemctl -H host $X": unreadable, "echo stop | xargs systemctl": unreadable, "ls | xargs -I% systemctl % x": unreadable,
	} {
		v := judge(t, commandpolicy.Allow, rule(commandpolicy.Deny, "systemctl stop")).Line(Line{Text: line})
		got := allowed
		if v.Outcome == commandpolicy.Deny {
			if got = denied; v.Unreadable == ComputedWord {
				got = unreadable
			}
		}
		if got != want {
			t.Errorf("%q: %+v, want %s", line, v, want)
		}
	}
	// A rule that allows does not guess: -H takes "status" and the command is stop.
	for line, want := range map[string]commandpolicy.Outcome{
		"systemctl status": commandpolicy.Allow, "systemctl status nginx --no-pager": commandpolicy.Allow, "systemctl status $X": commandpolicy.Allow, "sudo systemctl status nginx": commandpolicy.Allow,
		"systemctl -H status stop nginx": commandpolicy.Deny, "systemctl --no-pager status": commandpolicy.Deny, "systemctl $X": commandpolicy.Deny, "systemctl": commandpolicy.Deny, "systemctl stop": commandpolicy.Deny,
		"ls": commandpolicy.Deny, "systemctl status; ls": commandpolicy.Deny, "systemctl status $(ls)": commandpolicy.Deny, "bash -c 'systemctl status'": commandpolicy.Deny, "X=1": commandpolicy.Allow, "": commandpolicy.Allow,
	} {
		v := judge(t, commandpolicy.Deny, rule(commandpolicy.Allow, "systemctl status"), rule(commandpolicy.Allow, "sudo")).Line(Line{Text: line})
		if v.Outcome != want || v.Unreadable != "" || v.Outcome == commandpolicy.Deny && (v.Rule != 0 || v.Program != "") {
			t.Errorf("under a list of allowed commands, %q: %+v, want %s", line, v, want)
		}
	}
}

func TestLine_TheMostSevereOutcomeWins(t *testing.T) {
	j := judge(t, commandpolicy.Allow, rule(commandpolicy.Allow, "git"), rule(commandpolicy.Alert, "git push"), rule(commandpolicy.Deny, "git push origin"), rule(commandpolicy.Alert, "ls"))
	for line, want := range map[string]Verdict{
		"git status":            {Outcome: commandpolicy.Allow},
		"git push":              {Outcome: commandpolicy.Alert, Rule: 2, Program: "git"},
		"git push origin main":  {Outcome: commandpolicy.Deny, Rule: 3, Program: "git"},
		"ls; git push origin x": {Outcome: commandpolicy.Deny, Rule: 3, Program: "git"},
		"git status; ls":        {Outcome: commandpolicy.Alert, Rule: 4, Program: "ls"},
	} {
		got := j.Line(Line{Text: line})
		if got.Outcome == commandpolicy.Allow {
			got.Rule, got.Program = 0, ""
		}
		if got != want {
			t.Errorf("%q: %+v, want %+v", line, got, want)
		}
	}
}

// Each case is a series of lines. All but the last must pass; the last is refused, or not.
func TestLine_ConstructsOverSeveralLines(t *testing.T) {
	denyRm := func(t *testing.T) *Judge { return judge(t, commandpolicy.Allow, rule(commandpolicy.Deny, "rm")) }
	onlyEcho := func(t *testing.T) *Judge {
		return judge(t, commandpolicy.Deny, rule(commandpolicy.Allow, "echo"), rule(commandpolicy.Allow, "cat"))
	}
	for name, tc := range map[string]struct {
		judge   func(*testing.T) *Judge
		lines   []string
		refused bool
	}{
		"a name cut by a continuation":      {denyRm, []string{`r\`, "m x"}, true},
		"a path cut by a continuation":      {denyRm, []string{`/bin/\`, "rm x"}, true},
		"the command of a loop":             {denyRm, []string{"for i in 1 2; do", "rm $i"}, true},
		"refused before the end":            {denyRm, []string{"if true; then rm x"}, true},
		"refused before its words":          {denyRm, []string{`rm \`}, true},
		"the body of a function":            {denyRm, []string{"f() {", "rm x"}, true},
		"a function on its own line":        {denyRm, []string{"f()", "{ rm x; }"}, true},
		"a computed name in a loop":         {denyRm, []string{"for i in rm; do", "$i x", "done"}, true},
		"a here-document given to rm":       {denyRm, []string{"rm <<E"}, true},
		"after a here-document":             {denyRm, []string{"cat <<E", "text", "E", "rm x"}, true},
		"a substitution in a here-document": {denyRm, []string{"cat <<E", "$(rm x)"}, true},
		"history inside a construct":        {denyRm, []string{"if true; then", "!r"}, true},
		"a quote answered to a program":     {denyRm, []string{"it's", "rm x"}, true},
		"a quote, then the shell":           {denyRm, []string{"it's", `echo "don't`, `"; rm x`}, true},
		"a quoted text over two lines":      {denyRm, []string{"echo 'one", "two'"}, false},
		"a loop that is fine":               {denyRm, []string{"for i in 1 2; do", "echo $i", "done"}, false},
		"a here-document that is fine":      {denyRm, []string{"cat <<E", "some text", "", "E"}, false},
		"allowed commands in a loop":        {onlyEcho, []string{"for i in 1; do", "echo $i", "done"}, false},
		"allowed words on the next line":    {onlyEcho, []string{`echo \`, "echo"}, false},
		"not allowed, in a loop":            {onlyEcho, []string{"for i in 1; do", "ls", "done"}, true},
		"not allowed, after a quote":        {onlyEcho, []string{"echo 'a", "ls"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			j := tc.judge(t)
			for i, line := range tc.lines {
				v := j.Line(Line{Text: line})
				refused := v.Outcome == commandpolicy.Deny
				if refused != (tc.refused && i == len(tc.lines)-1) {
					if tc.refused && refused {
						return // refused earlier than needed: nothing ran
					}
					t.Fatalf("line %d %q: %+v", i+1, line, v)
				}
			}
			if tc.refused && j.Open() {
				t.Fatal("the lines abandoned with a refusal are still open")
			}
		})
	}
}

func TestLine_AfterCtrlCAConstructIsForgotten(t *testing.T) {
	j := judge(t, commandpolicy.Allow, rule(commandpolicy.Deny, "rm"))
	j.Line(Line{Text: "echo '"})
	if !j.Open() || !j.InConstruct() {
		t.Fatal("an unclosed quote is not open")
	}
	j.Reset()
	if j.Open() || j.InConstruct() {
		t.Fatal("still open after Reset")
	}
	if v := j.Line(Line{Text: "$X"}); v.Unreadable != ComputedName {
		t.Fatalf("a fresh line is not read as one: %+v", v)
	}
}

// A password with a quote opens nothing in the shell that comes back after it.
func TestLine_APasswordOpensNoConstruct(t *testing.T) {
	j := judge(t, commandpolicy.Allow, rule(commandpolicy.Deny, "rm"))
	j.Line(Line{Text: "it's a secret", Secret: true})
	if j.InConstruct() {
		t.Fatal("the shell is believed to wait for the end of a password")
	}
	if v := j.Line(Line{Text: "$X"}); v.Outcome != commandpolicy.Deny {
		t.Fatalf("%+v", v)
	}
}

func TestLine_AnAlertIsSaidOnceForAConstruct(t *testing.T) {
	j := judge(t, commandpolicy.Allow, rule(commandpolicy.Alert, "ls"), rule(commandpolicy.Alert, "df"))
	var alerts []int
	for _, line := range []string{"for i in 1 2; do", "ls", "ls; df", "done", "ls"} {
		if v := j.Line(Line{Text: line}); v.Outcome == commandpolicy.Alert {
			alerts = append(alerts, v.Rule)
		}
	}
	if len(alerts) != 3 || alerts[0] != 1 || alerts[1] != 2 || alerts[2] != 1 {
		t.Fatalf("alerts of rules %v, want 1 then 2 in the loop and 1 after it", alerts)
	}
	// A line changed by keys nobody followed: what was typed is judged, and nothing stays open.
	if v := j.Line(Line{Text: "ls '", Unfollowed: true}); j.Open() || v.Outcome == commandpolicy.Deny {
		t.Fatalf("%+v open=%v", v, j.Open())
	}
}

func TestLine_UnfinishedLinesAreBounded(t *testing.T) {
	j := judge(t, commandpolicy.Allow, rule(commandpolicy.Deny, "rm"))
	for i := 0; ; i++ {
		v := j.Line(Line{Text: "if ls; then"})
		if v.Unreadable == TooManyUnclosed || v.Unreadable == TooLong {
			break
		}
		if v.Outcome == commandpolicy.Deny || i > 2*maxOpen {
			t.Fatalf("line %d: %+v", i, v)
		}
	}
	long := judge(t, commandpolicy.Allow, rule(commandpolicy.Deny, "rm"))
	long.Line(Line{Text: "echo '" + strings.Repeat("a", MaxTextBytes-100)})
	if v := long.Line(Line{Text: strings.Repeat("b", 200)}); v.Unreadable != TooLong {
		t.Fatalf("a construct over the bound: %+v", v)
	}
}

func TestNew_RefusesAPolicyItCannotEnforce(t *testing.T) {
	if _, err := New(commandpolicy.Policy{Rules: []commandpolicy.Rule{{Program: "rm", Outcome: commandpolicy.Review}}}); err == nil {
		t.Fatal("a review rule was accepted")
	}
}
