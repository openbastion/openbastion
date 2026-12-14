package terminalstream

import (
	"errors"
	"strings"
	"testing"
)

func TestDecodeResize(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
		want Resize
	}{
		{"minimum", `{"type":"resize","cols":20,"rows":5}`, Resize{Type: "resize", Cols: 20, Rows: 5}},
		{"maximum", `{"type":"resize","cols":300,"rows":100}`, Resize{Type: "resize", Cols: 300, Rows: 100}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DecodeResize([]byte(tc.data))
			if err != nil || got != tc.want {
				t.Fatalf("got %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

func TestDecodeResizeRejectsInvalidControls(t *testing.T) {
	for name, data := range map[string]string{
		"empty": "", "unknown type": `{"type":"input","cols":80,"rows":24}`,
		"unknown field":    `{"type":"resize","cols":80,"rows":24,"ticket":"secret"}`,
		"missing field":    `{"type":"resize","cols":80}`,
		"duplicate field":  `{"type":"resize","cols":80,"cols":90,"rows":24}`,
		"trailing object":  `{"type":"resize","cols":80,"rows":24}{}`,
		"fraction":         `{"type":"resize","cols":80.5,"rows":24}`,
		"too few columns":  `{"type":"resize","cols":19,"rows":24}`,
		"too many columns": `{"type":"resize","cols":301,"rows":24}`,
		"too few rows":     `{"type":"resize","cols":80,"rows":4}`,
		"too many rows":    `{"type":"resize","cols":80,"rows":101}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodeResize([]byte(data)); err == nil {
				t.Fatalf("accepted %s", data)
			}
		})
	}
	if _, err := DecodeResize([]byte(strings.Repeat("x", MaxControlBytes+1))); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("oversized control: %v", err)
	}
}

func TestValidateBinaryFrame(t *testing.T) {
	if err := ValidateBinaryFrame([]byte{0}); err != nil {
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

func TestParseWebTerminalRate(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int64
		ok   bool
	}{{"", DefaultMaxBytesPerSecond, true}, {"65536", 65536, true}, {"10737418240", 10737418240, true}, {"0", 0, false}, {"65535", 0, false}, {"10737418241", 0, false}, {"invalid", 0, false}} {
		got, err := ParseWebTerminalRate(tc.raw)
		if (err == nil) != tc.ok || (err == nil && got != tc.want) {
			t.Errorf("ParseWebTerminalRate(%q)=(%d,%v)", tc.raw, got, err)
		}
	}
}
