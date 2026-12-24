package interfaces

import (
	"github.com/openbastion/openbastion/pkg/mtls"
	"net/http"
)

func CallerRules() []mtls.Rule {
	return []mtls.Rule{
		{Method: http.MethodPost, Path: "/internal/v1/establish-session", Callers: []string{mtls.SessionBroker}},
		{Method: http.MethodPost, Path: "/internal/v1/revoke-session", Callers: []string{mtls.SessionBroker}},
		{Method: http.MethodPost, Path: "/internal/v1/inject-vault-secret", Callers: []string{mtls.SessionBroker}},
		{Method: http.MethodPost, Path: "/internal/v1/authorize-paste", Callers: []string{mtls.SessionBroker}},
		{Method: http.MethodPost, Path: "/internal/v1/establish-shadow", Callers: []string{mtls.SessionBroker}},
		{Method: http.MethodPost, Path: "/internal/v1/renew-shadow", Callers: []string{mtls.SessionBroker}},
		{Method: http.MethodPost, Path: "/internal/v1/revoke-shadow", Callers: []string{mtls.SessionBroker}},
		{Method: http.MethodPost, Path: "/internal/v1/prepare-takeover", Callers: []string{mtls.SessionBroker}},
		{Method: http.MethodPost, Path: "/internal/v1/activate-takeover", Callers: []string{mtls.SessionBroker}},
		{Method: http.MethodPost, Path: "/internal/v1/revoke-takeover", Callers: []string{mtls.SessionBroker}},
		{Method: http.MethodGet, Path: "/internal/v1/takeover-screen", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodGet, Path: "/internal/v1/shadow-screen", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodGet, Path: "/internal/v1/screen", Callers: []string{mtls.APIGateway}},
		{Path: "/healthz", Callers: []string{mtls.Any}},
		{Method: http.MethodGet, Path: "/readyz", Callers: []string{mtls.Any}},
	}
}
