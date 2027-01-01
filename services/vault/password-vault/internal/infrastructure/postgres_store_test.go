// These tests run against a real, running PostgreSQL. Skipped, not
// failed, when TEST_DATABASE_URL is unset — see /NOTES_SANDBOX.md.
package infrastructure_test

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/kubetarget"
	"github.com/openbastion/openbastion/pkg/kubetarget/kubetest"
	"github.com/openbastion/openbastion/pkg/sshtunnel"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/infrastructure"
	"github.com/openbastion/openbastion/services/vault/password-vault/migrations"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping PostgreSQL-backed tests (see /NOTES_SANDBOX.md)")
	}
	db, err := infrastructure.OpenPostgres(context.Background(), dsn)
	if err != nil {
		t.Fatalf("OpenPostgres: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func uniqueID(prefix string) string {
	return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
}

func TestPostgresStore_AccountCreateThenGet_RoundTrips(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	id := uniqueID("acc")
	account := &domain.PrivilegedAccount{ID: id, Name: id, Username: "root", TargetHost: id + ":22", Protocol: "ssh", RotationPolicy: domain.RotationManual}
	if err := store.Create(ctx, account); err != nil {
		t.Fatalf("Create: %v", err)
	}
	got, err := store.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Name != id || got.Username != "root" || got.TargetHost != id+":22" {
		t.Fatalf("unexpected round-tripped account: %+v", got)
	}
	if got.CreatedAt.IsZero() {
		t.Fatal("expected CreatedAt to be populated by the database default")
	}
}

func TestPostgresStore_Get_ReturnsErrNotFoundForUnknownID(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	if _, err := store.Get(context.Background(), "does-not-exist-in-postgres"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected domain.ErrNotFound, got %v", err)
	}
}

func TestPostgresStore_SecretVersioning_CurrentVersionReflectsSupersession(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	accountID := uniqueID("acc")
	if err := store.Create(ctx, &domain.PrivilegedAccount{ID: accountID, Name: accountID, Username: "u", TargetHost: accountID + ":22", Protocol: "ssh", RotationPolicy: domain.RotationManual}); err != nil {
		t.Fatalf("Create account: %v", err)
	}
	v1 := &domain.SecretVersion{ID: uniqueID("secret"), PrivilegedAccountID: accountID, EncryptedMaterial: []byte("cipher-v1"), EncryptionKeyID: "key1", Version: 1}
	if err := store.AddVersion(ctx, v1); err != nil {
		t.Fatalf("AddVersion v1: %v", err)
	}
	current, err := store.CurrentVersion(ctx, accountID)
	if err != nil {
		t.Fatalf("CurrentVersion (before rotation): %v", err)
	}
	if current.Version != 1 {
		t.Fatalf("expected version 1 to be current, got %d", current.Version)
	}
	if err := store.SupersedeCurrent(ctx, accountID); err != nil {
		t.Fatalf("SupersedeCurrent: %v", err)
	}
	v2 := &domain.SecretVersion{ID: uniqueID("secret"), PrivilegedAccountID: accountID, EncryptedMaterial: []byte("cipher-v2"), EncryptionKeyID: "key1", Version: 2}
	if err := store.AddVersion(ctx, v2); err != nil {
		t.Fatalf("AddVersion v2: %v", err)
	}
	current, err = store.CurrentVersion(ctx, accountID)
	if err != nil {
		t.Fatalf("CurrentVersion (after rotation): %v", err)
	}
	if current.Version != 2 || string(current.EncryptedMaterial) != "cipher-v2" {
		t.Fatalf("expected version 2 to be current after supersession, got %+v", current)
	}
}

func TestPostgresStore_List_ExcludesDisabledAndPaginates(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()

	// A unique id prefix per run (uniqueID) keeps this test independent of
	// whatever other rows a shared test database already has — List's
	// totalItems and page contents are asserted relative to the three rows
	// created here, not in absolute terms.
	base := uniqueID("list")
	ids := []string{base + "_a", base + "_b", base + "_c"}
	for _, id := range ids {
		if err := store.Create(ctx, &domain.PrivilegedAccount{ID: id, Name: id, Username: "u", TargetHost: id + ":22", Protocol: "ssh", RotationPolicy: domain.RotationManual}); err != nil {
			t.Fatalf("Create %s: %v", id, err)
		}
	}
	if err := store.Disable(ctx, ids[1]); err != nil {
		t.Fatalf("Disable %s: %v", ids[1], err)
	}

	page1, totalBeforeOthers, err := store.List(ctx, 1, 1000)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	var seenIDs []string
	for _, a := range page1 {
		for _, id := range ids {
			if a.ID == id {
				seenIDs = append(seenIDs, a.ID)
			}
		}
	}
	if len(seenIDs) != 2 {
		t.Fatalf("expected 2 of the 3 seeded accounts (the disabled one excluded) to appear, got %v", seenIDs)
	}
	for _, id := range seenIDs {
		if id == ids[1] {
			t.Fatalf("expected disabled account %s to be excluded from List", ids[1])
		}
	}
	if totalBeforeOthers < 2 {
		t.Fatalf("expected totalItems to be at least the 2 enabled seeded accounts, got %d", totalBeforeOthers)
	}

	// Pagination: page size 1 against exactly these two enabled accounts,
	// isolated with a dedicated id prefix so unrelated rows can't land on
	// either page and break the count.
	pageBase := uniqueID("page")
	pageIDs := []string{pageBase + "_a", pageBase + "_b"}
	for _, id := range pageIDs {
		if err := store.Create(ctx, &domain.PrivilegedAccount{ID: id, Name: id, Username: "u", TargetHost: id + ":22", Protocol: "ssh", RotationPolicy: domain.RotationManual}); err != nil {
			t.Fatalf("Create %s: %v", id, err)
		}
	}
	firstPage, _, err := store.List(ctx, 1, 1)
	if err != nil {
		t.Fatalf("List page 1: %v", err)
	}
	if len(firstPage) != 1 {
		t.Fatalf("expected exactly 1 account with pageSize=1, got %d", len(firstPage))
	}
}

func TestPostgresStore_Disable_IsIdempotentAndReflectedByGet(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	id := uniqueID("acc")
	if err := store.Create(ctx, &domain.PrivilegedAccount{ID: id, Name: id, Username: "u", TargetHost: id + ":22", Protocol: "ssh", RotationPolicy: domain.RotationManual}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got, err := store.Get(ctx, id); err != nil || got.DisabledAt != nil {
		t.Fatalf("expected a freshly created account to have no DisabledAt, got %+v err=%v", got, err)
	}

	if err := store.Disable(ctx, id); err != nil {
		t.Fatalf("Disable: %v", err)
	}
	got, err := store.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get after Disable: %v", err)
	}
	if got.DisabledAt == nil {
		t.Fatal("expected DisabledAt to be populated after Disable")
	}

	// Idempotent: disabling an already-disabled account must not error.
	if err := store.Disable(ctx, id); err != nil {
		t.Fatalf("second Disable (idempotency): %v", err)
	}
}

func TestPostgresStore_MarkRotated_SetsLastRotatedAt(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	id := uniqueID("acc")
	if err := store.Create(ctx, &domain.PrivilegedAccount{ID: id, Name: id, Username: "u", TargetHost: id + ":22", Protocol: "ssh", RotationPolicy: domain.RotationManual}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got, err := store.Get(ctx, id); err != nil || got.LastRotatedAt != nil {
		t.Fatalf("expected a freshly created account to have no LastRotatedAt, got %+v err=%v", got, err)
	}

	if err := store.MarkRotated(ctx, id); err != nil {
		t.Fatalf("MarkRotated: %v", err)
	}
	got, err := store.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get after MarkRotated: %v", err)
	}
	if got.LastRotatedAt == nil {
		t.Fatal("expected LastRotatedAt to be populated after MarkRotated")
	}
}

func TestPostgresStore_ScopeGrant_ConsumeIfValidIsSingleUse(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	accountID := uniqueID("acc")
	if err := store.Create(ctx, &domain.PrivilegedAccount{ID: accountID, Name: accountID, Username: "u", TargetHost: accountID + ":22", Protocol: "ssh", RotationPolicy: domain.RotationManual}); err != nil {
		t.Fatalf("Create account: %v", err)
	}
	token := uniqueID("scope")
	grant := &domain.ScopeGrant{Token: token, SessionID: "s1", PrivilegedAccountID: accountID, ProxyServiceID: "ssh-proxy-1", ExpiresAt: time.Now().UTC().Add(time.Minute)}
	if err := store.Save(ctx, grant); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if _, err := store.ConsumeIfValid(ctx, token, "ssh-proxy-1"); err != nil {
		t.Fatalf("first ConsumeIfValid should succeed: %v", err)
	}
	if _, err := store.ConsumeIfValid(ctx, token, "ssh-proxy-1"); err == nil {
		t.Fatal("expected a reused token to be rejected")
	}
}

func TestPostgresStore_ScopeGrant_ConsumeIfValidRejectsWrongProxy(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	accountID := uniqueID("acc")
	if err := store.Create(ctx, &domain.PrivilegedAccount{ID: accountID, Name: accountID, Username: "u", TargetHost: accountID + ":22", Protocol: "ssh", RotationPolicy: domain.RotationManual}); err != nil {
		t.Fatalf("Create account: %v", err)
	}
	token := uniqueID("scope")
	grant := &domain.ScopeGrant{Token: token, SessionID: "s1", PrivilegedAccountID: accountID, ProxyServiceID: "ssh-proxy-1", ExpiresAt: time.Now().UTC().Add(time.Minute)}
	if err := store.Save(ctx, grant); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if _, err := store.ConsumeIfValid(ctx, token, "database-proxy-1"); err == nil {
		t.Fatal("expected ConsumeIfValid to reject a proxy identity different from the one authorized")
	}
}

// A pending version (ADR-0037) is never the current one, there is one at most per account, and
// promoting it supersedes the old one in one step.
func TestPostgresStore_PendingVersion_Lifecycle(t *testing.T) {
	store := infrastructure.NewPostgresStore(testDB(t))
	ctx := context.Background()
	id := fmt.Sprintf("acc_pending_%d", time.Now().UnixNano())
	if err := store.Create(ctx, &domain.PrivilegedAccount{ID: id, Name: id, Username: "u", TargetHost: "h:22", Protocol: "ssh", RotationPolicy: domain.RotationManual, ReconciliationAccountID: "rec_x"}); err != nil {
		t.Fatal(err)
	}
	if a, _ := store.Get(ctx, id); a.ReconciliationAccountID != "rec_x" {
		t.Fatalf("reconciliation read back %q", a.ReconciliationAccountID)
	}
	if err := store.AddVersion(ctx, &domain.SecretVersion{ID: id + "-v1", PrivilegedAccountID: id, EncryptedMaterial: []byte("v1"), EncryptionKeyID: "k", Version: 1}); err != nil {
		t.Fatal(err)
	}
	if err := store.AddPending(ctx, &domain.SecretVersion{ID: id + "-v2", PrivilegedAccountID: id, EncryptedMaterial: []byte("v2"), EncryptionKeyID: "k", Version: 2}); err != nil {
		t.Fatal(err)
	}
	if err := store.AddPending(ctx, &domain.SecretVersion{ID: id + "-v3", PrivilegedAccountID: id, EncryptedMaterial: []byte("v3"), EncryptionKeyID: "k", Version: 3}); !errors.Is(err, domain.ErrRotationInProgress) {
		t.Fatalf("a second pending version: %v", err)
	}
	if cur, _ := store.CurrentVersion(ctx, id); cur == nil || cur.Version != 1 {
		t.Fatalf("current while pending: %+v", cur)
	}
	if p, _ := store.PendingVersion(ctx, id); p == nil || p.Version != 2 || !p.Pending {
		t.Fatalf("pending: %+v", p)
	}
	if err := store.PromotePending(ctx, id, 2); err != nil {
		t.Fatal(err)
	}
	if cur, _ := store.CurrentVersion(ctx, id); cur == nil || cur.Version != 2 || string(cur.EncryptedMaterial) != "v2" {
		t.Fatalf("current after promotion: %+v", cur)
	}
	if p, _ := store.PendingVersion(ctx, id); p != nil {
		t.Fatal("still pending after promotion")
	}
	_ = store.AddPending(ctx, &domain.SecretVersion{ID: id + "-v3b", PrivilegedAccountID: id, EncryptedMaterial: []byte("v3"), EncryptionKeyID: "k", Version: 3})
	if err := store.DiscardPending(ctx, id, 3); err != nil {
		t.Fatal(err)
	}
	if cur, _ := store.CurrentVersion(ctx, id); cur.Version != 2 {
		t.Fatalf("current after a discard: %d", cur.Version)
	}
}

// The pinned host key (ADR-0039): an account created without one has none (as one migrated
// from before 003_host_key.sql does), SetHostKey stores it, Get and List read it back.
func TestPostgresStore_HostKey_RoundTrips(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	id := uniqueID("acc")
	if err := store.Create(ctx, &domain.PrivilegedAccount{ID: id, Name: id, Username: "u", TargetHost: id + ":22", Protocol: "ssh", RotationPolicy: domain.RotationManual}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got, err := store.Get(ctx, id); err != nil || got.HostKey != "" {
		t.Fatalf("a new account without a key: %+v err=%v", got, err)
	}
	const key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIC4DoGHWLAW6lDc2nUPEk0OinOIhont/UMnJzJUQCiKK"
	if err := store.SetHostKey(ctx, id, key); err != nil {
		t.Fatalf("SetHostKey: %v", err)
	}
	if got, err := store.Get(ctx, id); err != nil || got.HostKey != key {
		t.Fatalf("Get after SetHostKey: %q err=%v", got.HostKey, err)
	}
	accounts, _, err := store.List(ctx, 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range accounts {
		if a.ID == id {
			found = a.HostKey == key
		}
	}
	if !found {
		t.Fatal("List does not read the pinned key back")
	}
	if err := store.SetHostKey(ctx, uniqueID("nobody"), key); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("SetHostKey of an unknown account: %v", err)
	}
	// Created with a key: stored at once.
	id2 := uniqueID("acc")
	if err := store.Create(ctx, &domain.PrivilegedAccount{ID: id2, Name: id2, Username: "u", TargetHost: id2 + ":22", Protocol: "ssh", RotationPolicy: domain.RotationManual, HostKey: key}); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.Get(ctx, id2); got.HostKey != key {
		t.Fatalf("Create with a key stored %q", got.HostKey)
	}
}

// Scheduled rotations (ADR-0040) on a real database: what is due is listed, the longest
// overdue first; a claim is taken once; a taken account waits; a rotation pushes it back; a
// scheduled account from before 004_rotation_schedule.sql gets its 30 days.
func TestPostgresStore_ScheduledRotation_DueClaimAndUpgrade(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	mk := func(policy domain.RotationPolicy, days int, ageDays int) string {
		id := uniqueID("sched")
		if err := store.Create(ctx, &domain.PrivilegedAccount{ID: id, Name: id, Username: "u", TargetHost: id + ":22", Protocol: "ssh",
			RotationPolicy: policy, RotationIntervalDays: days}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `UPDATE privileged_accounts SET created_at = now() - $2 * interval '1 day' WHERE id = $1`, id, ageDays); err != nil {
			t.Fatal(err)
		}
		return id
	}
	older := mk(domain.RotationScheduled, 1, 10) // overdue by 9 days
	newer := mk(domain.RotationScheduled, 1, 3)  // overdue by 2 days
	notYet := mk(domain.RotationScheduled, 30, 3)
	manual := mk(domain.RotationManual, 0, 400)
	disabled := mk(domain.RotationScheduled, 1, 10)
	if err := store.Disable(ctx, disabled); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	ids := func(now time.Time) []string {
		due, err := store.ListDueForRotation(ctx, now, time.Hour, 1000, true)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, a := range due {
			if strings.HasPrefix(a.ID, "sched_") && (a.ID == older || a.ID == newer || a.ID == notYet || a.ID == manual || a.ID == disabled) {
				out = append(out, a.ID)
			}
		}
		return out
	}
	if got := ids(now); len(got) != 2 || got[0] != older || got[1] != newer {
		t.Fatalf("due: %v, want [%s %s]", got, older, newer)
	}
	if a, _ := store.Get(ctx, older); a.RotationIntervalDays != 1 || a.RotationAttemptedAt != nil {
		t.Fatalf("read back: %+v", a)
	}

	if ok, err := store.ClaimRotation(ctx, older, now, time.Hour); err != nil || !ok {
		t.Fatalf("first claim: %v %v", ok, err)
	}
	if ok, _ := store.ClaimRotation(ctx, older, now, time.Hour); ok {
		t.Fatal("a second claim within the hour was taken")
	}
	if ok, _ := store.ClaimRotation(ctx, notYet, now, time.Hour); ok {
		t.Fatal("an account that is not due was taken")
	}
	if got := ids(now); len(got) != 1 || got[0] != newer {
		t.Fatalf("after the claim: %v", got)
	}
	if ok, _ := store.ClaimRotation(ctx, older, now.Add(61*time.Minute), time.Hour); !ok {
		t.Fatal("not taken again after the hour")
	}
	if err := store.MarkRotated(ctx, newer); err != nil {
		t.Fatal(err)
	}
	if got := ids(now.Add(3 * time.Hour)); len(got) != 1 || got[0] != older {
		t.Fatalf("a rotated account is still due: %v", got)
	}

	// The upgrade: a scheduled account with no interval, as before the migration.
	legacy := mk(domain.RotationScheduled, 0, 40)
	sqlText, err := migrations.Files.ReadFile("004_rotation_schedule.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, string(sqlText)); err != nil {
		t.Fatalf("004 again (idempotent): %v", err)
	}
	if a, _ := store.Get(ctx, legacy); a.RotationIntervalDays != 30 {
		t.Fatalf("the legacy scheduled account has %d days", a.RotationIntervalDays)
	}
	if a, _ := store.Get(ctx, manual); a.RotationIntervalDays != 0 {
		t.Fatalf("a manual account got %d days", a.RotationIntervalDays)
	}
}

// ADR-0041: failures are counted one UPDATE at a time, read back by Get and List, and a
// rotation sets them back to 0.
func TestPostgresStore_RotationFailures_CountedAndReset(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	id := uniqueID("fail")
	if err := store.Create(ctx, &domain.PrivilegedAccount{ID: id, Name: id, Username: "u", TargetHost: id + ":22", Protocol: "ssh",
		RotationPolicy: domain.RotationScheduled, RotationIntervalDays: 1}); err != nil {
		t.Fatal(err)
	}
	for want := 1; want <= 3; want++ {
		if n, err := store.RecordRotationFailure(ctx, id); err != nil || n != want {
			t.Fatalf("failure %d: %d %v", want, n, err)
		}
	}
	if a, _ := store.Get(ctx, id); a.RotationFailures != 3 {
		t.Fatalf("Get: %d", a.RotationFailures)
	}
	all, _, err := store.List(ctx, 1, 100000)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range all {
		if a.ID == id && a.RotationFailures != 3 {
			t.Fatalf("List: %d", a.RotationFailures)
		}
	}
	if err := store.MarkRotated(ctx, id); err != nil {
		t.Fatal(err)
	}
	if a, _ := store.Get(ctx, id); a.RotationFailures != 0 {
		t.Fatalf("after a rotation: %d", a.RotationFailures)
	}
	if _, err := store.RecordRotationFailure(ctx, uniqueID("nobody")); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("an unknown account: %v", err)
	}
}

// ADR-0043: a second account with the same id, or the same name on the same target, is
// ErrAlreadyExists — not the database's message, which names its constraint.
func TestPostgresStore_Create_ADuplicateIsErrAlreadyExists(t *testing.T) {
	store := infrastructure.NewPostgresStore(testDB(t))
	ctx := context.Background()
	id := uniqueID("dup")
	a := &domain.PrivilegedAccount{ID: id, Name: id, Username: "u", TargetHost: id + ":22", Protocol: "ssh", RotationPolicy: domain.RotationManual}
	if err := store.Create(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := store.Create(ctx, &domain.PrivilegedAccount{ID: id, Name: "other", Username: "u", TargetHost: "other:22", Protocol: "ssh", RotationPolicy: domain.RotationManual}); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("the same id: %v", err)
	}
	if err := store.Create(ctx, &domain.PrivilegedAccount{ID: uniqueID("dup"), Name: id, Username: "u", TargetHost: id + ":22", Protocol: "ssh", RotationPolicy: domain.RotationManual}); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("the same name on the same target: %v", err)
	}
}

