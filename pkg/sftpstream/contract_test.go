package sftpstream

import (
	"errors"
	"testing"
)

func TestValidateBinaryFrame(t *testing.T) {
	if err := ValidateBinaryFrame([]byte{1}); err != nil {
		t.Fatalf("one byte: %v", err)
	}
	if err := ValidateBinaryFrame(make([]byte, MaxFrameBytes)); err != nil {
		t.Fatalf("maximum: %v", err)
	}
	if err := ValidateBinaryFrame(nil); !errors.Is(err, ErrUnsupportedFrame) {
		t.Fatalf("empty: %v", err)
	}
	if err := ValidateBinaryFrame(make([]byte, MaxFrameBytes+1)); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("oversized: %v", err)
	}
}

func TestSubprotocolsAreDistinctFromTerminal(t *testing.T) {
	if BrowserSubprotocol == "" || ProxySubprotocol == "" || BrowserSubprotocol == ProxySubprotocol {
		t.Fatal("SFTP browser and proxy subprotocols must be non-empty and distinct")
	}
	if BrowserSubprotocol == "openbastion.terminal.v1" || ProxySubprotocol == "openbastion.ssh-terminal.v1" {
		t.Fatal("SFTP must not negotiate a terminal subprotocol")
	}
}
