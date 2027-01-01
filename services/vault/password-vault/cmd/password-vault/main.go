// Command password-vault runs the Password Vault service (docs/architecture/system-overview.md).
//
// SANDBOX NOTE: serves HTTP/JSON rather than gRPC — see
// internal/interfaces/http.go and /NOTES_SANDBOX.md.
package main

import (
	"context"
	"crypto/x509"
	"database/sql"
	"errors"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/buildinfo"
	"github.com/openbastion/openbastion/pkg/command"
	"github.com/openbastion/openbastion/pkg/dbpool"
	"github.com/openbastion/openbastion/pkg/hostkey/sshcert"
	"github.com/openbastion/openbastion/pkg/kubetarget"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/processsecurity"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/pkg/transit"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/infrastructure"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/interfaces"

	"golang.org/x/crypto/ssh"
)

func mustEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func runService() {
	if err := processsecurity.HardenSecretProcess(); err != nil {
		log.Fatalf("password-vault: secret-process hardening: %v", err)
	}
	// The version it was built as (ADR-0063): the first line of its log.
	log.Printf("password-vault %s", buildinfo.String())
	// Mutual TLS is required unless INTERNAL_TLS=disabled (ADR-0010).
	rt, err := mtls.Setup(mtls.PasswordVault)
	if err != nil {
		log.Fatalf("%v", err)
	}

	listen, err := rt.ListenFromEnv("8081")
	if err != nil {
		log.Fatalf("%v", err)
	}
	authorizationURL := mustEnv("AUTHORIZATION_URL", rt.DefaultAddress(mtls.Authorization, "127.0.0.1:8083"))
	dsn := os.Getenv("DATABASE_URL")
	kmsKeyHex := os.Getenv("KMS_KEY_HEX")

	kms, openBao := keyring(dsn, kmsKeyHex)

	var poolDB *sql.DB
	var poolConfig dbpool.Config
	var accounts domain.AccountRepository
	var secrets domain.SecretRepository
	var scopes domain.ScopeRepository
	var made domain.SessionAccountRepository
	var declared domain.TargetDeclarationRepository

	if dsn != "" {
		ctx := context.Background()
		config, err := dbpool.ParseEnv(os.LookupEnv)
		if err != nil {
			log.Fatalf("password-vault: database pool configuration: %v", err)
		}
		db, err := infrastructure.OpenPostgresWithPoolConfig(ctx, dsn, config)
		if err != nil {
			log.Fatalf("postgres: %v", err)
		}
		poolDB, poolConfig = db, config
		store := infrastructure.NewPostgresStore(db)
		accounts, secrets, scopes, made, declared = store, store, store, store, store
		log.Printf("password-vault: using PostgreSQL at %s", redactDSN(dsn))
	} else {
		store := infrastructure.NewInMemoryStore()
		accounts, secrets, scopes, made, declared = store, store, store, store, store
		log.Printf("password-vault: DATABASE_URL not set, using in-memory storage (dev/test only)")
	}

	authorization, err := rt.Upstream(mtls.Authorization, authorizationURL)
	if err != nil {
		log.Fatalf("password-vault: %v", err)
	}
	authz := &infrastructure.AuthorizationHTTPClient{BaseURL: authorization.BaseURL, Client: authorization.Client}
	svc := application.NewVaultService(accounts, secrets, scopes, kms, authz)

	// Rotation reaches the target (ADR-0037): the Vault logs in over SSH with the account's
	// reconciliation account, and writes every rotation to the audit — before it touches the
	// target, fail-closed.
	auditURL := mustEnv("AUDIT_URL", rt.DefaultAddress(mtls.AuditService, "127.0.0.1:8082"))
	auditService, err := rt.Upstream(mtls.AuditService, auditURL)
	if err != nil {
		log.Fatalf("password-vault: %v", err)
	}
	// The addresses a target may have (ADR-0222): a value it cannot read stops the Vault.
	targetPolicy, err := targetdial.PolicyFromEnv(os.Getenv)
	if err != nil {
		log.Fatalf("password-vault: %v", err)
	}
	log.Printf("password-vault: target addresses: exceptions %s (TARGET_ALLOWED_CIDRS), also refused %s (TARGET_DENIED_CIDRS), services of the cluster %s (TARGET_CLUSTER_SERVICES)", targetPolicy.Allowed(), targetPolicy.Denied(), targetPolicy.Services())
	audit := &infrastructure.AuditHTTPClient{BaseURL: auditService.BaseURL, Client: auditService.Client}
	sites, err := agentlink.SitesFromEnv(rt, os.Getenv)
	if err != nil {
		log.Fatalf("password-vault: %v — refusing to start", err)
	}
	log.Printf("password-vault: the targets of remote sites are reached: %t (AGENT_CONTROL_URL)", sites != nil)
	svc.WithSites(sites != nil)
	svc.WithRotation(infrastructure.SSHTargetChanger{Policy: targetPolicy, Sites: sites}, audit)
	targetDiscovery(svc, declared, targetPolicy)
	if roots := databaseRoots(); roots != nil {
		svc.WithPerSessionAccounts(infrastructure.PostgresCreators{Roots: roots, Policy: targetPolicy, Sites: sites, Unknown: made.UnknownSessionRoles}, made)
		go removeSessionAccounts(svc)
		log.Print("password-vault: DATABASE_PER_SESSION_ACCOUNTS=true: a PostgreSQL account can create one account for each session (ADR-0240)")
	} else if left, err := made.CountSessionAccounts(context.Background()); err != nil {
		log.Fatalf("password-vault: the session accounts left on the databases could not be read: %v", err)
	} else if left > 0 {
		log.Printf("password-vault: ALERT %d session account(s) are written down and may still exist on the databases: with DATABASE_PER_SESSION_ACCOUNTS off, nothing removes them (ADR-0240)", left)
	}
	go targetPolicy.Announce(context.Background(), func(ctx context.Context, details map[string]string) error {
		return audit.EmitEventWithDetails(ctx, "", "vault.target_policy_loaded", "service", "password-vault", details, true)
	}, func(format string, args ...any) { log.Printf("password-vault: "+format, args...) })

	// Scheduled accounts rotate when due (ADR-0040): a sweep, no switch to turn it off; within
	// ROTATION_WINDOW_UTC if set, and failures in a row raise an alert to the audit (ADR-0041).
	window, err := application.ParseRotationWindow(os.Getenv("ROTATION_WINDOW_UTC"))
	if err != nil {
		log.Fatalf("password-vault: ROTATION_WINDOW_UTC: %v", err)
	}
	alertAfter := boundedIntEnv("ROTATION_ALERT_AFTER_FAILURES", application.DefaultRotationAlertAfter, 1, application.MaxRotationAlertAfter)
	if _, err := svc.WithRotationSchedule(window, alertAfter); err != nil {
		log.Fatalf("password-vault: %v", err)
	}
	sweep := boundedIntEnv("ROTATION_SWEEP_SECONDS", 300, 1, 86400)
	go rotateEvery(svc, time.Duration(sweep)*time.Second)
	log.Printf("password-vault: scheduled accounts that are due are rotated every %ds, %s (at most %d a sweep; one that failed waits %s; %d failures in a row write vault.rotation_overdue)",
		sweep, window, application.RotationsPerSweep, application.RotationRetryAfter, alertAfter)

	// What an earlier key still protects is re-sealed under the current one (ADR-0055).
	if previous := kms.PreviousKeyIDs(); len(previous) > 0 {
		every := boundedIntEnv("KEY_REWRAP_SWEEP_SECONDS", 60, 1, 3600)
		go rewrapEvery(svc, time.Duration(every)*time.Second, previous)
		log.Printf("password-vault: secrets under %s are re-sealed under %s, %d a batch, every %ds", strings.Join(previous, ", "), kms.KeyID(), application.RewrapBatch, every)
	}

	sshAuthority(svc, openBao)

	if os.Getenv("SKIP_DEMO_SEED") == "" {
		seedDemo(svc)
	}

	srv := interfaces.NewHTTPServer(svc)
	// Under mutual TLS, who redeems a scope is whoever the certificate says.
	srv.CallerFromCertificate = rt.Enabled()
	log.Printf("password-vault listening on %s (HTTP/JSON — see /NOTES_SANDBOX.md)", listen)
	log.Printf("  -> authorization: %s", authorizationURL)
	log.Printf("  -> audit:         %s (rotations; the targets are reached over SSH, their pinned host keys verified — ADR-0037, ADR-0039)", auditURL)
	if poolDB != nil {
		srv.WithMetrics(dbpool.MetricsHandler("password-vault", poolDB, poolConfig))
		log.Printf("password-vault: PostgreSQL pool max_open=%d max_idle=%d", poolConfig.MaxOpenConns, poolConfig.MaxIdleConns)
	}
	if poolDB != nil {
		// A right that may be gone is told to the Session Broker, which asks again (ADR-0223 §4). It is
		// not needed to start nor to answer: its sweep finds the same thing later.
		broker, err := rt.Upstream(mtls.SessionBroker, mustEnv("SESSION_BROKER_URL", rt.DefaultAddress(mtls.SessionBroker, "127.0.0.1:8084")))
		if err != nil {
			log.Fatalf("password-vault: %v", err)
		}
		go infrastructure.Changes.Run(context.Background(), poolDB, broker.Client, broker.BaseURL)
		log.Printf("password-vault: changes of access are told to the Session Broker at %s (ADR-0223)", broker.Address)
	}
	routes := srv.Routes()
	log.Fatal(rt.ListenAndServe(listen, routes, interfaces.CallerRules()))
}

