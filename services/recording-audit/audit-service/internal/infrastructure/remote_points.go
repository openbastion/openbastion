package infrastructure

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/openbastion/openbastion/pkg/objectlock"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

// MaxPointBytes bounds a stored checkpoint: larger, it is not one.
const MaxPointBytes = 4096

const (
	pointPrefix   = "points/v1/"
	archivePrefix = "archives/v1/"
	maxListed     = objectlock.MaxListedVersions // beyond, a refusal, never a partial list
	maxVersions   = 10_000                       // versions of one number
)

// The point of an archive is named so, so that the last one is found without reading months of heads.
var pointKey = regexp.MustCompile(`^points/v1/([0-9]{20})(\.archive)?\.json$`)

func pointObjectKey(sequence uint64, archive bool) string {
	if archive {
		return fmt.Sprintf("%s%020d.archive.json", pointPrefix, sequence)
	}
	return fmt.Sprintf("%s%020d.json", pointPrefix, sequence)
}

// ValidArchiveKey says whether key is the one an S3PointStore gives the copy of an archive.
func ValidArchiveKey(key string) bool {
	name, ok := strings.CutPrefix(key, archivePrefix)
	return ok && archiveName.MatchString(name)
}

// ValidPointKey says whether key is one an S3PointStore writes.
func ValidPointKey(key string) bool {
	_, _, ok := pointSequence(key)
	return ok
}

func pointSequence(key string) (n uint64, archive, ok bool) {
	m := pointKey.FindStringSubmatch(key)
	if m == nil {
		return 0, false, false
	}
	n, err := strconv.ParseUint(m[1], 10, 64)
	return n, m[2] != "", err == nil && n > 0
}

// S3PointStore keeps the signed checkpoints of the chain, and the copies of its archives, in a bucket
// whose objects cannot be deleted before the end of their retention (ADR-0230).
type S3PointStore struct {
	*objectlock.Store                   // the points
	Archives          *objectlock.Store // the same bucket, for objects of the size of an archive
}

func (s S3PointStore) Put(ctx context.Context, sequence uint64, archive bool, content []byte) error {
	_, err := s.Store.Put(ctx, pointObjectKey(sequence, archive), content)
	return err
}

// KeepArchive writes the copy and reads that very version back. A version that already holds these
// bytes is enough: each one written stays until the end of its retention.
func (s S3PointStore) KeepArchive(ctx context.Context, name string, content []byte) error {
	key := archivePrefix + name
	versions, err := s.Archives.ListVersionsForKey(ctx, key, maxVersions)
	if err != nil {
		return err
	}
	for _, v := range versions {
		if v.IsDeleteMarker || v.Size != int64(len(content)) {
			continue
		}
		there, err := s.Archives.Get(ctx, key, v.VersionID)
		if err != nil {
			return err
		}
		if bytes.Equal(there, content) {
			return nil
		}
	}
	version, err := s.Archives.Put(ctx, key, content)
	if err != nil {
		return err
	}
	there, err := s.Archives.Get(ctx, key, version)
	if err != nil {
		return err
	}
	if !bytes.Equal(there, content) {
		return fmt.Errorf("the copy of %s does not read back as written", name)
	}
	return nil
}

// Sequences lists the whole series: 1 000 versions a request, 105 000 points a year at one every
// 300 s. An object whose name is not a checkpoint's is ignored: this store writes none.
func (s S3PointStore) Sequences(ctx context.Context) (all, archives []uint64, err error) {
	versions, err := s.ListVersions(ctx, pointPrefix, maxListed)
	if err != nil {
		return nil, nil, err
	}
	for _, v := range versions {
		if n, archive, ok := pointSequence(v.Key); ok {
			all = append(all, n)
			if archive {
				archives = append(archives, n)
			}
		}
	}
	return ascending(all), ascending(archives), nil
}

func ascending(numbers []uint64) []uint64 {
	slices.Sort(numbers)
	return slices.Compact(numbers)
}

