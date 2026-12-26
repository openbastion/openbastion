package interfaces_test

// The length of an ordinary session, over HTTP: the bounds the public contract states (1 to 480
// minutes, 60 when the field is absent) are the Broker's to hold — the Gateway relays the field.

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func askForMinutes(field string) string {
	return `{"requestedBy":"alice","actorRoles":["sre"],"targetAccountId":"acc1","protocol":"ssh","justification":"patch the database"` + field + `}`
}

func TestCreateSession_RefusesADurationOutsideTheContract(t *testing.T) {
	for _, minutes := range []string{"-5", "0", "481", "525600", "9223372036854775807"} {
		audit := &approvalAudit{}
		rec := send(approvalService(allowAuthz{}, audit), http.MethodPost, "/sessions", askForMinutes(`,"durationMinutes":`+minutes))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s minutes: status %d, want 400 (%s)", minutes, rec.Code, rec.Body)
		}
		if len(audit.events) != 1 || audit.events[0].action != "session.create" || audit.events[0].success {
			t.Errorf("%s minutes: the refusal is not one failed session.create: %+v", minutes, audit.events)
		}
	}
}

func TestCreateSession_GrantsTheDurationOfTheContract(t *testing.T) {
	for field, want := range map[string]time.Duration{
		"":                        60 * time.Minute, // the contract's default
		`,"durationMinutes":null`: 60 * time.Minute,
		`,"durationMinutes":1`:    time.Minute,
		`,"durationMinutes":480`:  480 * time.Minute,
	} {
		rec := send(approvalService(allowAuthz{}, quietAudit{}), http.MethodPost, "/sessions", askForMinutes(field))
		if rec.Code != http.StatusCreated {
			t.Errorf("%q: status %d (%s)", field, rec.Code, rec.Body)
			continue
		}
		var got struct{ CreatedAt, ExpiresAt time.Time }
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		// expiresAt is written to the second, createdAt is not.
		if length := got.ExpiresAt.Sub(got.CreatedAt.Truncate(time.Second)); length != want {
			t.Errorf("%q: the session lasts %s, want %s", field, length, want)
		}
	}
}

// A break-glass has no default length: it is named, within the platform's own limit (ADR-0009).
func TestCreateSession_BreakGlassWithoutADurationIsStillRefused(t *testing.T) {
	// A limit above the ordinary default: that default would be granted if it were applied here.
	svc := approvalService(allowAuthz{}, quietAudit{}).WithBreakGlass(120)
	rec := send(svc, http.MethodPost, "/sessions", askForMinutes(`,"breakGlass":true`))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status %d, want 403 (%s)", rec.Code, rec.Body)
	}
}
