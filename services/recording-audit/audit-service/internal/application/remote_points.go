package application

// The head of the chain, signed and kept off this host (ADR-0230).

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

// PointReader reads the series. A number may hold several versions: nothing written is ever
// replaced, and whoever holds only the storage's credentials can add to it.
type PointReader interface {
	// Sequences returns every number that holds something, ascending, without a repeat.
	Sequences(ctx context.Context) ([]uint64, error)
	// Versions returns everything kept under one number; what is too large to be a point is nil.
	Versions(ctx context.Context, sequence uint64) ([][]byte, error)
}

// PointStore is where the points are kept (ADR-0230): storage that deletes nothing before a date.
type PointStore interface {
	PointReader
	// Ready says whether the storage keeps what it is given, as the deployment declared.
	Ready(ctx context.Context) error
	Put(ctx context.Context, sequence uint64, content []byte) error
}

// PointSigner signs with a key that stays where it is (Transit).
type PointSigner interface {
	Sign(ctx context.Context, message []byte) (signature []byte, keyVersion uint64, err error)
}

// EventLookup finds the hash of one event; nil when the chain does not hold it.
type EventLookup interface {
	HashOf(ctx context.Context, id string) ([]byte, error)
}

type remotePoints struct {
	store  PointStore
	signer PointSigner
	keys   func() (domain.PointKeys, error) // read each time: a rotation adds a version while we run

	op      sync.Mutex // one load or publication at a time
	pending *domain.RemotePoint

	mu      sync.Mutex // guards what follows; never held during a call
	loaded  bool
	last    *domain.RemotePoint
	forked  error // two genuine points under one number: for good
	ignored int   // objects met that are not genuine points
}

// WithRemotePoints makes the service publish signed points of its chain to store, and verify the
// chain against them.
func (s *AuditService) WithRemotePoints(store PointStore, signer PointSigner, keys func() (domain.PointKeys, error)) *AuditService {
	s.remote = &remotePoints{store: store, signer: signer, keys: keys}
	return s
}

// RemotePointStatus is the last point this process knows, nil if none, and how many objects it met
// in the storage that are not genuine points: noise, or someone who holds its credentials.
func (s *AuditService) RemotePointStatus() (last *domain.RemotePoint, ignored int) {
	if s.remote == nil {
		return nil, 0
	}
	s.remote.mu.Lock()
	defer s.remote.mu.Unlock()
	return s.remote.last, s.remote.ignored
}

func (r *remotePoints) ignore(n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ignored += n
}

func (r *remotePoints) state() (last *domain.RemotePoint, loaded bool, forked error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last, r.loaded, r.forked
}

func (r *remotePoints) set(last *domain.RemotePoint, forked error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.last, r.forked, r.loaded = last, forked, true
}

// PublishRemotePoint signs and stores a point for the head of the chain, if it has moved since the
// last one; it says whether it stored one. It never vouches for a chain that no longer holds the
// event of the last point: a database cut or rewritten is refused, before and after a restart.
//
// The head is the last event this process wrote, as for an anchor (ADR-0028). After a restart it
// is the store's, and only once the whole chain verified.
func (s *AuditService) PublishRemotePoint(ctx context.Context) (bool, error) {
	r := s.remote
	if r == nil {
		return false, nil
	}
	r.op.Lock()
	defer r.op.Unlock()
	if err := r.load(ctx); err != nil {
		return false, err
	}
	last, _, _ := r.state()
	if err := s.stillHolds(ctx, last); err != nil {
		return false, err
	}
	if r.pending == nil {
		s.mu.Lock()
		head := s.tip
		s.mu.Unlock()
		if head == nil {
			tail, err := s.store.Last(ctx)
			if err != nil {
				return false, err
			}
			if tail == nil || last != nil && tail.ID == last.EventID {
				return false, nil // nothing new since the last point: no need to verify it all again
			}
			chain, err := s.verifiedRetained(ctx)
			if err != nil {
				return false, fmt.Errorf("the chain found at start does not verify, no point vouches for it: %w", err)
			}
			if n := len(chain.events); n > 0 {
				head = chain.events[n-1]
			}
		}
		if head == nil || last != nil && head.ID == last.EventID {
			return false, nil
		}
		p := &domain.RemotePoint{Sequence: 1, EventID: head.ID, Hash: head.Hash, At: s.now().UTC().Truncate(time.Microsecond)}
		if last != nil {
			p.Sequence, p.Previous = last.Sequence+1, pointDigest(last)
		}
		if err := r.sign(ctx, p); err != nil {
			return false, err
		}
		r.pending = p
	}
	if err := r.put(ctx, r.pending); err != nil {
		return false, err
	}
	r.set(r.pending, nil)
	r.pending = nil
	return true, nil
}

