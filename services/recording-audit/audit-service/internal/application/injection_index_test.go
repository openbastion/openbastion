package application

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

func injectionNo(n int) string { return fmt.Sprintf("%032x", n) }

// evidence writes one event of injection n at a day of 2025.
func (x *indexed) evidence(svc *AuditService, n int, at time.Time, action string) {
	x.t.Helper()
	before := x.clock.t
	x.clock.t = at
	defer func() { x.clock.t = before }()
	if _, err := svc.EmitEventAsWithDetails(context.Background(), "ssh-proxy", "alice", action, "session", fmt.Sprintf("s-%d", n),
		map[string]string{"injection_id": injectionNo(n), "protocol": "ssh", "account_id": "acc"}, action != secretInjectionFailed); err != nil {
		x.t.Fatal(err)
	}
}

func monthReport(svc *AuditService, month time.Month) (*ServedActivityReport, error) {
	from := monthOf(day(2025, month, 1))
	return svc.PrivilegedActivityReport(context.Background(), from, from.AddDate(0, 0, 28), "auditor")
}

// injectionOverMonths is a chain where injection 1 starts in May and ends in June, 2 is all of May, and
// 3 to 5 start in June and never end. It is 30 June.
func injectionOverMonths(t *testing.T) *indexed {
	x := newIndexed(t)
	x.evidence(x.svc, 1, day(2025, time.May, 7), secretInjectionStarted)
	x.evidence(x.svc, 2, day(2025, time.May, 7), secretInjectionStarted)
	x.evidence(x.svc, 2, day(2025, time.May, 8), secretInjectionDone)
	x.clock.t = day(2025, time.June, 30)
	for i := range 3 {
		x.evidence(x.svc, 3+i, day(2025, time.June, 2), secretInjectionStarted)
	}
	x.evidence(x.svc, 1, day(2025, time.June, 10), secretInjectionDone)
	x.check()
	return x
}

// ADR-0249 §9: an injection is classified with all its evidence, whose loss is refused wherever it is.
func TestPostgresInjections_EvidenceOutOfThePeriodIsReadAndVerified(t *testing.T) {
	ctx := context.Background()
	t.Run("counted where it was first seen, whole", func(t *testing.T) {
		t.Parallel()
		x := injectionOverMonths(t)
		may := InjectionCounts{Completed: 2}
		june := InjectionCounts{OutcomeUnknown: 3} // and not the one that only ends there
		digests := map[time.Month]string{}
		for round := range 2 {
			for month, want := range map[time.Month]InjectionCounts{time.April: {}, time.May: may, time.June: june} {
				got, err := monthReport(x.svc, month)
				if err != nil || got.Report.SecretInjections != want {
					t.Fatalf("%s: %+v, %v: want %+v", month, got, err, want)
				}
				if round == 0 {
					digests[month] = got.ReportDigest
				} else if digests[month] != got.ReportDigest {
					t.Fatalf("%s: another digest once archived", month)
				}
			}
			if round == 0 {
				x.clock.t = day(2025, time.July, 20)
				if _, err := x.svc.ArchiveDue(ctx); err != nil { // up to May: the injection is half archived
					t.Fatal(err)
				}
			}
		}
		x.svc = x.start() // the index is built from the archives too
		if got, err := monthReport(x.svc, time.May); err != nil || got.ReportDigest != digests[time.May] || got.ArchivedEvents != 8 {
			t.Fatalf("after a restart: %+v, %v", got, err)
		}
	})
	const result = `resource_id = 's-1' AND action = 'session.secret_injected'`
	for name, attack := range map[string]string{
		"its result deleted":           `DELETE FROM audit_events WHERE ` + result,
		"its result changed":           `UPDATE audit_events SET success = false WHERE ` + result,
		"its result of another hour":   `UPDATE audit_events SET ts = ts - interval '2 hours' WHERE ` + result,
		"its result moved":             `UPDATE audit_events SET seq = seq - 20 WHERE ` + result,
		"an event beside it deleted":   `DELETE FROM audit_events WHERE resource_id = 's-4'`,
		"an event after it changed":    `UPDATE audit_events SET actor_id = 'mallory' WHERE resource_id = 'after'`,
		"its result, not the last":     `UPDATE audit_events SET details = details - 'injection_id' WHERE ` + result,
		"its result out of all blocks": `UPDATE audit_events SET ts = ts + interval '3 years' WHERE ` + result,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			x := injectionOverMonths(t)
			x.emit(x.svc, "after")
			x.emit(x.svc, "last") // the mark is not what is altered
			x.check()
			if _, err := monthReport(x.svc, time.May); err != nil {
				t.Fatal(err)
			}
			x.exec(attack)
			if got, err := monthReport(x.svc, time.May); err == nil {
				t.Errorf("the report of May was served: %+v", got.Report)
			}
			if got, err := x.svc.ReconcileSecretInjections(ctx, 100, ""); err == nil {
				t.Errorf("the injections were served: %+v", got.Outcomes)
			}
			if _, err := monthReport(x.svc, time.March); err != nil {
				t.Errorf("the report of March, which reads nothing of it: %v", err)
			}
		})
	}
	t.Run("in an archive that was changed", func(t *testing.T) {
		t.Parallel()
		x := injectionOverMonths(t)
		x.clock.t = day(2025, time.August, 20)
		x.emit(x.svc, "last")
		if _, err := x.svc.ArchiveDue(ctx); err != nil {
			t.Fatal(err)
		}
		if got, err := monthReport(x.svc, time.May); err != nil || got.ArchivedEvents != 12 {
			t.Fatalf("%+v, %v", got, err)
		}
		x.arch.files["audit-2025-06.jsonl"] = append(x.arch.files["audit-2025-06.jsonl"], '\n')
		if _, err := monthReport(x.svc, time.May); err == nil {
			t.Error("the report of May was served without what ends its injection")
		}
		if _, err := x.svc.ReconcileSecretInjections(ctx, 100, ""); err == nil {
			t.Error("the injections were served")
		}
		if got, err := monthReport(x.svc, time.March); err != nil || got.Report.EventsInPeriod != 5 {
			t.Errorf("March: %+v, %v", got, err)
		}
	})
}

