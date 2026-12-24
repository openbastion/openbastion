package infrastructure

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/screenstream"
	recordingv1 "github.com/openbastion/openbastion/proto/recording/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type videoRecorderTestAudit struct {
	events []proxycore.ScreenInputEvidence
	err    error
}

func (a *videoRecorderTestAudit) AuditScreenInput(_ context.Context, evidence proxycore.ScreenInputEvidence) error {
	a.events = append(a.events, evidence)
	return a.err
}

type videoRecorderTestServer struct {
	recordingv1.UnimplementedVideoRecordingServer
	mu                  sync.Mutex
	ready               bool
	ackOffset           int64
	frames              []uint64
	codecs              []string
	data                [][]byte
	complete            bool
	events              []*recordingv1.RecordVideoEventRequest
	streamErr           error
	streamErrAfterFrame error
}

func (s *videoRecorderTestServer) CheckReadiness(context.Context, *recordingv1.CheckVideoRecorderReadinessRequest) (*recordingv1.CheckVideoRecorderReadinessResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return &recordingv1.CheckVideoRecorderReadinessResponse{Ready: s.ready}, nil
}

func (s *videoRecorderTestServer) RecordVideoEvent(_ context.Context, request *recordingv1.RecordVideoEventRequest) (*recordingv1.RecordVideoEventResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, proto.Clone(request).(*recordingv1.RecordVideoEventRequest))
	return &recordingv1.RecordVideoEventResponse{EventId: request.GetEventId(), OccurredAt: timestamppb.New(time.Now().UTC())}, nil
}

func (s *videoRecorderTestServer) StreamVideoSegments(stream grpc.BidiStreamingServer[recordingv1.VideoSegment, recordingv1.VideoSegmentAck]) error {
	if s.streamErr != nil {
		return s.streamErr
	}
	var sessionID string
	var through int64
	terminal := false
	for {
		message, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			if !terminal {
				return status.Error(codes.FailedPrecondition, "terminal marker required")
			}
			return nil
		}
		if err != nil {
			return err
		}
		if sessionID == "" {
			sessionID = message.GetSessionId()
		} else if message.GetSessionId() != sessionID {
			return status.Error(codes.InvalidArgument, "session changed")
		}
		if message.GetTerminal() {
			if message.GetTerminalThroughSequence() != through {
				return status.Error(codes.FailedPrecondition, "terminal sequence mismatch")
			}
			terminal = true
			s.mu.Lock()
			s.complete = true
			s.mu.Unlock()
			if err := stream.Send(&recordingv1.VideoSegmentAck{SessionId: sessionID, ThroughSequence: through, Complete: true}); err != nil {
				return err
			}
			continue
		}
		if terminal || message.GetFirstSequence() != through+1 || message.GetLastSequence() != message.GetFirstSequence() || len(message.GetFrames()) != 1 {
			return status.Error(codes.InvalidArgument, "invalid frame segment")
		}
		through = message.GetLastSequence()
		s.mu.Lock()
		s.frames = append(s.frames, uint64(through))
		s.codecs = append(s.codecs, message.GetFrames()[0].GetCodec())
		s.data = append(s.data, message.GetFrames()[0].GetFrameData())
		ackOffset := s.ackOffset
		s.mu.Unlock()
		if err := stream.Send(&recordingv1.VideoSegmentAck{SessionId: sessionID, ThroughSequence: through + ackOffset}); err != nil {
			return err
		}
		if s.streamErrAfterFrame != nil {
			return s.streamErrAfterFrame
		}
	}
}

func newVideoRecorderTestClient(t *testing.T, server *videoRecorderTestServer) *VideoRecorderClient {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	grpcServer := grpc.NewServer()
	recordingv1.RegisterVideoRecordingServer(grpcServer, server)
	go func() { _ = grpcServer.Serve(listener) }()
	t.Cleanup(grpcServer.Stop)

	conn, err := grpc.NewClient("passthrough:///video-recorder",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.MaxCallSendMsgSize(maxVideoRecorderMessageBytes), grpc.MaxCallRecvMsgSize(maxVideoRecorderMessageBytes)),
	)
	if err != nil {
		t.Fatal(err)
	}
	client := &VideoRecorderClient{
		client:  recordingv1.NewVideoRecordingClient(conn),
		conn:    conn,
		streams: make(map[string]*videoRecordingStream),
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func testScreenFrame(t *testing.T, sequence uint64) screenstream.Message {
	t.Helper()
	var encoded bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 20, G: 30, B: 40, A: 255})
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	return screenstream.Message{
		Type: screenstream.TypeFrame, Sequence: sequence, Timestamp: time.Date(2026, 11, 3, 14, 0, int(sequence), 0, time.UTC),
		Width: 1, Height: 1, PNG: encoded.Bytes(),
	}
}

