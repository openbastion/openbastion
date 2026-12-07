package application

// Detection of the identity provider by the domain of the identifier (ADR-0180): an indication,
// never an authorization. The answer depends on the identifier and the configuration only — no
// account is looked up, nothing is read from a store, nothing is logged or audited.

import (
	"errors"
	"fmt"
	"strings"
)

const (
	// MaxDiscoverIdentifier bounds the identifier a discovery reads, and the login_hint passed
	// to the provider (ADR-0180 §2, §4), in bytes.
	MaxDiscoverIdentifier = 256
	// MaxDomainsPerProvider bounds the domains one provider declares (ADR-0180 §1).
	MaxDomainsPerProvider = 32

	MethodOIDC     = "oidc"
	MethodPassword = "password"
)

var (
	// ErrIdentifierTooLong: a discovery of more than MaxDiscoverIdentifier bytes (400).
	ErrIdentifierTooLong = errors.New("the identifier is longer than 256 bytes")
	// ErrBadLoginHint: a login hint too long or with a control character (400).
	ErrBadLoginHint = errors.New("the login hint is longer than 256 bytes or holds a control character")
)

// Discovery is the answer: MethodPassword, or MethodOIDC with the provider's ID (which may be ""
// for the provider of the OIDC_* variables, as GET /auth/oidc says it).
type Discovery struct {
	Method   string
	Provider string
}

// ValidateOIDCDomains checks the domains the entries declare (ADR-0180 §1): each a lowercase
// ASCII host name (Punycode for an internationalized one), no wildcard, at most 32 per provider,
// none declared twice — by the same provider or by two. An error refuses the start.
func ValidateOIDCDomains(entries []OIDCEntry) error {
	seen := map[string]string{}
	for _, e := range entries {
		if len(e.Domains) > MaxDomainsPerProvider {
			return fmt.Errorf("identity provider %q declares %d domains: at most %d", e.ID, len(e.Domains), MaxDomainsPerProvider)
		}
		for _, d := range e.Domains {
			if !validDomain(d) {
				return fmt.Errorf("identity provider %q declares the domain %q, which is not a lowercase ASCII domain name (Punycode for an internationalized one, no wildcard)", e.ID, d)
			}
			if other, dup := seen[d]; dup {
				return fmt.Errorf("the domain %q is declared twice (identity providers %q and %q)", d, other, e.ID)
			}
			seen[d] = e.ID
		}
	}
	return nil
}

// validDomain: two labels or more, each 1 to 63 of a-z, 0-9 and '-', neither starting nor ending
// with '-'; 253 bytes at most; no trailing dot.
func validDomain(d string) bool {
	if len(d) == 0 || len(d) > 253 {
		return false
	}
	labels := strings.Split(d, ".")
	if len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if len(l) == 0 || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for i := 0; i < len(l); i++ {
			c := l[i]
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

// ParseDomainList reads OIDC_DOMAINS: comma-separated, blanks around each ignored, empty items
// refused. The syntax of each is ValidateOIDCDomains's.
func ParseDomainList(v string) ([]string, error) {
	if strings.TrimSpace(v) == "" {
		return nil, nil
	}
	var out []string
	for _, d := range strings.Split(v, ",") {
		d = strings.TrimSpace(d)
		if d == "" {
			return nil, errors.New("OIDC_DOMAINS has an empty item")
		}
		out = append(out, d)
	}
	return out, nil
}

// Discover says where an identifier should log in (ADR-0180 §2): MethodOIDC and the provider when
// it is local@domain and the domain, in lowercase, is exactly one a provider declared and that
// provider offers application; MethodPassword otherwise. Nothing imposes the provider (§5):
// password login stays open to the same name.
func (s *AuthenticationService) Discover(identifier, application string) (Discovery, error) {
	if len(identifier) > MaxDiscoverIdentifier {
		return Discovery{}, ErrIdentifierTooLong
	}
	if !KnownApplication(application) {
		return Discovery{}, ErrUnknownApplication
	}
	password := Discovery{Method: MethodPassword}
	at := strings.LastIndexByte(identifier, '@')
	if at <= 0 || at == len(identifier)-1 {
		return password, nil
	}
	domain := asciiLower(strings.TrimSpace(identifier[at+1:]))
	for i := range s.oidcProviders {
		e := &s.oidcProviders[i]
		for _, d := range e.domains {
			if d == domain {
				if !e.offers(application) {
					return password, nil
				}
				return Discovery{Method: MethodOIDC, Provider: e.info.ID}, nil
			}
		}
	}
	return password, nil
}

// asciiLower lowers A-Z only: a byte beyond ASCII stays as it is, and such a domain matches no
// declared one. strings.ToLower is not used: it folds U+212A KELVIN SIGN into 'k', and a domain
// that only looks declared would be oriented.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// validLoginHint: at most 256 bytes, no control character (ADR-0180 §4).
func validLoginHint(h string) bool {
	if len(h) > MaxDiscoverIdentifier {
		return false
	}
	for _, r := range h {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}
