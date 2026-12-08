package infrastructure_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

type loginApprovalStore interface {
	domain.UserRepository
	domain.MFARepository
	domain.LoginApprovalRepository
}

func loginApprovalStores(t *testing.T) map[string]func(*testing.T) loginApprovalStore {
	return map[string]func(*testing.T) loginApprovalStore{
		"memory":   func(*testing.T) loginApprovalStore { return infrastructure.NewInMemoryStore() },
		"postgres": func(t *testing.T) loginApprovalStore { return infrastructure.NewPostgresStore(testDB(t)) },
	}
}

func TestLoginApprovalStore_ThrottlesPolls_ClaimsDecisions_ConsumesOnce_AndCapsRequests(t *testing.T) {
	for name, open := range loginApprovalStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			repo := open(t)
			user := fmt.Sprintf("approval_%d", time.Now().UnixNano())
			if err := repo.Create(ctx, &domain.User{ID: user, Username: user, DisplayName: user, PasswordHash: "unused", Roles: []string{"operator"}, IdentitySource: domain.SourceLocal}); err != nil {
				t.Fatal(err)
			}
			now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
			challenge := sha256.Sum256([]byte(user + "-challenge"))
			if err := repo.SaveChallenge(ctx, domain.MFAChallenge{Hash: challenge[:], UserID: user, Roles: []string{"operator"}, Kind: domain.MFAVerify, LoginSource: domain.SourceLocal, LoginName: user, ExpiresAt: now.Add(5 * time.Minute)}); err != nil {
				t.Fatal(err)
			}
			number := sha256.Sum256([]byte("42"))
			approval := domain.LoginApproval{ID: "la_" + user, UserID: user, ChallengeHash: challenge[:], NumberHash: number[:], Application: "admin", SourceAddress: "192.0.2.10", RequestedAt: now, ExpiresAt: now.Add(2 * time.Minute)}
			if err := repo.CreateLoginApproval(ctx, approval, 3); err != nil {
				t.Fatal(err)
			}
			pending, ok, err := repo.PendingLoginApproval(ctx, user, now)
			if err != nil || !ok || pending.NumberHash != nil || pending.SourceAddress != "192.0.2.10" {
				t.Fatalf("pending %+v %v %v", pending, ok, err)
			}
			polled, err := repo.PollLoginApproval(ctx, challenge[:], now)
			if err != nil || polled.Status != "pending" {
				t.Fatalf("poll %+v %v", polled, err)
			}
			if _, err := repo.PollLoginApproval(ctx, challenge[:], now.Add(500*time.Millisecond)); !errors.Is(err, domain.ErrLoginApprovalPoll) {
				t.Fatalf("poll throttle: %v", err)
			}
			claim := []byte("0123456789abcdef")
			if _, err := repo.ClaimLoginApprovalDecision(ctx, user, approval.ID, claim, now); err != nil {
				t.Fatal(err)
			}
			if err := repo.CompleteLoginApprovalDecision(ctx, approval.ID, claim, "approved", user); err != nil {
				t.Fatal(err)
			}
			polled, err = repo.PollLoginApproval(ctx, challenge[:], now.Add(time.Second))
			if err != nil || polled.Status != "approved" {
				t.Fatalf("approved poll %+v %v", polled, err)
			}
			taken, err := repo.TakeApprovedLoginApproval(ctx, challenge[:], now.Add(time.Second))
			if err != nil || taken.ApprovedBy != user {
				t.Fatalf("take %+v %v", taken, err)
			}
			if _, err := repo.TakeApprovedLoginApproval(ctx, challenge[:], now.Add(time.Second)); !errors.Is(err, domain.ErrLoginApprovalGone) {
				t.Fatalf("second take: %v", err)
			}

			challenge2 := sha256.Sum256([]byte(user + "-challenge-2"))
			if err := repo.SaveChallenge(ctx, domain.MFAChallenge{Hash: challenge2[:], UserID: user, Roles: []string{"operator"}, Kind: domain.MFAVerify, LoginSource: domain.SourceLocal, LoginName: user, ExpiresAt: now.Add(5 * time.Minute)}); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 3; i++ {
				approval.ID = fmt.Sprintf("la_%s_%d", user, i)
				approval.ChallengeHash = challenge2[:]
				approval.RequestedAt = now
				approval.ExpiresAt = now.Add(2 * time.Minute)
				if err := repo.CreateLoginApproval(ctx, approval, 3); err != nil {
					t.Fatalf("request %d: %v", i+1, err)
				}
			}
			if err := repo.CreateLoginApproval(ctx, approval, 3); !errors.Is(err, domain.ErrLoginApprovalLimit) {
				t.Fatalf("fourth request: %v", err)
			}
			challenge3 := sha256.Sum256([]byte(user + "-challenge-3"))
			if err := repo.SaveChallenge(ctx, domain.MFAChallenge{Hash: challenge3[:], UserID: user, Roles: []string{"operator"}, Kind: domain.MFAVerify, LoginSource: domain.SourceLocal, LoginName: user, ExpiresAt: now.Add(5 * time.Minute)}); err != nil {
				t.Fatal(err)
			}
			approval.ID, approval.ChallengeHash = "la_"+user+"_decision", challenge3[:]
			if err := repo.CreateLoginApproval(ctx, approval, 3); err != nil {
				t.Fatal(err)
			}
			claim2 := []byte("fedcba9876543210")
			if _, err := repo.ClaimLoginApprovalDecision(ctx, user, approval.ID, claim2, now); err != nil {
				t.Fatal(err)
			}
			challenge4 := sha256.Sum256([]byte(user + "-challenge-4"))
			if err := repo.SaveChallenge(ctx, domain.MFAChallenge{Hash: challenge4[:], UserID: user, Roles: []string{"operator"}, Kind: domain.MFAVerify, LoginSource: domain.SourceLocal, LoginName: user, ExpiresAt: now.Add(5 * time.Minute)}); err != nil {
				t.Fatal(err)
			}
			approval.ID, approval.ChallengeHash = "la_"+user+"_blocked", challenge4[:]
			if err := repo.CreateLoginApproval(ctx, approval, 3); !errors.Is(err, domain.ErrLoginApprovalDecisionInProgress) {
				t.Fatalf("request during decision: %v", err)
			}
			if err := repo.ReleaseLoginApprovalDecision(ctx, "la_"+user+"_decision", claim2); err != nil {
				t.Fatal(err)
			}
		})
	}
}
