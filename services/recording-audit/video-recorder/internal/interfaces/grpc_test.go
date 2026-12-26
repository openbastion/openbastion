package interfaces

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
	recordingv1 "github.com/openbastion/openbastion/proto/recording/v1"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/infrastructure"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	grpcpeer "google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestGRPCErrorPreservesRequestCancellation(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want codes.Code
	}{
		{err: context.Canceled, want: codes.Canceled},
		{err: context.DeadlineExceeded, want: codes.DeadlineExceeded},
	} {
		if got := status.Code(grpcError(tc.err)); got != tc.want {
			t.Errorf("grpcError(%v) status = %s, want %s", tc.err, got, tc.want)
		}
	}
}

type grpcObjects struct {
	values map[string][]byte
	err    error
}

func (s *grpcObjects) Put(_ context.Context, key string, value []byte) (string, error) {
	if s.err != nil {
		return "", s.err
	}
	s.values[key] = append([]byte(nil), value...)
	return "grpc-test-version", nil
}

func (s *grpcObjects) Get(_ context.Context, key, versionID string) ([]byte, error) {
	if s.err != nil {
		return nil, s.err
	}
	if versionID != "grpc-test-version" {
		return nil, errors.New("object version missing")
	}
	value, ok := s.values[key]
	if !ok {
		return nil, errors.New("object missing")
	}
	return append([]byte(nil), value...), nil
}

func (*grpcObjects) Ready(context.Context) error { return nil }

type grpcAuthz struct{}

func (grpcAuthz) CheckAccess(context.Context, []string, string, string) (bool, string, error) {
	return true, "", nil
}

type grpcAudit struct{}

func (grpcAudit) EmitEvent(context.Context, string, string, string, string, bool, map[string]string) error {
	return nil
}

func newGRPCTestService(t *testing.T, objects *grpcObjects) (*application.RecorderService, *infrastructure.MemoryStore) {
	t.Helper()
	store := infrastructure.NewMemoryStore()
	key, err := infrastructure.NewLocalKEKFromHexKey("abababababababababababababababababababababababababababababababab")
	if err != nil {
		t.Fatal(err)
	}
	return application.NewRecorderService(store, objects, key, grpcAuthz{}, grpcAudit{}), store
}

func testFrame() *recordingv1.VideoFrameData {
	var encoded bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 1, G: 2, B: 3, A: 255})
	if err := png.Encode(&encoded, img); err != nil {
		panic(err)
	}
	return &recordingv1.VideoFrameData{
		Ts:        timestamppb.New(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)),
		FrameData: encoded.Bytes(), Codec: "png",
	}
}