// stillHolds: the chain holds the event of the last point, with the hash that was signed.
func (s *AuditService) stillHolds(ctx context.Context, last *domain.RemotePoint) error {
	if last == nil {
		return nil
	}
	lookup, ok := s.store.(EventLookup)
	if !ok {
		return errors.New("this store cannot look an event up: no remote checkpoint")
	}
	hash, err := lookup.HashOf(ctx, last.EventID)
	if err != nil {
		return err
	}
	return pointHolds(last, hash)
}

func pointHolds(p *domain.RemotePoint, hash []byte) error {
	if hash == nil {
		return fmt.Errorf("%w: remote checkpoint %d names event %s, which is not in the chain — the chain was cut or rewritten", domain.ErrRemotePointsDisagree, p.Sequence, p.EventID)
	}
	if !bytes.Equal(hash, p.Hash) {
		return fmt.Errorf("%w: remote checkpoint %d: event %s does not have the hash that was signed — the chain was rewritten", domain.ErrRemotePointsDisagree, p.Sequence, p.EventID)
	}
	return nil
}

func (r *remotePoints) sign(ctx context.Context, p *domain.RemotePoint) error {
	keys, err := r.keys()
	if err != nil {
		return err
	}
	if p.Signature, p.KeyVersion, err = r.signer.Sign(ctx, pointMessage(p)); err != nil {
		return err
	}
	if _, held := keys[p.KeyVersion]; !held {
		return fmt.Errorf("signed with version %d of the key, whose public key is not in the file of public keys: export it there", p.KeyVersion)
	}
	if !genuine(p, keys) {
		return fmt.Errorf("the signature does not verify under the public key of version %d: the file of public keys is not this key's", p.KeyVersion)
	}
	return nil
}

// put stores p unless its number already holds it: the answer to an earlier try may have been
// lost. Another genuine point there means that someone else signs: refused, for good.
func (r *remotePoints) put(ctx context.Context, p *domain.RemotePoint) error {
	keys, err := r.keys()
	if err != nil {
		return err
	}
	there, ignored, _, err := readPoint(ctx, r.store, keys, p.Sequence)
	r.ignore(ignored)
	if err == nil && there != nil && !samePoint(there, p) {
		err = forkAt(p.Sequence)
	}
	if err != nil {
		if errors.Is(err, domain.ErrRemotePointsDisagree) {
			last, _, _ := r.state()
			r.set(last, err)
		}
		return err
	}
	if there != nil {
		return nil
	}
	content, err := encodePoint(p)
	if err != nil {
		return err
	}
	return r.store.Put(ctx, p.Sequence, content)
}

