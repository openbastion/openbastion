package agentlink

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
)

// Enrollment is what the installation gives with the token.
type Enrollment struct {
	Server      string `json:"server"`
	TrustDomain string `json:"trustDomain"`
	Authority   string `json:"authority"`
	Token       string `json:"token"`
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

// NewKey draws the key of an agent: what it connects with, and the text it keeps.
func NewKey() (tls.Certificate, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	identity, err := SelfSigned(key)
	return identity, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), err
}

// ParseKey reads a key NewKey made.
func ParseKey(text []byte) (tls.Certificate, error) {
	block, _ := pem.Decode(text)
	if block == nil {
		return tls.Certificate{}, errors.New("no key in this file")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return tls.Certificate{}, errors.New("no key in this file")
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok {
		return tls.Certificate{}, errors.New("a key of another kind")
	}
	return SelfSigned(key)
}
