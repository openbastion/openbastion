package judge_test

import (
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/cmdpolicy/judge"
)

// FuzzLine gives the judge what an operator can type. Whatever it is: no panic, a bounded time, the
// same answer twice, and a refused command that is found again when it is put after it as a line of
// its own, or before it in a chain that can still be read.
func FuzzLine(f *testing.F) {
	for _, s := range []string{"ls; reboot", "cat <<EOF\nx\nEOF", "echo 'a\nb'", "bash -c \"eval 'ls'\"", "sudo -u bob -- env A=b xargs -I{} ls {}",
		"for i in 1; do\nls\ndone", "$((1+$(ls)))", "a=(1 2); [[ a =~ b ]]", "find . -exec ls {} +", "\\", "<<A <<-'B'\nA\n\tB", "{a,b} !x ^y"} {
		f.Add(s)
	}
	p := policy(f, "deny reboot; deny systemctl stop now; alert passwd; otherwise allow")
	f.Fuzz(func(t *testing.T, text string) {
		start := time.Now()
		judged := func() (*judge.Judge, string) {
			j, out := judge.New(p), ""
			for _, l := range strings.Split(text, "\n") {
				j.Secret(l)
				out += j.Line(l).String() + "\n"
			}
			return j, out
		}
		j, first := judged()
		if _, second := judged(); second != first {
			t.Fatalf("two answers for %q:\n%s%s", text, first, second)
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Fatalf("%q took %s", text, took)
		}
		if v := j.Line("reboot"); v.Outcome != cmdpolicy.Deny && v.Unreadable == "" {
			t.Fatalf("after %q, reboot is %v", text, v)
		}
		if strings.Contains(text, "\n") || len(text) > judge.MaxBytes-20 {
			return
		}
		if v := judge.New(p).Line("reboot; " + text); v.Outcome != cmdpolicy.Deny && v.Unreadable == "" {
			if j := judge.New(p); j.Line("reboot; "+text) == v && !j.Open() {
				t.Fatalf("reboot before %q is %v", text, v)
			}
		}
	})
}

func BenchmarkLine(b *testing.B) {
	p := policy(b, "deny reboot; deny systemctl stop; otherwise allow")
	for name, line := range map[string]string{
		"ordinary": "sudo systemctl status nginx | grep -c 'active (running)'",
		"nested":   strings.Repeat("$(", 1300) + strings.Repeat(")", 1300),
		"options":  "systemctl " + strings.Repeat("-a stop ", 1000),
		"evals":    strings.Repeat("eval ls;", 1000),
		"finds":    "find " + strings.Repeat("-exec sudo ls ", 580),
		"unknown":  strings.Repeat("sudo -Z ", 1000),
	} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				judge.New(p).Line(line)
			}
		})
	}
}
