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
	"slices"
	"sync"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

// PointReader reads the series. A number may hold several versions: nothing written is ever
// replaced, and whoever holds only the storage's credentials can add to it.
type PointReader interface {
	// Sequences returns every number that holds something, ascending, without a repeat, and among
	// them those named as the point of an archive: a hint, only what is signed says what a point is.
	Sequences(ctx context.Context) (all, archives []uint64, err error)
	// Versions returns everything kept under one number; what is too large to be a point is nil.
	Versions(ctx context.Context, sequence uint64) ([][]byte, error)
}

// PointStore is where the points are kept (ADR-0230): storage that deletes nothing before a date.
type PointStore interface {
	PointReader
	// Ready says whether the storage keeps what it is given, as the deployment declared.
	Ready(ctx context.Context) error
	Put(ctx context.Context, sequence uint64, archive bool, content []byte) error
	// KeepArchive keeps a copy of an archive and returns once it was read back identical. One that
	// is already there is not written again.
	KeepArchive(ctx context.Context, name string, content []byte) error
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
	head    *domain.RemotePoint // the last point of a head
	archive *domain.RemotePoint // the last point of an archive
	forked  error               // two genuine points under one number: for good
	ignored int                 // objects met that are not genuine points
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

func (r *remotePoints) heads() (head, archive *domain.RemotePoint, forked error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.head, r.archive, r.forked
}

// add makes p the last point of the series.
func (r *remotePoints) add(p *domain.RemotePoint) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.last = p
	if p.Archive != nil {
		r.archive = p
	} else {
		r.head = p
	}
}

func (r *remotePoints) fork(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.forked, r.loaded = err, true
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
	if err := s.stillHolds(ctx); err != nil {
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
			if tail == nil || r.names(tail.ID) {
				return false, nil // nothing new since the last point: no need to verify it all again
			}
			chain, err := s.readRetained(ctx, func(*domain.Event) {})
			if err != nil {
				return false, fmt.Errorf("the chain found at start does not verify, no point vouches for it: %w", err)
			}
			if chain.last.id != "" {
				head = &domain.Event{ID: chain.last.id, Hash: chain.last.hash}
			}
		}
		if head == nil || r.names(head.ID) {
			return false, nil
		}
		err := r.append(ctx, &domain.RemotePoint{EventID: head.ID, Hash: head.Hash, At: s.now().UTC().Truncate(time.Microsecond)})
		return err == nil, err
	}
	err := r.flush(ctx)
	return err == nil, err
}

// names says whether the last points already name this event, as a head or as the end of an archive.
func (r *remotePoints) names(eventID string) bool {
	head, archive, _ := r.heads()
	return head != nil && head.EventID == eventID || archive != nil && archive.EventID == eventID
}

// append signs p as the next point and stores it. What was signed and not stored is kept, and goes
// first next time: its number may be taken already, by itself.
func (r *remotePoints) append(ctx context.Context, p *domain.RemotePoint) error {
	last, _, _ := r.state()
	p.Sequence = 1
	if last != nil {
		p.Sequence, p.Previous = last.Sequence+1, pointDigest(last)
	}
	if err := r.sign(ctx, p); err != nil {
		return err
	}
	r.pending = p
	return r.flush(ctx)
}

func (r *remotePoints) flush(ctx context.Context) error {
	if r.pending == nil {
		return nil
	}
	if err := r.put(ctx, r.pending); err != nil {
		return err
	}
	r.add(r.pending)
	r.pending = nil
	return nil
}

// stillHolds: the chain is still the one the last points signed. The caller loaded them.
func (s *AuditService) stillHolds(ctx context.Context) error {
	head, _, _ := s.remote.heads()
	lookup, ok := s.store.(EventLookup)
	if !ok {
		return errors.New("this store cannot look an event up: no remote checkpoint")
	}
	return s.agreesWith(ctx, head, func(id string) ([]byte, error) { return lookup.HashOf(ctx, id) })
}