// seedDemo creates the demonstration account. It is fictitious: its pinned host key (ADR-0039) is one
// whose private half was thrown away, so no machine can ever be sent this secret. No account is created
// without the audit (ADR-0242), which a hand-started stack may start after the Vault: it is asked again
// for a minute, without holding the service.
func seedDemo(svc *application.VaultService) {
	seed := func() error {
		return svc.OnboardPinned(context.Background(), []string{"vault-admin"}, application.OnboardInput{
			ID: "acc_demo", Name: "prod-db-01-root", Username: "root", TargetHost: "10.0.4.12:22", Protocol: "ssh",
			Policy: domain.RotationPostUse, InitialSecret: []byte("demo-only-do-not-use-in-prod"), HostKey: demoHostKey,
		})
	}
	err := seed()
	if err == nil {
		return
	}
	go func() {
		for range 20 {
			if !errors.Is(err, application.ErrAuditUnavailable) && !errors.Is(err, application.ErrAuthorizationUnavailable) {
				break
			}
			time.Sleep(3 * time.Second)
			if err = seed(); err == nil {
				return
			}
		}
		log.Printf("demo seed skipped (non-fatal): %v", err)
	}()
}

func redactDSN(dsn string) string {
	at := -1
	for i, c := range dsn {
		if c == '@' {
			at = i
		}
	}
	if at == -1 {
		return dsn
	}
	return "***@" + dsn[at+1:]
}

