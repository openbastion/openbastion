// Package accesschange tells the Session Broker that a right may be gone (ADR-0223 §4): a line in
// the transaction of the change, then a call, repeated until it is accepted.
//
// It carries no decision. The Broker asks its own questions again, sooner than its sweep would; an
// event that is lost, late or false changes when it asks, never what it is answered. That is also
// why nothing here can fail a change that is committed, and why an event is dropped once every open
// session has been asked about since.
package accesschange

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// The kinds of change, one per emitter: the Broker refuses a kind from any other certificate.
const (
	Policy  = "policy"  // Authorization: subject is the policy
	User    = "user"    // Authentication: subject is the user
	Account = "account" // Password Vault: subject is the privileged account
)

// Path is the Broker's route.
const Path = "/internal/v1/reevaluate-sessions"

const (
	// MaxAge is how long an event is offered. It is the longest interval of the Broker's sweep
	// (SESSION_REEVALUATION_SECONDS): past it, the sweep has asked about every session since.
	MaxAge = time.Hour

	pollEvery   = time.Second
	retryAfter  = 5 * time.Second
	callTimeout = 5 * time.Second
	batch       = 32
)

// Request is the body of the call.
type Request struct {
	Kind         string `json:"kind"`
	Subject      string `json:"subject"`
	CauseEventID string `json:"causeEventId"`
}

// Outbox is the table of one service, which its own migrations create:
// id, subject, created_at, next_attempt_at.
type Outbox struct{ table, kind string }

var tableRE = regexp.MustCompile(`^[a-z_]{1,63}$`)

// NewOutbox names the table and the kind of a service: constants of its code. A name that is not a
// plain identifier is a mistake in that code.
func NewOutbox(table, kind string) Outbox {
	if !tableRE.MatchString(table) {
		panic("accesschange: not a table name: " + table)
	}
	return Outbox{table: table, kind: kind}
}

// Add writes the event of a change to subject in the transaction of that change.
func (o Outbox) Add(ctx context.Context, tx *sql.Tx, subject string) error {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO `+o.table+` (id, subject) VALUES ($1, $2)`, "chg_"+hex.EncodeToString(raw), subject)
	return err
}

type event struct{ id, subject string }

// Deliver offers the events that are due to the Broker at baseURL. It stops at the first that is not
// accepted: the others would not be either. The replicas share the rows; two that offer the same
// event are one request for the Broker. told is how many it accepted.
func (o Outbox) Deliver(ctx context.Context, db *sql.DB, client *http.Client, baseURL string) (told int, err error) {
	res, err := db.ExecContext(ctx, `DELETE FROM `+o.table+` WHERE created_at < now() - make_interval(secs => $1)`, MaxAge.Seconds())
	if err != nil {
		return told, err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		log.Printf("accesschange: %d %s change(s) could not be told to the Session Broker for %s and are dropped: its sweep has asked since", n, o.kind, MaxAge)
	}
	for {
		due, err := o.claim(ctx, db)
		if err != nil {
			return told, err
		}
		for _, e := range due {
			if err := o.post(ctx, client, baseURL, e); err != nil {
				return told, err
			}
			if _, err := db.ExecContext(ctx, `DELETE FROM `+o.table+` WHERE id = $1`, e.id); err != nil {
				return told, err
			}
			told++
			log.Printf("accesschange: the Session Broker was told of %s %q (%s)", o.kind, e.subject, e.id)
		}
		if len(due) < batch {
			return told, nil
		}
	}
}

func (o Outbox) claim(ctx context.Context, db *sql.DB) ([]event, error) {
	rows, err := db.QueryContext(ctx, `
		UPDATE `+o.table+` SET next_attempt_at = now() + make_interval(secs => $1)
		WHERE id IN (
			SELECT id FROM `+o.table+` WHERE next_attempt_at <= now()
			ORDER BY created_at, id LIMIT $2 FOR UPDATE SKIP LOCKED)
		RETURNING id, subject`, retryAfter.Seconds(), batch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []event
	for rows.Next() {
		var e event
		if err := rows.Scan(&e.id, &e.subject); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (o Outbox) post(ctx context.Context, client *http.Client, baseURL string, e event) error {
	body, err := json.Marshal(Request{Kind: o.kind, Subject: e.subject, CauseEventID: e.id})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+Path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode != http.StatusAccepted {
		return fmt.Errorf("the Session Broker answered %d", resp.StatusCode)
	}
	return nil
}

// Run delivers until ctx is done. A failure is logged once per episode.
func (o Outbox) Run(ctx context.Context, db *sql.DB, client *http.Client, baseURL string) {
	ticker := time.NewTicker(pollEvery)
	defer ticker.Stop()
	failing := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		told, err := o.Deliver(ctx, db, client, baseURL)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil && !failing:
			log.Printf("accesschange: the Session Broker cannot be told of %s changes, it is tried again (logged once until it works again; its sweep does not need them): %v", o.kind, err)
		case err == nil && failing && told > 0:
			log.Printf("accesschange: the Session Broker is told of %s changes again", o.kind)
		case err == nil && failing:
			continue // nothing was due: that is not a success
		}
		failing = err != nil
	}
}
