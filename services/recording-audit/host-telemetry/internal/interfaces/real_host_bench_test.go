package interfaces

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// realHost is the service, with one host declared, whose enrolment is in the file "enrollment" of work, and
// what the API then says of that host.
type realHost struct {
	*bench
	t          *testing.T
	everything string // as the API gives it
}

type hostEvent struct {
	Kind, At, Until, Account, Target, Method, Address, Program, Reason, ClaimedSession, Key, Watch string
	Port, Count                                                                                    int
	Refused                                                                                        bool
	UID                                                                                            *int64
	File                                                                                           struct{ Path, State, Owner, Mode, SHA256, ModifiedAt string }
}

func newRealHost(t *testing.T, work string) *realHost {
	t.Helper()
	b := &realHost{bench: newBench(t), t: t}
	w := b.call(t, "POST", "/host-telemetry/v1/hosts", map[string]any{"name": "web-1", "addresses": []string{"web-1.example"}, "actorId": "u1", "actorRoles": []string{"hosts"}})
	if w.Code != http.StatusCreated {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	enrollment := strings.ReplaceAll(w.Body.String(), "hosts.example:8444", b.address)
	if err := os.WriteFile(filepath.Join(work, "enrollment"), []byte(enrollment), 0o644); err != nil {
		t.Fatal(err)
	}
	return b
}

// read gives the events of a kind, or all, the oldest first.
func (b *realHost) read(kind string) []hostEvent {
	b.t.Helper()
	var out []hostEvent
	for cursor := ""; ; {
		w := b.call(b.t, "POST", "/host-telemetry/v1/events/search", map[string]any{"host": "web-1", "kind": kind, "cursor": cursor, "actorId": "u1", "actorRoles": []string{"hosts"}})
		var page struct {
			Items      []hostEvent `json:"items"`
			NextCursor string      `json:"nextCursor"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || w.Code != http.StatusOK {
			b.t.Fatalf("%d %s %v", w.Code, w.Body, err)
		}
		b.everything += w.Body.String()
		out = append(out, page.Items...)
		if cursor = page.NextCursor; cursor == "" {
			slices.Reverse(out)
			return out
		}
	}
}

// until waits for the events of a kind to be as is says, and gives them.
func (b *realHost) until(what, kind string, within time.Duration, is func([]hostEvent) bool) []hostEvent {
	b.t.Helper()
	for end := time.Now().Add(within); ; time.Sleep(200 * time.Millisecond) {
		got := b.read(kind)
		if is(got) {
			return got
		}
		if time.Now().After(end) {
			b.t.Fatalf("%s: %+v", what, got)
		}
	}
}

func atLeast(n int) func([]hostEvent) bool { return func(e []hostEvent) bool { return len(e) >= n } }

func some(is func(hostEvent) bool) func([]hostEvent) bool {
	return func(e []hostEvent) bool { return slices.ContainsFunc(e, is) }
}