// demoHostKey is the pinned host key of the demonstration account: its private key was
// discarded when it was generated, so it identifies no machine.
const demoHostKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIC+pXuNMSq8lVqUNZ0A+gFlXPmbP+09vCp5Y/mHuzYpS"

// databaseRoots are the authorities of the databases where the Vault creates accounts for sessions
// (ADR-0240); nil, the default: it creates none. The system's authorities are never used.
func databaseRoots() *x509.CertPool {
	switch v := os.Getenv("DATABASE_PER_SESSION_ACCOUNTS"); v {
	case "", "false":
		return nil
	case "true":
	default:
		log.Fatalf("password-vault: DATABASE_PER_SESSION_ACCOUNTS is true or false, got %q", v)
	}
	pem, err := os.ReadFile(os.Getenv("TARGET_TLS_ROOTS_FILE"))
	if err != nil {
		log.Fatalf("password-vault: DATABASE_PER_SESSION_ACCOUNTS needs TARGET_TLS_ROOTS_FILE, the PEM authorities of the databases: %v", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		log.Fatal("password-vault: TARGET_TLS_ROOTS_FILE contains no usable PEM certificate")
	}
	return roots
}

func boundedIntEnv(name string, def, min, max int) int {
	v := os.Getenv(name)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < min || n > max {
		log.Fatalf("password-vault: %s must be a number between %d and %d, got %q", name, min, max, v)
	}
	return n
}

// sessionAccountSweep is how often what is left to remove is looked at: one indexed query when nothing is.
const sessionAccountSweep = 10 * time.Second

// removeSessionAccounts removes the accounts of sessions whose removal is due (ADR-0240).
func removeSessionAccounts(svc *application.VaultService) {
	for ; ; time.Sleep(sessionAccountSweep) {
		removed, failed, err := svc.RemoveDueSessionAccounts(context.Background())
		if removed > 0 || failed > 0 {
			log.Printf("password-vault: accounts of past sessions: %d removed, %d still to be", removed, failed)
		}
		if err != nil {
			log.Printf("password-vault: the accounts of past sessions could not be read: %v", err)
		}
	}
}

// rotateEvery runs one sweep of scheduled rotations every interval, each bounded in time.
func rotateEvery(svc *application.VaultService, every time.Duration) {
	for range time.Tick(every) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		res, err := svc.RotateDue(ctx)
		cancel()
		if res.Rotated > 0 || res.Failed > 0 || res.Reconciled > 0 {
			log.Printf("password-vault: scheduled rotations: %d rotated, %d reconciled, %d failed", res.Rotated, res.Reconciled, res.Failed)
		}
		if err != nil {
			log.Printf("password-vault: the scheduled rotation sweep stopped: %v", err)
		}
	}
}

