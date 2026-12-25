module github.com/openbastion/openbastion/pkg/commandjudge

go 1.26.0

require (
	github.com/openbastion/openbastion/pkg/commandpolicy v0.0.0
	mvdan.cc/sh/v3 v3.15.0
)

// La politique jugée ici (ADR-0228). Un replace local explicite, comme pour pkg/mtls dans les services.
replace github.com/openbastion/openbastion/pkg/commandpolicy => ../commandpolicy
