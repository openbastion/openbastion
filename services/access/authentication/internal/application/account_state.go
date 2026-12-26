package application

// What a disabled account may still do: nothing (ADR-0229 §1 and §2). It gets no token, whoever
// vouches for it and whatever step it is at; and a token it already has is checked against the
// account at every request.

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

var (
	// ErrAccountDisabled never reaches a caller: each login turns it into its ordinary refusal, so
	// that an answer does not tell a disabled account from a wrong password.
	ErrAccountDisabled = errors.New("the account is disabled")
	// ErrTokenRevoked: the token is genuine and in time, but its account is gone or disabled, or was
	// disabled since it was issued.
	ErrTokenRevoked = errors.New("the token is no longer valid for its account")
	// ErrTokenCheckUnavailable: the account of the token cannot be read now. Nothing is allowed.
	ErrTokenCheckUnavailable = errors.New("the token cannot be checked now")
)

const reasonAccountDisabled = "account_disabled"

func becauseDisabled(details map[string]string) map[string]string {
	details["reason"] = reasonAccountDisabled
	return details
}

// challengeOfDisabled refuses the challenge of an account that is disabled, and forgets it.
func (s *AuthenticationService) challengeOfDisabled(ctx context.Context, c domain.MFAChallenge) error {
	_ = s.mfa.DeleteChallenge(ctx, c.Hash)
	s.refused(ctx, c.LoginName, becauseDisabled(s.challengeDetails(c)))
	return ErrMFARejected
}

// VerifyToken is what the API Gateway calls on every authenticated request to resolve the caller's
// identity: the Gateway trusts only this, never what a client claims (docs/api/grpc/README.md §2).
//
// The account is read each time (ADR-0229 §2): the roles are those of the token that are still the
// account's. A role taken away stops at once; one gained waits for a new login, since it may require
// a second factor this token did not prove.
//
// secondFactor: one was given at the login of this token (ADR-0236).
func (s *AuthenticationService) VerifyToken(ctx context.Context, token string) (userID, username string, roles []string, secondFactor bool, err error) {
	userID, username, held, epoch, secondFactor, _, err := s.tokens.Verify(token)
	if err != nil {
		return "", "", nil, false, err
	}
	u, err := s.activeUser(ctx, userID)
	if err != nil {
		return "", "", nil, false, fmt.Errorf("%w: %v", ErrTokenCheckUnavailable, err)
	}
	if u == nil || u.TokenEpoch != epoch {
		return "", "", nil, false, ErrTokenRevoked
	}
	roles = []string{}
	for _, r := range held {
		if slices.Contains(u.Roles, r) {
			roles = append(roles, r)
		}
	}
	return userID, username, roles, secondFactor, nil
}
