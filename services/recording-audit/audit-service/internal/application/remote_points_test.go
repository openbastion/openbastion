package application

// The signed checkpoints kept off this host (ADR-0230): what they betray, and what whoever holds
// only the storage cannot do with them.

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

// memoryPoints keeps every version, as the bucket does.
type memoryPoints struct {
	objects  map[uint64][][]byte
	archives map[string][][]byte
	err      error // every call
	readyErr error
	putErr   error
	lose     bool // the write is done, its answer is lost
	puts     int
	copies   int
	keepErr  error
}

func (m *memoryPoints) Ready(context.Context) error { return errors.Join(m.err, m.readyErr) }

func (m *memoryPoints) Sequences(context.Context) (all, archives []uint64, err error) {
	for n, versions := range m.objects {
		all = append(all, n)
		if slices.ContainsFunc(versions, func(v []byte) bool { return bytes.Contains(v, []byte(`"kind":"archive"`)) }) {
			archives = append(archives, n)
		}
	}
	slices.Sort(all)
	slices.Sort(archives)
	return all, archives, m.err
}

func (m *memoryPoints) KeepArchive(_ context.Context, name string, content []byte) error {
	if err := errors.Join(m.err, m.keepErr); err != nil {
		return err
	}
	if m.archives == nil {
		m.archives = map[string][][]byte{}
	}
	if !slices.ContainsFunc(m.archives[name], func(v []byte) bool { return bytes.Equal(v, content) }) {
		m.copies++
		m.archives[name] = append(m.archives[name], content)
	}
	return nil
}

func (m *memoryPoints) Versions(_ context.Context, n uint64) ([][]byte, error) {
	return m.objects[n], m.err
}

func (m *memoryPoints) Put(_ context.Context, n uint64, _ bool, content []byte) error {
	if err := errors.Join(m.err, m.putErr); err != nil {
		return err
	}
	m.puts++
	m.objects[n] = append(m.objects[n], content)
	if m.lose {
		m.lose = false
		return errors.New("connection reset")
	}
	return nil
}

func (m *memoryPoints) clone() *memoryPoints {
	c := &memoryPoints{objects: map[uint64][][]byte{}}
	for n, v := range m.objects {
		c.objects[n] = slices.Clone(v)
	}
	c.archives = maps.Clone(m.archives)
	return c
}

// keyring signs as Transit does: with its last version.
type keyring struct {
	private []ed25519.PrivateKey
	err     error
}

func newKeyring(seeds ...byte) *keyring {
	k := &keyring{}
	for _, s := range seeds {
		k.private = append(k.private, ed25519.NewKeyFromSeed(bytes.Repeat([]byte{s}, ed25519.SeedSize)))
	}
	return k
}

func (k *keyring) Sign(_ context.Context, message []byte) ([]byte, uint64, error) {
	n := len(k.private)
	return ed25519.Sign(k.private[n-1], message), uint64(n), k.err
}

func (k *keyring) public() domain.PointKeys {
	out := domain.PointKeys{}
	for i, p := range k.private {
		out[uint64(i+1)] = p.Public().(ed25519.PublicKey)
	}
	return out
}

func (k *keyring) keys() (domain.PointKeys, error) { return k.public(), nil }

type signedChain struct {
	svc    *AuditService
	store  *cuttableStore
	sink   *memoryAnchors
	points *memoryPoints
	ring   *keyring
}

func newSignedChain(t *testing.T) *signedChain {
	t.Helper()
	svc, store, sink := anchoredService(t)
	c := &signedChain{svc: svc, store: store, sink: sink, points: &memoryPoints{objects: map[uint64][][]byte{}}, ring: newKeyring(1)}
	svc.WithRemotePoints(c.points, c.ring, c.ring.keys)
	return c
}

// restart is the same store, anchors and bucket under a new process.
func (c *signedChain) restart(t *testing.T) {
	t.Helper()
	c.svc = NewAuditService(c.store).WithChainKeys(mustKeys(t, keyA, "")).WithAnchors(c.sink).WithRemotePoints(c.points, c.ring, c.ring.keys)
}

