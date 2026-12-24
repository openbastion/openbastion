package main

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/services/access/authorization/internal/application"
	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
	"github.com/openbastion/openbastion/services/access/authorization/internal/infrastructure"
)

// ADR-0191: an allow on "*" written before the rule loses break-glass on upgrade; startup names
// it, and names nothing else.
func TestStartup_NamesEachStoredAllowThatGrantsNoBreakGlass(t *testing.T) {
	store := infrastructure.NewInMemoryStore()
	for _, p := range []domain.Policy{
		{ID: "p1", Name: "ops-everything", Role: "ops", ResourcePattern: "*", ActionPattern: "*", Effect: domain.EffectAllow},
		{ID: "p2", Name: "oncall-breakglass", Role: "oncall", ResourcePattern: "breakglass:*", ActionPattern: "session:breakglass", Effect: domain.EffectAllow},
		{ID: "p3", Name: "deny-all", Role: "intern", ResourcePattern: "*", ActionPattern: "*", Effect: domain.EffectDeny},
	} {
		p := p
		if err := store.Create(context.Background(), &p, func() error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	var lines []string
	warnInertBreakGlassAllows(context.Background(), application.NewAuthorizationService(store, nil), func(f string, a ...any) {
		lines = append(lines, fmt.Sprintf(f, a...))
	})
	if len(lines) != 1 || !strings.Contains(lines[0], `"ops-everything"`) || !strings.Contains(lines[0], "id p1") || !strings.Contains(lines[0], "ADR-0191") {
		t.Fatalf("startup said %q, want one line naming ops-everything", lines)
	}
}
