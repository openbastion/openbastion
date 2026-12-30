package application

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
)

// A federated login ends in the browser tab that began it (ADR-0243 rule 6). The page draws a
// secret, keeps it, and starts with its SHA-256 alone; the callback brings the secret. Without this,
// anyone could begin a login, authenticate as themselves, and have somebody else open the return
// link: that person would work in the account of the one who sent it.

// ErrBadBrowserChallenge: the start names a challenge that is not a SHA-256 in unpadded base64url (400).
var ErrBadBrowserChallenge = errors.New("the browser challenge is not a SHA-256 in base64url")

func validBrowserChallenge(c string) bool {
	if c == "" {
		return true
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(c)
	return err == nil && len(raw) == sha256.Size
}

// sameBrowser: both absent, or the secret is the challenge's. A secret for an attempt that has no
// challenge is refused too: the tab holding it began another login than the one coming back.
func sameBrowser(challenge, secret string) bool {
	if challenge == "" || secret == "" {
		return challenge == secret
	}
	sum := sha256.Sum256([]byte(secret))
	return subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(challenge)) == 1
}
