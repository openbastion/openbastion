package internal

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/buildinfo"
)

// The files of an agent, in its directory. It reads no other.
const (
	configFile = "agent.json"
	keyFile    = "agent.key"
	// AllowedFile is written by the administrator of the site, and never by the agent once it exists.
	AllowedFile = "allowed-targets"
)

const allowedTemplate = `# What this agent may reach, one network and its ports per line. Empty, it refuses everything.
# It is read again at every connection.
#
# 10.20.0.0/16:22,3389
# 10.20.4.12:22
# [fd00:20::/32]:22
`

// Enrollment is what the installation gives with the token.
type Enrollment struct {
	Server      string `json:"server"`
	TrustDomain string `json:"trustDomain"`
	Authority   string `json:"authority"`
	Token       string `json:"token"`
}

// Config is what an enrolled agent knows.
type Config struct {
	Server      string `json:"server"`
	TrustDomain string `json:"trust_domain"`
	Authority   string `json:"authority"`
	Site        string `json:"site"`
	Agent       string `json:"agent"`
}

// ReadEnrollment understands what the API answers, the enrolment itself or the whole answer, and what the
// screen of the administrator shows: the same in base64, in lines a terminal does not cut.
func ReadEnrollment(data []byte) (Enrollment, error) {
	if text := bytes.Join(bytes.Fields(data), nil); len(text) > 0 && text[0] != '{' {
		if decoded, err := base64.StdEncoding.DecodeString(string(text)); err == nil {
			data = decoded
		}
	}
	var in struct {
		Enrollment
		Whole Enrollment `json:"enrollment"`
	}
	if err := json.Unmarshal(data, &in); err != nil {
		return Enrollment{}, errors.New("not an enrolment, or only a part of one") // the error could quote the token
	}
	e := in.Enrollment
	if e.Token == "" {
		e = in.Whole
	}
	if _, _, err := net.SplitHostPort(e.Server); err != nil || e.TrustDomain == "" || e.Token == "" {
		return Enrollment{}, errors.New("the enrolment is incomplete: it holds server, trustDomain, authority and token")
	}
	if !x509.NewCertPool().AppendCertsFromPEM([]byte(e.Authority)) {
		return Enrollment{}, errors.New("the enrolment holds no certificate of the authority")
	}
	return e, nil
}

// Enroll makes the key of this agent, has it registered for the token, and writes both in dir.
func Enroll(ctx context.Context, dir string, e Enrollment) (Config, error) {
	if _, err := os.Stat(filepath.Join(dir, configFile)); err == nil {
		return Config{}, fmt.Errorf("%s holds an enrolled agent: to enrol another, give it another directory", dir)
	} else if !errors.Is(err, os.ErrNotExist) {
		return Config{}, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Config{}, err
	}
	// A key per attempt: one that a lost answer left on the register does not serve twice.
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return Config{}, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return Config{}, err
	}
	// Before it is registered: a disk that is full uses up no token.
	if err := writeFile(filepath.Join(dir, keyFile), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})); err != nil {
		return Config{}, err
	}
	config := Config{Server: e.Server, TrustDomain: e.TrustDomain, Authority: e.Authority}
	identity, err := agentlink.SelfSigned(key)
	if err != nil {
		return Config{}, err
	}
	conn, err := connect(ctx, config, identity, agentlink.EnrollProtocol)
	if err != nil {
		return Config{}, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * agentlink.AnswerTimeout))
	if err := agentlink.Write(conn, agentlink.Message{Type: agentlink.TypeEnroll, Token: strings.TrimSpace(e.Token), Version: buildinfo.Version, Arch: runtime.GOARCH}); err != nil {
		return Config{}, err
	}
	answer, err := agentlink.Read(conn)
	if err != nil {
		return Config{}, fmt.Errorf("no answer to the enrolment, ask for another token: %w", err)
	}
	if answer.Type != agentlink.TypeEnrolled {
		switch answer.Category {
		case agentlink.RefusedToken:
			return Config{}, errors.New("the token is unknown, used or expired: ask for another")
		case agentlink.RefusedBusy:
			return Config{}, errors.New("the installation cannot enrol now: try again shortly with the same token")
		}
		return Config{}, fmt.Errorf("the enrolment is refused (%s)", agentlink.Printable(answer.Category, 32))
	}
	config.Site, config.Agent = agentlink.Printable(answer.Site, 63), agentlink.Printable(answer.Agent, 63)
	text, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return Config{}, err
	}
	allowed, err := os.OpenFile(filepath.Join(dir, AllowedFile), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err == nil {
		_, err = allowed.WriteString(allowedTemplate)
		err = errors.Join(err, allowed.Close())
	}
	if err != nil && !errors.Is(err, os.ErrExist) {
		return Config{}, err
	}
	return config, writeFile(filepath.Join(dir, configFile), append(text, '\n'))
}

// writeFile puts data at path whole or not at all, for its owner only.
func writeFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".new-*") // 0600
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Sync(), f.Close()); err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// Load reads an enrolled agent.
func Load(dir string) (Config, tls.Certificate, error) {
	text, err := os.ReadFile(filepath.Join(dir, configFile))
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, tls.Certificate{}, fmt.Errorf("%s holds no enrolled agent: run openbastion-agent enroll", dir)
	}
	if err != nil {
		return Config{}, tls.Certificate{}, err
	}
	var config Config
	if err := json.Unmarshal(text, &config); err != nil {
		return Config{}, tls.Certificate{}, fmt.Errorf("%s: %w", configFile, err)
	}
	path := filepath.Join(dir, keyFile)
	info, err := os.Stat(path)
	if err != nil {
		return Config{}, tls.Certificate{}, err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return Config{}, tls.Certificate{}, fmt.Errorf("%s can be read by others than its owner (%04o): it must be 0600", path, info.Mode().Perm())
	}
	text, err = os.ReadFile(path)
	if err != nil {
		return Config{}, tls.Certificate{}, err
	}
	block, _ := pem.Decode(text)
	if block == nil {
		return Config{}, tls.Certificate{}, fmt.Errorf("%s holds no key", path)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return Config{}, tls.Certificate{}, fmt.Errorf("%s holds no key", path)
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok {
		return Config{}, tls.Certificate{}, fmt.Errorf("%s holds a key of another kind", path)
	}
	identity, err := agentlink.SelfSigned(key)
	return config, identity, err
}

// connect opens a connection to Agent Control, and to nothing else.
func connect(ctx context.Context, c Config, identity tls.Certificate, protocol string) (net.Conn, error) {
	authority := x509.NewCertPool()
	if !authority.AppendCertsFromPEM([]byte(c.Authority)) {
		return nil, errors.New("the authority of the installation is not readable")
	}
	ctx, cancel := context.WithTimeout(ctx, agentlink.AnswerTimeout)
	defer cancel()
	dialer := &tls.Dialer{NetDialer: &net.Dialer{KeepAliveConfig: net.KeepAliveConfig{Enable: true, Idle: 20 * time.Second, Interval: 10 * time.Second, Count: 3}},
		Config: agentlink.ClientTLS(protocol, identity, authority, c.TrustDomain)}
	return dialer.DialContext(ctx, "tcp", c.Server)
}
