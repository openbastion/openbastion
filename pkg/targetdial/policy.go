// Package targetdial is the only way OpenBastion opens a connection to a target (ADR-0222). The
// address is judged after its resolution, on the socket about to connect: a name that answers one
// address to a check and another to the connection gains nothing.
package targetdial

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
)

// MaxPrefixes bounds each of TARGET_ALLOWED_CIDRS and TARGET_DENIED_CIDRS.
const MaxPrefixes = 32

// ErrRefused is what every refusal of an address matches.
var ErrRefused = errors.New("targetdial: target address refused")

// The categories of a refusal: stable words, for the audit.
const (
	CategoryUnspecified = "unspecified"
	CategoryMulticast   = "multicast"
	CategoryReserved    = "reserved"
	CategoryMetadata    = "cloud_metadata"
	CategoryLoopback    = "loopback"
	CategoryLinkLocal   = "link_local"
	CategoryShared      = "shared_address_space"
	CategoryTest        = "documentation_or_test"
	CategoryDenied      = "denied_by_configuration"
	CategoryUnreadable  = "unreadable"
)

// RefusedError is a refusal. Its text names the category and not the address: it may reach a log
// or a message whose reader is not owed the network's topology. Address is for the audit.
type RefusedError struct {
	Address  string
	Category string
}

func (e *RefusedError) Error() string        { return ErrRefused.Error() + " (" + e.Category + ")" }
func (e *RefusedError) Is(target error) bool { return target == ErrRefused }

// RefusalDetails is what the audit holds of a refusal.
func (e *RefusedError) RefusalDetails() map[string]string {
	details := map[string]string{"category": e.Category}
	if e.Address != "" {
		details["address"] = e.Address
	}
	return details
}

type rule struct {
	prefix   netip.Prefix
	category string
}

func rules(category string, prefixes ...string) []rule {
	out := make([]rule, 0, len(prefixes))
	for _, p := range prefixes {
		out = append(out, rule{netip.MustParsePrefix(p), category})
	}
	return out
}

func join(groups ...[]rule) (out []rule) {
	for _, g := range groups {
		out = append(out, g...)
	}
	return out
}

var (
	// metadata are the cloud metadata services: single addresses, two of them inside a range an
	// exception may open (169.254.0.0/16, 100.64.0.0/10). They stay refused inside it.
	metadata = rules(CategoryMetadata, "169.254.169.254/32", "168.63.129.16/32", "100.100.100.200/32", "fd00:ec2::254/128")
	// never are the other ranges no exception opens.
	never = join(
		rules(CategoryUnspecified, "0.0.0.0/8", "::/128"),
		rules(CategoryMulticast, "224.0.0.0/4", "ff00::/8"),
		rules(CategoryReserved, "240.0.0.0/4"), // the limited broadcast included
	)
	// byDefault is refused unless TARGET_ALLOWED_CIDRS says otherwise.
	byDefault = join(
		rules(CategoryLoopback, "127.0.0.0/8", "::1/128"),
		rules(CategoryLinkLocal, "169.254.0.0/16", "fe80::/10"),
		rules(CategoryShared, "100.64.0.0/10"),
		rules(CategoryTest, "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24",
			"2001:db8::/32", "2001:10::/28", "2001:20::/28"),
	)

	nat64      = netip.MustParsePrefix("64:ff9b::/96")
	nat64Local = netip.MustParsePrefix("64:ff9b:1::/48")
	sixToFour  = netip.MustParsePrefix("2002::/16")
	compatible = netip.MustParsePrefix("::/96")
)

// Policy is what a target's address may be. The zero value is the strict default: no exception.
type Policy struct {
	allowed, denied []netip.Prefix
	services        []service
}

// ParsePolicy reads TARGET_ALLOWED_CIDRS and TARGET_DENIED_CIDRS: comma-separated prefixes, empty
// for none. Anything it does not read exactly is an error: the service must not start on a guess.
func ParsePolicy(allowed, denied string) (Policy, error) {
	a, err := parsePrefixes("TARGET_ALLOWED_CIDRS", allowed)
	if err != nil {
		return Policy{}, err
	}
	for _, p := range a {
		if err := exceptable(p); err != nil {
			return Policy{}, fmt.Errorf("TARGET_ALLOWED_CIDRS: %w", err)
		}
	}
	d, err := parsePrefixes("TARGET_DENIED_CIDRS", denied)
	if err != nil {
		return Policy{}, err
	}
	return Policy{allowed: a, denied: d}, nil
}

