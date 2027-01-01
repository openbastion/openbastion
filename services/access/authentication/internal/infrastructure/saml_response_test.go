package infrastructure

// ADR-0243: every known way to make a response say what its provider did not sign. The provider here
// signs for real; each attack starts from an answer that is accepted as it is.

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/beevik/etree"
	dsig "github.com/russellhaering/goxmldsig"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
)

const (
	testEntity = "https://idp.example/saml"
	testSP     = "https://bastion.example"
	testACS    = "https://bastion.example/auth/saml/corp/acs"
	testReq    = "_request-1"
	victim     = "victim-0001"
	attacker   = "attacker-0002"
)

var samlNow = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

type samlSigner struct {
	key  crypto.Signer
	cert *x509.Certificate
}

func newSigner(t testing.TB, key crypto.Signer, from, until time.Time) samlSigner {
	t.Helper()
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "idp"}, NotBefore: from, NotAfter: until}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	return samlSigner{key, c}
}

func rsaSigner(t testing.TB) samlSigner {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return newSigner(t, k, samlNow.Add(-time.Hour), samlNow.Add(24*time.Hour))
}

// answer is an assertion before its signature; each test changes what it is about.
type answer struct {
	subject, format, issuer, audience, recipient, inResponseTo, destination, responseTo, status string
	issued, from, until, confirmUntil                                                           time.Time
	noAudience                                                                                  bool
	conditions, attributes, authn, id                                                           string
	method                                                                                      string // of signature
}

func goodAnswer() answer {
	return answer{subject: attacker, format: formatPersistent, issuer: testEntity, audience: testSP, recipient: testACS, inResponseTo: testReq, destination: testACS, responseTo: testReq,
		status: statusSuccess, issued: samlNow, from: samlNow.Add(-time.Minute), until: samlNow.Add(5 * time.Minute), confirmUntil: samlNow.Add(5 * time.Minute), id: "_a1",
		authn:      `<saml:AuthnStatement AuthnInstant="2026-12-30T12:00:00Z"/>`,
		attributes: `<saml:Attribute Name="groups"><saml:AttributeValue>dbas</saml:AttributeValue><saml:AttributeValue>staff</saml:AttributeValue></saml:Attribute><saml:Attribute Name="displayName"><saml:AttributeValue>Mallory</saml:AttributeValue></saml:Attribute>`}
}

