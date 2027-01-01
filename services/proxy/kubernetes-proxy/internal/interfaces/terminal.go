package interfaces

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/cmdguard"
	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/kubetarget"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/pkg/terminalstream"
	"github.com/openbastion/openbastion/services/proxy/kubernetes-proxy/internal/cluster"
	"github.com/openbastion/openbastion/services/proxy/kubernetes-proxy/internal/domain"
)

// Auditor writes what the lifecycle of a session does not.
type Auditor interface {
	AuditOpened(ctx context.Context, sessionID string, details map[string]string) error
	AuditRefused(ctx context.Context, sessionID string, details map[string]string) error
	AuditProcessMayRemain(ctx context.Context, sessionID string, details map[string]string) error
	AuditTargetRefused(ctx context.Context, sessionID string, details map[string]string) error
}

// Shells is what serves the terminals once their ticket is spent.
type Shells struct {
	Listener *proxycore.Listener
	Dial     cluster.DialFunc
	// Sites opens the connections to the clusters of remote sites (ADR-0250). Nil: none is opened.
	Sites agentlink.SiteDialer
	Audit Auditor
	// Commands and Reviews are the audit of a command policy and the Session Broker: a session under a
	// policy that needs one that is missing is not established (ADR-0228).
	Commands cmdguard.Auditor
	Reviews  cmdguard.Reviewer
	// Max is how many shells this instance serves at once.
	Max int
	// BytesPerSecond bounds what one terminal sends, and what it receives.
	BytesPerSecond int64
	// OpenTimeout bounds the opening of a shell. Zero is DefaultOpenTimeout.
	OpenTimeout time.Duration
	// ChoiceTimeout bounds the choice of a pod. Zero is that of the contract.
	ChoiceTimeout time.Duration

	mu      sync.Mutex
	next    uint64
	open    map[uint64]context.CancelCauseFunc
	closing bool
	serving sync.WaitGroup
}

const (
	// CredentialType is what the Vault says the secret of a Kubernetes account is.
	CredentialType = "kubernetes-token"

	// StopWait is how long a cut session waits for the cluster to say that its shell ended.
	StopWait = 2 * time.Second
	// DefaultOpenTimeout is shorter than what the Gateway waits for the ready message.
	DefaultOpenTimeout = (terminalstream.KubernetesReadyTimeoutSeconds - 5) * time.Second

	// siteOpenTimeout leaves Agent Control the time to say that a site is unreachable, before the Gateway
	// gives up.
	siteOpenTimeout = agentlink.OpenTimeout + 3*time.Second

	codeTooMany          = "too_many_connections"
	codeStopping         = "proxy_stopping"
	codeAuditUnavailable = "audit_unavailable"
	codeRecording        = "recording_unavailable"
	codeRevoked          = "session_revoked"
	codeExpired          = "session_expired"
	codeSession          = "session_unavailable"

	auditTimeout = 5 * time.Second
)

// applies says whether this proxy can apply a command policy.
func (s *Shells) applies(policy cmdpolicy.Policy) bool {
	return s.Commands != nil && (s.Reviews != nil || !policy.Reviews())
}

var errStopping = &proxycore.ScreenFailure{Code: codeStopping, Err: errors.New("the proxy stops")}

