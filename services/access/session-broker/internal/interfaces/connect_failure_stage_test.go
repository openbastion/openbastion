package interfaces

import (
	"errors"
	"testing"
)

func TestConnectFailureStageUsesOnlySafeCategories(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{name: "screen profile", err: errors.New("unavailable: reading the account's screen profile: private detail"), want: "account_screen_profile"},
		{name: "command policy not read", err: errors.New("unavailable: reading the account's command policy: private detail"), want: "account_command_policy"},
		{name: "command policy not enforced", err: errors.New("establishing session on proxy: unavailable: the selected proxy does not enforce the account's command policy"), want: "proxy_command_policy"},
		{name: "account lookup", err: errors.New("resolving account: private detail"), want: "account_lookup"},
		{name: "vault scope", err: errors.New("authorizing vault scope: private detail"), want: "vault_scope"},
		{name: "proxy establish", err: errors.New("establishing session on proxy: private detail"), want: "proxy_establish"},
		{name: "unknown", err: errors.New("private detail"), want: "session_or_policy"},
		{name: "nil", err: nil, want: "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := connectFailureStage(tc.err); got != tc.want {
				t.Fatalf("connectFailureStage() = %q, want %q", got, tc.want)
			}
			if tc.err != nil && connectFailureStage(tc.err) == tc.err.Error() {
				t.Fatal("failure stage must not expose the wrapped error")
			}
		})
	}
}
