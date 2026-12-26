package infrastructure

import (
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/command-recorder/internal/domain"
)

func TestTypedEntry_RoundTrips_AndRefusesWhatItDoesNotKnow(t *testing.T) {
	for _, e := range []domain.CommandEntry{
		{Command: `{"kind":"statement"}`},
		{Kind: domain.KindStatement, Statement: 7, Command: " SELECT '<&>\u2028é'\n"},
		{Kind: domain.KindOutcome, Statement: 7, Outcome: &domain.Outcome{State: "error", Duration: 1500 * time.Millisecond, Rows: 2, Code: "42P01"}},
	} {
		text, err := entryText(e)
		if err != nil {
			t.Fatal(err)
		}
		got, err := entryFromText(domain.CommandEntry{}, text)
		if err != nil || got.Command != e.Command || got.Kind != e.Kind || got.Statement != e.Statement || (e.Outcome != nil && *got.Outcome != *e.Outcome) {
			t.Errorf("%+v: %+v %v", e, got, err)
		}
	}
	for _, text := range []string{"", "null", `{"kind":"result","statement":1}`, `{"kind":"statement","statement":1,"text":"x","by":"ann"}`,
		`{"kind":"statement","statement":1,"text":"x"}{}`, `{"kind":"statement","text":"x"}`, `{"kind":"outcome","statement":1,"state":"fine"}`} {
		if _, err := entryFromText(domain.CommandEntry{}, typedMark+text); err == nil {
			t.Errorf("read %s", text)
		}
	}
	if !strings.HasPrefix(typedMark, "\x00") {
		t.Error("a line of a shell may begin with the mark")
	}
}
