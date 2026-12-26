package judge_test

import (
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/cmdpolicy/judge"
)

// policy reads "outcome command; outcome command; otherwise outcome".
func policy(t testing.TB, text string) cmdpolicy.Policy {
	t.Helper()
	var p cmdpolicy.Policy
	for _, part := range strings.Split(text, ";") {
		first, rest, _ := strings.Cut(strings.TrimSpace(part), " ")
		if first == "otherwise" {
			p.Otherwise = cmdpolicy.Outcome(rest)
			continue
		}
		p.Rules = append(p.Rules, cmdpolicy.Rule{Command: rest, Outcome: cmdpolicy.Outcome(first)})
	}
	n, err := p.Normalized()
	if err != nil {
		t.Fatal(err)
	}
	return n
}

const denyBoth = "deny reboot; deny systemctl stop; alert passwd"

// Every way of writing a forbidden command that the shell reads as this command.
func TestLineFindsTheCommandWhereverItStands(t *testing.T) {
	for _, line := range []string{
		"reboot", "  reboot  ", "/sbin/reboot", "./reboot", "'reboot'", `"reboot"`, `r\eboot`, `re"bo"ot`, `\reboot`,
		"reboot now", "A=b reboot", "reboot > /dev/null", "reboot &", "! reboot", "(reboot)", "{ reboot; }",
		"ls; reboot", "ls && reboot", "ls || reboot", "ls | reboot", "echo $(reboot)", "echo `reboot`", `echo "$(reboot)"`,
		"echo ${x:-$(reboot)}", "echo $((1+$(reboot)))", "cat <(reboot)", "x=$(reboot)", "a=($(reboot))", "export x=$(reboot)",
		"if ls; then reboot; fi", "while reboot; do ls; done", "for i in 1 2; do reboot; done", "for i in $(reboot); do ls; done",
		"case x in x) reboot;; esac", "f() { reboot; }", "function f { reboot; }", "[[ -n $(reboot) ]]", "time reboot", "time -p reboot",
		"coproc reboot", "coproc A=b reboot", "coproc reboot time ls", "coproc A=b sudo reboot", "coproc reboot ls | ls", "coproc sh -c reboot | ls", "coproc env A=b reboot | ls", "time -- reboot", "time -p -- sudo reboot", "ls > $(reboot)", "cat <<< $(reboot)",
		// launchers
		"sudo reboot", "sudo -n reboot", "sudo -u root reboot", "sudo -uroot reboot", "sudo -nu root reboot", "sudo --user root reboot",
		"sudo --user=root reboot", "sudo A=b reboot", "sudo -- reboot", "sudo --unknown reboot", "sudo --unknown value reboot", "sudo -Z v reboot",
		"/usr/bin/sudo /sbin/reboot", "sudo sudo reboot", "doas reboot", "doas -u bob reboot", "env reboot", "env -i A=b reboot",
		"env -u A reboot", "nohup reboot", "nohup reboot &", "setsid reboot", "nice reboot", "nice -n 5 reboot", "nice -5 reboot", "nice -n5 reboot",
		"ionice -c 3 reboot", "chrt 5 reboot", "timeout 5 reboot", "timeout -k 1 5 reboot", "timeout --signal KILL 5 reboot", "stdbuf -oL reboot",
		"command time -f %e reboot", "ls | xargs reboot", "xargs -n 1 -I {} reboot {}", "xargs -i reboot", "xargs --max-args 1 reboot",
		"watch reboot", "watch -n 5 'ls; reboot'", "watch -n5 ls ';' reboot", "exec reboot", "exec -a x reboot", "command reboot", "command -p reboot",
		"builtin reboot", "busybox reboot", "chroot /mnt reboot", "chroot --userspec=0 /mnt reboot", "flock /tmp/l reboot", "flock -n /tmp/l -c reboot",
		"flock /tmp/l --command 'ls; reboot'", "su -c reboot", "su - bob -c 'ls; reboot'", "su bob --command=reboot",
		"find . -name x -exec reboot {} ';'", "find . -exec ls {} + -execdir reboot ';'",
		"sh -c reboot", "bash -c 'ls; reboot'", `bash -c "reboot"`, "bash -lc reboot", "bash -eo pipefail -c reboot", "bash --norc -c reboot",
		"bash --rcfile x -c reboot", "bash -c -- reboot", "eval reboot", "eval 'ls;' reboot", "eval -- reboot", "command eval -- 'ls; reboot'", "sudo bash -c 'sudo reboot'",
		`bash -c "bash -c 'bash -c reboot'"`, "bash -c + reboot", "bash -c - reboot",
		"trap reboot EXIT", "trap 'ls; reboot' INT TERM", "trap -- reboot EXIT", "command trap reboot EXIT",
		"ls | xargs -I{} sudo reboot {}", "ls | xargs -I % sh -c reboot %", "find . -exec sudo reboot {} +",
		// the words of a rule
		"systemctl stop", "systemctl stop nginx", "systemctl --now stop nginx", "systemctl -H host stop nginx", "systemctl --host=h stop nginx",
		"sudo systemctl 'stop' nginx", "echo stop | xargs systemctl stop",
	} {
		if v := judge.New(policy(t, denyBoth)).Line(line); v.Outcome != cmdpolicy.Deny {
			t.Errorf("%q: %v", line, v)
		}
	}
}