func at(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func (a answer) assertion() string {
	out := fmt.Sprintf(`<saml:Assertion xmlns:saml="%s" ID="%s" Version="2.0" IssueInstant="%s"><saml:Issuer>%s</saml:Issuer><saml:Subject><saml:NameID Format="%s">%s</saml:NameID><saml:SubjectConfirmation Method="%s"><saml:SubjectConfirmationData Recipient="%s" InResponseTo="%s" NotOnOrAfter="%s"/></saml:SubjectConfirmation></saml:Subject><saml:Conditions NotBefore="%s" NotOnOrAfter="%s"><saml:AudienceRestriction><saml:Audience>%s</saml:Audience></saml:AudienceRestriction>%s</saml:Conditions>%s<saml:AttributeStatement>%s</saml:AttributeStatement></saml:Assertion>`,
		nsSAML, a.id, at(a.issued), a.issuer, a.format, a.subject, bearer, a.recipient, a.inResponseTo, at(a.confirmUntil), at(a.from), at(a.until), a.audience, a.conditions, a.authn, a.attributes)
	if a.noAudience {
		out = strings.Replace(out, "<saml:AudienceRestriction><saml:Audience>"+a.audience+"</saml:Audience></saml:AudienceRestriction>", "", 1)
	}
	return out
}

func (a answer) wrap(assertion string) string {
	return fmt.Sprintf(`<samlp:Response xmlns:samlp="%s" xmlns:saml="%s" ID="_r1" Version="2.0" IssueInstant="%s" Destination="%s" InResponseTo="%s"><saml:Issuer>%s</saml:Issuer><samlp:Status><samlp:StatusCode Value="%s"/></samlp:Status>%s</samlp:Response>`,
		nsSAMLP, nsSAML, at(a.issued), a.destination, a.responseTo, testEntity, a.status, assertion)
}

func (s samlSigner) sign(t testing.TB, xml, method string) string {
	t.Helper()
	doc := etree.NewDocument()
	if err := doc.ReadFromString(xml); err != nil {
		t.Fatal(err)
	}
	ctx, err := dsig.NewSigningContext(s.key, [][]byte{s.cert.Raw})
	if err != nil {
		t.Fatal(err)
	}
	ctx.Canonicalizer = dsig.MakeC14N10ExclusiveCanonicalizerWithPrefixList("")
	if method == "" {
		method = samlSignatureMethods[0]
		if _, ok := s.key.(*ecdsa.PrivateKey); ok {
			method = samlSignatureMethods[3]
		}
	}
	if err := ctx.SetSignatureMethod(method); err != nil {
		t.Fatal(err)
	}
	signed, err := ctx.SignEnveloped(doc.Root())
	if err != nil {
		t.Fatal(err)
	}
	if k, ok := s.key.(*ecdsa.PrivateKey); ok { // as the standard writes it: r and s side by side
		v := signed.FindElement("./Signature/SignatureValue")
		der, _ := base64.StdEncoding.DecodeString(v.Text())
		var sig struct{ R, S *big.Int }
		if _, err := asn1.Unmarshal(der, &sig); err != nil {
			t.Fatal(err)
		}
		size := (k.Curve.Params().BitSize + 7) / 8
		v.SetText(base64.StdEncoding.EncodeToString(append(sig.R.FillBytes(make([]byte, size)), sig.S.FillBytes(make([]byte, size))...)))
	}
	out := etree.NewDocument()
	out.SetRoot(signed)
	v, err := out.WriteToString()
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// signingForm is how a signature says it was made.
type signingForm struct {
	uri, digest, canon, method string // method: RSA SHA-256 if empty
	transforms                 []string
}

// signAs signs an assertion with the form f, whatever it says: the library only
// signs in the usual one.
func (s samlSigner) signAs(t *testing.T, assertion string, f signingForm) string {
	t.Helper()
	canonical := func(xml, method string) []byte {
		doc := etree.NewDocument()
		if err := doc.ReadFromString(xml); err != nil {
			t.Fatal(err)
		}
		c := dsig.MakeC14N10ExclusiveCanonicalizerWithPrefixList("")
		if method != c14nExclusive {
			c = dsig.MakeC14N10ExclusiveWithCommentsCanonicalizerWithPrefixList("")
		}
		out, err := c.Canonicalize(doc.Root())
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	body := canonical(assertion, c14nExclusive)
	sum := sha256.Sum256(body)
	digest := sum[:]
	if strings.HasSuffix(f.digest, "sha1") {
		weak := sha1.Sum(body)
		digest = weak[:]
	}
	var transforms strings.Builder
	for _, a := range f.transforms {
		transforms.WriteString(`<ds:Transform Algorithm="` + a + `"/>`)
	}
	method, hash := f.method, crypto.SHA256
	if method == "" {
		method = samlSignatureMethods[0]
	}
	if strings.HasSuffix(method, "sha1") {
		hash = crypto.SHA1
	}
	info := fmt.Sprintf(`<ds:SignedInfo xmlns:ds="%s"><ds:CanonicalizationMethod Algorithm="%s"/><ds:SignatureMethod Algorithm="%s"/><ds:Reference URI="%s"><ds:Transforms>%s</ds:Transforms><ds:DigestMethod Algorithm="%s"/><ds:DigestValue>%s</ds:DigestValue></ds:Reference></ds:SignedInfo>`,
		nsDSig, f.canon, method, f.uri, transforms.String(), f.digest, base64.StdEncoding.EncodeToString(digest))
	h := hash.New()
	h.Write(canonical(info, f.canon))
	value, err := s.key.Sign(rand.Reader, h.Sum(nil), hash)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Replace(assertion, "</saml:Assertion>", `<ds:Signature xmlns:ds="`+nsDSig+`">`+info+"<ds:SignatureValue>"+base64.StdEncoding.EncodeToString(value)+"</ds:SignatureValue></ds:Signature></saml:Assertion>", 1)
}

func (s samlSigner) response(t testing.TB, a answer) string {
	return a.wrap(s.sign(t, a.assertion(), a.method))
}

func testProvider(certs ...*x509.Certificate) *SAMLProvider {
	return &SAMLProvider{entityID: testEntity, ssoURL: "https://idp.example/sso", spEntityID: testSP, acsURL: testACS, nameAttribute: "displayName", groupsAttribute: "groups",
		certificates: certs, now: func() time.Time { return samlNow }}
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func wantSAMLRefusal(t *testing.T, p *SAMLProvider, xml, reason string) {
	t.Helper()
	id, err := p.VerifyResponse(b64(xml))
	var r *application.SAMLRefusal
	if !errors.As(err, &r) {
		t.Fatalf("accepted as %+v (error %v)", id, err)
	}
	if r.Reason != reason {
		t.Fatalf("refused for %q (%s), want %q", r.Reason, r.Detail, reason)
	}
	for _, said := range []string{victim, attacker, "evil"} {
		if strings.Contains(r.Detail, said) {
			t.Fatalf("the refusal repeats the response: %s", r.Detail)
		}
	}
}

func TestSAML_AnAnswerOfTheProviderSaysWhoSignsIn(t *testing.T) {
	s := rsaSigner(t)
	p256, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ec := newSigner(t, p256, samlNow.Add(-time.Hour), samlNow.Add(time.Hour))
	for name, c := range map[string]struct {
		signer samlSigner
		p      *SAMLProvider
	}{
		"RSA":   {s, testProvider(s.cert)},
		"ECDSA": {ec, testProvider(ec.cert)},
		"the next certificate, before the switch": {ec, testProvider(s.cert, ec.cert)},
	} {
		t.Run(name, func(t *testing.T) {
			id, err := c.p.VerifyResponse(b64(c.signer.response(t, goodAnswer())))
			if err != nil {
				t.Fatal(err)
			}
			if id.Subject != attacker || id.Name != "Mallory" || !slices.Equal(id.Groups, []string{"dbas", "staff"}) || id.InResponseTo != testReq {
				t.Fatalf("read %+v", id)
			}
		})
	}
	// An attribute as the stable identifier, as with Entra ID: the NameID no longer matters.
	p := testProvider(s.cert)
	p.subjectAttribute = "http://schemas.microsoft.com/identity/claims/objectidentifier"
	a := goodAnswer()
	a.format = "urn:oasis:names:tc:SAML:1.1:nameid-format:emailAddress"
	a.attributes += `<saml:Attribute Name="` + p.subjectAttribute + `"><saml:AttributeValue>oid-7</saml:AttributeValue></saml:Attribute>`
	if id, err := p.VerifyResponse(b64(s.response(t, a))); err != nil || id.Subject != "oid-7" {
		t.Fatalf("%+v %v", id, err)
	}
	// The identifier twice: neither is chosen.
	a.attributes += `<saml:Attribute Name="` + p.subjectAttribute + `"><saml:AttributeValue>oid-8</saml:AttributeValue></saml:Attribute>`
	wantSAMLRefusal(t, p, s.response(t, a), application.SAMLAssertionRefused)
	// Groups one attribute at a time, as Keycloak writes roles: all of them.
	a = goodAnswer()
	a.attributes = `<saml:Attribute Name="groups"><saml:AttributeValue>dbas</saml:AttributeValue></saml:Attribute><saml:Attribute Name="groups"><saml:AttributeValue>staff</saml:AttributeValue></saml:Attribute>`
	if id, err := testProvider(s.cert).VerifyResponse(b64(s.response(t, a))); err != nil || !slices.Equal(id.Groups, []string{"dbas", "staff"}) {
		t.Fatalf("%+v %v", id, err)
	}
	// The whole response signed too, as many providers do: nothing more is asked of it.
	if id, err := testProvider(s.cert).VerifyResponse(b64(s.sign(t, s.response(t, goodAnswer()), ""))); err != nil || id.Subject != attacker {
		t.Fatalf("response and assertion both signed: %+v %v", id, err)
	}
}

// The attacker holds a genuine answer, for their own account, and wants the victim's.
func TestSAML_SignedContentCannotBeMovedAwayFromWhatIsRead(t *testing.T) {
	s := rsaSigner(t)
	p := testProvider(s.cert)
	a := goodAnswer()
	signed := s.sign(t, a.assertion(), "")
	evil := func(id string) string {
		e := a
		e.subject, e.id = victim, id
		return e.assertion()
	}
	i := strings.Index(signed, "<ds:Signature")
	j := strings.Index(signed, "</ds:Signature>") + len("</ds:Signature>")
	signature, bare := signed[i:j], signed[:i]+signed[j:]
	inside := func(outer, tag, what string) string { return strings.Replace(outer, tag, what+tag, 1) }
	inSignature := func(what string) string {
		return strings.Replace(signature, "</ds:Signature>", "<ds:Object>"+what+"</ds:Object></ds:Signature>", 1)
	}
	whole := s.sign(t, a.wrap(a.assertion()), "") // the response alone is signed
	wi, wj := strings.Index(whole, "<ds:Signature"), strings.Index(whole, "</ds:Signature>")+len("</ds:Signature>")
	wholeSignature, wholeBare := whole[wi:wj], whole[:wi]+whole[wj:]
	evilResponse := strings.Replace(a.wrap(evil("_a1")), `ID="_r1"`, `ID="_evil"`, 1)

	for name, c := range map[string]struct{ xml, reason string }{
		// The eight known forms of signature wrapping (Somorovsky et al., « On Breaking SAML »).
		"1: the signed response inside the signature of another":       {inside(evilResponse, "</samlp:Response>", strings.Replace(wholeSignature, "</ds:Signature>", "<ds:Object>"+wholeBare+"</ds:Object></ds:Signature>", 1)), application.SAMLResponseMalformed},
		"2: the signed response beside its signature, in another":      {inside(evilResponse, "</samlp:Response>", wholeSignature+wholeBare), application.SAMLResponseMalformed},
		"3: an assertion before the signed one":                        {a.wrap(evil("_evil") + signed), application.SAMLResponseMalformed},
		"4: the signed assertion inside another":                       {a.wrap(inside(evil("_evil"), "</saml:Assertion>", signed)), application.SAMLResponseMalformed},
		"5: another assertion carries the signature, the signed after": {a.wrap(inside(evil("_evil"), "</saml:Assertion>", signature) + bare), application.SAMLResponseMalformed},
		"6: the signed assertion inside the signature of another":      {a.wrap(inside(evil("_evil"), "</saml:Assertion>", inSignature(bare))), application.SAMLResponseMalformed},
		"7: another assertion in an extension":                         {a.wrap("<samlp:Extensions>" + evil("_evil") + "</samlp:Extensions>" + signed), application.SAMLResponseMalformed},
		"8: the signed assertion in an object of the signature":        {a.wrap(inside(evil("_evil"), "</saml:Assertion>", inSignature("<x>"+bare+"</x>"))), application.SAMLResponseMalformed},

		"the content changed": {a.wrap(strings.Replace(signed, attacker, victim, 1)), application.SAMLSignatureRefused},
		"a group added":       {a.wrap(strings.Replace(signed, ">staff<", ">bastion-admins<", 1)), application.SAMLSignatureRefused},
		"no signature":        {a.wrap(evil("_a1")), application.SAMLSignatureRefused},
		"the signature of the signed one, on another":   {a.wrap(inside(evil("_a1"), "</saml:Assertion>", signature)), application.SAMLSignatureRefused},
		"the signature deeper than the assertion's own": {a.wrap(inside(bare, "</saml:Subject>", signature)), application.SAMLSignatureRefused},
		"two signatures":                              {a.wrap(inside(signed, "</saml:Assertion>", signature)), application.SAMLSignatureRefused},
		"the response alone is signed":                {whole, application.SAMLSignatureRefused},
		"the same ID twice":                           {a.wrap(`<samlp:Extensions><x ID="_a1"/></samlp:Extensions>` + signed), application.SAMLResponseMalformed},
		"the same ID twice, in another case":          {a.wrap(`<samlp:Extensions><x id="_a1"/></samlp:Extensions>` + signed), application.SAMLResponseMalformed},
		"an assertion of another namespace, beside":   {a.wrap(`<x:Assertion xmlns:x="evil" ID="_x"/>` + signed), application.SAMLResponseMalformed},
		"an assertion that is not the response's own": {a.wrap("<samlp:Extensions>" + signed + "</samlp:Extensions>"), application.SAMLResponseMalformed},
		"an encrypted assertion beside":               {a.wrap("<saml:EncryptedAssertion/>" + signed), application.SAMLResponseMalformed},
		"a DTD":                                       {`<!DOCTYPE r [<!ENTITY who "` + victim + `">]>` + a.wrap(signed), application.SAMLResponseMalformed},
		"a processing instruction":                    {a.wrap("<?evil x?>" + signed), application.SAMLResponseMalformed},
		"two documents":                               {a.wrap(signed) + a.wrap(signed), application.SAMLResponseMalformed},
		"not XML":                                     {"SAML", application.SAMLResponseMalformed},
		"nothing":                                     {"", application.SAMLResponseMalformed},
		"too deep":                                    {a.wrap(strings.Repeat("<x>", 30) + strings.Repeat("</x>", 30) + signed), application.SAMLResponseMalformed},
		"too long":                                    {a.wrap(strings.Repeat("<x/>", 1000) + signed), application.SAMLResponseMalformed},
		"too big":                                     {a.wrap("<x>" + strings.Repeat("x", 200<<10) + "</x>" + signed), application.SAMLResponseMalformed},
		"a reference to the whole document":           {a.wrap(strings.Replace(signed, `URI="#_a1"`, `URI=""`, 1)), application.SAMLSignatureRefused},
	} {
		t.Run(name, func(t *testing.T) { wantSAMLRefusal(t, p, c.xml, c.reason) })
	}

	// CVE-2018-0489 and its family: a comment cuts the identifier in two for a careless reader. The
	// signature does not cover comments, so it still verifies: the whole identifier must be read.
	cut := a
	cut.subject = victim + ".evil.example"
	x := s.response(t, cut)
	id, err := p.VerifyResponse(b64(strings.Replace(x, victim+".evil", victim+"<!-- -->.evil", 1)))
	if err != nil || id.Subject != victim+".evil.example" {
		t.Fatalf("read %q, %v", id.Subject, err)
	}
}

func TestSAML_OnlyAPinnedCertificateAndAStrongAlgorithmSign(t *testing.T) {
	s, other := rsaSigner(t), rsaSigner(t)
	p := testProvider(s.cert)
	a := goodAnswer()
	// Signed by another key, whose certificate the response carries.
	wantSAMLRefusal(t, p, other.response(t, a), application.SAMLSignatureRefused)
	// Signed by another key, the pinned certificate slipped in its place.
	forged := strings.Replace(other.response(t, a), base64.StdEncoding.EncodeToString(other.cert.Raw), base64.StdEncoding.EncodeToString(s.cert.Raw), 1)
	wantSAMLRefusal(t, p, forged, application.SAMLSignatureRefused)
	// Genuine, whatever certificate it carries: that one is ignored, not trusted nor needed.
	swapped := strings.Replace(s.response(t, a), base64.StdEncoding.EncodeToString(s.cert.Raw), base64.StdEncoding.EncodeToString(other.cert.Raw), 1)
	if _, err := p.VerifyResponse(b64(swapped)); err != nil {
		t.Fatalf("the certificate carried was read: %v", err)
	}

	weak := a
	weak.method = "http://www.w3.org/2000/09/xmldsig#rsa-sha1"
	wantSAMLRefusal(t, p, s.response(t, weak), application.SAMLSignatureRefused)
	if _, err := p.VerifyResponse(b64(s.response(t, weak))); !strings.Contains(err.Error(), "not accepted") {
		t.Fatalf("SHA-1 is not refused by our list: %v", err)
	}
	good := s.response(t, a)
	// Signed for real, each in one way that is not accepted: the signature alone would pass.
	usual := signingForm{uri: "#_a1", digest: samlDigestMethods[0], canon: c14nExclusive, transforms: []string{transformEnveloped, c14nExclusive}}
	if _, err := p.VerifyResponse(b64(a.wrap(s.signAs(t, a.assertion(), usual)))); err != nil {
		t.Fatalf("the usual form, signed by hand: %v", err)
	}
	for name, change := range map[string]func(*signingForm){
		"the whole document as the reference": func(f *signingForm) { f.uri = "" },
		"a SHA-1 signature":                   func(f *signingForm) { f.method = "http://www.w3.org/2000/09/xmldsig#rsa-sha1" },
		"a SHA-1 digest":                      func(f *signingForm) { f.digest = "http://www.w3.org/2000/09/xmldsig#sha1" },
		"another canonicalization":            func(f *signingForm) { f.canon = c14nExclusive + "WithComments" },
		"a transform that keeps the comments": func(f *signingForm) { f.transforms[1] = c14nExclusive + "WithComments" },
		"a transform more":                    func(f *signingForm) { f.transforms = append(f.transforms, c14nExclusive) },
		"no transform that removes itself":    func(f *signingForm) { f.transforms = []string{c14nExclusive} },
	} {
		f := usual
		f.transforms = slices.Clone(usual.transforms)
		change(&f)
		_, err := p.VerifyResponse(b64(a.wrap(s.signAs(t, a.assertion(), f))))
		var r *application.SAMLRefusal
		if !errors.As(err, &r) || r.Reason != application.SAMLSignatureRefused || strings.Contains(r.Detail, "verifies") {
			t.Errorf("%s: not refused for its form: %v", name, err)
		}
	}
	for from, to := range map[string]string{
		`Algorithm="http://www.w3.org/2001/04/xmlenc#sha256"`:    `Algorithm="http://www.w3.org/2000/09/xmldsig#sha1"`,
		`<ds:Transform Algorithm="` + c14nExclusive + `"/>`:      `<ds:Transform Algorithm="` + c14nExclusive + `WithComments"/>`,
		`<ds:CanonicalizationMethod Algorithm="` + c14nExclusive: `<ds:CanonicalizationMethod Algorithm="` + c14nExclusive + `WithComments`,
	} {
		if !strings.Contains(good, from) {
			t.Fatalf("the test looks for %s", from)
		}
		wantSAMLRefusal(t, p, strings.Replace(good, from, to, 1), application.SAMLSignatureRefused)
	}

	old := newSigner(t, s.key, samlNow.Add(-48*time.Hour), samlNow.Add(-time.Hour))
	wantSAMLRefusal(t, testProvider(old.cert), good, application.SAMLCertificateExpired)
	future := newSigner(t, s.key, samlNow.Add(time.Hour), samlNow.Add(48*time.Hour))
	wantSAMLRefusal(t, testProvider(future.cert), good, application.SAMLCertificateExpired)
}

func TestSAML_ASignedAnswerThatIsNotForUsNowIsRefused(t *testing.T) {
	s := rsaSigner(t)
	p := testProvider(s.cert)
	for name, c := range map[string]struct {
		change func(*answer)
		reason string
	}{
		"another provider's":      {func(a *answer) { a.issuer = "https://other.example" }, application.SAMLAssertionRefused},
		"for another application": {func(a *answer) { a.audience = "https://wiki.example" }, application.SAMLAssertionRefused},
		"for an empty audience":   {func(a *answer) { a.audience = "" }, application.SAMLAssertionRefused},
		"for anyone":              {func(a *answer) { a.noAudience = true }, application.SAMLAssertionRefused},
		"a second audience, not ours": {func(a *answer) {
			a.conditions = `<saml:AudienceRestriction><saml:Audience>x</saml:Audience></saml:AudienceRestriction>`
		}, application.SAMLAssertionRefused},
		"a condition nobody here understands":    {func(a *answer) { a.conditions = `<saml:Condition/>` }, application.SAMLAssertionRefused},
		"for another recipient":                  {func(a *answer) { a.recipient = "https://wiki.example/acs" }, application.SAMLAssertionRefused},
		"sent to another address":                {func(a *answer) { a.destination = "https://wiki.example/acs" }, application.SAMLAssertionRefused},
		"sent to no address":                     {func(a *answer) { a.destination = "" }, application.SAMLAssertionRefused},
		"to no request (begun at the provider)":  {func(a *answer) { a.inResponseTo, a.responseTo = "", "" }, application.SAMLAssertionRefused},
		"to another request than the response's": {func(a *answer) { a.responseTo = "_request-2" }, application.SAMLAssertionRefused},
		"expired":                                {func(a *answer) { a.until = samlNow.Add(-time.Minute) }, application.SAMLAssertionRefused},
		"not yet valid":                          {func(a *answer) { a.from = samlNow.Add(2 * time.Minute) }, application.SAMLAssertionRefused},
		"confirmed too late":                     {func(a *answer) { a.confirmUntil = samlNow.Add(-time.Minute) }, application.SAMLAssertionRefused},
		"issued long ago":                        {func(a *answer) { a.issued = samlNow.Add(-12 * time.Minute) }, application.SAMLAssertionRefused},
		"issued tomorrow":                        {func(a *answer) { a.issued = samlNow.Add(24 * time.Hour) }, application.SAMLAssertionRefused},
		"nobody authenticated":                   {func(a *answer) { a.authn = "" }, application.SAMLAssertionRefused},
		"the provider's session is over":         {func(a *answer) { a.authn = `<saml:AuthnStatement SessionNotOnOrAfter="2026-12-30T11:00:00Z"/>` }, application.SAMLAssertionRefused},
		"a failure at the provider":              {func(a *answer) { a.status = "urn:oasis:names:tc:SAML:2.0:status:Responder" }, application.SAMLProviderRefused},
		"a transient identifier":                 {func(a *answer) { a.format = "urn:oasis:names:tc:SAML:2.0:nameid-format:transient" }, application.SAMLAssertionRefused},
		"an e-mail address as the identifier":    {func(a *answer) { a.format = "urn:oasis:names:tc:SAML:1.1:nameid-format:emailAddress" }, application.SAMLAssertionRefused},
		"no identifier":                          {func(a *answer) { a.subject = "" }, application.SAMLAssertionRefused},
		"an identifier too long":                 {func(a *answer) { a.subject = strings.Repeat("a", 256) }, application.SAMLAssertionRefused},
		"an identifier on two lines":             {func(a *answer) { a.subject = "a\nb" }, application.SAMLAssertionRefused},
		"a link in place of the groups (Entra ID)": {func(a *answer) {
			a.attributes += `<saml:Attribute Name="` + entraGroupsLink + `"><saml:AttributeValue>x</saml:AttributeValue></saml:Attribute>`
		}, application.SAMLAssertionRefused},
		"an attribute without a name": {func(a *answer) { a.attributes += `<saml:Attribute/>` }, application.SAMLAssertionRefused},
	} {
		t.Run(name, func(t *testing.T) {
			a := goodAnswer()
			c.change(&a)
			wantSAMLRefusal(t, p, s.response(t, a), c.reason)
		})
	}
	// A minute aside is the clocks', on each side.
	a := goodAnswer()
	a.from, a.until, a.confirmUntil, a.issued = samlNow.Add(50*time.Second), samlNow.Add(-50*time.Second), samlNow.Add(-50*time.Second), samlNow.Add(50*time.Second)
	if _, err := p.VerifyResponse(b64(s.response(t, a))); err != nil {
		t.Fatalf("50 s of clock difference: %v", err)
	}
}

// FuzzSAMLResponse: whatever comes, no panic, and nobody signs in as anyone but whom the key signed for.
func FuzzSAMLResponse(f *testing.F) {
	// One key for every process of the fuzzer, or the seeds of one are forgeries for the others.
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), []byte("a key for the fuzzer, 32 bytes.."))
	if err != nil {
		f.Fatal(err)
	}
	s := newSigner(f, key, samlNow.Add(-time.Hour), samlNow.Add(time.Hour))
	p := testProvider(s.cert)
	good := s.response(f, goodAnswer())
	f.Add([]byte(good))
	f.Add([]byte(s.sign(f, good, "")))
	f.Add([]byte(strings.Replace(good, attacker, attacker[:4]+"<!---->"+attacker[4:], 1)))
	f.Add([]byte(`<!DOCTYPE a><a/>`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		id, err := p.VerifyResponse(base64.StdEncoding.EncodeToString(raw))
		if err == nil && (id.Subject != attacker || !slices.Equal(id.Groups, []string{"dbas", "staff"}) || id.InResponseTo != testReq) {
			t.Fatalf("signed for %s, read %+v", attacker, id)
		}
		var r *application.SAMLRefusal
		if err != nil && !errors.As(err, &r) {
			t.Fatalf("an error that is not a refusal: %v", err)
		}
	})
}
