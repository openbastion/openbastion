module github.com/openbastion/openbastion/services/access/authorization

go 1.22

require github.com/lib/pq v1.12.3

require (
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/spf13/cobra v1.10.2 // indirect
	github.com/spf13/pflag v1.0.9 // indirect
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

require github.com/openbastion/openbastion/pkg/accesscontext v0.0.0

replace github.com/openbastion/openbastion/pkg/accesscontext => ../../../pkg/accesscontext