// ADR-0250 on a real database: an account keeps its site, and one address in two sites is two targets.
func TestPostgresStore_Site(t *testing.T) {
	store := infrastructure.NewPostgresStore(testDB(t))
	ctx, name := context.Background(), uniqueID("site")
	create := func(site string) (string, error) {
		id := uniqueID("site")
		return id, store.Create(ctx, &domain.PrivilegedAccount{ID: id, Name: name, Username: "u", TargetHost: "10.0.0.1:22", Site: site, Protocol: "ssh", RotationPolicy: domain.RotationManual})
	}
	for _, site := range []string{"", "paris", "rome"} {
		id, err := create(site)
		if err != nil {
			t.Fatalf("site %q: %v", site, err)
		}
		if got, err := store.Get(ctx, id); err != nil || got.Site != site {
			t.Fatalf("site %q, read back as %q: %v", site, got.Site, err)
		}
		if _, err := create(site); !errors.Is(err, domain.ErrAlreadyExists) {
			t.Fatalf("the same name on the same target of site %q: %v", site, err)
		}
	}
	accounts, _, err := store.List(ctx, 1, 1000)
	if err != nil {
		t.Fatal(err)
	}
	sites := map[string]bool{}
	for _, a := range accounts {
		if a.Name == name {
			sites[a.Site] = true
		}
	}
	if len(sites) != 3 {
		t.Fatalf("the list says the sites %v", sites)
	}
}

