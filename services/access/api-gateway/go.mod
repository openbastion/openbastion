module github.com/openbastion/openbastion/services/access/api-gateway

go 1.26.0

// Transport mTLS interne (ADR-0010). Un replace local explicite, comme pour
// pkg/proxycore : il lève l'ambiguïté du mode workspace quand le module a aussi
// des dépendances externes.
require github.com/openbastion/openbastion/pkg/mtls v0.0.0

require (
	github.com/coder/websocket v1.8.14
	github.com/lib/pq v1.12.3
	github.com/openbastion/openbastion/pkg/dbpool v0.0.0
	github.com/openbastion/openbastion/pkg/migrate v0.0.0
	github.com/openbastion/openbastion/proto v0.0.0
	github.com/redis/go-redis/v9 v9.24.1
	google.golang.org/grpc v1.83.2
	google.golang.org/protobuf v1.36.11
)

require (
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/spf13/cobra v1.10.2 // indirect
	github.com/spf13/pflag v1.0.9 // indirect
	go.uber.org/atomic v1.12.0 // indirect
	golang.org/x/net v0.64.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20260526163538-3dc84a4a5aaa // indirect
)

replace github.com/openbastion/openbastion/pkg/mtls => ../../../pkg/mtls

require (
	// The version stamped at build (ADR-0063). A local replace, as for pkg/mtls.
	github.com/openbastion/openbastion/pkg/buildinfo v0.0.0
	github.com/openbastion/openbastion/pkg/screenstream v0.0.0
)

replace github.com/openbastion/openbastion/pkg/buildinfo => ../../../pkg/buildinfo

replace github.com/openbastion/openbastion/proto => ../../../proto

replace github.com/openbastion/openbastion/pkg/screenstream => ../../../pkg/screenstream

require (
	// Racine Cobra et commande version communes (ADR-0072).
	github.com/openbastion/openbastion/pkg/command v0.0.0
	github.com/openbastion/openbastion/pkg/sftpstream v0.0.0
	github.com/openbastion/openbastion/pkg/sshtunnel v0.0.0
	github.com/openbastion/openbastion/pkg/terminalstream v0.0.0
)

replace github.com/openbastion/openbastion/pkg/command => ../../../pkg/command

replace github.com/openbastion/openbastion/pkg/terminalstream => ../../../pkg/terminalstream

replace github.com/openbastion/openbastion/pkg/sftpstream => ../../../pkg/sftpstream

replace github.com/openbastion/openbastion/pkg/dbpool => ../../../pkg/dbpool

replace github.com/openbastion/openbastion/pkg/migrate => ../../../pkg/migrate

replace github.com/openbastion/openbastion/pkg/sshtunnel => ../../../pkg/sshtunnel

// The command policy of an account (ADR-0228). A local replace, as for pkg/mtls.
require github.com/openbastion/openbastion/pkg/cmdpolicy v0.0.0

replace github.com/openbastion/openbastion/pkg/cmdpolicy => ../../../pkg/cmdpolicy

require (
	github.com/openbastion/openbastion/pkg/accesscontext v0.0.0
	github.com/openbastion/openbastion/pkg/workbench v0.0.0
)

replace github.com/openbastion/openbastion/pkg/accesscontext => ../../../pkg/accesscontext

replace github.com/openbastion/openbastion/pkg/workbench => ../../../pkg/workbench
