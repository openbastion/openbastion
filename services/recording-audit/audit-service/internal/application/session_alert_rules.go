package application

import (
	"fmt"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

const SessionAlertCatalogVersion = "v4"

type SessionAlertRule struct {
	ID           string
	Version      string
	Emitter      string
	Action       string
	ResourceType string
	Severity     domain.AlertSeverity
	Summary      string
}

// SessionAlertRules is an immutable server-side catalogue. A rule is enabled only
// for a producer/action pair already present in the authenticated audit contract.
func SessionAlertRules() []SessionAlertRule {
	rules, _ := SessionAlertRulesForVersion(SessionAlertCatalogVersion)
	return rules
}

// SessionAlertRulesForVersion retains immutable catalogues so an outbox item is always
// evaluated with the exact rule set captured when its source event was appended.
func SessionAlertRulesForVersion(version string) ([]SessionAlertRule, bool) {
	switch version {
	case "v1":
		return []SessionAlertRule{
			{ID: "session.breakglass-requested", Version: "v1", Emitter: mtls.SessionBroker, Action: "session.breakglass_requested", ResourceType: "session", Severity: domain.AlertHigh, Summary: "A break-glass session was requested"},
			{ID: "session.secret-injection-failed.ssh", Version: "v1", Emitter: mtls.SSHProxy, Action: "session.secret_injection_failed", ResourceType: "session", Severity: domain.AlertHigh, Summary: "Secret injection failed during an SSH session"},
			{ID: "session.secret-injection-failed.rdp-vnc", Version: "v1", Emitter: mtls.RDPVNCProxy, Action: "session.secret_injection_failed", ResourceType: "session", Severity: domain.AlertHigh, Summary: "Secret injection failed during an RDP or VNC session"},
		}, true
	case "v2": // v1, and the reevaluation of open sessions that nobody answers (ADR-0223)
		rules, _ := SessionAlertRulesForVersion("v1")
		for i := range rules {
			rules[i].Version = "v2"
		}
		return append(rules, SessionAlertRule{ID: "session.reevaluation-unavailable", Version: "v2", Emitter: mtls.SessionBroker, Action: "session.reevaluation_unavailable",
			ResourceType: "session", Severity: domain.AlertHigh, Summary: "Open sessions can no longer be reevaluated"}), true
	case "v3": // v2, and the command policy of an SSH account (ADR-0228)
		rules, _ := SessionAlertRulesForVersion("v2")
		for i := range rules {
			rules[i].Version = "v3"
		}
		return append(rules,
			SessionAlertRule{ID: "session.command-alerted", Version: "v3", Emitter: mtls.SSHProxy, Action: "session.command_alerted",
				ResourceType: "session", Severity: domain.AlertHigh, Summary: "A command that the account's policy signals was run"},
			SessionAlertRule{ID: "session.command-refused", Version: "v3", Emitter: mtls.SSHProxy, Action: "session.command_refused",
				ResourceType: "session", Severity: domain.AlertMedium, Summary: "A command was refused by the account's policy"}), true
	case "v4": // v3, and the same policy on a Kubernetes account (ADR-0238)
		rules, _ := SessionAlertRulesForVersion("v3")
		for i := range rules {
			rules[i].Version = "v4"
		}
		return append(rules,
			SessionAlertRule{ID: "session.command-alerted.kubernetes", Version: "v4", Emitter: mtls.KubernetesProxy, Action: "session.command_alerted",
				ResourceType: "session", Severity: domain.AlertHigh, Summary: "A command that the account's policy signals was run in a pod"},
			SessionAlertRule{ID: "session.command-refused.kubernetes", Version: "v4", Emitter: mtls.KubernetesProxy, Action: "session.command_refused",
				ResourceType: "session", Severity: domain.AlertMedium, Summary: "A command was refused in a pod by the account's policy"}), true
	default:
		return nil, false
	}
}

// MatchSessionAlertRule is the simple current-catalogue matcher used by ingestion callers.
func MatchSessionAlertRule(event *domain.Event) (SessionAlertRule, bool) {
	return MatchSessionAlert(event)
}

func MatchSessionAlert(event *domain.Event) (SessionAlertRule, bool) {
	rule, matched, _ := MatchSessionAlertForVersion(event, SessionAlertCatalogVersion)
	return rule, matched
}

func MatchSessionAlertForVersion(event *domain.Event, version string) (SessionAlertRule, bool, error) {
	rules, supported := SessionAlertRulesForVersion(version)
	if !supported {
		return SessionAlertRule{}, false, fmt.Errorf("unsupported session alert catalogue version %q", version)
	}
	// A denied break-glass request is still a security-relevant request; its
	// outcome does not suppress the alert.
	for _, rule := range rules {
		if event != nil && event.Emitter == rule.Emitter && event.Action == rule.Action && event.ResourceType == rule.ResourceType {
			if rule.Action == "session.secret_injection_failed" && event.Success {
				return SessionAlertRule{}, false, nil
			}
			return rule, true, nil
		}
	}
	return SessionAlertRule{}, false, nil
}
