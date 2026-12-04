package integration_test

// The cost of an operator's catalogue (ADR-0161 § 1), measured on real processes: the Vault on a
// real PostgreSQL, a real Authorization Service, N active accounts. Opt-in: it writes N rows and
// is a measurement, not a check run on every build.
//
//	USABLE_ACCOUNTS_MEASURE=5000 TEST_DATABASE_URL=… go test ./test/integration -run TestMeasure_UsableAccounts -v

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"testing"
	"time"
)

func TestMeasure_UsableAccounts(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("USABLE_ACCOUNTS_MEASURE"))
	dsn := os.Getenv("TEST_DATABASE_URL")
	if n <= 0 || dsn == "" {
		t.Skip("USABLE_ACCOUNTS_MEASURE and TEST_DATABASE_URL not both set — opt-in measurement")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	root := repoRoot(t)
	audit := startService(t, root, buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-measure"), "18471")
	authz := startService(t, root, buildBinary(t, root, "./services/access/authorization/cmd/authorization", "authz-measure"), "18472")
	vault := startService(t, root, buildBinary(t, root, "./services/vault/password-vault/cmd/password-vault", "vault-measure"), "18473",
		"AUTHORIZATION_URL="+authz.baseURL, "DATABASE_URL="+dsn, "KMS_KEY_HEX="+testKMSKeyHex(t), "SKIP_DEMO_SEED=1", "AUDIT_URL="+audit.baseURL)
	// dba may open a session on every account: the catalogue stops at 500. narrow may open one on
	// the last ten: every account is asked about, the worst case.
	authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "dba", "vault:account:*", "allow")
	authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "narrow", fmt.Sprintf("vault:account:measure_%05d*", n/10-1), "allow")

	clean := func() { _, _ = db.Exec(`DELETE FROM privileged_accounts WHERE id LIKE 'measure\_%'`) }
	clean()
	t.Cleanup(clean)
	if _, err := db.Exec(`INSERT INTO privileged_accounts (id, name, username, target_host, protocol, rotation_policy)
		SELECT 'measure_' || lpad(i::text, 6, '0'), 'm' || i, 'root', '10.' || (i / 65536) || '.' || ((i / 256) % 256) || '.' || (i % 256) || ':22', 'ssh', 'manual'
		FROM generate_series(1, $1) AS i`, n); err != nil {
		t.Fatal(err)
	}
	var active int
	_ = db.QueryRow(`SELECT count(*) FROM privileged_accounts WHERE disabled_at IS NULL`).Scan(&active)

	for i := 0; i < 6; i++ {
		role := []string{"dba", "narrow"}[i%2]
		start := time.Now()
		resp, err := http.Get(vault.baseURL + "/vault/v1/usable-accounts?actorRoles=" + role)
		if err != nil {
			t.Fatal(err)
		}
		var body struct {
			Accounts  []json.RawMessage `json:"accounts"`
			Truncated bool              `json:"truncated"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&body)
		resp.Body.Close()
		elapsed := time.Since(start)
		t.Logf("%s, run %d: %d active accounts → status %d, %d returned, truncated %v, in %s", role, i/2+1, active, resp.StatusCode, len(body.Accounts), body.Truncated, elapsed.Round(time.Millisecond))
		if active > 5000 {
			if resp.StatusCode != http.StatusUnprocessableEntity {
				t.Fatalf("over the scan bound: %d, want 422", resp.StatusCode)
			}
			continue
		}
		if role == "narrow" {
			if resp.StatusCode != http.StatusOK || len(body.Accounts) != 10 {
				t.Fatalf("narrow: status %d, %d accounts, want the last 10", resp.StatusCode, len(body.Accounts))
			}
			continue
		}
		if resp.StatusCode != http.StatusOK || len(body.Accounts) != min(active, 500) || body.Truncated != (active > 500) {
			t.Fatal(fmt.Sprintf("status %d, %d accounts, truncated %v", resp.StatusCode, len(body.Accounts), body.Truncated))
		}
	}
}
