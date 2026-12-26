package domain

import (
	"context"
	"testing"
	"time"
)

func TestBudgets_BoundASessionUntilItsEnd(t *testing.T) {
	now := time.Now()
	b := NewBudgets(func() time.Time { return now })
	if b.Spend("s1", 1) {
		t.Fatal("a session nobody opened")
	}
	b.Open("s1", now.Add(time.Hour))
	if !b.Spend("s1", MaxSessionStatementBytes) || b.Spend("s1", 1) {
		t.Fatal("bytes")
	}
	b.Open("s1", now.Add(time.Hour)) // another tab of the same session
	if b.Spend("s1", 1) {
		t.Fatal("a tab gave a new budget")
	}
	b.Open("s2", now.Add(time.Minute))
	for i := range MaxSessionStatements {
		if !b.Spend("s2", 1) {
			t.Fatalf("refused at %d", i)
		}
	}
	if b.Spend("s2", 1) {
		t.Fatal("statements")
	}
	now = now.Add(2 * time.Hour)
	b.Open("s3", now.Add(time.Hour))
	if len(b.sessions) != 1 {
		t.Fatalf("%d sessions are kept", len(b.sessions))
	}
}

func TestMemory_WaitsAndGivesBackOnce(t *testing.T) {
	m := NewMemory(10)
	release, err := m.Acquire(context.Background(), 10)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := m.Acquire(ctx, 1); err == nil {
		t.Fatal("more than there is")
	}
	got := make(chan error, 2)
	for range 2 {
		go func() { _, err := m.Acquire(context.Background(), 5); got <- err }()
	}
	release()
	release()
	for range 2 {
		select {
		case err := <-got:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a waiter was forgotten")
		}
	}
	if m.free != 0 {
		t.Fatalf("free = %d", m.free)
	}
}
