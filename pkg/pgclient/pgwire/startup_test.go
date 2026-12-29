package pgwire

import (
	"errors"
	"strings"
	"testing"
)

func TestReadStartupRequest_TakesWhatTheCommonDriversSay(t *testing.T) {
	r, err := ReadStartupRequest(map[string]string{ // pgJDBC, under DBeaver
		"user": "readonly", "database": "ledger", "client_encoding": "UTF8", "DateStyle": "ISO", "TimeZone": "Europe/Paris", "extra_float_digits": "2", "application_name": "DBeaver 24 - Main"})
	if err != nil || r.ApplicationName != "DBeaver 24 - Main" || len(r.Parameters) != 3 || r.Parameters["timezone"] != "Europe/Paris" {
		t.Fatalf("%+v %v", r, err)
	}
	if r, err = ReadStartupRequest(map[string]string{"user": "ledger", "fallback_application_name": "psql"}); err != nil || r.Database != "ledger" || r.ApplicationName != "psql" {
		t.Fatalf("%+v %v", r, err)
	}
	if !r.Matches("ledger", "ledger") || r.Matches("ledger", "other") || r.Matches("other", "ledger") || r.Matches("LEDGER", "ledger") || (StartupRequest{}).Matches("", "") {
		t.Fatal("the identity is not compared exactly")
	}
}

func TestReadStartupRequest_RefusesEverythingElse(t *testing.T) {
	for name, value := range map[string]string{
		"options": "-c role=superuser", "replication": "true", "role": "postgres", "search_path": "evil", "_pq_.x": "1", "USER": "postgres", "Client_Encoding": "LATIN1",
		"client_encoding": "LATIN1", "application_name": "bad\nname", "DateStyle": "SQL, DMY", "TimeZone": "UTC'; x", "extra_float_digits": "4",
	} {
		_, err := ReadStartupRequest(map[string]string{"user": "readonly", "database": "ledger", name: value})
		if !errors.Is(err, ErrStartupParameter) || !strings.Contains(err.Error(), name) || strings.Contains(err.Error(), value) {
			t.Errorf("%s=%q: %v", name, value, err)
		}
	}
	for range 20 { // a map has no order
		if _, err := ReadStartupRequest(map[string]string{"user": "u", "TimeZone": "UTC", "timezone": "GMT"}); !errors.Is(err, ErrStartupParameter) {
			t.Fatalf("the same setting twice: %v", err)
		}
	}
	if r, err := ReadStartupRequest(map[string]string{"user": "u", "datestyle": "ISO, MDY"}); err != nil || r.Parameters["datestyle"] != "ISO, MDY" { // lib/pq
		t.Errorf("%+v %v", r, err)
	}
	if _, err := ReadStartupRequest(map[string]string{"database": "ledger"}); !errors.Is(err, ErrMalformedPacket) {
		t.Errorf("no user: %v", err)
	}
	if _, err := ReadStartupRequest(map[string]string{"user": "u", strings.Repeat("\x1b", 500): "x"}); err == nil || strings.Contains(err.Error(), "\x1b") || len(err.Error()) > 200 {
		t.Errorf("what is said back is not bounded: %v", err)
	}
}