func TestLineLeavesTheRestAlone(t *testing.T) {
	for _, line := range []string{
		"", "   ", "ls", "ls -l /sbin/reboot", "echo reboot", "echo 'a; reboot'", `echo "a; reboot"`, `echo a\; reboot`, "# reboot", "ls # reboot",
		"man reboot", "command -v reboot", "command -V reboot", "sudo -e reboot", "rebooted", "reboot.sh", "REBOOT", "x=reboot",
		"systemctl", "systemctl status", "systemctl status stop", "systemctl restart stop", "sudo -u reboot ls", "ls; ls",
		"[ a != b ]", "! ls", `echo "hi!"`, "echo $!", "awk '!seen[$0]++' f", "echo $X", "ls *.c", "ls $(ls)", "find . -name '*.go'",
		"xargs", "ls | xargs", "bash", "bash script", "bash $X", "bash script reboot", "time ls", "export A=b", "a=(1 2)", "echo {1..3}", "echo '{a,b}'",
		"trap", "trap - EXIT", "trap -p", "trap -l", "trap '' INT", "trap INT", "fc -l", "fc -ln -5", "coproc ls", "coproc A=b ls reboot", "coproc reboot { ls; }", "coproc sh -c ls | ls", "coproc reboot { ls; } | ls", "time -- ls reboot", "eval -- ls", "eval --", "su root --",
		"ls | xargs -I{} cp {} /tmp", "ls | xargs -I% ls {}", "find . -exec grep x {} +", "find . -exec grep x {} ';' -print",
		"> file", "env", "sudo -i", "nice", "git commit -m 'reboot'", "~/bin/x", "su - bob",
	} {
		if v := judge.New(policy(t, denyBoth)).Line(line); v != (judge.Verdict{Outcome: cmdpolicy.Allow}) {
			t.Errorf("%q: %v", line, v)
		}
	}
}

