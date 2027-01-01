package infrastructure

// IDENTITY_PROVIDERS_FILE (ADR-0076): several OIDC providers and directories at once. The file is
// checked whole before anything is turned on — one entry wrong, and the service does not start.
// It holds no secret: client_secret_file and bind_password_file name files only their owner reads.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"unicode"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
)

// MaxIdentityProviders bounds the entries of the file, OIDC, SAML and directories together.
const MaxIdentityProviders = 16

// ProvidersFile is IDENTITY_PROVIDERS_FILE, checked.
type ProvidersFile struct {
	OIDC        []OIDCEntryConfig      `json:"oidc"`
	Directories []DirectoryEntryConfig `json:"directories"`
	SAML        []SAMLEntryConfig      `json:"saml"` // ADR-0243
}

// OIDCEntryConfig is one OIDC provider: the fields of ADR-0035, its ID, label and role map.
type OIDCEntryConfig struct {
	ID               string `json:"id"`
	Label            string `json:"label"`
	Issuer           string `json:"issuer"`
	ClientID         string `json:"client_id"`
	ClientSecretFile string `json:"client_secret_file"`
	RedirectURL      string `json:"redirect_url"`
	// PortalRedirectURL: the User Portal's return URL (ADR-0169), optional.
	PortalRedirectURL   string `json:"portal_redirect_url"`
	RoleMapFile         string `json:"role_map_file"`
	GroupsClaim         string `json:"groups_claim"`
	AdoptLegacyAccounts bool   `json:"adopt_legacy_accounts"`
	// PreviousIssuer declares a change of issuer (ADR-0078): the one this id was bound to.
	PreviousIssuer string `json:"previous_issuer"`
	// Profile is "oidc" (or empty) for a generic provider, "entra" for Entra ID (ADR-0079), which
	// requires TenantID and the v2 issuer of that tenant exactly.
	Profile  string `json:"profile"`
	TenantID string `json:"tenant_id"`
	// Domains are those whose identifiers the login page orients to this provider (ADR-0180).
	Domains []string    `json:"domains"`
	SCIM    *SCIMConfig `json:"scim"`
}

// SCIMConfig declares that a provider announces its persons by SCIM (ADR-0244).
type SCIMConfig struct {
	// RequireProvisioned refuses the login of whoever was not announced.
	RequireProvisioned bool `json:"require_provisioned"`
	// SilenceAlertHours is how long the provider may say nothing before an alert (ADR-0252); 0: none.
	SilenceAlertHours *int `json:"silence_alert_hours"`
}

// Options is what the declaration asks for; nil without one.
func (c *SCIMConfig) Options() *application.SCIMOptions {
	if c == nil {
		return nil
	}
	hours := application.DefaultSCIMSilenceHours
	if c.SilenceAlertHours != nil {
		hours = *c.SilenceAlertHours
	}
	return &application.SCIMOptions{RequireProvisioned: c.RequireProvisioned, SilenceAlertHours: hours}
}

func (c *SCIMConfig) check() error {
	if c == nil || c.SilenceAlertHours == nil || *c.SilenceAlertHours == 0 {
		return nil
	}
	if h := *c.SilenceAlertHours; h < application.MinSCIMSilenceHours || h > application.MaxSCIMSilenceHours {
		return fmt.Errorf("scim: silence_alert_hours is %d to %d, or 0 for no alert", application.MinSCIMSilenceHours, application.MaxSCIMSilenceHours)
	}
	return nil
}

// DirectoryEntryConfig is one directory: the fields of ADR-0061, its ID, label and role map.
type DirectoryEntryConfig struct {
	ID                  string `json:"id"`
	Label               string `json:"label"`
	URL                 string `json:"url"`
	CAFile              string `json:"ca_file"`
	Schema              string `json:"schema"`
	BindDN              string `json:"bind_dn"`
	BindPasswordFile    string `json:"bind_password_file"`
	UserBaseDN          string `json:"user_base_dn"`
	GroupBaseDN         string `json:"group_base_dn"`
	RoleMapFile         string `json:"role_map_file"`
	AdoptLegacyAccounts bool   `json:"adopt_legacy_accounts"`
}

