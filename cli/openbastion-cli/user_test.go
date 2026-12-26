package main

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestUserChange_WhatIsRefusedBeforeTheNetwork(t *testing.T) {
	t.Setenv("INTERNAL_TLS", "required")
	for args, want := range map[string]string{
		"user disable -authn https://a:1 -username a":                     "user disable needs -authn, -username and -reason",
		"user disable -authn https://a:1 -reason r":                       "user disable needs -authn, -username and -reason",
		"user enable -username a -reason r":                               "user enable needs -authn, -username and -reason",
		"user set-roles -authn https://a:1 -username a -reason r":         "needs -roles",
		"user set-roles -authn https://a:1 -username a -roles r":          "user set-roles needs -authn, -username and -reason",
		"user disable -authn https://a:1 -username a -reason r":           "TLS_",
		"user activation-code -authn https://a:1 -username a":             "user activation-code needs -authn, -username and -reason",
		"user activation-code -authn https://a:1 -username a -reason r":   "TLS_",
		"user set-roles -authn https://a:1 -username a -roles= -reason r": "TLS_",
	} {
		if err := run(strings.Fields(args), strings.NewReader(""), &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", args, err, want)
		}
	}
}

func TestRoleList_AnEmptyListIsOne(t *testing.T) {
	if got := roleList(" a, ,b,"); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("%v", got)
	}
	raw, _ := json.Marshal(roleList(""))
	if string(raw) != "[]" { // null would be a list forgotten
		t.Fatalf("%s", raw)
	}
}
