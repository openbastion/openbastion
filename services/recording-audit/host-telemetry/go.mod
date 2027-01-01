module github.com/openbastion/openbastion/services/recording-audit/host-telemetry

go 1.26.0

require (
	github.com/lib/pq v1.12.3
	github.com/openbastion/openbastion/pkg/agentlink v0.0.0
	github.com/openbastion/openbastion/pkg/buildinfo v0.0.0
	github.com/openbastion/openbastion/pkg/command v0.0.0
	github.com/openbastion/openbastion/pkg/dbpool v0.0.0
	github.com/openbastion/openbastion/pkg/migrate v0.0.0
	github.com/openbastion/openbastion/pkg/mtls v0.0.0
	github.com/openbastion/openbastion/pkg/processsecurity v0.0.0
)

require (
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/openbastion/openbastion/pkg/targetdial v0.0.0 // indirect
	github.com/spf13/cobra v1.10.2 // indirect
	github.com/spf13/pflag v1.0.9 // indirect
)

replace github.com/openbastion/openbastion/pkg/agentlink => ../../../pkg/agentlink

replace github.com/openbastion/openbastion/pkg/buildinfo => ../../../pkg/buildinfo

replace github.com/openbastion/openbastion/pkg/command => ../../../pkg/command

replace github.com/openbastion/openbastion/pkg/dbpool => ../../../pkg/dbpool

replace github.com/openbastion/openbastion/pkg/migrate => ../../../pkg/migrate

replace github.com/openbastion/openbastion/pkg/mtls => ../../../pkg/mtls

replace github.com/openbastion/openbastion/pkg/processsecurity => ../../../pkg/processsecurity

replace github.com/openbastion/openbastion/pkg/targetdial => ../../../pkg/targetdial
