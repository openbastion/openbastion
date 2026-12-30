package interfaces

import (
	"net/http"
	neturl "net/url"
	"strings"
)

// Targets declared in Kubernetes (ADR-0242): an administrator reads them, adopts one or sets it aside.
// The Vault decides; what is added here is who asks, from the verified token.

func (g *GatewayServer) handleTargetDeclarations(w http.ResponseWriter, r *http.Request, id identity) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	asked := r.URL.Query()
	q := neturl.Values{"actorRoles": {strings.Join(id.Roles, ",")}}
	for _, name := range []string{"page", "pageSize", "status"} {
		if asked.Has(name) {
			q.Set(name, asked.Get(name))
		}
	}
	g.forwardPassthrough(w, r, http.MethodGet, g.vaultURL+"/vault/v1/target-declarations?"+q.Encode())
}

func (g *GatewayServer) handleTargetDeclarationDecision(w http.ResponseWriter, r *http.Request, id identity) {
	decision := r.PathValue("decision")
	if decision != "adoption" && decision != "dismissal" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !g.admitVaultAccountAction(w, id) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	body, ok := bodyWithIdentity(w, r, map[string]any{"actorRoles": id.Roles, "actorId": id.UserID})
	if !ok {
		return
	}
	g.forwardJSON(w, r.Context(), http.MethodPost, g.vaultURL+"/vault/v1/target-declarations/"+neturl.PathEscape(r.PathValue("namespace"))+
		"/"+neturl.PathEscape(r.PathValue("name"))+"/"+decision, body)
}
