package infrastructure_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

func exportStoreContract(t *testing.T, s interface {
	application.Store
	application.ExportStore
}) {
	ctx := context.Background()
	var chain []*domain.Event
	for _, id := range []string{"evt_exp_1", "evt_exp_2", "evt_exp_3"} {
		e := &domain.Event{ID: id, Timestamp: time.Date(2026, 1, 1, 0, 0, 0, 1000, time.UTC), Action: "a", ResourceType: "session", ResourceID: "s", Emitter: "e",
			Hash: []byte(id), HashVersion: 4, KeyID: "k", Success: true}
		if len(chain) > 0 {
			e.PrevHash = chain[len(chain)-1].Hash
		}
		if err := s.Append(ctx, e); err != nil {
			t.Fatal(err)
		}
		chain = append(chain, e)
	}
	ids := func(after string, limit int) (out []string) {
		t.Helper()
		events, err := s.EventsAfter(ctx, after, limit)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range events {
			out = append(out, e.ID)
		}
		return out
	}
	for _, c := range []struct {
		after string
		limit int
		want  []string
		count int64
	}{
		{"", 10, []string{"evt_exp_1", "evt_exp_2", "evt_exp_3"}, 3},
		{"evt_gone", 10, []string{"evt_exp_1", "evt_exp_2", "evt_exp_3"}, 3},
		{"evt_exp_1", 1, []string{"evt_exp_2"}, 2},
		{"evt_exp_1", 10, []string{"evt_exp_2", "evt_exp_3"}, 2},
		{"evt_exp_3", 10, nil, 0},
	} {
		if got := ids(c.after, c.limit); !reflect.DeepEqual(got, c.want) {
			t.Fatalf("after %q: %q, want %q", c.after, got, c.want)
		}
		if n, err := s.CountAfter(ctx, c.after); err != nil || n != c.count {
			t.Fatalf("count after %q: %d, %v", c.after, n, err)
		}
	}

	if all, err := s.ExportCursors(ctx); err != nil || len(all) != 0 {
		t.Fatalf("%v, %v", all, err)
	}
	c := domain.ExportCursor{Name: "siem", Active: true}
	if err := s.OpenExport(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := s.OpenExport(ctx, c); err == nil {
		t.Fatal("a series opened twice")
	}
	c = domain.ExportCursor{Name: "siem", Sequence: 7, EventID: "evt_exp_2", EventHash: []byte("evt_exp_2"), EventVersion: 4, AnnouncedHost: "https://siem.test",
		Active: true, FailingSince: time.Date(2026, 1, 2, 3, 4, 5, 6000, time.UTC), ReportedReason: "refused"}
	if err := s.SaveExport(ctx, c, 0); err != nil {
		t.Fatal(err)
	}
	mine := func() domain.ExportCursor {
		t.Helper()
		all, err := s.ExportCursors(ctx)
		if err != nil || len(all) != 1 {
			t.Fatalf("%v, %v", all, err)
		}
		return all[0]
	}
	if got := mine(); !reflect.DeepEqual(got, c) {
		t.Fatalf("kept %+v, want %+v", got, c)
	}
	for _, bad := range []struct {
		name string
		from uint64
	}{{"siem", 0}, {"other", 7}} {
		stale := c
		stale.Name, stale.Sequence = bad.name, 9
		if err := s.SaveExport(ctx, stale, bad.from); !errors.Is(err, domain.ErrExportCursorMoved) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	c.FailingSince, c.ReportedReason, c.Active = time.Time{}, "", false
	if err := s.SaveExport(ctx, c, 7); err != nil {
		t.Fatal(err)
	}
	if got := mine(); !reflect.DeepEqual(got, c) {
		t.Fatalf("kept %+v, want %+v", got, c)
	}
}

func TestExportStore_InMemory(t *testing.T) {
	exportStoreContract(t, infrastructure.NewInMemoryStore())
}

func TestExportStore_Postgres(t *testing.T) {
	db := testDB(t)
	empty := func() {
		for _, q := range []string{`DELETE FROM session_alert_detection_outbox`, `DELETE FROM audit_events`, `DELETE FROM audit_export_cursor`} {
			if _, err := db.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
	}
	empty()
	t.Cleanup(empty)
	exportStoreContract(t, infrastructure.NewPostgresStore(db))
}