// ADR-0249 §5: the report refuses what the journal refuses.
func TestPostgresReport_ThePeriodIsVerified(t *testing.T) {
	x := newIndexed(t)
	if got, err := monthReport(x.svc, time.March); err != nil || got.Report.EventsInPeriod != 5 || got.ScannedEvents != 5 || got.ArchivedEvents != 0 {
		t.Fatalf("%+v, %v", got, err)
	}
	x.exec(`DELETE FROM audit_events WHERE resource_id = '03-2'`)
	if got, err := monthReport(x.svc, time.March); err == nil {
		t.Fatalf("a report of %d events", got.Report.EventsInPeriod)
	}
	if got, err := monthReport(x.svc, time.January); err != nil || got.Report.EventsInPeriod != 5 {
		t.Fatalf("%+v, %v", got, err)
	}
	if _, err := x.svc.CheckWholeChain(context.Background()); err == nil {
		t.Fatal("a full check verified the chain")
	}
	if _, err := monthReport(x.svc, time.January); err == nil {
		t.Fatal("a report after a full check that failed")
	}
	if _, err := x.svc.ReconcileSecretInjections(context.Background(), 10, ""); err == nil {
		t.Fatal("the injections after a full check that failed")
	}
}

// A month archived while the whole chain is read is in the database and in the archives: its evidence
// counts once. The same while a report or the injections are read.
func TestPostgresInjections_AMonthArchivedMeanwhileCountsOnce(t *testing.T) {
	ctx := context.Background()
	for name, read := range map[string]func(*AuditService) error{
		"during the full check": func(svc *AuditService) error { _, err := svc.CheckWholeChain(ctx); return err },
		"during the report":     func(svc *AuditService) error { _, err := monthReport(svc, time.May); return err },
		"during the injections": func(svc *AuditService) error { _, err := svc.ReconcileSecretInjections(ctx, 100, ""); return err },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			x := injectionOverMonths(t)
			want, err := monthReport(x.svc, time.May)
			if err != nil {
				t.Fatal(err)
			}
			x.clock.t = day(2025, time.July, 20)
			svc, other := x.start(), x.start()
			if name != "during the full check" {
				if _, err := svc.CheckWholeChain(ctx); err != nil {
					t.Fatal(err)
				}
			}
			archived := false
			svc.store = &pausedStore{PostgresStore: infrastructure.NewPostgresStore(x.db), after: func() {
				archived = true
				if names, err := other.ArchiveDue(ctx); err != nil || len(names) != 5 {
					t.Errorf("archived %v, %v", names, err)
				}
			}}
			if err := read(svc); err != nil || !archived {
				t.Fatalf("archived meanwhile: %v; %v", archived, err)
			}
			got, err := monthReport(svc, time.May)
			if err != nil || got.ReportDigest != want.ReportDigest {
				t.Fatalf("%+v, %v: want %+v", got, err, want.Report)
			}
			list, err := svc.ReconcileSecretInjections(ctx, 100, "")
			if err != nil || len(list.Outcomes) != 5 {
				t.Fatalf("%+v, %v", list, err)
			}
			for _, o := range list.Outcomes {
				if done := o.InjectionID == injectionNo(1) || o.InjectionID == injectionNo(2); done != (o.Status == "completed") {
					t.Errorf("%+v", o)
				}
			}
		})
	}
}

