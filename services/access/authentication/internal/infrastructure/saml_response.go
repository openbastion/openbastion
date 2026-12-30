package infrastructure

// The verification of a SAML response (ADR-0243, rules 7 to 9). What arrives is hostile XML sent by
// a browser nobody has identified yet. In order: the document's shape is bounded, before a tree is
// built from it; the one assertion's signature is verified against the pinned certificates; and the
// identity is read in the element the verification returns, rebuilt from the bytes that were
// digested — never in the document received. What the response says around the assertion is not
// signed: it can only refuse, never tell anything.

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math/big"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/beevik/etree"
	dsig "github.com/russellhaering/goxmldsig"
	"github.com/russellhaering/goxmldsig/etreeutils"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
)

const (
	nsSAML  = "urn:oasis:names:tc:SAML:2.0:assertion"
	nsSAMLP = "urn:oasis:names:tc:SAML:2.0:protocol"
	nsDSig  = "http://www.w3.org/2000/09/xmldsig#"

	statusSuccess    = "urn:oasis:names:tc:SAML:2.0:status:Success"
	bearer           = "urn:oasis:names:tc:SAML:2.0:cm:bearer"
	formatPersistent = "urn:oasis:names:tc:SAML:2.0:nameid-format:persistent"

	// maxSAMLResponse bounds the decoded response; 256 KiB of base64 at the Gateway hold less.
	maxSAMLResponse = 192 << 10
	// An assertion is flat, and a person's groups are counted in hundreds at most.
	maxSAMLDepth    = 24
	maxSAMLElements = 900
	maxSAMLAttrs    = 32

	samlSkew = time.Minute

	// Entra ID replaces the groups by this link past 150 of them: they are not known (ADR-0079).
	entraGroupsLink = "http://schemas.microsoft.com/claims/groups.link"
)

// Signature and digest methods: SHA-256 or better. SHA-1 is not in the lists, so it is refused.
var (
	samlSignatureMethods = []string{
		"http://www.w3.org/2001/04/xmldsig-more#rsa-sha256", "http://www.w3.org/2001/04/xmldsig-more#rsa-sha384", "http://www.w3.org/2001/04/xmldsig-more#rsa-sha512",
		"http://www.w3.org/2001/04/xmldsig-more#ecdsa-sha256", "http://www.w3.org/2001/04/xmldsig-more#ecdsa-sha384", "http://www.w3.org/2001/04/xmldsig-more#ecdsa-sha512",
	}
	samlDigestMethods = []string{"http://www.w3.org/2001/04/xmlenc#sha256", "http://www.w3.org/2001/04/xmldsig-more#sha384", "http://www.w3.org/2001/04/xmlenc#sha512"}
)

const (
	c14nExclusive      = "http://www.w3.org/2001/10/xml-exc-c14n#"
	transformEnveloped = "http://www.w3.org/2000/09/xmldsig#enveloped-signature"
)

// The refusals of a response, for the audit: a fixed list, never a word of the response.
func malformed(format string, a ...any) error {
	return &application.SAMLRefusal{Reason: application.SAMLResponseMalformed, Detail: fmt.Sprintf(format, a...)}
}
func badSignature(format string, a ...any) error {
	return &application.SAMLRefusal{Reason: application.SAMLSignatureRefused, Detail: fmt.Sprintf(format, a...)}
}
func badAssertion(format string, a ...any) error {
	return &application.SAMLRefusal{Reason: application.SAMLAssertionRefused, Detail: fmt.Sprintf(format, a...)}
}

