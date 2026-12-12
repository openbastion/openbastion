package interfaces

// A read at the Video Recorder's bound reaches the auditor (ADR-0093). The bound is 4 MiB of frame
// data, and the answer carries them in a protobuf envelope (a timestamp, a codec, a length per
// frame): a little more than 4 MiB on the wire. The Gateway reads up to 5 MiB; a reader that keeps
// gRPC's default (4 MiB) is refused the answer, ResourceExhausted, on every try. That was the
// intermittent failure of TestRDPRecording_WhatTheOperatorSawIsWhatAnAuditorReplays against Windows
// at 32 bpp (CI, December 2026): 150 to 170 key frames of about 25 KB, 4 MiB give or take, so a run
// whose first read fell within a few KB under the bound never saw its sealed recording.
//
//	TEST_DATABASE_URL=… go test ./services/proxy/rdp-vnc-proxy/internal/interfaces -run TestRecordingRead -v

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"hash/crc32"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/screenstream"
	recordingv1 "github.com/openbastion/openbastion/proto/recording/v1"
	"google.golang.org/protobuf/proto"
)

func TestRecordingRead_AReadAtTheBoundReachesTheAuditor(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set: the Video Recorder needs PostgreSQL")
	}
	_, here, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(here), "..", "..", "..", "..", "..")
	stack := startRecordingStack(t, root, dsn)

	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	sessionID := "recording-bound-" + hex.EncodeToString(suffix)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	reader := stack.auditorReader(t)
	// What a wait that gives up says: nothing written, then frames written and not sealed.
	if got := readRecording(ctx, reader, sessionID); got.done || !strings.HasPrefix(got.state, "NotFound at segment 1,") {
		t.Fatalf("before any frame, the replay says %q", got.state)
	}

	// 64 key frames of 64 KiB, recorded by the proxy's client, one segment each: 4 MiB of frame
	// data, exactly the bound, so the Recorder serves them in one read.
	const frames, frameBytes = 64, 64 << 10
	recorded := map[uint64][]byte{}
	for sequence := uint64(1); sequence <= frames; sequence++ {
		data := paddedPNG(t, frameBytes, sequence)
		recorded[sequence] = data
		if _, err := stack.recorder.Record(ctx, sessionID, screenstream.Message{Type: screenstream.TypeFrame, Sequence: sequence,
			Timestamp: time.Now().UTC(), Width: 1, Height: 1, PNG: data}); err != nil {
			t.Fatalf("recording frame %d: %v\n%s", sequence, err, stack.video.out.String())
		}
	}
	if got := readRecording(ctx, reader, sessionID); got.done || got.state != "64 frame(s) in 1 read(s), not sealed" {
		t.Fatalf("before the seal, the replay says %q", got.state)
	}
	if err := stack.recorder.Seal(ctx, sessionID, frames); err != nil {
		t.Fatalf("sealing: %v\n%s", err, stack.video.out.String())
	}

	got := readRecording(ctx, reader, sessionID)
	if !got.done {
		t.Fatalf("the replay of a sealed recording at the read bound did not reach its end: %s", got.state)
	}
	if got.reads != 1 || len(got.frames) != frames {
		t.Fatalf("%s: the bound serves %d frames of %d bytes in one read", got.state, frames, frameBytes)
	}
	for sequence, want := range recorded {
		if !bytes.Equal(got.frames[sequence].GetFrameData(), want) {
			t.Fatalf("frame %d replayed differs from the frame recorded", sequence)
		}
	}
	// The answer was more than gRPC's default 4 MiB: the case this test is about, not a smaller one.
	answer := &recordingv1.GetVideoSegmentResponse{SessionId: sessionID, FirstSequence: 1, LastSequence: frames, Complete: true}
	for sequence := uint64(1); sequence <= frames; sequence++ {
		answer.Frames = append(answer.Frames, got.frames[sequence])
	}
	if size := proto.Size(answer); size <= 4<<20 {
		t.Fatalf("the answer is %d bytes, within gRPC's default: it does not reach past the bound", size)
	}
}

// paddedPNG is a 1x1 PNG of exactly size bytes: a private ancillary chunk before IEND pads it, which
// a reader skips. The sequence goes in the padding, so no two frames are alike.
func paddedPNG(t *testing.T, size int, sequence uint64) []byte {
	t.Helper()
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	raw := encoded.Bytes()
	const iend = 12 // length, type, CRC: the last chunk
	padding := size - len(raw) - 12
	if padding < 8 {
		t.Fatalf("%d bytes is too small for a padded PNG", size)
	}
	data := make([]byte, padding)
	binary.BigEndian.PutUint64(data, sequence)
	chunk := make([]byte, 0, 12+padding)
	chunk = binary.BigEndian.AppendUint32(chunk, uint32(padding))
	chunk = append(chunk, "obPd"...)
	chunk = append(chunk, data...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	out := append(append(append([]byte(nil), raw[:len(raw)-iend]...), chunk...), raw[len(raw)-iend:]...)
	if len(out) != size {
		t.Fatalf("padded PNG of %d bytes, not %d", len(out), size)
	}
	if _, err := png.Decode(bytes.NewReader(out)); err != nil {
		t.Fatalf("the padded PNG does not decode: %v", err)
	}
	return out
}