func (c *signedChain) publish(t *testing.T, want bool) {
	t.Helper()
	if wrote, err := c.svc.PublishRemotePoint(context.Background()); wrote != want || err != nil {
		t.Fatalf("PublishRemotePoint = %v, %v; want %v", wrote, err, want)
	}
}

func mustRefuse(t *testing.T, what string, err, is error, part string) {
	t.Helper()
	if !errors.Is(err, is) || !strings.Contains(err.Error(), part) {
		t.Fatalf("%s: %v, want %q with %q", what, err, is, part)
	}
}

// cutBoth is what whoever writes both the database and the anchor file does, without any key.
func (c *signedChain) cutBoth(events, anchors int) {
	c.store.keep, c.sink.list = events, c.sink.list[:anchors]
}

func TestSignedPoints_BetrayAChainCutWithItsAnchors_BeforeAndAfterARestart(t *testing.T) {
	ctx := context.Background()
	c := newSignedChain(t)
	c.publish(t, false) // an empty chain has no head
	emitN(t, c.svc, 2)
	_, _ = c.svc.Anchor(ctx)
	c.publish(t, true)
	c.publish(t, false) // the same head is not signed twice
	emitN(t, c.svc, 2)
	_, _ = c.svc.Anchor(ctx)
	c.publish(t, true)
	if err := c.svc.VerifyChain(ctx); err != nil {
		t.Fatal(err)
	}

	c.cutBoth(2, 1)
	// The hole ADR-0230 closes: without the signed points, nothing sees it.
	if err := NewAuditService(c.store).WithChainKeys(mustKeys(t, keyA, "")).WithAnchors(c.sink).VerifyChain(ctx); err != nil {
		t.Fatalf("the cut is meant to be invisible to the local anchors: %v", err)
	}
	puts := c.points.puts
	for _, when := range []string{"before a restart", "after a restart"} {
		mustRefuse(t, when, c.svc.VerifyChain(ctx), domain.ErrRemotePointsDisagree, "not in the chain")
		mustRefuse(t, when+", the full check", c.svc.checkWholeChain(ctx), domain.ErrRemotePointsDisagree, "not in the chain")
		_, err := c.svc.PublishRemotePoint(ctx)
		mustRefuse(t, when+", publishing", err, domain.ErrRemotePointsDisagree, "not in the chain")
		c.restart(t)
	}
	// Events written over the cut do not make it vouched for.
	c.store.keep = 0
	if c.points.puts != puts {
		t.Fatal("a point vouched for a cut chain")
	}
}

func TestSignedPoints_BetrayAChainRewrittenWithTheRealKey(t *testing.T) {
	ctx := context.Background()
	c := newSignedChain(t)
	emitN(t, c.svc, 3)
	c.publish(t, true)
	keys := mustKeys(t, keyA, "")
	key := keys.keys[keys.current]
	events, _ := c.store.All(ctx)
	var prev []byte
	for _, e := range events {
		e.ResourceID, e.PrevHash = "s_forged", prev
		e.Hash = computeHashV4(key, e)
		prev = e.Hash
	}
	c.restart(t)
	mustRefuse(t, "verify-chain", c.svc.VerifyChain(ctx), domain.ErrRemotePointsDisagree, "was rewritten")
	if c.svc.checkWholeChain(ctx) == nil { // it reads the events before the points
		t.Error("the full check verified a chain that was rewritten")
	}
	_, err := c.svc.PublishRemotePoint(ctx)
	mustRefuse(t, "publishing", err, domain.ErrRemotePointsDisagree, "was rewritten")
	if _, err := VerifyRemotePoints(ctx, c.points, nil, c.ring.public(), nil); err != nil {
		t.Fatalf("the series alone is intact: %v", err)
	}
	_, err = VerifyRemotePoints(ctx, c.points, nil, c.ring.public(), c.store)
	mustRefuse(t, "the offline verifier, with the database", err, domain.ErrRemotePointsDisagree, "was rewritten")
}