// checkSAMLShape reads the raw tokens before any tree is built: one root, bounded depth, elements
// and attributes, no DTD, no processing instruction, no element ID twice, and exactly one
// assertion wherever it is.
func checkSAMLShape(raw []byte) error {
	if len(raw) == 0 || len(raw) > maxSAMLResponse {
		return malformed("%d bytes", len(raw))
	}
	if !utf8.Valid(raw) {
		return malformed("not UTF-8")
	}
	dec := xml.NewDecoder(bytes.NewReader(raw))
	dec.Strict = true
	depth, elements, roots, assertions, encrypted := 0, 0, 0, 0, 0
	ids := map[string]bool{}
	for first := true; ; first = false {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return malformed("not XML")
		}
		switch t := tok.(type) {
		case xml.Directive:
			return malformed("a DTD")
		case xml.ProcInst:
			if !first || t.Target != "xml" {
				return malformed("a processing instruction")
			}
		case xml.CharData:
			if depth == 0 && len(bytes.TrimSpace(t)) > 0 {
				return malformed("text around the document")
			}
		case xml.EndElement:
			depth--
		case xml.StartElement:
			if depth == 0 {
				roots++
			}
			depth++
			elements++
			if depth > maxSAMLDepth || elements > maxSAMLElements || len(t.Attr) > maxSAMLAttrs || roots > 1 {
				return malformed("too deep, too long or more than one document")
			}
			switch t.Name.Local {
			case "Assertion":
				assertions++
			case "EncryptedAssertion", "EncryptedID", "EncryptedAttribute":
				encrypted++
			}
			seen := map[xml.Name]bool{}
			for _, a := range t.Attr {
				if seen[a.Name] {
					return malformed("an attribute twice")
				}
				seen[a.Name] = true
				// Whatever its case or prefix: another parser may take any of them for the identifier.
				if strings.EqualFold(a.Name.Local, "id") {
					if a.Value == "" || ids[a.Value] {
						return malformed("an identifier empty or twice")
					}
					ids[a.Value] = true
				}
			}
		}
	}
	if encrypted > 0 {
		return malformed("an encrypted element: encryption is not supported, turn it off at the provider")
	}
	if roots != 1 || assertions != 1 {
		return malformed("%d assertion(s), one expected", assertions)
	}
	return nil
}

// kids are el's child elements of this name in this namespace.
func kids(el *etree.Element, ns, tag string) []*etree.Element {
	var out []*etree.Element
	for _, c := range el.ChildElements() {
		if c.Tag == tag && c.NamespaceURI() == ns {
			out = append(out, c)
		}
	}
	return out
}

func only(el *etree.Element, ns, tag string) *etree.Element {
	if k := kids(el, ns, tag); len(k) == 1 {
		return k[0]
	}
	return nil
}

// text is what el holds, which must be text and nothing else: an element or a comment in it would
// let two readers see two values.
func text(el *etree.Element) (string, bool) {
	if el == nil {
		return "", false
	}
	var b strings.Builder
	for _, c := range el.Child {
		t, ok := c.(*etree.CharData)
		if !ok {
			return "", false
		}
		b.WriteString(t.Data)
	}
	return strings.TrimSpace(b.String()), true
}

func attr(el *etree.Element, name string) string {
	for _, a := range el.Attr {
		if a.Space == "" && a.Key == name {
			return a.Value
		}
	}
	return ""
}

