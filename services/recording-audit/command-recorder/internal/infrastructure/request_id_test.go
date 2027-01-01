package infrastructure_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/command-recorder/internal/domain"
)

const (
	requestA = "00112233445566778899aabbccddeeff"
	requestB = "ffeeddccbbaa99887766554433221100"
)

func line(sessionID, command string) domain.CommandEntry {
	return domain.CommandEntry{SessionID: sessionID, Timestamp: time.Date(2026, 12, 31, 10, 0, 0, 1000, time.UTC), Command: command}
}

// rows counts what the store holds of a session: its entries, and its checkpoints.
func rows(t *testing.T, db *sql.DB, sessionID string) (entries, checkpoints int) {
	t.Helper()
	if err := db.QueryRow(`SELECT (SELECT count(*) FROM session_command_entries WHERE session_id = $1),
		(SELECT count(*) FROM recording_checkpoint_outbox WHERE session_id = $1)`, sessionID).Scan(&entries, &checkpoints); err != nil {
		t.Fatal(err)
	}
	return entries, checkpoints
}

// ADR-0245: sent three times, the first two unconfirmed, a command is one entry, one rank, one checkpoint.
func TestPostgresStore_ABatchSentAgainIsWrittenOnce(t *testing.T) {
	db := testDB(t)
	store, ctx, id := testPostgresStore(t, db, kekHexA), context.Background(), uniqueID("again")
	batch := []domain.CommandEntry{line(id, "id"), line(id, "ls")}
	var first domain.IntegrityCheckpoint
	for i := range 3 {
		got, err := store.AppendBatchWithCheckpoints(ctx, requestA, batch)
		if err != nil || len(got) != 1 {
			t.Fatalf("sending %d: %v, %v", i, got, err)
		}
		if i == 0 {
			first = got[0]
		}
		if got[0].OperationID != first.OperationID || got[0].LastSequence != 2 || !bytes.Equal(got[0].HeadMAC, first.HeadMAC) {
			t.Fatalf("sending %d: checkpoint %+v, first %+v", i, got[0], first)
		}
		if err := store.RetryCheckpoint(ctx, got[0].OperationID, errors.New("audit away")); err != nil {
			t.Fatal(err)
		}
	}
	// A later command moves the head: what is sent again keeps the rank it had.
	if _, err := store.AppendBatchWithCheckpoints(ctx, requestB, []domain.CommandEntry{line(id, "pwd")}); err != nil {
		t.Fatal(err)
	}
	if got, err := store.AppendBatchWithCheckpoints(ctx, requestA, batch); err != nil || got[0].LastSequence != 2 {
		t.Fatalf("after a later command: %v, %v", got, err)
	}
	if entries, checkpoints := rows(t, db, id); entries != 3 || checkpoints != 2 {
		t.Fatalf("%d entries and %d checkpoints, want 3 and 2", entries, checkpoints)
	}
	if got, total, _, err := store.ListBySessionWithIntegrity(ctx, id, 1, 10); err != nil || total != 3 || !same(cmds(got), []string{"id", "ls", "pwd"}) {
		t.Fatalf("the chain: %v, %d, %v", cmds(got), total, err)
	}
}

// Two recorders on one database, the same batch at the same time.
func TestPostgresStore_ABatchSentToTwoRecordersIsWrittenOnce(t *testing.T) {
	db, other := testDB(t), testDB(t)
	stores := []interface {
		AppendBatchWithCheckpoints(context.Context, string, []domain.CommandEntry) ([]domain.IntegrityCheckpoint, error)
	}{testPostgresStore(t, db, kekHexA), testPostgresStore(t, other, kekHexA)}
	id := uniqueID("two-recorders")
	const senders = 16
	operations, errs := make([]string, senders), make([]error, senders)
	var wg sync.WaitGroup
	for i := range senders {
		wg.Go(func() {
			got, err := stores[i%2].AppendBatchWithCheckpoints(context.Background(), requestA, []domain.CommandEntry{line(id, "id")})
			if errs[i] = err; err == nil {
				operations[i] = got[0].OperationID
			}
		})
	}
	wg.Wait()
	for i := range senders {
		if errs[i] != nil || operations[i] != operations[0] {
			t.Fatalf("sender %d: operation %q (first %q), %v", i, operations[i], operations[0], errs[i])
		}
	}
	if entries, checkpoints := rows(t, db, id); entries != 1 || checkpoints != 1 {
		t.Fatalf("%d entries and %d checkpoints, want one of each", entries, checkpoints)
	}
}