// After a restart the head is the store's word: it is signed only if the whole chain verifies.
func TestSignedPoints_AfterARestart_OnlyAChainThatVerifiesIsVouchedFor(t *testing.T) {
	ctx := context.Background()
	c := newSignedChain(t)
	emitN(t, c.svc, 1)
	c.publish(t, true)
	emitN(t, c.svc, 2)
	events, _ := c.store.All(ctx)
	kept := events[1].ActorID
	events[1].ActorID = "u_forged"
	c.restart(t)
	if wrote, err := c.svc.PublishRemotePoint(ctx); wrote || err == nil || !strings.Contains(err.Error(), "does not verify") {
		t.Fatalf("a forged event was vouched for: %v %v", wrote, err)
	}
	events[1].ActorID = kept
	c.publish(t, true)
	if last, _ := c.svc.RemotePointStatus(); last.Sequence != 2 || last.EventID != events[2].ID {
		t.Fatalf("last point %+v, want number 2 on %s", last, events[2].ID)
	}
	c.restart(t)
	c.publish(t, false) // nothing new since
}

func TestSignedPoints_AnOutageStopsNoEvent_AndLeavesNoHole(t *testing.T) {
	ctx := context.Background()
	c := newSignedChain(t)
	down := errors.New("no route to host")
	c.points.err = down
	emitN(t, c.svc, 1) // written all the same
	mustRefuse(t, "verify-chain before the points could be read", c.svc.VerifyChain(ctx), domain.ErrRemotePointsUnavailable, "no route")
	_, err := c.svc.PublishRemotePoint(ctx)
	mustRefuse(t, "publishing", err, domain.ErrRemotePointsUnavailable, "no route")
	if _, err := c.svc.verifiedRetained(ctx); err != nil {
		t.Fatalf("what is written after verifying the chain (a recording's checkpoint) is stopped by the storage: %v", err)
	}
	c.points.err, c.points.readyErr = nil, errors.New("no Object Lock")
	mustRefuse(t, "storage that keeps nothing", c.svc.VerifyChain(ctx), domain.ErrRemotePointsUnavailable, "no Object Lock")
	c.points.readyErr = nil
	c.publish(t, true)

	emitN(t, c.svc, 1)
	c.ring.err = errors.New("Transit is sealed")
	if _, err := c.svc.PublishRemotePoint(ctx); err == nil || !strings.Contains(err.Error(), "sealed") {
		t.Fatal(err)
	}
	c.ring.err = nil
	c.points.putErr = down
	if _, err := c.svc.PublishRemotePoint(ctx); !errors.Is(err, down) {
		t.Fatal(err)
	}
	c.points.putErr = nil
	emitN(t, c.svc, 1)
	c.publish(t, true) // the one that could not be stored
	c.publish(t, true) // the head since
	if s, err := VerifyRemotePoints(ctx, c.points, nil, c.ring.public(), c.store); err != nil || s.Count != 3 {
		t.Fatalf("the series after the outages: %+v, %v; want 3 points", s, err)
	}
}

func TestSignedPoints_ALostAnswerIsNotAnotherPoint(t *testing.T) {
	ctx := context.Background()
	for _, restart := range []bool{false, true} {
		c := newSignedChain(t)
		emitN(t, c.svc, 1)
		c.points.lose = true
		if _, err := c.svc.PublishRemotePoint(ctx); err == nil {
			t.Fatal("the lost answer was not reported")
		}
		if restart {
			c.restart(t)
		}
		c.publish(t, !restart) // the same process claims it, another one finds it
		if last, _ := c.svc.RemotePointStatus(); c.points.puts != 1 || last == nil || last.Sequence != 1 {
			t.Fatalf("restart %v: %d writes, last %+v; want one point, written once", restart, c.points.puts, last)
		}
	}
}

