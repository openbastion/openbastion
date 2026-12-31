package interfaces

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/sshtunnel"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/infrastructure"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/sshcodec"
)

const (
	maxSSHTunnelChannels  = 8
	sshTunnelIdleTimeout  = 5 * time.Minute
	sshTunnelAuditTimeout = 2 * time.Second
)

// SSHTunnelAuditor writes a signed, acknowledged audit event. Open events are fail-closed.
type SSHTunnelAuditor interface {
	EmitEventWithDetails(ctx context.Context, actorID, action, resourceType, resourceID string, details map[string]string, success bool) error
}

// SSHTunnelResolver resolves DNS names on the proxy, not on the client.
type SSHTunnelResolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

// SSHTunnelDialer lets tests prove that the proxy dials the already-validated IP literal.
type SSHTunnelDialer interface {
	DialContext(ctx context.Context, network, address string) (net.Conn, error)
}

type directTCPIPChannelData struct {
	DestinationAddress string
	DestinationPort    uint32
	OriginatorAddress  string
	OriginatorPort     uint32
}

type tunnelCopyResult struct {
	toTarget bool
	bytes    int64
	err      error
}

// serveTunnelChannels handles SSH direct-tcpip channels independently of the optional interactive
// session channel. This is what makes `ssh -N -L ...` work without opening a shell channel.
func (s *SSHServer) serveTunnelChannels(ctx context.Context, pending *infrastructure.PendingSession, channels <-chan ssh.NewChannel) {
	for newChannel := range channels {
		if pending == nil {
			_ = newChannel.Reject(ssh.ResourceShortage, "too many forwarded channels")
			continue
		}
		if !pending.TunnelAllowed {
			s.serveDirectTCPIP(ctx, pending, newChannel, nil)
			continue
		}
		limiter, ok := s.acquireTunnelSlot(pending.SessionID, pending.ExpiresAt)
		if !ok {
			_ = newChannel.Reject(ssh.ResourceShortage, "too many forwarded channels")
			s.auditTunnelRefusal(ctx, pending, "channel_limit", "", 0)
			continue
		}
		go func(ch ssh.NewChannel) {
			defer s.releaseTunnelSlot(pending.SessionID)
			s.serveDirectTCPIP(ctx, pending, ch, limiter)
		}(newChannel)
	}
}

type sessionTunnelState struct {
	active    int
	shells    int
	expiresAt time.Time
	limiter   *sshcodec.SessionRateLimiter
}

func (s *SSHServer) newTunnelStateLocked(sessionID string, expiresAt time.Time) *sessionTunnelState {
	state := &sessionTunnelState{expiresAt: expiresAt, limiter: sshcodec.NewSessionRateLimiter(s.MaxBytesPerSecond)}
	s.tunnelStates[sessionID] = state
	s.scheduleTunnelStateCleanup(sessionID, state)
	return state
}

func (s *SSHServer) scheduleTunnelStateCleanup(sessionID string, state *sessionTunnelState) {
	delay := time.Until(state.expiresAt)
	if delay < 0 {
		delay = 0
	}
	time.AfterFunc(delay, func() { s.cleanupTunnelState(sessionID, state) })
}

func (s *SSHServer) cleanupTunnelState(sessionID string, expected *sessionTunnelState) {
	s.tunnelMu.Lock()
	defer s.tunnelMu.Unlock()
	state := s.tunnelStates[sessionID]
	if state != expected {
		return
	}
	if time.Now().Before(state.expiresAt) {
		s.scheduleTunnelStateCleanup(sessionID, state)
		return
	}
	if state.active == 0 && state.shells == 0 {
		delete(s.tunnelStates, sessionID)
	}
}

func (s *SSHServer) tunnelStateLocked(sessionID string, expiresAt time.Time) *sessionTunnelState {
	if s.tunnelStates == nil {
		s.tunnelStates = make(map[string]*sessionTunnelState)
	}
	state := s.tunnelStates[sessionID]
	if state == nil {
		return s.newTunnelStateLocked(sessionID, expiresAt)
	}
	if expiresAt.After(state.expiresAt) {
		state.expiresAt = expiresAt
		s.scheduleTunnelStateCleanup(sessionID, state)
	}
	if state.limiter == nil && s.MaxBytesPerSecond > 0 {
		state.limiter = sshcodec.NewSessionRateLimiter(s.MaxBytesPerSecond)
	}
	return state
}

// The cap and rate buckets are per session, not per TCP connection: deterministic proxy
// ownership keeps every ticket for a session on this SSHServer instance.
func (s *SSHServer) acquireTunnelSlot(sessionID string, expiresAt time.Time) (*sshcodec.SessionRateLimiter, bool) {
	if sessionID == "" {
		return nil, false
	}
	s.tunnelMu.Lock()
	defer s.tunnelMu.Unlock()
	state := s.tunnelStateLocked(sessionID, expiresAt)
	if state.active >= maxSSHTunnelChannels {
		return nil, false
	}
	state.active++
	return state.limiter, true
}