// A receipt that left with its month is found in its archive, verified.
func TestPostgresCheckpoint_AnArchivedReceiptIsVerified(t *testing.T) {
	ctx := context.Background()
	x := newIndexed(t)
	line := RecordingCheckpoint{Version: 1, RecordingKind: "command", OperationID: "op-1", SessionID: "s-1", LastSequence: 1, HeadMAC: make([]byte, 32)}
	id, err := x.svc.EmitRecordingCheckpoint(ctx, "command-recorder", line)
	if err != nil {
		t.Fatal(err)
	}
	x.clock.t = day(2025, time.July, 20)
	x.emit(x.svc, "last")
	x.archive(x.svc, 5)
	if again, err := x.svc.EmitRecordingCheckpoint(ctx, "command-recorder", line); err != nil || again != id {
		t.Fatalf("sent again: %s, %v: want %s", again, err, id)
	}
	x.exec(`UPDATE recording_checkpoint_idempotency SET audit_event_id = 'evt_never'`)
	if _, err := x.svc.EmitRecordingCheckpoint(ctx, "command-recorder", line); !errors.Is(err, domain.ErrRecordingCheckpointConflict) {
		t.Fatalf("its receipt names an event that never was: %v", err)
	}
	x.exec(`UPDATE recording_checkpoint_idempotency SET audit_event_id = $1`, id)
	x.arch.files["audit-2025-05.jsonl"] = append(x.arch.files["audit-2025-05.jsonl"], '\n')
	if _, err := x.svc.EmitRecordingCheckpoint(ctx, "command-recorder", line); !errors.Is(err, domain.ErrRecordingCheckpointUnavailable) {
		t.Fatalf("its archive changed: %v", err)
	}
}

// The index that says too little or too much gives a refusal, not another classification.
func TestInjections_TheEvidenceReadIsTheEvidenceVerified(t *testing.T) {
	for _, off := range []int{-1, 1} {
		svc, _, c := reportService(t)
		for _, action := range []string{secretInjectionStarted, secretInjectionDone} {
			emitAt(t, svc, c, 2, "ssh-proxy", action, "s1", map[string]string{"injection_id": injectionNo(1), "protocol": "ssh", "account_id": "acc"}, true)
		}
		c.t = at(5)
		if _, err := svc.ReconcileSecretInjections(context.Background(), 10, ""); err != nil {
			t.Fatal(err)
		}
		svc.watch.index.injections.places[0].count += off
		if got, err := svc.ReconcileSecretInjections(context.Background(), 10, ""); err == nil {
			t.Fatalf("served %+v", got.Outcomes)
		}
	}
}

