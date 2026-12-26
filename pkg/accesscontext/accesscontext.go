// Package accesscontext carries what is known of the request a session is asked with (ADR-0236 §4):
// where it comes from, and whether its token was issued on a second factor. The API Gateway alone
// establishes these facts. They travel in a header the Gateway writes itself, and not in the body: a
// Gateway of an earlier version relays the body of a client, never its headers, so a client cannot
// speak for the Gateway during a rolling update.
//
// A fact that is absent or unreadable is not known, and a condition that needs it is not met.
package accesscontext

import (
	"context"
	"encoding/json"
	"net/http"
	"net/netip"
)

// Header is written by the Gateway on the requests that may be decided on these facts.
const Header = "X-Openbastion-Access-Context"

const maxHeaderBytes = 256

// Facts is what the Gateway established. The zero value knows nothing.
type Facts struct {
	SourceAddress netip.Addr // the client's own address; the zero value, not known
	SecondFactor  bool       // the token was issued on a second factor given at that login
}

// JSON is how the facts are written, in the header as in the questions to the Authorization Service.
type JSON struct {
	SourceAddress string `json:"source_address,omitempty"`
	SecondFactor  bool   `json:"second_factor,omitempty"`
}

// JSON is f as it is written.
func (f Facts) JSON() JSON {
	out := JSON{SecondFactor: f.SecondFactor}
	if f.SourceAddress.IsValid() {
		out.SourceAddress = f.SourceAddress.String()
	}
	return out
}

// Facts reads j; an address that cannot be read is not known.
func (j JSON) Facts() Facts {
	f := Facts{SecondFactor: j.SecondFactor}
	if a, err := netip.ParseAddr(j.SourceAddress); err == nil {
		f.SourceAddress = Address(a)
	}
	return f
}

// Address is a as the facts hold it: IPv4 written in IPv6 is IPv4, and a zone is dropped.
func Address(a netip.Addr) netip.Addr { return a.WithZone("").Unmap() }

// Write puts f in h, in place of whatever h said.
func (f Facts) Write(h http.Header) {
	data, _ := json.Marshal(f.JSON()) // a string and a boolean
	h.Set(Header, string(data))
}

// Read is the facts h holds, none if they are absent, given twice or unreadable.
func Read(h http.Header) Facts {
	values := h.Values(Header)
	var j JSON
	if len(values) != 1 || len(values[0]) > maxHeaderBytes || json.Unmarshal([]byte(values[0]), &j) != nil {
		return Facts{}
	}
	return j.Facts()
}

type key struct{}

// With is ctx carrying f.
func With(ctx context.Context, f Facts) context.Context { return context.WithValue(ctx, key{}, f) }

// Of is the facts ctx carries, none if nobody put any.
func Of(ctx context.Context) Facts {
	f, _ := ctx.Value(key{}).(Facts)
	return f
}
