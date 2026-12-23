package infrastructure

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/openbastion/openbastion/pkg/objectlock"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

func TestPointKeys_NamesOnlyWhatTheStoreWrites(t *testing.T) {
	if got := pointObjectKey(42, false); got != "points/v1/00000000000000000042.json" || !ValidPointKey(got) {
		t.Fatalf("key of number 42: %q", got)
	}
	if got := pointObjectKey(42, true); got != "points/v1/00000000000000000042.archive.json" || !ValidPointKey(got) {
		t.Fatalf("key of an archive's point: %q", got)
	}
	if !ValidArchiveKey("archives/v1/audit-2025-01.jsonl") {
		t.Fatal("the copy of an archive has no key")
	}
	for _, key := range []string{"archives/v1/x.jsonl", "audit-2025-01.jsonl", "points/v1/audit-2025-01.jsonl", "archives/v1/../audit-2025-01.jsonl"} {
		if ValidArchiveKey(key) {
			t.Errorf("%s: accepted", key)
		}
	}
	for _, key := range []string{"points/v1/00000000000000000000.json", "points/v1/42.json", "points/v1/00000000000000000042.json.bak",
		"x/points/v1/00000000000000000042.json", "points/v2/00000000000000000042.json", "points/v1/99999999999999999999.json"} {
		if ValidPointKey(key) {
			t.Errorf("%s: accepted", key)
		}
	}
}

// One point every 300 s for nine years: a series that no longer lists is one nobody verifies.
func TestS3PointStore_ListsNineYearsOfPoints(t *testing.T) {
	if years := 9 * 365 * 24 * 12; maxListed < years {
		t.Fatalf("%d versions listed at most, nine years are %d", maxListed, years)
	}
}