func (s *SSHServer) releaseTunnelSlot(sessionID string) {
	s.tunnelMu.Lock()
	defer s.tunnelMu.Unlock()
	state := s.tunnelStates[sessionID]
	if state == nil {
		return
	}
	state.active--
	if state.active <= 0 && state.shells <= 0 && !time.Now().Before(state.expiresAt) {
		delete(s.tunnelStates, sessionID)
	}
}

// acquireSessionRateLimiter shares the same per-session buckets with the shell/SFTP/SCP channel
// and all direct-tcpip channels. This makes the configured rate an aggregate session limit.
func (s *SSHServer) acquireSessionRateLimiter(sessionID string, expiresAt time.Time) *sshcodec.SessionRateLimiter {
	if sessionID == "" || s.MaxBytesPerSecond <= 0 {
		return nil
	}
	s.tunnelMu.Lock()
	defer s.tunnelMu.Unlock()
	state := s.tunnelStateLocked(sessionID, expiresAt)
	state.shells++
	return state.limiter
}

func (s *SSHServer) releaseSessionRateLimiter(sessionID string) {
	s.tunnelMu.Lock()
	defer s.tunnelMu.Unlock()
	state := s.tunnelStates[sessionID]
	if state == nil {
		return
	}
	state.shells--
	if state.shells <= 0 && state.active <= 0 && !time.Now().Before(state.expiresAt) {
		delete(s.tunnelStates, sessionID)
	}
}

