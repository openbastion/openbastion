package cluster

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
)

type rulesReview struct {
	Status struct {
		ResourceRules []struct {
			Verbs     []string `json:"verbs"`
			APIGroups []string `json:"apiGroups"`
			Resources []string `json:"resources"`
		} `json:"resourceRules"`
		NonResourceRules []struct {
			Verbs []string `json:"verbs"`
			URLs  []string `json:"nonResourceURLs"`
		} `json:"nonResourceRules"`
		Incomplete bool `json:"incomplete"`
	} `json:"status"`
}

// permitted is all a token may do in the namespace of its account: read pods, open a shell in them, and
// ask what every account may ask about itself.
var permitted = map[string][]string{
	"/pods":      {"get", "list", "watch"},
	"/pods/exec": {"get", "create"},
	"authorization.k8s.io/selfsubjectaccessreviews": {"create"},
	"authorization.k8s.io/selfsubjectrulesreviews":  {"create"},
	"authentication.k8s.io/selfsubjectreviews":      {"create"},
}

// discovery is what every cluster lets any account read of the API itself.
var discovery = []string{"/healthz", "/livez", "/readyz", "/version", "/api", "/apis", "/openapi", "/.well-known/openid-configuration", "/openid/v1/jwks"}

// CheckRights asks the cluster what the token may do in the namespace, and refuses one that may do more
// than open a shell (ADR-0238 §7). incomplete: the cluster says that its answer may lack rights.
func (c *Client) CheckRights(ctx context.Context) (incomplete bool, err error) {
	body, err := json.Marshal(map[string]any{"apiVersion": "authorization.k8s.io/v1", "kind": "SelfSubjectRulesReview", "spec": map[string]string{"namespace": c.target.Namespace}})
	if err != nil {
		return false, err
	}
	var review rulesReview
	if err := c.ask(ctx, http.MethodPost, "/apis/authorization.k8s.io/v1/selfsubjectrulesreviews", body, http.StatusCreated, &review); err != nil {
		return false, err
	}
	return review.Status.Incomplete, review.judge()
}

func (r rulesReview) judge() error {
	tooBroad := func(what string) error { return &Refusal{Code: CodeTokenTooBroad, Detail: printable(what)} }
	for _, rule := range r.Status.ResourceRules {
		for _, group := range rule.APIGroups {
			for _, resource := range rule.Resources {
				for _, verb := range rule.Verbs {
					if !slices.Contains(permitted[group+"/"+resource], verb) {
						return tooBroad(verb + " " + strings.TrimPrefix(group+"/"+resource, "/"))
					}
				}
			}
		}
	}
	for _, rule := range r.Status.NonResourceRules {
		for _, address := range rule.URLs {
			path := strings.TrimSuffix(strings.TrimSuffix(address, "*"), "/")
			for _, verb := range rule.Verbs {
				if (verb != "get" && verb != "head") || !slices.Contains(discovery, path) {
					return tooBroad(verb + " " + address)
				}
			}
		}
	}
	return nil
}

// printable bounds a word of the cluster's before it is written in the audit.
func printable(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e {
			return '?'
		}
		return r
	}, s)
	return s[:min(len(s), 200)]
}