func TestLineSaysWhatItCannotRead(t *testing.T) {
	for line, why := range map[string]string{
		"$X": judge.UnreadableName, `"$X" a`: judge.UnreadableName, "$(echo ls)": judge.UnreadableName, "/sbin/re*": judge.UnreadableName,
		"re[b]oot": judge.UnreadableName, "{reboot,now}": judge.UnreadableName, `$'reboo\x74'`: judge.UnreadableName, `$"reboot"`: judge.UnreadableName, "~": judge.UnreadableName,
		"ls; $X": judge.UnreadableName, "sudo -u bob -- $X": judge.UnreadableLauncher, "sudo $X": judge.UnreadableLauncher, "sudo -u $U $X": judge.UnreadableLauncher,
		"env -S 'reboot now'": judge.UnreadableLauncher, "env --split-string=reboot": judge.UnreadableLauncher, "nice $X reboot": judge.UnreadableLauncher,
		"systemctl $X nginx": judge.UnreadableArgument, "systemctl st*": judge.UnreadableArgument, "systemctl {stop,now}": judge.UnreadableArgument,
		"ls | xargs systemctl": judge.UnreadableArgument, "systemctl -H h $X": judge.UnreadableArgument,
		"eval $X": judge.UnreadableText, `eval "ls $X"`: judge.UnreadableText, "bash -c $X": judge.UnreadableText, `bash -c "ls $X"`: judge.UnreadableText,
		"bash $X -c ls": judge.UnreadableText, "bash -c 'ls )'": judge.UnreadableText, `bash -c "echo 'a"`: judge.UnreadableText, "watch $X": judge.UnreadableLauncher, "watch ls $X": judge.UnreadableText,
		`trap "$X" EXIT`: judge.UnreadableText, "trap $X": judge.UnreadableText, "trap 'ls (' EXIT": judge.UnreadableText,
		"fc": judge.UnreadableHistory, "fc -s reb": judge.UnreadableHistory, "fc -e true reb": judge.UnreadableHistory, "command fc -s": judge.UnreadableHistory, "fc $X": judge.UnreadableHistory, "fc -l$X": judge.UnreadableHistory,
		"ls | xargs -I{} {} x": judge.UnreadableLauncher, "ls | xargs -I % % x": judge.UnreadableLauncher, "ls | xargs -0I% sudo %": judge.UnreadableLauncher, "ls | xargs -i {} x": judge.UnreadableLauncher,
		"ls | xargs -i% % x": judge.UnreadableLauncher, "ls | xargs --replace {}": judge.UnreadableLauncher, "ls | xargs --replace=% s%": judge.UnreadableLauncher, "ls | xargs -I% sh -c %": judge.UnreadableText,
		"ls | xargs -I% systemctl % nginx": judge.UnreadableArgument, `ls | xargs -I"$X" ls`: judge.UnreadableLauncher, `ls | xargs -I "$X" ls`: judge.UnreadableLauncher, `ls | xargs -I "a$X" ls`: judge.UnreadableLauncher,
		"find . -exec {} ';'": judge.UnreadableName, "find . -exec sudo {} ';'": judge.UnreadableLauncher, "find . -exec sh -c 'ls {}' ';'": judge.UnreadableText, "find . -exec systemctl {} ';'": judge.UnreadableArgument,
		"coproc 2>&1 reboot": judge.UnreadableSyntax, "su root -- -c reboot": judge.UnreadableLauncher,
		"ls )": judge.UnreadableSyntax, `print("a")`: judge.UnreadableSyntax, "done": judge.UnreadableSyntax, "}": judge.UnreadableSyntax,
		"!!": judge.UnreadableHistory, "!reboot": judge.UnreadableHistory, "ls; !-2": judge.UnreadableHistory, "sudo !!": judge.UnreadableHistory,
		`echo "!reboot"`: judge.UnreadableHistory, "^ls^reboot": judge.UnreadableHistory, ":!reboot": judge.UnreadableHistory,
		strings.Repeat("a", judge.MaxBytes+1):  judge.UnreadableLength,
		strings.Repeat("eval ", 20) + "ls":     judge.UnreadableNesting,
		"ls" + strings.Repeat("; eval ls", 65): judge.UnreadableNesting,
		strings.Repeat("sudo ", 20) + "ls":     judge.UnreadableNesting,
	} {
		v := judge.New(policy(t, denyBoth)).Line(line)
		if v.Unreadable != why || v.Outcome != cmdpolicy.Allow {
			t.Errorf("%.60q: %v, want %q", line, v, why)
		}
	}
	// A computed value of an option that is known to take one hides nothing.
	if v := judge.New(policy(t, denyBoth)).Line(`sudo -u "$U" ls`); v.Unreadable != "" {
		t.Errorf("sudo -u $U ls: %v", v)
	}
	// What is read still counts beside what is not.
	if v := judge.New(policy(t, denyBoth)).Line("$X; reboot"); v.Outcome != cmdpolicy.Deny || v.Rule != 1 {
		t.Errorf("$X; reboot: %v", v)
	}
}

func TestTheMostSevereOutcomeWins(t *testing.T) {
	const text = "allow systemctl; deny systemctl stop; alert passwd; alert sudo; otherwise deny"
	for line, want := range map[string]string{
		"systemctl status":               "allow by rule 1",
		"systemctl stop":                 "deny by rule 2",
		"passwd; systemctl status":       "alert by rule 3",
		"passwd; systemctl stop; passwd": "deny by rule 2",
		"ls":                             "deny",
		"ls; systemctl stop":             "deny by rule 2",
		"x=1":                            "allow",
		"":                               "allow",
	} {
		if got := judge.New(policy(t, text)).Line(line).String(); got != want {
			t.Errorf("%q: %s, want %s", line, got, want)
		}
	}
}

