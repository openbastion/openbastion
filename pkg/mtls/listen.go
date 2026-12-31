package mtls

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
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
// commas, or PORT, a TCP port on every interface. Both at once is an error: a port nobody meant to
// leave open must not come from a forgotten variable. With neither, a service under mutual TLS
// listens on its socket alone (ADR-0235); without mutual TLS, on defaultPort.
func (rt *Runtime) ListenFromEnv(defaultPort string) (Listen, error) {
	return rt.listenFrom("INTERNAL_LISTEN", "PORT", internalSocket, defaultPort)
}

// GRPCListenFromEnv is ListenFromEnv for a service's gRPC listener: GRPC_LISTEN or GRPC_PORT.
func (rt *Runtime) GRPCListenFromEnv(defaultPort string) (Listen, error) {
	return rt.listenFrom("GRPC_LISTEN", "GRPC_PORT", grpcSocket, defaultPort)
}

func (rt *Runtime) listenFrom(listenName, portName, socket, defaultPort string) (Listen, error) {
	addresses, port := os.Getenv(listenName), os.Getenv(portName)
	switch {
	case addresses != "" && port != "":
		return nil, fmt.Errorf("%s: %s and %s are both set — refusing to start: keep one (%s=%s is tcp://:%s in %s)", rt.service, listenName, portName, portName, port, port, listenName)
	case addresses != "":
		l, err := parseListen(addresses, rt.mode)
		if err != nil {
			return nil, fmt.Errorf("%s: %s: %w — refusing to start", rt.service, listenName, err)
		}
		return l, nil
	case port == "" && rt.Enabled():
		return parseListen("unix://"+rt.socket(rt.service, socket), rt.mode)
	case port == "":
		port = defaultPort
	}
	return Listen{{"tcp", ":" + port}}, nil
}

// Endpoint is where a service of the same machine reaches the first address of l, as host:port or
// unix:///path: what EndpointAddress reads.
func (l Listen) Endpoint() string {
	if len(l) == 0 {
		return ""
	}
	if l[0].network == "unix" {
		return l[0].String()
	}
	return loopback(l[0].addr)
}

// loopback is addr as this machine reaches it: every interface includes 127.0.0.1.
func loopback(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if ip := net.ParseIP(host); err == nil && (host == "" || (ip != nil && ip.IsUnspecified())) {
		return net.JoinHostPort("127.0.0.1", port)
	}
	return addr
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

// StopGrace is what a service that finishes its requests takes to stop, at most (ADR-0245). Its
// orchestrator must give it more.
const StopGrace = 20 * time.Second

// ListenAndServeUntil is ListenAndServe until ctx ends: it then takes no new request, lets those in
// progress finish within grace, and returns nil if they all did.
func (rt *Runtime) ListenAndServeUntil(ctx context.Context, l Listen, h http.Handler, rules []Rule, grace time.Duration) error {
	listeners, err := l.Open()
	if err != nil {
		return err
	}
	srv := rt.Server("", h, rules)
	served := make(chan error, 1)
	go func() { served <- rt.Serve(srv, listeners) }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	limit, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	if err := srv.Shutdown(limit); err != nil {
		_ = srv.Close()
		return fmt.Errorf("mtls: requests were still in progress after %s: %w", grace, err)
	}
	return nil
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
