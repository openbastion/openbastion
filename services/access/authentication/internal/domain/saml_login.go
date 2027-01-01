package domain

import (
	"context"
	"time"
)

// SAMLLogin is what a verified SAML assertion said, kept between the provider's answer and the page
// that ends the login (ADR-0243): under the SHA-256 of its code, for a minute, taken once.
type SAMLLogin struct {
	CodeHash              []byte
	Provider, Application string
	BrowserChallenge      string
	Subject, DisplayName  string
	Roles                 []string
	ExpiresAt             time.Time
}

// SAMLLoginRepository keeps these logins.
type SAMLLoginRepository interface {
	SaveSAMLLogin(ctx context.Context, l SAMLLogin) error
	// TakeSAMLLogin removes and returns the login of codeHash; ErrAttemptNotFound if there is none.
	TakeSAMLLogin(ctx context.Context, codeHash []byte) (SAMLLogin, error)
}
