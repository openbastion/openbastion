package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

const (
	MFAActionChallengeTTL = 2 * time.Minute
	MFAActionGrantTTL     = 30 * time.Second
	MFAActionMaxAttempts  = 5
)

var (
	ErrMFAActionRejected     = errors.New("the action's second factor was refused")
	ErrMFAActionNotEnrolled  = errors.New("the account has no eligible second factor")
	ErrMFAActionStoreMissing = errors.New("MFA action storage is not configured")
)

// MFAActionChallenge is safe to return to the Session Broker: it contains no
// credential, only the opaque challenge and the accepted factor names.
type MFAActionChallenge struct {
	Challenge string
	ExpiresIn time.Duration
	Factors   []string
	WebAuthn  []byte
}

// MFAActionGrant is the opaque one-time proof returned only to the Session Broker.
// It is bound in storage to one user/session/account/protocol/action tuple.
type MFAActionGrant struct {
	Grant     string
	ExpiresIn time.Duration
}

// WithMFAAction enables step-up ceremonies for privileged-session actions.
func (s *AuthenticationService) WithMFAAction(repo domain.MFAActionRepository) *AuthenticationService {
	s.mfaActions = repo
	return s
}

// StartMFAActionStepUp begins a fresh second-factor ceremony for exactly one action.
// The actor identity is supplied by the authenticated Session Broker over mTLS;
// it is never accepted from a public user route.
func (s *AuthenticationService) StartMFAActionStepUp(ctx context.Context, binding domain.MFAActionGrantBinding) (MFAActionChallenge, error) {
	if s.mfa == nil || s.sealer == nil || s.mfaActions == nil {
		return MFAActionChallenge{}, ErrMFAActionStoreMissing
	}
	if err := binding.Validate(); err != nil {
		return MFAActionChallenge{}, ErrMFAActionRejected
	}
	u, err := s.activeUser(ctx, binding.UserID)
	if err != nil || u == nil {
		return MFAActionChallenge{}, ErrMFAActionRejected
	}

	sealed, _, err := s.mfa.TOTP(ctx, u.ID)
	if err != nil {
		return MFAActionChallenge{}, err
	}
	var keys []domain.WebAuthnCredential
	if s.webauthn != nil {
		keys, err = s.mfa.WebAuthnCredentials(ctx, u.ID)
		if err != nil {
			return MFAActionChallenge{}, err
		}
	}

	factors := make([]string, 0, 2)
	strict := s.strict(u.Roles)
	if !strict && len(sealed) > 0 {
		factors = append(factors, FactorTOTP)
	}
	if s.webauthn != nil && len(keys) > 0 {
		factors = append(factors, FactorWebAuthn)
	}
	if len(factors) == 0 {
		return MFAActionChallenge{}, ErrMFAActionNotEnrolled
	}

	var options []byte
	var webAuthnSession []byte
	if containsFactor(factors, FactorWebAuthn) {
		wu := WebAuthnUser{Handle: []byte(u.ID), Name: u.Username, Display: u.DisplayName, Keys: keys}
		options, webAuthnSession, err = s.webauthn.BeginLogin(wu)
		if err != nil {
			return MFAActionChallenge{}, err
		}
	}
	rawChallenge := make([]byte, 32)
	if _, err := rand.Read(rawChallenge); err != nil {
		return MFAActionChallenge{}, err
	}
	challenge := base64.RawURLEncoding.EncodeToString(rawChallenge)
	hash := sha256.Sum256(rawChallenge)
	for i := range rawChallenge {
		rawChallenge[i] = 0
	}

	now := s.clock()
	stored := domain.MFAActionChallenge{
		Hash: hash[:], Binding: binding, Factors: factors,
		WebAuthnSession: webAuthnSession, ExpiresAt: now.Add(MFAActionChallengeTTL),
	}
	if err := s.mfaActions.SaveActionChallenge(ctx, stored); err != nil {
		return MFAActionChallenge{}, err
	}
	if err := s.recordMFAAction(ctx, ActionMFAActionChallengeIssued, binding, ""); err != nil {
		_, _ = s.mfaActions.ConsumeActionChallenge(ctx, hash[:], s.clock())
		return MFAActionChallenge{}, err
	}
	return MFAActionChallenge{Challenge: challenge, ExpiresIn: MFAActionChallengeTTL,
		Factors: append([]string(nil), factors...), WebAuthn: options}, nil
}

