package interfaces

// ADR-0071, the recording of an RDP session, end to end: the proxy's real HTTP server and screen
// relay with the RDP codec, a real RDP server (FreeRDP 3, in Docker), and
// the real Video Recorder as its own process, on PostgreSQL, over mutual TLS. The ticket is
// registered here, as the Broker would: the operator's route from the public API is
// test/integration's TestScreenFlow_RDPFrom… (ADR-0088). Around the recorder, what VNC's flow (test/integration) also
// stands in for: the object store, the audit service and the authorization's answer.
//
// The claims: every frame the operator saw is, to the byte, the frame an auditor replays under
// the same sequence; the recording is contiguous and sealed when the operator leaves; it follows a
// reactivation that changes the desktop's size (the client asks for 1024x768, FreeRDP's server
// shows 1280x800); a reader without the right gets nothing, and every read is audited.
//
//	RDP_INTEROP=1 TEST_DATABASE_URL=… go test ./services/proxy/rdp-vnc-proxy/internal/interfaces -run TestRDPRecording -v

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"image/png"
	"io"
	mathrand "math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/screenstream"
	recordingv1 "github.com/openbastion/openbastion/proto/recording/v1"
	"github.com/openbastion/openbastion/services/proxy/rdp-vnc-proxy/internal/engine"
	"github.com/openbastion/openbastion/services/proxy/rdp-vnc-proxy/internal/infrastructure"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
)

const (
	recordingTrustDomain = "it.openbastion"
	recordingRDPUser     = "operator"
	recordingRDPPassword = "Demo-RDP-Pass1"
	recordingRDPName     = "rdp-target"
)

func TestRDPRecording_WhatTheOperatorSawIsWhatAnAuditorReplays(t *testing.T) {
	recordAndReplay(t, false)
}

// The same session with partial frames (ADR-0092): each frame shown, key or partial, is what the
// Recorder replays, byte for byte, and the screen an auditor composes from the recording is the
// screen the operator composed.
func TestRDPRecording_PartialFramesReplayAsShown(t *testing.T) {
	recordAndReplay(t, true)
}

