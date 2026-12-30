package mtls

// NewCredentialsAt lets the external tests drive the clock and capture the log.
var (
	NewCredentialsAt = newCredentials
	NewPublicAt      = newPublic
)
