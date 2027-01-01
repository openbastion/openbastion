// Command rdp-vnc-proxy runs the Go-native graphical proxy: VNC, and RDP unless RDP_ENABLED=false
// (ADR-0071, ADR-0088).
package main

import (
	"context"
	"crypto/x509"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/buildinfo"
	"github.com/openbastion/openbastion/pkg/command"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/processsecurity"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/rdp"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/services/proxy/rdp-vnc-proxy/internal/engine"
	"github.com/openbastion/openbastion/services/proxy/rdp-vnc-proxy/internal/infrastructure"
	"github.com/openbastion/openbastion/services/proxy/rdp-vnc-proxy/internal/interfaces"
)

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func runService() {
	if err := processsecurity.HardenSecretProcess(); err != nil {
		log.Fatalf("rdp-vnc-proxy: secret-process hardening: %v", err)
	}
	log.Printf("rdp-vnc-proxy %s", buildinfo.String())
	rt, err := mtls.Setup(mtls.RDPVNCProxy)
	if err != nil {
		log.Fatal(err)
	}
	listen, err := rt.ListenFromEnv("8090")
	if err != nil {
		log.Fatal(err)
	}
	vaultURL := env("VAULT_URL", rt.DefaultAddress(mtls.PasswordVault, "127.0.0.1:8081"))
	auditURL := env("AUDIT_URL", rt.DefaultAddress(mtls.AuditService, "127.0.0.1:8082"))
	sessionBrokerURL := env("SESSION_BROKER_URL", rt.DefaultAddress(mtls.SessionBroker, "127.0.0.1:8084"))
	recorderURL := env("VIDEO_RECORDER_GRPC_URL", rt.DefaultGRPCAddress(mtls.VideoRecorder, "127.0.0.1:8089"))
	// Where the Gateway attaches a screen: on the same machine, where this proxy listens.
	endpoint := env("RDP_VNC_PROXY_PUBLIC_ENDPOINT", listen.Endpoint())
	if _, err := mtls.EndpointAddress(endpoint); err != nil {
		log.Fatalf("rdp-vnc-proxy: RDP_VNC_PROXY_PUBLIC_ENDPOINT must be host:port or unix:///path, not a URL: %v", err)
	}
	upstream := func(address, service string) mtls.Upstream {
		u, e := rt.Upstream(service, address)
		if e != nil {
			log.Fatalf("rdp-vnc-proxy: %v", e)
		}
		return u
	}
	passwordVault, auditService, broker := upstream(vaultURL, mtls.PasswordVault), upstream(auditURL, mtls.AuditService), upstream(sessionBrokerURL, mtls.SessionBroker)
	vault := &infrastructure.VaultCredentialHTTPClient{BaseURL: passwordVault.BaseURL, Client: passwordVault.Client}
	audit := &infrastructure.AuditHTTPClient{BaseURL: auditService.BaseURL, Client: auditService.Client}
	shadowEndReporter := &infrastructure.ShadowEndHTTPClient{BaseURL: broker.BaseURL, Client: broker.Client}
	takeoverEndReporter := &infrastructure.TakeoverEndHTTPClient{BaseURL: broker.BaseURL, Client: broker.Client}
	recorder, err := infrastructure.NewVideoRecorderClient(rt, recorderURL)
	if err != nil {
		log.Fatal(err)
	}
	recorder.WithInputAudit(audit)
	rootsFile := os.Getenv("TARGET_TLS_ROOTS_FILE")
	if rootsFile == "" {
		log.Fatal("rdp-vnc-proxy: TARGET_TLS_ROOTS_FILE must name explicit PEM roots for VNC and RDP target verification")
	}
	pem, err := os.ReadFile(rootsFile)
	if err != nil {
		log.Fatalf("rdp-vnc-proxy: reading TARGET_TLS_ROOTS_FILE: %v", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		log.Fatal("rdp-vnc-proxy: TARGET_TLS_ROOTS_FILE contains no usable PEM certificates")
	}
	fetcher := proxycore.NewCredentialFetcher(vault, mtls.RDPVNCProxy)
	listener := proxycore.NewListener(fetcher, proxycore.NewTerminator(audit))
	secretInputs := infrastructure.NewSecretInputRegistry()
	// The auditor of an operator's paste (ADR-0133): the same as a Vault secret's.
	secretInputs.Auditor = audit
	listener.ScreenSecretInputs = secretInputs
	listener.ScreenInput = proxycore.ScreenInputLimits{
		RatePerSecond: boundedIntEnv("SCREEN_INPUT_RATE_PER_SECOND", proxycore.DefaultScreenInputRate, 1, 10000),
		Burst:         boundedIntEnv("SCREEN_INPUT_BURST", proxycore.DefaultScreenInputBurst, 1, 100000),
	}
	// The pointer drawn into the frames, shown and recorded alike (ADR-0091): on unless said
	// "false"; anything but "true" or "false" stops the service.
	drawPointer := true
	switch v := os.Getenv("SCREEN_DRAW_POINTER"); v {
	case "", "true":
	case "false":
		drawPointer = false
	default:
		log.Fatalf("rdp-vnc-proxy: SCREEN_DRAW_POINTER must be true or false, got %q", v)
	}
	// Partial frames anchored on key frames (ADR-0092), RDP and VNC: on unless said "false"
	// (the owner's decision, once a real browser showed them); anything else stops the service.
	partialFrames := true
	switch v := os.Getenv("SCREEN_PARTIAL_FRAMES"); v {
	case "", "true":
	case "false":
		partialFrames = false
	default:
		log.Fatalf("rdp-vnc-proxy: SCREEN_PARTIAL_FRAMES must be true or false, got %q", v)
	}
	// The resize of the target's desktop to the operator's window (ADR-0095), RDP only: on unless
	// said "false" (the owner's decision, 13 November 2026, once five Windows targets followed it in
	// a real browser); anything but "true" or "false" stops the service.
	resize := true
	switch v := os.Getenv("SCREEN_RESIZE"); v {
	case "", "true":
	case "false":
		resize = false
	default:
		log.Fatalf("rdp-vnc-proxy: SCREEN_RESIZE must be true or false, got %q", v)
	}
	// The clipboard of an RDP session (ADR-0096): on unless said "false" (the owner's decision,
	// 13 November 2026, once five Windows targets were proven in a real browser). On, a session opens
	// it only in the directions its rights allow, refused by default, and every transfer is audited
	// (session.clipboard) and recorded before it is delivered. Anything else stops the service.
	clipboard, err := switchFromEnv("SCREEN_CLIPBOARD", os.Getenv("SCREEN_CLIPBOARD"), true)
	if err != nil {
		log.Fatalf("rdp-vnc-proxy: %v", err)
	}
	if clipboard {
		listener.Clipboard = audit
	}
	// The graphics pipeline of RDP (ADR-0101): on by default since the owner's decision of 20
	// November 2026, once proven in a real browser against the five Windows targets; "false" turns
	// it off for every session of this proxy; anything else stops the service.
	graphicsPipeline, err := switchFromEnv("SCREEN_RDPGFX", os.Getenv("SCREEN_RDPGFX"), screenRDPGFXDefault)
	if err != nil {
		log.Fatalf("rdp-vnc-proxy: %v", err)
	}
	// The addresses a target, or a KDC, may have (ADR-0222): a value it cannot read stops the proxy.
	targetPolicy, err := targetdial.PolicyFromEnv(os.Getenv)
	if err != nil {
		log.Fatalf("rdp-vnc-proxy: %v", err)
	}
	log.Printf("rdp-vnc-proxy: target addresses: exceptions %s (TARGET_ALLOWED_CIDRS), also refused %s (TARGET_DENIED_CIDRS), services of the cluster %s (TARGET_CLUSTER_SERVICES)", targetPolicy.Allowed(), targetPolicy.Denied(), targetPolicy.Services())
	// The timeouts are the codecs': two minutes is the most either may be set to.
	targets := &targetdial.Dialer{Policy: targetPolicy, Timeout: 2 * time.Minute}
	sites, err := agentlink.SitesFromEnv(rt, os.Getenv)
	if err != nil {
		log.Fatalf("rdp-vnc-proxy: %v — refusing to start", err)
	}
	log.Printf("rdp-vnc-proxy: the targets of remote sites are reached: %t (AGENT_CONTROL_URL)", sites != nil)
	vncCodec := &engine.VNCCodec{
		Dial:          targets.DialContext,
		Sites:         sites,
		TLSRoots:      roots,
		DialTimeout:   time.Duration(boundedIntEnv("VNC_CONNECT_TIMEOUT_SECONDS", 10, 1, 120)) * time.Second,
		FrameInterval: time.Duration(boundedIntEnv("SCREEN_FRAME_INTERVAL_MS", 50, 16, 250)) * time.Millisecond,
		DrawPointer:   drawPointer,
		PartialFrames: partialFrames,
	}
	origins := splitOrigins(os.Getenv("SCREEN_ALLOWED_ORIGINS"))
	shadowHub := infrastructure.NewShadowObserverHub()
	shadowPending := infrastructure.NewPendingShadowSessions()
	takeoverEnabled, err := switchFromEnv("RDPVNC_TAKEOVER_ENABLED", os.Getenv("RDPVNC_TAKEOVER_ENABLED"), false)
	if err != nil {
		log.Fatalf("rdp-vnc-proxy: %v", err)
	}
	var takeoverHub *infrastructure.TakeoverInputHub
	if takeoverEnabled {
		takeoverHub = infrastructure.NewTakeoverInputHub()
		log.Printf("rdp-vnc-proxy: ADR-0206 session takeover proxy channel ENABLED (RDPVNC_TAKEOVER_ENABLED=true)")
	} else {
		log.Printf("rdp-vnc-proxy: ADR-0206 session takeover DISABLED (RDPVNC_TAKEOVER_ENABLED=false)")
	}
	server := interfaces.NewHTTPServer(infrastructure.NewPendingScreenSessions(), listener, vncCodec, recorder, endpoint, origins).
		WithSecretInputs(secretInputs, fetcher, audit).
		WithShadowObservers(shadowPending, shadowHub).
		WithShadowEndReporter(shadowEndReporter).
		WithTakeoverHub(takeoverHub).
		WithTakeoverEndReporter(takeoverEndReporter).
		WithTakeoverRefusalAudit(audit).
		WithTargetAudit(audit).
		WithSites(sites != nil)
	// RDP (ADR-0088): on unless said "false" (the owner's decision, 13 November 2026); only "true"
	// and "false", anything else stops the service. Off, the RDP codec is not built and
	// establish-session refuses rdp.
	rdpState := "RDP disabled"
	rdpEnabled, err := switchFromEnv("RDP_ENABLED", os.Getenv("RDP_ENABLED"), true)
	if err != nil {
		log.Fatalf("rdp-vnc-proxy: %v", err)
	}
	if rdpEnabled {
		// The licenses Remote Desktop Session Hosts issue, kept for the process (ADR-0099, B).
		licenses, err := rdp.NewLicenseCache()
		if err != nil {
			log.Fatalf("rdp-vnc-proxy: the license cache: %v", err)
		}
		server.WithRDP(&engine.RDPCodec{
			TLSRoots:    roots,
			Dial:        targets.DialContext,
			Sites:       sites,
			Licenses:    licenses,
			DialTimeout: time.Duration(boundedIntEnv("RDP_CONNECT_TIMEOUT_SECONDS", 15, 1, 120)) * time.Second,
			// The cadence VNC has (ADR-0071 §8): at most one frame encoded and recorded a interval.
			FrameInterval:    vncCodec.FrameInterval,
			DrawPointer:      drawPointer,
			PartialFrames:    partialFrames,
			Resize:           resize,
			Clipboard:        clipboard,
			GraphicsPipeline: graphicsPipeline,
		})
		rdpState = "RDP enabled"
	}
	drain, err := proxycore.ParseDrain(os.Getenv(proxycore.DrainVariable))
	if err != nil {
		log.Fatalf("rdp-vnc-proxy: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go targetPolicy.Announce(ctx, audit.AuditTargetPolicy, func(format string, args ...any) { log.Printf("rdp-vnc-proxy: "+format, args...) })
	serveErr := make(chan error, 1)
	go func() { serveErr <- rt.ListenAndServe(listen, server.Routes(), interfaces.CallerRules()) }()
	log.Printf("rdp-vnc-proxy: control and screen WebSocket on %s; VNC enabled; %s (RDP_ENABLED, ADR-0088); pointer drawn %t (SCREEN_DRAW_POINTER, ADR-0091); partial frames %t (SCREEN_PARTIAL_FRAMES, ADR-0092); resize %t (SCREEN_RESIZE, ADR-0095); clipboard %t (SCREEN_CLIPBOARD, ADR-0096); graphics pipeline %t (SCREEN_RDPGFX, ADR-0101)", listen, rdpState, drawPointer, partialFrames, resize, clipboard, graphicsPipeline)
	log.Printf("rdp-vnc-proxy: Video Recorder %s; target roots loaded from configured PEM file", recorderURL)
	select {
	case <-ctx.Done():
		// The control API goes on: the Broker's terminations do not wait for the drain (ADR-0241 §17).
		listener.Live.DrainUntilSignalled(drain, func(format string, args ...any) { log.Printf("rdp-vnc-proxy: "+format, args...) })
		if left := listener.Live.CutRemaining(); left > 0 {
			log.Printf("rdp-vnc-proxy: %d session(s) had not ended when the proxy left", left)
		}
	case err := <-serveErr:
		if err != nil {
			log.Printf("rdp-vnc-proxy: server stopped: %v", err)
		}
	}
	if err := recorder.Close(); err != nil {
		log.Printf("rdp-vnc-proxy: closing recorder: %v", err)
	}
}

// boundedIntEnv reads a bounded integer: absent means the default, anything else out of bounds
// stops the service rather than running with a value nobody chose (settings/security.yaml).
func boundedIntEnv(name string, fallback, low, high int) int {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < low || n > high {
		log.Fatalf("rdp-vnc-proxy: %s must be between %d and %d, got %q", name, low, high, value)
	}
	return n
}

func splitOrigins(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		v := strings.TrimSpace(part)
		if v == "" {
			log.Fatal("rdp-vnc-proxy: SCREEN_ALLOWED_ORIGINS contains an empty origin")
		}
		out = append(out, v)
	}
	return out
}

// main dispatches version before entering the proxy lifecycle.
// screenRDPGFXDefault is SCREEN_RDPGFX when it is not set: on since 20 November 2026 (ADR-0101,
// increment 6), after the graphics pipeline was proven in a real browser against five Windows.
const screenRDPGFXDefault = true

func main() {
	root := command.NewServiceCommand("rdp-vnc-proxy", runService)
	// The healthcheck of the distroless image (deploy/docker-compose): the running service, asked
	// under its own identity.
	root.AddCommand(command.NewProbeCommand(func(ctx context.Context, port int, path string) error {
		return mtls.ProbeSelf(ctx, mtls.RDPVNCProxy, port, path)
	}))
	if err := root.Execute(); err != nil {
		log.Fatalf("rdp-vnc-proxy: %v", err)
	}
}

// switchFromEnv reads an on/off setting: empty is def, "true" and "false" are themselves, and
// anything else is an error that stops the service rather than guessing.
func switchFromEnv(name, value string, def bool) (bool, error) {
	switch value {
	case "":
		return def, nil
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, fmt.Errorf("%s must be true or false, got %q", name, value)
}
