module github.com/openbastion/openbastion/services/proxy/database-proxy

go 1.26.0

require (
	github.com/openbastion/openbastion/pkg/mtls v0.0.0
	github.com/openbastion/openbastion/pkg/proxycore v0.0.0
	go.mongodb.org/mongo-driver/v2 v2.11.0
	golang.org/x/text v0.45.0
)

require (
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/spf13/cobra v1.10.2 // indirect
	github.com/spf13/pflag v1.0.9 // indirect
)

require (
	github.com/coder/websocket v1.8.17
	github.com/openbastion/openbastion/pkg/buildinfo v0.0.0
	github.com/openbastion/openbastion/pkg/command v0.0.0
	github.com/openbastion/openbastion/pkg/pgclient v0.0.0
	github.com/openbastion/openbastion/pkg/processsecurity v0.0.0-20261123171932-2a177f4763d3
	github.com/openbastion/openbastion/pkg/screenstream v0.0.0 // indirect
	github.com/openbastion/openbastion/pkg/securemem v0.0.0-20261123171932-2a177f4763d3
	github.com/openbastion/openbastion/pkg/targetdial v0.0.0
	github.com/openbastion/openbastion/pkg/tlspin v0.0.0
	github.com/openbastion/openbastion/pkg/workbench v0.0.0
	golang.org/x/crypto v0.62.0 // indirect
)

replace github.com/openbastion/openbastion/pkg/mtls => ../../../pkg/mtls

replace github.com/openbastion/openbastion/pkg/proxycore => ../../../pkg/proxycore

replace github.com/openbastion/openbastion/pkg/screenstream => ../../../pkg/screenstream

replace github.com/openbastion/openbastion/pkg/securemem => ../../../pkg/securemem

replace github.com/openbastion/openbastion/pkg/targetdial => ../../../pkg/targetdial

replace github.com/openbastion/openbastion/pkg/tlspin => ../../../pkg/tlspin

replace github.com/openbastion/openbastion/pkg/workbench => ../../../pkg/workbench

replace github.com/openbastion/openbastion/pkg/buildinfo => ../../../pkg/buildinfo

replace github.com/openbastion/openbastion/pkg/pgclient => ../../../pkg/pgclient

replace github.com/openbastion/openbastion/pkg/command => ../../../pkg/command

// The targets of remote sites, through their agents (ADR-0250).
require github.com/openbastion/openbastion/pkg/agentlink v0.0.0

replace github.com/openbastion/openbastion/pkg/agentlink => ../../../pkg/agentlink
