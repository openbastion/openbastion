package application_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/vault/target-discovery/internal/application"
)

type cluster func(ctx context.Context, namespace string) ([]application.Declaration, error)

func (c cluster) Declarations(ctx context.Context, namespace string) ([]application.Declaration, error) {
	return c(ctx, namespace)
}

type vault struct {
	mu   sync.Mutex
	down bool
	told []string
}

func (v *vault) take(what string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.down {
		return errors.New("HTTP 503")
	}
	v.told = append(v.told, what)
	return nil
}

func (v *vault) Report(_ context.Context, namespace string, declared []application.Declaration) error {
	raw, _ := json.Marshal(declared)
	return v.take(namespace + " " + string(raw))
}

func (v *vault) ReportUnread(_ context.Context, namespace, problem string) error {
	return v.take(namespace + " " + problem)
}

func (v *vault) since() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	slices.Sort(v.told)
	out := strings.Join(v.told, "\n")
	v.told = nil
	return out
}

func logged(t *testing.T) *bytes.Buffer {
	var out bytes.Buffer
	log.SetOutput(&out)
	t.Cleanup(func() { log.SetOutput(log.Default().Writer()) })
	return &out
}

// Rule 7: a namespace that is not read whole is never an empty one, and holds none of the others back.
func TestRound_WhatIsNotReadWholeIsSaidSo_NeverEmpty(t *testing.T) {
	out := logged(t)
	v := &vault{}
	broken := true
	r := &application.Reporter{Vault: v, Namespaces: []string{"billing", "empty", "gone", "huge"}, Cluster: cluster(func(_ context.Context, namespace string) ([]application.Declaration, error) {
		switch {
		case namespace == "empty":
			return []application.Declaration{}, nil
		case namespace == "gone" && broken:
			return nil, errors.New("(403)")
		case namespace == "huge" && broken:
			return nil, fmt.Errorf("list: %w", application.ErrTooMany)
		}
		return []application.Declaration{{Name: "web", Spec: json.RawMessage(`{"a":1}`)}}, nil
	})}
	r.Round(context.Background())
	const web = ` [{"name":"web","spec":{"a":1}}]`
	if got, want := v.since(), "billing"+web+"\nempty []\ngone unreadable\nhuge too_many"; got != want {
		t.Fatalf("the Vault was told:\n%s\nwant:\n%s", got, want)
	}
	if n := strings.Count(out.String(), "\n"); n != 4 {
		t.Fatalf("%d lines:\n%s", n, out)
	}
	out.Reset()
	r.Round(context.Background())
	if v.since() == "" || out.Len() != 0 {
		t.Fatalf("an unchanged round is reported, and not logged again: %s", out)
	}
	broken, v.down = false, true
	r.Round(context.Background())
	if !strings.Contains(out.String(), "the Vault did not take its declarations: HTTP 503") {
		t.Fatal(out)
	}
	v.down = false
	r.Round(context.Background())
	if got := v.since(); !strings.Contains(got, "gone"+web) || !strings.Contains(got, "huge"+web) {
		t.Fatalf("once it is read again: %s", got)
	}
}

func TestRun_ReportsAtOnceThenAgain_AndABlockedNamespaceHoldsNothing(t *testing.T) {
	logged(t)
	v := &vault{}
	many := make([]string, 20)
	for i := range many {
		many[i] = fmt.Sprintf("n%02d", i)
	}
	r := &application.Reporter{Vault: v, Namespaces: many, Cluster: cluster(func(ctx context.Context, namespace string) ([]application.Declaration, error) {
		if namespace == "n00" {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return []application.Declaration{}, nil
	})}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx, 5*time.Millisecond); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		v.mu.Lock()
		n := len(v.told)
		v.mu.Unlock()
		if n == 19 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d namespaces reported while one does not answer, want 19", n)
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("it does not stop")
	}
}
