module github.com/openbastion/openbastion/services/access/authentication

go 1.26.0

require (
	github.com/beevik/etree v1.8.1
	github.com/go-ldap/ldap/v3 v3.4.15
	github.com/go-webauthn/webauthn v0.18.2
	github.com/golang-jwt/jwt/v5 v5.4.0
	github.com/lib/pq v1.12.3
	github.com/russellhaering/goxmldsig v1.6.2 // XML signatures, for SAML (ADR-0243)
	golang.org/x/crypto v0.62.0
	golang.org/x/text v0.45.0
)

require (
	github.com/Azure/go-ntlmssp v0.1.1 // indirect
	github.com/fxamacker/cbor/v2 v2.9.4 // indirect
	github.com/go-asn1-ber/asn1-ber v1.5.8 // indirect
	github.com/go-viper/mapstructure/v2 v2.5.0 // indirect
	github.com/go-webauthn/x v0.3.1 // indirect
	github.com/google/go-tpm v0.9.8 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/jonboulle/clockwork v0.5.0 // indirect
	github.com/philhofer/fwd v1.2.0 // indirect
	github.com/spf13/cobra v1.10.2 // indirect
	github.com/spf13/pflag v1.0.9 // indirect
	github.com/tinylib/msgp v1.6.4 // indirect
	github.com/x448/float16 v0.8.4 // indirect
	golang.org/x/sys v0.51.0 // indirect
)

// Transport mTLS interne (ADR-0010). Un replace local explicite, comme pour
// pkg/proxycore : il lève l'ambiguïté du mode workspace quand le module a aussi
// des dépendances externes.
require github.com/openbastion/openbastion/pkg/mtls v0.0.0

replace github.com/openbastion/openbastion/pkg/mtls => ../../../pkg/mtls

// Migrations de schéma versionnées (ADR-0030). Un replace local explicite, comme
// pour pkg/mtls.
require github.com/openbastion/openbastion/pkg/migrate v0.0.0

replace github.com/openbastion/openbastion/pkg/migrate => ../../../pkg/migrate

// The version stamped at build (ADR-0063). A local replace, as for pkg/mtls.
require github.com/openbastion/openbastion/pkg/buildinfo v0.0.0

replace github.com/openbastion/openbastion/pkg/buildinfo => ../../../pkg/buildinfo

// The budget of the refusals written to the audit (ADR-0064), shared with the Broker and the
// Recorder (ADR-0020, ADR-0024). A local replace, as for pkg/mtls.
require github.com/openbastion/openbastion/pkg/refusalbudget v0.0.0

replace github.com/openbastion/openbastion/pkg/refusalbudget => ../../../pkg/refusalbudget

require (
	// Racine Cobra et commande version communes (ADR-0072).
	github.com/openbastion/openbastion/pkg/command v0.0.0
	github.com/openbastion/openbastion/pkg/dbpool v0.0.0
)

replace github.com/openbastion/openbastion/pkg/command => ../../../pkg/command

replace github.com/openbastion/openbastion/pkg/dbpool => ../../../pkg/dbpool

// Les changements d'accès signalés au Session Broker (ADR-0223). Un replace local, comme pour pkg/mtls.
require github.com/openbastion/openbastion/pkg/accesschange v0.0.0

replace github.com/openbastion/openbastion/pkg/accesschange => ../../../pkg/accesschange