func recordAndReplay(t *testing.T, partial bool) {
	windows := os.Getenv("RDP_WINDOWS") != ""
	if os.Getenv("RDP_INTEROP") == "" && !windows {
		t.Skip("RDP_INTEROP (FreeRDP in Docker) or RDP_WINDOWS (a Windows target, test.env) is needed")
	}
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set: the Video Recorder needs PostgreSQL")
	}
	_, here, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(here), "..", "..", "..", "..", "..")
	var target recordingRDPTarget
	if windows {
		target = recordingWindowsTarget(t)
	} else {
		target = startRecordingRDPTarget(t, root)
	}

	stack := startRecordingStack(t, root, dsn)
	identity, audit, video, recorder, recorderURL, grpcPort := stack.identity, stack.audit, stack.video, stack.recorder, stack.recorderURL, stack.grpcPort
	vault := recordingVault{fetched: proxycore.Fetched{
		Type: "password", Material: []byte(target.password), TargetHost: target.address,
		TargetUser: target.user, TLSCertificateSHA256: target.pin, TargetDomain: target.name,
	}}
	listener := proxycore.NewListener(proxycore.NewCredentialFetcher(vault, mtls.RDPVNCProxy), proxycore.NewTerminator(noopAudit{}))
	// The pointer drawn, as SCREEN_DRAW_POINTER is by default (ADR-0091): recorded as shown.
	codec := &engine.RDPCodec{Dial: plainDial, TLSRoots: target.roots, DialTimeout: 15 * time.Second, DesktopWidth: target.askWidth, DesktopHeight: target.askHeight,
		DrawPointer: true, PartialFrames: partial}
	// As cmd/rdp-vnc-proxy builds it with RDP_ENABLED=true (ADR-0088): VNC's codec, and RDP's for an
	// RDP ticket.
	server := NewHTTPServer(infrastructure.NewPendingScreenSessions(), listener, &engine.VNCCodec{Dial: plainDial, TLSRoots: target.roots}, recorder, "rdp-vnc-proxy:8090", nil).WithRDP(codec)
	proxy := httptest.NewServer(server.Routes())
	t.Cleanup(proxy.Close)

	// What the Broker would have done for an RDP account: a one-use ticket for this session.
	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	sessionID := "rdp-recording-" + hex.EncodeToString(suffix)
	ticket, err := server.pending.Register(infrastructure.PendingScreenSession{SessionID: sessionID, ActorID: "requester-" + sessionID, AccountID: "account-" + sessionID, ScopeToken: "scope-of-" + sessionID,
		Protocol: screenstream.ProtocolRDP, ExpiresAt: time.Now().UTC().Add(5 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}

	// The operator.
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(proxy.URL, "http")+"/internal/v1/screen", &websocket.DialOptions{
		Subprotocols: []string{screenSubprotocol}, HTTPHeader: http.Header{"Authorization": {"Bearer " + ticket}},
	})
	if err != nil {
		t.Fatal(err)
	}
	conn.SetReadLimit(8 << 20)
	// A read cancelled by its context closes a WebSocket: one reader, and a channel to wait on.
	messages := make(chan []byte, 64)
	readErr := make(chan error, 1)
	go func() {
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				readErr <- err
				close(messages)
				return
			}
			messages <- data
		}
	}()
	shown := map[uint64]screenstream.Message{}
	shownBytes := map[uint64][]byte{}
	// last is the screen as the operator composes it: a key frame replaces it, a partial frame
	// changes it (ADR-0092). Its PNG is that screen, encoded, for comparing two moments.
	var last screenstream.Message
	var composer screenstream.Composer
	keyFrames, partialFrames := 0, 0
	read := func(quiet time.Duration) {
		for {
			var data []byte
			select {
			case got, ok := <-messages:
				if !ok {
					t.Fatalf("the screen closed: %v\n%s", <-readErr, video.out.String())
				}
				data = got
			case <-time.After(quiet):
				return
			}
			m, err := screenstream.Decode(data)
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			switch m.Type {
			case screenstream.TypeHello:
				if m.Protocol != screenstream.ProtocolRDP || m.SessionID != sessionID {
					t.Fatalf("HELLO %+v", m)
				}
			case screenstream.TypeEnd:
				t.Fatalf("END %d %q\n%s", m.EndCode, m.Text, video.out.String())
			case screenstream.TypeFrame, screenstream.TypeFrameDelta:
				if err := composer.Apply(m); err != nil {
					t.Fatalf("frame %d (%v) does not compose: %v", m.Sequence, m.Type, err)
				}
				shown[m.Sequence], shownBytes[m.Sequence] = m, data
				var encoded bytes.Buffer
				if err := png.Encode(&encoded, composer.Screen()); err != nil {
					t.Fatal(err)
				}
				last = screenstream.Message{Type: screenstream.TypeFrame, Sequence: m.Sequence, Width: m.Width, Height: m.Height, PNG: encoded.Bytes()}
				if m.Type == screenstream.TypeFrame {
					keyFrames++
				} else {
					partialFrames++
				}
			}
		}
	}
	send := func(e screenstream.InputEvent) {
		data, err := screenstream.EncodeInput(e)
		if err != nil {
			t.Fatal(err)
		}
		if err := conn.Write(ctx, websocket.MessageBinary, data); err != nil {
			t.Fatal(err)
		}
	}
	key := func(scancode uint16) {
		send(screenstream.InputEvent{Type: screenstream.InputKey, Scancode: scancode, Flags: screenstream.KeyPressed})
		time.Sleep(target.keyPace)
		send(screenstream.InputEvent{Type: screenstream.InputKey, Scancode: scancode, Flags: screenstream.KeyReleased})
		time.Sleep(target.keyPace)
	}
	if windows {
		// Windows' desktop, then Notepad, which may appear more than 10 s after it (rdp-setup.ps1).
		for deadline := time.Now().Add(90 * time.Second); len(shown) == 0; {
			if time.Now().After(deadline) {
				t.Fatal("no frame from Windows in 90 s")
			}
			read(2 * time.Second)
		}
		read(10 * time.Second)
		read(10 * time.Second)
		if len(shown) == 0 || last.Width != 1280 || last.Height != 800 {
			t.Fatalf("%d frame(s), the last %dx%d: not the 1280x800 asked for", len(shown), last.Width, last.Height)
		}
		before := last
		// Into Notepad, then o, b, Enter at a person's pace (the screen test's, ADR-0071).
		send(screenstream.InputEvent{Type: screenstream.InputPointer, X: 640, Y: 400, Buttons: 1})
		send(screenstream.InputEvent{Type: screenstream.InputPointer, X: 640, Y: 400})
		time.Sleep(time.Second)
		for _, scancode := range []uint16{0x18, 0x30, 0x1c} {
			key(scancode)
		}
		read(8 * time.Second)
		if bytes.Equal(last.PNG, before.PNG) {
			t.Fatal("the keys changed nothing on the screen")
		}
	} else {
		read(5 * time.Second)
		if len(shown) == 0 || last.Width != 1280 || last.Height != 800 {
			t.Fatalf("%d frame(s), the last %dx%d: not the server's 1280x800", len(shown), last.Width, last.Height)
		}
		before := last
		// xterm runs `cat`: the keys show only if they reached the desktop. No window manager:
		// the keyboard goes to the window under the pointer.
		send(screenstream.InputEvent{Type: screenstream.InputPointer, X: 100, Y: 100})
		for _, scancode := range []uint16{0x1e, 0x30, 0x1c} { // a, b, Enter
			key(scancode)
		}
		read(3 * time.Second)
		if bytes.Equal(last.PNG, before.PNG) {
			t.Fatal("the keys changed nothing on the screen")
		}
		// The target's display shrinks during the session: the server reactivates at the new
		// size, and the recording goes on at it.
		if out, err := exec.Command("docker", "exec", target.container, "sh", "-c", "DISPLAY=:1 xrandr -s 1024x768").CombinedOutput(); err != nil {
			t.Fatalf("xrandr: %v\n%s", err, out)
		}
		read(5 * time.Second)
		if last.Width != 1024 || last.Height != 768 {
			t.Fatalf("after the display shrank, the last frame is %dx%d, not 1024x768", last.Width, last.Height)
		}
	}
	if dir := os.Getenv("RDP_WINDOWS_DUMP"); windows && dir != "" {
		_ = os.WriteFile(filepath.Join(dir, "recording-shown-last.png"), last.PNG, 0o644)
	}
	// The operator leaves: the relay ends and the recording is sealed.
	_ = conn.Close(websocket.StatusNormalClosure, "operator left")

	// The auditor, as the Gateway asks for them: the recorder authorizes the actor's roles.
	reader := stack.auditorReader(t)
	var replayed map[uint64]*recordingv1.VideoFrameData
	var complete bool
	reads := 0 // the reads a replay of the whole session takes (ADR-0093)
	waitForState(t, 30*time.Second, "the sealed recording", video, func() (bool, string) {
		got := readRecording(ctx, reader, sessionID)
		replayed, complete, reads = got.frames, got.complete, got.reads
		return got.done, got.state
	})
	if !complete {
		t.Fatal("the recording of an ended session is not sealed")
	}
	for sequence := uint64(1); sequence <= uint64(len(replayed)); sequence++ {
		if replayed[sequence] == nil {
			t.Fatalf("frame %d missing from %d recorded: the recording is not contiguous", sequence, len(replayed))
		}
	}
	sizes := map[string]int{}
	for sequence, frame := range shown {
		got := replayed[sequence]
		if got == nil {
			t.Fatalf("frame %d was shown and not recorded", sequence)
		}
		// A key frame is its PNG; a partial frame, the message the operator received (ADR-0092 §5).
		want, codec := frame.PNG, "png"
		if frame.Type == screenstream.TypeFrameDelta {
			want, codec = shownBytes[sequence], "png-delta-v1"
		}
		if got.GetCodec() != codec || !bytes.Equal(got.GetFrameData(), want) {
			t.Fatalf("frame %d: %d bytes (%s) replayed differ from the %d shown (%s)", sequence, len(got.GetFrameData()), got.GetCodec(), len(want), codec)
		}
	}
	// The auditor composes the recording, frame after frame, from its first key frame: the screen
	// they reach is the one the operator saw last.
	var auditor screenstream.Composer
	for sequence := uint64(1); sequence <= uint64(len(replayed)); sequence++ {
		frame := replayed[sequence]
		var m screenstream.Message
		if frame.GetCodec() == "png-delta-v1" {
			decoded, err := screenstream.Decode(frame.GetFrameData())
			if err != nil {
				t.Fatalf("recorded frame %d: %v", sequence, err)
			}
			m = decoded
		} else {
			config, err := png.DecodeConfig(bytes.NewReader(frame.GetFrameData()))
			if err != nil {
				t.Fatalf("a recorded frame is not a PNG: %v", err)
			}
			m = screenstream.Message{Type: screenstream.TypeFrame, Sequence: sequence, Timestamp: frame.GetTs().AsTime(),
				Width: uint32(config.Width), Height: uint32(config.Height), PNG: frame.GetFrameData()}
		}
		if err := auditor.Apply(m); err != nil {
			t.Fatalf("recorded frame %d (%s) does not compose: %v", sequence, frame.GetCodec(), err)
		}
		sizes[fmt.Sprintf("%dx%d", m.Width, m.Height)]++
	}
	if !bytes.Equal(auditor.Screen().Pix, composer.Screen().Pix) {
		t.Fatal("the screen composed from the recording is not the screen the operator saw last")
	}
	t.Logf("%d frame(s) shown (%d key, %d partial), %d recorded, sealed, replayed in %d read(s); sizes recorded: %v", len(shown), keyFrames, partialFrames, len(replayed), reads, sizes)
	// A read serves the run of segments (ADR-0093), up to its bounds: 600 frames and 4 MiB of frame
	// data. A short session of small frames is one read; 168 key frames of 25 KB, more than 4 MiB,
	// are two (CI, PR #149). The reads the bounds call for, counted as the Recorder fills a response:
	// a segment that would pass 4 MiB starts the next one.
	want, count, size := 1, 0, 0
	for sequence := uint64(1); sequence <= uint64(len(replayed)); sequence++ {
		n := len(replayed[sequence].GetFrameData())
		if count > 0 && (count+1 > 600 || size+n > 4<<20) {
			want, count, size = want+1, 0, 0
		}
		count, size = count+1, size+n
	}
	if reads != want {
		t.Fatalf("%d reads for %d frames, where the bounds call for %d: a read does not serve the run of segments", reads, len(replayed), want)
	}
	if partial && partialFrames == 0 {
		t.Fatal("no partial frame in a session meant to send them")
	}
	if sizes["1280x800"] == 0 || !windows && sizes["1024x768"] == 0 {
		t.Fatalf("the recording does not hold the sizes of the session: %v", sizes)
	}
	if !audit.saw("auditor-1", sessionID) {
		t.Fatal("the read is not on the audit record")
	}

	// Without the right, nothing: not a byte, and the refusal is not an answer to retry.
	_, err = reader.GetVideoSegment(ctx, &recordingv1.GetVideoSegmentRequest{
		SessionId: sessionID, FirstSequence: 1, ActorUserId: "operator-1", ActorRoles: []string{"screen-ops"}})
	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("a reader without the right: %v", err)
	}
	// The proxy's identity records; it does not read.
	proxyTLS, err := identity(mtls.RDPVNCProxy).GRPCClientTLS(mtls.Peer{URL: recorderURL, Service: mtls.VideoRecorder})
	if err != nil {
		t.Fatal(err)
	}
	proxyConn, err := grpc.NewClient("127.0.0.1:"+grpcPort, grpc.WithTransportCredentials(credentials.NewTLS(proxyTLS)))
	if err != nil {
		t.Fatal(err)
	}
	defer proxyConn.Close()
	_, err = recordingv1.NewVideoRecordingClient(proxyConn).GetVideoSegment(ctx, &recordingv1.GetVideoSegmentRequest{
		SessionId: sessionID, FirstSequence: 1, ActorUserId: "auditor-1", ActorRoles: []string{"session-auditor"}})
	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("the proxy read a recording: %v", err)
	}
}

