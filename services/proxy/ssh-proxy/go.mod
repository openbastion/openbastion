module github.com/openbastion/openbastion/services/proxy/ssh-proxy

go 1.26.0

require (
	github.com/coder/websocket v1.8.17
	github.com/openbastion/openbastion/pkg/processsecurity v0.0.0-20261123171932-2a177f4763d3
	github.com/openbastion/openbastion/pkg/proxycore v0.0.0
	github.com/openbastion/openbastion/pkg/securemem v0.0.0-20261123171932-2a177f4763d3
	golang.org/x/crypto v0.62.0
)

require (
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/spf13/cobra v1.10.2 // indirect
	github.com/spf13/pflag v1.0.9 // indirect
	golang.org/x/sys v0.51.0 // indirect
	mvdan.cc/sh/v3 v3.15.0 // indirect
)

// Un replace local explicite vers pkg/proxycore : il lève l'ambiguïté du mode
// workspace pour un module qui a aussi des dépendances externes (observé quand
// x/crypto passait par un miroir ; gardé, il ne coûte rien).
replace github.com/openbastion/openbastion/pkg/proxycore => ../../../pkg/proxycore

// Transport mTLS interne (ADR-0010). Un replace local explicite, comme pour
// pkg/proxycore : il lève l'ambiguïté du mode workspace quand le module a aussi
// des dépendances externes.
require github.com/openbastion/openbastion/pkg/mtls v0.0.0

replace github.com/openbastion/openbastion/pkg/mtls => ../../../pkg/mtls

// Reconnaître une cible : clé épinglée ou autorité de certificats (ADR-0039, ADR-0048).
// Un replace local explicite, comme pour pkg/mtls.
require github.com/openbastion/openbastion/pkg/hostkey v0.0.0

replace github.com/openbastion/openbastion/pkg/hostkey => ../../../pkg/hostkey

// The version stamped at build (ADR-0063). A local replace, as for pkg/mtls.
require github.com/openbastion/openbastion/pkg/buildinfo v0.0.0

replace github.com/openbastion/openbastion/pkg/buildinfo => ../../../pkg/buildinfo

// Racine Cobra et commande version communes (ADR-0072).
require github.com/openbastion/openbastion/pkg/command v0.0.0

replace github.com/openbastion/openbastion/pkg/command => ../../../pkg/command

// Écran VNC/RDP du proxy commun (ADR-0071), requis par pkg/proxycore.
require github.com/openbastion/openbastion/pkg/screenstream v0.0.0 // indirect

replace github.com/openbastion/openbastion/pkg/screenstream => ../../../pkg/screenstream

// Shared bounded terminal WebSocket wire contract (ADR-0201).
require (
	github.com/openbastion/openbastion/pkg/sftpstream v0.0.0
	github.com/openbastion/openbastion/pkg/sshtunnel v0.0.0
	github.com/openbastion/openbastion/pkg/terminalstream v0.0.0
)

replace github.com/openbastion/openbastion/pkg/terminalstream => ../../../pkg/terminalstream

replace github.com/openbastion/openbastion/pkg/sftpstream => ../../../pkg/sftpstream

replace github.com/openbastion/openbastion/pkg/sshtunnel => ../../../pkg/sshtunnel

// The one way to connect to a target (ADR-0222). A local replace, as for pkg/mtls.
require github.com/openbastion/openbastion/pkg/targetdial v0.0.0

replace github.com/openbastion/openbastion/pkg/targetdial => ../../../pkg/targetdial

// The command policy of an account and its judge (ADR-0228).
require github.com/openbastion/openbastion/pkg/cmdpolicy v0.0.0

replace github.com/openbastion/openbastion/pkg/cmdpolicy => ../../../pkg/cmdpolicy

// What applies it to what is typed, shared with the Kubernetes Proxy (ADR-0238 (c)).
require github.com/openbastion/openbastion/pkg/cmdguard v0.0.0

replace github.com/openbastion/openbastion/pkg/cmdguard => ../../../pkg/cmdguard

// The targets of remote sites, through their agents (ADR-0250).
require github.com/openbastion/openbastion/pkg/agentlink v0.0.0

replace github.com/openbastion/openbastion/pkg/agentlink => ../../../pkg/agentlink
