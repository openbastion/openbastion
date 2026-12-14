package main

import "testing"

func TestBrowserSSHSFTPEnabledRequiresExplicitBoolean(t *testing.T) {
	for _, tc := range []struct {
		value   string
		want    bool
		wantErr bool
	}{
		{value: "", want: false},
		{value: "false", want: false},
		{value: "true", want: true},
		{value: "yes", wantErr: true},
	} {
		got, err := browserSSHSFTPEnabled(tc.value)
		if (err != nil) != tc.wantErr || (err == nil && got != tc.want) {
			t.Errorf("browserSSHSFTPEnabled(%q)=(%v,%v), want (%v, error=%v)", tc.value, got, err, tc.want, tc.wantErr)
		}
	}
}
