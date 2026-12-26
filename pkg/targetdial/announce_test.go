package targetdial

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestDetails_FitTheAuditWhateverTheConfiguration(t *testing.T) {
	var prefixes []string
	for i := range MaxPrefixes {
		prefixes = append(prefixes, fmt.Sprintf("fd12:3456:789a:bcde:1234:5678:9abc:%04x/128", 0x1000+i))
	}
	joined := strings.Join(prefixes, ",")
	details := mustPolicy(t, joined, joined).Details()
	if len(details) > 16 {
		t.Fatalf("%d details: the audit takes 16", len(details))
	}
	all := ""
	for key, value := range details {
		if value == "" || len(value) > 256 {
			t.Errorf("%s holds %d bytes", key, len(value))
		}
		all += "," + value
	}
	for _, p := range prefixes {
		if strings.Count(all, p) != 2 {
			t.Errorf("%s is not in both lists", p)
		}
	}
	if d := (Policy{}).Details(); d["allowed"] != "none" || d["denied"] != "none" {
		t.Errorf("no configuration: %v", d)
	}
}

func TestAnnounce_TriesUntilTheAuditTakesItThenStops(t *testing.T) {
	calls, logged := 0, 0
	mustPolicy(t, "127.0.0.0/8", "").Announce(context.Background(), func(_ context.Context, details map[string]string) error {
		calls++
		if calls == 1 {
			return errors.New("not there yet")
		}
		if details["allowed"] != "127.0.0.0/8" {
			t.Errorf("details %v", details)
		}
		return nil
	}, func(string, ...any) { logged++ })
	if calls != 2 || logged != 1 {
		t.Fatalf("%d calls, %d lines", calls, logged)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	done := make(chan struct{})
	go func() {
		Policy{}.Announce(ctx, func(context.Context, map[string]string) error { return errors.New("down") }, func(string, ...any) {})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Announce outlives its context")
	}
}
