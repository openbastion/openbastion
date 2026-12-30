// Command target-discovery hands the Vault what the listed namespaces of a Kubernetes cluster declare
// (ADR-0242). It alone holds a token of the cluster, which reads the declarations and nothing else; it
// listens on no port, and has no database, no secret of OpenBastion and no way to a target.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/openbastion/openbastion/pkg/buildinfo"
	"github.com/openbastion/openbastion/pkg/command"
	"github.com/openbastion/openbastion/pkg/kubetarget"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/processsecurity"
	"github.com/openbastion/openbastion/services/vault/target-discovery/internal/application"
	"github.com/openbastion/openbastion/services/vault/target-discovery/internal/infrastructure"
)

type settings struct {
	namespaces []string
	every      time.Duration
	cluster    infrastructure.Cluster
}

// settingsFrom reads what the installation chose. A value written wrong stops the service.
func settingsFrom(get func(string) string) (settings, error) {
	or := func(name, fallback string) string {
		if v := get(name); v != "" {
			return v
		}
		return fallback
	}
	s := settings{every: 30 * time.Second, cluster: infrastructure.Cluster{
		URL:           or("TARGET_DISCOVERY_API_URL", "https://kubernetes.default.svc"),
		TokenFile:     or("TARGET_DISCOVERY_TOKEN_FILE", "/var/run/secrets/kubernetes.io/serviceaccount/token"),
		AuthorityFile: or("TARGET_DISCOVERY_API_CA_FILE", "/var/run/secrets/kubernetes.io/serviceaccount/ca.crt"),
	}}
	if err := s.cluster.CheckURL(); err != nil {
		return s, fmt.Errorf("TARGET_DISCOVERY_API_URL: %w", err)
	}
	var err error
	if s.namespaces, err = kubetarget.ParseNamespaces(get("TARGET_DISCOVERY_NAMESPACES")); err == nil && len(s.namespaces) == 0 {
		err = errors.New("no namespace is listed: there is nothing to read")
	}
	if err != nil {
		return s, fmt.Errorf("TARGET_DISCOVERY_NAMESPACES: %w", err)
	}
	if v := get("TARGET_DISCOVERY_INTERVAL_SECONDS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 5 || n > 3600 {
			return s, fmt.Errorf("TARGET_DISCOVERY_INTERVAL_SECONDS must be between 5 and 3600, got %q", v)
		}
		s.every = time.Duration(n) * time.Second
	}
	return s, nil
}

func runService() {
	if err := processsecurity.HardenSecretProcess(); err != nil {
		log.Fatalf("target-discovery: secret-process hardening: %v", err)
	}
	log.Printf("target-discovery %s", buildinfo.String())
	s, err := settingsFrom(os.Getenv)
	if err != nil {
		log.Fatalf("target-discovery: %v", err)
	}
	rt, err := mtls.Setup(mtls.TargetDiscovery)
	if err != nil {
		log.Fatal(err)
	}
	address := os.Getenv("VAULT_URL")
	if address == "" {
		address = rt.DefaultAddress(mtls.PasswordVault, "127.0.0.1:8081")
	}
	vault, err := rt.Upstream(mtls.PasswordVault, address)
	if err != nil {
		log.Fatalf("target-discovery: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	log.Printf("target-discovery: the declarations of %s, every %s, from %s", strings.Join(s.namespaces, ", "), s.every, s.cluster.URL)
	reporter := &application.Reporter{Cluster: s.cluster, Vault: &infrastructure.VaultClient{BaseURL: vault.BaseURL, Client: vault.Client}, Namespaces: s.namespaces}
	reporter.Run(ctx, s.every)
}

func main() {
	if err := command.NewServiceCommand("target-discovery", runService).Execute(); err != nil {
		log.Fatalf("target-discovery: %v", err)
	}
}