// Versions reads every version of one number, under either name. What a delete marker hides is read
// all the same.
func (s S3PointStore) Versions(ctx context.Context, sequence uint64) ([][]byte, error) {
	versions, err := s.ListVersions(ctx, fmt.Sprintf("%s%020d.", pointPrefix, sequence), maxVersions)
	if err != nil {
		return nil, err
	}
	var out [][]byte
	for _, v := range versions {
		if v.IsDeleteMarker || !ValidPointKey(v.Key) {
			continue
		}
		if v.Size > MaxPointBytes {
			out = append(out, nil)
			continue
		}
		content, err := s.Get(ctx, v.Key, v.VersionID)
		if err != nil {
			return nil, err
		}
		out = append(out, content)
	}
	return out, nil
}

// DirPointReader reads a copy of the checkpoints: files named as the objects are,
// <number on 20 digits>.json or .archive.json, and audit-YYYY-MM.jsonl, at any depth. Another
// version of an object, if the copy has some, has the same name followed by .<anything>.
type DirPointReader struct {
	files    map[uint64][]string
	archives map[string][]string
}

var (
	pointFile   = regexp.MustCompile(`^([0-9]{20})(?:\.archive)?\.json(\..+)?$`)
	archiveFile = regexp.MustCompile(`^(audit-[0-9]{4}-[0-9]{2}\.jsonl)(\..+)?$`)
)

func NewDirPointReader(dir string) (*DirPointReader, error) {
	if dir == "" || !filepath.IsAbs(dir) {
		return nil, errors.New("the directory of the checkpoints must be an absolute path")
	}
	r := &DirPointReader{files: map[uint64][]string{}, archives: map[string][]string{}}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if m := pointFile.FindStringSubmatch(d.Name()); m != nil {
			n, err := strconv.ParseUint(m[1], 10, 64)
			if err != nil {
				return fmt.Errorf("%s: not a checkpoint number", d.Name())
			}
			r.files[n] = append(r.files[n], path)
		}
		if m := archiveFile.FindStringSubmatch(d.Name()); m != nil {
			r.archives[m[1]] = append(r.archives[m[1]], path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return r, nil
}

// Find returns the events of the copy of the archive whose SHA-256 is sum, nil if there is none.
func (r *DirPointReader) Find(ctx context.Context, name string, sum []byte) ([]*domain.Event, error) {
	for _, path := range r.archives[name] {
		if info, err := os.Stat(path); err != nil {
			return nil, err
		} else if info.Size() > MaxArchiveBytes {
			continue // no archive this service signs is as large
		}
		raw, err := readArchiveFile(path, name)
		if err != nil {
			return nil, err
		}
		if got := sha256.Sum256(raw); !bytes.Equal(got[:], sum) {
			continue
		}
		events, _, err := parseArchive(ctx, name, raw)
		return events, err
	}
	return nil, nil
}

func (r *DirPointReader) Sequences(context.Context) (all, archives []uint64, err error) {
	out := make([]uint64, 0, len(r.files))
	for n := range r.files {
		out = append(out, n)
	}
	return ascending(out), nil, nil
}

func (r *DirPointReader) Versions(_ context.Context, sequence uint64) ([][]byte, error) {
	var out [][]byte
	for _, path := range r.files[sequence] {
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if info.Size() > MaxPointBytes {
			out = append(out, nil)
			continue
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		out = append(out, content)
	}
	return out, nil
}

// ReadPointKeys reads the public keys an administrator exported from Transit: one line per version
// of the key, "<version> <base64 of the Ed25519 public key>"; blank lines and # comments are free.
func ReadPointKeys(path string) (domain.PointKeys, error) {
	if path == "" || !filepath.IsAbs(path) {
		return nil, errors.New("the file of public keys must be an absolute path")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("the file of public keys cannot be read: %w", err)
	}
	keys := domain.PointKeys{}
	for i, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return nil, fmt.Errorf("the file of public keys, line %d: want a version and a key", i+1)
		}
		version, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil || version == 0 {
			return nil, fmt.Errorf("the file of public keys, line %d: the version is a number from 1", i+1)
		}
		key, err := base64.StdEncoding.DecodeString(fields[1])
		if err != nil || len(key) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("the file of public keys, line %d: not the base64 of an Ed25519 public key", i+1)
		}
		if _, twice := keys[version]; twice {
			return nil, fmt.Errorf("the file of public keys, line %d: version %d is there twice", i+1, version)
		}
		keys[version] = key
	}
	if len(keys) == 0 {
		return nil, errors.New("the file of public keys holds no key")
	}
	return keys, nil
}
