package interfaces

import (
	"net/http"
	neturl "net/url"
	"strconv"
	"strings"
	"time"
)

// The hosts a Security Agent watches, and what it saw there (ADR-0251), when the installation runs Host
// Telemetry: it decides and audits, and what is added here is who asks, from the verified token.

// WithHostTelemetryURL gives the routes of the hosts somewhere to go; without it they answer 501.
func (g *GatewayServer) WithHostTelemetryURL(url string) *GatewayServer {
	g.hostTelemetryURL = url
	return g
}

func (g *GatewayServer) hasHostTelemetry(w http.ResponseWriter) bool {
	if g.hostTelemetryURL == "" {
		http.Error(w, "this installation watches no host (HOST_TELEMETRY_URL)", http.StatusNotImplemented)
		return false
	}
	return true
}

func (g *GatewayServer) handleHosts(w http.ResponseWriter, r *http.Request, id identity) {
	switch r.Method {
	case http.MethodGet:
		if g.hasHostTelemetry(w) {
			w.Header().Set("Cache-Control", "no-store")
			g.forwardPassthrough(w, r, http.MethodGet, g.hostTelemetryURL+"/host-telemetry/v1/hosts?"+neturl.Values{"actorRoles": {strings.Join(id.Roles, ",")}}.Encode())
		}
	case http.MethodPost:
		if !g.hasHostTelemetry(w) || !g.admitVaultAccountAction(w, id) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		if body, ok := bodyWithIdentity(w, r, map[string]any{"actorRoles": id.Roles, "actorId": id.UserID}); ok {
			g.changeHost(w, r, "", body)
		}
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (g *GatewayServer) handleHost(w http.ResponseWriter, r *http.Request, id identity) {
	action := r.PathValue("action")
	if action != "enrollment" && action != "revocation" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if g.hasHostTelemetry(w) && g.admitVaultAccountAction(w, id) {
		g.changeHost(w, r, "/"+neturl.PathEscape(r.PathValue("host"))+"/"+action, map[string]any{"actorRoles": id.Roles, "actorId": id.UserID})
	}
}

func (g *GatewayServer) changeHost(w http.ResponseWriter, r *http.Request, path string, body map[string]any) {
	w.Header().Set("Cache-Control", "no-store") // an enrolment token is in some of the answers
	g.forwardJSON(w, r.Context(), http.MethodPost, g.hostTelemetryURL+"/host-telemetry/v1/hosts"+path, body)
}

// handleHostEvents serves GET /host-events. Host Telemetry writes on the audit trail who read what before
// it answers.
func (g *GatewayServer) handleHostEvents(w http.ResponseWriter, r *http.Request, id identity) {
	if !readOnlyNoStore(w, r) || !g.hasHostTelemetry(w) {
		return
	}
	search, ok := hostEventsSearch(r.URL.RawQuery)
	if !ok {
		http.Error(w, "only from, to, host, kind, account, address, origin, limit and cursor are accepted, each at most once", http.StatusBadRequest)
		return
	}
	search["actorRoles"], search["actorId"] = id.Roles, id.UserID
	g.forwardJSON(w, r.Context(), http.MethodPost, g.hostTelemetryURL+"/host-telemetry/v1/events/search", search)
}

// hostEventsSearch reads the client's query. Whether its values can be used is Host Telemetry's to say.
func hostEventsSearch(rawQuery string) (map[string]any, bool) {
	query, err := neturl.ParseQuery(rawQuery)
	if err != nil {
		return nil, false
	}
	out := map[string]any{}
	for name, values := range query {
		if len(values) != 1 || values[0] == "" || !boundedAuditText(values[0]) {
			return nil, false
		}
		switch name {
		case "from", "to":
			t, err := time.Parse(time.RFC3339Nano, values[0])
			if err != nil {
				return nil, false
			}
			out[name] = t
		case "limit":
			n, err := strconv.Atoi(values[0])
			if err != nil || n < 1 { // 0 would be the default there
				return nil, false
			}
			out[name] = n
		case "host", "kind", "account", "address", "origin", "cursor":
			out[name] = values[0]
		default:
			return nil, false
		}
	}
	return out, true
}