// ADR-0044 on a real database: a debt keeps its earliest date, a new one lifts the delay after
// an attempt, a debt is due whatever the schedule (and alone when scheduled is false), and a
// rotation clears it.
func TestPostgresStore_RotationOwed(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	id := uniqueID("owed")
	if err := store.Create(ctx, &domain.PrivilegedAccount{ID: id, Name: id, Username: "u", TargetHost: id + ":22", Protocol: "ssh", RotationPolicy: domain.RotationPostUse}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	listed := func(scheduled bool) bool {
		due, err := store.ListDueForRotation(ctx, now, time.Hour, 100000, scheduled)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range due {
			if a.ID == id {
				return true
			}
		}
		return false
	}
	if listed(true) {
		t.Fatal("an account that owes nothing is due")
	}
	early := now.Add(-2 * time.Hour).Truncate(time.Microsecond)
	// The earliest first, then a later one: the earliest is kept.
	if err := store.MarkRotationOwed(ctx, id, early); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkRotationOwed(ctx, id, now); err != nil {
		t.Fatal(err)
	}
	if a, _ := store.Get(ctx, id); a.RotationOwedSince == nil || !a.RotationOwedSince.Equal(early) {
		t.Fatalf("owed since %v, want %v", a.RotationOwedSince, early)
	}
	if !listed(true) || !listed(false) {
		t.Fatal("a debt is not due, or not due outside the window")
	}
	if ok, _ := store.ClaimRotation(ctx, id, now, time.Hour); !ok {
		t.Fatal("a debt could not be taken")
	}
	if listed(true) {
		t.Fatal("a debt just taken is listed again within the hour")
	}
	// Still owed (the attempt failed): another notice keeps the delay.
	_ = store.MarkRotationOwed(ctx, id, now)
	if listed(true) {
		t.Fatal("a failing debt lost its delay")
	}
	if err := store.MarkRotated(ctx, id); err != nil {
		t.Fatal(err)
	}
	if a, _ := store.Get(ctx, id); a.RotationOwedSince != nil {
		t.Fatal("a rotation did not clear the debt")
	}
	// A new debt, after the rotation, lifts the delay of the last attempt.
	_ = store.MarkRotationOwed(ctx, id, now)
	if !listed(true) {
		t.Fatal("a new debt waited for the delay of a past attempt")
	}
	if err := store.MarkRotationOwed(ctx, uniqueID("nobody"), now); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("an unknown account: %v", err)
	}
}