// LoadProvidersFile reads and checks the file. Its errors name the entry and the field, never what
// a secret file holds. What it does not check, the constructors do (NewOIDCProvider,
// NewLDAPDirectory, LoadRoleMap) before the service starts.
func LoadProvidersFile(path string) (*ProvidersFile, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("IDENTITY_PROVIDERS_FILE cannot be read: %v", err)
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("IDENTITY_PROVIDERS_FILE must be a regular file")
	}
	// Whoever can write it can declare a provider whose groups are platform-admin.
	if info.Mode().Perm()&0o022 != 0 {
		return nil, fmt.Errorf("IDENTITY_PROVIDERS_FILE is writable by its group or by others (mode %#o): make it 0644 or stricter", info.Mode().Perm())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("IDENTITY_PROVIDERS_FILE cannot be read: %v", err)
	}
	var f ProvidersFile
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("IDENTITY_PROVIDERS_FILE is not a providers file: %v", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("IDENTITY_PROVIDERS_FILE holds more than one JSON object")
	}
	return &f, f.check()
}

func (f *ProvidersFile) check() error {
	n := len(f.OIDC) + len(f.Directories) + len(f.SAML)
	if n == 0 {
		return errors.New("IDENTITY_PROVIDERS_FILE declares no provider: remove the variable to turn federation off")
	}
	if n > MaxIdentityProviders {
		return fmt.Errorf("IDENTITY_PROVIDERS_FILE declares %d providers, at most %d", n, MaxIdentityProviders)
	}
	ids := map[string]bool{}
	checkID := func(kind, id, label string) error {
		if !providerID(id) {
			return fmt.Errorf("IDENTITY_PROVIDERS_FILE: %s %q: the id is 1 to 32 characters of a-z, 0-9 and -", kind, id)
		}
		if ids[id] {
			return fmt.Errorf("IDENTITY_PROVIDERS_FILE: the id %q is declared twice: it is what binds the accounts to their provider", id)
		}
		ids[id] = true
		if !providerLabel(label) {
			return fmt.Errorf("IDENTITY_PROVIDERS_FILE: %s %q: the label is 1 to 64 printable characters", kind, id)
		}
		return nil
	}
	issuers, adopted := map[string]string{}, 0
	for _, e := range f.OIDC {
		if err := checkID("oidc", e.ID, e.Label); err != nil {
			return err
		}
		for field, v := range map[string]string{"issuer": e.Issuer, "client_id": e.ClientID, "client_secret_file": e.ClientSecretFile, "redirect_url": e.RedirectURL, "role_map_file": e.RoleMapFile} {
			if v == "" {
				return fmt.Errorf("IDENTITY_PROVIDERS_FILE: oidc %q: %s is required", e.ID, field)
			}
		}
		if err := e.SCIM.check(); err != nil {
			return fmt.Errorf("IDENTITY_PROVIDERS_FILE: oidc %q: %v", e.ID, err)
		}
		switch e.Profile {
		case "", ProfileOIDC:
			if e.TenantID != "" {
				return fmt.Errorf("IDENTITY_PROVIDERS_FILE: oidc %q: tenant_id is for the profile %q only", e.ID, ProfileEntra)
			}
		case ProfileEntra:
			if err := checkEntraIssuer(e.TenantID, e.Issuer); err != nil {
				return fmt.Errorf("IDENTITY_PROVIDERS_FILE: oidc %q (Entra ID): %v", e.ID, err)
			}
		default:
			return fmt.Errorf("IDENTITY_PROVIDERS_FILE: oidc %q: profile is %q or %q", e.ID, ProfileOIDC, ProfileEntra)
		}
		// The same issuer twice would be the same subjects under two IDs: two accounts per person.
		if other, ok := issuers[e.Issuer]; ok {
			return fmt.Errorf("IDENTITY_PROVIDERS_FILE: oidc %q and %q have the same issuer", other, e.ID)
		}
		issuers[e.Issuer] = e.ID
		if e.AdoptLegacyAccounts {
			adopted++
		}
	}
	if adopted > 1 {
		return errors.New("IDENTITY_PROVIDERS_FILE: at most one oidc entry adopts the accounts made before (adopt_legacy_accounts)")
	}
	domains := make([]application.OIDCEntry, 0, len(f.OIDC))
	for _, e := range f.OIDC {
		domains = append(domains, application.OIDCEntry{ID: e.ID, Domains: e.Domains})
	}
	if err := application.ValidateOIDCDomains(domains); err != nil {
		return fmt.Errorf("IDENTITY_PROVIDERS_FILE: %v", err)
	}
	for _, e := range f.SAML {
		if err := checkID("saml", e.ID, e.Label); err != nil {
			return err
		}
		if err := checkSAMLEntry(e); err != nil {
			return fmt.Errorf("IDENTITY_PROVIDERS_FILE: saml %q: %v", e.ID, err)
		}
		if err := e.SCIM.check(); err != nil {
			return fmt.Errorf("IDENTITY_PROVIDERS_FILE: saml %q: %v", e.ID, err)
		}
		// Two entries for one provider would be two accounts per person; so would its OIDC side.
		if other, ok := issuers[e.EntityID]; ok {
			return fmt.Errorf("IDENTITY_PROVIDERS_FILE: saml %q and %q are the same provider", other, e.ID)
		}
		issuers[e.EntityID] = e.ID
	}
	dirs, adopted := map[string]string{}, 0
	for _, e := range f.Directories {
		if err := checkID("directory", e.ID, e.Label); err != nil {
			return err
		}
		for field, v := range map[string]string{"url": e.URL, "schema": e.Schema, "bind_dn": e.BindDN, "bind_password_file": e.BindPasswordFile, "user_base_dn": e.UserBaseDN, "group_base_dn": e.GroupBaseDN, "role_map_file": e.RoleMapFile} {
			if v == "" {
				return fmt.Errorf("IDENTITY_PROVIDERS_FILE: directory %q: %s is required", e.ID, field)
			}
		}
		key, err := directoryKey(e.URL, e.UserBaseDN)
		if err != nil {
			return fmt.Errorf("IDENTITY_PROVIDERS_FILE: directory %q: %v", e.ID, err)
		}
		if other, ok := dirs[key]; ok {
			return fmt.Errorf("IDENTITY_PROVIDERS_FILE: directories %q and %q are the same directory and base", other, e.ID)
		}
		dirs[key] = e.ID
		if e.AdoptLegacyAccounts {
			adopted++
		}
	}
	if adopted > 1 {
		return errors.New("IDENTITY_PROVIDERS_FILE: at most one directory adopts the accounts made before (adopt_legacy_accounts)")
	}
	return nil
}

// directoryKey is what makes two entries the same directory: its host, without case, and its user
// base, normalized.
func directoryKey(rawURL, userBase string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return "", errors.New("url must be a URL such as ldaps://dc.example:636")
	}
	base, err := NormalizeDN(userBase)
	if err != nil {
		return "", errors.New("user_base_dn is not a DN")
	}
	return strings.ToLower(u.Host) + "|" + base, nil
}

// providerID: 1 to 32 characters of a-z, 0-9 and -.
func providerID(id string) bool {
	if id == "" || len(id) > 32 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// providerLabel: 1 to 64 printable characters, shown on the login screen.
func providerLabel(l string) bool {
	if l == "" || len([]rune(l)) > 64 {
		return false
	}
	for _, c := range l {
		if !unicode.IsPrint(c) {
			return false
		}
	}
	return true
}

// ReadClientSecret reads an OIDC entry's client secret from its file, readable by its owner only.
func ReadClientSecret(e OIDCEntryConfig) (string, error) {
	return readSecretFile(fmt.Sprintf("IDENTITY_PROVIDERS_FILE: oidc %q: client_secret_file", e.ID), e.ClientSecretFile)
}
