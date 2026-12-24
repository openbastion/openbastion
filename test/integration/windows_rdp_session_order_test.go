package integration_test

// ADR-0071, the Windows RDP job: the order of its steps keeps Windows from holding the operator's
// session while the protocol isolations connect. On 16 December 2026 the step that ran
// TestRDPWindows_ExtendedMouseButtons came right after the session's logoff and right before the
// isolations: it opened a fresh logon and left 0.4 s in, the isolations' short connections came
// during that logon, and Windows Server 2019 held the session for about 31 s, handing every connection
// in that window a temporary session that showed "Remote Desktop Services is currently busy". Since
// the job moved to the preinstalled runtime service, the isolations come first, right after Windows
// is ready, and the destructive logoff comes last: CI of 24 December 2026 shows no such window in
// Windows' own log. These tests hold that order.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const (
	windowsReadyStep     = "Wait for Windows RDP readiness"
	windowsIsolationStep = "Isolate what Windows refuses after CredSSP"
	windowsLogoffStep    = "Log off the Windows session after all RDP journeys"
)

type workflowStep struct{ name, text string }

var (
	workflowJobKey  = regexp.MustCompile(`(?m)^  [a-z][a-z0-9-]*:$`)
	workflowStepAt  = regexp.MustCompile(`(?m)^      - `)
	workflowStepKey = regexp.MustCompile(`\A      - name: (.+)\n`)
	// A go test that selects tests: -run '^$' only builds.
	workflowGoTestRun = regexp.MustCompile(`go test [^\n]*-run ('[^']*'|"[^"]*")`)
)

// windowsRuntimeSteps splits the workflow around the steps of its windows-runtime job.
func windowsRuntimeSteps(workflow string) (head string, steps []workflowStep, tail string, err error) {
	const job = "\n  windows-runtime:\n"
	start := strings.Index(workflow, job)
	if start < 0 {
		return "", nil, "", fmt.Errorf("no windows-runtime job")
	}
	end := len(workflow)
	if next := workflowJobKey.FindStringIndex(workflow[start+len(job):]); next != nil {
		end = start + len(job) + next[0]
	}
	stepsAt := strings.Index(workflow[start:end], "\n    steps:\n")
	if stepsAt < 0 {
		return "", nil, "", fmt.Errorf("the windows-runtime job has no steps")
	}
	from := start + stepsAt + len("\n    steps:\n")
	bounds := workflowStepAt.FindAllStringIndex(workflow[from:end], -1)
	if len(bounds) == 0 || bounds[0][0] != 0 {
		return "", nil, "", fmt.Errorf("the windows-runtime steps do not start with a step")
	}
	for i, b := range bounds {
		stop := end - from
		if i+1 < len(bounds) {
			stop = bounds[i+1][0]
		}
		text := workflow[from+b[0] : from+stop]
		name := ""
		if m := workflowStepKey.FindStringSubmatch(text); m != nil {
			name = m[1]
		}
		steps = append(steps, workflowStep{name: name, text: text})
	}
	return workflow[:from], steps, workflow[end:], nil
}

// reachesWindows says whether a step opens RDP connections to the Windows service: a go test that
// selects tests, make test-rdp-windows, the reference FreeRDP client, or gopher-rdp.
func reachesWindows(step workflowStep) bool {
	for _, m := range workflowGoTestRun.FindAllStringSubmatch(step.text, -1) {
		if m[1] != `'^$'` {
			return true
		}
	}
	for _, client := range []string{"make test-rdp-windows", "openbastion-rdp-reference-client", "gopher-rdp.sh"} {
		if strings.Contains(step.text, client) {
			return true
		}
	}
	return false
}

// windowsSessionOrder is nil when, among the steps that reach Windows, the isolations come right
// after readiness and the destructive logoff comes last.
func windowsSessionOrder(workflow string) error {
	_, steps, _, err := windowsRuntimeSteps(workflow)
	if err != nil {
		return err
	}
	var reaching []string
	at := map[string]int{}
	for _, s := range steps {
		if reachesWindows(s) {
			at[s.name] = len(reaching)
			reaching = append(reaching, s.name)
		}
	}
	for _, name := range []string{windowsReadyStep, windowsIsolationStep, windowsLogoffStep} {
		if _, ok := at[name]; !ok {
			return fmt.Errorf("no step %q reaches Windows in the windows-runtime job: the scan is broken", name)
		}
	}
	ready, isolation, logoff := at[windowsReadyStep], at[windowsIsolationStep], at[windowsLogoffStep]
	switch {
	case isolation < ready:
		return fmt.Errorf("%q reaches Windows before %q", windowsIsolationStep, windowsReadyStep)
	case isolation > ready+1:
		return fmt.Errorf("%q reaches Windows between %q and %q: it can leave a logon that the isolations then meet", reaching[ready+1], windowsReadyStep, windowsIsolationStep)
	case logoff != len(reaching)-1:
		return fmt.Errorf("%q reaches Windows after %q: a fresh logon after the logoff can be left in the middle", reaching[logoff+1], windowsLogoffStep)
	}
	return nil
}

