package mtls

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
)

// Listen is where a service listens for the others: one address, or several during a changeover
// (ADR-0235). It comes from ListenFromEnv.
type Listen []listenAddress

type listenAddress struct{ network, addr string }

func (a listenAddress) String() string { return a.network + "://" + a.addr }

func (l Listen) String() string {
	all := make([]string, len(l))
	for i, a := range l {
		all[i] = a.String()
	}
	return strings.Join(all, ", ")
}

// ListenFromEnv reads INTERNAL_LISTEN, unix:///path and tcp://host:port addresses separated by
// commas, or PORT, a TCP port on every interface, which is defaultPort when neither is set. Both at
// once is an error: a port nobody meant to leave open must not come from a forgotten variable.
func (rt *Runtime) ListenFromEnv(defaultPort string) (Listen, error) {
	addresses, port := os.Getenv("INTERNAL_LISTEN"), os.Getenv("PORT")
	switch {
	case addresses != "" && port != "":
		return nil, fmt.Errorf("%s: INTERNAL_LISTEN and PORT are both set — refusing to start: keep one (PORT=%s is tcp://:%s in INTERNAL_LISTEN)", rt.service, port, port)
	case addresses != "":
		l, err := parseListen(addresses, rt.mode)
		if err != nil {
			return nil, fmt.Errorf("%s: INTERNAL_LISTEN: %w — refusing to start", rt.service, err)
		}
		return l, nil
	case port == "":
		port = defaultPort
	}
	return Listen{{"tcp", ":" + port}}, nil
}

func parseListen(s string, mode Mode) (Listen, error) {
	var l Listen
	seen := map[listenAddress]bool{}
	for _, item := range strings.Split(s, ",") {
		item = strings.TrimSpace(item)
		network, addr, _ := strings.Cut(item, "://")
		var err error
		switch network {
		case "unix":
			if err = checkSocketPath(addr); err == nil && mode == Disabled {
				err = errSocketNeedsTLS
			}
		case "tcp":
			_, err = checkHostPort(addr)
		default:
			err = errors.New("an address must begin with unix:// or tcp://")
		}
		a := listenAddress{network, addr}
		if err == nil && seen[a] {
			err = errors.New("the address is given twice")
		}
		if err != nil {
			return nil, fmt.Errorf("%q: %w", item, err)
		}
		seen[a] = true
		l = append(l, a)
	}
	return l, nil
}

// Open opens every address, or none: a service that cannot listen where it was told does not start,
// and never opens a port in place of a socket.
func (l Listen) Open() ([]net.Listener, error) {
	if len(l) == 0 {
		return nil, errors.New("mtls: no address to listen on")
	}
	open := make([]net.Listener, 0, len(l))
	for _, a := range l {
		var ln net.Listener
		var err error
		if a.network == "unix" {
			ln, err = listenSocket(a.addr)
		} else {
			ln, err = net.Listen(a.network, a.addr)
		}
		if err != nil {
			for _, o := range open {
				_ = o.Close()
			}
			return nil, fmt.Errorf("mtls: listening on %s: %w", a, err)
		}
		open = append(open, ln)
	}
	return open, nil
}

// ListenAndServe serves h on every address of l until one of them fails.
func (rt *Runtime) ListenAndServe(l Listen, h http.Handler, rules []Rule) error {
	listeners, err := l.Open()
	if err != nil {
		return err
	}
	return rt.Serve(rt.Server("", h, rules), listeners)
}

// Serve runs srv, which Server built, on every listener until one of them fails or srv is shut
// down, then closes them all.
func (rt *Runtime) Serve(srv *http.Server, listeners []net.Listener) error {
	failed := make(chan error, len(listeners))
	for _, ln := range listeners {
		go func(ln net.Listener) {
			if rt.Enabled() {
				failed <- srv.ServeTLS(ln, "", "")
				return
			}
			failed <- srv.Serve(ln)
		}(ln)
	}
	err := <-failed
	if !errors.Is(err, http.ErrServerClosed) { // Shutdown closed them itself, and drains
		_ = srv.Close()
	}
	return err
}
