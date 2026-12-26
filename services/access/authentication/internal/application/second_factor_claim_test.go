package application_test

import (
	"testing"

	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

// saysSecondFactor holds a token to what it says of the login it comes from: a condition of access rests
// on it (ADR-0236 §6). A trusted device excuses the gesture, a recovery code stands for a factor that is
// lost, and a provider says nothing of its own: none of them is one.
func saysSecondFactor(t *testing.T, tokens *infrastructure.TokenIssuer, token string, want bool) {
	t.Helper()
	_, _, _, _, got, _, err := tokens.Verify(token)
	if err != nil || got != want {
		t.Fatalf("the token says second factor %v, want %v: %v", got, want, err)
	}
}
