package infrastructure

import (
	"context"
	"crypto/ed25519"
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
	pointPrefix = "points/v1/"
	maxListed   = objectlock.MaxListedVersions // beyond, a refusal, never a partial list
	maxVersions = 10_000                       // versions of one number
)

var pointKey = regexp.MustCompile(`^points/v1/([0-9]{20})\.json$`)

func pointObjectKey(sequence uint64) string {
	return fmt.Sprintf("%s%020d.json", pointPrefix, sequence)
}

// ValidPointKey says whether key is one an S3PointStore writes.
func ValidPointKey(key string) bool {
	_, ok := pointSequence(key)
	return ok
}

func pointSequence(key string) (uint64, bool) {
	m := pointKey.FindStringSubmatch(key)
	if m == nil {
		return 0, false
	}
	n, err := strconv.ParseUint(m[1], 10, 64)
	return n, err == nil && n > 0
}

// S3PointStore keeps the signed checkpoints of the chain in a bucket whose objects cannot be
// deleted before the end of their retention (ADR-0230).
type S3PointStore struct{ *objectlock.Store }

func (s S3PointStore) Put(ctx context.Context, sequence uint64, content []byte) error {
	_, err := s.Store.Put(ctx, pointObjectKey(sequence), content)
	return err
}

// Sequences lists the whole series: 1 000 versions a request, 105 000 points a year at one every
// 300 s. An object whose name is not a checkpoint's is ignored: this store writes none.
func (s S3PointStore) Sequences(ctx context.Context) ([]uint64, error) {
	versions, err := s.ListVersions(ctx, pointPrefix, maxListed)
	if err != nil {
		return nil, err
	}
	var out []uint64
	for _, v := range versions {
		if n, ok := pointSequence(v.Key); ok {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// Versions reads every version of one number. What a delete marker hides is read all the same.
func (s S3PointStore) Versions(ctx context.Context, sequence uint64) ([][]byte, error) {
	key := pointObjectKey(sequence)
	versions, err := s.ListVersionsForKey(ctx, key, maxVersions)
	if err != nil {
		return nil, err
	}
	var out [][]byte
	for _, v := range versions {
		if v.IsDeleteMarker {
			continue
		}
		if v.Size > MaxPointBytes {
			out = append(out, nil)
			continue
		}
		content, err := s.Get(ctx, key, v.VersionID)
		if err != nil {
			return nil, err
		}
		out = append(out, content)
	}
	return out, nil
}

// DirPointReader reads a copy of the checkpoints: files named as the objects are,
// <number on 20 digits>.json, at any depth. Another version of a number, if the copy has some, is
// <number on 20 digits>.json.<anything>.
type DirPointReader struct{ files map[uint64][]string }

var pointFile = regexp.MustCompile(`^([0-9]{20})\.json(\..+)?$`)

func NewDirPointReader(dir string) (*DirPointReader, error) {
	if dir == "" || !filepath.IsAbs(dir) {
		return nil, errors.New("the directory of the checkpoints must be an absolute path")
	}
	r := &DirPointReader{files: map[uint64][]string{}}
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
		return nil
	})
	if err != nil {
		return nil, err
	}
	return r, nil
}

func (r *DirPointReader) Sequences(context.Context) ([]uint64, error) {
	out := make([]uint64, 0, len(r.files))
	for n := range r.files {
		out = append(out, n)
	}
	slices.Sort(out)
	return out, nil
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
