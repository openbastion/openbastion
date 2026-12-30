module github.com/openbastion/openbastion/pkg/pgclient

go 1.26.0

require (
	github.com/openbastion/openbastion/pkg/tlspin v0.0.0
	github.com/openbastion/openbastion/pkg/workbench v0.0.0
)

replace github.com/openbastion/openbastion/pkg/tlspin => ../tlspin

replace github.com/openbastion/openbastion/pkg/workbench => ../workbench
