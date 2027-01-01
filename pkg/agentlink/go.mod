module github.com/openbastion/openbastion/pkg/agentlink

go 1.26.0

require (
	github.com/openbastion/openbastion/pkg/mtls v0.0.0
	github.com/openbastion/openbastion/pkg/targetdial v0.0.0
)

replace (
	github.com/openbastion/openbastion/pkg/mtls => ../mtls
	github.com/openbastion/openbastion/pkg/targetdial => ../targetdial
)