// agreesWith checks the chain against the last points: the event of the last head is there with the
// hash that was signed, unless it left with a signed archive; and the last signed archive is one the
// anchor file vouches for, unless its events are still there.
//
// The order of the reads is what keeps an archiving that runs meanwhile from reading as a cut: head
// was read before the events hashOf looks into — one signed since names an event they may not hold
// —, the archive and the checkpoints are read after: both are written before anything is deleted.
func (s *AuditService) agreesWith(ctx context.Context, head *domain.RemotePoint, hashOf func(id string) ([]byte, error)) error {
	if head != nil {
		hash, err := hashOf(head.EventID)
		if err != nil {
			return err
		}
		_, archive, _ := s.remote.heads()
		left := hash == nil && archive != nil && archive.Sequence > head.Sequence && archive.HeadsArchived
		if !left {
			if err := pointHolds(head, hash); err != nil {
				return err
			}
		}
	}
	_, archive, _ := s.remote.heads()
	if archive == nil {
		return nil
	}
	hash, err := hashOf(archive.EventID)
	if err != nil {
		return err
	}
	if hash != nil {
		return pointHolds(archive, hash)
	}
	var checkpoints []domain.Checkpoint
	if s.anchors != nil {
		if checkpoints, err = s.anchors.Checkpoints(ctx); err != nil {
			return fmt.Errorf("%w: %v", domain.ErrAnchorsUnavailable, err)
		}
	}
	if !slices.ContainsFunc(checkpoints, func(c domain.Checkpoint) bool { return sameArchive(&c, archive.Archive) }) {
		return fmt.Errorf("%w: remote checkpoint %d signed archive %s, whose events are neither in the database nor vouched for by the anchor file", domain.ErrRemotePointsDisagree, archive.Sequence, archive.Archive.Archive)
	}
	return nil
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
			r.fork(err)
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
	return r.store.Put(ctx, p.Sequence, p.Archive != nil, content)
}

