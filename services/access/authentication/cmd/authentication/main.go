// Command authentication runs the Authentication Service (docs/architecture/system-overview.md).
//
// SANDBOX NOTE: serves HTTP/JSON rather than gRPC — see /NOTES_SANDBOX.md.
package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/buildinfo"
	"github.com/openbastion/openbastion/pkg/command"
	"github.com/openbastion/openbastion/pkg/dbpool"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/refusalbudget"
	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
	"github.com/openbastion/openbastion/services/access/authentication/internal/interfaces"
)

func runService() {
	// The version it was built as (ADR-0063): the first line of its log.
	log.Printf("authentication %s", buildinfo.String())
	// Mutual TLS is required unless INTERNAL_TLS=disabled (ADR-0010).
	rt, err := mtls.Setup(mtls.Authentication)
	if err != nil {
		log.Fatalf("%v", err)
	}

	listen, err := rt.ListenFromEnv("8086")
	if err != nil {
		log.Fatalf("%v", err)
	}
	dsn := os.Getenv("DATABASE_URL")
	signingKeyHex := os.Getenv("TOKEN_SIGNING_KEY_HEX")

	// Fail closed, not open: a random per-process signing key
	// (SigningKeyFromHex's empty-key fallback) silently invalidates
	// every token issued by this process the moment it restarts — the
	// Authentication equivalent of the LocalKMS bug documented in
	// NOTES_SANDBOX.md. A real deployment generates this once
	// (`openssl rand -hex 32`) and keeps it outside the database.
	if dsn != "" && signingKeyHex == "" {
		log.Fatalf("authentication: DATABASE_URL is set but TOKEN_SIGNING_KEY_HEX is not — refusing to start with a random, per-process signing key that would invalidate every active session after a restart. Generate one with `openssl rand -hex 32` and set TOKEN_SIGNING_KEY_HEX.")
	}
	key, err := infrastructure.SigningKeyFromHex(signingKeyHex)
	if err != nil {
		log.Fatalf("signing key: %v", err)
	}

	var poolDB *sql.DB
	var poolConfig dbpool.Config
	var store interface {
		domain.UserRepository
		domain.LoginAttemptRepository
		domain.SAMLLoginRepository
		domain.MFARepository
		domain.MFAActionRepository
		domain.IssuerBindingRepository
		domain.LoginFailureRepository
		domain.RecoveryCodeRepository
		domain.PasskeyChallengeRepository
		domain.TrustedDeviceRepository
		domain.LoginApprovalRepository
		application.UserAdministration
		domain.DirectoryResyncRepository
		domain.SCIMRepository
	}
	if dsn != "" {
		ctx := context.Background()
		config, err := dbpool.ParseEnv(os.LookupEnv)
		if err != nil {
			log.Fatalf("authentication: database pool configuration: %v", err)
		}
		db, err := infrastructure.OpenPostgresWithPoolConfig(ctx, dsn, config)
		if err != nil {
			log.Fatalf("postgres: %v", err)
		}
		poolDB, poolConfig = db, config
		store = infrastructure.NewPostgresStore(db)
		log.Printf("authentication: using PostgreSQL at %s", redactDSN(dsn))
	} else {
		store = infrastructure.NewInMemoryStore()
		log.Printf("authentication: DATABASE_URL not set, using in-memory storage (dev/test only)")
	}

	hasher := infrastructure.Argon2Hasher{}
	tokens := infrastructure.NewTokenIssuer(key)
	svc := application.NewAuthenticationService(store, hasher, tokens, time.Hour)

	// Several providers (ADR-0076): IDENTITY_PROVIDERS_FILE, or the variables of ADR-0035 and
	// ADR-0061 — never both, which would leave which one counts to chance.
	providersFile := os.Getenv("IDENTITY_PROVIDERS_FILE")
	if providersFile != "" {
		for _, name := range append(append([]string{}, oidcVariables...), ldapVariables...) {
			if os.Getenv(name) != "" {
				log.Fatalf("authentication: IDENTITY_PROVIDERS_FILE is set, and so is %s: declare every provider in the file, or none there — refusing to start", name)
			}
		}
	}

	// Federated login (ADR-0035): off unless every variable is set — all or none.
	oidcVars := map[string]string{}
	for _, name := range []string{"OIDC_ISSUER", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET", "OIDC_REDIRECT_URL", "OIDC_ROLE_MAP_FILE"} {
		oidcVars[name] = os.Getenv(name)
	}
	set := 0
	for _, v := range oidcVars {
		if v != "" {
			set++
		}
	}
	// The issuer of the provider of the variables, checked once the audit is wired (ADR-0078).
	var issuers []application.IssuerDeclaration
	switch {
	case providersFile != "":
		// Read below, once the audit is wired: the file says both providers and directories.
	case set == 0:
		if os.Getenv("OIDC_PORTAL_REDIRECT_URL") != "" {
			log.Fatalf("authentication: OIDC_PORTAL_REDIRECT_URL is set, and OIDC is off: it is the portal's return URL of the OIDC_* provider — refusing to start")
		}
		if os.Getenv("OIDC_PREVIOUS_ISSUER") != "" {
			log.Fatalf("authentication: OIDC_PREVIOUS_ISSUER is set, and OIDC is off: it declares a change of OIDC_ISSUER — refusing to start")
		}
		if os.Getenv("OIDC_DOMAINS") != "" {
			log.Fatalf("authentication: OIDC_DOMAINS is set, and OIDC is off: it orients identifiers to the OIDC_* provider — refusing to start")
		}
		log.Printf("authentication: federated login (OIDC) off — local accounts only")
	case set == len(oidcVars):
		roles, err := application.LoadRoleMap(oidcVars["OIDC_ROLE_MAP_FILE"])
		if err != nil {
			log.Fatalf("authentication: OIDC_ROLE_MAP_FILE: %v — refusing to start", err)
		}
		// ADR-0180: checked before the provider is asked anything.
		domains, err := application.ParseDomainList(os.Getenv("OIDC_DOMAINS"))
		if err == nil {
			err = application.ValidateOIDCDomains([]application.OIDCEntry{{Domains: domains}})
		}
		if err != nil {
			log.Fatalf("authentication: OIDC_DOMAINS: %v — refusing to start", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		provider, err := infrastructure.NewOIDCProvider(ctx, infrastructure.OIDCConfig{
			Issuer: oidcVars["OIDC_ISSUER"], ClientID: oidcVars["OIDC_CLIENT_ID"], ClientSecret: oidcVars["OIDC_CLIENT_SECRET"],
			RedirectURL: oidcVars["OIDC_REDIRECT_URL"], PortalRedirectURL: os.Getenv("OIDC_PORTAL_REDIRECT_URL"), GroupsClaim: os.Getenv("OIDC_GROUPS_CLAIM"),
		}, nil)
		cancel()
		if err != nil {
			// Never the secret: the errors name variables and URLs, not values of the secret.
			log.Fatalf("authentication: OIDC: %v — refusing to start", err)
		}
		svc.WithOIDCProviders([]application.OIDCEntry{{Provider: provider, Roles: roles, Domains: domains}}, store)
		issuers = append(issuers, application.IssuerDeclaration{Provider: "", Issuer: oidcVars["OIDC_ISSUER"],
			PreviousIssuer: os.Getenv("OIDC_PREVIOUS_ISSUER"), Name: "OIDC_ISSUER", Declare: "OIDC_PREVIOUS_ISSUER"})
		log.Printf("authentication: federated login (OIDC) with %s, %d group(s) in the role map, %d domain(s) oriented to it; a user with no mapped role is refused", oidcVars["OIDC_ISSUER"], len(roles), len(domains))
	default:
		var missing []string
		for name, v := range oidcVars {
			if v == "" {
				missing = append(missing, name)
			}
		}
		sort.Strings(missing)
		log.Fatalf("authentication: OIDC is half configured, %s missing — set all of OIDC_ISSUER, OIDC_CLIENT_ID, OIDC_CLIENT_SECRET, OIDC_REDIRECT_URL, OIDC_ROLE_MAP_FILE, or none — refusing to start", strings.Join(missing, ", "))
	}

	// Demo seed, in development only — real onboarding goes through POST /auth/v1/users. Before the
	// audit is wired: it needs no Audit Service to start, and writes nothing.
	if os.Getenv("SKIP_DEMO_SEED") == "" {
		ctx := context.Background()
		if _, err := svc.CreateUser(ctx, "", "demo-dba", "Demo DBA", "demo-password", []string{"dba"}); err != nil {
			log.Fatalf("seed: %v", err)
		}
	}

	// Every token issued, and the second factor's administrative gestures, are written to the
	// audit first (ADR-0064): the audit down, nobody logs in. Refusals at best, in a budget per
	// login name (pkg/refusalbudget's strict defaults).
	auditURL := os.Getenv("AUDIT_URL")
	if auditURL == "" {
		auditURL = rt.DefaultAddress(mtls.AuditService, "127.0.0.1:8082")
	}
	audit, err := rt.Upstream(mtls.AuditService, auditURL)
	if err != nil {
		log.Fatalf("authentication: %v", err)
	}
	svc.WithAudit(&infrastructure.AuditHTTPClient{BaseURL: audit.BaseURL, Client: audit.Client},
		refusalbudget.New(refusalbudget.DefaultBurst, refusalbudget.DefaultRatePerMinute))
	log.Printf("authentication: logins are written to the audit at %s before a token is issued — the audit down, no login (ADR-0064)", auditURL)

	svc.WithUserAdministration(store)

	if providersFile != "" {
		issuers = configureProvidersFile(svc, store, providersFile)
	} else {
		configureDirectory(svc)
	}
	bindIssuers(svc, store, issuers)
	configureMFA(svc, store)
	configureLockout(svc, store, key)

	// The events of what took an access away are sent until they are taken (ADR-0229 §10).
	go svc.RunOwedAudit(context.Background())

	// The directories are read again between two logins (ADR-0229 §12).
	resyncEvery, err := application.ParseDirectoryResyncInterval(os.Getenv("DIRECTORY_RESYNC_INTERVAL"))
	if err != nil {
		log.Fatalf("authentication: %v — refusing to start", err)
	}
	if svc.DirectoryEnabled() {
		svc.WithDirectoryResync(store, resyncEvery).RunDirectoryResync(context.Background())
		log.Printf("authentication: the directory accounts are read again every %s: one that is gone, disabled or in no declared group loses its roles and its tokens (ADR-0229)", resyncEvery)
	}

	// What the providers announce by SCIM (ADR-0244).
	if svc.WithSCIM(store).SCIMEnabled() {
		go svc.RunSCIMTokenWarnings(context.Background())
		log.Printf("authentication: SCIM on for %s: a person announced inactive or removed loses every access here; none is ever given (ADR-0244)", strings.Join(svc.SCIMProviders(), ", "))
	}

	srv := interfaces.NewHTTPServer(svc)
	if poolDB != nil {
		srv.WithMetrics(dbpool.MetricsHandler("authentication", poolDB, poolConfig))
		log.Printf("authentication: PostgreSQL pool max_open=%d max_idle=%d", poolConfig.MaxOpenConns, poolConfig.MaxIdleConns)
	}
	if poolDB != nil {
		// A right that may be gone is told to the Session Broker, which asks again (ADR-0223 §4). It is
		// not needed to start nor to answer: its sweep finds the same thing later.
		brokerURL := os.Getenv("SESSION_BROKER_URL")
		if brokerURL == "" {
			brokerURL = rt.DefaultAddress(mtls.SessionBroker, "127.0.0.1:8084")
		}
		broker, err := rt.Upstream(mtls.SessionBroker, brokerURL)
		if err != nil {
			log.Fatalf("authentication: %v", err)
		}
		go infrastructure.Changes.Run(context.Background(), poolDB, broker.Client, broker.BaseURL)
		log.Printf("authentication: changes of access are told to the Session Broker at %s (ADR-0223)", brokerURL)
	}
	routes := srv.Routes()
	log.Printf("authentication listening on %s (HTTP/JSON — see /NOTES_SANDBOX.md)", listen)
	log.Fatal(rt.ListenAndServe(listen, routes, interfaces.CallerRules()))
}

// The variables of one provider of each kind (ADR-0035, ADR-0061); IDENTITY_PROVIDERS_FILE excludes them.
var (
	oidcVariables = []string{"OIDC_ISSUER", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET", "OIDC_REDIRECT_URL", "OIDC_PORTAL_REDIRECT_URL", "OIDC_ROLE_MAP_FILE", "OIDC_GROUPS_CLAIM", "OIDC_PREVIOUS_ISSUER", "OIDC_DOMAINS"}
	ldapVariables = []string{"LDAP_URL", "LDAP_SCHEMA", "LDAP_BIND_DN", "LDAP_BIND_PASSWORD_FILE", "LDAP_USER_BASE_DN", "LDAP_GROUP_BASE_DN", "LDAP_ROLE_MAP_FILE", "LDAP_CA_FILE"}
)

// legacyAccounts counts the accounts made before ADR-0076, kept under the provider "".
type legacyAccounts interface {
	CountExternalAccounts(ctx context.Context, source, provider string) (int, error)
}

// configureProvidersFile turns on every provider and directory of the file (ADR-0076), checked whole
// first: one entry wrong, a role map unreadable, an OIDC provider that does not answer — the service
// does not start. A directory that does not answer does not stop it (ADR-0061): it is said, and its
// logins answer 503.
func configureProvidersFile(svc *application.AuthenticationService, store interface {
	domain.LoginAttemptRepository
	domain.SAMLLoginRepository
}, path string) []application.IssuerDeclaration {
	f, err := infrastructure.LoadProvidersFile(path)
	if err != nil {
		log.Fatalf("authentication: %v — refusing to start", err)
	}
	var oidc []application.OIDCEntry
	var issuers []application.IssuerDeclaration
	adopts := map[string]string{}
	for _, e := range f.OIDC {
		roles, err := application.LoadRoleMap(e.RoleMapFile)
		if err != nil {
			log.Fatalf("authentication: IDENTITY_PROVIDERS_FILE: oidc %q: role_map_file: %v — refusing to start", e.ID, err)
		}
		secret, err := infrastructure.ReadClientSecret(e)
		if err != nil {
			log.Fatalf("authentication: %v — refusing to start", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		provider, err := infrastructure.NewOIDCProvider(ctx, infrastructure.OIDCConfig{
			Issuer: e.Issuer, ClientID: e.ClientID, ClientSecret: secret, RedirectURL: e.RedirectURL, PortalRedirectURL: e.PortalRedirectURL, GroupsClaim: e.GroupsClaim,
			TenantID: e.TenantID, // set for the profile entra only (checked with the file, ADR-0079)
		}, nil)
		cancel()
		if err != nil {
			log.Fatalf("authentication: IDENTITY_PROVIDERS_FILE: oidc %q: %v — refusing to start", e.ID, err)
		}
		oidc = append(oidc, application.OIDCEntry{ID: e.ID, Label: e.Label, Provider: provider, Roles: roles, AdoptLegacyAccounts: e.AdoptLegacyAccounts, Domains: e.Domains, SCIM: e.SCIM.Options()})
		name, declare := fmt.Sprintf("oidc %q", e.ID), fmt.Sprintf("oidc %q: previous_issuer", e.ID)
		issuers = append(issuers, application.IssuerDeclaration{Provider: e.ID, Issuer: e.Issuer, PreviousIssuer: e.PreviousIssuer, Name: name, Declare: declare})
		if e.AdoptLegacyAccounts {
			adopts[domain.SourceOIDC] = e.ID
			// The accounts of the variables go to this entry only if it is their issuer (ADR-0078, point 4).
			issuers = append(issuers, application.IssuerDeclaration{Provider: "", Issuer: e.Issuer, PreviousIssuer: e.PreviousIssuer,
				Name: name + " (adopt_legacy_accounts, the accounts of OIDC_ISSUER)", Declare: declare})
		}
		profile := "OIDC"
		if e.Profile == infrastructure.ProfileEntra {
			profile = "Entra ID, tenant " + e.TenantID
		}
		log.Printf("authentication: federated login (%s) %q with %s, %d group(s) in its role map, %d domain(s) oriented to it", profile, e.ID, e.Issuer, len(roles), len(e.Domains))
	}
	if len(oidc) > 0 {
		svc.WithOIDCProviders(oidc, store)
	} else {
		log.Printf("authentication: federated login (OIDC) off — no oidc entry in IDENTITY_PROVIDERS_FILE")
	}
	var saml []application.SAMLEntry
	for _, e := range f.SAML {
		roles, err := application.LoadRoleMap(e.RoleMapFile)
		if err != nil {
			log.Fatalf("authentication: IDENTITY_PROVIDERS_FILE: saml %q: role_map_file: %v — refusing to start", e.ID, err)
		}
		provider, err := infrastructure.NewSAMLProvider(e)
		if err != nil {
			log.Fatalf("authentication: IDENTITY_PROVIDERS_FILE: saml %q: %v — refusing to start", e.ID, err)
		}
		saml = append(saml, application.SAMLEntry{ID: e.ID, Label: e.Label, Provider: provider, Roles: roles, SCIM: e.SCIM.Options()})
		issuers = append(issuers, application.IssuerDeclaration{Provider: e.ID, Issuer: e.EntityID, PreviousIssuer: e.PreviousEntityID,
			Name: fmt.Sprintf("saml %q", e.ID), Declare: fmt.Sprintf("saml %q: previous_entity_id", e.ID)})
		log.Printf("authentication: federated login (SAML) %q with %s, %d group(s) in its role map, its certificate pinned until %s", e.ID, e.EntityID, len(roles), provider.Expiry().Format(time.DateOnly))
		application.WarnSAMLCertificate(e.ID, provider.Expiry(), time.Now())
	}
	if len(saml) > 0 {
		svc.WithSAML(saml, store, store)
	}
	var dirs []application.DirectoryEntry
	for _, e := range f.Directories {
		raw, err := application.LoadRoleMap(e.RoleMapFile)
		if err != nil {
			log.Fatalf("authentication: IDENTITY_PROVIDERS_FILE: directory %q: role_map_file: %v — refusing to start", e.ID, err)
		}
		roles, err := infrastructure.NormalizeRoleMap(raw)
		if err != nil {
			log.Fatalf("authentication: IDENTITY_PROVIDERS_FILE: directory %q: role_map_file: %v — refusing to start", e.ID, err)
		}
		dir, err := infrastructure.NewLDAPDirectory(infrastructure.LDAPConfig{
			URL: e.URL, CAFile: e.CAFile, Schema: e.Schema, BindDN: e.BindDN, BindPasswordFile: e.BindPasswordFile,
			UserBaseDN: e.UserBaseDN, GroupBaseDN: e.GroupBaseDN,
		})
		if err != nil {
			log.Fatalf("authentication: IDENTITY_PROVIDERS_FILE: directory %q: %v — refusing to start", e.ID, err)
		}
		dirs = append(dirs, application.DirectoryEntry{ID: e.ID, Label: e.Label, Directory: dir, Roles: roles, AdoptLegacyAccounts: e.AdoptLegacyAccounts})
		if e.AdoptLegacyAccounts {
			adopts[domain.SourceLDAP] = e.ID
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*infrastructure.LDAPTimeout)
		if err := dir.Probe(ctx); err != nil {
			log.Printf("authentication: directory %q (LDAP, schema %s) configured, but it does not answer now (%v): its logins answer 503 until it does", e.ID, e.Schema, err)
		} else {
			log.Printf("authentication: directory %q (LDAP, schema %s) with %s over TLS, the service account accepted, %d group(s) in its role map", e.ID, e.Schema, dir.Where(), len(roles))
		}
		cancel()
	}
	if len(dirs) > 0 {
		svc.WithDirectories(dirs)
	} else {
		log.Printf("authentication: directory login (LDAP) off — no directory in IDENTITY_PROVIDERS_FILE")
	}
	// The accounts made before (provider ""): adopted by one entry, or unreachable — said, never guessed.
	counter, ok := store.(legacyAccounts)
	for _, source := range []string{domain.SourceOIDC, domain.SourceLDAP} {
		if id, adopted := adopts[source]; adopted {
			log.Printf("authentication: the %s accounts made before ADR-0076 are those of %q (adopt_legacy_accounts)", source, id)
			continue
		}
		if !ok {
			continue
		}
		n, err := counter.CountExternalAccounts(context.Background(), source, "")
		if err != nil {
			log.Fatalf("authentication: the %s accounts made before ADR-0076 cannot be counted: %v — refusing to start", source, err)
		}
		if n > 0 {
			log.Printf("authentication: %d %s account(s) made before ADR-0076 belong to no entry of IDENTITY_PROVIDERS_FILE: they cannot log in until an entry declares adopt_legacy_accounts", n, source)
		}
	}
	return issuers
}

// bindIssuers holds every OIDC provider to the issuer it was bound to (ADR-0078), all at once and
// after every other check: a start refused leaves no binding behind. A declared change is written
// to the audit before the binding changes; the audit down, the service does not start.
func bindIssuers(svc *application.AuthenticationService, repo domain.IssuerBindingRepository, issuers []application.IssuerDeclaration) {
	if len(issuers) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*infrastructure.AuditTimeout)
	defer cancel()
	outcomes, err := svc.BindIssuers(ctx, repo, issuers)
	if err != nil {
		log.Fatalf("authentication: %v — refusing to start", err)
	}
	application.LogIssuerOutcomes(outcomes)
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

// configureDirectory turns directory login on (ADR-0061): off unless every variable is set — all or
// none, LDAP_CA_FILE optional. A directory that does not answer at start does not stop the service
// (local login, the administrator's way in, stays): it is said, and the directory login answers 503.
func configureDirectory(svc *application.AuthenticationService) {
	required := []string{"LDAP_URL", "LDAP_SCHEMA", "LDAP_BIND_DN", "LDAP_BIND_PASSWORD_FILE", "LDAP_USER_BASE_DN", "LDAP_GROUP_BASE_DN", "LDAP_ROLE_MAP_FILE"}
	var missing []string
	set := 0
	for _, name := range required {
		if os.Getenv(name) == "" {
			missing = append(missing, name)
		} else {
			set++
		}
	}
	switch {
	case set == 0 && os.Getenv("LDAP_CA_FILE") == "":
		log.Printf("authentication: directory login (LDAP) off")
		return
	case len(missing) > 0:
		log.Fatalf("authentication: LDAP is half configured, %s missing — set all of %s (and LDAP_CA_FILE if needed), or none — refusing to start",
			strings.Join(missing, ", "), strings.Join(required, ", "))
	}
	raw, err := application.LoadRoleMap(os.Getenv("LDAP_ROLE_MAP_FILE"))
	if err != nil {
		log.Fatalf("authentication: LDAP_ROLE_MAP_FILE: %v — refusing to start", err)
	}
	roles, err := infrastructure.NormalizeRoleMap(raw)
	if err != nil {
		log.Fatalf("authentication: LDAP_ROLE_MAP_FILE: %v — refusing to start", err)
	}
	dir, err := infrastructure.NewLDAPDirectory(infrastructure.LDAPConfig{
		URL: os.Getenv("LDAP_URL"), CAFile: os.Getenv("LDAP_CA_FILE"), Schema: os.Getenv("LDAP_SCHEMA"),
		BindDN: os.Getenv("LDAP_BIND_DN"), BindPasswordFile: os.Getenv("LDAP_BIND_PASSWORD_FILE"),
		UserBaseDN: os.Getenv("LDAP_USER_BASE_DN"), GroupBaseDN: os.Getenv("LDAP_GROUP_BASE_DN"),
	})
	if err != nil {
		log.Fatalf("authentication: LDAP: %v — refusing to start", err)
	}
	svc.WithDirectory(dir, roles)
	ctx, cancel := context.WithTimeout(context.Background(), 2*infrastructure.LDAPTimeout)
	defer cancel()
	if err := dir.Probe(ctx); err != nil {
		log.Printf("authentication: directory login (LDAP) configured, but the directory does not answer now (%v): POST /auth/ldap/login answers 503 until it does; local login is not affected", err)
	} else {
		log.Printf("authentication: directory login (LDAP, schema %s) with %s over TLS, the service account accepted", os.Getenv("LDAP_SCHEMA"), dir.Where())
	}
	log.Printf("authentication: %d group(s) in the LDAP role map; a user with no mapped group is refused", len(roles))
}

// configureLockout turns on the lock of a login identifier after too many failures (ADR-0181), on
// by default; LOGIN_LOCKOUT_THRESHOLD=0 turns it off, and a variable out of its bounds stops the
// service. The identifiers' key is derived from the signing key. The identifiers whose window is
// past are purged every few minutes, by each replica — a purge removes nothing another needs.
func configureLockout(svc *application.AuthenticationService, repo domain.LoginFailureRepository, signingKey []byte) {
	p, err := application.ParseLockoutConfig(os.LookupEnv)
	if err != nil {
		log.Fatalf("authentication: %v — refusing to start", err)
	}
	if p.Threshold == 0 {
		log.Printf("authentication: login lockout off (LOGIN_LOCKOUT_THRESHOLD=0): only the Gateway's budget per address slows a guess at one account (ADR-0014, ADR-0181)")
		return
	}
	svc.WithLockout(repo, application.LockoutKey(signingKey), p)
	log.Printf("authentication: a login identifier is locked for %s after %d failures within %s, whether an account holds it or not (ADR-0181)", p.Duration, p.Threshold, p.Window)
	go func() {
		for range time.Tick(5 * time.Minute) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			if n, err := svc.PurgeLoginFailures(ctx); err != nil {
				log.Printf("authentication: the past login failures could not be purged: %v", err)
			} else if n > 0 {
				log.Printf("authentication: %d past login failure count(s) purged", n)
			}
			cancel()
		}
	}()
}

// configureMFA turns the second factor on (ADR-0062) for the accounts that hold one of
// MFA_REQUIRED_ROLES; MFA_SECRET_KEY_HEX, which seals the TOTP secrets, goes with it — one without
// the other stops the service, and neither the key nor a secret is ever written.
func configureMFA(svc *application.AuthenticationService, repo interface {
	domain.MFARepository
	domain.MFAActionRepository
	domain.RecoveryCodeRepository
	domain.PasskeyChallengeRepository
	domain.TrustedDeviceRepository
	domain.LoginApprovalRepository
}) {
	recovery := os.Getenv("MFA_RECOVERY_CODES")
	rolesVar := os.Getenv("MFA_REQUIRED_ROLES")
	pushApproval := os.Getenv("MFA_PUSH_APPROVAL")
	if pushApproval == "" {
		pushApproval = "off"
	}
	if pushApproval != "on" && pushApproval != "off" {
		log.Fatalf("authentication: MFA_PUSH_APPROVAL is %q: on or off (ADR-0179) — refusing to start", pushApproval)
	}
	if pushApproval == "on" && rolesVar == "" {
		log.Fatalf("authentication: MFA_PUSH_APPROVAL=on requires MFA_REQUIRED_ROLES — refusing to start")
	}
	// ADR-0176: off unless on; on needs WebAuthn, whose relying party it signs in for.
	passkey := os.Getenv("WEBAUTHN_PASSKEY_LOGIN")
	if passkey != "" && passkey != "on" && passkey != "off" {
		log.Fatalf("authentication: WEBAUTHN_PASSKEY_LOGIN is %q: on or off (ADR-0176) — refusing to start", passkey)
	}
	if passkey == "on" && (os.Getenv("WEBAUTHN_RP_ID") == "" || os.Getenv("WEBAUTHN_ORIGINS") == "") {
		log.Fatalf("authentication: WEBAUTHN_PASSKEY_LOGIN=on requires WEBAUTHN_RP_ID and WEBAUTHN_ORIGINS (ADR-0176) — refusing to start")
	}
	if recovery != "" && recovery != "on" && recovery != "off" {
		log.Fatalf("authentication: MFA_RECOVERY_CODES is %q: on or off (ADR-0177) — refusing to start", recovery)
	}
	rolesVar, strictVar, keyHex := os.Getenv("MFA_REQUIRED_ROLES"), os.Getenv("MFA_PHISHING_RESISTANT_ROLES"), os.Getenv("MFA_SECRET_KEY_HEX")
	trustDays := 0
	if raw := os.Getenv("MFA_TRUST_DEVICE_DAYS"); raw != "" {
		parsed, parseErr := strconv.Atoi(raw)
		if parseErr != nil || parsed < 0 || parsed > 30 {
			log.Fatalf("authentication: MFA_TRUST_DEVICE_DAYS must be 0 to 30 (ADR-0178) — refusing to start")
		}
		trustDays = parsed
	}
	rpID, originsVar := os.Getenv("WEBAUTHN_RP_ID"), os.Getenv("WEBAUTHN_ORIGINS")
	switch {
	case rolesVar == "" && strictVar == "" && keyHex == "" && rpID == "" && originsVar == "":
		if pushApproval == "on" {
			log.Fatalf("authentication: MFA_PUSH_APPROVAL=on requires native MFA configuration — refusing to start")
		}
		if trustDays > 0 {
			log.Fatalf("authentication: MFA_TRUST_DEVICE_DAYS requires MFA_REQUIRED_ROLES or MFA_PHISHING_RESISTANT_ROLES — refusing to start")
		}
		// Disabling native MFA also invalidates all browser-trust records so a later re-enable
		// cannot resurrect an old cookie.
		if err := repo.ResetAllTrustedDevices(context.Background()); err != nil {
			log.Fatalf("authentication: cannot clear disabled trusted devices: %v — refusing to start", err)
		}
		if recovery == "on" {
			log.Fatalf("authentication: MFA_RECOVERY_CODES=on, and the second factor is off: a recovery code stands in for a second factor (ADR-0177) — refusing to start")
		}
		log.Printf("authentication: second factor off — no role requires it (MFA_REQUIRED_ROLES, MFA_PHISHING_RESISTANT_ROLES not set)")
		svc.WithLoginApprovals(repo, false)
		return
	case rolesVar == "" && strictVar == "":
		log.Fatalf("authentication: MFA_SECRET_KEY_HEX or WEBAUTHN_* is set but neither MFA_REQUIRED_ROLES nor MFA_PHISHING_RESISTANT_ROLES is: no role would require the second factor — refusing to start")
	case keyHex == "":
		log.Fatalf("authentication: a second factor is required without MFA_SECRET_KEY_HEX, which seals the TOTP secrets (64 hex digits, kept outside the database; `openssl rand -hex 32`) — refusing to start")
	case (rpID == "") != (originsVar == ""):
		log.Fatalf("authentication: WEBAUTHN_RP_ID and WEBAUTHN_ORIGINS go together (ADR-0065) — refusing to start")
	case strictVar != "" && rpID == "":
		log.Fatalf("authentication: MFA_PHISHING_RESISTANT_ROLES requires WebAuthn (WEBAUTHN_RP_ID, WEBAUTHN_ORIGINS): only a security key counts for them — refusing to start")
	}
	var roles, strict []string
	var err error
	if rolesVar != "" {
		if roles, err = application.ParseRoleList(rolesVar); err != nil {
			log.Fatalf("authentication: MFA_REQUIRED_ROLES: %v — refusing to start", err)
		}
	}
	if strictVar != "" {
		if strict, err = application.ParseRoleList(strictVar); err != nil {
			log.Fatalf("authentication: MFA_PHISHING_RESISTANT_ROLES: %v — refusing to start", err)
		}
	}
	sealer, err := infrastructure.NewMFASealer(keyHex)
	if err != nil {
		log.Fatalf("authentication: %v — refusing to start", err)
	}
	svc.WithMFA(roles, repo, sealer).WithMFAAction(repo).WithLoginApprovals(repo, pushApproval == "on")
	if err := svc.WithTrustedDevices(repo, trustDays); err != nil {
		log.Fatalf("authentication: %v — refusing to start", err)
	}
	if trustDays == 0 {
		if err := repo.ResetAllTrustedDevices(context.Background()); err != nil {
			log.Fatalf("authentication: cannot clear disabled trusted devices: %v — refusing to start", err)
		}
	}
	if trustDays > 0 {
		log.Printf("authentication: trusted browser devices enabled for %d days (MFA_TRUST_DEVICE_DAYS)", trustDays)
	}
	// ADR-0177: off unless on; a reset erases the codes kept from a time they were on, either way.
	svc.WithRecoveryCodeStore(repo)
	if recovery == "on" {
		key, err := application.RecoveryCodeKey(keyHex)
		if err != nil {
			log.Fatalf("authentication: %v — refusing to start", err)
		}
		svc.WithRecoveryCodes(repo, key)
		log.Printf("authentication: recovery codes on (MFA_RECOVERY_CODES=on) — never for the roles of MFA_PHISHING_RESISTANT_ROLES")
	}
	if rpID != "" {
		var origins []string
		for _, o := range strings.Split(originsVar, ",") {
			if o = strings.TrimSpace(o); o != "" {
				origins = append(origins, o)
			}
		}
		verifier, err := infrastructure.NewWebAuthnVerifier(rpID, origins)
		if err != nil {
			log.Fatalf("authentication: %v — refusing to start", err)
		}
		svc.WithWebAuthn(verifier, strict)
		log.Printf("authentication: WebAuthn second factor for %s (origins %s)", rpID, strings.Join(origins, ", "))
		if passkey == "on" {
			svc.WithPasskeyLogin(repo)
			log.Printf("authentication: passkey login on (WEBAUTHN_PASSKEY_LOGIN=on): a passkey, its user verified, signs in without a password (ADR-0176)")
		}
	}
	if len(roles) > 0 {
		log.Printf("authentication: second factor required for the roles %s, for local and directory accounts; enrollment needs an administrator's code (openbastion-cli mfa enrollment-code)", strings.Join(roles, ", "))
	}
	if len(strict) > 0 {
		log.Printf("authentication: only a security key (WebAuthn) counts for the roles %s: TOTP gives them no token (ADR-0065)", strings.Join(strict, ", "))
	}
}

// main dispatches the common version command before entering the service lifecycle.
func main() {
	root := command.NewServiceCommand("authentication", runService)
	// The healthcheck of the distroless image (deploy/docker-compose): probe the running service
	// under its own identity, so dependent services can wait for readiness.
	root.AddCommand(command.NewProbeCommand(func(ctx context.Context, port int, path string) error {
		return mtls.ProbeSelf(ctx, mtls.Authentication, port, path)
	}))
	if err := root.Execute(); err != nil {
		log.Fatalf("authentication: %v", err)
	}
}