// The same reports and the same lists as the whole history gives, on chains whose clock goes back and
// whose months leave, with evidence that is missing, repeated, or far from the rest.
func TestInjections_AreWhatTheWholeHistorySays(t *testing.T) {
	ctx := context.Background()
	for seed := range uint64(6) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(seed, 2499))
			c := &clock{}
			svc := NewAuditService(infrastructure.NewInMemoryStore()).WithChainKeys(mustKeys(t, keyA, "")).WithAnchors(&memoryAnchors{}).
				WithArchive(&memoryArchiver{files: map[string][]byte{}, events: map[string][]*domain.Event{}}, 1)
			svc.now = c.now
			start := monthOf(day(2025, time.January, 1))
			for month := range 4 {
				first := start.AddDate(0, month, 0)
				for i, n := 0, 1200+r.IntN(1500); i < n; i++ {
					at := i
					if seed%2 == 1 {
						at = i % 1100
					}
					c.t = first.Add(time.Duration(float64(27*24*time.Hour) * (float64(at) + 50*r.Float64()) / float64(n+50))).Truncate(time.Hour)
					if r.IntN(8) > 0 {
						emitN(t, svc, 1)
						continue
					}
					action := []string{secretInjectionStarted, secretInjectionDone, secretInjectionFailed}[r.IntN(3)]
					if _, err := svc.EmitEventAsWithDetails(ctx, "ssh-proxy", "alice", action, "session", "s",
						map[string]string{"injection_id": injectionNo(r.IntN(600)), "protocol": "ssh", "account_id": "acc"}, action != secretInjectionFailed); err != nil {
						t.Fatal(err)
					}
				}
				if r.IntN(2) == 0 {
					if _, err := svc.CheckWholeChain(ctx); err != nil {
						t.Fatal(err)
					}
				}
			}
			end := start.AddDate(0, 4, 0)
			for round := range 20 {
				if c.t = end; round == 10 {
					for n := 1; n > 0; { // a month whose events await the detection does not leave
						var err error
						if n, err = svc.ProcessSessionAlertDetections(ctx, 100); err != nil {
							t.Fatal(err)
						}
					}
					if names, err := svc.ArchiveDue(ctx); err != nil || len(names) == 0 {
						t.Fatalf("archived %v, %v", names, err)
					}
				}
				from := start.Add(time.Duration(r.Int64N(int64(end.Sub(start)))))
				to := from.Add(time.Duration(1 + r.Int64N(int64(20*24*time.Hour))))
				if to.After(end) {
					to = end
				}
				all, _, _, err := svc.verifiedHistory(ctx)
				if err != nil {
					t.Fatal(err)
				}
				firstSeen, events := map[string]time.Time{}, 0
				for _, e := range all {
					if !e.Timestamp.Before(from) && e.Timestamp.Before(to) {
						events++
					}
					if id := e.Details["injection_id"]; id != "" && (firstSeen[id].IsZero() || e.Timestamp.Before(firstSeen[id])) {
						firstSeen[id] = e.Timestamp
					}
				}
				var want InjectionCounts
				var wantList []SecretInjectionOutcome
				for id, o := range classifyInjections(all) {
					wantList = append(wantList, o)
					if firstSeen[id].Before(from) || !firstSeen[id].Before(to) {
						continue
					}
					switch o.Status {
					case "completed":
						want.Completed++
					case "failed":
						want.Failed++
					default:
						want.OutcomeUnknown++
					}
				}
				report, _, err := svc.countActivity(ctx, from, to, len(all))
				if err != nil || report.SecretInjections != want || report.EventsInPeriod != events {
					t.Fatalf("%s to %s: %+v, %v: want %+v of %d", from, to, report, err, want, events)
				}
				if round%10 != 0 {
					continue
				}
				slices.SortFunc(wantList, func(a, b SecretInjectionOutcome) int {
					switch {
					case a.StartedAt == nil && b.StartedAt != nil:
						return 1
					case a.StartedAt != nil && b.StartedAt == nil:
						return -1
					case a.StartedAt != nil && !a.StartedAt.Equal(*b.StartedAt):
						return b.StartedAt.Compare(*a.StartedAt)
					}
					return slices.Compare([]byte(b.InjectionID), []byte(a.InjectionID))
				})
				var got []SecretInjectionOutcome
				for before := ""; ; {
					page, err := svc.ReconcileSecretInjections(ctx, 170, before)
					if err != nil {
						t.Fatal(err)
					}
					got = append(got, page.Outcomes...)
					if before = page.NextBefore; !page.HasMore {
						break
					}
				}
				if fmt.Sprintf("%+v", flat(got)) != fmt.Sprintf("%+v", flat(wantList)) {
					t.Fatalf("round %d: %d injections listed, want %d, or not the same", round, len(got), len(wantList))
				}
			}
		})
	}
}

// flat replaces the times, which are pointers, by what they say.
func flat(outcomes []SecretInjectionOutcome) (out []string) {
	for _, o := range outcomes {
		started, finished := "", ""
		if o.StartedAt != nil {
			started = o.StartedAt.UTC().String()
		}
		if o.FinishedAt != nil {
			finished = o.FinishedAt.UTC().String()
		}
		o.StartedAt, o.FinishedAt = nil, nil
		out = append(out, fmt.Sprintf("%+v %s %s", o, started, finished))
	}
	return out
}

func TestInjectionIndex_IDsReadAsWritten(t *testing.T) {
	var x injectionIndex
	id := "0123456789abcdef0123456789abcdef"
	x.add(&domain.Event{ResourceType: "session", Action: secretInjectionDone, Details: map[string]string{"injection_id": id}})
	x.add(&domain.Event{ResourceType: "target", Action: secretInjectionDone, Details: map[string]string{"injection_id": injectionNo(1)}})
	if len(x.places) != 1 || hex.EncodeToString(x.places[0].id[:]) != id {
		t.Fatalf("%+v", x.places)
	}
}
