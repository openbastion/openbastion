package infrastructure

// One SAML 2.0 identity provider (ADR-0243): its configuration, and the request that sends a browser
// to it. Nothing is downloaded: the provider's address and certificate are declared.

import (
	"bytes"
	"compress/flate"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
)

// SAMLEntryConfig is one entry of the `saml` list of IDENTITY_PROVIDERS_FILE.
type SAMLEntryConfig struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// EntityID is the provider's own name, SSOURL where a browser is sent to authenticate.
	EntityID string `json:"entity_id"`
	SSOURL   string `json:"sso_url"`
	// CertificateFile is the provider's signing certificate, in PEM; NextCertificateFile, optional,
	// the one it will sign with next.
	CertificateFile     string `json:"certificate_file"`
	NextCertificateFile string `json:"next_certificate_file"`
	// SPEntityID is OpenBastion's name at the provider, ACSURL the address the response comes to:
	// https://<gateway>/auth/saml/<id>/acs.
	SPEntityID string `json:"sp_entity_id"`
	ACSURL     string `json:"acs_url"`
	// SubjectAttribute names the attribute that identifies a person for good. Empty: the NameID,
	// which must then be persistent.
	SubjectAttribute string `json:"subject_attribute"`
	NameAttribute    string `json:"name_attribute"`
	GroupsAttribute  string `json:"groups_attribute"`
	RoleMapFile      string `json:"role_map_file"`
	// UserPortal offers this provider in the User Portal too, as portal_redirect_url does for OIDC.
	UserPortal bool `json:"user_portal"`
	// PreviousEntityID declares a change of entity_id (ADR-0078).
	PreviousEntityID string      `json:"previous_entity_id"`
	SCIM             *SCIMConfig `json:"scim"`
}

// SAMLProvider is application.SAMLProvider over one entry.
type SAMLProvider struct {
	entityID, ssoURL, spEntityID, acsURL             string
	subjectAttribute, nameAttribute, groupsAttribute string
	certificates                                     []*x509.Certificate
	applications                                     []string
	now                                              func() time.Time
}

// Attributes that can be given to somebody else one day: an account bound to one would be too.
var reassignableAttributes = []string{
	"mail", "email", "emailaddress", "upn", "name", "displayname", "username", "samaccountname", "uid", "edupersonprincipalname",
	"urn:oid:0.9.2342.19200300.100.1.3", "urn:oid:0.9.2342.19200300.100.1.1", "urn:oid:1.3.6.1.4.1.5923.1.1.1.6",
}

func reassignable(attribute string) bool {
	a := strings.ToLower(attribute)
	return slices.Contains(reassignableAttributes, a) || slices.Contains(reassignableAttributes, a[strings.LastIndexAny(a, "/:")+1:])
}

// checkSAMLEntry checks what the file says, before any certificate is read.
func checkSAMLEntry(e SAMLEntryConfig) error {
	for _, f := range []struct{ field, v string }{{"entity_id", e.EntityID}, {"sso_url", e.SSOURL}, {"certificate_file", e.CertificateFile}, {"sp_entity_id", e.SPEntityID},
		{"acs_url", e.ACSURL}, {"groups_attribute", e.GroupsAttribute}, {"role_map_file", e.RoleMapFile}} {
		if f.v == "" {
			return fmt.Errorf("%s is required", f.field)
		}
	}
	if e.EntityID == e.SPEntityID {
		return errors.New("entity_id is the provider's name and sp_entity_id is OpenBastion's: they differ")
	}
	if _, err := samlURL(e.SSOURL); err != nil {
		return fmt.Errorf("sso_url: %v", err)
	}
	acs, err := samlURL(e.ACSURL)
	if err != nil {
		return fmt.Errorf("acs_url: %v", err)
	}
	if want := "/auth/saml/" + e.ID + "/acs"; acs.Path != want || acs.RawQuery != "" {
		return fmt.Errorf("acs_url is the Gateway's address followed by %s", want)
	}
	if reassignable(e.SubjectAttribute) {
		return fmt.Errorf("subject_attribute %q can be given to somebody else one day, who would get the account: name an identifier that never is, or leave it empty for a persistent NameID", e.SubjectAttribute)
	}
	return nil
}

// samlURL: https, or http to this machine alone (a test); no user, no fragment.
func samlURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return nil, errors.New("not an address")
	}
	if ip := net.ParseIP(u.Hostname()); u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || ip != nil && ip.IsLoopback())) {
		return nil, errors.New("https is required")
	}
	return u, nil
}

