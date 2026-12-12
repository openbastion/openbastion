package infrastructure

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
	recordingv1 "github.com/openbastion/openbastion/proto/recording/v1"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestNewVideoRecorderGRPCClient_RequiresExplicitDevelopmentTransport(t *testing.T) {
	runtime, err := mtls.SetupWith(mtls.APIGateway, mtls.Settings{Mode: mtls.Disabled})
	if err != nil {
		t.Fatal(err)
	}

	client, err := NewVideoRecorderGRPCClient(runtime, "http://video-recorder:8089")
	if err != nil {
		t.Fatalf("development-mode client: %v", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("closing client: %v", err)
	}

	for _, endpoint := range []string{
		"https://video-recorder:8089",
		"http://user:password@video-recorder:8089",
		"http://video-recorder:8089/path",
		"http://video-recorder:8089?token=secret",
	} {
		if client, err := NewVideoRecorderGRPCClient(runtime, endpoint); err == nil {
			_ = client.Close()
			t.Errorf("endpoint %q was accepted in development mode", endpoint)
		}
	}
}

func TestNewVideoRecorderGRPCClient_RequiresRuntimeAndEndpoint(t *testing.T) {
	if _, err := NewVideoRecorderGRPCClient(nil, "http://video-recorder:8089"); err == nil {
		t.Fatal("a nil mTLS runtime was accepted")
	}
	runtime, err := mtls.SetupWith(mtls.APIGateway, mtls.Settings{Mode: mtls.Disabled})
	if err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []string{"", "video-recorder:8089", "http://", "ftp://video-recorder:8089"} {
		if client, err := NewVideoRecorderGRPCClient(runtime, endpoint); err == nil {
			_ = client.Close()
			t.Errorf("invalid endpoint %q was accepted", endpoint)
		}
	}
}

// A read at the Video Recorder's bound (ADR-0093): 4 MiB of frame data, over 600 frames, the most
// envelope a read can carry. The answer is past gRPC's default 4 MiB; the Gateway receives it whole.
func TestVideoRecorderGRPCClient_ReceivesAReadAtTheRecorderBound(t *testing.T) {
	const frames, frameData = 600, 4 << 20
	answer := &recordingv1.GetVideoSegmentResponse{SessionId: "s-bound", FirstSequence: 1, LastSequence: frames, Complete: true}
	for i := 0; i < frames; i++ {
		size := frameData / frames
		if i == frames-1 {
			size = frameData - (frames-1)*(frameData/frames)
		}
		answer.Frames = append(answer.Frames, &recordingv1.VideoFrameData{Ts: timestamppb.Now(), FrameData: make([]byte, size), Codec: "png-delta-v1"})
	}
	if size := proto.Size(answer); size <= 4<<20 {
		t.Fatalf("the answer is %d bytes: not past gRPC's default", size)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	recordingv1.RegisterVideoRecordingServer(server, boundRecorder{answer: answer})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	runtime, err := mtls.SetupWith(mtls.APIGateway, mtls.Settings{Mode: mtls.Disabled})
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewVideoRecorderGRPCClient(runtime, "http://"+listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	got, err := client.GetVideoSegment(ctx, "s-bound", 1, "auditor-1", []string{"session-auditor"})
	if err != nil {
		t.Fatalf("a read at the Recorder's bound (%d bytes): %v", proto.Size(answer), err)
	}
	if len(got.GetFrames()) != frames || got.GetLastSequence() != frames {
		t.Fatalf("%d frames received through %d, not %d", len(got.GetFrames()), got.GetLastSequence(), frames)
	}
}

type boundRecorder struct {
	recordingv1.UnimplementedVideoRecordingServer
	answer *recordingv1.GetVideoSegmentResponse
}

func (r boundRecorder) GetVideoSegment(context.Context, *recordingv1.GetVideoSegmentRequest) (*recordingv1.GetVideoSegmentResponse, error) {
	return r.answer, nil
}
