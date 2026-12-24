package domain

// AuditEvent is what the creation of a policy writes to the audit (ADR-0225 §9). Owed, it is kept with
// the policy, then sent until the Audit Service takes it; Seq is its number there.
type AuditEvent struct {
	Seq          int64
	ActorID      string
	Action       string
	ResourceType string
	ResourceID   string
	Details      map[string]string
}
