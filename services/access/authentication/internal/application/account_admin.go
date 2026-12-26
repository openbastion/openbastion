package application

// The administration of the accounts through the public API (ADR-0229 §3 to §10). The Gateway says
// who acts, from their token, and has checked their rights: on the gesture, and on every role it
// gives or takes, against the account at the revision it sends. Here: nobody acts on their own
// account, the account is still at that revision, and what gives an access is proved again with a
// second factor, bound to the account and to the whole request.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

const (
	// ActivationCodeTTL is how long the holder has to use their code, as an enrollment code (ADR-0062).
	ActivationCodeTTL = 24 * time.Hour
	// MinPasswordLength (characters) and MaxPasswordBytes bound the password a holder chooses.
	MinPasswordLength = 12
	MaxPasswordBytes  = 256

	AccountsPerPage     = 50
	MaxAccountsPage     = 100_000
	MaxAccountSearch    = 128
	maxDisplayNameBytes = 256
	// MaxAccountRoles is the longest list the public API gives an account.
	MaxAccountRoles = 32

	ActionUserActivationCodeIssued = "auth.user_activation_code_issued"
	ActionUserActivated            = "auth.user_activated"

	// accountProofSource is the lockout namespace of the proofs (ADR-0181), as recoveryProofSource.
	accountProofSource = "account-proof"
)

var (
	// ErrOwnAccount: nobody acts on their own account.
	ErrOwnAccount = errors.New("nobody changes their own account")
	// ErrNoSecondFactor: the installation has none, and this gesture needs one: the CLI does it.
	ErrNoSecondFactor = errors.New("this gesture needs a second factor, and the installation has none")
	// ErrNotLocal: only a local account has a password here.
	ErrNotLocal = errors.New("the password of this account is not kept here")
	// ErrCodeForDisabled: the code would only be refused.
	ErrCodeForDisabled = errors.New("the account is disabled: enable it first")
	// ErrActivationRefused: whatever is wrong with a code, its account or its name.
	ErrActivationRefused = errors.New("the activation was refused")
	ErrInvalidPassword   = fmt.Errorf("a password is at least %d characters and at most %d bytes, without control characters, and is not the username",
		MinPasswordLength, MaxPasswordBytes)
	ErrInvalidSearch = errors.New("invalid account search")
	ErrUsernameTaken = domain.ErrUsernameTaken
)

// ProofRequiredError: nothing was done; the same request does it with an answer to Challenge.
type ProofRequiredError struct{ Challenge MFAActionChallenge }

func (e *ProofRequiredError) Error() string { return "this gesture needs a second factor" }

// ActionProof answers a ProofRequiredError: a TOTP code, or the browser's WebAuthn assertion.
type ActionProof struct {
	Challenge string
	Factor    string
	Code      string
	WebAuthn  []byte
}

// AccountChange is what every gesture on an account carries.
type AccountChange struct {
	Actor    string // the user of the token
	UserID   string
	Revision string // of the account, as the actor read it
	Reason   string
	Proof    *ActionProof
}

// NewAccount is the account to create. Its holder chooses the password.
type NewAccount struct {
	Actor       string
	Username    string
	DisplayName string
	Roles       []string
	Reason      string
	Proof       *ActionProof
}

// ActivationCode is shown once.
type ActivationCode struct {
	Code      string
	ExpiresAt time.Time
}

// SearchAccounts gives one page of AccountsPerPage accounts, from 1.
func (s *AuthenticationService) SearchAccounts(ctx context.Context, text, state string, page int) ([]domain.Account, int, error) {
	if page < 1 || page > MaxAccountsPage || len(text) > MaxAccountSearch || !printable(text) ||
		!slices.Contains([]string{"", domain.AccountActive, domain.AccountPending, domain.AccountDisabled}, state) {
		return nil, 0, ErrInvalidSearch
	}
	return s.accounts.SearchAccounts(ctx, domain.AccountSearch{Text: text, State: state, Offset: (page - 1) * AccountsPerPage, Limit: AccountsPerPage})
}

// Account is the account id, or ErrUnknownAccount.
func (s *AuthenticationService) Account(ctx context.Context, id string) (domain.Account, error) {
	u, err := s.accountByID(ctx, id)
	if err != nil {
		return domain.Account{}, err
	}
	return domain.AccountOf(u), nil
}