// verifySignedAssertion returns the assertion rebuilt from the bytes its signature covers, checked
// with one of the certificates. The library decides whether the signature is good; which signature,
// over what, and with which algorithms is decided here, before it is called.
func verifySignedAssertion(assertion *etree.Element, certs []*x509.Certificate, now time.Time) (*etree.Element, error) {
	id := attr(assertion, "ID")
	if id == "" {
		return nil, badSignature("the assertion has no ID")
	}
	// One signature, a child of the assertion: the library would take one from anywhere below it.
	signature := only(assertion, nsDSig, "Signature")
	n := 0
	for _, e := range assertion.FindElements(".//*") {
		if e.Tag == "Signature" {
			n++
		}
	}
	if signature == nil || n != 1 {
		return nil, badSignature("the assertion does not carry one signature of its own")
	}
	info := only(signature, nsDSig, "SignedInfo")
	if info == nil || only(signature, nsDSig, "SignatureValue") == nil {
		return nil, badSignature("an incomplete signature")
	}
	reference, method, canon := only(info, nsDSig, "Reference"), only(info, nsDSig, "SignatureMethod"), only(info, nsDSig, "CanonicalizationMethod")
	if reference == nil || method == nil || canon == nil || len(info.ChildElements()) != 3 {
		return nil, badSignature("not one reference")
	}
	if attr(reference, "URI") != "#"+id {
		return nil, badSignature("the signature is not over this assertion")
	}
	if attr(canon, "Algorithm") != c14nExclusive || !slices.Contains(samlSignatureMethods, attr(method, "Algorithm")) {
		return nil, badSignature("a signature or canonicalization method that is not accepted")
	}
	digest, transforms := only(reference, nsDSig, "DigestMethod"), only(reference, nsDSig, "Transforms")
	if digest == nil || !slices.Contains(samlDigestMethods, attr(digest, "Algorithm")) {
		return nil, badSignature("a digest method that is not accepted")
	}
	var algorithms []string
	if transforms != nil {
		for _, t := range transforms.ChildElements() {
			algorithms = append(algorithms, attr(t, "Algorithm"))
		}
	}
	if !slices.Equal(algorithms, []string{transformEnveloped, c14nExclusive}) {
		return nil, badSignature("transforms that are not accepted")
	}

	// Out of the response, with the namespaces it inherits. The certificate the response carries is
	// dropped: only the pinned ones count, and it is not signed.
	ctx, err := etreeutils.NSBuildParentContext(assertion)
	if err != nil {
		return nil, badSignature("namespaces")
	}
	alone, err := etreeutils.NSDetatch(ctx, assertion)
	if err != nil {
		return nil, badSignature("namespaces")
	}
	for _, s := range kids(alone, nsDSig, "Signature") {
		for _, c := range s.ChildElements() {
			if c.Tag == "KeyInfo" {
				s.RemoveChild(c)
			}
		}
	}
	expired := false
	for _, cert := range certs {
		if now.After(cert.NotAfter) || now.Before(cert.NotBefore) {
			expired = true
			continue
		}
		v := &dsig.ValidationContext{CertificateStore: &dsig.MemoryX509CertificateStore{Roots: []*x509.Certificate{cert}}, IdAttribute: "ID", Clock: dsig.NewFakeClockAt(now)}
		if signed, err := v.Validate(withDERSignature(alone, cert)); err == nil {
			return signed, nil
		}
	}
	if expired {
		return nil, &application.SAMLRefusal{Reason: application.SAMLCertificateExpired, Detail: "a pinned certificate is out of its dates, and no other verifies the signature"}
	}
	return nil, badSignature("no pinned certificate verifies it")
}

// withDERSignature is assertion with an ECDSA signature written as Go's crypto/x509 reads it. XML
// Signature writes r and s side by side (xmldsig-core §6.4.3); the library passes them on as they
// are, so it would refuse every provider that follows the standard.
func withDERSignature(assertion *etree.Element, cert *x509.Certificate) *etree.Element {
	key, ok := cert.PublicKey.(*ecdsa.PublicKey)
	if !ok {
		return assertion
	}
	out := assertion.Copy()
	value := only(only(out, nsDSig, "Signature"), nsDSig, "SignatureValue")
	v, _ := text(value)
	raw, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(v), ""))
	size := (key.Curve.Params().BitSize + 7) / 8
	if err != nil || len(raw) != 2*size {
		return assertion // refused by the verification
	}
	der, err := asn1.Marshal(struct{ R, S *big.Int }{new(big.Int).SetBytes(raw[:size]), new(big.Int).SetBytes(raw[size:])})
	if err != nil {
		return assertion
	}
	value.SetText(base64.StdEncoding.EncodeToString(der))
	return out
}

