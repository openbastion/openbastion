package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"math/big"
	"strings"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

const (
	LoginApprovalTTL         = 2 * time.Minute
	MaxLoginApprovalRequests = 3
)

var ErrLoginApprovalRejected = errors.New("login approval was refused")

type LoginApprovalStarted struct {
	Number    string
	ExpiresIn time.Duration
}
type LoginApprovalPoll struct {
	Pending   bool
	Token     string
	ExpiresIn time.Duration
}

func (s *AuthenticationService) WithLoginApprovals(repo domain.LoginApprovalRepository, enabled bool) *AuthenticationService {
	s.loginApprovals, s.pushApprovalEnabled = repo, enabled && repo != nil
	return s
}

func (s *AuthenticationService) StartLoginApproval(ctx context.Context, challenge, app, sourceAddress string) (LoginApprovalStarted, error) {
	if !s.pushApprovalEnabled || s.mfa == nil {
		return LoginApprovalStarted{}, ErrMFAOff
	}
	if app != "admin" && app != "user" && app != "unknown" {
		return LoginApprovalStarted{}, ErrMFARejected
	}
	if len(sourceAddress) > 128 || strings.ContainsAny(sourceAddress, "\r\n\x00") {
		return LoginApprovalStarted{}, ErrMFARejected
	}
	c, err := s.liveChallenge(ctx, challenge, domain.MFAVerify)
	if err != nil {
		return LoginApprovalStarted{}, err
	}
	if s.strict(c.Roles) {
		return LoginApprovalStarted{}, ErrMFARejected
	}
	n, err := rand.Int(rand.Reader, big.NewInt(100))
	if err != nil {
		return LoginApprovalStarted{}, err
	}
	number := fmtTwoDigits(int(n.Int64()))
	idBytes := make([]byte, 18)
	if _, err := rand.Read(idBytes); err != nil {
		return LoginApprovalStarted{}, err
	}
	id := "la_" + base64.RawURLEncoding.EncodeToString(idBytes)
	now := s.clock()
	expires := now.Add(LoginApprovalTTL)
	h := sha256.Sum256([]byte(number))
	a := domain.LoginApproval{ID: id, UserID: c.UserID, ChallengeHash: c.Hash, NumberHash: h[:], Application: app, SourceAddress: sourceAddress, RequestedAt: now, ExpiresAt: expires}
	if err := s.recordWith(ctx, c.UserID, "auth.push_requested", "login", id, map[string]string{"application": app, "source_address": sourceAddress, "expires_at": expires.Format(time.RFC3339)}); err != nil {
		return LoginApprovalStarted{}, err
	}
	if err := s.loginApprovals.CreateLoginApproval(ctx, a, MaxLoginApprovalRequests); err != nil {
		return LoginApprovalStarted{}, err
	}
	return LoginApprovalStarted{Number: number, ExpiresIn: LoginApprovalTTL}, nil
}

func fmtTwoDigits(n int) string {
	if n < 10 {
		return "0" + string(rune('0'+n))
	}
	return string([]byte{byte('0' + n/10), byte('0' + n%10)})
}

func (s *AuthenticationService) PollLoginApproval(ctx context.Context, challenge string) (LoginApprovalPoll, error) {
	if !s.pushApprovalEnabled || s.mfa == nil {
		return LoginApprovalPoll{}, ErrMFAOff
	}
	if challenge == "" || len(challenge) > 128 {
		return LoginApprovalPoll{}, ErrMFARejected
	}
	hash := digest(challenge)
	a, err := s.loginApprovals.PollLoginApproval(ctx, hash, s.clock())
	if errors.Is(err, domain.ErrLoginApprovalGone) {
		return LoginApprovalPoll{}, ErrMFARejected
	}
	if errors.Is(err, domain.ErrLoginApprovalPoll) {
		return LoginApprovalPoll{}, domain.ErrLoginApprovalPoll
	}
	if err != nil {
		return LoginApprovalPoll{}, err
	}
	if a.Status == "denied" {
		return LoginApprovalPoll{}, ErrLoginApprovalRejected
	}
	if a.Status != "approved" {
		return LoginApprovalPoll{Pending: true}, nil
	}
	approved, err := s.loginApprovals.TakeApprovedLoginApproval(ctx, hash, s.clock())
	if err != nil {
		return LoginApprovalPoll{}, ErrMFARejected
	}
	c, err := s.liveChallenge(ctx, challenge, domain.MFAVerify)
	if err != nil || s.strict(c.Roles) {
		return LoginApprovalPoll{}, ErrMFARejected
	}
	token, ttl, err := s.finishWith(ctx, c, ActionLogin, true, map[string]string{"second_factor": "push", "approved_by": approved.ApprovedBy})
	if err != nil {
		return LoginApprovalPoll{}, err
	}
	return LoginApprovalPoll{Token: token, ExpiresIn: ttl}, nil
}

func (s *AuthenticationService) PendingLoginApproval(ctx context.Context, userID string) (domain.LoginApproval, bool, error) {
	if !s.pushApprovalEnabled {
		return domain.LoginApproval{}, false, ErrMFAOff
	}
	return s.loginApprovals.PendingLoginApproval(ctx, userID, s.clock())
}

func (s *AuthenticationService) DecideLoginApproval(ctx context.Context, userID, id, decision, number string) error {
	if !s.pushApprovalEnabled {
		return ErrMFAOff
	}
	if decision != "approve" && decision != "deny" {
		return ErrMFARejected
	}
	if !strings.HasPrefix(id, "la_") || len(id) < 12 || len(id) > 64 {
		return domain.ErrLoginApprovalGone
	}
	claim := make([]byte, 16)
	if _, err := rand.Read(claim); err != nil {
		return err
	}
	a, err := s.loginApprovals.ClaimLoginApprovalDecision(ctx, userID, id, claim, s.clock())
	if err != nil {
		return domain.ErrLoginApprovalGone
	}
	if decision == "approve" {
		h := sha256.Sum256([]byte(number))
		if len(number) != 2 || subtle.ConstantTimeCompare(h[:], a.NumberHash) != 1 {
			decision = "deny"
		}
	}
	action := "auth.push_denied"
	if decision == "approve" {
		action = "auth.push_approved"
	}
	if err := s.recordWith(ctx, userID, action, "login", id, map[string]string{"application": a.Application}); err != nil {
		_ = s.loginApprovals.ReleaseLoginApprovalDecision(ctx, id, claim)
		return err
	}
	status := "denied"
	if decision == "approve" {
		status = "approved"
	}
	return s.loginApprovals.CompleteLoginApprovalDecision(ctx, id, claim, status, userID)
}
