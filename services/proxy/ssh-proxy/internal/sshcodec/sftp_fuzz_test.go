package sshcodec

import (
	"bytes"
	"path"
	"strings"
	"testing"
	"unicode/utf8"
)

func FuzzReadSFTPPacket(f *testing.F) {
	f.Add([]byte{0, 0, 0, 1, fxpInit})
	f.Add([]byte{0, 0, 0, 0})
	f.Add([]byte{0xff, 0xff, 0xff, 0xff})
	f.Add([]byte{0, 0, 0, 1, fxpOpen})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > MaxSFTPPacket+4 {
			t.Skip()
		}
		_, _ = readPacket(bytes.NewReader(data))
	})
}

func FuzzValidateBrowserSFTPPath(f *testing.F) {
	for _, seed := range []string{".", "file.txt", "nested/report.csv", "../escape", "/etc/passwd", "a/../b", "", strings.Repeat("x", MaxBrowserSFTPPathBytes+1), "répertoire/été.txt", "bad\\name"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, value string) {
		err := validateBrowserSFTPPath(value)
		if err != nil {
			return
		}
		if value == "" || len(value) > MaxBrowserSFTPPathBytes || !utf8.ValidString(value) || strings.ContainsAny(value, "\\\x00") || path.IsAbs(value) || path.Clean(value) != value {
			t.Fatalf("accepted path violates browser SFTP invariants: %q", value)
		}
	})
}
