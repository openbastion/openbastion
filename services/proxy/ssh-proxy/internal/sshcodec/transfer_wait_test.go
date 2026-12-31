package sshcodec_test

import (
	"context"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/sshcodec"
)

// awayRecorder answers nobody until it is back.
type awayRecorder struct {
	back  chan struct{}
	asked chan struct{}
	once  sync.Once
	log   *timeline
}

func (r *awayRecorder) RecordBatch(ctx context.Context, entries []proxycore.CommandEntry) error {
	_, err := r.RecordPatiently(ctx, entries)
	return err
}

func (r *awayRecorder) RecordPatiently(ctx context.Context, entries []proxycore.CommandEntry) (map[string]int64, error) {
	r.once.Do(func() { close(r.asked) })
	select {
	case <-r.back:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	for _, e := range entries {
		r.log.add("event: " + e.Command)
	}
	return nil, nil
}

// ADR-0246: an rsync, or an scp, that waits at its very beginning. The target starts it when the recorder is
// back, and never if the client left.
func TestTransfer_WaitsAtItsBeginning_AndNeverStartsOnceTheClientLeft(t *testing.T) {
	rsync, _ := sshcodec.ParseRsyncCommand(`rsync --server -logDtpre.iLsfxCIvu . /dst/`)
	scp, _ := sshcodec.ParseSCPCommand(`scp -t /dst`)
	for _, leaves := range []bool{false, true} {
		for _, codec := range []*sshcodec.Codec{
			{Mode: sshcodec.ModeRsync, Rsync: rsync},
			{Mode: sshcodec.ModeSCP, SCP: scp},
		} {
			log := &timeline{}
			recorder := &awayRecorder{back: make(chan struct{}), asked: make(chan struct{}), log: log}
			cred, err := proxycore.NewCredentialFetcher(&fakeVault{expectedScopeToken: "scope", secret: "pw"}, "ssh-proxy").Fetch(context.Background(), "scope")
			if err != nil {
				t.Fatal(err)
			}
			conn, err := net.Dial("tcp", execTarget(t, log))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = conn.Close() })
			left := make(chan struct{})
			codec.TargetUser, codec.DialTimeout, codec.OperatorLeft = "root", 3*time.Second, left
			codec.Events = proxycore.NewRequiredRecordingTap(recorder, "s")
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- codec.Relay(ctx, &rsyncClient{in: strings.NewReader("")}, conn, cred) }()
			<-recorder.asked
			if leaves {
				close(left)
				time.Sleep(time.Second)
			}
			if got := log.all(); len(got) != 0 {
				t.Fatalf("mode %d: before the recorder is back: %q", codec.Mode, got)
			}
			close(recorder.back)
			if err := <-done; err != nil {
				t.Errorf("mode %d, leaves %v: %v", codec.Mode, leaves, err)
			}
			got := log.all()
			started := slices.ContainsFunc(got, func(l string) bool { return strings.HasPrefix(l, "target exec:") })
			marked := slices.ContainsFunc(got, func(l string) bool { return strings.Contains(l, "it did not reach the target") })
			if started == leaves || marked != leaves {
				t.Errorf("mode %d, leaves %v: %q", codec.Mode, leaves, got)
			}
		}
	}
}