// Whoever holds only the storage's credentials adds objects: ignored, counted, and the series goes on.
func TestSignedPoints_WhatIsNotSignedNeitherStopsNorEntersTheSeries(t *testing.T) {
	ctx := context.Background()
	c := newSignedChain(t)
	emitN(t, c.svc, 1)
	c.points.objects[1] = [][]byte{[]byte("junk"), nil}
	c.publish(t, true)
	stranger := newKeyring(9)
	forged := &domain.RemotePoint{Sequence: 2, EventID: "evt_forged", Hash: []byte{1}, At: time.Unix(1, 0)}
	forged.Signature, forged.KeyVersion, _ = stranger.Sign(ctx, pointMessage(forged))
	raw, _ := encodePoint(forged)
	copied := c.points.objects[1][2] // a genuine point under another number
	c.points.objects[2] = [][]byte{raw, copied}
	c.points.objects[7] = [][]byte{raw}
	c.restart(t)
	emitN(t, c.svc, 1)
	c.publish(t, true)
	if err := c.svc.VerifyChain(ctx); err != nil {
		t.Fatal(err)
	}
	last, ignored := c.svc.RemotePointStatus()
	if last.Sequence != 2 || ignored != 7 { // numbers 7, 2 and 1 at start, then 2 again
		t.Fatalf("last %+v, %d ignored; want number 2, and 7", last, ignored)
	}
	s, err := VerifyRemotePoints(ctx, c.points, nil, c.ring.public(), c.store)
	if err != nil || s.Count != 2 || s.Ignored != 5 || s.First.Sequence != 1 || s.Last.Sequence != 2 {
		t.Fatalf("%+v, %v; want 2 points, 5 objects ignored", s, err)
	}
}

func TestSignedPoints_TwoSignedUnderOneNumber_IsForGood(t *testing.T) {
	ctx := context.Background()
	other := func(c *signedChain, n uint64) []byte {
		p := &domain.RemotePoint{Sequence: n, EventID: "evt_other", Hash: []byte{1}, At: time.Unix(1, 0)}
		p.Signature, p.KeyVersion, _ = c.ring.Sign(ctx, pointMessage(p))
		raw, _ := encodePoint(p)
		return raw
	}
	c := newSignedChain(t)
	emitN(t, c.svc, 1)
	c.publish(t, true)
	c.points.objects[2] = [][]byte{other(c, 2)} // someone else signs, while this process runs
	emitN(t, c.svc, 1)
	for i := 0; i < 2; i++ {
		_, err := c.svc.PublishRemotePoint(ctx)
		mustRefuse(t, "publishing over another's point", err, domain.ErrRemotePointsDisagree, "both signed")
		mustRefuse(t, "verify-chain", c.svc.VerifyChain(ctx), domain.ErrRemotePointsDisagree, "both signed")
		mustRefuse(t, "the full check", c.svc.checkWholeChain(ctx), domain.ErrRemotePointsDisagree, "both signed")
	}
	c = newSignedChain(t)
	emitN(t, c.svc, 1)
	c.publish(t, true)
	c.points.objects[1] = append(c.points.objects[1], other(c, 1))
	c.restart(t)
	mustRefuse(t, "at start", c.svc.VerifyChain(ctx), domain.ErrRemotePointsDisagree, "both signed")
	_, err := c.svc.verifiedRetained(ctx) // what the reports and the journal read
	mustRefuse(t, "a report", err, domain.ErrRemotePointsDisagree, "both signed")
	_, err = VerifyRemotePoints(ctx, c.points, nil, c.ring.public(), nil)
	mustRefuse(t, "offline", err, domain.ErrRemotePointsDisagree, "both signed")
}

