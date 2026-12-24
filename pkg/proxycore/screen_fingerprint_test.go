package proxycore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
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

type refusalSink struct {
	floodSink
	refused []bool
}

func (s *refusalSink) ScreenInputRefused(_ context.Context, _ ScreenInput, overBudget bool) {
	s.refused = append(s.refused, overBudget)
}

// The source is told of the input the relay refuses, so that it can audit it (ADR-0206).
func TestServeScreen_TheSourceIsToldOfTheInputRefused(t *testing.T) {
	encode := func(e screenstream.InputEvent) []byte {
		data, err := screenstream.EncodeInput(e)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	key := encode(screenstream.InputEvent{Type: screenstream.InputKey, Flags: screenstream.KeyPressed, Keysym: 'a'})
	clipboard, paste := append([]byte(nil), key...), append([]byte(nil), key...)
	clipboard[1], paste[1] = byte(screenstream.InputClipboard), byte(screenstream.InputPaste)
	for name, test := range map[string]struct {
		input      []byte
		overBudget bool
	}{
		"flood":              {key, true},
		"outside the screen": {encode(screenstream.InputEvent{Type: screenstream.InputPointer, X: 9000, Y: 9000}), false},
		"clipboard":          {clipboard, false},
		"paste":              {paste, false},
	} {
		l, _ := screenListener(&fakeVault{material: []byte("ephemeral-secret")})
		l.ScreenInput = ScreenInputLimits{RatePerSecond: 1, Burst: 3}
		sink := &refusalSink{floodSink: floodSink{event: test.input}}
		err := l.ServeScreen(context.Background(), screenMeta(), &fakeScreenCodec{session: &fakeScreenSession{frames: make(chan screenstream.Message)}}, &fakeFrameRecorder{}, &fakeScreenGate{}, sink)
		if !errors.Is(err, ErrScreenInputInvalid) || len(sink.refused) != 1 || sink.refused[0] != test.overBudget {
			t.Errorf("%s: %v, told %v", name, err, sink.refused)
		}
	}
}
