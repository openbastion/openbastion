package mtls

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"path"
	"strconv"
	"strings"
)

// maxSocketPath is what Linux keeps of a socket's path: 108 bytes, the last one a zero.
const maxSocketPath = 107

// target is where one peer is reached (ADR-0235): the origin its clients put in their URLs, and
// what is dialled for it. For a port they are the same address; for a Unix socket the origin is
// https://<service>, a name nothing resolves, and the dial is the socket's path.
type target struct {
	service string
	origin  string // the base of the clients' URLs
	addr    string // host:port, as http.Transport names the origin when it dials
	network string // "tcp" or "unix"
	dial    string // host:port, or the socket's path
}

// targetOf reads a peer's address. Its scheme picks the transport, as in DOCKER_HOST:
//
//	unix:///run/openbastion/<service>/internal.sock   a Unix socket, mutual TLS only
//	tcp://host:port                                   a port
//	https://host:port                                 the same port, as existing installations write it
//
// Under INTERNAL_TLS=disabled a port is plain HTTP, and a socket is refused: there is no socket
// without mutual TLS.
func targetOf(p Peer, mode Mode) (target, error) {
	if !ValidServiceName(p.Service) {
		return target{}, fmt.Errorf("mtls: %q is not a valid service name", p.Service)
	}
	t := target{service: p.Service, origin: p.URL, network: "tcp"}
	if socket, ok := strings.CutPrefix(p.URL, "unix://"); ok {
		if mode == Disabled {
			return target{}, fmt.Errorf("mtls: peer %q is reached at %q: %w", p.Service, p.URL, errSocketNeedsTLS)
		}
		if err := checkSocketPath(socket); err != nil {
			return target{}, fmt.Errorf("mtls: peer %q is reached at %q: %w", p.Service, p.URL, err)
		}
		return target{service: p.Service, origin: "https://" + p.Service, addr: net.JoinHostPort(p.Service, "443"), network: "unix", dial: socket}, nil
	}
	if hostPort, ok := strings.CutPrefix(p.URL, "tcp://"); ok {
		host, err := checkHostPort(hostPort)
		if err == nil && host == "" {
			err = errors.New("the host is missing")
		}
		if err != nil {
			return target{}, fmt.Errorf("mtls: peer %q is reached at %q: %w", p.Service, p.URL, err)
		}
		t.origin = "https://" + hostPort
		if mode == Disabled {
			t.origin = "http://" + hostPort
		}
	}
	u, err := url.Parse(t.origin)
	if err != nil || u.Host == "" {
		return target{}, fmt.Errorf("mtls: peer %q has no usable URL %q", p.Service, p.URL)
	}
	port := "443"
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && mode == Disabled:
		port = "80"
	case u.Scheme == "http":
		return target{}, fmt.Errorf("mtls: peer %q is reached at %q, but INTERNAL_TLS requires https — fix the URL, or set INTERNAL_TLS=disabled for development", p.Service, p.URL)
	default:
		return target{}, fmt.Errorf("mtls: peer %q is reached at %q: the address must begin with unix://, tcp:// or https://", p.Service, p.URL)
	}
	t.addr = u.Host
	if u.Port() == "" {
		t.addr = net.JoinHostPort(u.Hostname(), port)
	}
	t.dial = t.addr
	return t, nil
}

var errSocketNeedsTLS = errors.New("a Unix socket is served under mutual TLS only, and INTERNAL_TLS is disabled")

// checkSocketPath accepts the one spelling of an absolute path. The characters a URL or a list of
// addresses would read otherwise are refused rather than decoded.
func checkSocketPath(p string) error {
	switch {
	case !strings.HasPrefix(p, "/"):
		return errors.New("the path of a socket must be absolute: unix:///run/openbastion/…")
	case path.Clean(p) != p || p == "/":
		return errors.New("the path of a socket must be written in full, with no . or .., no doubled and no final slash")
	case len(p) > maxSocketPath:
		return fmt.Errorf("the path of a socket is %d bytes long, and the system keeps %d", len(p), maxSocketPath)
	case strings.ContainsFunc(p, func(r rune) bool { return r <= ' ' || r == 0x7f || strings.ContainsRune("%?#,", r) }):
		return errors.New("the path of a socket must hold no space, control character, %, ?, # or comma")
	}
	return nil
}

// checkHostPort accepts host:port with a numeric port, and returns the host, which may be empty.
func checkHostPort(s string) (string, error) {
	host, port, err := net.SplitHostPort(s)
	if err != nil {
		return "", fmt.Errorf("want host:port: %w", err)
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
		return "", fmt.Errorf("%q is not a port from 1 to 65535", port)
	}
	if strings.ContainsFunc(host, func(r rune) bool { return r <= ' ' || r == 0x7f || strings.ContainsRune("/?#@%,\\", r) }) {
		return "", fmt.Errorf("%q is not a host", host)
	}
	return host, nil
}