func (s *SSHServer) serveDirectTCPIP(parent context.Context, pending *infrastructure.PendingSession, newChannel ssh.NewChannel, limiter *sshcodec.SessionRateLimiter) {
	var request directTCPIPChannelData
	if err := ssh.Unmarshal(newChannel.ExtraData(), &request); err != nil {
		s.auditTunnelRefusal(parent, pending, "malformed_request", "", 0)
		_ = newChannel.Reject(ssh.Prohibited, "port forwarding is not permitted")
		return
	}
	host, err := sshtunnel.NormalizeHost(request.DestinationAddress)
	if err != nil {
		s.auditTunnelRefusal(parent, pending, "invalid_destination", "", request.DestinationPort)
		_ = newChannel.Reject(ssh.Prohibited, "port forwarding is not permitted")
		return
	}
	if request.DestinationPort == 0 || request.DestinationPort > 65535 {
		s.auditTunnelRefusal(parent, pending, "invalid_destination_port", host, request.DestinationPort)
		_ = newChannel.Reject(ssh.Prohibited, "destination is not permitted")
		return
	}
	if pending == nil || pending.SessionID == "" || pending.ActorID == "" || pending.AccountID == "" {
		s.auditTunnelRefusal(parent, pending, "invalid_ticket", host, request.DestinationPort)
		_ = newChannel.Reject(ssh.Prohibited, "port forwarding is not permitted")
		return
	}
	if !pending.TunnelAllowed {
		s.auditTunnelRefusal(parent, pending, "tunnel_capability_denied", host, request.DestinationPort)
		_ = newChannel.Reject(ssh.Prohibited, "destination is not permitted")
		return
	}
	if pending.Site != "" { // its destinations would be the site's, which no agent opens for a tunnel (ADR-0250)
		s.auditTunnelRefusal(parent, pending, "site_not_supported", host, request.DestinationPort)
		_ = newChannel.Reject(ssh.Prohibited, "port forwarding is not available for a target of a remote site")
		return
	}
	if !pending.TunnelPolicy.Allows(host, request.DestinationPort) {
		s.auditTunnelRefusal(parent, pending, "destination_not_allowed", host, request.DestinationPort)
		_ = newChannel.Reject(ssh.Prohibited, "destination is not permitted")
		return
	}
	policyDigest, err := pending.TunnelPolicy.Digest()
	if err != nil {
		s.auditTunnelRefusal(parent, pending, "invalid_policy", host, request.DestinationPort)
		_ = newChannel.Reject(ssh.Prohibited, "destination is not permitted")
		return
	}
	if s.Listener == nil || s.Listener.Live == nil {
		s.auditTunnelRefusal(parent, pending, "revocation_unavailable", host, request.DestinationPort)
		_ = newChannel.Reject(ssh.ConnectionFailed, "session control unavailable")
		return
	}

	liveCtx, cancel := context.WithCancelCause(parent)
	live, err := s.Listener.Live.Begin(pending.SessionID, cancel)
	if err != nil {
		cancel(err)
		reason := "session_revoked"
		if errors.Is(err, proxycore.ErrProxyStopping) {
			reason = "proxy_stopping"
		}
		s.auditTunnelRefusal(parent, pending, reason, host, request.DestinationPort)
		_ = newChannel.Reject(ssh.Prohibited, "session is no longer active")
		return
	}
	defer live.End()
	if pending.ExpiresAt.IsZero() {
		cancel(errors.New("session expiration missing"))
		s.auditTunnelRefusal(parent, pending, "session_expiration_missing", host, request.DestinationPort)
		_ = newChannel.Reject(ssh.ConnectionFailed, "session control unavailable")
		return
	}
	tunnelCtx, deadlineCancel := context.WithDeadline(liveCtx, pending.ExpiresAt)
	defer deadlineCancel()

	dialTimeout := s.DialTimeout
	if dialTimeout <= 0 {
		dialTimeout = 10 * time.Second
	}
	connectCtx, connectCancel := context.WithTimeout(tunnelCtx, dialTimeout)
	defer connectCancel()
	ip, err := s.resolveSSHTunnelIP(connectCtx, host)
	if err != nil {
		s.auditTunnelRefusal(parent, pending, "destination_resolution_failed", host, request.DestinationPort)
		_ = newChannel.Reject(ssh.ConnectionFailed, "destination is unavailable")
		return
	}
	dialer := s.TunnelDialer
	if dialer == nil {
		dialer = &targetdial.Dialer{Policy: s.tunnelPolicy(), Timeout: dialTimeout}
	}
	address := net.JoinHostPort(ip.String(), strconv.FormatUint(uint64(request.DestinationPort), 10))
	target, err := dialer.DialContext(connectCtx, "tcp", address)
	if err != nil {
		s.auditTunnelRefusal(parent, pending, "destination_unreachable", host, request.DestinationPort)
		_ = newChannel.Reject(ssh.ConnectionFailed, "destination is unavailable")
		return
	}

	// The intent is durable before Accept: the client cannot send a byte until this succeeds.
	details := map[string]string{
		"account_id":       pending.AccountID,
		"destination_host": host,
		"destination_port": strconv.FormatUint(uint64(request.DestinationPort), 10),
		"transport":        "tcp",
		"policy_sha256":    policyDigest,
	}
	if limiter != nil {
		details["rate_limit_bytes_per_second"] = strconv.FormatInt(limiter.Rate(), 10)
	}
	if s.TunnelAudit == nil {
		_ = target.Close()
		_ = newChannel.Reject(ssh.ConnectionFailed, "audit unavailable")
		return
	}
	auditCtx, auditCancel := context.WithTimeout(tunnelCtx, sshTunnelAuditTimeout)
	auditErr := s.TunnelAudit.EmitEventWithDetails(auditCtx, pending.ActorID, "session.tunnel_opened", "session", pending.SessionID, details, true)
	auditCancel()
	if auditErr != nil {
		_ = target.Close()
		log.Printf("ssh-proxy: session %s: tunnel-open audit failed; channel refused", pending.SessionID)
		_ = newChannel.Reject(ssh.ConnectionFailed, "audit unavailable")
		return
	}

	channel, requests, err := newChannel.Accept()
	if err != nil {
		_ = target.Close()
		s.auditTunnelClosed(pending, host, request.DestinationPort, policyDigest, 0, 0, time.Now(), "accept_failed")
		return
	}
	go ssh.DiscardRequests(requests)
	started := time.Now()
	channel = limiter.LimitChannel(tunnelCtx, channel)
	toTarget, fromTarget, relayErr := relaySSHTunnel(tunnelCtx, channel, target)
	// No more bytes can flow after the two sockets are closed. Persist the close event before
	// signalling RelayEnded so a concurrent revocation waits for the bounded audit attempt too.
	_ = target.Close()
	_ = channel.Close()
	status := "complete"
	if relayErr != nil {
		status = "failed"
	}
	s.auditTunnelClosed(pending, host, request.DestinationPort, policyDigest, toTarget, fromTarget, started, status)
	live.RelayEnded()
}

func (s *SSHServer) resolveSSHTunnelIP(ctx context.Context, host string) (net.IP, error) {
	if ip := net.ParseIP(host); ip != nil {
		if !s.allowsTunnelIP(ip) {
			return nil, errors.New("destination address is not permitted")
		}
		return ip, nil
	}
	resolver := s.TunnelResolver
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	addresses, err := resolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(addresses) == 0 {
		return nil, errors.New("destination has no addresses")
	}
	// Validate every answer before selecting one. A mixed safe/unsafe DNS response is rejected
	// rather than allowing round-robin selection to turn DNS rebinding into an egress bypass.
	for _, address := range addresses {
		if !s.allowsTunnelIP(address.IP) {
			return nil, errors.New("DNS answer contains a forbidden address")
		}
	}
	return append(net.IP(nil), addresses[0].IP...), nil
}