// VerifyMFAActionStepUp consumes a challenge and issues a short-lived, one-time grant.
// No login token is issued by this path.
func (s *AuthenticationService) VerifyMFAActionStepUp(ctx context.Context, challenge string, expected domain.MFAActionGrantBinding, factor, totpCode string, webAuthnResponse []byte) (MFAActionGrant, error) {
	if err := s.proveMFAAction(ctx, challenge, expected, factor, totpCode, webAuthnResponse); err != nil {
		return MFAActionGrant{}, err
	}
	rawGrant := make([]byte, 32)
	if _, err := rand.Read(rawGrant); err != nil {
		return MFAActionGrant{}, err
	}
	grant := base64.RawURLEncoding.EncodeToString(rawGrant)
	grantHash := sha256.Sum256(rawGrant)
	for i := range rawGrant {
		rawGrant[i] = 0
	}
	if err := s.mfaActions.SaveActionGrant(ctx, domain.MFAActionGrant{
		Hash: grantHash[:], UserID: expected.UserID, SessionID: expected.SessionID,
		AccountID: expected.AccountID, Protocol: expected.Protocol, Action: expected.Action,
		ExpiresAt: s.clock().Add(MFAActionGrantTTL),
	}); err != nil {
		return MFAActionGrant{}, err
	}
	if err := s.recordMFAAction(ctx, ActionMFAActionVerified, expected, factor); err != nil {
		// The grant exists, but no authorization is returned if its audit cannot be
		// committed. Burn it so a later retry cannot turn an audit outage into access.
		_, _ = s.mfaActions.ConsumeActionGrant(ctx, grantHash[:], expected, s.clock())
		return MFAActionGrant{}, err
	}
	return MFAActionGrant{Grant: grant, ExpiresIn: MFAActionGrantTTL}, nil
}