// VerifyResponse is application.SAMLProvider.VerifyResponse.
func (p *SAMLProvider) VerifyResponse(encoded string) (application.SAMLIdentity, error) {
	var none application.SAMLIdentity
	raw, err := base64.StdEncoding.DecodeString(strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' {
			return -1
		}
		return r
	}, encoded))
	if err != nil {
		return none, malformed("not base64")
	}
	if err := checkSAMLShape(raw); err != nil {
		return none, err
	}
	doc := etree.NewDocument()
	if err := doc.ReadFromBytes(raw); err != nil || doc.Root() == nil {
		return none, malformed("not XML")
	}
	response := doc.Root()
	if response.Tag != "Response" || response.NamespaceURI() != nsSAMLP || attr(response, "Version") != "2.0" {
		return none, malformed("not a SAML 2.0 response")
	}
	// Not signed: these can only refuse.
	if attr(response, "Destination") != p.acsURL {
		return none, badAssertion("another destination")
	}
	status := only(response, nsSAMLP, "Status")
	if status == nil || only(status, nsSAMLP, "StatusCode") == nil || attr(only(status, nsSAMLP, "StatusCode"), "Value") != statusSuccess {
		return none, &application.SAMLRefusal{Reason: application.SAMLProviderRefused, Detail: "the provider did not say success"}
	}
	if issuers := kids(response, nsSAML, "Issuer"); len(issuers) > 0 {
		if v, ok := text(issuers[0]); len(issuers) > 1 || !ok || v != p.entityID {
			return none, badAssertion("another issuer")
		}
	}
	assertion := only(response, nsSAML, "Assertion")
	if assertion == nil {
		return none, malformed("the assertion is not the response's own")
	}
	now := p.now()
	signed, err := verifySignedAssertion(assertion, p.certificates, now)
	if err != nil {
		return none, err
	}
	id, err := p.readAssertion(signed, now)
	if err != nil {
		return none, err
	}
	if attr(response, "InResponseTo") != id.InResponseTo {
		return none, badAssertion("the response and its assertion answer two requests")
	}
	return id, nil
}

// samlTime reads an optional instant; ok is false when it is there and not one.
func samlTime(el *etree.Element, name string) (at time.Time, present, ok bool) {
	v := attr(el, name)
	if v == "" {
		return at, false, true
	}
	at, err := time.Parse(time.RFC3339Nano, v)
	return at, true, err == nil
}

// within: now is in the window el declares, a minute aside on each side.
func within(el *etree.Element, now time.Time, endRequired bool) bool {
	from, hasFrom, ok1 := samlTime(el, "NotBefore")
	until, hasUntil, ok2 := samlTime(el, "NotOnOrAfter")
	if !ok1 || !ok2 || (endRequired && !hasUntil) {
		return false
	}
	return (!hasFrom || !now.Add(samlSkew).Before(from)) && (!hasUntil || now.Add(-samlSkew).Before(until))
}

