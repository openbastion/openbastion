package infrastructure_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/infrastructure"
)

type conversionStore interface {
	domain.AccountRepository
	domain.SecretRepository
}

// storedVersions counts every version of a secret, whatever its state.
func storedVersions(t *testing.T, db *sql.DB, id string) (n int) {
	t.Helper()
	if err := db.QueryRow(`SELECT count(*) FROM vault_secrets WHERE privileged_account_id = $1`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// ADR-0226 (c): both stores convert alike, in one step.
func TestConversion_BothStores(t *testing.T) {
	t.Run("memory", func(t *testing.T) { convertAlike(t, infrastructure.NewInMemoryStore(), nil) })
	t.Run("postgres", func(t *testing.T) {
		db := testDB(t)
		convertAlike(t, infrastructure.NewPostgresStore(db), db)
	})
}

func convertAlike(t *testing.T, store conversionStore, db *sql.DB) {
	ctx, recorded := context.Background(), 0
	record := func() error { recorded++; return nil }
	version := func(id string, n int) *domain.SecretVersion {
		return &domain.SecretVersion{ID: uniqueID("sec"), PrivilegedAccountID: id, EncryptedMaterial: []byte("sealed"), EncryptionKeyID: "k", Version: n}
	}
	create := func(reconciliation string) string {
		id := uniqueID("acc")
		a := &domain.PrivilegedAccount{ID: id, Name: id, Username: "root", TargetHost: id + ":22", Protocol: "ssh", SSHAuthentication: domain.SSHPassword,
			RotationPolicy: domain.RotationScheduled, RotationIntervalDays: 3, ReconciliationAccountID: reconciliation}
		if err := store.Create(ctx, a); err != nil {
			t.Fatal(err)
		}
		if err := store.AddVersion(ctx, version(id, 1)); err != nil {
			t.Fatal(err)
		}
		return id
	}
	admin := create("")
	id := create(admin)
	// A superseded version, then a pending one.
	if err := store.SupersedeCurrent(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := store.AddVersion(ctx, version(id, 2)); err != nil {
		t.Fatal(err)
	}
	if err := store.AddPending(ctx, version(id, 3)); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkRotationOwed(ctx, id, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RecordRotationFailure(ctx, id); err != nil {
		t.Fatal(err)
	}

	unchanged := func(why string, id string, want error, record func() error) {
		t.Helper()
		if done, err := store.ConvertToSSHCertificate(ctx, id, record); done || !errors.Is(err, want) {
			t.Fatalf("%s: %v, %v", why, done, err)
		}
		a, err := store.Get(ctx, id)
		if err != nil || a.SSHAuthentication != domain.SSHPassword || a.RotationPolicy != domain.RotationScheduled {
			t.Fatalf("%s: the account changed: %+v, %v", why, a, err)
		}
		if _, err := store.CurrentVersion(ctx, id); err != nil {
			t.Fatalf("%s: the secret is gone: %v", why, err)
		}
	}
	unchanged("a pending rotation", id, domain.ErrRotationInProgress, record)
	unchanged("it reconciles another", admin, domain.ErrReconcilesOthers, record)
	if err := store.DiscardPending(ctx, id, 3); err != nil {
		t.Fatal(err)
	}
	if recorded != 0 {
		t.Fatal("a refused conversion was recorded as made")
	}
	down := errors.New("audit down")
	unchanged("not recorded", id, down, func() error { return down })

	if done, err := store.ConvertToSSHCertificate(ctx, id, record); !done || err != nil || recorded != 1 {
		t.Fatalf("%v, %v, recorded %d", done, err, recorded)
	}
	a, err := store.Get(ctx, id)
	if err != nil || a.SSHAuthentication != domain.SSHCertificate || a.RotationPolicy != domain.RotationManual || a.RotationIntervalDays != 0 ||
		a.ReconciliationAccountID != "" || a.RotationOwedSince != nil || a.RotationFailures != 0 {
		t.Fatalf("%+v, %v", a, err)
	}
	if _, err := store.CurrentVersion(ctx, id); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a secret is left: %v", err)
	}
	if db != nil {
		if n := storedVersions(t, db, id); n != 0 {
			t.Fatalf("%d version(s) left, superseded ones included", n)
		}
	}
	if _, err := store.CurrentVersion(ctx, admin); err != nil {
		t.Fatalf("the secret of another account is gone: %v", err)
	}
	// Nothing puts a secret, nor a debt, back.
	if err := store.AddVersion(ctx, version(id, 1)); !errors.Is(err, domain.ErrNoStoredSecret) {
		t.Fatalf("AddVersion: %v", err)
	}
	if err := store.AddPending(ctx, version(id, 1)); !errors.Is(err, domain.ErrNoStoredSecret) {
		t.Fatalf("AddPending: %v", err)
	}
	if err := store.MarkRotationOwed(ctx, id, time.Now()); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("MarkRotationOwed: %v", err)
	}
	if done, err := store.ConvertToSSHCertificate(ctx, id, record); done || err != nil || recorded != 1 {
		t.Fatalf("again: %v, %v, recorded %d", done, err, recorded)
	}
	// Named by a disabled account alone, or by the account just converted, it converts.
	old := create(admin)
	unchanged("it reconciles another again", admin, domain.ErrReconcilesOthers, record)
	if err := store.Disable(ctx, old); err != nil {
		t.Fatal(err)
	}
	if done, err := store.ConvertToSSHCertificate(ctx, admin, record); !done || err != nil {
		t.Fatalf("%v, %v", done, err)
	}
	if err := store.Disable(ctx, admin); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{admin, "acc_unknown"} {
		if done, err := store.ConvertToSSHCertificate(ctx, gone, record); done || !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("%s: %v, %v", gone, done, err)
		}
	}
}

// Attack: a rotation read the account before the conversion and stores its new secret during it. The
// secret must not outlive the conversion.
func TestPostgresStore_Conversion_ARotationUnderWayLeavesNoSecret(t *testing.T) {
	db := testDB(t)
	store, ctx := infrastructure.NewPostgresStore(db), context.Background()
	id := uniqueID("acc")
	if err := store.Create(ctx, &domain.PrivilegedAccount{ID: id, Name: id, Username: "root", TargetHost: id + ":22", Protocol: "ssh", RotationPolicy: domain.RotationManual}); err != nil {
		t.Fatal(err)
	}
	added := make(chan error, 1)
	done, err := store.ConvertToSSHCertificate(ctx, id, func() error {
		go func() {
			added <- store.AddPending(ctx, &domain.SecretVersion{ID: uniqueID("sec"), PrivilegedAccountID: id, EncryptedMaterial: []byte("late"), EncryptionKeyID: "k", Version: 2})
		}()
		select {
		case err := <-added:
			t.Errorf("the rotation did not wait for the conversion: %v", err)
			added <- err
		case <-time.After(300 * time.Millisecond):
		}
		return nil
	})
	if !done || err != nil {
		t.Fatalf("%v, %v", done, err)
	}
	if err := <-added; !errors.Is(err, domain.ErrNoStoredSecret) {
		t.Fatalf("the late secret: %v", err)
	}
	if n := storedVersions(t, db, id); n != 0 {
		t.Fatalf("%d version(s) left", n)
	}
}