func TestStreamVideoSegmentsAcknowledgesOnlyPersistedSegmentsAndTerminalMarker(t *testing.T) {
	objects := &grpcObjects{values: make(map[string][]byte)}
	svc, store := newGRPCTestService(t, objects)
	server := NewGRPCServer(svc, nil)
	listener := bufconn.Listen(1 << 20)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	conn, err := grpc.NewClient("passthrough:///video-recorder",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	client := recordingv1.NewVideoRecordingClient(conn)
	stream, err := client.StreamVideoSegments(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	if err := stream.Send(&recordingv1.VideoSegment{
		SessionId: "session-1", FirstSequence: 1, LastSequence: 1,
		Frames: []*recordingv1.VideoFrameData{testFrame()},
	}); err != nil {
		t.Fatal(err)
	}
	ack, err := stream.Recv()
	if err != nil || ack.GetThroughSequence() != 1 || ack.GetComplete() {
		t.Fatalf("segment ack: %+v, %v", ack, err)
	}
	if len(objects.values) != 1 {
		t.Fatalf("segment was acknowledged without one persisted encrypted object: %d", len(objects.values))
	}

	if err := stream.Send(&recordingv1.VideoSegment{
		SessionId: "session-1", Terminal: true, TerminalThroughSequence: 1,
	}); err != nil {
		t.Fatal(err)
	}
	ack, err = stream.Recv()
	if err != nil || ack.GetThroughSequence() != 1 || !ack.GetComplete() {
		t.Fatalf("terminal ack: %+v, %v", ack, err)
	}
	if err := stream.CloseSend(); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("completed stream returned %v, want EOF", err)
	}

	stored, err := store.GetSegment(context.Background(), "session-1", 1)
	if err != nil || !stored.Complete {
		t.Fatalf("recording not durably complete: %+v err=%v", stored, err)
	}
}

func TestStreamEndWithoutTerminalMarkerLeavesRecordingIncomplete(t *testing.T) {
	objects := &grpcObjects{values: make(map[string][]byte)}
	svc, store := newGRPCTestService(t, objects)
	server := NewGRPCServer(svc, nil)
	listener := bufconn.Listen(1 << 20)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	conn, err := grpc.NewClient("passthrough:///video-recorder",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	stream, err := recordingv1.NewVideoRecordingClient(conn).StreamVideoSegments(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&recordingv1.VideoSegment{
		SessionId: "session-incomplete", FirstSequence: 1, LastSequence: 1,
		Frames: []*recordingv1.VideoFrameData{testFrame()},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Recv(); err != nil {
		t.Fatal(err)
	}
	if err := stream.CloseSend(); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Recv(); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("stream without terminal marker returned %v, want FailedPrecondition", err)
	}
	stored, err := store.GetSegment(context.Background(), "session-incomplete", 1)
	if err != nil || stored.Complete {
		t.Fatalf("unmarked stream should stay incomplete: %+v err=%v", stored, err)
	}
}

func TestGRPCCallerRulesAuthorizeOnlyExpectedServiceIdentities(t *testing.T) {
	runtime, certs := testRuntimeAndCertificates(t)
	tests := []struct {
		name, identity, method string
		wantCode               codes.Code
		wantCaller             string
	}{
		{"RDP/VNC proxy ingests", mtls.RDPVNCProxy, "/openbastion.recording.v1.VideoRecording/StreamVideoSegments", codes.OK, mtls.RDPVNCProxy},
		{"Gateway cannot ingest", mtls.APIGateway, "/openbastion.recording.v1.VideoRecording/StreamVideoSegments", codes.PermissionDenied, ""},
		{"Gateway can read", mtls.APIGateway, "/openbastion.recording.v1.VideoRecording/GetVideoSegment", codes.OK, mtls.APIGateway},
		{"RDP/VNC proxy cannot read", mtls.RDPVNCProxy, "/openbastion.recording.v1.VideoRecording/GetVideoSegment", codes.PermissionDenied, ""},
		{"Agent cannot ingest", "agent", "/openbastion.recording.v1.VideoRecording/StreamVideoSegments", codes.PermissionDenied, ""},
		{"Agent cannot read", "agent", "/openbastion.recording.v1.VideoRecording/GetVideoSegment", codes.PermissionDenied, ""},
		{"Agent cannot probe recorder", "agent", "/openbastion.recording.v1.VideoRecording/CheckReadiness", codes.PermissionDenied, ""},
		{"unknown method denied", mtls.RDPVNCProxy, "/openbastion.recording.v1.VideoRecording/Unknown", codes.PermissionDenied, ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			leaf := certs[test.identity]
			ctx := grpcpeer.NewContext(context.Background(), &grpcpeer.Peer{AuthInfo: credentials.TLSInfo{
				State: tls.ConnectionState{
					PeerCertificates: []*x509.Certificate{leaf.Cert},
					VerifiedChains:   [][]*x509.Certificate{{leaf.Cert}},
				},
			}})
			caller, err := authenticatedCaller(ctx, test.method, GRPCCallerRules(), runtime)
			if status.Code(err) != test.wantCode || caller != test.wantCaller {
				t.Fatalf("authenticatedCaller = %q, %v; want %q and %s", caller, err, test.wantCaller, test.wantCode)
			}
		})
	}
}

func testRuntimeAndCertificates(t *testing.T) (*mtls.Runtime, map[string]*pki.Leaf) {
	t.Helper()
	const trustDomain = "openbastion.local"
	ca, err := pki.NewCA(trustDomain, time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	serviceLeaf, err := ca.Issue(mtls.VideoRecorder, pki.IssueOptions{})
	if err != nil {
		t.Fatal(err)
	}
	serviceDir := filepath.Join(dir, mtls.VideoRecorder)
	if err := os.MkdirAll(serviceDir, 0o700); err != nil {
		t.Fatal(err)
	}
	certPath, keyPath, caPath := filepath.Join(serviceDir, "cert.pem"), filepath.Join(serviceDir, "key.pem"), filepath.Join(dir, "ca.pem")
	for path, content := range map[string][]byte{
		certPath: serviceLeaf.CertPEM, keyPath: serviceLeaf.KeyPEM, caPath: ca.CertPEM(),
	} {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runtime, err := mtls.SetupWith(mtls.VideoRecorder, mtls.Settings{
		Mode: mtls.Required, CertFile: certPath, KeyFile: keyPath, CAFile: caPath, TrustDomain: trustDomain,
	})
	if err != nil {
		t.Fatal(err)
	}
	leaves := make(map[string]*pki.Leaf)
	for _, identity := range []string{mtls.RDPVNCProxy, mtls.APIGateway, "agent"} {
		leaf, err := ca.Issue(identity, pki.IssueOptions{})
		if err != nil {
			t.Fatal(err)
		}
		leaves[identity] = leaf
	}
	return runtime, leaves
}

func TestGRPCCallerRejectsCertificateFromWrongTrustDomain(t *testing.T) {
	runtime, _ := testRuntimeAndCertificates(t)
	otherCA, err := pki.NewCA("other.example", time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := otherCA.Issue(mtls.RDPVNCProxy, pki.IssueOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := grpcpeer.NewContext(context.Background(), &grpcpeer.Peer{AuthInfo: credentials.TLSInfo{
		State: tls.ConnectionState{
			PeerCertificates: []*x509.Certificate{leaf.Cert},
			VerifiedChains:   [][]*x509.Certificate{{leaf.Cert}},
		},
	}})
	_, err = authenticatedCaller(ctx, "/openbastion.recording.v1.VideoRecording/StreamVideoSegments", GRPCCallerRules(), runtime)
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("wrong trust domain returned %v, want Unauthenticated", err)
	}
}

func TestHTTPHealthRoutesRequireGET(t *testing.T) {
	server := NewHTTPServer(nil)
	for _, method := range []string{"GET", "POST"} {
		request := httptest.NewRequest(method, "/healthz", nil)
		response := httptest.NewRecorder()
		server.Routes().ServeHTTP(response, request)
		want := 200
		if method != "GET" {
			want = 405
		}
		if response.Code != want {
			t.Errorf("%s /healthz = %d, want %d", method, response.Code, want)
		}
	}
}

func TestGRPCCallerRulesIncludeRDPAndGatewayOnlyMethods(t *testing.T) {
	rules := GRPCCallerRules()
	if len(rules) != 6 {
		t.Fatalf("got %d RPC rules, want 6", len(rules))
	}
	for _, rule := range rules {
		if len(rule.Callers) == 0 {
			t.Fatalf("RPC %s has no callers", rule.Method)
		}
		for _, caller := range rule.Callers {
			if !mtls.ValidServiceName(caller) {
				t.Fatalf("RPC %s has invalid caller %q", rule.Method, caller)
			}
		}
	}
}

func TestVideoEventRPCsRequireTheirDedicatedServiceIdentities(t *testing.T) {
	objects := &grpcObjects{values: make(map[string][]byte)}
	svc, _ := newGRPCTestService(t, objects)
	writer, err := svc.BeginRecording(context.Background(), "session-event-rpc")
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	server := &GRPCServer{svc: svc}
	request := &recordingv1.RecordVideoEventRequest{
		EventId: "event-rpc-1", SessionId: "session-event-rpc", EventType: "secret_injection_started",
		Protocol: "rdp", Source: "vault", AccountId: "account-rpc",
	}
	if _, err := server.RecordVideoEvent(context.Background(), request); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("event write without service identity returned %v", err)
	}
	written, err := server.RecordVideoEvent(mtls.WithCaller(context.Background(), mtls.RDPVNCProxy), request)
	if err != nil || written.GetEventId() != request.GetEventId() || written.GetOccurredAt() == nil {
		t.Fatalf("event write: response=%+v err=%v", written, err)
	}
	if _, err := server.RecordVideoEvent(mtls.WithCaller(context.Background(), mtls.APIGateway), request); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("event write from Gateway returned %v", err)
	}
	readRequest := &recordingv1.GetVideoEventsRequest{SessionId: "session-event-rpc", ActorUserId: "user-1", ActorRoles: []string{"auditor"}, Limit: 10}
	if _, err := server.GetVideoEvents(mtls.WithCaller(context.Background(), mtls.RDPVNCProxy), readRequest); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("event read from proxy returned %v", err)
	}
	page, err := server.GetVideoEvents(mtls.WithCaller(context.Background(), mtls.APIGateway), readRequest)
	if err != nil || len(page.GetEvents()) != 1 || page.GetEvents()[0].GetEventId() != request.GetEventId() {
		t.Fatalf("event read: response=%+v err=%v", page, err)
	}
}

// ADR-0206: the Gateway alone reads who typed, and asks for the markers without the inputs.
func TestVideoInputAuthorsRPC(t *testing.T) {
	svc, _ := newGRPCTestService(t, &grpcObjects{values: make(map[string][]byte)})
	server := &GRPCServer{svc: svc}
	proxy, gateway := mtls.WithCaller(context.Background(), mtls.RDPVNCProxy), mtls.WithCaller(context.Background(), mtls.APIGateway)
	for _, request := range []*recordingv1.RecordVideoEventRequest{
		{EventId: "vault", SessionId: "s-authors", EventType: "secret_injection_started", Protocol: "rdp", Source: "vault", AccountId: "a1"},
		{EventId: "input", SessionId: "s-authors", EventType: "screen_input", Protocol: "rdp", Source: "administrator", AccountId: "a1", ActorUserId: "admin-1", ActorKind: "administrator",
			TakeoverRequestId: "tak_1", TakeoverMode: "exclusive", InputSequence: 7, InputKind: "key", InputSha256: strings.Repeat("a", 64)},
	} {
		if _, err := server.RecordVideoEvent(proxy, request); err != nil {
			t.Fatal(err)
		}
	}
	request := &recordingv1.GetVideoInputAuthorsRequest{SessionId: "s-authors", ActorUserId: "user-1", ActorRoles: []string{"auditor"}, Limit: 10}
	for name, ctx := range map[string]context.Context{"nobody": context.Background(), "the proxy": proxy} {
		if _, err := server.GetVideoInputAuthors(ctx, request); status.Code(err) != codes.PermissionDenied {
			t.Errorf("authors read by %s returned %v", name, err)
		}
	}
	page, err := server.GetVideoInputAuthors(gateway, request)
	if err != nil || len(page.GetRuns()) != 1 {
		t.Fatalf("%+v, %v", page, err)
	}
	run := page.GetRuns()[0]
	if run.GetActorUserId() != "admin-1" || run.GetActorKind() != "administrator" || run.GetTakeoverRequestId() != "tak_1" || run.GetTakeoverMode() != "exclusive" ||
		run.GetFirstSequence() != 7 || run.GetLastSequence() != 7 || run.GetInputCount() != 1 || run.GetKeyCount() != 1 || run.GetPointerCount() != 0 ||
		run.GetStartedAt().CheckValid() != nil || run.GetEndedAt().CheckValid() != nil {
		t.Fatalf("run = %+v", run)
	}
	markers, err := server.GetVideoEvents(gateway, &recordingv1.GetVideoEventsRequest{SessionId: "s-authors", ActorUserId: "user-1", ActorRoles: []string{"auditor"}, MarkersOnly: true})
	if err != nil || len(markers.GetEvents()) != 1 || markers.GetEvents()[0].GetEventId() != "vault" {
		t.Fatalf("markers = %+v, %v", markers, err)
	}
	all, err := server.GetVideoEvents(gateway, &recordingv1.GetVideoEventsRequest{SessionId: "s-authors", ActorUserId: "user-1", ActorRoles: []string{"auditor"}})
	if err != nil || len(all.GetEvents()) != 2 {
		t.Fatalf("every event = %+v, %v", all, err)
	}
}