func TestDirPointReader_ReadsACopyAtAnyDepth(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("points/v1/00000000000000000002.json", "two")
	write("points/v1/00000000000000000001.json", "one")
	write("versions/00000000000000000001.json.v2", "one again")
	write("points/v1/00000000000000000003.json", strings.Repeat("x", MaxPointBytes+1))
	write("points/v1/00000000000000000004.archive.json", "four")
	write("README.txt", "not a point")
	r, err := NewDirPointReader(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, _, _ := r.Sequences(ctx); !slices.Equal(got, []uint64{1, 2, 3, 4}) {
		t.Fatalf("Sequences = %v", got)
	}
	if got, err := r.Versions(ctx, 1); err != nil || len(got) != 2 || !bytes.Equal(got[0], []byte("one")) || !bytes.Equal(got[1], []byte("one again")) {
		t.Fatalf("Versions(1) = %q, %v; want both", got, err)
	}
	if got, err := r.Versions(ctx, 4); err != nil || len(got) != 1 || string(got[0]) != "four" {
		t.Fatalf("Versions(4) = %q, %v", got, err)
	}
	if got, err := r.Versions(ctx, 3); err != nil || len(got) != 1 || got[0] != nil {
		t.Fatalf("too large to be a point: %d versions, %v; want one, not read", len(got), err)
	}
	for _, bad := range []string{"", "relative", filepath.Join(dir, "nope")} {
		if _, err := NewDirPointReader(bad); err == nil {
			t.Errorf("%q: accepted", bad)
		}
	}
}

func TestDirPointReader_FindsTheCopyOfAnArchiveByItsBytes(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	const name = "audit-2025-01.jsonl"
	a, err := NewFileArchiver(dir)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2025, 1, 3, 9, 0, 0, 0, time.UTC)
	sum, err := a.Write(ctx, name, []*domain.Event{{ID: "evt_1", Timestamp: at, Action: "session.read", ResourceType: "session", Hash: []byte{1}, HashVersion: 4}})
	if err != nil {
		t.Fatal(err)
	}
	// The genuine copy is one version among others.
	if err := os.Rename(filepath.Join(dir, name), filepath.Join(dir, name+".v2")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("another\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := NewDirPointReader(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := r.Find(ctx, name, sum); err != nil || len(got) != 1 || got[0].ID != "evt_1" {
		t.Fatalf("Find = %+v, %v", got, err)
	}
	if got, err := r.Find(ctx, name, make([]byte, 32)); err != nil || got != nil {
		t.Fatalf("bytes nobody has: %+v, %v", got, err)
	}
	if got, err := r.Find(ctx, "audit-2025-02.jsonl", sum); err != nil || got != nil {
		t.Fatalf("another archive: %+v, %v", got, err)
	}
}

func TestS3PointStore_KeepsAnArchiveOnce_AndReadsItBack(t *testing.T) {
	var versions [][]byte
	corrupt, puts := false, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch q := r.URL.Query(); {
		case q.Has("versions"):
			fmt.Fprint(w, `<ListVersionsResult><IsTruncated>false</IsTruncated>`)
			for i, v := range versions {
				fmt.Fprintf(w, `<Version><Key>%s</Key><VersionId>%d</VersionId><LastModified>2026-12-23T15:00:00Z</LastModified><Size>%d</Size></Version>`, q.Get("prefix"), i, len(v))
			}
			fmt.Fprint(w, `</ListVersionsResult>`)
		case r.Method == http.MethodPost || q.Has("partNumber"):
			t.Error("written in several requests")
			w.WriteHeader(http.StatusForbidden)
		case r.Method == http.MethodPut:
			puts++
			body := make([]byte, 17<<20) // all the content of the test is zeros and one last byte
			raw, _ := io.ReadAll(r.Body)
			if i := bytes.LastIndexByte(raw, 0); i >= 0 && !corrupt {
				body[len(body)-1] = raw[i+1]
			}
			versions = append(versions, body)
			w.Header().Set("x-amz-version-id", fmt.Sprint(len(versions)-1))
			w.Header().Set("ETag", `"e"`)
		default:
			n, _ := strconv.Atoi(q.Get("versionId"))
			w.Header().Set("ETag", `"e"`)
			w.Header().Set("Last-Modified", "Wed, 23 Dec 2026 15:00:00 GMT")
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(versions[n]))
		}
	}))
	t.Cleanup(srv.Close)
	store, err := objectlock.New(objectlock.Config{Endpoint: srv.URL, Bucket: "audit-points", AllowHTTP: true, AccessKey: "a", SecretKey: "s",
		ValidKey: ValidArchiveKey, MaxObjectBytes: MaxArchiveBytes})
	if err != nil {
		t.Fatal(err)
	}
	s, ctx := S3PointStore{Archives: store}, context.Background()
	content := make([]byte, 17<<20) // more than one part of a multipart upload
	content[len(content)-1] = 'a'
	for i := 0; i < 2; i++ {
		if err := s.KeepArchive(ctx, "audit-2025-01.jsonl", content); err != nil || puts != 1 {
			t.Fatalf("time %d: %v, written %d times; want once", i+1, err, puts)
		}
	}
	other := bytes.Clone(content)
	other[len(other)-1] = 'b'
	if err := s.KeepArchive(ctx, "audit-2025-01.jsonl", other); err != nil || puts != 2 {
		t.Fatalf("other bytes: %v, %d writes", err, puts)
	}
	corrupt = true
	other[len(other)-1] = 'c'
	if err := s.KeepArchive(ctx, "audit-2025-01.jsonl", other); err == nil || !strings.Contains(err.Error(), "does not read back") {
		t.Fatalf("a copy that is not what was written: %v", err)
	}
}

func TestReadPointKeys_OneLineAVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys")
	a, b := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)), base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32))
	read := func(content string) (int, error) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		keys, err := ReadPointKeys(path)
		return len(keys), err
	}
	if n, err := read("# exported 2026-12-23\n\n1 " + a + "\n 2  " + b + " \n"); n != 2 || err != nil {
		t.Fatalf("%d keys, %v; want 2", n, err)
	}
	for content, want := range map[string]string{
		"":                           "holds no key",
		"# nothing\n":                "holds no key",
		a:                            "line 1",
		"0 " + a:                     "line 1",
		"v1 " + a:                    "line 1",
		"1 " + a[:20]:                "Ed25519",
		"1 not-base64!":              "Ed25519",
		"1 " + a + "\n1 " + b + "\n": "twice",
	} {
		if _, err := read(content); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want a refusal with %q", content, err, want)
		}
	}
	for _, bad := range []string{"", "keys", path + ".gone"} {
		if _, err := ReadPointKeys(bad); err == nil {
			t.Errorf("%q: accepted", bad)
		}
	}
}