// Under a list of what is permitted, the launcher, what it launches and the shell's own commands
// must all be on it, and a doubt is not a permission.
func TestAListOfWhatIsPermitted(t *testing.T) {
	const text = "allow ls; allow sudo; allow systemctl status; allow xargs; allow trap; otherwise deny"
	for _, line := range []string{"trap - INT", "trap INT", "trap -p", "trap ls EXIT", "ls", "ls -l | xargs ls", "sudo ls", "sudo -u bob ls", "systemctl status", "sudo systemctl status nginx",
		"systemctl -q --no-pager=x status", "for i in 1 2; do ls $i; done", "x=1 ls", "if ls; then ls; fi", "ls > f"} {
		if v := judge.New(policy(t, text)).Line(line); v.Outcome != cmdpolicy.Allow || v.Unreadable != "" {
			t.Errorf("%q: %v", line, v)
		}
	}
	for _, line := range []string{"cat f", "ls; cat f", "sudo cat f", "systemctl", "systemctl stop", "systemctl -H status stop", "systemctl $X", "export PATH=/tmp",
		"declare x", "let x=1", "time ls", "f() { ls; }; f", "alias ls=reboot", "source f", ". f", "sudo --unknown bob ls", "nohup ls"} {
		if v := judge.New(policy(t, text)).Line(line); v.Outcome != cmdpolicy.Deny {
			t.Errorf("%q: %v", line, v)
		}
	}
}

func lines(t testing.TB, text string, in ...string) (*judge.Judge, []string) {
	j := judge.New(policy(t, text))
	var out []string
	for _, l := range in {
		out = append(out, j.Line(l).String())
	}
	return j, out
}