// CreateAccount makes a local account without a password, and the code its holder chooses one with.
func (s *AuthenticationService) CreateAccount(ctx context.Context, n NewAccount) (domain.Account, ActivationCode, error) {
	refuse := func(err error) (domain.Account, ActivationCode, error) {
		return domain.Account{}, ActivationCode{}, err
	}
	reason, err := adminReason(n.Reason)
	if err != nil {
		return refuse(err)
	}
	display := strings.TrimSpace(n.DisplayName)
	if !directoryUsername(n.Username) || strings.TrimSpace(n.Username) != n.Username {
		return refuse(fmt.Errorf("%w: a username is 1 to %d bytes, without control characters nor spaces at its ends", ErrInvalidUserChange, MaxDirectoryUsername))
	}
	if display == "" || len(display) > maxDisplayNameBytes || !printable(display) {
		return refuse(fmt.Errorf("%w: a display name is 1 to %d bytes, without control characters", ErrInvalidUserChange, maxDisplayNameBytes))
	}
	roles, err := accountRoles(n.Roles)
	if err != nil {
		return refuse(err)
	}
	details := map[string]string{"identity_source": domain.SourceLocal, "reason": reason}
	if err := roleDetails(details, "roles", roles); err != nil {
		return refuse(err)
	}
	if _, err := s.users.GetByUsername(ctx, n.Username); err == nil {
		return refuse(ErrUsernameTaken)
	} else if !errors.Is(err, domain.ErrUserNotFound) {
		return refuse(err)
	}
	if err := s.proveAccountAction(ctx, n.Actor, domain.ActionUserCreate, n.Username, n.Proof, display, roles, reason); err != nil {
		return refuse(err)
	}
	shown, kept, err := s.newActivationCode()
	if err != nil {
		return refuse(err)
	}
	u := &domain.User{ID: randomID("user"), Username: n.Username, DisplayName: display, Roles: roles, IdentitySource: domain.SourceLocal}
	details["user_id"], details["activation_code_expires_at"] = u.ID, shown.ExpiresAt.Format(time.RFC3339)
	if err := s.recordWith(ctx, n.Actor, ActionUserCreated, "account", u.Username, details); err != nil {
		return refuse(err)
	}
	if err := s.accounts.CreateWithActivation(ctx, u, kept); err != nil {
		return refuse(err)
	}
	return domain.AccountOf(u), shown, nil
}

// SetAccountRoles replaces the roles of a local account. Taking roles away needs no second factor.
func (s *AuthenticationService) SetAccountRoles(ctx context.Context, c AccountChange, roles []string) (domain.Account, error) {
	u, reason, err := s.accountToChange(ctx, c)
	if err != nil {
		return domain.Account{}, err
	}
	if roles, err = accountRoles(roles); err != nil {
		return domain.Account{}, err
	}
	if len(without(roles, u.Roles)) > 0 && local(u) {
		if err := s.proveAccountAction(ctx, c.Actor, domain.ActionUserUpdate, u.ID, c.Proof, c.Revision, roles, reason); err != nil {
			return domain.Account{}, err
		}
	}
	if _, _, err := s.setRoles(ctx, c.Actor, u, roles, reason); err != nil {
		return domain.Account{}, err
	}
	return s.Account(ctx, u.ID)
}

// DisableAccount is DisableUser by its identifier: it needs neither a second factor nor the audit.
func (s *AuthenticationService) DisableAccount(ctx context.Context, c AccountChange) (domain.Account, error) {
	u, reason, err := s.accountToChange(ctx, c)
	if err != nil {
		return domain.Account{}, err
	}
	if err := s.disable(ctx, c.Actor, u, reason); err != nil {
		return domain.Account{}, err
	}
	return s.Account(ctx, u.ID)
}

// EnableAccount is EnableUser by its identifier. Nothing is done, nor asked, for one that is enabled.
func (s *AuthenticationService) EnableAccount(ctx context.Context, c AccountChange) (domain.Account, error) {
	u, reason, err := s.accountToChange(ctx, c)
	if err != nil {
		return domain.Account{}, err
	}
	if u.DisabledAt == nil {
		return domain.AccountOf(u), nil
	}
	if err := s.proveAccountAction(ctx, c.Actor, domain.ActionUserEnable, u.ID, c.Proof, c.Revision, reason); err != nil {
		return domain.Account{}, err
	}
	if _, err := s.enable(ctx, c.Actor, u, reason); err != nil {
		return domain.Account{}, err
	}
	return s.Account(ctx, u.ID)
}

