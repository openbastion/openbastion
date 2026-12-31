package interfaces

import (
	"context"
	"net/http"
	neturl "net/url"
	"strings"
	"time"
)

// Remote sites and their agents (ADR-0250), when the installation runs Agent Control: it decides, and
// what is added here is who asks, from the verified token.

// WithAgentControlURL gives the routes of the sites somewhere to go; without it they answer 501, and no
// account can name a site.
func (g *GatewayServer) WithAgentControlURL(url string) *GatewayServer {
	g.agentControlURL = url
	return g
}

func (g *GatewayServer) handleSites(w http.ResponseWriter, r *http.Request, id identity) {
	switch r.Method {
	case http.MethodGet:
		if g.hasAgentControl(w) {
			g.forwardPassthrough(w, r, http.MethodGet, g.agentControlURL+"/agents/v1/sites?"+neturl.Values{"actorRoles": {strings.Join(id.Roles, ",")}}.Encode())
		}
	case http.MethodPost:
		g.changeSites(w, r, id, "/agents/v1/sites")
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (g *GatewayServer) handleSiteAgents(w http.ResponseWriter, r *http.Request, id identity) {
	path := "/agents/v1/sites/" + neturl.PathEscape(r.PathValue("site")) + "/agents"
	if agent := r.PathValue("agent"); agent != "" {
		action := r.PathValue("action")
		if action != "enrollment" && action != "revocation" {
			http.NotFound(w, r)
			return
		}
		path += "/" + neturl.PathEscape(agent) + "/" + action
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	g.changeSites(w, r, id, path)
}

func (g *GatewayServer) changeSites(w http.ResponseWriter, r *http.Request, id identity, path string) {
	if !g.hasAgentControl(w) || !g.admitVaultAccountAction(w, id) {
		return
	}
	body, ok := map[string]any{"actorRoles": id.Roles, "actorId": id.UserID}, true
	if r.PathValue("action") == "" { // the others say everything in their path
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		if body, ok = bodyWithIdentity(w, r, body); !ok {
			return
		}
	}
	w.Header().Set("Cache-Control", "no-store") // an enrolment token is in some of the answers
	g.forwardJSON(w, r.Context(), http.MethodPost, g.agentControlURL+path, body)
}

func (g *GatewayServer) hasAgentControl(w http.ResponseWriter) bool {
	if g.agentControlURL == "" {
		http.Error(w, "this installation has no remote sites (AGENT_CONTROL_URL)", http.StatusNotImplemented)
		return false
	}
	return true
}

// siteExists refuses an account whose site nobody declared: its sessions would never open, and the site
// of an account does not change. The Vault keeps the name, and Agent Control the sites.
func (g *GatewayServer) siteExists(w http.ResponseWriter, ctx context.Context, account map[string]any) bool {
	for name, value := range account {
		site, isText := value.(string)
		if !strings.EqualFold(name, "site") || !isText || site == "" {
			continue // the Vault refuses what is not a text
		}
		if !g.hasAgentControl(w) {
			return false
		}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.agentControlURL+"/agents/v1/sites/"+neturl.PathEscape(site), nil)
		if err != nil {
			internalError(w, err)
			return false
		}
		resp, err := g.httpClient.Do(req)
		if err != nil {
			http.Error(w, "upstream unavailable", http.StatusBadGateway)
			return false
		}
		_ = resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusNoContent:
		case http.StatusNotFound:
			http.Error(w, "no such site: declare it first", http.StatusBadRequest)
			return false
		default:
			http.Error(w, "upstream unavailable", http.StatusBadGateway)
			return false
		}
	}
	return true
}
