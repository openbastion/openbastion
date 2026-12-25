package domain

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
)

// unattestedDomain separates the MAC of an entry from every other use of the key.
const unattestedDomain = "openbastion/session-metadata-unattested/v1\x00"

// UnattestedRevision is one revision of a session not known to be attested (ADR-0234): its digest,
// the digest of the revision it was made from (zero for the first), and a MAC under KeyID.
type UnattestedRevision struct {
	MetadataHead
	Previous [sha256.Size]byte
	MAC      []byte
}

func unattestedMAC(key MetadataKey, sessionID string, r UnattestedRevision) []byte {
	m := hmac.New(sha256.New, key.Key)
	m.Write([]byte(unattestedDomain))
	str := func(v string) {
		m.Write(binary.BigEndian.AppendUint32(nil, uint32(len(v))))
		m.Write([]byte(v))
	}
	str(sessionID)
	m.Write(binary.BigEndian.AppendUint64(nil, r.Revision))
	str(key.ID)
	m.Write(r.Previous[:])
	m.Write(r.Digest[:])
	return m.Sum(nil)
}

// SignUnattested is the entry of the revision that key signed, made from previous.
func SignUnattested(key MetadataKey, sessionID string, revision uint64, previous, digest [sha256.Size]byte) UnattestedRevision {
	r := UnattestedRevision{MetadataHead: MetadataHead{Revision: revision, Digest: digest, KeyID: key.ID}, Previous: previous}
	r.MAC = unattestedMAC(key, sessionID, r)
	return r
}

// VerifyUnattested checks that entries lead from head to the revision last, one by one: each signed
// for this session under a key the Broker holds, each made from the one before. Any doubt is
// ErrMetadataIntegrity.
func VerifyUnattested(keys []MetadataKey, sessionID string, head, last MetadataHead, entries []UnattestedRevision) error {
	at := head
	for _, e := range entries {
		if e.Revision != at.Revision+1 || e.Previous != at.Digest || !signedUnattested(keys, sessionID, e) {
			return ErrMetadataIntegrity
		}
		at = e.MetadataHead
	}
	if at.Revision != last.Revision || at.Digest != last.Digest {
		return ErrMetadataIntegrity
	}
	return nil
}

func signedUnattested(keys []MetadataKey, sessionID string, e UnattestedRevision) bool {
	for _, k := range keys {
		if k.ID == e.KeyID && len(k.Key) == MetadataKeyBytes {
			return hmac.Equal(e.MAC, unattestedMAC(k, sessionID, e))
		}
	}
	return false
}