// handleTerminal takes the Gateway's private channel: a one-use ticket, and nothing about the target.
func (s *HTTPServer) handleTerminal(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.pending == nil || s.shells == nil {
		http.Error(w, "terminal unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "query parameters are not accepted", http.StatusBadRequest)
		return
	}
	ticket, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || ticket == "" {
		http.Error(w, "invalid connection ticket", http.StatusUnauthorized)
		return
	}
	pending, err := s.pending.Consume(ticket)
	if err != nil {
		http.Error(w, "invalid connection ticket", http.StatusUnauthorized)
		return
	}
	// The caller is the Gateway, proven by its certificate: a browser's origin is the Gateway's to judge.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{terminalstream.KubernetesProxySubprotocol}, InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(terminalstream.MaxFrameBytes)
	// Left only once the operator is told why it ended: a proxy that stops waits for that too.
	ctx, leave, err := s.shells.join(r.Context())
	if err == nil {
		defer leave()
		err = s.shells.serve(ctx, r.Context(), conn, pending)
	}
	if err != nil {
		log.Printf("kubernetes-proxy: terminal of session %s ended: %v", pending.SessionID, err)
		_ = conn.Close(websocket.StatusPolicyViolation, EndCode(err))
		return
	}
	_ = conn.Close(websocket.StatusNormalClosure, "session ended")
}

// EndCode is what the operator is told of err: a word of a closed list.
func EndCode(err error) string {
	var coded interface{ ScreenEndCode() string }
	switch {
	case errors.As(err, &coded):
		return coded.ScreenEndCode()
	case errors.Is(err, proxycore.ErrRecordingUnavailable), errors.Is(err, proxycore.ErrRecordingLost):
		return codeRecording
	case errors.Is(err, proxycore.ErrSessionRevoked):
		return codeRevoked
	case errors.Is(err, proxycore.ErrSessionExpired):
		return codeExpired
	case errors.Is(err, proxycore.ErrProxyStopping):
		return codeStopping
	}
	return codeSession
}

func (s *Shells) serve(ctx, connCtx context.Context, conn *websocket.Conn, pending domain.PendingSession) error {
	admission, err := s.Listener.AdmitSession(ctx, pending.SessionID, false)
	if err != nil {
		return err
	}
	tap, err := s.Listener.Recording.NewTapFor(admission)
	if err != nil {
		return err
	}
	meta := proxycore.SessionMetadata{SessionID: pending.SessionID, ActorID: pending.ActorID, AccountID: pending.AccountID, Site: pending.Site, ScopeToken: string(pending.ScopeToken), ExpiresAt: pending.ExpiresAt, Admission: admission}
	return s.Listener.ServeRecorded(ctx, meta, func(ctx context.Context, cred *proxycore.Credential) error {
		return s.relay(ctx, connCtx, conn, pending, cred, tap)
	})
}

// opened is a shell whose pod has been checked twice, and the output it already writes.
type opened struct {
	shell  *cluster.Shell
	output *gate
	pumped chan error
	pod    map[string]string // for the audit
}

// relay opens the shell of the account, and carries the terminal until either side ends, or ctx does.
func (s *Shells) relay(ctx, connCtx context.Context, conn *websocket.Conn, pending domain.PendingSession, cred *proxycore.Credential, tap *proxycore.RecordingTap) error {
	sessionID := pending.SessionID
	o, err := s.openShell(ctx, sessionID, cred, func(ctx context.Context, pods []string, cut bool) (string, error) {
		return s.choosePod(ctx, connCtx, conn, pods, cut)
	})
	cred.Purge() // the cluster has taken it, or never will
	if errors.Is(err, errLeft) && context.Cause(ctx) == nil {
		return nil
	}
	if err != nil {
		return s.notOpened(ctx, sessionID, err)
	}
	carryCtx, end := context.WithCancel(ctx)
	defer end()
	// The stream has the context of the connection: websocket closes a connection whose read or
	// write is cancelled, and the operator would never be told why the session ended.
	stream := terminalstream.NewStream(connCtx, conn)
	limited := terminalstream.Limit(carryCtx, stream, s.BytesPerSecond)
	screen := cmdguard.NewSyncWriter(limited)
	guard, err := cmdguard.New(carryCtx, screen, cmdguard.Session{SessionID: sessionID, AccountID: pending.AccountID, Recorder: tap,
		Commands: cmdguard.Policy{Policy: pending.Commands, Audit: s.Commands, ActorID: pending.ActorID, Reviews: s.Reviews}})
	input := cmdguard.NewInput(&target{carryCtx, o.shell}, guard, tap)
	if err == nil {
		err = s.carry(carryCtx, connCtx, conn, stream, limited, screen, guard.Blocking(), input, o, tap, sessionID)
	}
	// Nothing typed nor written crosses any more; then the shell is told to end, without what the operator
	// had left on its line.
	end()
	o.output.close()
	erased, said := input.Leave(o.shell)
	within(StopWait, erased)
	if !o.shell.Stop(StopWait) {
		s.mayRemain(ctx, sessionID, o.pod)
	}
	within(StopWait, said)
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	return err
}

// within waits for done, but not longer than limit.
func within(limit time.Duration, done <-chan struct{}) {
	late := time.NewTimer(limit)
	defer late.Stop()
	select {
	case <-done:
	case <-late.C:
	}
}

// errLeft: the operator closed the terminal instead of choosing a pod.
var errLeft = errors.New("closed before a pod was chosen")

// choosePod asks the operator for one of pods, and returns the answer: whether it was offered is for the
// caller to check. As in relay, the connection is read and written with its own context.
func (s *Shells) choosePod(ctx, connCtx context.Context, conn *websocket.Conn, pods []string, cut bool) (string, error) {
	timeout := s.ChoiceTimeout
	if timeout <= 0 {
		timeout = terminalstream.PodChoiceTimeoutSeconds * time.Second
	}
	offer, err := json.Marshal(terminalstream.NewPodOffer(pods, cut))
	if err != nil {
		return "", err
	}
	writeCtx, cancel := context.WithTimeout(connCtx, auditTimeout)
	err = conn.Write(writeCtx, websocket.MessageText, offer)
	cancel()
	if ctx.Err() != nil {
		return "", context.Cause(ctx)
	}
	if err != nil {
		return "", errLeft
	}
	type answer struct {
		pod string
		err error
	}
	answered := make(chan answer, 1)
	go func() {
		kind, data, err := conn.Read(connCtx)
		if err != nil {
			answered <- answer{err: errLeft}
			return
		}
		choice, err := terminalstream.DecodePodChoice(data)
		if err != nil || kind != websocket.MessageText {
			err = &cluster.Refusal{Code: cluster.CodeNotChosen, Detail: "not a choice"}
		}
		answered <- answer{choice.Pod, err}
	}()
	late := time.NewTimer(timeout)
	defer late.Stop()
	select {
	case a := <-answered:
		return a.pod, a.err
	case <-late.C:
		return "", &cluster.Refusal{Code: cluster.CodeNotChosen, Detail: "no answer in time"}
	case <-ctx.Done():
		return "", context.Cause(ctx)
	}
}

// openShell checks the token, the pod, opens the shell, and checks that the pod is still the same one:
// exec names a pod, and not which one it was (ADR-0238 §9).
func (s *Shells) openShell(ctx context.Context, sessionID string, cred *proxycore.Credential, choose func(ctx context.Context, pods []string, cut bool) (string, error)) (*opened, error) {
	timeout := s.OpenTimeout
	if timeout <= 0 {
		timeout = DefaultOpenTimeout
	}
	if cred.Site != "" {
		timeout = max(timeout, siteOpenTimeout)
	}
	session := ctx
	ctx, cancel := context.WithTimeout(session, timeout)
	defer cancel()
	configuration := func(why string) error { return &cluster.Refusal{Code: cluster.CodeConfiguration, Detail: why} }
	var target kubetarget.Target
	if cred.Type != CredentialType || json.Unmarshal(cred.TargetSpec, &target) != nil {
		return nil, configuration("the Vault gave no Kubernetes target")
	}
	dial := agentlink.Through(s.Dial, s.Sites, agentlink.TunnelRequest{Site: cred.Site, SessionID: cred.SessionID, ActorID: cred.ActorID, AccountID: cred.AccountID})
	client, err := cluster.New(dial, cred.TargetHost, target, cred.Material(), sessionID)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	incomplete, err := client.CheckRights(ctx)
	if err != nil {
		return nil, err
	}
	if target.Pod == "" {
		pods, cut, err := client.ListPods(ctx)
		if err != nil {
			return nil, err
		}
		name, err := choose(session, pods, cut)
		if err != nil {
			return nil, err
		}
		if target, err = client.Choose(name); err != nil {
			return nil, err
		}
		again, done := context.WithTimeout(session, timeout) // the operator's time is not the cluster's
		defer done()
		ctx = again
	}
	pod, err := client.ReadPod(ctx)
	if err != nil {
		return nil, err
	}
	shell, err := client.OpenShell(ctx)
	if err != nil {
		return nil, err
	}
	o := &opened{shell: shell, output: newGate(), pumped: make(chan error, 1), pod: map[string]string{
		"namespace": target.Namespace, "pod": target.Pod, "pod_uid": pod.UID, "container": target.Container, "service_account": pod.ServiceAccount,
	}}
	if target.PodSelector != "" {
		o.pod["pod_selector"] = target.PodSelector
	}
	if pod.NodeAccess != "" {
		o.pod["node_access"] = pod.NodeAccess
	}
	if incomplete {
		o.pod["rights_incomplete"] = "true"
	}
	go func() {
		_, err := io.Copy(o.output, shell)
		o.pumped <- err
	}()
	again, err := client.ReadPod(ctx)
	if err == nil && again.UID != pod.UID {
		err = &cluster.Refusal{Code: cluster.CodeReplaced}
	}
	if err != nil {
		o.output.close()
		if !shell.Stop(StopWait) {
			s.mayRemain(ctx, sessionID, o.pod)
		}
		return nil, err
	}
	return o, nil
}

func (s *Shells) carry(ctx, connCtx context.Context, conn *websocket.Conn, stream *terminalstream.Stream, operator io.Reader, screen io.Writer, blocking bool, input *cmdguard.Input, o *opened, tap *proxycore.RecordingTap, sessionID string) error {
	// Written before anything can be typed, or nothing is (ADR-0238 §11).
	if err := s.Audit.AuditOpened(ctx, sessionID, o.pod); err != nil {
		return &proxycore.ScreenFailure{Code: codeAuditUnavailable, Err: err}
	}
	if err := tap.RecordEvent(ctx, "kubernetes shell in "+o.pod["namespace"]+"/"+o.pod["pod"]+" container "+o.pod["container"]+
		fmt.Sprintf("; session rate limit: %d bytes/s each way", s.BytesPerSecond)); err != nil {
		return err
	}
	ready, err := json.Marshal(map[string]string{"type": "ready", "protocol": Protocol, "channel": "terminal"})
	if err != nil {
		return err
	}
	readyCtx, cancel := context.WithTimeout(connCtx, auditTimeout)
	err = conn.Write(readyCtx, websocket.MessageText, ready)
	cancel()
	if err != nil {
		return err
	}
	stream.MarkReady()
	if blocking {
		_, _ = io.WriteString(screen, cmdguard.Notice)
	}
	o.output.open(screen, tap.Output())

	typed, resized := make(chan error, 1), make(chan error, 1)
	go func() { typed <- input.Relay(ctx, operator, screen, nil) }()
	go func() { resized <- resizeWith(ctx, input, stream, o.shell) }() // it may wait for a line
	for {
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case err := <-typed:
			if errors.Is(err, proxycore.ErrRecordingUnavailable) || errors.Is(err, proxycore.ErrRecordingLost) {
				return err
			}
			if errors.Is(err, errShell) {
				return &proxycore.ScreenFailure{Code: codeSession, Err: err}
			}
			return nil // the tab was closed
		case err := <-o.pumped:
			if refusal := (*cluster.Refusal)(nil); errors.As(err, &refusal) {
				return s.notOpened(ctx, sessionID, err)
			}
			if err != nil {
				return &proxycore.ScreenFailure{Code: codeSession, Err: err}
			}
			return nil
		case err := <-resized:
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			return &proxycore.ScreenFailure{Code: codeSession, Err: err}
		}
	}
}