// IssueAccountCode gives a local account a new activation code, which replaces the one before. The
// password of now stands until the code is used.
func (s *AuthenticationService) IssueAccountCode(ctx context.Context, c AccountChange) (ActivationCode, error) {
	u, reason, err := s.accountToChange(ctx, c)
	if err != nil {
		return ActivationCode{}, err
	}
	if err := mayHaveCode(u); err != nil {
		return ActivationCode{}, err
	}
	if err := s.proveAccountAction(ctx, c.Actor, domain.ActionUserReset, u.ID, c.Proof, c.Revision, reason); err != nil {
		return ActivationCode{}, err
	}
	return s.issueCode(ctx, c.Actor, u, reason)
}

// IssueActivationCode is IssueAccountCode for the CLI: by name, without a second factor (§11).
func (s *AuthenticationService) IssueActivationCode(ctx context.Context, actor, username, reason string) (ActivationCode, error) {
	reason, err := adminReason(reason)
	if err != nil {
		return ActivationCode{}, err
	}
	u, err := s.accountNamed(ctx, username)
	if err == nil {
		err = mayHaveCode(u)
	}
	if err != nil {
		return ActivationCode{}, err
	}
	return s.issueCode(ctx, actor, u, reason)
}

func mayHaveCode(u *domain.User) error {
	switch {
	case !local(u):
		return ErrNotLocal
	case u.DisabledAt != nil:
		return ErrCodeForDisabled
	}
	return nil
}

func (s *AuthenticationService) issueCode(ctx context.Context, actor string, u *domain.User, reason string) (ActivationCode, error) {
	shown, kept, err := s.newActivationCode()
	if err != nil {
		return ActivationCode{}, err
	}
	details := map[string]string{"reason": reason, "expires_at": shown.ExpiresAt.Format(time.RFC3339)}
	if err := roleDetails(details, "roles", u.Roles); err != nil {
		return ActivationCode{}, err
	}
	e := s.userEvent(actor, ActionUserActivationCodeIssued, u, details)
	if err := s.recordWith(ctx, e.ActorID, e.Action, e.ResourceType, e.ResourceID, e.Details); err != nil {
		return ActivationCode{}, err
	}
	if err := s.accounts.PutActivationCode(ctx, u.ID, u.Revision(), kept); err != nil {
		return ActivationCode{}, err
	}
	return shown, nil
}

func (s *AuthenticationService) newActivationCode() (ActivationCode, domain.ActivationCode, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return ActivationCode{}, domain.ActivationCode{}, err
	}
	code := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw))
	expires := s.clock().Add(ActivationCodeTTL)
	return ActivationCode{Code: code, ExpiresAt: expires}, domain.ActivationCode{Hash: digest(code), ExpiresAt: expires}, nil
}

// Activate lets the holder of username's code choose their password, once. It gives no token: they
// sign in next, with their second factor if they have one. A code refused counts against the name as
// a wrong password does (ADR-0181), and is answered the same whatever was wrong.
func (s *AuthenticationService) Activate(ctx context.Context, username, code, password string) error {
	if s.accounts == nil {
		return ErrActivationRefused
	}
	if err := s.checkLock(ctx, domain.SourceLocal, username); err != nil {
		return err
	}
	if utf8.RuneCountInString(password) < MinPasswordLength || len(password) > MaxPasswordBytes || !printable(password) ||
		NormalizeLoginIdentifier(password) == NormalizeLoginIdentifier(username) {
		return ErrInvalidPassword // says nothing of the account: it is not read yet
	}
	hash, now := digest(normalizeEnrollmentCode(code)), s.clock()
	u, err := s.users.GetByUsername(ctx, username)
	if err != nil && !errors.Is(err, domain.ErrUserNotFound) {
		return err
	}
	if err != nil || !local(u) {
		return s.refuseActivation(ctx, username, "")
	}
	has, err := s.accounts.HasActivationCode(ctx, u.ID, hash, now)
	if err != nil {
		return err
	}
	if !has || u.DisabledAt != nil {
		return s.refuseActivation(ctx, username, u.Username)
	}
	passwordHash, err := s.hasher.Hash(password)
	if err != nil {
		return err
	}
	e := s.userEvent(u.ID, ActionUserActivated, u, map[string]string{})
	if err := s.recordWith(ctx, e.ActorID, e.Action, e.ResourceType, e.ResourceID, e.Details); err != nil {
		return err
	}
	done, err := s.accounts.Activate(ctx, u.ID, hash, passwordHash, now)
	if err != nil {
		return err
	}
	if !done { // taken by another request, or the account was disabled, since it was read
		return s.refuseActivation(ctx, username, u.Username)
	}
	s.clearFailures(ctx, domain.SourceLocal, username)
	return nil
}