// ADR-0055 on PostgreSQL: the versions under the given keys are found, and a re-seal is a
// compare-and-swap on the old key.
func TestPostgresStore_SealedUnderAndResealIf(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	id := uniqueID("rewrap")
	if err := store.Create(ctx, &domain.PrivilegedAccount{ID: id, Name: id, Username: "u", TargetHost: id + ":22", Protocol: "ssh", RotationPolicy: domain.RotationManual}); err != nil {
		t.Fatal(err)
	}
	oldKey := "old-key-" + id
	v := &domain.SecretVersion{ID: id + "-v1", PrivilegedAccountID: id, EncryptedMaterial: []byte("sealed-old"), EncryptionKeyID: oldKey, Version: 1}
	if err := store.AddVersion(ctx, v); err != nil {
		t.Fatal(err)
	}
	found, err := store.SealedUnder(ctx, []string{oldKey}, "", 10)
	if err != nil || len(found) != 1 || found[0].ID != v.ID || string(found[0].EncryptedMaterial) != "sealed-old" {
		t.Fatalf("SealedUnder = %+v, %v", found, err)
	}
	if after, _ := store.SealedUnder(ctx, []string{oldKey}, v.ID, 10); len(after) != 0 {
		t.Fatalf("%d versions after the cursor, want none", len(after))
	}
	if none, _ := store.SealedUnder(ctx, []string{"no-such-key"}, "", 10); len(none) != 0 {
		t.Fatalf("%d versions under a key nothing uses", len(none))
	}
	if ok, err := store.ResealIf(ctx, v.ID, "another-key", []byte("x"), "new"); ok || err != nil {
		t.Fatalf("a re-seal on the wrong old key: %v, %v", ok, err)
	}
	if ok, err := store.ResealIf(ctx, v.ID, oldKey, []byte("sealed-new"), "new-key"); !ok || err != nil {
		t.Fatalf("a re-seal on the right old key: %v, %v", ok, err)
	}
	cur, _ := store.CurrentVersion(ctx, id)
	if cur.EncryptionKeyID != "new-key" || string(cur.EncryptedMaterial) != "sealed-new" || cur.Version != 1 {
		t.Fatalf("after the re-seal: %+v", cur)
	}
	if ok, _ := store.ResealIf(ctx, v.ID, oldKey, []byte("again"), "new-key"); ok {
		t.Fatal("a second re-seal on the old key went through")
	}
}