func TestSignedPoints_TheFileOfPublicKeysDecides(t *testing.T) {
	ctx := context.Background()
	c := newSignedChain(t)
	emitN(t, c.svc, 1)
	c.publish(t, true)
	one := c.ring.public()
	c.ring.private = newKeyring(1, 2).private // the key was rotated, its new public half not exported
	c.svc.remote.keys = func() (domain.PointKeys, error) { return one, nil }
	emitN(t, c.svc, 1)
	if _, err := c.svc.PublishRemotePoint(ctx); err == nil || !strings.Contains(err.Error(), "version 2 of the key, whose public key is not in the file") || c.points.puts != 1 {
		t.Fatalf("a signature nobody can verify was stored, or not explained: %v", err)
	}
	c.svc.remote.keys = c.ring.keys // exported while the service runs
	c.publish(t, true)
	if s, err := VerifyRemotePoints(ctx, c.points, nil, c.ring.public(), c.store); err != nil || s.Count != 2 {
		t.Fatalf("points of two versions: %+v, %v", s, err)
	}
	// A key that is not the signer's.
	c.svc.remote.keys = func() (domain.PointKeys, error) { return newKeyring(1, 9).public(), nil }
	emitN(t, c.svc, 1)
	if _, err := c.svc.PublishRemotePoint(ctx); err == nil || !strings.Contains(err.Error(), "not this key's") || c.points.puts != 2 {
		t.Fatalf("a signature that does not verify was stored: %v", err)
	}
	// None of the versions that signed the series: no new series over it.
	c.restart(t)
	c.svc.remote.keys = func() (domain.PointKeys, error) {
		return domain.PointKeys{3: newKeyring(3).public()[1]}, nil
	}
	mustRefuse(t, "no key of the series", c.svc.VerifyChain(ctx), domain.ErrRemotePointsUnavailable, "version 2")
	c.svc.remote.keys = func() (domain.PointKeys, error) { return nil, errors.New("file gone") }
	mustRefuse(t, "no file", c.svc.VerifyChain(ctx), domain.ErrRemotePointsUnavailable, "file gone")
}

func TestVerifyRemotePoints_RefusesASeriesThatIsNotWhole(t *testing.T) {
	ctx := context.Background()
	c := newSignedChain(t)
	for i := 0; i < 4; i++ {
		emitN(t, c.svc, 1)
		c.publish(t, true)
	}
	resign := func(m *memoryPoints, ring *keyring, n uint64, change func(*domain.RemotePoint)) {
		p, err := decodePoint(m.objects[n][0])
		if err != nil {
			t.Fatal(err)
		}
		change(p)
		if ring != nil {
			p.Signature, p.KeyVersion, _ = ring.Sign(ctx, pointMessage(p))
		}
		raw, _ := encodePoint(p)
		delete(m.objects, n)
		m.objects[p.Sequence] = [][]byte{raw}
	}
	for name, a := range map[string]struct {
		attack func(m *memoryPoints)
		want   string
	}{
		"one removed":   {func(m *memoryPoints) { delete(m.objects, 3) }, "no genuine checkpoint 3"},
		"two exchanged": {func(m *memoryPoints) { m.objects[2], m.objects[3] = m.objects[3], m.objects[2] }, "no genuine checkpoint 2"},
		"one renumbered": {func(m *memoryPoints) {
			resign(m, nil, 3, func(p *domain.RemotePoint) { p.Sequence = 5 })
		}, "no genuine checkpoint 3"},
		"signed by another":   {func(m *memoryPoints) { resign(m, newKeyring(9), 2, func(*domain.RemotePoint) {}) }, "no genuine checkpoint 2"},
		"an event replaced":   {func(m *memoryPoints) { resign(m, nil, 2, func(p *domain.RemotePoint) { p.EventID = "evt_x" }) }, "no genuine checkpoint 2"},
		"one signed anew":     {func(m *memoryPoints) { resign(m, c.ring, 2, func(p *domain.RemotePoint) { p.Hash = []byte{1} }) }, "3 does not follow"},
		"a first with a past": {func(m *memoryPoints) { resign(m, c.ring, 1, func(p *domain.RemotePoint) { p.Previous = []byte{1} }) }, "1 does not follow"},
		"nothing genuine":     {func(m *memoryPoints) { m.objects = map[uint64][][]byte{1: {[]byte("{}")}} }, "no genuine checkpoint (1 object"},
	} {
		m := c.points.clone()
		a.attack(m)
		if s, err := VerifyRemotePoints(ctx, m, nil, c.ring.public(), nil); err == nil || !strings.Contains(err.Error(), a.want) {
			t.Errorf("%s: %+v, %v; want a refusal with %q", name, s, err, a.want)
		}
	}
	if s, err := VerifyRemotePoints(ctx, c.points, nil, c.ring.public(), c.store); err != nil || s.Count != 4 {
		t.Fatalf("the untouched series: %+v, %v", s, err)
	}
	// The first points, once their retention ended: verified from what is there, and said.
	late := c.points.clone()
	delete(late.objects, 1)
	if s, err := VerifyRemotePoints(ctx, late, nil, c.ring.public(), c.store); err != nil || s.Count != 3 || s.First.Sequence != 2 {
		t.Fatalf("a series that starts at 2: %+v, %v", s, err)
	}
	resign(late, c.ring, 2, func(p *domain.RemotePoint) { p.Previous = nil })
	if _, err := VerifyRemotePoints(ctx, late, nil, c.ring.public(), nil); err == nil || !strings.Contains(err.Error(), "2 does not follow") {
		t.Fatalf("a point 2 that names no point before it: %v", err)
	}
	c.store.keep = 3
	_, err := VerifyRemotePoints(ctx, c.points, nil, c.ring.public(), c.store)
	mustRefuse(t, "the last event gone from the database", err, domain.ErrRemotePointsDisagree, "not in the chain")
}

