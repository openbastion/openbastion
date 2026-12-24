package proxycore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/openbastion/openbastion/pkg/screenstream"
)

// A key event has so few possible values that whoever reads the audit or the recording's events could
// hash them all and read back what was typed, passwords included. The fingerprint kept is keyed.
func TestServeScreen_WhatWasTypedCannotBeReadBackFromTheFingerprints(t *testing.T) {
	vault := &fakeVault{material: []byte("ephemeral-secret")}
	l, _ := screenListener(vault)
	l.ScreenInput = ScreenInputLimits{RatePerSecond: 1, Burst: 3}
	typed, err := screenstream.EncodeInput(screenstream.InputEvent{Type: screenstream.InputKey, Flags: screenstream.KeyPressed, Keysym: 'a'})
	if err != nil {
		t.Fatal(err)
	}
	dictionary := map[string]rune{}
	for key := rune(0x20); key < 0x250; key++ {
		event, err := screenstream.EncodeInput(screenstream.InputEvent{Type: screenstream.InputKey, Flags: screenstream.KeyPressed, Keysym: uint32(key)})
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(event)
		dictionary[hex.EncodeToString(sum[:])] = key
	}
	fingerprints := map[string]bool{}
	for range 2 { // two sessions, three times the same key in each: the flood ends them
		recorder := &fakeFrameRecorder{}
		session := &fakeScreenSession{frames: make(chan screenstream.Message)}
		_ = l.ServeScreen(context.Background(), screenMeta(), &fakeScreenCodec{session: session}, recorder, &fakeScreenGate{}, &floodSink{event: typed})
		if len(recorder.inputEvents) != 3 {
			t.Fatalf("%d inputs recorded, want 3", len(recorder.inputEvents))
		}
		for _, event := range recorder.inputEvents {
			if key, found := dictionary[event.SHA256]; found {
				t.Fatalf("the audit gives back the key typed: %q", key)
			}
			if raw, err := hex.DecodeString(event.SHA256); err != nil || len(raw) != sha256.Size {
				t.Fatalf("fingerprint %q is not 64 hexadecimal digits", event.SHA256)
			}
			fingerprints[event.SHA256] = true
		}
	}
	if len(fingerprints) != 6 {
		t.Fatalf("%d fingerprints for 6 inputs: the same key is recognized from one input to the next", len(fingerprints))
	}
}