// ADR-0067: the approval setting is kept at creation and changed afterwards, in Get and List.
func TestPostgresStore_ApprovalRequired_RoundTrips(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	id := uniqueID("acc")
	if err := store.Create(ctx, &domain.PrivilegedAccount{ID: id, Name: id, Username: "u", TargetHost: id + ":22", Protocol: "ssh", RotationPolicy: domain.RotationManual, ApprovalRequired: true}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got, err := store.Get(ctx, id); err != nil || !got.ApprovalRequired {
		t.Fatalf("created requiring approval: %+v err=%v", got, err)
	}
	if err := store.SetApprovalRequired(ctx, id, false); err != nil {
		t.Fatalf("SetApprovalRequired: %v", err)
	}
	if got, err := store.Get(ctx, id); err != nil || got.ApprovalRequired {
		t.Fatalf("Get after unsetting: %+v err=%v", got, err)
	}
	if err := store.SetApprovalRequired(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	accounts, _, err := store.List(ctx, 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range accounts {
		if a.ID == id {
			found = a.ApprovalRequired
		}
	}
	if !found {
		t.Fatal("List lost the setting")
	}
	if err := store.SetApprovalRequired(ctx, uniqueID("nobody"), true); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("an unknown account: %v", err)
	}
}

func TestPostgresStore_SetTLSPin_RoundTripsGraphicalTargetIdentity(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	id := uniqueID("vnc")
	pin := strings.Repeat("a", 64)
	if err := store.Create(ctx, &domain.PrivilegedAccount{ID: id, Name: id, Username: "operator", TargetHost: id + ":5900", Protocol: "vnc", RotationPolicy: domain.RotationManual}); err != nil {
		t.Fatalf("Create VNC account: %v", err)
	}
	if err := store.SetTLSPin(ctx, id, pin, "desktop.example"); err != nil {
		t.Fatalf("SetTLSPin: %v", err)
	}
	got, err := store.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get after pin: %v", err)
	}
	if got.TLSCertificateSHA256 != pin || got.TargetDomain != "desktop.example" {
		t.Fatalf("TLS target identity did not round-trip: pin=%q domain=%q", got.TLSCertificateSHA256, got.TargetDomain)
	}
	listed, _, err := store.List(ctx, 1, 100)
	if err != nil {
		t.Fatalf("List after pin: %v", err)
	}
	found := false
	for _, a := range listed {
		if a.ID == id {
			found = a.TLSCertificateSHA256 == pin && a.TargetDomain == "desktop.example"
		}
	}
	if !found {
		t.Fatal("List did not return the pinned target identity")
	}
}

// ADR-0132: the screen profile round-trips through PostgreSQL, Get and List, and NULL removes it.
func TestPostgresStore_ScreenProfile_RoundTrips(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	id := uniqueID("rdp")
	if err := store.Create(ctx, &domain.PrivilegedAccount{ID: id, Name: id, Username: "operator", TargetHost: id + ":3389", Protocol: "rdp", RotationPolicy: domain.RotationManual}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got, err := store.Get(ctx, id); err != nil || got.ScreenProfile != nil {
		t.Fatalf("a new account has no profile: %+v err=%v", got, err)
	}
	want := domain.ScreenProfile{Channels: []string{"bitmap", "graphics"}, DefaultChannel: "bitmap", ColorDepths: []int{16}, DefaultColorDepth: 16}
	if err := store.SetScreenProfile(ctx, id, &want); err != nil {
		t.Fatalf("SetScreenProfile: %v", err)
	}
	got, err := store.Get(ctx, id)
	if err != nil || got.ScreenProfile == nil || got.ScreenProfile.DefaultChannel != "bitmap" || len(got.ScreenProfile.Channels) != 2 ||
		got.ScreenProfile.DefaultColorDepth != 16 || len(got.ScreenProfile.ColorDepths) != 1 {
		t.Fatalf("Get after set: %+v err=%v", got.ScreenProfile, err)
	}
	accounts, _, err := store.List(ctx, 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range accounts {
		if a.ID == id {
			found = a.ScreenProfile != nil && a.ScreenProfile.DefaultChannel == "bitmap"
		}
	}
	if !found {
		t.Fatal("List lost the profile")
	}
	if err := store.SetScreenProfile(ctx, id, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := store.Get(ctx, id); err != nil || got.ScreenProfile != nil {
		t.Fatalf("removed: %+v err=%v", got.ScreenProfile, err)
	}
	if err := store.SetScreenProfile(ctx, uniqueID("nobody"), &want); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("an unknown account: %v", err)
	}
}

// ADR-0100: the Kerberos settings round-trip through PostgreSQL, Get and List, NULL removes them,
// and stored settings that no longer validate are an error, never "no Kerberos" (NTLM).
func TestPostgresStore_Kerberos_RoundTrips(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	id := uniqueID("rdp")
	if err := store.Create(ctx, &domain.PrivilegedAccount{ID: id, Name: id, Username: "operator", TargetHost: id + ":3389", Protocol: "rdp", RotationPolicy: domain.RotationManual}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got, err := store.Get(ctx, id); err != nil || got.Kerberos != nil {
		t.Fatalf("a new account has no Kerberos settings: %+v err=%v", got, err)
	}
	want := domain.KerberosSettings{Realm: "CORP.EXAMPLE.COM", KDCs: []string{"dc1.corp.example.com:88", "10.0.0.4:88"}}
	if err := store.SetKerberos(ctx, id, &want); err != nil {
		t.Fatalf("SetKerberos: %v", err)
	}
	got, err := store.Get(ctx, id)
	if err != nil || got.Kerberos == nil || got.Kerberos.Realm != want.Realm || len(got.Kerberos.KDCs) != 2 || got.Kerberos.KDCs[1] != "10.0.0.4:88" {
		t.Fatalf("Get after set: %+v err=%v", got.Kerberos, err)
	}
	accounts, _, err := store.List(ctx, 1, 1000)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range accounts {
		if a.ID == id {
			found = a.Kerberos != nil && a.Kerberos.Realm == want.Realm
		}
	}
	if !found {
		t.Fatal("List lost the Kerberos settings")
	}
	// The corrupt row is removed whatever happens: left behind, it fails every List of this database.
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `UPDATE privileged_accounts SET kerberos = NULL WHERE id = $1`, id)
	})
	if _, err := db.ExecContext(ctx, `UPDATE privileged_accounts SET kerberos = '{"realm":"CORP","kdcs":[]}'::jsonb WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(ctx, id); err == nil {
		t.Fatal("stored settings that do not validate were read as valid")
	}
	if err := store.SetKerberos(ctx, id, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := store.Get(ctx, id); err != nil || got.Kerberos != nil {
		t.Fatalf("removed: %+v err=%v", got.Kerberos, err)
	}
	if err := store.SetKerberos(ctx, uniqueID("nobody"), &want); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("an unknown account: %v", err)
	}
}

// ActiveSummaries (ADR-0161): the active accounts, in id order, four columns, bounded.
func TestPostgresStore_ActiveSummaries_ExcludesDisabledAndHoldsNoTarget(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	base := uniqueID("usable")
	ids := []string{base + "_a", base + "_b", base + "_c"}
	for _, id := range ids {
		if err := store.Create(ctx, &domain.PrivilegedAccount{ID: id, Name: "n" + id, Username: "u", TargetHost: id + ":22", Protocol: "rdp",
			RotationPolicy: domain.RotationManual, ApprovalRequired: id == ids[2]}); err != nil {
			t.Fatalf("Create %s: %v", id, err)
		}
	}
	if err := store.Disable(ctx, ids[1]); err != nil {
		t.Fatal(err)
	}
	all, err := store.ActiveSummaries(ctx, 100000)
	if err != nil {
		t.Fatal(err)
	}
	var mine []domain.AccountSummary
	for i, a := range all {
		if i > 0 && all[i-1].ID >= a.ID {
			t.Fatalf("not in id order: %s then %s", all[i-1].ID, a.ID)
		}
		if strings.HasPrefix(a.ID, base) {
			mine = append(mine, a)
		}
	}
	want := fmt.Sprint([]domain.AccountSummary{{ID: ids[0], Name: "n" + ids[0], Protocol: "rdp"}, {ID: ids[2], Name: "n" + ids[2], Protocol: "rdp", ApprovalRequired: true}})
	if fmt.Sprint(mine) != want {
		t.Fatalf("summaries %v, want %v", mine, want)
	}
	if bounded, err := store.ActiveSummaries(ctx, 1); err != nil || len(bounded) != 1 {
		t.Fatalf("limit 1: %d, %v", len(bounded), err)
	}
}

func TestPostgresStore_SSHTunnelPolicyRoundTripsAndCanBeCleared(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	id := uniqueID("ssh_tunnel")
	if err := store.Create(ctx, &domain.PrivilegedAccount{ID: id, Name: id, Username: "root", TargetHost: id + ":22", Protocol: "ssh", RotationPolicy: domain.RotationManual}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	initial, err := store.Get(ctx, id)
	if err != nil || len(initial.SSHTunnelPolicy.Destinations) != 0 {
		t.Fatalf("new account tunnel policy = %+v err=%v", initial, err)
	}
	policy := sshtunnel.Policy{Destinations: []sshtunnel.Destination{{Host: "DB.INTERNAL.", Port: 5432}, {Host: "10.20.30.40", Port: 8443}}}
	normalized, err := policy.Normalized()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetSSHTunnelPolicy(ctx, id, normalized); err != nil {
		t.Fatalf("SetSSHTunnelPolicy: %v", err)
	}
	got, err := store.Get(ctx, id)
	if err != nil || len(got.SSHTunnelPolicy.Destinations) != 2 || got.SSHTunnelPolicy.Destinations[0].Host != "db.internal" {
		t.Fatalf("round-trip policy = %+v err=%v", got, err)
	}
	if err := store.SetSSHTunnelPolicy(ctx, id, sshtunnel.Policy{Destinations: []sshtunnel.Destination{}}); err != nil {
		t.Fatalf("clear policy: %v", err)
	}
	got, err = store.Get(ctx, id)
	if err != nil || len(got.SSHTunnelPolicy.Destinations) != 0 {
		t.Fatalf("cleared policy = %+v err=%v", got, err)
	}
	if err := store.SetSSHTunnelPolicy(ctx, "missing-account", sshtunnel.Policy{}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown account update = %v, want ErrNotFound", err)
	}
	for _, invalid := range []string{`{}`, `{"destinations":null}`, `{"destinations":[` + strings.Repeat(`{"host":"db.internal","port":5432},`, 32) + `{"host":"db.internal","port":5432}]}`} {
		if _, err := db.ExecContext(ctx, `UPDATE privileged_accounts SET ssh_tunnel_policy=$1::jsonb WHERE id=$2`, invalid, id); err == nil {
			t.Fatalf("database accepted malformed or oversized SSH tunnel policy: %s", invalid)
		}
	}
}

func TestPostgresStore_ShadowPolicyDefaultsAndRoundTrips(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	id := uniqueID("shadow_policy")
	if err := store.Create(ctx, &domain.PrivilegedAccount{ID: id, Name: id, Username: "Administrator", TargetHost: id + ":3389", Protocol: "rdp", RotationPolicy: domain.RotationManual}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	initial, err := store.GetShadowPolicy(ctx, id)
	if err != nil || initial != domain.DefaultShadowPolicy() {
		t.Fatalf("default policy = %+v, err=%v", initial, err)
	}
	account, err := store.Get(ctx, id)
	if err != nil || account.ShadowPolicy != domain.DefaultShadowPolicy() {
		t.Fatalf("account Shadow policy projection = %+v, err=%v", account.ShadowPolicy, err)
	}
	want := domain.ShadowPolicy{Enabled: true, ConsentRequired: false, DefaultDurationMinutes: 45, TakeoverMaxMinutes: 5}
	if _, err := store.SetShadowPolicy(ctx, id, want); err != nil {
		t.Fatalf("SetShadowPolicy: %v", err)
	}
	got, err := store.GetShadowPolicy(ctx, id)
	if err != nil || got != want {
		t.Fatalf("round-trip policy = %+v, err=%v", got, err)
	}
	// A change that does not name the takeover maximum keeps it (ADR-0206).
	kept := domain.ShadowPolicy{Enabled: false, ConsentRequired: true, DefaultDurationMinutes: 20}
	stored, err := store.SetShadowPolicy(ctx, id, kept)
	kept.TakeoverMaxMinutes = 5
	if err != nil || stored != kept {
		t.Fatalf("change without the takeover maximum = %+v, err=%v, want %+v", stored, err, kept)
	}
	if account, err := store.Get(ctx, id); err != nil || account.ShadowPolicy != kept {
		t.Fatalf("account projection = %+v, err=%v", account, err)
	}
	accounts, _, err := store.List(ctx, 1, 1000)
	if err != nil {
		t.Fatal(err)
	}
	listed := false
	for _, account := range accounts {
		if account.ID == id {
			listed = account.ShadowPolicy == kept
		}
	}
	if !listed {
		t.Fatal("the list does not carry the stored policy")
	}
	for _, minutes := range []int{0, 16} {
		if _, err := db.ExecContext(ctx, `UPDATE privileged_accounts SET takeover_max_minutes=$2 WHERE id=$1`, id, minutes); err == nil {
			t.Fatalf("database accepted a takeover maximum of %d minutes", minutes)
		}
	}
	if _, err := store.GetShadowPolicy(ctx, "missing-account"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown account = %v", err)
	}
	sshID := uniqueID("shadow_ssh")
	if err := store.Create(ctx, &domain.PrivilegedAccount{ID: sshID, Name: sshID, Username: "root", TargetHost: sshID + ":22", Protocol: "ssh", RotationPolicy: domain.RotationManual}); err != nil {
		t.Fatalf("Create SSH: %v", err)
	}
	if _, err := store.GetShadowPolicy(ctx, sshID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("SSH account policy read = %v", err)
	}
	if _, err := store.SetShadowPolicy(ctx, sshID, want); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("SSH account policy write = %v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE privileged_accounts SET shadow_enabled=TRUE WHERE id=$1`, sshID); err == nil {
		t.Fatal("database allowed Shadow to be enabled on an SSH account")
	}
	if _, err := store.SetShadowPolicy(ctx, "missing-account", want); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown account policy write = %v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE privileged_accounts SET shadow_default_duration_minutes=61 WHERE id=$1`, id); err == nil {
		t.Fatal("database accepted duration above hard cap")
	}
}

// ADR-0226: how an account opens is kept, and the database itself refuses a certificate account that
// something would rotate.
func TestPostgresStore_SSHAuthentication_RoundTripsAndIsConstrained(t *testing.T) {
	store, ctx := infrastructure.NewPostgresStore(testDB(t)), context.Background()
	account := func(change func(*domain.PrivilegedAccount)) *domain.PrivilegedAccount {
		id := uniqueID("acc")
		a := &domain.PrivilegedAccount{ID: id, Name: id, Username: "root", TargetHost: id + ":22", Protocol: "ssh", RotationPolicy: domain.RotationManual, SSHAuthentication: domain.SSHCertificate}
		change(a)
		return a
	}
	for want, a := range map[string]*domain.PrivilegedAccount{
		domain.SSHCertificate: account(func(*domain.PrivilegedAccount) {}),
		domain.SSHPassword:    account(func(a *domain.PrivilegedAccount) { a.SSHAuthentication = "" }),
	} {
		if err := store.Create(ctx, a); err != nil {
			t.Fatal(err)
		}
		if got, err := store.Get(ctx, a.ID); err != nil || got.SSHAuthentication != want {
			t.Fatalf("Get: %+v, %v; want %s", got, err, want)
		}
		listed := ""
		for page := 1; listed == ""; page++ {
			items, _, err := store.List(ctx, page, 100)
			if err != nil || len(items) == 0 {
				t.Fatalf("not listed: %v", err)
			}
			for _, i := range items {
				if i.ID == a.ID {
					listed = i.SSHAuthentication
				}
			}
		}
		if listed != want {
			t.Fatalf("List: %q, want %s", listed, want)
		}
	}
	for name, change := range map[string]func(*domain.PrivilegedAccount){
		"an unknown way":           func(a *domain.PrivilegedAccount) { a.SSHAuthentication = "agent" },
		"a screen":                 func(a *domain.PrivilegedAccount) { a.Protocol = "vnc" },
		"a rotation":               func(a *domain.PrivilegedAccount) { a.RotationPolicy = domain.RotationPostUse },
		"a reconciliation account": func(a *domain.PrivilegedAccount) { a.ReconciliationAccountID = "acc_other" },
	} {
		if err := store.Create(ctx, account(change)); err == nil {
			t.Errorf("%s was stored", name)
		}
	}
}

func TestPostgresStore_CommandPolicyRoundTripsAndCanBeCleared(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	id := uniqueID("command_policy")
	if err := store.Create(ctx, &domain.PrivilegedAccount{ID: id, Name: id, Username: "root", TargetHost: id + ":22", Protocol: "ssh", RotationPolicy: domain.RotationManual}); err != nil {
		t.Fatal(err)
	}
	none := cmdpolicy.Policy{Rules: []cmdpolicy.Rule{}, Otherwise: cmdpolicy.Allow}
	want := cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "systemctl stop", Outcome: cmdpolicy.Deny}, {Command: "passwd", Outcome: cmdpolicy.Alert}, {Command: "ls", Outcome: cmdpolicy.Allow}}, Otherwise: cmdpolicy.Deny}
	check := func(want cmdpolicy.Policy) {
		t.Helper()
		got, err := store.Get(ctx, id)
		if err != nil || !reflect.DeepEqual(got.CommandPolicy, want) {
			t.Fatalf("Get: %+v, %v; want %+v", got, err, want)
		}
		_, total, err := store.List(ctx, 1, 1)
		if err != nil {
			t.Fatal(err)
		}
		listed, _, err := store.List(ctx, 1, total+10)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range listed {
			if a.ID == id && reflect.DeepEqual(a.CommandPolicy, want) {
				return
			}
		}
		t.Fatalf("List does not give the policy of %s", id)
	}
	check(none)
	if err := store.SetCommandPolicy(ctx, id, want); err != nil {
		t.Fatal(err)
	}
	check(want)
	if err := store.SetCommandPolicy(ctx, id, none); err != nil {
		t.Fatal(err)
	}
	check(none)
	if err := store.SetCommandPolicy(ctx, "missing-account", none); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown account: %v", err)
	}
	for _, invalid := range []string{`{}`, `{"rules":[]}`, `{"rules":null,"otherwise":"deny"}`, `{"rules":[` + strings.Repeat(`{},`, 64) + `{}],"otherwise":"allow"}`} {
		if _, err := db.ExecContext(ctx, `UPDATE privileged_accounts SET command_policy=$1::jsonb WHERE id=$2`, invalid, id); err == nil {
			t.Errorf("the database accepts %.60s", invalid)
		}
	}
	// A policy written by a later version is never read as no policy.
	if _, err := db.ExecContext(ctx, `UPDATE privileged_accounts SET command_policy='{"rules":[{"command":"reboot","outcome":"later"}],"otherwise":"allow"}' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if got, err := store.Get(ctx, id); !errors.Is(err, cmdpolicy.ErrInvalidPolicy) {
		t.Errorf("a policy this version does not know: %+v, %v", got, err)
	}
	if err := store.SetCommandPolicy(ctx, id, none); err != nil { // for the other tests that list
		t.Fatal(err)
	}
}

// ADR-0237: a database account keeps its database and its mode; the schema refuses the mixtures.
func TestPostgresStore_DatabaseAccount_RoundTripsAndIsConstrained(t *testing.T) {
	db := testDB(t)
	store, ctx := infrastructure.NewPostgresStore(db), context.Background()
	account := func(change func(*domain.PrivilegedAccount)) *domain.PrivilegedAccount {
		id := uniqueID("acc")
		a := &domain.PrivilegedAccount{ID: id, Name: id, Username: "reader", TargetHost: id + ":5432", Protocol: domain.ProtocolPostgreSQL, RotationPolicy: domain.RotationManual, DatabaseName: "Sales 2026"}
		change(a)
		return a
	}
	a := account(func(*domain.PrivilegedAccount) {})
	if err := store.Create(ctx, a); err != nil {
		t.Fatal(err)
	}
	check := func(mode string) {
		t.Helper()
		got, err := store.Get(ctx, a.ID)
		if err != nil || got.DatabaseName != "Sales 2026" || got.DatabaseMode != mode {
			t.Fatalf("Get: %+v, %v", got, err)
		}
		for page := 1; ; page++ {
			items, _, err := store.List(ctx, page, 100)
			if err != nil || len(items) == 0 {
				t.Fatalf("not listed: %v", err)
			}
			for _, i := range items {
				if i.ID == a.ID {
					if i.DatabaseName != "Sales 2026" || i.DatabaseMode != mode {
						t.Fatalf("List: %+v", i)
					}
					return
				}
			}
		}
	}
	check(domain.DatabaseReadOnly)
	if err := store.SetDatabaseMode(ctx, a.ID, domain.DatabaseReadWrite); err != nil {
		t.Fatal(err)
	}
	check(domain.DatabaseReadWrite)
	if err := store.SetTLSPin(ctx, a.ID, strings.Repeat("a", 64), "db.internal"); err != nil {
		t.Fatalf("a database server cannot be pinned: %v", err)
	}
	if err := store.SetDatabaseMode(ctx, a.ID, "admin"); err == nil {
		t.Error("an unknown mode was stored")
	}
	if err := store.SetDatabaseMode(ctx, uniqueID("none"), domain.DatabaseReadOnly); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("an unknown account: %v", err)
	}
	// ADR-0240: the creator of session accounts, and the records of the same user on the same server.
	same := account(func(a *domain.PrivilegedAccount) {})
	same.TargetHost = strings.ToUpper(a.TargetHost)
	pinned, other := account(func(a *domain.PrivilegedAccount) {}), account(func(a *domain.PrivilegedAccount) {})
	someone := account(func(a *domain.PrivilegedAccount) { a.Username = "someone" })
	someone.TargetHost = a.TargetHost
	pin := hex.EncodeToString([]byte(uniqueID("p")))
	pin = (pin + strings.Repeat("0", 64))[:64]
	for _, record := range []*domain.PrivilegedAccount{same, pinned, other, someone} {
		if err := store.Create(ctx, record); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{a.ID, pinned.ID} {
		if err := store.SetTLSPin(ctx, id, pin, "db.internal"); err != nil {
			t.Fatal(err)
		}
	}
	creators := func(want ...*domain.PrivilegedAccount) {
		t.Helper()
		for _, record := range []*domain.PrivilegedAccount{same, pinned, other, someone} {
			stored, err := store.Get(ctx, record.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := store.IsDatabaseCreator(ctx, stored); err != nil || got != slices.Contains(want, record) {
				t.Errorf("%s: a creator %v, %v", record.TargetHost, got, err)
			}
		}
	}
	creators()
	for _, profile := range []string{"", strings.Repeat("a", 64)} {
		if err := store.SetDatabasePerSession(ctx, a.ID, profile); err == nil {
			t.Errorf("the profile %q was stored", profile)
		}
	}
	if err := store.SetDatabasePerSession(ctx, a.ID, "app_ro"); err != nil {
		t.Fatal(err)
	}
	if got, err := store.Get(ctx, a.ID); err != nil || got.DatabaseIdentity != domain.DatabasePerSession || got.DatabaseProfile != "app_ro" {
		t.Fatalf("%+v, %v", got, err)
	}
	if got, err := store.Get(ctx, same.ID); err != nil || got.DatabaseIdentity != domain.DatabaseShared || got.DatabaseProfile != "" {
		t.Fatalf("%+v, %v", got, err)
	}
	creators(same, pinned)
	if err := store.Disable(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	creators(same, pinned)
	if err := store.SetDatabasePerSession(ctx, a.ID, "app_rw"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a disabled account: %v", err)
	}
	mysql := account(func(a *domain.PrivilegedAccount) {
		a.Protocol, a.DatabaseName = domain.ProtocolMySQL, strings.Repeat("é", 64)
	})
	if err := store.Create(ctx, mysql); err != nil {
		t.Fatal(err)
	}
	if err := store.SetDatabasePerSession(ctx, mysql.ID, "app_ro"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a MySQL account became a creator: %v", err)
	}
	if err := store.SetTLSPin(ctx, mysql.ID, strings.Repeat("a", 64), "db.internal"); err != nil {
		t.Fatalf("a MySQL server cannot be pinned: %v", err)
	}
	sqlserver := account(func(a *domain.PrivilegedAccount) {
		a.Protocol, a.DatabaseName = domain.ProtocolSQLServer, strings.Repeat("é", 128)
	})
	if err := store.Create(ctx, sqlserver); err != nil {
		t.Fatal(err)
	}
	if err := store.SetTLSPin(ctx, sqlserver.ID, strings.Repeat("a", 64), "db.internal"); err != nil {
		t.Fatalf("a SQL Server cannot be pinned: %v", err)
	}
	mongo := account(func(a *domain.PrivilegedAccount) { a.Protocol, a.DatabaseName = domain.ProtocolMongoDB, "sales-2026" })
	if err := store.Create(ctx, mongo); err != nil {
		t.Fatal(err)
	}
	if err := store.SetTLSPin(ctx, mongo.ID, strings.Repeat("a", 64), "db.internal"); err != nil {
		t.Fatalf("a MongoDB server cannot be pinned: %v", err)
	}
	redis := account(func(a *domain.PrivilegedAccount) { a.Protocol, a.DatabaseName = domain.ProtocolRedis, "15" })
	if err := store.Create(ctx, redis); err != nil {
		t.Fatal(err)
	}
	if err := store.SetTLSPin(ctx, redis.ID, strings.Repeat("a", 64), "db.internal"); err != nil {
		t.Fatalf("a Redis server cannot be pinned: %v", err)
	}
	if err := store.SetDatabaseMode(ctx, redis.ID, domain.DatabaseReadWrite); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*domain.PrivilegedAccount){
		"129 characters on SQL Server": func(a *domain.PrivilegedAccount) {
			a.Protocol, a.DatabaseName = domain.ProtocolSQLServer, strings.Repeat("a", 129)
		},
		"nothing on SQL Server":  func(a *domain.PrivilegedAccount) { a.Protocol, a.DatabaseName = domain.ProtocolSQLServer, "" },
		"a dot on MongoDB":       func(a *domain.PrivilegedAccount) { a.Protocol, a.DatabaseName = domain.ProtocolMongoDB, "a.b" },
		"a backslash on MongoDB": func(a *domain.PrivilegedAccount) { a.Protocol, a.DatabaseName = domain.ProtocolMongoDB, `a\b` },
		"two lines on MongoDB":   func(a *domain.PrivilegedAccount) { a.Protocol, a.DatabaseName = domain.ProtocolMongoDB, "a\n" },
		"64 bytes on MongoDB": func(a *domain.PrivilegedAccount) {
			a.Protocol, a.DatabaseName = domain.ProtocolMongoDB, strings.Repeat("a", 64)
		},
		"nothing on MongoDB":     func(a *domain.PrivilegedAccount) { a.Protocol, a.DatabaseName = domain.ProtocolMongoDB, "" },
		"a name on Redis":        func(a *domain.PrivilegedAccount) { a.Protocol, a.DatabaseName = domain.ProtocolRedis, "sales" },
		"01 on Redis":            func(a *domain.PrivilegedAccount) { a.Protocol, a.DatabaseName = domain.ProtocolRedis, "01" },
		"two lines on Redis":     func(a *domain.PrivilegedAccount) { a.Protocol, a.DatabaseName = domain.ProtocolRedis, "1\n" },
		"no database on Redis":   func(a *domain.PrivilegedAccount) { a.Protocol, a.DatabaseName = domain.ProtocolRedis, "" },
		"64 bytes on PostgreSQL": func(a *domain.PrivilegedAccount) { a.DatabaseName = strings.Repeat("é", 32) },
		"65 characters on MySQL": func(a *domain.PrivilegedAccount) {
			a.Protocol, a.DatabaseName = domain.ProtocolMySQL, strings.Repeat("é", 65)
		},
		"no database on MySQL":   func(a *domain.PrivilegedAccount) { a.Protocol, a.DatabaseName = domain.ProtocolMySQL, "" },
		"no database":            func(a *domain.PrivilegedAccount) { a.DatabaseName = "" },
		"a database on a screen": func(a *domain.PrivilegedAccount) { a.Protocol = "vnc" },
		"writing on a screen": func(a *domain.PrivilegedAccount) {
			a.Protocol, a.DatabaseName, a.DatabaseMode = "vnc", "", domain.DatabaseReadWrite
		},
	} {
		if err := store.Create(ctx, account(change)); err == nil {
			t.Errorf("%s was stored", name)
		}
	}
}

// ADR-0238: a Kubernetes account keeps its cluster and its container; the schema refuses the mixtures.
func TestPostgresStore_KubernetesAccount_RoundTripsAndIsConstrained(t *testing.T) {
	db := testDB(t)
	store, ctx := infrastructure.NewPostgresStore(db), context.Background()
	target, err := kubetarget.Target{Authority: kubetest.New(t, true).PEM, ServerName: "k8s.internal", Namespace: "shop", Pod: "web-0", Container: "app", Command: []string{"/bin/bash", "-l"}}.Normalized()
	if err != nil {
		t.Fatal(err)
	}
	account := func(protocol string, target *kubetarget.Target) *domain.PrivilegedAccount {
		id := uniqueID("acc")
		return &domain.PrivilegedAccount{ID: id, Name: id, Username: "bastion", TargetHost: id + ":6443", Protocol: protocol, RotationPolicy: domain.RotationManual, Kubernetes: target}
	}
	a := account(domain.ProtocolKubernetes, &target)
	if err := store.Create(ctx, a); err != nil {
		t.Fatal(err)
	}
	check := func(want kubetarget.Target) {
		t.Helper()
		if got, err := store.Get(ctx, a.ID); err != nil || got.Kubernetes == nil || !reflect.DeepEqual(*got.Kubernetes, want) {
			t.Fatalf("Get: %+v, %v", got, err)
		}
		for page := 1; ; page++ {
			items, _, err := store.List(ctx, page, 100)
			if err != nil || len(items) == 0 {
				t.Fatalf("not listed: %v", err)
			}
			for _, i := range items {
				if i.ID == a.ID {
					if i.Kubernetes == nil || !reflect.DeepEqual(*i.Kubernetes, want) {
						t.Fatalf("List: %+v", i)
					}
					return
				}
			}
		}
	}
	check(target)
	// Each setting leaves the other as it is: two administrators at once never undo each other.
	target.NodeAccess = true
	if err := store.SetKubernetesNodeAccess(ctx, a.ID, true); err != nil {
		t.Fatal(err)
	}
	check(target)
	target.Authority, target.ServerName = kubetest.New(t, true).PEM, "other.internal"
	if err := store.SetKubernetesAuthority(ctx, a.ID, target.Authority, target.ServerName); err != nil {
		t.Fatal(err)
	}
	check(target)
	target.NodeAccess = false
	if err := store.SetKubernetesNodeAccess(ctx, a.ID, false); err != nil {
		t.Fatal(err)
	}
	check(target)
	if err := store.SetKubernetesNodeAccess(ctx, uniqueID("none"), true); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("an unknown account: %v", err)
	}
	if err := store.Create(ctx, account(domain.ProtocolKubernetes, nil)); err == nil {
		t.Error("a Kubernetes account without a cluster was stored")
	}
	if err := store.Create(ctx, account("ssh", &target)); err == nil {
		t.Error("an SSH account with a cluster was stored")
	}
}

// ADR-0127: of all those who would settle a pending version, one holds it; released or past its lease,
// its account is due whatever its policy, and says since when its rotation is unconfirmed.
func TestPostgresStore_APendingVersionIsHeldByOne(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	id := fmt.Sprintf("acc_held_%d", time.Now().UnixNano())
	if err := store.Create(ctx, &domain.PrivilegedAccount{ID: id, Name: id, Username: "u", TargetHost: "h:22", Protocol: "ssh", RotationPolicy: domain.RotationManual, Owner: "Équipe bases"}); err != nil {
		t.Fatal(err)
	}
	if p, err := store.TakePending(ctx, id); p != nil || err != nil {
		t.Fatalf("nothing is pending: %+v %v", p, err)
	}
	_ = store.AddVersion(ctx, &domain.SecretVersion{ID: id + "-v1", PrivilegedAccountID: id, EncryptedMaterial: []byte("v1"), EncryptionKeyID: "k", Version: 1})
	if err := store.AddPending(ctx, &domain.SecretVersion{ID: id + "-v2", PrivilegedAccountID: id, EncryptedMaterial: []byte("v2"), EncryptionKeyID: "k", Version: 2}); err != nil {
		t.Fatal(err)
	}
	due := func() bool {
		t.Helper()
		list, err := store.ListDueForRotation(ctx, time.Now(), time.Hour, 1_000_000, false)
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(list, func(a *domain.PrivilegedAccount) bool { return a.ID == id })
	}
	check := func(when string, unconfirmed bool) {
		t.Helper()
		a, err := store.Get(ctx, id)
		if err != nil || (a.RotationUnconfirmedSince != nil) != unconfirmed || a.Owner != "Équipe bases" {
			t.Fatalf("%s: %v, unconfirmed since %v, owner %q", when, err, a.RotationUnconfirmedSince, a.Owner)
		}
		if due() != unconfirmed {
			t.Fatalf("%s: due %v, want %v", when, !unconfirmed, unconfirmed)
		}
	}
	check("held by the rotation that wrote it", false)
	if _, err := store.TakePending(ctx, id); !errors.Is(err, domain.ErrRotationInProgress) {
		t.Fatalf("taken from the rotation that holds it: %v", err)
	}
	if err := store.ReleasePending(ctx, id, 2); err != nil {
		t.Fatal(err)
	}
	check("released", true)

	const takers = 8
	taken := make(chan bool, takers)
	for range takers {
		go func() {
			p, err := store.TakePending(ctx, id)
			taken <- err == nil && p != nil && p.Version == 2 && string(p.EncryptedMaterial) == "v2"
		}()
	}
	n := 0
	for range takers {
		if <-taken {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d hold the version at once, want 1", n)
	}
	check("taken", false)
	if _, err := db.ExecContext(ctx, `UPDATE vault_secrets SET rotation_held_until = now() - interval '1 second' WHERE id = $1`, id+"-v2"); err != nil {
		t.Fatal(err)
	}
	check("past its lease", true) // a Vault that died during a rotation
	if ok, err := store.ClaimRotation(ctx, id, time.Now(), time.Hour); err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	if due() {
		t.Fatal("due again at once")
	}
	if p, err := store.TakePending(ctx, id); err != nil || p == nil {
		t.Fatalf("a lease that ended holds still: %v", err)
	}
	if err := store.DiscardPending(ctx, id, 2); err != nil {
		t.Fatal(err)
	}
	check("settled", false)

	if err := store.SetOwner(ctx, id, ""); err != nil {
		t.Fatal(err)
	}
	if a, _ := store.Get(ctx, id); a.Owner != "" {
		t.Fatalf("owner %q", a.Owner)
	}
	if err := store.SetOwner(ctx, id+"-none", "x"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("an unknown account: %v", err)
	}
	if err := store.SetOwner(ctx, id, strings.Repeat("a", domain.MaxOwnerLength+1)); err == nil {
		t.Fatal("the database takes an owner that is too long")
	}
}
