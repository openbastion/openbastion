package judge_test

import (
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/cmdpolicy/judge"
)

// sandbox is a directory of programs, the only ones bash finds: the real launchers, "boom", which
// leaves a trace when it runs, and "say", which does nothing.
func sandbox(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	for _, name := range []string{"bash", "timeout", "sh", "env", "xargs", "nohup", "nice", "find", "setsid", "stdbuf", "cat", "touch"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Skipf("%s is not installed", name)
		}
		if err := os.Symlink(path, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	for name, script := range map[string]string{"boom": "#!/bin/sh\n: > \"$TRACE\"\n", "say": "#!/bin/sh\n"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return bin
}

// ranBoom gives a text to a real bash and says whether boom ran, and what bash answered.
func ranBoom(t *testing.T, bin, text string) (bool, string) {
	t.Helper()
	dir := t.TempDir()
	trace, cwd := filepath.Join(dir, "trace"), filepath.Join(dir, "cwd")
	if err := os.Mkdir(cwd, 0o755); err != nil {
		t.Error(err)
	}
	cmd := exec.Command(filepath.Join(bin, "timeout"), "5", "bash", "--norc", "--noprofile")
	cmd.Dir, cmd.Env, cmd.Stdin = cwd, []string{"PATH=" + bin, "TRACE=" + trace, "X=boom", "HOME=" + cwd}, strings.NewReader(text)
	out, _ := cmd.CombinedOutput()
	_, err := os.Stat(trace)
	return err == nil, string(out)
}

// Lines made at random from the pieces that hide a command are given to a real bash. When it ran
// boom, a policy that refuses boom must have refused the text, and one that signals boom must have
// signalled it or said that it could not read it.
func TestLine_BashRunsNothingTheJudgeDidNotSee(t *testing.T) {
	bin := sandbox(t)
	pieces := strings.Split("boom|boom|boom x|bo\\om|'boom'|\"boom\"|bo''om|$X|\"$X\"|${X}|$'boom'|$'\\x62oom'|{boom,x}|b[o]om|say|say boom|x|A=1|"+
		";|;|&&|\\|\\||\\||&|!|(|)|{|}|$(|)|`|\"|'|\\|\n|\\\n|#|<<E|\nE\n|<<<|>f|<|2>&1|"+
		"if|then|fi|else|while|do|done|for i in boom|for i in 1|$i|case x in|x)|;;|esac|f()|f|function g|g|time|coproc|[[|]]|((|))|1|"+
		"env|env -i|env A=1|env -u A|xargs|xargs -n1|-I{}|{}|nohup|nice|nice -n 1|timeout 3|timeout -k 1 3|setsid|stdbuf -oL|command|command -v|builtin|exec|exec -a x|--|"+
		"eval|eval 'boom'|bash -c|bash -c 'boom'|sh -c boom|sh -c|bash -ec|trap boom EXIT|trap 'boom' EXIT|find . -exec|\\;|+|./boom|"+bin+"/boom|-n|-x|say $(|say `|say \"$(|)\"", "|")
	// The separator of the list is also a piece: put back.
	for i, p := range pieces {
		if p == `\` && i+1 < len(pieces) && pieces[i+1] == `\` {
			pieces[i], pieces[i+1] = "||", "|"
		}
	}
	seed := int64(228)
	if s := os.Getenv("JUDGE_SEED"); s != "" { // to look further than CI does
		var err error
		if seed, err = strconv.ParseInt(s, 10, 64); err != nil {
			t.Fatal(err)
		}
	}
	random := rand.New(rand.NewSource(seed))
	deny, alert := policy(t, "deny boom; otherwise allow"), policy(t, "alert boom; otherwise allow")
	seen := func(p cmdpolicy.Policy, text string) (seen, waits bool) {
		j := judge.New(p)
		for _, line := range strings.Split(text, "\n") {
			if v := j.Line(line); v.Outcome != cmdpolicy.Allow || v.Unreadable != "" {
				return true, false
			}
		}
		return false, j.Open()
	}
	texts := make(chan string)
	var (
		mu               sync.Mutex
		executed, passed int
		group            sync.WaitGroup
	)
	for range runtime.NumCPU() * 2 {
		group.Go(func() {
			for text := range texts {
				// A shell that reads its commands from somewhere else than the terminal is not
				// judged, by decision: "bash < script", "exec <<< reboot".
				if strings.Contains(text, "<") && (strings.Contains(text, "exec") || strings.Contains(text, "sh")) {
					continue
				}
				refused, _ := seen(deny, text)
				signalled, waits := seen(alert, text)
				signalled = signalled || waits // an alert waits for the end of a construct
				// Only a text that passes proves anything, and one in eight of the others, to know
				// that the texts do run boom.
				if refused && signalled && len(text)%8 != 0 {
					continue
				}
				boom, out := ranBoom(t, bin, text+"\n")
				mu.Lock()
				if boom {
					executed++
				}
				if !refused {
					passed++
				}
				mu.Unlock()
				if boom && !refused {
					t.Errorf("bash ran the refused command of %q\n%s", text, out)
				} else if boom && !signalled {
					t.Errorf("bash ran the command of %q, neither signalled nor said unreadable\n%s", text, out)
				}
			}
		})
	}
	count := 10000
	if testing.Short() {
		count = 2000
	}
	for range count {
		var b strings.Builder
		for n := 1 + random.Intn(7); n > 0; n-- {
			b.WriteString(pieces[random.Intn(len(pieces))])
			if random.Intn(5) > 0 {
				b.WriteByte(' ')
			}
		}
		texts <- b.String()
	}
	close(texts)
	group.Wait()
	t.Logf("%d texts let through and run by bash, %d texts that did run boom", passed, executed)
	if passed < count/50 || executed < count/200 {
		t.Fatal("the texts prove too little")
	}
}

// Where bash waits for another line, the judge waits too, and nowhere else: what it judged would
// otherwise not be what runs.
func TestLine_AConstructIsOpenWhereBashWaits(t *testing.T) {
	bin := sandbox(t)
	for _, text := range []string{
		"if x; then\ny\nelse\nz\nfi", "if x\nthen y; fi", "while x\ndo\ny\ndone", "until x; do\ny; done", "for i in a b\ndo\nx\ndone", "for ((i=0;i<1;i++))\ndo x\ndone", "select i in a\ndo x; done",
		"case x in\nx)\ny\n;;\nesac", "f()\n{\nx\n}", "f() {\nx\n}", "function f\n{\nx\n}", "function f {\nx\n}", "function f()\n(\nx\n)", "(\nx\n)", "{\nx\n}", "x |\ny", "x ||\ny", "x &&\ny", "x |&\ny", "! x |\ny",
		"echo 'a\nb'", "echo \"a\nb\"", "echo $(\nx\n)", "echo `\nx\n`", "echo ${x:-\ny}", "echo $((\n1\n))", "((\n1\n))", "[[ a &&\nb ]]", "[[\na ]]", "a=(\n1\n2\n)", "x <(\ny\n)", "echo $'a\nb'",
		"cat <<E\nx\nE", "cat <<-E\n\tx\n\tE", "cat <<'E'\n$(x\nE", "cat <<E <<F\nx\nE\ny\nF", "cat <<E |\nx\nE\ny", "cat <<E; if x\na\nE\nthen y; fi", "coproc {\nx\n}", "time {\nx\n}", "x; if y; then\nz; fi",
		"if x; then (\ny; ); fi", "echo \"$(cat <<E\nx\nE\n)\"", "echo \"$(\nx\n)\"", "x && {\ny; }",
	} {
		lines := strings.Split(text, "\n")
		j := judge.New(policy(t, "deny reboot; otherwise allow"))
		for n, line := range lines {
			part := strings.Join(lines[:n+1], "\n")
			cmd := exec.Command(filepath.Join(bin, "bash"), "-n")
			cmd.Stdin = strings.NewReader(part + "\n")
			out, _ := cmd.CombinedOutput()
			said := string(out)
			waits := strings.Contains(said, "unexpected end of file") || strings.Contains(said, "unexpected EOF") || strings.Contains(said, "delimited by end-of-file") || strings.Contains(said, "missing `")
			if v := j.Line(line); j.Open() != waits || v != (judge.Verdict{Outcome: cmdpolicy.Allow}) {
				t.Errorf("%q: bash waits=%v, the judge waits=%v and says %v\n%s", part, waits, j.Open(), v, said)
			}
		}
	}
}