func TestNewVideoRecorderClientRequiresAnExplicitTLSModeAndOrigin(t *testing.T) {
	if _, err := NewVideoRecorderClient(nil, "http://127.0.0.1:8081"); err == nil {
		t.Fatal("nil mTLS runtime accepted")
	}
	runtime, err := mtls.SetupWith(mtls.RDPVNCProxy, mtls.Settings{Mode: mtls.Disabled})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewVideoRecorderClient(runtime, "https://127.0.0.1:8081"); err == nil {
		t.Fatal("HTTPS endpoint accepted with INTERNAL_TLS=disabled")
	}
	for _, endpoint := range []string{
		"http://user@127.0.0.1:8081",
		"http://127.0.0.1:8081/path",
		"http://127.0.0.1:8081?token=secret",
	} {
		if _, err := NewVideoRecorderClient(runtime, endpoint); err == nil {
			t.Fatalf("non-origin Video Recorder endpoint accepted: %q", endpoint)
		}
	}
	client, err := NewVideoRecorderClient(runtime, "http://127.0.0.1:8081")
	if err != nil {
		t.Fatalf("valid development endpoint rejected: %v", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestVideoRecorderPersistsOnlyAttributedInputMetadata(t *testing.T) {
	server := &videoRecorderTestServer{ready: true}
	client := newVideoRecorderTestClient(t, server).WithInputAudit(&videoRecorderTestAudit{})
	evidence := proxycore.ScreenInputEvidence{SessionID: "session-input", Protocol: "rdp", AccountID: "account-1", ActorKind: "administrator", ActorUserID: "admin-1", TakeoverRequestID: "tak_123", TakeoverMode: "exclusive", Sequence: 7, Kind: "key", SHA256: strings.Repeat("a", 64)}
	if err := client.RecordScreenInput(context.Background(), evidence); err != nil {
		t.Fatalf("RecordScreenInput: %v", err)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.events) != 1 {
		t.Fatalf("events=%d, want 1", len(server.events))
	}
	event := server.events[0]
	if event.GetEventType() != "screen_input" || event.GetSource() != "administrator" || event.GetActorUserId() != "admin-1" || event.GetTakeoverRequestId() != "tak_123" || event.GetInputSequence() != 7 || event.GetInputKind() != "key" || event.GetInputSha256() != evidence.SHA256 || event.GetTakeoverMode() != "exclusive" {
		t.Fatalf("attribution not persisted: %+v", event)
	}
}

func TestVideoRecorderClientAcknowledgesPersistedFramesAndSeals(t *testing.T) {
	server := &videoRecorderTestServer{ready: true}
	client := newVideoRecorderTestClient(t, server)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if err := client.Ready(ctx); err != nil {
		t.Fatalf("Ready: %v", err)
	}
	ack, err := client.Record(ctx, "session-vnc-1", testScreenFrame(t, 1))
	if err != nil || ack != 1 {
		t.Fatalf("Record = %d, %v; want sequence 1 acknowledged", ack, err)
	}
	if err := client.Seal(ctx, "session-vnc-1", ack); err != nil {
		t.Fatalf("Seal: %v", err)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.frames) != 1 || server.frames[0] != 1 || !server.complete {
		t.Fatalf("recorder did not receive the frame and terminal marker: frames=%v complete=%v", server.frames, server.complete)
	}
}

func TestVideoRecorderClientPreservesFrameStreamFailure(t *testing.T) {
	want := status.Error(codes.FailedPrecondition, "video stream rejected")
	client := newVideoRecorderTestClient(t, &videoRecorderTestServer{ready: true, streamErr: want})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := client.Record(ctx, "session-vnc-stream-error", testScreenFrame(t, 1))
	if status.Code(err) != codes.FailedPrecondition || !strings.Contains(err.Error(), "video stream rejected") {
		t.Fatalf("Record error = %v, want the original gRPC stream failure", err)
	}
}

func TestVideoRecorderClientPreservesServerStatusAfterSendReturnsEOF(t *testing.T) {
	want := status.Error(codes.FailedPrecondition, "recording stream closed unexpectedly")
	client := newVideoRecorderTestClient(t, &videoRecorderTestServer{ready: true, streamErrAfterFrame: want})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := client.Record(ctx, "session-vnc-send-eof", testScreenFrame(t, 1)); err != nil {
		t.Fatalf("first Record: %v", err)
	}
	_, err := client.Record(ctx, "session-vnc-send-eof", testScreenFrame(t, 2))
	if status.Code(err) != codes.FailedPrecondition || !strings.Contains(err.Error(), "recording stream closed unexpectedly") {
		t.Fatalf("second Record error = %v, want the original server status after Send EOF", err)
	}
}

func TestVideoRecorderClientRefusesUnreadyRecorder(t *testing.T) {
	client := newVideoRecorderTestClient(t, &videoRecorderTestServer{ready: false})
	if err := client.Ready(context.Background()); !errors.Is(err, ErrVideoRecorderUnavailable) {
		t.Fatalf("Ready with unready recorder = %v, want ErrVideoRecorderUnavailable", err)
	}
}

func TestVideoRecorderClientRejectsAmbiguousAcknowledgementAndDoesNotSeal(t *testing.T) {
	server := &videoRecorderTestServer{ready: true, ackOffset: 1}
	client := newVideoRecorderTestClient(t, server)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := client.Record(ctx, "session-vnc-ambiguous", testScreenFrame(t, 1)); !errors.Is(err, ErrVideoRecorderProtocol) {
		t.Fatalf("Record with wrong sequence acknowledgement = %v, want ErrVideoRecorderProtocol", err)
	}
	if err := client.Seal(ctx, "session-vnc-ambiguous", 0); err == nil {
		t.Fatal("Seal claimed success after an ambiguous frame acknowledgement")
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if server.complete {
		t.Fatal("recording marked complete after the acknowledged sequence was ambiguous")
	}
}

func TestVideoRecorderClientRejectsInvalidSessionID(t *testing.T) {
	client := newVideoRecorderTestClient(t, &videoRecorderTestServer{ready: true})
	for _, sessionID := range []string{"", "session\nforged", string(bytes.Repeat([]byte{'x'}, maxVideoSessionIDBytes+1))} {
		if _, err := client.Record(context.Background(), sessionID, testScreenFrame(t, 1)); !errors.Is(err, ErrVideoRecorderProtocol) {
			t.Fatalf("Record with invalid session id %q = %v, want ErrVideoRecorderProtocol", sessionID, err)
		}
	}
}

func TestVideoRecorderClientRejectsSequenceGap(t *testing.T) {
	client := newVideoRecorderTestClient(t, &videoRecorderTestServer{ready: true})
	if _, err := client.Record(context.Background(), "session-vnc-gap", testScreenFrame(t, 2)); !errors.Is(err, ErrVideoRecorderProtocol) {
		t.Fatalf("Record sequence gap = %v, want ErrVideoRecorderProtocol", err)
	}
}

// A partial frame goes to the Recorder as the operator receives it: its FRAME_DELTA message, under
// codec png-delta-v1; a key frame stays its PNG (ADR-0092 §5).
func TestVideoRecorderClientSendsPartialFramesAsTheyAreShown(t *testing.T) {
	server := &videoRecorderTestServer{ready: true}
	client := newVideoRecorderTestClient(t, server)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	key := testScreenFrame(t, 1)
	if _, err := client.Record(ctx, "session-vnc-1", key); err != nil {
		t.Fatal(err)
	}
	delta := screenstream.Message{Type: screenstream.TypeFrameDelta, Sequence: 2, Timestamp: key.Timestamp.Add(time.Millisecond),
		Width: key.Width, Height: key.Height, Rects: []screenstream.Rect{{Width: 1, Height: 1, PNG: key.PNG}}}
	if ack, err := client.Record(ctx, "session-vnc-1", delta); err != nil || ack != 2 {
		t.Fatalf("Record of a partial frame = %d, %v", ack, err)
	}
	wire, err := screenstream.Encode(delta)
	if err != nil {
		t.Fatal(err)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.codecs) != 2 || server.codecs[0] != "png" || server.codecs[1] != "png-delta-v1" {
		t.Fatalf("codecs %v", server.codecs)
	}
	if !bytes.Equal(server.data[0], key.PNG) || !bytes.Equal(server.data[1], wire) {
		t.Fatal("the Recorder did not get the key frame's PNG and the partial frame's message")
	}
}

// A clipboard text goes to the Recorder as its CLIPBOARD message, under codec clipboard-text-v1, in
// the sequence of the frames (ADR-0096 §4).
func TestVideoRecorderClientSendsClipboardTextsInTheSequence(t *testing.T) {
	server := &videoRecorderTestServer{ready: true}
	client := newVideoRecorderTestClient(t, server)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	key := testScreenFrame(t, 1)
	if _, err := client.Record(ctx, "session-rdp-1", key); err != nil {
		t.Fatal(err)
	}
	clip := screenstream.Message{Type: screenstream.TypeClipboard, Sequence: 2, Timestamp: key.Timestamp.Add(time.Millisecond),
		Direction: screenstream.ClipboardToTarget, ClipboardText: "pasted é"}
	if ack, err := client.Record(ctx, "session-rdp-1", clip); err != nil || ack != 2 {
		t.Fatalf("Record of a clipboard text = %d, %v", ack, err)
	}
	wire, err := screenstream.Encode(clip)
	if err != nil {
		t.Fatal(err)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.codecs) != 2 || server.codecs[1] != "clipboard-text-v1" || !bytes.Equal(server.data[1], wire) {
		t.Fatalf("codecs %v: the Recorder did not get the clipboard text's message", server.codecs)
	}
}

func TestVideoRecorderRecordsVaultOnlySecretInjectionMarkerAndWaitsForAck(t *testing.T) {
	server := &videoRecorderTestServer{ready: true}
	client := newVideoRecorderTestClient(t, server)
	if err := client.RecordSecretInput(context.Background(), proxycore.SecretInputEvidence{
		SessionID: "session-1", Protocol: "vnc", Source: proxycore.SecretInputVault, AccountID: "account-1",
		InjectionID: "0123456789abcdef0123456789abcdef",
	}); err != nil {
		t.Fatalf("RecordSecretInput: %v", err)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.events) != 1 {
		t.Fatalf("recorded events = %d, want 1", len(server.events))
	}
	event := server.events[0]
	if event.GetEventId() != "0123456789abcdef0123456789abcdef" || event.GetSessionId() != "session-1" || event.GetEventType() != "secret_injection_started" || event.GetProtocol() != "vnc" || event.GetSource() != "vault" || event.GetAccountId() != "account-1" {
		t.Fatalf("unexpected marker: %+v", event)
	}
}

// An operator's marker without its size and salted fingerprint (ADR-0133) is refused.
func TestVideoRecorderRejectsAnOperatorMarkerWithoutItsFingerprint(t *testing.T) {
	server := &videoRecorderTestServer{ready: true}
	client := newVideoRecorderTestClient(t, server)
	err := client.RecordSecretInput(context.Background(), proxycore.SecretInputEvidence{
		SessionID: "session-1", Protocol: "rdp", Source: proxycore.SecretInputOperator, AccountID: "account-1",
		InjectionID: "0123456789abcdef0123456789abcdef",
	})
	if !errors.Is(err, ErrVideoRecorderProtocol) {
		t.Fatalf("operator marker error = %v, want protocol refusal", err)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.events) != 0 {
		t.Fatalf("non-Vault source produced %d events", len(server.events))
	}
}

// ADR-0133: an operator's password leaves its size and salted fingerprint in the marker, never its
// text; the event type and source say it is the operator's.
func TestVideoRecorderRecordsAnOperatorPasteMarker(t *testing.T) {
	server := &videoRecorderTestServer{ready: true}
	client := newVideoRecorderTestClient(t, server)
	salt, sum := strings.Repeat("a", 32), strings.Repeat("b", 64)
	if err := client.RecordSecretInput(context.Background(), proxycore.SecretInputEvidence{
		SessionID: "session-1", Protocol: "rdp", Source: proxycore.SecretInputOperator, AccountID: "account-1",
		InjectionID: "0123456789abcdef0123456789abcdef", Length: 12, SHA256: sum, Salt: salt,
	}); err != nil {
		t.Fatalf("RecordSecretInput: %v", err)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	event := server.events[0]
	if event.GetEventType() != "secret_paste_started" || event.GetSource() != "operator" || event.GetPasteBytes() != 12 ||
		event.GetPasteSalt() != salt || event.GetPasteSha256() != sum || event.GetAccountId() != "account-1" {
		t.Fatalf("unexpected marker: %+v", event)
	}
}

func TestVideoRecorderDoesNotPersistInputWhenAuditIsUnavailable(t *testing.T) {
	server := &videoRecorderTestServer{ready: true}
	audit := &videoRecorderTestAudit{err: errors.New("audit unavailable")}
	client := newVideoRecorderTestClient(t, server).WithInputAudit(audit)
	evidence := proxycore.ScreenInputEvidence{SessionID: "session-input", Protocol: "vnc", AccountID: "account-1", ActorKind: "requester", ActorUserID: "requester-1", Sequence: 1, Kind: "key", SHA256: strings.Repeat("b", 64)}
	if err := client.RecordScreenInput(context.Background(), evidence); !errors.Is(err, ErrVideoRecorderUnavailable) {
		t.Fatalf("error=%v", err)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.events) != 0 {
		t.Fatalf("recorder persisted %d events without audit acknowledgement", len(server.events))
	}
}
