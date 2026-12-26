package mtls

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
)

// ProbeSelf asks the running service, at path, whether it is up, as the service itself: under its
// own identity, expecting its own on the other side (a healthcheck in an image with no shell,
// ADR-0072). It asks 127.0.0.1:port or, when port is 0, every address of INTERNAL_LISTEN or PORT:
// where the service was told to listen (ADR-0235). Nil means a 200 from each. Only a path of the
// service's own.
func ProbeSelf(ctx context.Context, service string, port int, path string) error {
	if port < 0 || port > 65535 || !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "?#") {
		return fmt.Errorf("mtls: probe of %s: port %d or path %q not usable", service, port, path)
	}
	rt, err := Setup(service)
	if err != nil {
		return err
	}
	l := Listen{{"tcp", ":" + strconv.Itoa(port)}}
	if port == 0 {
		if os.Getenv("INTERNAL_LISTEN") == "" && os.Getenv("PORT") == "" {
			return fmt.Errorf("mtls: probe of %s: --port, INTERNAL_LISTEN or PORT must say where it listens", service)
		}
		if l, err = rt.ListenFromEnv(""); err != nil {
			return err
		}
	}
	for _, a := range l {
		err = errors.Join(err, rt.probe(ctx, a, path))
	}
	return err
}

func (rt *Runtime) probe(ctx context.Context, a listenAddress, path string) error {
	if a.network == "tcp" {
		// Every interface is reached by the loopback.
		host, port, err := net.SplitHostPort(a.addr)
		if err != nil {
			return err
		}
		if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
			a.addr = net.JoinHostPort("127.0.0.1", port)
		}
	}
	self, err := rt.Upstream(rt.service, a.String())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, self.BaseURL+path, nil)
	if err != nil {
		return err
	}
	resp, err := self.Client.Do(req)
	if err != nil {
		return fmt.Errorf("%s: probe %s on %s: %w", rt.service, path, a, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: probe %s on %s: status %d", rt.service, path, a, resp.StatusCode)
	}
	return nil
}