// NewSAMLProvider reads the certificates of e, which LoadProvidersFile has checked. A certificate out
// of its dates does not stop the start, which would also shut out everybody else: it is refused at
// each login, and Expiry says it.
func NewSAMLProvider(e SAMLEntryConfig) (*SAMLProvider, error) {
	p := &SAMLProvider{entityID: e.EntityID, ssoURL: e.SSOURL, spEntityID: e.SPEntityID, acsURL: e.ACSURL,
		subjectAttribute: e.SubjectAttribute, nameAttribute: e.NameAttribute, groupsAttribute: e.GroupsAttribute,
		applications: []string{application.ApplicationAdminUI}, now: time.Now}
	if e.UserPortal {
		p.applications = append(p.applications, application.ApplicationUserPortal)
	}
	for _, f := range []struct{ field, path string }{{"certificate_file", e.CertificateFile}, {"next_certificate_file", e.NextCertificateFile}} {
		if f.path == "" {
			continue
		}
		c, err := readSAMLCertificate(f.path)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", f.field, err)
		}
		p.certificates = append(p.certificates, c)
	}
	return p, nil
}

// readSAMLCertificate reads the one certificate of path. Whoever can write it can sign anyone in.
func readSAMLCertificate(path string) (*x509.Certificate, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o022 != 0 {
		return nil, fmt.Errorf("it must be a regular file that neither its group nor others can write (mode %#o)", info.Mode().Perm())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, rest := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) > 0 {
		return nil, errors.New("it must hold one certificate in PEM, and nothing else")
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, errors.New("it is not a certificate")
	}
	if !acceptableKey(c) {
		return nil, errors.New("its key is too weak: RSA of 2048 bits or more, or ECDSA of 256 or more")
	}
	return c, nil
}

// Applications is application.SAMLProvider.Applications.
func (p *SAMLProvider) Applications() []string { return p.applications }

// Expiry is when the last of its certificates ends: past it, nobody logs in.
func (p *SAMLProvider) Expiry() time.Time {
	var last time.Time
	for _, c := range p.certificates {
		if c.NotAfter.After(last) {
			last = c.NotAfter
		}
	}
	return last
}

// AuthnRequestURL is application.SAMLProvider.AuthnRequestURL: the HTTP-Redirect binding, not signed.
func (p *SAMLProvider) AuthnRequestURL(requestID string) (string, error) {
	type issuer struct {
		XMLName xml.Name `xml:"urn:oasis:names:tc:SAML:2.0:assertion Issuer"`
		Value   string   `xml:",chardata"`
	}
	type policy struct {
		Format      string `xml:"Format,attr"`
		AllowCreate bool   `xml:"AllowCreate,attr"`
	}
	req := struct {
		XMLName         xml.Name `xml:"urn:oasis:names:tc:SAML:2.0:protocol AuthnRequest"`
		ID              string   `xml:"ID,attr"`
		Version         string   `xml:"Version,attr"`
		IssueInstant    string   `xml:"IssueInstant,attr"`
		Destination     string   `xml:"Destination,attr"`
		ACS             string   `xml:"AssertionConsumerServiceURL,attr"`
		ProtocolBinding string   `xml:"ProtocolBinding,attr"`
		Issuer          issuer
		NameIDPolicy    *policy `xml:"urn:oasis:names:tc:SAML:2.0:protocol NameIDPolicy"`
	}{ID: requestID, Version: "2.0", IssueInstant: p.now().UTC().Format("2006-01-02T15:04:05Z"), Destination: p.ssoURL, ACS: p.acsURL,
		ProtocolBinding: "urn:oasis:names:tc:SAML:2.0:bindings:HTTP-POST", Issuer: issuer{Value: p.spEntityID}}
	if p.subjectAttribute == "" {
		req.NameIDPolicy = &policy{Format: formatPersistent, AllowCreate: true}
	}
	raw, err := xml.Marshal(req)
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	z, _ := flate.NewWriter(&b, flate.DefaultCompression)
	if _, err := z.Write(raw); err != nil {
		return "", err
	}
	if err := z.Close(); err != nil {
		return "", err
	}
	u, err := url.Parse(p.ssoURL)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("SAMLRequest", base64.StdEncoding.EncodeToString(b.Bytes()))
	u.RawQuery = q.Encode()
	return u.String(), nil
}