// targetDiscovery reads which namespaces may declare targets (ADR-0242): none by default. A value it
// cannot read stops the Vault.
func targetDiscovery(svc *application.VaultService, declared domain.TargetDeclarationRepository, policy targetdial.Policy) {
	namespaces, err := kubetarget.ParseNamespaces(os.Getenv("TARGET_DISCOVERY_NAMESPACES"))
	if err != nil {
		log.Fatalf("password-vault: TARGET_DISCOVERY_NAMESPACES: %v", err)
	}
	address, authorityFile, serverName := os.Getenv("TARGET_DISCOVERY_CLUSTER_ADDRESS"), os.Getenv("TARGET_DISCOVERY_CLUSTER_CA_FILE"), os.Getenv("TARGET_DISCOVERY_CLUSTER_SERVER_NAME")
	var cluster *application.DeclaredCluster
	if address != "" || authorityFile != "" || serverName != "" {
		authority, err := os.ReadFile(authorityFile)
		if err != nil {
			log.Fatalf("password-vault: TARGET_DISCOVERY_CLUSTER_CA_FILE: %v", err)
		}
		if cluster, err = application.NormalizeDeclaredCluster(application.DeclaredCluster{Address: address, Authority: string(authority), ServerName: serverName}); err != nil {
			log.Fatalf("password-vault: TARGET_DISCOVERY_CLUSTER_ADDRESS, _CA_FILE and _SERVER_NAME: %v", err)
		}
	}
	if len(namespaces) == 0 {
		return
	}
	svc.WithTargetDiscovery(application.TargetDiscovery{Declarations: declared, Namespaces: namespaces, Refused: policy.Check, Service: policy.ClusterService, OpensHost: policy.OpensHost, Cluster: cluster})
	log.Printf("password-vault: targets may be declared by the namespaces %s, pods included: %t (TARGET_DISCOVERY_NAMESPACES); an administrator adopts each one", strings.Join(namespaces, ", "), cluster != nil)
}