// readAssertion reads a, the element the signature covers.
func (p *SAMLProvider) readAssertion(a *etree.Element, now time.Time) (application.SAMLIdentity, error) {
	var id application.SAMLIdentity
	if a == nil || a.Tag != "Assertion" || a.NamespaceURI() != nsSAML || attr(a, "Version") != "2.0" {
		return id, badAssertion("not a SAML 2.0 assertion")
	}
	if v, ok := text(only(a, nsSAML, "Issuer")); !ok || v != p.entityID {
		return id, badAssertion("another issuer")
	}
	issued, there, ok := samlTime(a, "IssueInstant")
	if !there || !ok || issued.After(now.Add(samlSkew)) || issued.Before(now.Add(-application.AttemptTTL-samlSkew)) {
		return id, badAssertion("not issued now")
	}

	conditions := only(a, nsSAML, "Conditions")
	if conditions == nil || !within(conditions, now, true) {
		return id, badAssertion("out of its dates")
	}
	audiences := 0
	for _, c := range conditions.ChildElements() {
		switch {
		case c.NamespaceURI() == nsSAML && c.Tag == "AudienceRestriction":
			audiences++
			if !slices.ContainsFunc(kids(c, nsSAML, "Audience"), func(e *etree.Element) bool { v, ok := text(e); return ok && v == p.spEntityID }) {
				return id, badAssertion("for another audience")
			}
		case c.NamespaceURI() == nsSAML && (c.Tag == "OneTimeUse" || c.Tag == "ProxyRestriction"): // an answer serves once here, and is passed to no one
		default:
			return id, badAssertion("a condition that is not understood")
		}
	}
	if audiences == 0 {
		return id, badAssertion("for no audience")
	}

	subject := only(a, nsSAML, "Subject")
	if subject == nil {
		return id, badAssertion("no subject")
	}
	for _, c := range kids(subject, nsSAML, "SubjectConfirmation") {
		d := only(c, nsSAML, "SubjectConfirmationData")
		if attr(c, "Method") != bearer || d == nil || attr(d, "Recipient") != p.acsURL || attr(d, "InResponseTo") == "" || !within(d, now, true) {
			continue
		}
		if id.InResponseTo != "" && id.InResponseTo != attr(d, "InResponseTo") {
			return id, badAssertion("it answers two requests")
		}
		id.InResponseTo = attr(d, "InResponseTo")
	}
	if id.InResponseTo == "" {
		return id, badAssertion("not for this recipient, not now, or no answer to a request")
	}
	authentications := kids(a, nsSAML, "AuthnStatement")
	if len(authentications) == 0 {
		return id, badAssertion("it does not say the person authenticated")
	}
	for _, s := range authentications {
		if end, there, ok := samlTime(s, "SessionNotOnOrAfter"); !ok || (there && !now.Add(-samlSkew).Before(end)) {
			return id, badAssertion("the provider's session is over")
		}
	}

	values, err := samlAttributes(a)
	if err != nil {
		return id, err
	}
	if p.subjectAttribute != "" {
		if len(values[p.subjectAttribute]) == 1 {
			id.Subject = values[p.subjectAttribute][0]
		}
	} else if n := only(subject, nsSAML, "NameID"); n != nil {
		if attr(n, "Format") != formatPersistent {
			return id, badAssertion("a NameID that is not persistent")
		}
		id.Subject, _ = text(n)
	}
	if !stableSubject(id.Subject) {
		return id, badAssertion("no stable identifier")
	}
	if v := values[p.nameAttribute]; p.nameAttribute != "" && len(v) == 1 && printable(v[0], 200) {
		id.Name = v[0]
	}
	if _, linked := values[entraGroupsLink]; linked {
		return id, badAssertion("the groups are a link, not a list: limit them to those of the application at the provider")
	}
	id.Groups = values[p.groupsAttribute]
	return id, nil
}

// samlAttributes are the values by attribute name. A name written several times has all its values:
// Keycloak writes « Role » once per role. What must be one — the identifier — is refused if it is not.
func samlAttributes(a *etree.Element) (map[string][]string, error) {
	out := map[string][]string{}
	for _, s := range kids(a, nsSAML, "AttributeStatement") {
		for _, at := range kids(s, nsSAML, "Attribute") {
			name := attr(at, "Name")
			if name == "" {
				return nil, badAssertion("an attribute without a name")
			}
			if out[name] == nil {
				out[name] = []string{}
			}
			for _, v := range kids(at, nsSAML, "AttributeValue") {
				// A value that is not text (an eduPersonTargetedID holds a NameID) is not one we read.
				if s, ok := text(v); ok {
					out[name] = append(out[name], s)
				}
			}
		}
	}
	return out, nil
}

func printable(s string, limit int) bool {
	if s == "" || len(s) > limit {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) })
}

// stableSubject: what names the account, 1 to 255 printable bytes without a space.
func stableSubject(s string) bool { return printable(s, 255) && !strings.Contains(s, " ") }

// acceptableKey: RSA of 2048 bits or more, or ECDSA of 256 or more.
func acceptableKey(c *x509.Certificate) bool {
	switch k := c.PublicKey.(type) {
	case *rsa.PublicKey:
		return k.N.BitLen() >= 2048
	case *ecdsa.PublicKey:
		return k.Curve.Params().BitSize >= 256
	}
	return false
}
