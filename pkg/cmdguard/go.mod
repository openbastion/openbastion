module github.com/openbastion/openbastion/pkg/cmdguard

go 1.26.0

require (
	github.com/openbastion/openbastion/pkg/cmdpolicy v0.0.0
	github.com/openbastion/openbastion/pkg/proxycore v0.0.0
)

require (
	github.com/openbastion/openbastion/pkg/screenstream v0.0.0 // indirect
	github.com/openbastion/openbastion/pkg/securemem v0.0.0-20261123171932-2a177f4763d3 // indirect
	golang.org/x/crypto v0.62.0 // indirect
	mvdan.cc/sh/v3 v3.15.0 // indirect
)

replace github.com/openbastion/openbastion/pkg/cmdpolicy => ../cmdpolicy

replace github.com/openbastion/openbastion/pkg/proxycore => ../proxycore

replace github.com/openbastion/openbastion/pkg/screenstream => ../screenstream

replace github.com/openbastion/openbastion/pkg/securemem => ../securemem
