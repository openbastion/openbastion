module github.com/openbastion/openbastion/services/vault/password-vault

go 1.26.0

require (
	github.com/lib/pq v1.12.3
	github.com/openbastion/openbastion/pkg/processsecurity v0.0.0-20261123171932-2a177f4763d3
	github.com/openbastion/openbastion/pkg/securemem v0.0.0-20261123171932-2a177f4763d3
	github.com/openbastion/openbastion/pkg/tlspin v0.0.0
)

require (
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/spf13/cobra v1.10.2 // indirect
	github.com/spf13/pflag v1.0.9 // indirect
	golang.org/x/sys v0.51.0 // indirect
	mvdan.cc/sh/v3 v3.15.0 // indirect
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

// Rotation sur la cible (ADR-0037) : le Vault se connecte en SSH avec le compte de
// réconciliation. Même version et même miroir que le proxy SSH (NOTES_SANDBOX.md).
require golang.org/x/crypto v0.62.0

// Reconnaître une cible : clé épinglée ou autorité de certificats (ADR-0039, ADR-0048).
// Un replace local explicite, comme pour pkg/mtls.
require github.com/openbastion/openbastion/pkg/hostkey v0.0.0

replace github.com/openbastion/openbastion/pkg/hostkey => ../../../pkg/hostkey

require github.com/openbastion/openbastion/pkg/kubetarget v0.0.0

replace github.com/openbastion/openbastion/pkg/kubetarget => ../../../pkg/kubetarget

// Clés gardées par Transit (ADR-0049). Un replace local explicite, comme pour pkg/mtls.
require github.com/openbastion/openbastion/pkg/transit v0.0.0

replace github.com/openbastion/openbastion/pkg/transit => ../../../pkg/transit

// The version stamped at build (ADR-0063). A local replace, as for pkg/mtls.
require github.com/openbastion/openbastion/pkg/buildinfo v0.0.0

replace github.com/openbastion/openbastion/pkg/buildinfo => ../../../pkg/buildinfo

require (
	// Racine Cobra et commande version communes (ADR-0072).
	github.com/openbastion/openbastion/pkg/command v0.0.0
	github.com/openbastion/openbastion/pkg/dbpool v0.0.0
	github.com/openbastion/openbastion/pkg/sshtunnel v0.0.0
)

replace github.com/openbastion/openbastion/pkg/command => ../../../pkg/command

replace github.com/openbastion/openbastion/pkg/tlspin => ../../../pkg/tlspin

replace github.com/openbastion/openbastion/pkg/dbpool => ../../../pkg/dbpool

replace github.com/openbastion/openbastion/pkg/sshtunnel => ../../../pkg/sshtunnel

// The one way to connect to a target (ADR-0222). A local replace, as for pkg/mtls.
require github.com/openbastion/openbastion/pkg/targetdial v0.0.0

replace github.com/openbastion/openbastion/pkg/targetdial => ../../../pkg/targetdial

// Les changements d'accès signalés au Session Broker (ADR-0223). Un replace local, comme pour pkg/mtls.
require github.com/openbastion/openbastion/pkg/accesschange v0.0.0

replace github.com/openbastion/openbastion/pkg/accesschange => ../../../pkg/accesschange

// The command policy of an account (ADR-0228). A local replace, as for pkg/mtls.
require github.com/openbastion/openbastion/pkg/cmdpolicy v0.0.0

replace github.com/openbastion/openbastion/pkg/cmdpolicy => ../../../pkg/cmdpolicy

require github.com/openbastion/openbastion/pkg/accesscontext v0.0.0

replace github.com/openbastion/openbastion/pkg/accesscontext => ../../../pkg/accesscontext

// Le client PostgreSQL des cibles, partagé avec le Database Proxy (ADR-0240).
require github.com/openbastion/openbastion/pkg/pgclient v0.0.0

replace github.com/openbastion/openbastion/pkg/pgclient => ../../../pkg/pgclient

// A real PostgreSQL for the tests of that client.
require github.com/openbastion/openbastion/pkg/workbench v0.0.0

replace github.com/openbastion/openbastion/pkg/workbench => ../../../pkg/workbench

// The names of the sites (ADR-0250).
require github.com/openbastion/openbastion/pkg/agentlink v0.0.0

replace github.com/openbastion/openbastion/pkg/agentlink => ../../../pkg/agentlink
