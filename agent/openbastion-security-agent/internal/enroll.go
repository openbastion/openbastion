// Package internal is the Security Agent (ADR-0251): it reads the system's journal, and tells Host
// Telemetry who entered this host. It opens no port, runs nothing but journalctl, and takes no order.
package internal

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
	"github.com/openbastion/openbastion/pkg/buildinfo"
)

const (
	DefaultDir   = "/etc/openbastion-security-agent"
	DefaultState = "/var/lib/openbastion-security-agent"

	configFile = "agent.json"
	keyFile    = "agent.key"
)

// Config is what an enrolled agent knows.
type Config struct {
	Server      string `json:"server"`
	TrustDomain string `json:"trust_domain"`
	Authority   string `json:"authority"`
	Host        string `json:"host"`
}

// Enroll makes the key of this agent, has it registered for the token, and writes both in dir.
func Enroll(ctx context.Context, dir string, e agentlink.Enrollment) (Config, error) {
	if _, err := os.Stat(filepath.Join(dir, configFile)); err == nil {
		return Config{}, fmt.Errorf("%s holds an enrolled agent: a host has one", dir)
	} else if !errors.Is(err, os.ErrNotExist) {
		return Config{}, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Config{}, err
	}
	// A key per attempt: one that a lost answer left on the register does not serve twice.
	identity, text, err := agentlink.NewKey()
	if err != nil {
		return Config{}, err
	}
	// Before it is registered: a disk that is full uses up no token.
	if err := writeFile(filepath.Join(dir, keyFile), text); err != nil {
		return Config{}, err
	}
	config := Config{Server: e.Server, TrustDomain: e.TrustDomain, Authority: e.Authority}
	link, err := newLink(config, identity, agentlink.Telemetry.Enroll)
	if err != nil {
		return Config{}, err
	}
	body, err := json.Marshal(hostevents.EnrollRequest{Token: strings.TrimSpace(e.Token), Version: buildinfo.Version, Arch: runtime.GOARCH})
	if err != nil {
		return Config{}, err
	}
	var answer hostevents.EnrollAnswer
	r, err := link.post(ctx, hostevents.EnrollPath, body, &answer)
	switch {
	case err != nil:
		return Config{}, fmt.Errorf("no answer to the enrolment, ask for another token if it says it was used: %w", err)
	case r.status == 403:
		return Config{}, errors.New("the token is unknown, used or expired: ask for another")
	case r.status == 503:
		return Config{}, errors.New("the installation cannot enrol now: try again shortly with the same token")
	case r.status != 200:
		return Config{}, fmt.Errorf("the enrolment is refused (%d)", r.status)
	}
	config.Host = agentlink.Printable(answer.Host, 63)
	text, err = json.MarshalIndent(config, "", "  ")
	if err != nil {
		return Config{}, err
	}
	return config, writeFile(filepath.Join(dir, configFile), append(text, '\n'))
}

// Load reads an enrolled agent.
func Load(dir string) (Config, tls.Certificate, error) {
	refused := func(err error) (Config, tls.Certificate, error) { return Config{}, tls.Certificate{}, err }
	text, err := os.ReadFile(filepath.Join(dir, configFile))
	if errors.Is(err, os.ErrNotExist) {
		return refused(fmt.Errorf("%s holds no enrolled agent: run openbastion-security-agent enroll", dir))
	}
	if err != nil {
		return refused(err)
	}
	var config Config
	if err := json.Unmarshal(text, &config); err != nil {
		return refused(fmt.Errorf("%s: %w", configFile, err))
	}
	path := filepath.Join(dir, keyFile)
	info, err := os.Stat(path)
	if err != nil {
		return refused(err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return refused(fmt.Errorf("%s can be read by others than its owner (%04o): it must be 0600", path, info.Mode().Perm()))
	}
	if text, err = os.ReadFile(path); err != nil {
		return refused(err)
	}
	identity, err := agentlink.ParseKey(text)
	if err != nil {
		return refused(fmt.Errorf("%s: %w", path, err))
	}
	return config, identity, nil
}

func authority(c Config) (*x509.CertPool, error) {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(c.Authority)) {
		return nil, errors.New("the authority of the installation is not readable")
	}
	return pool, nil
}
