package sshcodec_test

// The rate limit through the codec (ADR-0172): said in the recording before anything is relayed;
// a limit that cannot be recorded starts nothing.

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/sshcodec"
)

func relayLimited(t *testing.T, log *timeline, rate int64) (*rsyncClient, error) {
	t.Helper()
	rc, _ := sshcodec.ParseRsyncCommand(`rsync --server -logDtpre.iLsfxCIvu . /dst/`)
	addr := execTarget(t, log)
	cred, err := proxycore.NewCredentialFetcher(&fakeVault{expectedScopeToken: "scope", secret: "pw"}, "ssh-proxy").Fetch(context.Background(), "scope")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	client := &rsyncClient{in: strings.NewReader("stream from the client")}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	codec := &sshcodec.Codec{TargetUser: "root", DialTimeout: 3 * time.Second, Mode: sshcodec.ModeRsync, Rsync: rc, Events: log, MaxBytesPerSecond: rate}
	return client, codec.Relay(ctx, client, conn, cred)
}

func TestRateLimit_SaidInTheRecording_BeforeAnythingIsRelayed(t *testing.T) {
	log := &timeline{}
	client, err := relayLimited(t, log, sshcodec.MinSessionBytesPerSecond)
	if err != nil {
		t.Fatalf("Relay: %v", err)
	}
	got := log.all()
	if len(got) != 4 || got[0] != "event: session rate limit: 65536 bytes/s each way" || !strings.HasPrefix(got[1], "event: rsync upload to") {
		t.Fatalf("timeline %q: the limit first, then the transfer", got)
	}
	if client.out.String() != "STREAM FROM THE CLIENTSTREAM FROM THE CLIENT" {
		t.Fatalf("the client was given %q under the limit", client.out.String())
	}
}

func TestRateLimit_NotRecorded_NothingStarts(t *testing.T) {
	log := &timeline{refuse: "rate limit"}
	client, err := relayLimited(t, log, sshcodec.MinSessionBytesPerSecond)
	if err == nil || !strings.Contains(err.Error(), "rate limit was not recorded") {
		t.Fatalf("Relay: %v", err)
	}
	if got := log.all(); len(got) != 0 || client.out.Len() != 0 {
		t.Fatalf("something started: %q, client given %q", got, client.out.String())
	}
}

func TestRateLimit_NoLimit_NothingSaid(t *testing.T) {
	log := &timeline{}
	if _, err := relayLimited(t, log, 0); err != nil {
		t.Fatalf("Relay: %v", err)
	}
	for _, l := range log.all() {
		if strings.Contains(l, "rate limit") {
			t.Fatalf("a limit was said without one: %q", log.all())
		}
	}
}
