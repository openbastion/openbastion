package infrastructure_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

func TestUserDirectoryClient(t *testing.T) {
	for _, c := range []struct {
		name, body string
		status     int
		want       string // empty: an error
	}{
		{"active", `{"user_id":"user_1","exists":true,"active":true,"roles":["dba"]}`, 200, "{true true [dba]}"},
		{"active without a role", `{"user_id":"user_1","exists":true,"active":true,"roles":[]}`, 200, "{true true []}"},
		{"disabled", `{"user_id":"user_1","exists":true,"active":false,"roles":[]}`, 200, "{true false []}"},
		{"unknown", `{"user_id":"user_1","exists":false,"active":false,"roles":[]}`, 200, "{false false []}"},
		{"somebody else", `{"user_id":"user_2","exists":true,"active":true,"roles":["dba"]}`, 200, ""},
		{"active and unknown", `{"user_id":"user_1","exists":false,"active":true,"roles":["dba"]}`, 200, ""},
		{"no state is not a refusal", `{"user_id":"user_1"}`, 200, ""},
		{"no word of its activity", `{"user_id":"user_1","exists":true,"roles":["dba"]}`, 200, ""},
		{"no roles", `{"user_id":"user_1","exists":true,"active":true}`, 200, ""},
		{"not JSON", `<html>`, 200, ""},
		{"down", `{"user_id":"user_1","exists":true,"active":true,"roles":["dba"]}`, 503, ""},
		{"not found is not a refusal", ``, 404, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/auth/v1/internal/users/user_1/authorization-context" {
					t.Errorf("%s %s", r.Method, r.URL.Path)
				}
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			}))
			defer srv.Close()
			got, err := (&infrastructure.UserDirectoryHTTPClient{BaseURL: srv.URL}).GetUserAuthorization(context.Background(), "user_1")
			if c.want == "" && err == nil || c.want != "" && (err != nil || fmt.Sprint(got) != c.want) {
				t.Fatalf("%+v %v, want %q", got, err, c.want)
			}
		})
	}
}
