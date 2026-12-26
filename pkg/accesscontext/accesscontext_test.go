package accesscontext

import (
	"context"
	"net/http"
	"net/netip"
	"strings"
	"testing"
)

func TestFactsTravel(t *testing.T) {
	for _, f := range []Facts{{}, {SecondFactor: true}, {SourceAddress: netip.MustParseAddr("203.0.113.9")},
		{SourceAddress: netip.MustParseAddr("2001:db8::1"), SecondFactor: true}} {
		h := http.Header{Header: {`{"second_factor":true}`, "forged"}}
		f.Write(h)
		if got := Read(h); got != f {
			t.Errorf("%+v came back as %+v", f, got)
		}
		if got := Of(With(context.Background(), f)); got != f {
			t.Errorf("%+v came out of its context as %+v", f, got)
		}
	}
	if Of(context.Background()) != (Facts{}) {
		t.Error("facts come from nowhere")
	}
}

func TestWhatCannotBeReadIsNotKnown(t *testing.T) {
	for _, values := range [][]string{nil, {""}, {"{"}, {`{"second_factor":"true"}`}, {`{"second_factor":true}`, `{"second_factor":true}`},
		{`{"second_factor":true,"x":"` + strings.Repeat("a", 256) + `"}`}} {
		if got := Read(http.Header{Header: values}); got != (Facts{}) {
			t.Errorf("%q: %+v", values, got)
		}
	}
	got := Read(http.Header{Header: {`{"source_address":"10.0.0.0/8","second_factor":true}`}})
	if got.SourceAddress.IsValid() || !got.SecondFactor {
		t.Errorf("a bad address: %+v", got)
	}
	for text, want := range map[string]string{"::ffff:192.0.2.1": "192.0.2.1", "fe80::1%eth0": "fe80::1"} { // no network holds an address with a zone
		if got := (JSON{SourceAddress: text}).Facts().SourceAddress; got != netip.MustParseAddr(want) {
			t.Errorf("%s: %s", text, got)
		}
	}
}
