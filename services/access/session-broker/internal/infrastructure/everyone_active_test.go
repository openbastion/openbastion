package infrastructure_test

import (
	"context"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// everyoneActive is a user directory where every user is active (ADR-0223): for the tests that are
// about something else. What they may do is the test's Authorization fake's to say.
type everyoneActive struct{}

func (everyoneActive) GetUserAuthorization(context.Context, string) (domain.UserAuthorization, error) {
	return domain.UserAuthorization{Exists: true, Active: true, Roles: []string{"dba"}}, nil
}