func (s *AuthenticationService) refuseActivation(ctx context.Context, username, account string) error {
	details := s.loginDetails(domain.SourceLocal, "")
	details["reason"] = "activation_code"
	s.refused(ctx, username, details)
	return s.refuse(ctx, domain.SourceLocal, username, account, ErrActivationRefused)
}

// accountToChange is the account of c, if its actor may change it and it is as they read it.
func (s *AuthenticationService) accountToChange(ctx context.Context, c AccountChange) (*domain.User, string, error) {
	reason, err := adminReason(c.Reason)
	if err != nil {
		return nil, "", err
	}
	if c.Actor == "" || c.Actor == c.UserID {
		return nil, "", ErrOwnAccount
	}
	u, err := s.accountByID(ctx, c.UserID)
	if err != nil {
		return nil, "", err
	}
	if c.Revision == "" || u.Revision() != c.Revision {
		return nil, "", ErrUserChanged
	}
	return u, reason, nil
}

func (s *AuthenticationService) accountByID(ctx context.Context, id string) (*domain.User, error) {
	u, err := s.users.GetByID(ctx, id)
	if errors.Is(err, domain.ErrUserNotFound) {
		return nil, ErrUnknownAccount
	}
	return u, err
}

// proveAccountAction asks the actor for a second factor (ProofRequiredError), or takes their answer,
// once, for this gesture on this target and exactly these words. Failures count against the actor:
// a stolen token does not try codes for long.
func (s *AuthenticationService) proveAccountAction(ctx context.Context, actor, action, target string, proof *ActionProof, asked ...any) error {
	if s.mfa == nil || s.sealer == nil || s.mfaActions == nil {
		return ErrNoSecondFactor
	}
	request, err := json.Marshal(append([]any{action, target}, asked...))
	if err != nil {
		return err
	}
	sum := sha256.Sum256(request)
	binding := domain.MFAActionGrantBinding{UserID: actor, Action: action, Target: target, RequestDigest: hex.EncodeToString(sum[:])}
	if err := s.checkLock(ctx, accountProofSource, actor); err != nil {
		return err
	}
	if proof == nil {
		challenge, err := s.StartMFAActionStepUp(ctx, binding)
		if err != nil {
			return err
		}
		return &ProofRequiredError{Challenge: challenge}
	}
	err = s.proveMFAAction(ctx, proof.Challenge, binding, proof.Factor, proof.Code, proof.WebAuthn)
	if errors.Is(err, ErrMFAActionRejected) {
		return s.refuse(ctx, accountProofSource, actor, "", err)
	}
	if err != nil {
		return err
	}
	s.clearFailures(ctx, accountProofSource, actor)
	return s.recordMFAAction(ctx, ActionMFAActionVerified, binding, proof.Factor)
}

// ProvePolicyWithdrawal is the second factor of actor for the withdrawal of a policy, for this reason
// (ADR-0231 §6): the Authorization Service has checked everything else, and does it on nil.
func (s *AuthenticationService) ProvePolicyWithdrawal(ctx context.Context, actor, policyID, reason string, proof *ActionProof) error {
	return s.proveAccountAction(ctx, actor, domain.ActionPolicyWithdraw, policyID, proof, reason)
}

// CreatedPolicy is a policy that does not exist yet: what its author proves is the whole of it, with its
// Conditions (ADR-0236), in the canonical form of the Authorization Service.
type CreatedPolicy struct {
	Name, Role, ResourcePattern, ActionPattern, Effect string
	Conditions                                         string `json:",omitempty"`
}

// policiesTarget stands for the policies themselves: one that is not created has no identifier.
const policiesTarget = "authz:policy-admin"

// ProvePolicyCreation is the second factor of actor for the creation of exactly p (ADR-0232 §3).
func (s *AuthenticationService) ProvePolicyCreation(ctx context.Context, actor string, p CreatedPolicy, proof *ActionProof) error {
	return s.proveAccountAction(ctx, actor, domain.ActionPolicyCreate, policiesTarget, proof, p)
}

func accountRoles(roles []string) ([]string, error) {
	if len(roles) > MaxAccountRoles {
		return nil, fmt.Errorf("%w: at most %d roles", ErrInvalidUserChange, MaxAccountRoles)
	}
	return cleanRoles(roles)
}

func local(u *domain.User) bool {
	return u.IdentitySource == "" || u.IdentitySource == domain.SourceLocal
}

func printable(text string) bool {
	return utf8.ValidString(text) && strings.IndexFunc(text, unicode.IsControl) < 0
}