// tunnelPolicy is the targets' without its exceptions: a range opened for the targets of the
// installation is not opened to what an operator forwards (ADR-0204, ADR-0222).
func (s *SSHServer) tunnelPolicy() targetdial.Policy { return s.targets().Policy.WithoutExceptions() }

func (s *SSHServer) allowsTunnelIP(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	return ok && s.tunnelPolicy().Check(addr) == nil
}

func (s *SSHServer) auditTunnelRefusal(ctx context.Context, pending *infrastructure.PendingSession, reason, host string, port uint32) {
	if s.TunnelAudit == nil || pending == nil || pending.ActorID == "" || pending.SessionID == "" {
		return
	}
	details := map[string]string{"account_id": pending.AccountID, "reason": reason}
	if host != "" {
		details["destination_host"] = host
	}
	if port > 0 && port <= 65535 {
		details["destination_port"] = strconv.FormatUint(uint64(port), 10)
	}
	auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sshTunnelAuditTimeout)
	defer cancel()
	if err := s.TunnelAudit.EmitEventWithDetails(auditCtx, pending.ActorID, "session.tunnel_refused", "session", pending.SessionID, details, false); err != nil {
		log.Printf("ssh-proxy: session %s: tunnel refusal audit failed", pending.SessionID)
	}
}

func (s *SSHServer) auditTunnelClosed(pending *infrastructure.PendingSession, host string, port uint32, policyDigest string, toTarget, fromTarget int64, started time.Time, status string) {
	if s.TunnelAudit == nil || pending == nil || pending.ActorID == "" || pending.SessionID == "" {
		return
	}
	details := map[string]string{
		"account_id":        pending.AccountID,
		"destination_host":  host,
		"destination_port":  strconv.FormatUint(uint64(port), 10),
		"policy_sha256":     policyDigest,
		"bytes_to_target":   strconv.FormatInt(toTarget, 10),
		"bytes_from_target": strconv.FormatInt(fromTarget, 10),
		"duration_ms":       strconv.FormatInt(time.Since(started).Milliseconds(), 10),
		"status":            status,
	}
	ctx, cancel := context.WithTimeout(context.Background(), sshTunnelAuditTimeout)
	defer cancel()
	success := status == "complete"
	if err := s.TunnelAudit.EmitEventWithDetails(ctx, pending.ActorID, "session.tunnel_closed", "session", pending.SessionID, details, success); err != nil {
		log.Printf("ssh-proxy: session %s: tunnel-close audit failed after channel closure", pending.SessionID)
	}
}

func relaySSHTunnel(ctx context.Context, channel ssh.Channel, target net.Conn) (toTarget, fromTarget int64, relayErr error) {
	var closeOnce sync.Once
	closeBoth := func() {
		closeOnce.Do(func() {
			_ = target.Close()
			_ = channel.Close()
		})
	}
	stopClose := context.AfterFunc(ctx, closeBoth)
	defer stopClose()
	idleTimer := time.AfterFunc(sshTunnelIdleTimeout, closeBoth)
	defer idleTimer.Stop()
	var idleMu sync.Mutex
	touch := func() {
		idleMu.Lock()
		idleTimer.Reset(sshTunnelIdleTimeout)
		idleMu.Unlock()
	}
	channelStream := activityReadWriter{ReadWriter: channel, touch: touch}
	targetStream := activityReadWriter{ReadWriter: target, touch: touch}
	results := make(chan tunnelCopyResult, 2)
	go func() {
		n, err := io.Copy(targetStream, channelStream)
		if tcp, ok := target.(*net.TCPConn); ok {
			_ = tcp.CloseWrite()
		}
		results <- tunnelCopyResult{toTarget: true, bytes: n, err: err}
	}()
	go func() {
		n, err := io.Copy(channelStream, targetStream)
		_ = channel.CloseWrite()
		results <- tunnelCopyResult{toTarget: false, bytes: n, err: err}
	}()
	first := <-results
	if first.toTarget {
		toTarget = first.bytes
	} else {
		fromTarget = first.bytes
	}
	if first.err != nil {
		relayErr = first.err
		closeBoth()
	}
	second := <-results
	if second.toTarget {
		toTarget = second.bytes
	} else {
		fromTarget = second.bytes
	}
	if relayErr == nil && second.err != nil {
		relayErr = second.err
	}
	closeBoth()
	return toTarget, fromTarget, relayErr
}

type activityReadWriter struct {
	io.ReadWriter
	touch func()
}

func (s activityReadWriter) Read(p []byte) (int, error) {
	n, err := s.ReadWriter.Read(p)
	if n > 0 {
		s.touch()
	}
	return n, err
}

func (s activityReadWriter) Write(p []byte) (int, error) {
	n, err := s.ReadWriter.Write(p)
	if n > 0 {
		s.touch()
	}
	return n, err
}