// -- the stack around the Video Recorder, and its reader ------------------------------------------

// recordingStack is what the recording tests share: the deployment's identities, what stands
// around the recorder (object store, audit, authorization), the real Video Recorder as its own
// process, and the proxy's client of it, ready.
type recordingStack struct {
	identity    func(service string) *mtls.Runtime
	audit       *recordingAuditSpy
	video       *recorderProcess
	recorder    *infrastructure.VideoRecorderClient
	recorderURL string
	grpcPort    string
}

func startRecordingStack(t *testing.T, root, dsn string) recordingStack {
	t.Helper()
	// The deployment's identities, as make pki makes them.
	pkiDir := t.TempDir()
	ca, err := pki.InitDir(pkiDir, recordingTrustDomain, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, service := range []string{mtls.VideoRecorder, mtls.RDPVNCProxy, mtls.APIGateway, mtls.Authorization, mtls.AuditService} {
		if _, err := pki.IssueToDir(ca, pkiDir, service, pki.IssueOptions{TTL: time.Hour}); err != nil {
			t.Fatal(err)
		}
	}
	identity := func(service string) *mtls.Runtime {
		rt, err := mtls.SetupWith(service, mtls.Settings{Mode: mtls.Required, TrustDomain: recordingTrustDomain,
			CertFile: pki.CertFile(pkiDir, service), KeyFile: pki.KeyFile(pkiDir, service), CAFile: pki.CAFile(pkiDir)})
		if err != nil {
			t.Fatal(err)
		}
		return rt
	}

	// What stands around the recorder: an object store, the audit service, the authorization.
	store := newRecordingObjectStore(t)
	audit := &recordingAuditSpy{}
	auditURL := serveAuditAs(t, identity(mtls.AuditService), audit.ServeHTTP)
	// Only an auditor reads a recording (the policy VNC's flow creates: recording:session:*).
	authzURL := serveAs(t, identity(mtls.Authorization), http.MethodPost, "/authz/v1/check-access", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ActorRoles []string `json:"actor_roles"`
			Resource   string   `json:"resource"`
			Action     string   `json:"action"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		allowed := strings.HasPrefix(req.Resource, "recording:session:") && req.Action == "recording:session:read" && contains(req.ActorRoles, "session-auditor")
		_ = json.NewEncoder(w).Encode(map[string]any{"allowed": allowed, "decision_reason": "test policy"})
	})

	httpPort, grpcPort := freePort(t), freePort(t)
	recorderURL := "https://127.0.0.1:" + grpcPort
	video := startVideoRecorder(t, root, pkiDir, httpPort, grpcPort, dsn, store.URL, authzURL, auditURL)

	// The proxy's clients, wired exactly as cmd/rdp-vnc-proxy builds them.
	proxyIdentity := identity(mtls.RDPVNCProxy)
	auditHTTP, err := proxyIdentity.Client(mtls.Peer{URL: auditURL, Service: mtls.AuditService})
	if err != nil {
		t.Fatal(err)
	}
	recorder, err := infrastructure.NewVideoRecorderClient(proxyIdentity, recorderURL)
	if err != nil {
		t.Fatal(err)
	}
	recorder.WithInputAudit(&infrastructure.AuditHTTPClient{BaseURL: auditURL, Client: auditHTTP})
	t.Cleanup(func() { auditHTTP.CloseIdleConnections(); _ = recorder.Close() })
	waitFor(t, 60*time.Second, "the Video Recorder to be ready", video, func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return recorder.Ready(ctx) == nil
	})
	return recordingStack{identity: identity, audit: audit, video: video, recorder: recorder, recorderURL: recorderURL, grpcPort: grpcPort}
}

// gatewayRecorderReceiveBytes is what the Gateway's client of the Video Recorder receives at most
// (services/access/api-gateway/internal/infrastructure/video_recorder_grpc.go): 4 MiB of frame data
// a read may serve (ADR-0093), and the envelope around them. gRPC's default, 4 MiB, is not enough.
const gatewayRecorderReceiveBytes = 5 << 20

// auditorReader reads the recorder as the Gateway does: its identity, and its client.
func (s recordingStack) auditorReader(t *testing.T) recordingv1.VideoRecordingClient {
	t.Helper()
	gatewayTLS, err := s.identity(mtls.APIGateway).GRPCClientTLS(mtls.Peer{URL: s.recorderURL, Service: mtls.VideoRecorder})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := grpc.NewClient("127.0.0.1:"+s.grpcPort, grpc.WithTransportCredentials(credentials.NewTLS(gatewayTLS)),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(gatewayRecorderReceiveBytes)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return recordingv1.NewVideoRecordingClient(conn)
}

// recordingRead is one replay of a whole recording, and what it last saw: a wait that gives up
// says whether nothing was written, frames were written and not sealed, or a read was refused.
type recordingRead struct {
	frames   map[uint64]*recordingv1.VideoFrameData
	complete bool
	reads    int
	done     bool   // the replay reached the end of the recording, sealed
	state    string // what the replay last saw, for a wait that gives up
}

// readRecording replays the recording, segment after segment, until there is none: the last one
// says whether it is sealed.
func readRecording(ctx context.Context, reader recordingv1.VideoRecordingClient, sessionID string) recordingRead {
	got := recordingRead{frames: map[uint64]*recordingv1.VideoFrameData{}}
	for first := int64(1); ; {
		segment, err := reader.GetVideoSegment(ctx, &recordingv1.GetVideoSegmentRequest{
			SessionId: sessionID, FirstSequence: first, ActorUserId: "auditor-1", ActorRoles: []string{"session-auditor"}})
		if status.Code(err) == codes.NotFound && first > 1 {
			got.done = got.complete
			sealed := "sealed"
			if !got.complete {
				sealed = "not sealed"
			}
			got.state = fmt.Sprintf("%d frame(s) in %d read(s), %s", len(got.frames), got.reads, sealed)
			return got
		}
		if err != nil {
			got.state = fmt.Sprintf("%s at segment %d, after %d frame(s) in %d read(s): %s",
				status.Code(err), first, len(got.frames), got.reads, status.Convert(err).Message())
			return got
		}
		got.reads++
		for i, frame := range segment.GetFrames() {
			got.frames[uint64(segment.GetFirstSequence())+uint64(i)] = frame
		}
		got.complete = segment.GetComplete()
		first = segment.GetLastSequence() + 1
	}
}

// -- the RDP target ---------------------------------------------------------------------------

type recordingRDPTarget struct {
	address, pin, container, user, password, name string
	roots                                         *x509.CertPool
	// What the codec asks for: FreeRDP's server answers another size with a reactivation.
	askWidth, askHeight uint16
	keyPace             time.Duration
}

// recordingWindowsTarget is the Windows of test.env (test/integration/testdata/rdp/windows). The
// Windows workflow waits for the clone's exported rdp-ready.txt marker and its startup logoff to
// settle before this real-process recording journey starts.
func recordingWindowsTarget(t *testing.T) recordingRDPTarget {
	t.Helper()
	raw, err := os.ReadFile(os.Getenv("RDP_WINDOWS_CA_FILE"))
	if err != nil {
		t.Fatalf("RDP_WINDOWS_CA_FILE: %v", err)
	}
	target := recordingRDPTarget{address: os.Getenv("RDP_WINDOWS_ADDRESS"), pin: os.Getenv("RDP_WINDOWS_PIN"),
		user: os.Getenv("RDP_WINDOWS_USER"), password: windowsCredentialForTest(t), name: os.Getenv("RDP_WINDOWS_SERVER_NAME"),
		roots: x509.NewCertPool(), askWidth: 1280, askHeight: 800, keyPace: 50 * time.Millisecond}
	if !target.roots.AppendCertsFromPEM(raw) || target.address == "" || target.pin == "" || target.user == "" || target.password == "" || target.name == "" {
		t.Fatal("RDP_WINDOWS_ADDRESS, _USER, _PASSWORD, _PIN, _SERVER_NAME and _CA_FILE are all needed")
	}
	return target
}

func startRecordingRDPTarget(t *testing.T, root string) recordingRDPTarget {
	t.Helper()
	const image = "openbastion-test-freerdp:latest"
	if out, err := exec.Command("docker", "build", "-q", "-t", image, filepath.Join(root, "test", "integration", "testdata", "rdp", "freerdp")).CombinedOutput(); err != nil {
		t.Fatalf("docker build: %v\n%s", err, out)
	}
	container := fmt.Sprintf("ob-rdp-recording-%d", os.Getpid())
	if out, err := exec.Command("docker", "run", "-d", "--rm", "--name", container, "-p", "127.0.0.1::3389",
		"-e", "RDP_USER="+recordingRDPUser, "-e", "RDP_PASSWORD="+recordingRDPPassword, "-e", "RDP_DISPLAY=resizable", image).CombinedOutput(); err != nil {
		t.Fatalf("docker run: %v\n%s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", container).Run() })
	port, err := exec.Command("docker", "port", container, "3389/tcp").Output()
	if err != nil {
		t.Fatalf("docker port: %v", err)
	}
	target := recordingRDPTarget{address: strings.TrimSpace(strings.Split(string(port), "\n")[0]), container: container,
		user: recordingRDPUser, password: recordingRDPPassword, name: recordingRDPName, askWidth: 1024, askHeight: 768}
	deadline := time.Now().Add(30 * time.Second)
	for {
		raw, err := exec.Command("docker", "exec", container, "sh", "-c", "grep -qs :0D3D /proc/net/tcp /proc/net/tcp6 && cat ~/.config/freerdp/shadow/shadow.crt").Output()
		if block, _ := pem.Decode(raw); err == nil && block != nil {
			sum := sha256.Sum256(block.Bytes)
			target.pin = hex.EncodeToString(sum[:])
			target.roots = x509.NewCertPool()
			target.roots.AppendCertsFromPEM(raw)
			return target
		}
		if time.Now().After(deadline) {
			logs, _ := exec.Command("docker", "logs", container).CombinedOutput()
			t.Fatalf("the target did not start: %s", logs)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

type recordingVault struct{ fetched proxycore.Fetched }

func (v recordingVault) FetchCredential(context.Context, string, string) (proxycore.Fetched, error) {
	f := v.fetched
	f.Material = append([]byte(nil), v.fetched.Material...)
	return f, nil
}

// -- the Video Recorder, its own process --------------------------------------------------------

type recorderProcess struct{ out *lockedBuffer }

func startVideoRecorder(t *testing.T, root, pkiDir, httpPort, grpcPort, dsn, s3URL, authzURL, auditURL string) *recorderProcess {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "video-recorder")
	build := exec.Command("go", "build", "-o", bin, "./services/recording-audit/video-recorder/cmd/video-recorder")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the Video Recorder: %v\n%s", err, out)
	}
	cmd := exec.Command(bin)
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"),
		"PORT=" + httpPort, "GRPC_PORT=" + grpcPort, "DATABASE_URL=" + dsn,
		"INTERNAL_TLS=required", "TLS_TRUST_DOMAIN=" + recordingTrustDomain,
		"TLS_CERT_FILE=" + pki.CertFile(pkiDir, mtls.VideoRecorder), "TLS_KEY_FILE=" + pki.KeyFile(pkiDir, mtls.VideoRecorder),
		"TLS_CA_FILE=" + pki.CAFile(pkiDir),
		"VIDEO_RECORDER_KMS_KEY_HEX=" + strings.Repeat("ab", 32),
		"S3_ENDPOINT=" + s3URL, "S3_BUCKET=screens", "S3_ACCESS_KEY=test", "S3_SECRET_KEY=test-secret", "S3_CREATE_BUCKET=true",
		"AUTHORIZATION_URL=" + authzURL, "AUDIT_URL=" + auditURL,
	}
	// An S3 over TLS (ADR-0090, lot A: the cost of TLS to the object store) is trusted through
	// RECORDER_MEASURE_S3_CA_FILE; plain HTTP, the test's own store, has to be allowed by name.
	if strings.HasPrefix(s3URL, "https://") {
		cmd.Env = append(cmd.Env, "S3_CA_FILE="+os.Getenv("RECORDER_MEASURE_S3_CA_FILE"))
	} else {
		cmd.Env = append(cmd.Env, "S3_ALLOW_HTTP=true")
	}
	p := &recorderProcess{out: &lockedBuffer{}}
	cmd.Stdout, cmd.Stderr = p.out, p.out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("video-recorder:\n%s", p.out.String())
		}
	})
	return p
}

// serveAuditAs models the Audit Service routes the Video Recorder needs:
// event ingestion, durable recording checkpoints, checkpoint verification and readiness.
// Keep the route policy exact; the test spy must not behave like an unrestricted server.
func serveAuditAs(t *testing.T, rt *mtls.Runtime, emit http.HandlerFunc) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/audit/v1/emit-event", emit)
	mux.HandleFunc("/audit/v1/recording-checkpoints", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"event_id": "checkpoint-test-event"})
	})
	mux.HandleFunc("/audit/v1/recording-checkpoints/verify", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	rules := []mtls.Rule{
		{Method: http.MethodPost, Path: "/audit/v1/emit-event", Callers: []string{mtls.RDPVNCProxy, mtls.VideoRecorder}},
		{Method: http.MethodPost, Path: "/audit/v1/recording-checkpoints", Callers: []string{mtls.VideoRecorder}},
		{Method: http.MethodPost, Path: "/audit/v1/recording-checkpoints/verify", Callers: []string{mtls.VideoRecorder}},
		{Method: http.MethodGet, Path: "/readyz", Callers: []string{mtls.VideoRecorder}},
	}
	server := rt.Server(listener.Addr().String(), mux, rules)
	go func() { _ = server.ServeTLS(listener, "", "") }()
	t.Cleanup(func() { _ = server.Close() })
	return "https://" + listener.Addr().String()
}

// serveAs serves one route under service's identity, to callers the recorder is: mutual TLS, as
// the real service would.
func serveAs(t *testing.T, rt *mtls.Runtime, method, path string, handler http.HandlerFunc) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc(path, handler)
	server := rt.Server(listener.Addr().String(), mux, []mtls.Rule{{Method: method, Path: path, Callers: []string{mtls.VideoRecorder}}})
	go func() { _ = server.ServeTLS(listener, "", "") }()
	t.Cleanup(func() { _ = server.Close() })
	return "https://" + listener.Addr().String()
}

type recordingAuditSpy struct {
	mu     sync.Mutex
	events []string
}

func (a *recordingAuditSpy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var event struct {
		ActorID    string `json:"actor_id"`
		Action     string `json:"action"`
		ResourceID string `json:"resource_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&event)
	a.mu.Lock()
	a.events = append(a.events, event.ActorID+" "+event.Action+" "+event.ResourceID)
	a.mu.Unlock()
	_ = json.NewEncoder(w).Encode(map[string]string{"event_id": "evt-" + strconv.Itoa(len(a.events))})
}

func (a *recordingAuditSpy) saw(actor, sessionID string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, event := range a.events {
		if strings.HasPrefix(event, actor+" ") && strings.HasSuffix(event, " "+sessionID) {
			return true
		}
	}
	return false
}

// -- an S3 endpoint of the size the Video Recorder needs (as test/integration's) -----------------

type recordingObjectStore struct {
	URL     string
	mu      sync.Mutex
	objects map[string][]byte
}

func newRecordingObjectStore(t *testing.T) *recordingObjectStore {
	t.Helper()
	store := &recordingObjectStore{objects: map[string][]byte{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/")
		isBucket := !strings.Contains(strings.TrimSuffix(key, "/"), "/")
		switch {
		case r.URL.Query().Has("versioning"):
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, `<VersioningConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Status>Enabled</Status></VersioningConfiguration>`)
		case r.URL.Query().Has("object-lock"):
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, `<ObjectLockConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><ObjectLockEnabled>Enabled</ObjectLockEnabled><Rule><DefaultRetention><Mode>COMPLIANCE</Mode><Days>365</Days></DefaultRetention></Rule></ObjectLockConfiguration>`)
		case r.URL.Query().Has("location"):
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, `<LocationConstraint xmlns="http://s3.amazonaws.com/doc/2006-03-01/"></LocationConstraint>`)
		case isBucket:
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			if strings.HasPrefix(r.Header.Get("X-Amz-Content-Sha256"), "STREAMING-") {
				body = decodeChunked(t, body)
			}
			store.mu.Lock()
			store.objects[key] = body
			store.mu.Unlock()
			w.Header().Set("x-amz-version-id", "fake-version-1")
			w.Header().Set("ETag", `"`+hex.EncodeToString(sha256.New().Sum(body)[:16])+`"`)
		case r.Method == http.MethodGet || r.Method == http.MethodHead:
			store.mu.Lock()
			body, ok := store.objects[key]
			store.mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("ETag", `"fake"`)
			w.Header().Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
			w.Header().Set("Accept-Ranges", "bytes")
			http.ServeContent(w, r, "", time.Now(), bytes.NewReader(body))
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(srv.Close)
	store.URL = srv.URL
	return store
}

// decodeChunked undoes the aws-chunked framing a signed S3 client puts around a body over HTTP.
func decodeChunked(t *testing.T, framed []byte) []byte {
	var out []byte
	for {
		line, rest, ok := bytes.Cut(framed, []byte("\r\n"))
		if !ok {
			t.Errorf("aws-chunked: no chunk header in %d bytes", len(framed))
			return out
		}
		sizeField, _, _ := bytes.Cut(line, []byte(";"))
		size, err := strconv.ParseUint(string(sizeField), 16, 32)
		if err != nil || uint64(len(rest)) < size {
			t.Errorf("aws-chunked: chunk header %q over %d bytes", line, len(rest))
			return out
		}
		if size == 0 {
			return out
		}
		out = append(out, rest[:size]...)
		framed = bytes.TrimPrefix(rest[size:], []byte("\r\n"))
	}
}

// -- small things --------------------------------------------------------------------------------

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// freePort is a port for a process that starts later. It is below the ports the kernel hands out by
// itself: one of those can be taken by any outgoing connection before the process listens.
func freePort(t *testing.T) string {
	t.Helper()
	for range 100 {
		port := strconv.Itoa(22000 + mathrand.IntN(10000))
		if l, err := net.Listen("tcp", ":"+port); err == nil { // on every address, as the process does
			_ = l.Close()
			return port
		}
	}
	t.Fatal("no free port")
	return ""
}

func TestFreePort_IsNotOneTheKernelHandsOut(t *testing.T) {
	for range 200 {
		port, err := strconv.Atoi(freePort(t))
		if err != nil || port < 22000 || port >= 32000 {
			t.Fatalf("port %d, %v", port, err)
		}
	}
}

func waitFor(t *testing.T, limit time.Duration, what string, p *recorderProcess, ok func() bool) {
	t.Helper()
	waitForState(t, limit, what, p, func() (bool, string) { return ok(), "" })
}

// waitForState waits as waitFor does, and says, when it gives up, the last state it saw.
func waitForState(t *testing.T, limit time.Duration, what string, p *recorderProcess, ok func() (bool, string)) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for {
		done, state := ok()
		if done {
			return
		}
		if time.Now().After(deadline) {
			if state != "" {
				state = "; last state: " + state
			}
			t.Fatalf("waited %s for %s%s\n%s", limit, what, state, p.out.String())
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func contains(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}
