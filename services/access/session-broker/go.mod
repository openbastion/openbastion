module github.com/openbastion/openbastion/services/access/session-broker

go 1.26.0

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

// Budget des refus écrits dans l'audit (ADR-0020, ADR-0024), partagé avec le
// Command Recorder ; bibliothèque standard seulement.
require github.com/openbastion/openbastion/pkg/refusalbudget v0.0.0

replace github.com/openbastion/openbastion/pkg/refusalbudget => ../../../pkg/refusalbudget

// Migrations de schéma versionnées (ADR-0030). Un replace local explicite, comme
// pour pkg/mtls.
require github.com/openbastion/openbastion/pkg/migrate v0.0.0

replace github.com/openbastion/openbastion/pkg/migrate => ../../../pkg/migrate

// Webhook signé sortant (ADR-0012, ADR-0013, ADR-0045). Un replace local explicite,
// comme pour pkg/refusalbudget.
require github.com/openbastion/openbastion/pkg/webhook v0.0.0

replace github.com/openbastion/openbastion/pkg/webhook => ../../../pkg/webhook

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

replace github.com/openbastion/openbastion/pkg/dbpool => ../../../pkg/dbpool

replace github.com/openbastion/openbastion/pkg/sshtunnel => ../../../pkg/sshtunnel

// The command policy of an account (ADR-0228). A local replace, as for pkg/mtls.
require github.com/openbastion/openbastion/pkg/cmdpolicy v0.0.0

replace github.com/openbastion/openbastion/pkg/cmdpolicy => ../../../pkg/cmdpolicy

require github.com/openbastion/openbastion/pkg/accesscontext v0.0.0

replace github.com/openbastion/openbastion/pkg/accesscontext => ../../../pkg/accesscontext