// What is signed is fixed: computed independently (Python's struct).
func TestPointMessage_IsFixed(t *testing.T) {
	p := &domain.RemotePoint{Sequence: 2, EventID: "evt_1", Hash: []byte{0xaa, 0xbb}, Previous: []byte{0xcc}, At: time.Unix(0, 1790000000123456000)}
	const want = "6f70656e62617374696f6e2e61756469742e72656d6f74652d636865636b706f696e742e7631000000000468656164000000056576745f3100000002aabb00000001cc000000000000000218d75b842b4eca00"
	if got := hex.EncodeToString(pointMessage(p)); got != want {
		t.Fatalf("signed bytes changed:\n%s\nwant\n%s", got, want)
	}
}

func TestDecodePoint_OnlyWhatWasSigned(t *testing.T) {
	ring := newKeyring(1)
	p := &domain.RemotePoint{Sequence: 1, EventID: "evt_1", Hash: []byte{1}, At: time.Unix(1790000000, 0).UTC()}
	p.Signature, p.KeyVersion, _ = ring.Sign(context.Background(), pointMessage(p))
	raw, _ := encodePoint(p)
	if got, err := decodePoint(raw); err != nil || !genuine(got, ring.public()) {
		t.Fatalf("%+v, %v", got, err)
	}
	change := func(field string, v any) []byte {
		var o map[string]any
		_ = json.Unmarshal(raw, &o)
		o[field] = v
		out, _ := json.Marshal(o)
		return out
	}
	// 2^64 nanoseconds later, the signed bytes are the same: the date shown would be a lie.
	later := p.At
	for i := 0; i < 2; i++ {
		later = later.Add(1<<63 - 1)
	}
	later = later.Add(2)
	if later.UnixNano() != p.At.UnixNano() {
		t.Fatal("the test's date does not wrap")
	}
	for name, content := range map[string][]byte{
		"a date that wraps":  change("at", later),
		"another kind":       change("kind", "archive"),
		"an unknown field":   change("note", "x"),
		"something after":    append(slices.Clone(raw), []byte("{}")...),
		"a hash not in hex":  change("hash", "zz"),
		"a previous not hex": change("previous", "zz"),
	} {
		if got, err := decodePoint(content); err == nil {
			t.Errorf("%s: read as %+v", name, got)
		}
	}
}