func TestS3PointStore_ReadsEveryVersion_AndNothingElse(t *testing.T) {
	const one, two = "points/v1/00000000000000000001.json", "points/v1/00000000000000000002.json"
	version := func(kind, key, id string, size int) string {
		return fmt.Sprintf(`<%s><Key>%s</Key><VersionId>%s</VersionId><LastModified>2026-12-23T15:00:00Z</LastModified><Size>%d</Size></%s>`, kind, key, id, size, kind)
	}
	read := map[string]bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !r.URL.Query().Has("versions") {
			id := r.URL.Query().Get("versionId")
			read[id] = true
			w.Header().Set("ETag", `"e"`)
			w.Header().Set("Last-Modified", "Wed, 23 Dec 2026 15:00:00 GMT")
			http.ServeContent(w, r, "", time.Time{}, strings.NewReader("content "+id))
			return
		}
		out := version("DeleteMarker", one, "gone", 0) + version("Version", one, "b", 9) + version("Version", one, "a", 9) + version("Version", one, "huge", MaxPointBytes+1) + version("Version", one+".bak", "bak", 9)
		if r.URL.Query().Get("prefix") == "points/v1/" {
			out += version("Version", two, "c", 9) + version("Version", "points/v1/readme", "d", 9) + version("Version", "points/v1/00000000000000000003.archive.json", "e", 9)
		}
		fmt.Fprintf(w, `<ListVersionsResult><IsTruncated>false</IsTruncated>%s</ListVersionsResult>`, out)
	}))
	t.Cleanup(srv.Close)
	store, err := objectlock.New(objectlock.Config{Endpoint: srv.URL, Bucket: "audit-points", AllowHTTP: true, AccessKey: "a", SecretKey: "s",
		ValidKey: ValidPointKey, MaxObjectBytes: MaxPointBytes})
	if err != nil {
		t.Fatal(err)
	}
	s := S3PointStore{Store: store}
	if got, archives, err := s.Sequences(context.Background()); err != nil || !slices.Equal(got, []uint64{1, 2, 3}) || !slices.Equal(archives, []uint64{3}) {
		t.Fatalf("Sequences = %v, %v, %v; want 1 to 3, once each, 3 an archive's", got, archives, err)
	}
	got, err := s.Versions(context.Background(), 1)
	if err != nil || len(got) != 3 || string(got[0]) != "content b" || string(got[1]) != "content a" || got[2] != nil {
		t.Fatalf("Versions(1) = %q, %v; want both contents, and nil for what is too large", got, err)
	}
	if read["huge"] || read["gone"] {
		t.Fatalf("read %v: what is too large, or a delete marker, is not read", read)
	}
}

func TestEventReader_ReadsOnly(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping PostgreSQL-backed tests (see /NOTES_SANDBOX.md)")
	}
	db, err := OpenPostgres(context.Background(), dsn) // the table
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r, err := OpenEventReader(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if hash, err := r.HashOf(context.Background(), "evt_that_never_was"); hash != nil || err != nil {
		t.Fatalf("an event that is not there: %x, %v; want nil, nil", hash, err)
	}
	if _, err := r.tx.Exec(`CREATE TABLE openbastion_event_reader_wrote (id int)`); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("the verifier can write: %v", err)
	}
}