// load reads, once, the last genuine points of the series. The caller holds r.op.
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
	sequences, archives, err := r.store.Sequences(ctx)
	if err != nil {
		return unavailable(err)
	}
	var last, head, archive *domain.RemotePoint
	read := func(n uint64) (*domain.RemotePoint, uint64, error) {
		p, ignored, unheld, err := readPoint(ctx, r.store, keys, n)
		if errors.Is(err, domain.ErrRemotePointsDisagree) {
			r.fork(err)
			return nil, 0, err
		}
		if err != nil {
			return nil, 0, unavailable(err)
		}
		r.ignore(ignored)
		return p, unheld, nil
	}
	unheld := uint64(0)
	for i := len(sequences) - 1; i >= 0 && head == nil; i-- {
		p, version, err := read(sequences[i])
		if err != nil {
			return err
		}
		switch {
		case p == nil:
			unheld = max(unheld, version)
			continue
		case p.Archive == nil:
			head = p
		case archive == nil:
			archive = p
		}
		if last == nil {
			last = p
		}
	}
	if last == nil && unheld > 0 {
		// A series started here would sign other points under the numbers of one that a key we were
		// not given may vouch for. What merely is not a point does not stop anything.
		return unavailable(missingKey(unheld))
	}
	for i := len(archives) - 1; i >= 0 && archive == nil && last != nil; i-- {
		if archives[i] > last.Sequence {
			continue // not a point: the last one is known
		}
		p, version, err := read(archives[i])
		if err != nil {
			return err
		}
		if p == nil && version > 0 {
			// No genuine point has this number, so this is not noise beside one.
			return unavailable(missingKey(version))
		}
		if p != nil && p.Archive != nil {
			archive = p
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.last, r.head, r.archive, r.loaded = last, head, archive, true
	return nil
}

func missingKey(version uint64) error {
	return fmt.Errorf("the bucket holds checkpoints of version %d of the key that we cannot verify: put its public key back in the file", version)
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

// The kinds of a point: a head of the chain, or an archive that left the database.
const (
	pointHead    = "head"
	pointArchive = "archive"
)

// pointMessage is what is signed: each field after its length, then the numbers on 8 bytes.
func pointMessage(p *domain.RemotePoint) []byte {
	fields := [][]byte{[]byte(pointHead), []byte(p.EventID), p.Hash, p.Previous}
	numbers := []uint64{p.Sequence, uint64(p.At.UnixNano())}
	if c := p.Archive; c != nil {
		fields = [][]byte{[]byte(pointArchive), []byte(c.Archive), c.SHA256, []byte(c.FirstID), c.PrevHash, []byte(c.LastID), c.LastHash, []byte(c.KeyID), p.Previous}
		all := uint64(0)
		if p.HeadsArchived {
			all = 1
		}
		numbers = append(numbers, uint64(c.Count), uint64(c.LastVersion), uint64(c.AnchorsCovered), uint64(c.At.UnixNano()), all)
	}
	var b bytes.Buffer
	b.WriteString(pointTag)
	for _, field := range fields {
		_ = binary.Write(&b, binary.BigEndian, uint32(len(field)))
		b.Write(field)
	}
	for _, n := range numbers {
		_ = binary.Write(&b, binary.BigEndian, n)
	}
	return b.Bytes()
}

// hexBytes are bytes written in hexadecimal.
type hexBytes []byte

func (h hexBytes) MarshalText() ([]byte, error) { return []byte(hex.EncodeToString(h)), nil }

func (h *hexBytes) UnmarshalText(text []byte) (err error) {
	*h, err = hex.DecodeString(string(text))
	return err
}

// pointObject is a point as it is stored. It holds nothing that is not signed.
type pointObject struct {
	Kind       string         `json:"kind"`
	Sequence   uint64         `json:"sequence"`
	EventID    string         `json:"event_id,omitempty"` // of a head
	Hash       hexBytes       `json:"hash,omitempty"`     // of a head
	Archive    *archiveObject `json:"archive,omitempty"`
	At         time.Time      `json:"at"`
	Previous   hexBytes       `json:"previous"`
	KeyVersion uint64         `json:"key_version"`
	Signature  []byte         `json:"signature"`
}

// archiveObject is a checkpoint of ADR-0032, without its MAC.
type archiveObject struct {
	Name           string    `json:"name"`
	SHA256         hexBytes  `json:"sha256"`
	Count          int       `json:"count"`
	FirstID        string    `json:"first_id"`
	PrevHash       hexBytes  `json:"prev_hash"`
	LastID         string    `json:"last_id"`
	LastHash       hexBytes  `json:"last_hash"`
	LastVersion    int       `json:"last_version"`
	AnchorsCovered int       `json:"anchors_covered"`
	KeyID          string    `json:"key_id"`
	At             time.Time `json:"at"`
	HeadsArchived  bool      `json:"heads_archived"`
}

func encodePoint(p *domain.RemotePoint) ([]byte, error) {
	o := pointObject{Kind: pointHead, Sequence: p.Sequence, EventID: p.EventID, Hash: p.Hash,
		At: p.At, Previous: p.Previous, KeyVersion: p.KeyVersion, Signature: p.Signature}
	if c := p.Archive; c != nil {
		o.Kind, o.EventID, o.Hash = pointArchive, "", nil
		o.Archive = &archiveObject{Name: c.Archive, SHA256: c.SHA256, Count: c.Count, FirstID: c.FirstID, PrevHash: c.PrevHash, LastID: c.LastID,
			LastHash: c.LastHash, LastVersion: c.LastVersion, AnchorsCovered: c.AnchorsCovered, KeyID: c.KeyID, At: c.At, HeadsArchived: p.HeadsArchived}
	}
	return json.Marshal(o)
}

func decodePoint(content []byte) (*domain.RemotePoint, error) {
	var o pointObject
	dec := json.NewDecoder(bytes.NewReader(content))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&o); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("not a checkpoint")
	}
	p := &domain.RemotePoint{Sequence: o.Sequence, EventID: o.EventID, Hash: o.Hash, At: o.At, Previous: o.Previous, KeyVersion: o.KeyVersion, Signature: o.Signature}
	switch a := o.Archive; {
	case o.Kind == pointHead && a == nil:
	case o.Kind == pointArchive && a != nil && o.EventID == "" && len(o.Hash) == 0 && signable(a.At):
		p.EventID, p.Hash, p.HeadsArchived = a.LastID, a.LastHash, a.HeadsArchived
		p.Archive = &domain.Checkpoint{Archive: a.Name, SHA256: a.SHA256, Count: a.Count, FirstID: a.FirstID, PrevHash: a.PrevHash, LastID: a.LastID,
			LastHash: a.LastHash, LastVersion: a.LastVersion, AnchorsCovered: a.AnchorsCovered, KeyID: a.KeyID, At: a.At}
	default:
		return nil, errors.New("not a checkpoint")
	}
	if !signable(p.At) {
		return nil, errors.New("not a checkpoint: its date is out of range")
	}
	return p, nil
}

// signable: what is signed is nanoseconds. A date they cannot hold would read as another one, and
// be vouched for all the same.
func signable(t time.Time) bool { return t.Equal(time.Unix(0, t.UnixNano())) }
