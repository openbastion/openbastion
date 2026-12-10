package application

// The offline verifier of an archive (ADR-0192, ADR-0032 §10): only the keys, the anchor file
// and the archives, read from disk; every rewrite of an archive or of what vouches for it found.

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

// archivedOnDisk archives January and February 2025 (three and two events, each month anchored)
// with the real file archiver and anchor file, then returns their paths.
func archivedOnDisk(t *testing.T) (anchorPath, dir string) {
	t.Helper()
	root := t.TempDir()
	dir = filepath.Join(root, "archives")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	anchorPath = filepath.Join(root, "anchors.jsonl")
	sink, err := infrastructure.NewFileAnchorSink(anchorPath)
	if err != nil {
		t.Fatal(err)
	}
	arch, err := infrastructure.NewFileArchiver(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{}
	svc := NewAuditService(infrastructure.NewInMemoryStore()).WithChainKeys(mustKeys(t, keyA, "")).WithAnchors(sink).WithArchive(arch, 1)
	svc.now = c.now
	for _, m := range []struct {
		month time.Month
		n     int
	}{{time.January, 3}, {time.February, 2}, {time.March, 1}} {
		for i := 0; i < m.n; i++ {
			c.t = day(2025, m.month, 1+i)
			emitN(t, svc, 1)
		}
		if _, err := svc.Anchor(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	c.t = day(2025, time.April, 20)
	if names, err := svc.ArchiveDue(context.Background()); err != nil || len(names) != 2 {
		t.Fatalf("ArchiveDue = %v, %v", names, err)
	}
	return anchorPath, dir
}

// offline verifies as the subcommand does: a service that holds only keys, nothing else.
func offline(t *testing.T, keys *ChainKeys, anchorPath, dir, only string) ([]VerifiedArchive, error) {
	t.Helper()
	anchors, checkpoints, err := infrastructure.ReadAnchorFile(anchorPath)
	if err != nil {
		return nil, err
	}
	arch, err := infrastructure.NewFileArchiver(dir)
	if err != nil {
		t.Fatal(err)
	}
	return NewAuditService(nil).WithChainKeys(keys).VerifyArchivesOffline(context.Background(), arch, anchors, checkpoints, only)
}

func names(v []VerifiedArchive) string {
	var out []string
	for _, a := range v {
		out = append(out, a.Archive)
	}
	return strings.Join(out, " ")
}

func TestVerifyArchivesOffline_EveryArchiveOrOne_WithNothingButTheKeysAndTheFiles(t *testing.T) {
	anchorPath, dir := archivedOnDisk(t)
	before := snapshot(t, anchorPath, dir)
	got, err := offline(t, mustKeys(t, keyA, ""), anchorPath, dir, "")
	if err != nil || names(got) != "audit-2025-01.jsonl audit-2025-02.jsonl" || got[0].Count != 3 || got[1].Count != 2 {
		t.Fatalf("all archives: %+v, %v", got, err)
	}
	if got, err := offline(t, mustKeys(t, keyA, ""), anchorPath, dir, "audit-2025-02.jsonl"); err != nil || names(got) != "audit-2025-02.jsonl" {
		t.Fatalf("February alone: %+v, %v", got, err)
	}
	// January destroyed at the end of its legal retention: February still verifies alone, and
	// asking for every archive says that January cannot be read.
	if err := os.Remove(filepath.Join(dir, "audit-2025-01.jsonl")); err != nil {
		t.Fatal(err)
	}
	if got, err := offline(t, mustKeys(t, keyA, ""), anchorPath, dir, "audit-2025-02.jsonl"); err != nil || names(got) != "audit-2025-02.jsonl" {
		t.Fatalf("February after January was destroyed: %+v, %v", got, err)
	}
	if _, err := offline(t, mustKeys(t, keyA, ""), anchorPath, dir, ""); err == nil || !strings.Contains(err.Error(), "audit-2025-01.jsonl cannot be read") {
		t.Fatalf("every archive, January gone: %v", err)
	}
	// Nothing was written: the anchor file and the remaining archive are byte for byte the same.
	after := snapshot(t, anchorPath, dir)
	if after[anchorPath] != before[anchorPath] || after["audit-2025-02.jsonl"] != before["audit-2025-02.jsonl"] {
		t.Fatal("the offline verifier changed a file")
	}
}

func snapshot(t *testing.T, anchorPath, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	raw, err := os.ReadFile(anchorPath)
	if err != nil {
		t.Fatal(err)
	}
	out[anchorPath] = string(raw)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		b, _ := os.ReadFile(filepath.Join(dir, e.Name()))
		out[e.Name()] = string(b)
	}
	return out
}

// rewriteLine applies edit to line n (from 1) of the file at path.
func rewriteLine(t *testing.T, path string, n int, edit func(string) string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(raw), "\n")
	lines[n-1] = edit(lines[n-1])
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyArchivesOffline_EveryRewriteIsRefused(t *testing.T) {
	for name, attack := range map[string]struct {
		tamper func(t *testing.T, anchorPath, dir string)
		keys   func(t *testing.T) *ChainKeys
		only   string
		want   string
	}{
		"an archived event rewritten": {tamper: func(t *testing.T, _, dir string) {
			rewriteLine(t, filepath.Join(dir, "audit-2025-01.jsonl"), 2, func(l string) string { return strings.Replace(l, `"success":true`, `"success":false`, 1) })
		}, want: "SHA-256"},
		"an archived event dropped": {tamper: func(t *testing.T, _, dir string) {
			rewriteLine(t, filepath.Join(dir, "audit-2025-02.jsonl"), 1, func(string) string { return "" })
			p := filepath.Join(dir, "audit-2025-02.jsonl")
			raw, _ := os.ReadFile(p)
			_ = os.WriteFile(p, bytes.TrimPrefix(raw, []byte("\n")), 0o600)
		}, only: "audit-2025-02.jsonl", want: "SHA-256"},
		"a checkpoint removed from the series": {tamper: func(t *testing.T, anchorPath, _ string) {
			raw, _ := os.ReadFile(anchorPath)
			var kept []string
			for _, l := range strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n") {
				if !strings.Contains(l, `"audit-2025-01.jsonl"`) {
					kept = append(kept, l)
				}
			}
			_ = os.WriteFile(anchorPath, []byte(strings.Join(kept, "\n")+"\n"), 0o600)
		}, only: "audit-2025-02.jsonl", want: "does not follow the checkpoint before it"},
		"a checkpoint's count raised": {tamper: func(t *testing.T, anchorPath, _ string) {
			raw, _ := os.ReadFile(anchorPath)
			_ = os.WriteFile(anchorPath, bytes.Replace(raw, []byte(`"count":3`), []byte(`"count":4`), 1), 0o600)
		}, want: "MAC does not match"},
		"an anchor rewritten": {tamper: func(t *testing.T, anchorPath, _ string) {
			rewriteLine(t, anchorPath, 1, func(l string) string { return strings.Replace(l, `"at":"2025-01-03`, `"at":"2025-01-04`, 1) })
		}, only: "audit-2025-01.jsonl", want: "anchor 0 is not genuine"},
		"a key that is not the chain's":  {keys: func(t *testing.T) *ChainKeys { return mustKeys(t, keyB, "") }, want: "does not hold"},
		"an archive no checkpoint names": {only: "audit-2025-03.jsonl", want: "no checkpoint names archive audit-2025-03.jsonl"},
	} {
		t.Run(name, func(t *testing.T) {
			anchorPath, dir := archivedOnDisk(t)
			if attack.tamper != nil {
				attack.tamper(t, anchorPath, dir)
			}
			keys := mustKeys(t, keyA, "")
			if attack.keys != nil {
				keys = attack.keys(t)
			}
			got, err := offline(t, keys, anchorPath, dir, attack.only)
			if err == nil || !strings.Contains(err.Error(), attack.want) {
				t.Fatalf("verified %s, error %v; want a refusal saying %q", names(got), err, attack.want)
			}
			if len(got) != 0 {
				t.Fatalf("a refusal still reported %s as verified", names(got))
			}
		})
	}
}

// An anchor forged by whoever holds the key (genuine MAC, but the hash of another state of the
// event) is found by the archive it covers: the event does not have the hash it was anchored with.
func TestVerifyArchivesOffline_AnAnchorThatDisagreesWithItsArchivedEventIsRefused(t *testing.T) {
	anchorPath, dir := archivedOnDisk(t)
	anchors, checkpoints, err := infrastructure.ReadAnchorFile(anchorPath)
	if err != nil {
		t.Fatal(err)
	}
	a := anchors[0]
	a.Hash = bytes.Repeat([]byte{0x42}, len(a.Hash))
	a.MAC = anchorMAC(mustHex(keyA), a)
	anchors[0] = a
	arch, _ := infrastructure.NewFileArchiver(dir)
	_, err = NewAuditService(nil).WithChainKeys(mustKeys(t, keyA, "")).VerifyArchivesOffline(context.Background(), arch, anchors, checkpoints, "")
	if err == nil || !strings.Contains(err.Error(), "does not have the hash it was anchored with") {
		t.Fatalf("an anchor disagreeing with its archived event: %v", err)
	}
	if _, err := NewAuditService(nil).WithChainKeys(mustKeys(t, keyA, "")).VerifyArchivesOffline(context.Background(), arch, nil, nil, ""); err == nil || !strings.Contains(err.Error(), "no checkpoint") {
		t.Fatalf("an anchor file without checkpoints: %v", err)
	}
}

// What only a holder of the chain key could write — a checkpoint re-signed after it was changed —
// is still held against the archive it names. verifyArchive is asked directly, after the series
// would have verified.
func TestVerifyArchive_ACheckpointReSignedByTheKeyHolderStillMustAgreeWithTheArchives(t *testing.T) {
	anchorPath, dir := archivedOnDisk(t)
	arch, _ := infrastructure.NewFileArchiver(dir)
	svc := NewAuditService(nil).WithChainKeys(mustKeys(t, keyA, ""))
	for name, forge := range map[string]struct {
		edit func(c []domain.Checkpoint)
		i    int
		want string
	}{
		"January covering fewer anchors than it holds":     {func(c []domain.Checkpoint) { c[0].AnchorsCovered = 0 }, 0, "anchor coverage is inconsistent"},
		"a month before February named as its predecessor": {func(c []domain.Checkpoint) { c[0].Archive = "audit-2025-03.jsonl" }, 1, "not after the preceding archive month"},
		"a later hash version before February's events":    {func(c []domain.Checkpoint) { c[0].LastVersion = domain.HashV4 }, 1, "hash version 3 after version 4"},
	} {
		t.Run(name, func(t *testing.T) {
			anchors, checkpoints, err := infrastructure.ReadAnchorFile(anchorPath)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := svc.verifyArchive(context.Background(), arch, checkpoints, forge.i, anchors); err != nil {
				t.Fatalf("before the forgery: %v", err)
			}
			forge.edit(checkpoints)
			if _, err := svc.verifyArchive(context.Background(), arch, checkpoints, forge.i, anchors); err == nil || !strings.Contains(err.Error(), forge.want) {
				t.Fatalf("got %v, want a refusal saying %q", err, forge.want)
			}
		})
	}
}

// Two genuine anchors that name January's events out of the chain's order: the archive is
// refused, whoever signed them.
func TestVerifyArchive_AnchorsOutOfTheChainsOrderAreRefused(t *testing.T) {
	anchorPath, dir := archivedOnDisk(t)
	arch, _ := infrastructure.NewFileArchiver(dir)
	anchors, checkpoints, err := infrastructure.ReadAnchorFile(anchorPath)
	if err != nil {
		t.Fatal(err)
	}
	january, _, err := arch.Read(context.Background(), "audit-2025-01.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	// anchors[0] names January's last event; the inserted one names its first, after it.
	early := domain.Anchor{EventID: january[0].ID, Hash: january[0].Hash, At: anchors[0].At, KeyID: anchors[0].KeyID}
	early.MAC = anchorMAC(mustHex(keyA), early)
	anchors = append([]domain.Anchor{anchors[0], early}, anchors[1:]...)
	checkpoints[0].AnchorsCovered, checkpoints[1].AnchorsCovered = 2, 3
	svc := NewAuditService(nil).WithChainKeys(mustKeys(t, keyA, ""))
	if _, err := svc.verifyArchive(context.Background(), arch, checkpoints, 0, anchors); err == nil || !strings.Contains(err.Error(), "before the event of an earlier anchor") {
		t.Fatalf("anchors out of order: %v", err)
	}
	// In the chain's order, the same two anchors verify.
	anchors[0], anchors[1] = anchors[1], anchors[0]
	if _, err := svc.verifyArchive(context.Background(), arch, checkpoints, 0, anchors); err != nil {
		t.Fatalf("the same anchors in order: %v", err)
	}
}
