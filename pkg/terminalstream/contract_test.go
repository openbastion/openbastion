package terminalstream

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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

// ADR-0238 §8: the two messages of a choice of pod, and nothing that only looks like them.
func TestPodOffer_AndChoice(t *testing.T) {
	many := func(n int) []string {
		var names []string
		for i := range n {
			names = append(names, fmt.Sprintf("%s-%03d", strings.Repeat("a", 249), i))
		}
		return names
	}
	for _, pods := range [][]string{{"web-0"}, {"web.1", "web-0"}, many(MaxPods)} {
		data, _ := json.Marshal(NewPodOffer(pods, true))
		if got, err := DecodePodOffer(data); err != nil || !slices.Equal(got.Pods, pods) || !got.Cut {
			t.Errorf("%d pods: %v", len(pods), err)
		}
	}
	offer := `{"type":"choose-pod","protocol":"kubernetes","channel":"terminal","pods":["web-0"],"cut":false}`
	if _, err := DecodePodOffer([]byte(offer)); err != nil {
		t.Fatal(err)
	}
	var names []string
	for i := range MaxPods + 1 {
		names = append(names, fmt.Sprintf("web-%d", i))
	}
	encoded, _ := json.Marshal(NewPodOffer(names, false))
	tooMany := string(encoded)
	for name, bad := range map[string]string{
		"nothing":           "",
		"another type":      strings.Replace(offer, "choose-pod", "ready", 1),
		"another protocol":  strings.Replace(offer, "kubernetes", "ssh", 1),
		"another channel":   strings.Replace(offer, "terminal", "sftp", 1),
		"no pod":            strings.Replace(offer, `"web-0"`, "", 1),
		"a pod twice":       strings.Replace(offer, `"web-0"`, `"web-0","web-0"`, 1),
		"not a name":        strings.Replace(offer, "web-0", "<b>web</b>", 1),
		"too long a name":   strings.Replace(offer, "web-0", strings.Repeat("a", 254), 1),
		"a word of its own": strings.Replace(offer, "{", `{"node":"n1",`, 1),
		"a key twice":       strings.Replace(offer, "{", `{"cut":true,`, 1),
		"two objects":       offer + offer,
		"too many":          tooMany,
		"too long":          offer + strings.Repeat(" ", MaxPodOfferBytes),
	} {
		if got, err := DecodePodOffer([]byte(bad)); err == nil {
			t.Errorf("%s: %+v", name, got)
		}
	}
	long := strings.Repeat("a", 253)
	if got, err := DecodePodChoice([]byte(`{"type":"choose-pod","pod":"` + long + `"}`)); err != nil || got.Pod != long {
		t.Errorf("a long name: %v", err)
	}
	for _, bad := range []string{"", "{}", `{"type":"choose-pod"}`, `{"type":"choose-pod","pod":""}`, `{"type":"choose-pod","pod":"../web"}`, `{"type":"attach","pod":"web-0"}`,
		`{"type":"choose-pod","pod":"web-0","namespace":"bank"}`, `{"type":"choose-pod","pod":"web-0","pod":"web-1"}`, `{"type":"choose-pod","pod":"web-0"}` + strings.Repeat(" ", MaxPodChoiceBytes)} {
		if got, err := DecodePodChoice([]byte(bad)); err == nil {
			t.Errorf("%s: %+v", bad, got)
		}
	}
}
