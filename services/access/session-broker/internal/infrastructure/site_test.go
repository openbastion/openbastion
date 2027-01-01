package infrastructure_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/sshtunnel"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

// A proxy of an earlier version does not know the field: it would connect to the address in its own
// network, where it is another machine (ADR-0250 § 6). Its ticket is given to nobody.
func TestProxyClient_TheSiteIsAcknowledgedOrTheSessionDoesNotOpen(t *testing.T) {
	for name, tc := range map[string]struct {
		site, answer string
		opens        bool
	}{
		"said": {"paris", "paris", true}, "an earlier proxy": {"paris", "", false}, "another site": {"paris", "rome", false},
		"direct": {"", "", true}, "a site nobody asked for": {"", "paris", false},
	} {
		var sent map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sent = nil
			_ = json.NewDecoder(r.Body).Decode(&sent)
			_ = json.NewEncoder(w).Encode(map[string]string{"connection_ticket": "t", "proxy_endpoint": "p:1", "site": tc.answer})
		}))
		client := &infrastructure.ProxyClientHTTPClient{BaseURL: srv.URL}
		_, ticket, err := client.EstablishSessionWithSSHTunnelPolicy(context.Background(), "s", "ssh", "10.0.0.1:22", "root", "scope", time.Minute, false, domain.ClipboardRights{}, domain.ScreenChoice{}, domain.BrowserSFTPPolicy{},
			"op", "acc", false, sshtunnel.Policy{}, cmdpolicy.Policy{}, tc.site)
		srv.Close()
		if (err == nil) != tc.opens || (ticket != "") != tc.opens {
			t.Errorf("%s: ticket %q, %v", name, ticket, err)
		}
		if got, _ := sent["site"].(string); got != tc.site {
			t.Errorf("%s: sent %v", name, sent)
		}
	}
}
