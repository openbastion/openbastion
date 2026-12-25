package infrastructure_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

// A refused attestation is an integrity failure whatever the answer says; only a well-formed reason
// makes it more precise.
func TestAttestMetadata_WhatARefusalMeans(t *testing.T) {
	for name, c := range map[string]struct {
		body string
		want error
	}{
		"superseded":                       {`{"error":"x","head":{"revision":6},"attested":true}`, domain.ErrMetadataSuperseded},
		"a jump":                           {`{"error":"x","head":{"revision":3},"attested":false}`, domain.ErrMetadataGap},
		"a rollback":                       {`{"error":"x","head":{"revision":6},"attested":false}`, nil},
		"an older Audit Service":           {`{"error":"x","head":{"revision":6}}`, nil},
		"attested, by a head not further":  {`{"head":{"revision":5},"attested":true}`, nil},
		"attested, without a head":         {`{"attested":true}`, nil},
		"one ahead, and refused all alike": {`{"head":{"revision":4}}`, nil},
		"no JSON":                          {`conflict`, nil},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(c.body))
		}))
		err := (&infrastructure.AuditHTTPClient{BaseURL: srv.URL}).AttestMetadata(context.Background(), "s", 5, [32]byte{}, "k1")
		srv.Close()
		if !errors.Is(err, domain.ErrMetadataIntegrity) {
			t.Errorf("%s: %v is not an integrity failure", name, err)
		}
		for _, precise := range []error{domain.ErrMetadataSuperseded, domain.ErrMetadataGap} {
			if errors.Is(err, precise) != (c.want == precise) {
				t.Errorf("%s: %v, want %v", name, err, c.want)
			}
		}
	}
}
