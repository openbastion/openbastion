package domain

// AuditEvent is what the creation or the withdrawal of a policy writes to the audit (ADR-0225 §9,
// ADR-0231). Owed, it is kept with the change, then sent until the Audit Service takes it; Seq is its number there.
type AuditEvent struct {
	Seq          int64
	ActorID      string
	Action       string
	ResourceType string
	ResourceID   string
	Details      map[string]string
}
