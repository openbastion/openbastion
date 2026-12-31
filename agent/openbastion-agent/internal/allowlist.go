// Package internal is the agent of a remote site (ADR-0250): it connects out to Agent Control, and
// relays bytes to the targets its site allows. It listens on nothing and runs no command.
package internal

import (
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"strconv"
	"strings"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/targetdial"
)

const maxAllowList = 1 << 20

// AllowList is what the administrator of the site lets the agent reach. The empty one refuses everything.
type AllowList struct{ entries []allowed }

type allowed struct {
	prefix netip.Prefix
	ports  []uint16
}

// ParseAllowList reads one network and its ports per line: 10.20.0.0/16:22,3389, or [fd00::/8]:22. A
// line that cannot be read makes the whole list unreadable: a site must not believe it wrote something
// it did not.
func ParseAllowList(text string) (AllowList, error) {
	var out AllowList
	for i, line := range strings.Split(text, "\n") {
		line, _, _ = strings.Cut(line, "#")
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		entry, err := parseAllowed(line)
		if err != nil {
			return AllowList{}, fmt.Errorf("line %d: %q: %w", i+1, line, err)
		}
		out.entries = append(out.entries, entry)
	}
	return out, nil
}

func parseAllowed(line string) (allowed, error) {
	at := strings.LastIndex(line, ":")
	if at < 0 {
		return allowed{}, errors.New("want network:port[,port…], such as 10.20.0.0/16:22,3389")
	}
	network, ports := line[:at], line[at+1:]
	if strings.HasPrefix(network, "[") != strings.Contains(network, ":") || strings.HasPrefix(network, "[") != strings.HasSuffix(network, "]") {
		return allowed{}, errors.New("an IPv6 network is written between brackets: [fd00::/8]:22")
	}
	network = strings.Trim(network, "[]")
	var a allowed
	var err error
	if strings.Contains(network, "/") {
		if a.prefix, err = netip.ParsePrefix(network); err != nil {
			return allowed{}, err
		}
		if a.prefix != a.prefix.Masked() {
			return allowed{}, fmt.Errorf("this network is %s", a.prefix.Masked())
		}
	} else {
		address, err := netip.ParseAddr(network)
		if err != nil || address.Zone() != "" {
			return allowed{}, errors.New("not an address or a network")
		}
		a.prefix = netip.PrefixFrom(address, address.BitLen())
	}
	if a.prefix.Addr().Is4In6() {
		return allowed{}, errors.New("write the IPv4 network itself")
	}
	for _, p := range strings.Split(ports, ",") {
		n, err := strconv.ParseUint(strings.TrimSpace(p), 10, 16)
		if err != nil || n == 0 {
			return allowed{}, fmt.Errorf("%q is not a port", p)
		}
		a.ports = append(a.ports, uint16(n))
	}
	return a, nil
}

// ReadAllowList reads the list in a file.
func ReadAllowList(path string) (AllowList, error) {
	f, err := os.Open(path)
	if err != nil {
		return AllowList{}, err
	}
	defer f.Close()
	text, err := io.ReadAll(io.LimitReader(f, maxAllowList+1))
	if err != nil {
		return AllowList{}, err
	}
	if len(text) > maxAllowList {
		return AllowList{}, fmt.Errorf("%s: more than %d bytes", path, maxAllowList)
	}
	return ParseAllowList(string(text))
}

// Permits judges an address on the connection about to leave for it.
func (l AllowList) Permits(to netip.AddrPort) error {
	for _, e := range l.entries {
		if !e.prefix.Contains(to.Addr()) {
			continue
		}
		for _, port := range e.ports {
			if port == to.Port() {
				return nil
			}
		}
	}
	return &targetdial.RefusedError{Address: to.String(), Category: agentlink.RefusedNotAllowed}
}

func (l AllowList) String() string {
	if len(l.entries) == 0 {
		return "nothing: every target is refused"
	}
	out := make([]string, len(l.entries))
	for i, e := range l.entries {
		ports := make([]string, len(e.ports))
		for j, p := range e.ports {
			ports[j] = strconv.Itoa(int(p))
		}
		out[i] = e.prefix.String() + " on " + strings.Join(ports, ",")
	}
	return strings.Join(out, "; ")
}