// The store against the SeaweedFS the stack deploys (make test-video-recorder-worm): every version
// is read, a delete marker hides nothing, and this identity can delete no version.
func TestSeaweedFSSignedPointsIntegration(t *testing.T) {
	endpoint := os.Getenv("S3_WORM_TEST_ENDPOINT")
	if endpoint == "" {
		t.Skip("S3_WORM_TEST_ENDPOINT not set — run make test-video-recorder-worm")
	}
	store, err := objectlock.New(objectlock.Config{Endpoint: endpoint, Bucket: os.Getenv("S3_WORM_TEST_BUCKET"), AllowHTTP: true,
		AccessKey: os.Getenv("S3_WORM_TEST_RECORDER_ACCESS_KEY"), SecretKey: os.Getenv("S3_WORM_TEST_RECORDER_SECRET_KEY"),
		ValidKey: ValidPointKey, MaxObjectBytes: MaxPointBytes})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	s := S3PointStore{Store: store}
	before, _, err := s.Sequences(ctx)
	if err != nil {
		t.Fatalf("listing before the first point: %v", err)
	}
	if len(before) != 0 {
		t.Fatalf("the disposable bucket already holds points: %v", before)
	}
	for n, content := range []string{"one", "two"} {
		if err := s.Put(ctx, uint64(n+1), false, []byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Put(ctx, 1, false, []byte("one, written again")); err != nil {
		t.Fatal(err)
	}
	if got, _, err := s.Sequences(ctx); err != nil || !slices.Equal(got, []uint64{1, 2}) {
		t.Fatalf("Sequences = %v, %v", got, err)
	}
	got, err := s.Versions(ctx, 1)
	if err != nil || len(got) != 2 {
		t.Fatalf("Versions(1) = %q, %v; want both", got, err)
	}
	slices.SortFunc(got, bytes.Compare)
	if string(got[0]) != "one" || string(got[1]) != "one, written again" {
		t.Fatalf("Versions(1) = %q", got)
	}

	// An archive larger than one part of a multipart upload, in the same bucket.
	archives, err := objectlock.New(objectlock.Config{Endpoint: endpoint, Bucket: os.Getenv("S3_WORM_TEST_BUCKET"), AllowHTTP: true,
		AccessKey: os.Getenv("S3_WORM_TEST_RECORDER_ACCESS_KEY"), SecretKey: os.Getenv("S3_WORM_TEST_RECORDER_SECRET_KEY"),
		ValidKey: ValidArchiveKey, MaxObjectBytes: MaxArchiveBytes})
	if err != nil {
		t.Fatal(err)
	}
	s.Archives = archives
	for i := 0; i < 2; i++ {
		if err := s.KeepArchive(ctx, "audit-2025-01.jsonl", bytes.Repeat([]byte("event\n"), 3<<20)); err != nil {
			t.Fatal(err)
		}
	}
	if v, err := archives.ListVersionsForKey(ctx, "archives/v1/audit-2025-01.jsonl", 10); err != nil || len(v) != 1 {
		t.Fatalf("copies of the archive: %+v, %v; want one", v, err)
	}
	if err := s.Put(ctx, 3, true, []byte("three")); err != nil {
		t.Fatal(err)
	}
	if all, named, err := s.Sequences(ctx); err != nil || !slices.Equal(all, []uint64{1, 2, 3}) || !slices.Equal(named, []uint64{3}) {
		t.Fatalf("Sequences = %v, %v, %v; want 3 named as an archive's", all, named, err)
	}
	if got, err := s.Versions(ctx, 3); err != nil || len(got) != 1 || string(got[0]) != "three" {
		t.Fatalf("Versions(3) = %q, %v", got, err)
	}

	// What the credentials of the service can do to a point: hide it, not destroy it.
	raw, err := minio.New(strings.TrimPrefix(endpoint, "http://"), &minio.Options{
		Creds: credentials.NewStaticV4(os.Getenv("S3_WORM_TEST_RECORDER_ACCESS_KEY"), os.Getenv("S3_WORM_TEST_RECORDER_SECRET_KEY"), "")})
	if err != nil {
		t.Fatal(err)
	}
	versions, err := store.ListVersionsForKey(ctx, pointObjectKey(2, false), 10)
	if err != nil || len(versions) != 1 {
		t.Fatalf("versions of point 2: %+v, %v", versions, err)
	}
	for _, bypass := range []bool{false, true} {
		if err := raw.RemoveObject(ctx, store.Bucket(), pointObjectKey(2, false), minio.RemoveObjectOptions{VersionID: versions[0].VersionID, GovernanceBypass: bypass}); err == nil {
			t.Fatalf("a version of a point was deleted (bypass %v)", bypass)
		}
	}
	if err := raw.RemoveObject(ctx, store.Bucket(), pointObjectKey(2, false), minio.RemoveObjectOptions{}); err != nil {
		t.Fatalf("adding a delete marker: %v", err)
	}
	if got, err := s.Versions(ctx, 2); err != nil || len(got) != 1 || string(got[0]) != "two" {
		t.Fatalf("point 2 behind a delete marker: %q, %v; want it read all the same", got, err)
	}
	if got, _, err := s.Sequences(ctx); err != nil || !slices.Equal(got, []uint64{1, 2, 3}) {
		t.Fatalf("Sequences behind a delete marker = %v, %v", got, err)
	}
}