func parsePrefixes(name, value string) ([]netip.Prefix, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	items := strings.Split(value, ",")
	if len(items) > MaxPrefixes {
		return nil, fmt.Errorf("%s: at most %d prefixes, got %d", name, MaxPrefixes, len(items))
	}
	out := make([]netip.Prefix, 0, len(items))
	for _, item := range items {
		item = strings.TrimSpace(item)
		p, err := netip.ParsePrefix(item)
		if err != nil {
			return nil, fmt.Errorf("%s: %q is not a prefix such as 10.20.0.0/16", name, item)
		}
		if p.Addr().Is4In6() {
			return nil, fmt.Errorf("%s: %q: write the IPv4 prefix itself", name, item)
		}
		if p != p.Masked() {
			return nil, fmt.Errorf("%s: %q has bits set after its length: write %s", name, item, p.Masked())
		}
		out = append(out, p)
	}
	return out, nil
}

// exceptable refuses an exception that names what no exception opens. A range that merely contains
// a metadata address is accepted, and that address stays refused: 100.64.0.0/10 could not be
// declared otherwise.
func exceptable(p netip.Prefix) error {
	for _, r := range never {
		if p.Overlaps(r.prefix) {
			return fmt.Errorf("%s covers %s (%s), which is always refused", p, r.prefix, r.category)
		}
	}
	for _, r := range metadata {
		if p == r.prefix {
			return fmt.Errorf("%s (%s) is always refused", p, r.category)
		}
	}
	return nil
}

// WithoutExceptions is the policy with its exceptions removed, services of the cluster included, its denials kept: what an SSH tunnel
// is held to (ADR-0204), whose destination is not the target's.
func (p Policy) WithoutExceptions() Policy { return Policy{denied: p.denied} }

// Allowed and Denied are the configured prefixes, as text, for the startup log and the audit.
func (p Policy) Allowed() string { return text(p.allowed) }
func (p Policy) Denied() string  { return text(p.denied) }

func text(prefixes []netip.Prefix) string {
	if len(prefixes) == 0 {
		return "none"
	}
	out := make([]string, len(prefixes))
	for i, p := range prefixes {
		out[i] = p.String()
	}
	return strings.Join(out, ",")
}

// Check judges one address. An IPv6 address that carries an IPv4 one is judged on both. The error
// is a *RefusedError.
func (p Policy) Check(address netip.Addr) error {
	if !address.IsValid() {
		return &RefusedError{Category: CategoryUnreadable}
	}
	address = address.WithZone("").Unmap() // a zone would escape every prefix
	for _, candidate := range append([]netip.Addr{address}, embedded(address)...) {
		if category := p.refuses(candidate); category != "" {
			return &RefusedError{Address: address.String(), Category: category}
		}
	}
	return nil
}

func (p Policy) refuses(a netip.Addr) string {
	for _, r := range metadata {
		if r.prefix.Contains(a) {
			return r.category
		}
	}
	for _, r := range never {
		if r.prefix.Contains(a) {
			return r.category
		}
	}
	if contains(p.denied, a) {
		return CategoryDenied
	}
	for _, r := range byDefault {
		if r.prefix.Contains(a) && !contains(p.allowed, a) {
			return r.category
		}
	}
	return ""
}

func contains(prefixes []netip.Prefix, a netip.Addr) bool {
	for _, p := range prefixes {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// embedded are the IPv4 addresses an IPv6 one may be translated to: IPv4-compatible, NAT64 (RFC
// 6052, RFC 8215) and 6to4. An operator's own NAT64 prefix cannot be told: TARGET_DENIED_CIDRS.
func embedded(a netip.Addr) []netip.Addr {
	if !a.Is6() {
		return nil
	}
	b := a.As16()
	last := netip.AddrFrom4([4]byte(b[12:16]))
	switch {
	case sixToFour.Contains(a):
		return []netip.Addr{netip.AddrFrom4([4]byte(b[2:6]))}
	case nat64.Contains(a):
		return []netip.Addr{last}
	case nat64Local.Contains(a):
		// The range is the operator's to cut: the /96 form ends with the IPv4 address; the /64
		// form carries it from the ninth byte. The /48 and /56 forms end with zeros, and are
		// refused as 0.0.0.0/8.
		out := []netip.Addr{last}
		if b[8] == 0 && b[13] == 0 && b[14] == 0 && b[15] == 0 {
			out = append(out, netip.AddrFrom4([4]byte(b[9:13])))
		}
		return out
	case compatible.Contains(a) && a != netip.IPv6Loopback() && a != netip.IPv6Unspecified():
		return []netip.Addr{last}
	}
	return nil
}