func TestAConstructIsJudgedAtTheLineThatEndsIt(t *testing.T) {
	for name, tc := range map[string]struct {
		in, want []string
		open     bool
	}{
		"quote":               {[]string{"echo 'a", "b'"}, []string{"allow", "allow"}, false},
		"loop":                {[]string{"for i in 1; do", "ls", "done"}, []string{"allow", "allow", "allow"}, false},
		"split name":          {[]string{`re\`, "boot"}, []string{"allow", "deny by rule 1"}, false},
		"split rule":          {[]string{`systemctl \`, "stop nginx"}, []string{"allow", "deny by rule 2"}, false},
		"split rule in three": {[]string{`sudo \`, `systemctl \`, "stop"}, []string{"allow", "allow", "deny by rule 2"}, false},
		"substitution":        {[]string{"echo $(", "ls;", "reboot", ")"}, []string{"allow", "allow", "deny by rule 1", "deny by rule 1"}, false},
		"function":            {[]string{"f() {", "ls", "}"}, []string{"allow", "allow", "allow"}, false},
		"case":                {[]string{"case x in", "x) ls ;;", "esac"}, []string{"allow", "allow", "allow"}, false},
		"bad end":             {[]string{"for i in 1; do", "ls )"}, []string{"allow", "allow (" + judge.UnreadableSyntax + ")"}, false},
		"heredoc":             {[]string{"cat <<EOF", "print(1)", "don't", "EOF"}, []string{"allow", "allow", "allow", "allow"}, false},
		"heredoc run":         {[]string{"cat <<EOF", "$(reboot)"}, []string{"allow", "deny by rule 1 (" + judge.UnreadableName + ")"}, true},
		"heredoc tabs":        {[]string{"cat <<-'E F'", "a(", "\tE F", "a("}, []string{"allow", "allow", "allow", "allow (" + judge.UnreadableSyntax + ")"}, false},
		"empty heredoc":       {[]string{"cat <<EOF", "EOF", "a("}, []string{"allow", "allow", "allow (" + judge.UnreadableSyntax + ")"}, false},
		"two heredocs":        {[]string{"cat <<A <<B", "A", "a(", "B", "a("}, []string{"allow", "allow", "allow", "allow", "allow (" + judge.UnreadableSyntax + ")"}, false},
	} {
		j, got := lines(t, denyBoth, tc.in...)
		if strings.Join(got, "|") != strings.Join(tc.want, "|") || j.Open() != tc.open {
			t.Errorf("%s: %q open=%v, want %q open=%v", name, got, j.Open(), tc.want, tc.open)
		}
	}
}

// The attack: make the judge believe that the shell is still reading a construct, then type
// commands. The quote goes to a program, or to a shell whose own line was interrupted.
func TestALineIsNeverHiddenInAConstructTheShellIsNotReading(t *testing.T) {
	for _, opening := range []string{"'", `"`, "echo 'a", "if ls", "cat <<EOF", "{", "(", "echo $(", `ls \`, "[[ a &&"} {
		if _, got := lines(t, denyBoth, opening, "reboot"); got[1] != "deny by rule 1" {
			t.Errorf("after %q: %s", opening, got[1])
		}
		if _, got := lines(t, "allow ls; allow echo; allow cat; otherwise deny", opening, "reboot"); got[1] != "deny" {
			t.Errorf("list, after %q: %s", opening, got[1])
		}
	}
	j, _ := lines(t, denyBoth, "'")
	j.Reset()
	if v := j.Line("ls )"); j.Open() || v.Unreadable == "" {
		t.Errorf("after a reset: open=%v %v", j.Open(), v)
	}
}

// The second line of an ordinary quoted text looks, alone, like the start of another: this must not
// make a later line refused, nor excuse one that is not understood.
func TestAnotherReadingIsForgotten(t *testing.T) {
	j, _ := lines(t, denyBoth, "echo 'a", "b'")
	if j.Open() {
		t.Fatal("a closed text is still open")
	}
	if v := j.Line("ls )"); v.Unreadable != judge.UnreadableSyntax {
		t.Fatalf("a line that is not understood: %v", v)
	}
	for i := 0; i < 200; i++ {
		if v := j.Line("ls " + strings.Repeat("a", 100)); v.Unreadable != "" || v.Outcome != cmdpolicy.Allow {
			t.Fatalf("line %d: %v", i, v)
		}
		if i%10 == 0 {
			j.Line("echo 'a")
			j.Line("b'")
		}
	}
}

func TestOpenConstructsAreBounded(t *testing.T) {
	j := judge.New(policy(t, denyBoth))
	refused := 0
	for i := 0; i < 40; i++ {
		if v := j.Line("{ '"); v.Unreadable == judge.UnreadableNesting {
			refused++
		}
	}
	if refused == 0 {
		t.Fatal("constructs pile up without a bound")
	}
	j = judge.New(policy(t, denyBoth))
	j.Line("echo '")
	long := strings.Repeat("a", judge.MaxBytes/2)
	j.Line(long)
	if v := j.Line(long); v.Unreadable != judge.UnreadableLength {
		t.Fatalf("a construct over the bound: %v", v)
	}
}

func TestAnAlertIsGivenOncePerConstruct(t *testing.T) {
	_, got := lines(t, denyBoth, "for i in 1; do", "passwd", "done", "passwd")
	if strings.Join(got, "|") != "allow|alert by rule 3|allow|alert by rule 3" {
		t.Errorf("loop: %q", got)
	}
	_, got = lines(t, denyBoth, "passwd <<EOF", "a", "b", "EOF", "passwd")
	if strings.Join(got, "|") != "alert by rule 3|allow|allow|allow|alert by rule 3" {
		t.Errorf("heredoc: %q", got)
	}
}

func TestASecretIsJudgedByTheRulesAlone(t *testing.T) {
	list := policy(t, "deny reboot; alert passwd; otherwise deny")
	for line, want := range map[string]string{
		"hunter2": "allow", "a(b": "allow", "it's": "allow", "$X": "allow", "!!": "allow", "": "allow", strings.Repeat("a", judge.MaxBytes+1): "allow",
		"reboot": "deny by rule 1", "ls; reboot": "deny by rule 1", "passwd": "alert by rule 2",
	} {
		j := judge.New(list)
		if got := j.Secret(line).String(); got != want || j.Open() {
			t.Errorf("%.40q: %s open=%v, want %s", line, got, j.Open(), want)
		}
	}
}

func TestALineThatEndsAConstructBadlyOpensItsOwn(t *testing.T) {
	j := judge.New(policy(t, denyBoth))
	j.Line("case x in")
	if v := j.Line("while true"); v.Unreadable != "" || !j.Open() {
		t.Fatalf("%v, open: %v", v, j.Open())
	}
	if v := j.Line("do reboot; done"); v.Outcome != cmdpolicy.Deny || j.Open() {
		t.Fatalf("%v, open: %v", v, j.Open())
	}
}

func TestAConstructEndsWhereTheShellEndsIt(t *testing.T) {
	for _, in := range [][]string{{`echo a\\`}, {"cat <<-EOF", "x", "\tEOF"}} {
		if j, _ := lines(t, denyBoth, in...); j.Open() {
			t.Errorf("%q leaves a construct open", in)
		}
	}
	if _, got := lines(t, denyBoth, `re\`, "boot"); !strings.HasPrefix(got[1], "deny") {
		t.Errorf("a name continued on the next line: %q", got)
	}
}

func TestTheFirstRuleIsNamedAndAnAllowedWordMayBeComputed(t *testing.T) {
	for range 20 { // the ranks come from a map
		if v := judge.New(policy(t, denyBoth)).Line("systemctl stop x; reboot"); v.Rule != 1 {
			t.Fatalf("%v", v)
		}
	}
	p := policy(t, "allow git status; deny echo stop; deny reboot; otherwise deny")
	for line, want := range map[string]string{"git $X": "deny", `echo \*`: "deny", "echo $X": "deny (a word that a rule compares is computed)"} {
		if got := judge.New(p).Line(line).String(); got != want {
			t.Errorf("%q: %s, want %s", line, got, want)
		}
	}
}

// A launcher after a launcher, each with an option that is not known, doubles the readings.
func TestTheWorkForALineIsBounded(t *testing.T) {
	line := strings.Repeat("env -Z ", 7) + strings.Repeat("a ", 3000)
	start := time.Now()
	v := judge.New(policy(t, denyBoth)).Line(line)
	if v.Unreadable != judge.UnreadableNesting || time.Since(start) > 2*time.Second {
		t.Fatalf("%v after %v", v, time.Since(start))
	}
}

// The parser waits for the end of these texts where bash does not: bash runs what is there. Found by
// TestLine_BashRunsNothingTheJudgeDidNotSee.
func TestWhatIsThereOfAnUnfinishedTextCanAlreadyBeRefused(t *testing.T) {
	for _, tc := range []struct {
		in   []string
		want string
	}{
		{[]string{"if true; then reboot"}, "deny by rule 1"},
		{[]string{"for i in 1; do sudo reboot"}, "deny by rule 1"},
		{[]string{"reboot && >f {"}, "allow (" + judge.UnreadableSyntax + ")"},
		{[]string{">log if ls"}, "allow (" + judge.UnreadableSyntax + ")"},
		{[]string{">log while ls & sudo reboot"}, "allow (" + judge.UnreadableSyntax + ")"},
		{[]string{"\"$X\" `ls ' `"}, "allow (" + judge.UnreadableName + ")"},
		{[]string{"for i in reboot; do $i"}, "allow (" + judge.UnreadableName + ")"},
		{[]string{"ls `f() \\", " # `"}, "allow (" + judge.UnreadableSyntax + ")"},
		// What the end can still change is left to it.
		{[]string{"for i in 1; do passwd"}, "allow"},
		{[]string{"if systemctl"}, "allow"},
		{[]string{"if bash -c 'if ls"}, "allow"},
		{[]string{"if eval 'if ls;' \\"}, "allow"},
		{[]string{"echo \"reboot"}, "allow"},
		{[]string{"f()"}, "allow"},
	} {
		if _, got := lines(t, denyBoth, tc.in...); got[len(got)-1] != tc.want {
			t.Errorf("%q: %q, want %q", tc.in, got, tc.want)
		}
	}
	// A list of what is permitted waits too: the next words may be the ones it names.
	if _, got := lines(t, "allow systemctl status; otherwise deny", `if systemctl \`, "status; then"); got[0] != "allow" || got[1] != "allow" {
		t.Errorf("list: %q", got)
	}
}
