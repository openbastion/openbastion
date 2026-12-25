package commandjudge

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

	"github.com/openbastion/openbastion/pkg/commandpolicy"
)

// sandbox is a directory of programs, the only ones bash finds: the real launchers, `boom`, which
// leaves a trace when it runs, and `say`, which does nothing.
func sandbox(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	bin := t.TempDir()
	for _, name := range []string{"bash", "sh", "env", "xargs", "nohup", "nice", "timeout", "find", "setsid", "stdbuf", "cat", "touch"} {
		if path, err := exec.LookPath(name); err == nil {
			if err := os.Symlink(path, filepath.Join(bin, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, script := range map[string]string{"boom": "#!/bin/sh\n: > \"$TRACE\"\n", "say": "#!/bin/sh\n"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return bin
}

// ran gives a text to a real bash and reports whether `boom` ran.
func ran(t *testing.T, bin, text string) (bool, string) {
	t.Helper()
	dir := t.TempDir()
	trace := filepath.Join(dir, "trace")
	cwd := filepath.Join(dir, "cwd")
	if err := os.Mkdir(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(bin, "timeout"), "5", "bash", "--norc", "--noprofile")
	cmd.Dir, cmd.Env, cmd.Stdin = cwd, []string{"PATH=" + bin, "TRACE=" + trace, "X=boom", "HOME=" + cwd}, strings.NewReader(text)
	out, _ := cmd.CombinedOutput()
	_, err := os.Stat(trace)
	return err == nil, string(out)
}

// Lines made at random from the pieces that hide a command are given to a real bash: when it ran
// `boom`, the policy that refuses `boom` must have refused the line.
func TestLine_BashRunsNothingTheJudgeLetThrough(t *testing.T) {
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
	if s := os.Getenv("COMMANDJUDGE_SEED"); s != "" { // to look further than CI does
		seed, _ = strconv.ParseInt(s, 10, 64)
	}
	random := rand.New(rand.NewSource(seed))
	texts := make(chan string)
	var (
		mu               sync.Mutex
		executed, passed int
		group            sync.WaitGroup
	)
	policy := commandpolicy.Policy{Rules: []commandpolicy.Rule{{Program: "boom", Outcome: commandpolicy.Deny}}}
	for range runtime.NumCPU() * 2 {
		group.Add(1)
		go func() {
			defer group.Done()
			for text := range texts {
				// A shell that reads its commands from somewhere else than the terminal is not
				// judged, by decision: `bash < script`, `exec <<< rm`.
				if strings.Contains(text, "<") && (strings.Contains(text, "exec") || strings.Contains(text, "sh")) {
					continue
				}
				j, err := New(policy)
				if err != nil {
					t.Error(err)
					return
				}
				refused := false
				for _, line := range strings.Split(text, "\n") {
					if refused = j.Line(Line{Text: line}).Outcome == commandpolicy.Deny; refused {
						break
					}
				}
				// Only a text the judge lets through proves anything, and one in eight of the others,
				// to know that the texts do run boom.
				if refused && len(text)%8 != 0 {
					continue
				}
				boom, out := ran(t, bin, text+"\n")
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
				}
			}
		}()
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

// Where bash waits for another line, the judge must not take the text for a finished one: what it
// judged would not be what runs.
func TestLine_AnUnfinishedTextIsUnfinishedForBashToo(t *testing.T) {
	bin := sandbox(t)
	for _, text := range []string{
		"if x; then\ny\nelse\nz\nfi", "if x\nthen y; fi", "while x\ndo\ny\ndone", "until x; do\ny; done", "for i in a b\ndo\nx\ndone", "for ((i=0;i<1;i++))\ndo x\ndone", "select i in a\ndo x; done",
		"case x in\nx)\ny\n;;\nesac", "f()\n{\nx\n}", "f() {\nx\n}", "function f\n{\nx\n}", "function f {\nx\n}", "function f()\n(\nx\n)", "(\nx\n)", "{\nx\n}", "x |\ny", "x ||\ny", "x &&\ny", "x |&\ny", "! x |\ny",
		"echo 'a\nb'", "echo \"a\nb\"", "echo $(\nx\n)", "echo `\nx\n`", "echo ${x:-\ny}", "echo $((\n1\n))", "((\n1\n))", "[[ a &&\nb ]]", "[[\na ]]", "a=(\n1\n2\n)", "x <(\ny\n)", "echo $'a\nb'",
		"cat <<E\nx\nE", "cat <<-E\n\tx\n\tE", "cat <<'E'\n$(x\nE", "cat <<E <<F\nx\nE\ny\nF", "cat <<E |\nx\nE\ny", "cat <<E; if x\na\nE\nthen y; fi", "coproc {\nx\n}", "time {\nx\n}", "x; if y; then\nz; fi",
		"if x; then (\ny; ); fi", "echo \"$(cat <<E\nx\nE\n)\"", "echo \"$(\nx\n)\"", "x && {\ny; }",
	} {
		lines := strings.Split(text, "\n")
		for n := 1; n <= len(lines); n++ {
			part := strings.Join(lines[:n], "\n")
			cmd := exec.Command(filepath.Join(bin, "bash"), "-n")
			cmd.Stdin = strings.NewReader(part + "\n")
			out, _ := cmd.CombinedOutput()
			said := string(out)
			waits := strings.Contains(said, "unexpected end of file") || strings.Contains(said, "unexpected EOF") || strings.Contains(said, "delimited by end-of-file") || strings.Contains(said, "missing `")
			if a := analyse(part, 0); waits != (a.status == unfinished) || !waits && a.status == invalid {
				t.Errorf("%q: bash waits=%v, the judge says %d\n%s", part, waits, a.status, said)
			}
		}
	}
}

// A line is refused, never a crash or a hang, whatever its bytes; and what an unquoted rm does in
// front of it does not depend on what follows.
func FuzzLine(f *testing.F) {
	for _, seed := range []string{"rm x", "ls\nrm x", "cat <<E\n$(rm x)\nE", "bash -c 'rm x'", "sudo -u \"$U\" xargs -I{} {}", "su -lc 'x' -", "find . -exec {} \\;", "$'\\x72m'", "{rm,x}", "!rm", "f()\n{", "trap 'x' EXIT", "a\x80", "\\", "((", "timeout -k"} {
		f.Add(seed)
	}
	policy := commandpolicy.Policy{Rules: []commandpolicy.Rule{{Program: "rm", Outcome: commandpolicy.Deny}, {Program: "systemctl", Words: []string{"stop"}, Outcome: commandpolicy.Deny}, {Program: "ls", Outcome: commandpolicy.Alert}}}
	f.Fuzz(func(t *testing.T, text string) {
		j, err := New(policy)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(text, "\n") {
			for _, secret := range []bool{false, true} {
				v := j.Line(Line{Text: line, Secret: secret})
				if v.Outcome != commandpolicy.Allow && v.Outcome != commandpolicy.Alert && v.Outcome != commandpolicy.Deny {
					t.Fatalf("%q: outcome %q", line, v.Outcome)
				}
				if v.Rule < 0 || v.Rule > len(policy.Rules) || v.Rule > 0 && v.Program != policy.Rules[v.Rule-1].Program || v.Rule == 0 && v.Program != "" {
					t.Fatalf("%q: %+v does not name a rule of the policy", line, v)
				}
				if v.Outcome == commandpolicy.Deny && j.Open() {
					t.Fatalf("%q: refused, and still open", line)
				}
				if secret && v.Unreadable != "" {
					t.Fatalf("%q: called unreadable at a password prompt", line)
				}
			}
		}
		// A refused program is refused in front of any text that stays on its line.
		// `rm (` starts the definition of a function, or nothing: it does not run rm.
		if first, _, _ := strings.Cut(text, "\n"); len(first) < MaxTextBytes-8 && !strings.HasPrefix(strings.TrimLeft(first, " \t\r\x00"), "(") {
			fresh, _ := New(policy)
			if v := fresh.Line(Line{Text: "rm " + first}); v.Outcome != commandpolicy.Deny && !fresh.Open() {
				t.Fatalf("rm %q passes: %+v", first, v)
			}
		}
	})
}