func windowsRDPWorkflow(t *testing.T) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(repoRoot(t), ".github/workflows/windows-rdp.yml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func TestWindowsRDPWorkflowIsolatesFirstAndLogsOffLast(t *testing.T) {
	if err := windowsSessionOrder(windowsRDPWorkflow(t)); err != nil {
		t.Fatal(err)
	}
}

// moveStep puts the step named name right before the step named before, in the windows-runtime job.
func moveStep(t *testing.T, workflow, name, before string) string {
	t.Helper()
	head, steps, tail, err := windowsRuntimeSteps(workflow)
	if err != nil {
		t.Fatal(err)
	}
	var moved *workflowStep
	var rest []workflowStep
	for i := range steps {
		if steps[i].name == name {
			moved = &steps[i]
			continue
		}
		rest = append(rest, steps[i])
	}
	if moved == nil {
		t.Fatalf("no step %q", name)
	}
	var out strings.Builder
	out.WriteString(head)
	placed := false
	for _, s := range rest {
		if s.name == before {
			out.WriteString(moved.text)
			placed = true
		}
		out.WriteString(s.text)
	}
	if !placed {
		t.Fatalf("no step %q", before)
	}
	out.WriteString(tail)
	return out.String()
}

// The orders that open the window are refused, each for its reason.
func TestWindowsSessionOrderRefusesTheOrdersThatLetWindowsHoldTheSession(t *testing.T) {
	workflow := windowsRDPWorkflow(t)
	if moveStep(t, workflow, windowsLogoffStep, "Stop Windows share synchronization") != workflow {
		t.Fatal("moveStep does not give back the workflow when nothing moves")
	}
	for _, c := range []struct {
		name     string
		workflow string
	}{
		{"the order of 16 December 2026: the logoff, then extended mouse buttons, then the isolations",
			moveStep(t, moveStep(t, workflow, windowsLogoffStep, windowsIsolationStep), "Extended mouse buttons against Windows", windowsIsolationStep)},
		{"a journey between readiness and the isolations",
			moveStep(t, workflow, "RDP interoperability against the runtime service", windowsIsolationStep)},
		{"the isolations before Windows is ready",
			moveStep(t, workflow, windowsIsolationStep, windowsReadyStep)},
		{"a journey after the destructive logoff",
			moveStep(t, workflow, windowsLogoffStep, "FreeRDP against Windows")},
		{"no isolation step", strings.Replace(workflow, "name: "+windowsIsolationStep+"\n", "name: Something else\n", 1)},
		{"no logoff step", strings.Replace(workflow, "name: "+windowsLogoffStep+"\n", "name: Something else\n", 1)},
		{"no windows-runtime job", strings.Replace(workflow, "\n  windows-runtime:\n", "\n  windows-renamed:\n", 1)},
	} {
		if err := windowsSessionOrder(c.workflow); err == nil {
			t.Errorf("%s: accepted", c.name)
		} else {
			t.Logf("%s: %v", c.name, err)
		}
	}
}

// The scan sees what each step does: which steps reach Windows.
func TestReachesWindows(t *testing.T) {
	_, steps, _, err := windowsRuntimeSteps(windowsRDPWorkflow(t))
	if err != nil {
		t.Fatal(err)
	}
	reach := map[string]bool{}
	for _, s := range steps {
		if s.name != "" {
			reach[s.name] = reachesWindows(s)
		}
	}
	for name, want := range map[string]bool{
		windowsReadyStep:                                true,
		windowsIsolationStep:                            true,
		windowsLogoffStep:                               true,
		"Extended mouse buttons against Windows":        true,
		"FreeRDP against Windows":                       true,
		"gopher-rdp against Windows":                    true,
		"RDP resize in a headless browser":              true,
		"Build the RDP proxy and test packages":         false, // -run '^$' only builds
		"Log off sessions opened by protocol isolation": false, // a request on the share, no RDP
		"RDP against FreeRDP":                           false, // FreeRDP's own server, in Docker
	} {
		got, ok := reach[name]
		if !ok {
			t.Errorf("no step %q in the windows-runtime job", name)
			continue
		}
		if got != want {
			t.Errorf("%q: reaches Windows %v, want %v", name, got, want)
		}
	}
}
