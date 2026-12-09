package engine

import (
	"os"
	"strings"
	"testing"
)

func windowsCredentialForTest(t *testing.T) string {
	t.Helper()
	path := os.Getenv("RDP_WINDOWS_AUTH_FILE")
	if path == "" {
		t.Fatal("RDP_WINDOWS_AUTH_FILE is required for the Windows target tests")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read Windows test credential file: %v", err)
	}
	return strings.TrimSpace(string(data))
}

func windowsKerberosCredentialForTest(t *testing.T) string {
	t.Helper()
	path := os.Getenv("RDP_WINDOWS_KERBEROS_AUTH_FILE")
	if path == "" {
		t.Fatal("RDP_WINDOWS_KERBEROS_AUTH_FILE is required for the Kerberos Windows target tests")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read Windows Kerberos test credential file: %v", err)
	}
	return strings.TrimSpace(string(data))
}