func TestPostgresStore_ARequestIDStandsForOneContentOfOneSession(t *testing.T) {
	db := testDB(t)
	store, ctx, id := testPostgresStore(t, db, kekHexA), context.Background(), uniqueID("reused")
	add := func(request string, entries ...domain.CommandEntry) error {
		_, err := store.AppendBatchWithCheckpoints(ctx, request, entries)
		return err
	}
	if err := add(requestA, line(id, "id")); err != nil {
		t.Fatal(err)
	}
	later := line(id, "id")
	later.Timestamp = later.Timestamp.Add(time.Microsecond)
	statement := line(id, "id")
	statement.Kind, statement.Statement = domain.KindStatement, 1
	for name, entries := range map[string][]domain.CommandEntry{
		"another command": {line(id, "rm -rf /")}, "another time": {later}, "another kind": {statement},
		"one line more": {line(id, "id"), line(id, "id")},
	} {
		if err := add(requestA, entries...); !errors.Is(err, domain.ErrRequestReused) {
			t.Errorf("%s under the same request id: %v", name, err)
		}
	}
	if entries, checkpoints := rows(t, db, id); entries != 1 || checkpoints != 1 {
		t.Fatalf("a refused batch left %d entries and %d checkpoints", entries, checkpoints)
	}
	// The same words of another session are its own; so are two identical commands under two ids, or none.
	other := uniqueID("reused-other")
	for _, request := range []string{requestA, requestB, "", ""} {
		if err := add(request, line(other, "id")); err != nil {
			t.Fatal(err)
		}
	}
	if entries, _ := rows(t, db, other); entries != 4 {
		t.Fatalf("%d entries, want 4", entries)
	}
	// The table alone tells nothing of the command, not even that two sessions ran the same.
	digests := map[string]bool{}
	for _, session := range []string{id, other} {
		var digest []byte
		if err := db.QueryRow(`SELECT request_digest FROM recording_checkpoint_outbox WHERE session_id = $1 AND request_id = $2`, session, requestA).Scan(&digest); err != nil {
			t.Fatal(err)
		}
		plain := sha256.Sum256([]byte("id"))
		if bytes.Equal(digest, plain[:]) || digests[string(digest)] {
			t.Error("the digest of a command can be guessed")
		}
		digests[string(digest)] = true
	}
}

// The table itself refuses a second row for a request, and a request without its digest.
func TestPostgresStore_TheSchemaHoldsOneRowPerRequest(t *testing.T) {
	db := testDB(t)
	store, id := testPostgresStore(t, db, kekHexA), uniqueID("schema")
	if _, err := store.AppendBatchWithCheckpoints(context.Background(), requestA, []domain.CommandEntry{line(id, "id")}); err != nil {
		t.Fatal(err)
	}
	insert := func(request, digest any) error {
		_, err := db.Exec(`INSERT INTO recording_checkpoint_outbox (operation_id, session_id, last_sequence, head_mac, status, request_id, request_digest)
			VALUES ($1, $2, 1, $3, 'pending', $4, $5)`, uniqueID("op"), id, make([]byte, 32), request, digest)
		return err
	}
	if err := insert(requestA, make([]byte, 32)); err == nil || !strings.Contains(err.Error(), "recording_checkpoint_outbox_request_idx") {
		t.Errorf("a second row for one request: %v", err)
	}
	if insert(requestB, nil) == nil || insert(nil, make([]byte, 32)) == nil || insert(requestB, make([]byte, 31)) == nil {
		t.Error("a request without its digest is accepted")
	}
}