// load reads, once, the last genuine point of the series. The caller holds r.op.
func (r *remotePoints) load(ctx context.Context) error {
	if _, loaded, forked := r.state(); loaded {
		return forked
	}
	unavailable := func(err error) error { return fmt.Errorf("%w: %v", domain.ErrRemotePointsUnavailable, err) }
	if err := r.store.Ready(ctx); err != nil {
		return unavailable(err)
	}
	keys, err := r.keys()
	if err != nil {
		return unavailable(err)
	}
	sequences, err := r.store.Sequences(ctx)
	if err != nil {
		return unavailable(err)
	}
	unheld := uint64(0)
	for i := len(sequences) - 1; i >= 0; i-- {
		p, ignored, version, err := readPoint(ctx, r.store, keys, sequences[i])
		if errors.Is(err, domain.ErrRemotePointsDisagree) {
			r.set(nil, err)
			return err
		}
		if err != nil {
			return unavailable(err)
		}
		r.ignore(ignored)
		if p != nil {
			r.set(p, nil)
			return nil
		}
		unheld = max(unheld, version)
	}
	if unheld > 0 {
		// A series started here would sign other points under the numbers of one that a key we were
		// not given may vouch for. What merely is not a point does not stop anything.
		return unavailable(fmt.Errorf("the bucket holds checkpoints of version %d of the key and none we can verify: put its public key back in the file", unheld))
	}
	r.set(nil, nil)
	return nil
}

// agreesWith checks the events of the chain against the last remote point, which must have been read
// before them: a point published in between names an event they do not hold.
func agreesWith(last *domain.RemotePoint, forked error, events []*domain.Event) error {
	if forked != nil {
		return forked
	}
	if last == nil {
		return nil
	}
	if at := indexOf(events, last.EventID); at >= 0 {
		return pointHolds(last, events[at].Hash)
	}
	return pointHolds(last, nil)
}

// PointSeries is what VerifyRemotePoints reports of a series that verified.
type PointSeries struct {
	Count       int
	First, Last *domain.RemotePoint
	Ignored     int // objects that are not genuine points: noise, or someone trying
}

// VerifyRemotePoints verifies a series with nothing but the public keys: every number from the first
// present to the last holds one genuine point, each naming the one before. A start other than 1 is
// what is left once the retention of the first points ended: the caller must say it. A missing end
// cannot be told from a series that stops there: the date of the last point is all there is. With events, each point's event
// must also be in the chain with the hash that was signed: that is what betrays a chain rewritten
// by whoever holds the chain key. It reports nothing unless all of it verified.
func VerifyRemotePoints(ctx context.Context, from PointReader, keys domain.PointKeys, events EventLookup) (*PointSeries, error) {
	sequences, err := from.Sequences(ctx)
	if err != nil {
		return nil, err
	}
	out := &PointSeries{}
	for _, n := range sequences {
		p, ignored, _, err := readPoint(ctx, from, keys, n)
		if err != nil {
			return nil, err
		}
		out.Ignored += ignored
		if p == nil {
			continue
		}
		if out.Last != nil && n != out.Last.Sequence+1 {
			return nil, fmt.Errorf("%w: no genuine checkpoint %d, but there is a checkpoint %d (%d object(s) no public key given vouches for)", domain.ErrRemotePointsDisagree, out.Last.Sequence+1, n, out.Ignored)
		}
		if out.Last != nil && !bytes.Equal(p.Previous, pointDigest(out.Last)) || out.Last == nil && (n == 1) != (len(p.Previous) == 0) {
			return nil, fmt.Errorf("%w: checkpoint %d does not follow the one before it", domain.ErrRemotePointsDisagree, n)
		}
		if events != nil {
			hash, err := events.HashOf(ctx, p.EventID)
			if err != nil {
				return nil, err
			}
			if err := pointHolds(p, hash); err != nil {
				return nil, err
			}
		}
		if out.First == nil {
			out.First = p
		}
		out.Last = p
		out.Count++
	}
	if out.Count == 0 {
		return nil, fmt.Errorf("no genuine checkpoint (%d object(s) no public key given vouches for)", out.Ignored)
	}
	return out, nil
}