// keyring builds what seals the secrets (ADR-0049). With Transit configured (TRANSIT_ADDR,
// TRANSIT_KEY, and TRANSIT_TOKEN_FILE or AppRole, ADR-0058), new secrets are sealed under it, after a real round trip
// proves the key and the token work; KMS_KEY_HEX, if still given, opens what was sealed before
// and seals nothing. Without Transit, KMS_KEY_HEX is the key, as before — required with a
// database: a random per-process key would make every secret unreadable after a restart.
// The Transit client is returned too, nil without one: it also reaches the SSH authority (ADR-0226).
func keyring(dsn, kmsKeyHex string) (*infrastructure.Keyring, *transit.Client) {
	client, configured, err := transit.FromEnv(os.Getenv)
	if err != nil {
		log.Fatalf("password-vault: %v — refusing to start", err)
	}
	if !configured {
		if dsn != "" && kmsKeyHex == "" {
			log.Fatalf("password-vault: DATABASE_URL is set but neither Transit (TRANSIT_ADDR, TRANSIT_KEY, and TRANSIT_TOKEN_FILE or AppRole) nor KMS_KEY_HEX is — refusing to start with a random, per-process encryption key that would make every secret unreadable after a restart")
		}
		local, err := infrastructure.NewLocalKMSFromHexKey(kmsKeyHex)
		if err != nil {
			log.Fatalf("kms: %v", err)
		}
		ring, _ := infrastructure.NewKeyring(local)
		log.Printf("password-vault: secrets are sealed under the local key %s (KMS_KEY_HEX; no Transit configured)", local.KeyID())
		return ring, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*transit.Timeout)
	defer cancel()
	if err := client.Probe(ctx); err != nil {
		log.Fatalf("password-vault: Transit cannot wrap and unwrap with %s: %v — refusing to start", client.KeyID(), err)
	}
	// The token renews itself at half its life (ADR-0053); with AppRole, a new one is logged in
	// once it reaches its maximum (ADR-0058): a periodic token would otherwise end,
	// and with it every secret's delivery.
	go client.KeepAlive(context.Background(), func(f string, a ...any) { log.Printf("password-vault: "+f, a...) })
	// A token replaced on disk is taken once Transit accepts it (ADR-0056); with AppRole there is no
	// token file, and that is said.
	reload := boundedIntEnv("TRANSIT_TOKEN_RELOAD_SECONDS", int(transit.DefaultTokenReload/time.Second), 1, 3600)
	go client.WatchTokenFile(context.Background(), time.Duration(reload)*time.Second, func(f string, a ...any) { log.Printf("password-vault: "+f, a...) })
	current := infrastructure.NewTransitKMS(client)
	var previous []infrastructure.Sealer
	if kmsKeyHex != "" {
		local, err := infrastructure.NewLocalKMSFromHexKey(kmsKeyHex)
		if err != nil {
			log.Fatalf("kms: %v", err)
		}
		previous = append(previous, local)
	}
	ring, err := infrastructure.NewKeyring(current, previous...)
	if err != nil {
		log.Fatalf("password-vault: %v", err)
	}
	log.Printf("password-vault: secrets are sealed under %s at %s (Transit; the token is not logged)", current.KeyID(), client.Where())
	for _, id := range ring.PreviousKeyIDs() {
		log.Printf("password-vault: secrets sealed under %s are still read (KMS_KEY_HEX), and re-sealed under %s in the background (ADR-0055); nothing new is sealed under it", id, current.KeyID())
	}
	return ring, client
}