var errShell = errors.New("the connection to the cluster is lost")

// target is the shell for what the operator types: nothing more of it leaves once the session is cut, a
// line that was being recorded or judged meanwhile included.
type target struct {
	ctx   context.Context
	shell io.Writer
}

func (t *target) Write(p []byte) (int, error) {
	if t.ctx.Err() != nil {
		return 0, context.Cause(t.ctx)
	}
	n, err := t.shell.Write(p)
	if err != nil {
		return n, fmt.Errorf("%w: %w", errShell, err)
	}
	return n, nil
}

// resizeWith gives the shell the size of the operator's terminal, until the session ends.
func resizeWith(ctx context.Context, input *cmdguard.Input, stream *terminalstream.Stream, shell *cluster.Shell) error {
	for {
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case size := <-stream.TerminalResizes():
			if err := input.Resize(func() error { return shell.Resize(size) }); err != nil {
				return err
			}
		}
	}
}

// gate holds what the shell writes until it may be shown, and drops it once the session is cut: the
// cluster is still read then, for how the shell ends.
type gate struct {
	decided chan struct{}
	once    sync.Once
	out     io.Writer
	seen    io.Writer
	shut    atomic.Bool
}

func newGate() *gate { return &gate{decided: make(chan struct{})} }

func (g *gate) open(out, seen io.Writer) {
	g.once.Do(func() { g.out, g.seen = out, seen; close(g.decided) })
}

