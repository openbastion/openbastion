package integration_test

// ADR-0190: every internal service of the Compose deployment has a healthcheck that runs its own
// binary's probe — the service asked under its own identity, over mutual TLS — so that nothing
// waits on a service that only listens, and no port without mutual TLS is opened for a probe.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
)

// composeServiceLines returns, for each service of a Compose file, its lines.
func composeServiceLines(t *testing.T, path string) map[string][]string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	services := map[string][]string{}
	inServices, current := false, ""
	for _, line := range strings.Split(string(raw), "\n") {
		switch {
		case line == "services:":
			inServices = true
			continue
		case inServices && line != "" && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "#"):
			inServices, current = false, ""
		}
		if !inServices {
			continue
		}
		if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") && strings.HasSuffix(strings.TrimSpace(line), ":") &&
			!strings.HasPrefix(strings.TrimSpace(line), "#") {
			current = strings.TrimSuffix(strings.TrimSpace(line), ":")
			services[current] = nil
			continue
		}
		if current != "" {
			services[current] = append(services[current], strings.TrimSpace(line))
		}
	}
	return services
}

func TestCompose_EveryInternalServiceIsProbedUnderItsOwnIdentity(t *testing.T) {
	root := repoRoot(t)
	services := composeServiceLines(t, filepath.Join(root, "deploy/docker-compose/docker-compose.yml"))
	// Not a Go service behind mutual TLS with a probe of its own: the Gateway's public listener is
	// plain HTTP, the CLI is a tool, SeaweedFS and PostgreSQL bring their own checks.
	// The recording provisioner is a one-shot configuration job, not a long-running service.
	notProbed := map[string]bool{mtls.APIGateway: true, mtls.AdminCLI: true, mtls.SeaweedFS: true, mtls.PostgreSQL: true, "recording-provisioner": true}
	checked := 0
	for _, name := range pki.StandardServices {
		lines, ok := services[name]
		if !ok || notProbed[name] {
			continue
		}
		checked++
		if name == mtls.Redis {
			// Redis is an upstream image, not an OpenBastion Go service with a `probe` subcommand.
			// Its native redis-cli healthcheck must authenticate with the dedicated ACL user and
			// verify the Redis certificate while presenting its own client identity (ADR-0215).
			var hasAuthenticatedTLSProbe bool
			for _, l := range lines {
				hasAuthenticatedTLSProbe = hasAuthenticatedTLSProbe ||
					(strings.HasPrefix(l, `test: ["CMD-SHELL", "REDISCLI_AUTH=$$SSH_TERMINAL_REDIS_PASSWORD redis-cli`) &&
						strings.Contains(l, `--tls --cacert /pki/ca.pem --cert /pki/cert.pem --key /pki/key.pem`) &&
						strings.Contains(l, `--user $$SSH_TERMINAL_REDIS_USERNAME`) && strings.Contains(l, `ping | grep -q PONG`))
			}
			if !hasAuthenticatedTLSProbe {
				t.Errorf("redis has no healthcheck authenticating its ACL user over mutual TLS with its own certificate")
			}
			continue
		}
		entrypoint := `entrypoint: ["/usr/local/bin/` + name + `"]`
		probe := `test: ["CMD", "/usr/local/bin/` + name + `", "probe", "--path", `
		var hasEntrypoint, hasProbe bool
		for _, l := range lines {
			hasEntrypoint = hasEntrypoint || l == entrypoint
			hasProbe = hasProbe || strings.HasPrefix(l, probe)
		}
		if !hasEntrypoint {
			t.Errorf("%s: no %s", name, entrypoint)
		}
		if !hasProbe {
			t.Errorf("%s has no healthcheck running its own probe (%s…)", name, probe)
		}
	}
	if checked < 9 {
		t.Fatalf("only %d internal services found in the Compose file: the parser lost them", checked)
	}
}