// sshAuthority gives svc the authority that signs the certificates of SSH accounts (ADR-0226):
// SSH_CA_MOUNT, SSH_CA_ROLE and SSH_CA_PUBLIC_KEY_FILE together, on the OpenBao of TRANSIT_ADDR.
// None set: no account can open with a certificate. Anything else that does not work is fatal.
func sshAuthority(svc *application.VaultService, client *transit.Client) {
	mount, role, keyFile := os.Getenv("SSH_CA_MOUNT"), os.Getenv("SSH_CA_ROLE"), os.Getenv("SSH_CA_PUBLIC_KEY_FILE")
	sources, ttl := os.Getenv("SSH_CA_SOURCE_ADDRESSES"), os.Getenv("SSH_CA_TTL_SECONDS")
	if mount == "" && role == "" && keyFile == "" && sources == "" && ttl == "" {
		log.Printf("password-vault: no SSH certificate authority configured: SSH accounts open with a password (ADR-0226)")
		return
	}
	if mount == "" || role == "" || keyFile == "" {
		log.Fatalf("password-vault: SSH_CA_MOUNT, SSH_CA_ROLE and SSH_CA_PUBLIC_KEY_FILE go together — refusing to start")
	}
	if client == nil {
		log.Fatalf("password-vault: SSH_CA_* needs the OpenBao of TRANSIT_ADDR — refusing to start")
	}
	if err := transit.CheckSSHRole(mount, role); err != nil {
		log.Fatalf("password-vault: SSH_CA_MOUNT, SSH_CA_ROLE: %v", err)
	}
	raw, err := os.ReadFile(keyFile)
	if err != nil {
		log.Fatalf("password-vault: SSH_CA_PUBLIC_KEY_FILE cannot be read — refusing to start")
	}
	public, err := sshcert.ParsePublicKey(string(raw))
	if err != nil {
		log.Fatalf("password-vault: SSH_CA_PUBLIC_KEY_FILE: %v", err)
	}
	sources, err = application.NormalizeSourceAddresses(sources)
	if err != nil {
		log.Fatalf("password-vault: SSH_CA_SOURCE_ADDRESSES: %v", err)
	}
	life := boundedIntEnv("SSH_CA_TTL_SECONDS", int(application.DefaultSSHCertificateTTL/time.Second), int(application.MinSSHCertificateTTL/time.Second), int(application.MaxSSHCertificateTTL/time.Second))
	ctx, cancel := context.WithTimeout(context.Background(), 2*transit.Timeout)
	defer cancel()
	if err := svc.WithSSHAuthority(ctx, application.SSHAuthority{
		Signer:    infrastructure.OpenBaoSSHSigner{Client: client, Mount: mount, Role: role},
		PublicKey: public, TTL: time.Duration(life) * time.Second, SourceAddress: sources,
	}); err != nil {
		log.Fatalf("password-vault: the SSH authority (SSH_CA_*): %v — refusing to start", err)
	}
	log.Printf("password-vault: certificates of SSH accounts are signed by %s, for %ds at most (ADR-0226)", ssh.FingerprintSHA256(public), life)
}

// rewrapEvery re-seals under the current key what the earlier keys still protect (ADR-0055):
// page after page, a pass every period. A pass that finds nothing says, once, that the earlier
// keys protect nothing any more; versions that do not open are said at the end of each pass.
func rewrapEvery(svc *application.VaultService, every time.Duration, previous []string) {
	time.Sleep(every) // a first period first: a Vault just started has other work
	said := false
	for {
		found, skipped, cursor := 0, 0, ""
		for {
			r, err := svc.RewrapDue(context.Background(), cursor)
			if err != nil {
				log.Printf("password-vault: re-sealing paused until the next pass: %v", err)
				found = -1
				break
			}
			found, skipped = found+r.Found, skipped+r.Skipped
			if r.Resealed > 0 {
				log.Printf("password-vault: %d secret version(s) re-sealed under the current key", r.Resealed)
			}
			if cursor = r.Next; cursor == "" {
				break
			}
		}
		switch {
		case found == 0 && !said:
			said = true
			log.Printf("password-vault: nothing is sealed under %s any more: KMS_KEY_HEX can be removed", strings.Join(previous, ", "))
		case found > 0:
			said = false
			if skipped > 0 {
				log.Printf("password-vault: %d version(s) under %s do not open with the key held: they stay, and KMS_KEY_HEX cannot be removed yet", skipped, strings.Join(previous, ", "))
			}
		}
		time.Sleep(every)
	}
}

// main dispatches version before entering the Vault lifecycle.
func main() {
	root := command.NewServiceCommand("password-vault", runService)
	// The healthcheck of the distroless image (deploy/docker-compose): probe the running service
	// under its own identity, so dependent services can wait for readiness.
	root.AddCommand(command.NewProbeCommand(func(ctx context.Context, port int, path string) error {
		return mtls.ProbeSelf(ctx, mtls.PasswordVault, port, path)
	}))
	if err := root.Execute(); err != nil {
		log.Fatalf("password-vault: %v", err)
	}
}