func (g *gate) close() {
	g.shut.Store(true)
	g.once.Do(func() { close(g.decided) })
}

func (g *gate) Write(p []byte) (int, error) {
	<-g.decided
	if g.shut.Load() {
		return len(p), nil
	}
	_, _ = g.seen.Write(p) // sees the prompts for a secret; never fails
	if _, err := g.out.Write(p); err != nil && !g.shut.Load() {
		return 0, err
	}
	return len(p), nil
}

// notOpened audits why no shell opened.
func (s *Shells) notOpened(ctx context.Context, sessionID string, err error) error {
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), auditTimeout)
	defer cancel()
	var address *targetdial.RefusedError
	var refusal *cluster.Refusal
	switch {
	case errors.As(err, &address):
		_ = s.Audit.AuditTargetRefused(auditCtx, sessionID, address.RefusalDetails())
	case errors.As(err, &refusal):
		details := map[string]string{"reason": refusal.Code}
		if refusal.Detail != "" {
			details["detail"] = refusal.Detail
		}
		_ = s.Audit.AuditRefused(auditCtx, sessionID, details)
	}
	return err
}

func (s *Shells) mayRemain(ctx context.Context, sessionID string, pod map[string]string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), auditTimeout)
	defer cancel()
	details := map[string]string{"namespace": pod["namespace"], "pod": pod["pod"], "pod_uid": pod["pod_uid"], "container": pod["container"]}
	if err := s.Audit.AuditProcessMayRemain(ctx, sessionID, details); err != nil {
		log.Printf("kubernetes-proxy: session %s: a program may remain in pod %s, container %s, and the audit did not take it: %v", sessionID, strconv.Quote(pod["pod"]), strconv.Quote(pod["container"]), err)
	}
}

// join counts a shell among those of this instance, which end together when the proxy stops.
func (s *Shells) join(ctx context.Context) (context.Context, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return nil, nil, errStopping
	}
	if len(s.open) >= s.Max {
		return nil, nil, &proxycore.ScreenFailure{Code: codeTooMany, Err: errors.New("as many shells as this proxy serves")}
	}
	ctx, cancel := context.WithCancelCause(ctx)
	s.next++
	id := s.next
	if s.open == nil {
		s.open = map[uint64]context.CancelCauseFunc{}
	}
	s.open[id] = cancel
	s.serving.Add(1)
	return ctx, func() {
		cancel(nil)
		s.mu.Lock()
		delete(s.open, id)
		s.mu.Unlock()
		s.serving.Done()
	}, nil
}

// Stop ends every shell, and waits until each has said whether its programs ended, or ctx ends.
func (s *Shells) Stop(ctx context.Context) {
	s.mu.Lock()
	s.closing = true
	for _, cancel := range s.open {
		cancel(errStopping)
	}
	s.mu.Unlock()
	done := make(chan struct{})
	go func() { s.serving.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
}