// proveMFAAction consumes a challenge of exactly expected with a right factor, once.
func (s *AuthenticationService) proveMFAAction(ctx context.Context, challenge string, expected domain.MFAActionGrantBinding, factor, totpCode string, webAuthnResponse []byte) error {
	if s.mfa == nil || s.sealer == nil || s.mfaActions == nil {
		return ErrMFAActionStoreMissing
	}
	raw, err := base64.RawURLEncoding.DecodeString(challenge)
	if err != nil || len(raw) != 32 {
		return ErrMFAActionRejected
	}
	hash := sha256.Sum256(raw)
	for i := range raw {
		raw[i] = 0
	}
	if expected.Validate() != nil {
		return ErrMFAActionRejected
	}
	c, err := s.mfaActions.GetActionChallenge(ctx, hash[:])
	if errors.Is(err, domain.ErrChallengeNotFound) {
		return ErrMFAActionRejected
	}
	if err != nil {
		return err
	}
	if c.Validate() != nil {
		return ErrMFAActionRejected
	}
	if c.Binding != expected {
		return ErrMFAActionRejected
	}
	now := s.clock()
	if !now.Before(c.ExpiresAt) {
		_, _ = s.mfaActions.ConsumeActionChallenge(ctx, hash[:], now)
		return ErrMFAActionRejected
	}
	if !containsFactor(c.Factors, factor) {
		return s.failMFAAction(ctx, c)
	}

	var verifiedKey *domain.WebAuthnCredential
	switch factor {
	case FactorTOTP:
		sealed, last, err := s.mfa.TOTP(ctx, c.Binding.UserID)
		if err != nil {
			return err
		}
		if len(sealed) == 0 {
			return s.failMFAAction(ctx, c)
		}
		secret, err := s.sealer.Open(c.Binding.UserID, sealed)
		if err != nil {
			return fmt.Errorf("open TOTP secret: %w", err)
		}
		step, ok := matchTOTP(secret, totpCode, now, last)
		for i := range secret {
			secret[i] = 0
		}
		if !ok {
			return s.failMFAAction(ctx, c)
		}
		// Reserve the challenge before advancing the account-wide TOTP step. A
		// concurrent replay on another challenge still loses the step CAS.
		consumed, err := s.mfaActions.ConsumeActionChallenge(ctx, hash[:], now)
		if err != nil {
			return err
		}
		if !consumed {
			return ErrMFAActionRejected
		}
		advanced, err := s.mfa.AdvanceTOTPStep(ctx, c.Binding.UserID, step)
		if err != nil {
			return err
		}
		if !advanced {
			return ErrMFAActionRejected
		}
	case FactorWebAuthn:
		if s.webauthn == nil || len(c.WebAuthnSession) == 0 {
			return s.failMFAAction(ctx, c)
		}
		wu, _, err := s.webauthnUser(ctx, c.Binding.UserID)
		if err != nil {
			return err
		}
		key, cloned, err := s.webauthn.FinishLogin(wu, c.WebAuthnSession, webAuthnResponse)
		if err != nil || cloned {
			return s.failMFAAction(ctx, c)
		}
		verifiedKey = &key
	default:
		return s.failMFAAction(ctx, c)
	}

	if factor == FactorWebAuthn {
		consumed, err := s.mfaActions.ConsumeActionChallenge(ctx, hash[:], now)
		if err != nil {
			return err
		}
		if !consumed {
			return ErrMFAActionRejected
		}
		verifiedKey.LastUsedAt = now
		if err := s.mfa.UpdateWebAuthnCredential(ctx, c.Binding.UserID, *verifiedKey); err != nil {
			return err
		}
	}
	return nil
}

func (s *AuthenticationService) failMFAAction(ctx context.Context, c domain.MFAActionChallenge) error {
	_, err := s.mfaActions.FailActionChallenge(ctx, c.Hash, MFAActionMaxAttempts)
	if err != nil {
		return err
	}
	if s.audit != nil {
		resourceType, resourceID, details := auditedMFAAction(c.Binding)
		if err := s.emit(ctx, c.Binding.UserID, ActionMFAActionRefused, resourceType, resourceID, details, false); err != nil {
			log.Printf("authentication: refused MFA action could not be audited: %v", err)
		}
	}
	return ErrMFAActionRejected
}

// recordMFAAction writes a step of the ceremony of b, before its result is given out.
func (s *AuthenticationService) recordMFAAction(ctx context.Context, action string, b domain.MFAActionGrantBinding, factor string) error {
	resourceType, resourceID, details := auditedMFAAction(b)
	if factor != "" {
		details["factor"] = factor
	}
	return s.recordWith(ctx, b.UserID, action, resourceType, resourceID, details)
}

// auditedMFAAction names what b is on: a session, an account (ADR-0229 §9) or a policy (ADR-0231).
func auditedMFAAction(b domain.MFAActionGrantBinding) (resourceType, resourceID string, details map[string]string) {
	if b.OnAccount() {
		return "account", b.Target, map[string]string{"action": b.Action}
	}
	if b.Action == domain.ActionPolicyWithdraw {
		return "policy", b.Target, map[string]string{"action": b.Action}
	}
	return "session", b.SessionID, map[string]string{"account_id": b.AccountID, "protocol": b.Protocol, "action": b.Action}
}

func containsFactor(factors []string, factor string) bool {
	for _, candidate := range factors {
		if candidate == factor {
			return true
		}
	}
	return false
}