// readPoint returns the genuine point kept under a number, nil if there is none, and how many
// objects there are not genuine — with the highest version of the key, not held, one of them claims.
// Two different genuine points are a refusal: the signer was used
// to rewrite the past.
func readPoint(ctx context.Context, from PointReader, keys domain.PointKeys, sequence uint64) (point *domain.RemotePoint, ignored int, unheld uint64, err error) {
	versions, err := from.Versions(ctx, sequence)
	if err != nil {
		return nil, 0, 0, err
	}
	for _, content := range versions {
		p, err := decodePoint(content)
		if err != nil || p.Sequence != sequence {
			ignored++
			continue
		}
		if _, held := keys[p.KeyVersion]; !held {
			unheld = max(unheld, p.KeyVersion)
		}
		if !genuine(p, keys) {
			ignored++
			continue
		}
		if point != nil && !samePoint(point, p) {
			return nil, ignored, unheld, forkAt(sequence)
		}
		point = p
	}
	return point, ignored, unheld, nil
}

func forkAt(sequence uint64) error {
	return fmt.Errorf("%w: two different checkpoints %d are both signed — the past was rewritten by whoever could sign", domain.ErrRemotePointsDisagree, sequence)
}

func genuine(p *domain.RemotePoint, keys domain.PointKeys) bool {
	key, held := keys[p.KeyVersion]
	return held && ed25519.Verify(key, pointMessage(p), p.Signature)
}

func samePoint(a, b *domain.RemotePoint) bool { return bytes.Equal(pointMessage(a), pointMessage(b)) }

func pointDigest(p *domain.RemotePoint) []byte {
	sum := sha256.Sum256(pointMessage(p))
	return sum[:]
}

// pointTag starts what is signed: this signature can never be taken for one of anything else.
const pointTag = "openbastion.audit.remote-checkpoint.v1\x00"

// pointHead is the kind of a point that names a head of the chain.
const pointHead = "head"

// pointMessage is what is signed: each field after its length, the numbers on 8 bytes.
func pointMessage(p *domain.RemotePoint) []byte {
	var b bytes.Buffer
	b.WriteString(pointTag)
	for _, field := range [][]byte{[]byte(pointHead), []byte(p.EventID), p.Hash, p.Previous} {
		_ = binary.Write(&b, binary.BigEndian, uint32(len(field)))
		b.Write(field)
	}
	_ = binary.Write(&b, binary.BigEndian, p.Sequence)
	_ = binary.Write(&b, binary.BigEndian, uint64(p.At.UnixNano()))
	return b.Bytes()
}

// pointObject is a point as it is stored.
type pointObject struct {
	Kind       string    `json:"kind"`
	Sequence   uint64    `json:"sequence"`
	EventID    string    `json:"event_id"`
	Hash       string    `json:"hash"`
	At         time.Time `json:"at"`
	Previous   string    `json:"previous"`
	KeyVersion uint64    `json:"key_version"`
	Signature  []byte    `json:"signature"`
}

func encodePoint(p *domain.RemotePoint) ([]byte, error) {
	return json.Marshal(pointObject{Kind: pointHead, Sequence: p.Sequence, EventID: p.EventID, Hash: hex.EncodeToString(p.Hash),
		At: p.At, Previous: hex.EncodeToString(p.Previous), KeyVersion: p.KeyVersion, Signature: p.Signature})
}

func decodePoint(content []byte) (*domain.RemotePoint, error) {
	var o pointObject
	dec := json.NewDecoder(bytes.NewReader(content))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&o); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) || o.Kind != pointHead {
		return nil, errors.New("not a checkpoint")
	}
	// What is signed is nanoseconds: a date they cannot hold would read as another one, and be
	// vouched for all the same.
	if !o.At.Equal(time.Unix(0, o.At.UnixNano())) {
		return nil, errors.New("not a checkpoint: its date is out of range")
	}
	hash, err := hex.DecodeString(o.Hash)
	if err != nil {
		return nil, err
	}
	previous, err := hex.DecodeString(o.Previous)
	if err != nil {
		return nil, err
	}
	return &domain.RemotePoint{Sequence: o.Sequence, EventID: o.EventID, Hash: hash, At: o.At, Previous: previous, KeyVersion: o.KeyVersion, Signature: o.Signature}, nil
}
