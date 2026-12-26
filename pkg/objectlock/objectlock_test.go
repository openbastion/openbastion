package objectlock

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeS3 answers what a test says, and keeps the requests it got.
type fakeS3 struct {
	*httptest.Server
	requests []string
}

func newFakeS3(t *testing.T, answer http.HandlerFunc) *fakeS3 {
	t.Helper()
	f := &fakeS3{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.requests = append(f.requests, r.Method+" "+r.URL.String())
		_, _ = io.Copy(io.Discard, r.Body)
		answer(w, r)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeS3) store(t *testing.T, change func(*Config)) *Store {
	t.Helper()
	cfg := Config{Endpoint: f.URL, Bucket: "proofs", AccessKey: "a", SecretKey: "s", AllowHTTP: true,
		ValidKey: func(k string) bool { return strings.HasPrefix(k, "ok/") }, MaxObjectBytes: 8}
	if change != nil {
		change(&cfg)
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func wantError(t *testing.T, what string, err error, part string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), part) {
		t.Errorf("%s: %v, want an error with %q", what, err, part)
	}
}

func TestNew_RefusesWhatItCannotHonour(t *testing.T) {
	good := Config{Endpoint: "https://s3.example.test", Bucket: "proofs", AccessKey: "a", SecretKey: "s",
		ValidKey: func(string) bool { return true }, MaxObjectBytes: 1}
	if _, err := New(good); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Config){
		"no key rule":            func(c *Config) { c.ValidKey = nil },
		"no size limit":          func(c *Config) { c.MaxObjectBytes = 0 },
		"no scheme":              func(c *Config) { c.Endpoint = "s3.example.test" },
		"plain HTTP":             func(c *Config) { c.Endpoint = "http://s3.example.test" },
		"credentials in the URL": func(c *Config) { c.Endpoint = "https://u:p@s3.example.test" },
		"a path in the URL":      func(c *Config) { c.Endpoint = "https://s3.example.test/x" },
		"an IP as bucket":        func(c *Config) { c.Bucket = "10.0.0.1" },
		"an upper-case bucket":   func(c *Config) { c.Bucket = "Proofs" },
		"no access key":          func(c *Config) { c.AccessKey = "" },
		"no secret key":          func(c *Config) { c.SecretKey = "" },
		"a bad trust domain":     func(c *Config) { c.TrustDomain = "not a domain" },
		"a bad service name":     func(c *Config) { c.TLSService = "Not A Service" },
		"a missing CA file":      func(c *Config) { c.CAFile = "/nonexistent" },
		"a CA without TLS":       func(c *Config) { c.Endpoint, c.AllowHTTP, c.CAFile = "http://127.0.0.1:1", true, "/x" },
	} {
		cfg := good
		change(&cfg)
		if _, err := New(cfg); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestPut_NamesTheVersion_OrFails(t *testing.T) {
	version := "v-1"
	f := newFakeS3(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"e"`)
		if version != "" {
			w.Header().Set("x-amz-version-id", version)
		}
	})
	s := f.store(t, nil)
	if got, err := s.Put(context.Background(), "ok/1", []byte("12345678")); err != nil || got != "v-1" {
		t.Fatalf("Put = %q, %v", got, err)
	}
	version = ""
	_, err := s.Put(context.Background(), "ok/1", []byte("x"))
	wantError(t, "a server that keeps no version", err, "VersionId")

	n := len(f.requests)
	_, err = s.Put(context.Background(), "other/1", []byte("x"))
	wantError(t, "a key outside the rule", err, "invalid S3 object")
	_, err = s.Put(context.Background(), "ok/1", []byte("123456789"))
	wantError(t, "an object over the limit", err, "invalid S3 object")
	_, err = s.Put(context.Background(), "ok/1", nil)
	wantError(t, "an empty object", err, "invalid S3 object")
	ro := f.store(t, func(c *Config) { c.ReadOnly = true })
	_, err = ro.Put(context.Background(), "ok/1", []byte("x"))
	wantError(t, "Put, read-only", err, "read-only")
	wantError(t, "EnsureBucket, read-only", ro.EnsureBucket(context.Background()), "read-only")
	wantError(t, "ConfigureDefaultRetention, read-only", ro.ConfigureDefaultRetention(context.Background(), 1), "read-only")
	if len(f.requests) != n {
		t.Errorf("a refused write reached the server: %v", f.requests[n:])
	}
}

func TestGet_ReadsOneExactVersion_WithinTheLimit(t *testing.T) {
	body := "12345678"
	f := newFakeS3(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"e"`)
		w.Header().Set("Last-Modified", "Wed, 23 Dec 2026 15:00:00 GMT")
		w.Header().Set("Content-Length", fmt.Sprint(len(body)))
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, body)
		}
	})
	s := f.store(t, nil)
	got, err := s.Get(context.Background(), "ok/1", "v-7")
	if err != nil || string(got) != body {
		t.Fatalf("Get = %q, %v", got, err)
	}
	for _, r := range f.requests {
		if !strings.Contains(r, "versionId=v-7") {
			t.Errorf("a read that does not name the version: %s", r)
		}
	}
	body = "123456789"
	_, err = s.Get(context.Background(), "ok/1", "v-7")
	wantError(t, "an object over the limit", err, "size limit")

	n := len(f.requests)
	_, err = s.Get(context.Background(), "ok/1", "")
	wantError(t, "no version", err, "missing VersionId")
	_, err = s.Get(context.Background(), "other/1", "v-7")
	wantError(t, "a key outside the rule", err, "invalid S3 object key")
	if len(f.requests) != n {
		t.Errorf("a refused read reached the server: %v", f.requests[n:])
	}
}

func listing(items string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `<ListVersionsResult><Name>proofs</Name><IsTruncated>false</IsTruncated>%s</ListVersionsResult>`, items)
	}
}

func item(kind, key, version string) string {
	return fmt.Sprintf(`<%s><Key>%s</Key><VersionId>%s</VersionId><LastModified>2026-12-23T15:00:00Z</LastModified><Size>3</Size></%s>`, kind, key, version, kind)
}

func TestListVersions_IsCompleteOrFails(t *testing.T) {
	ctx := context.Background()
	f := newFakeS3(t, listing(item("Version", "ok/1", "a")+item("Version", "ok/1", "b")+item("DeleteMarker", "ok/1", "c")+item("Version", "ok/10", "d")))
	s := f.store(t, nil)
	all, err := s.ListVersions(ctx, "ok/", 4)
	if err != nil || len(all) != 4 || !all[2].IsDeleteMarker || all[0].IsDeleteMarker || all[0].Size != 3 || all[0].VersionID != "a" {
		t.Fatalf("ListVersions = %+v, %v", all, err)
	}
	if !strings.Contains(f.requests[0], "prefix=ok%2F") || !strings.Contains(f.requests[0], "versions") {
		t.Errorf("the listing asked for something else: %s", f.requests[0])
	}
	_, err = s.ListVersions(ctx, "ok/", 3)
	_, limitErr := s.ListVersions(ctx, "ok/", MaxListedVersions+1)
	wantError(t, "a limit over what is held in memory", limitErr, "inventory limit")
	wantError(t, "more versions than the limit", err, "refusing a partial report")

	one, err := s.ListVersionsForKey(ctx, "ok/1", 3)
	if err != nil || len(one) != 3 {
		t.Fatalf("ListVersionsForKey = %+v, %v — want the exact key only", one, err)
	}
	_, err = s.ListVersionsForKey(ctx, "ok/1", 2)
	wantError(t, "more versions of a key than the limit", err, "exceeds the limit")
	_, err = s.ListVersionsForKey(ctx, "other/1", 2)
	wantError(t, "a key outside the rule", err, "invalid S3 object key")

	nameless := newFakeS3(t, listing(item("Version", "ok/1", ""))).store(t, nil)
	_, err = nameless.ListVersions(ctx, "ok/", 10)
	wantError(t, "a version without a name", err, "incomplete")
	_, err = nameless.ListVersionsForKey(ctx, "ok/1", 10)
	wantError(t, "a version of a key without a name", err, "empty VersionId")

	failing := newFakeS3(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }).store(t, nil)
	if _, err := failing.ListVersions(ctx, "ok/", 10); err == nil {
		t.Error("a refused listing passed for an empty one")
	}
	if _, err := failing.ListVersionsForKey(ctx, "ok/1", 10); err == nil {
		t.Error("a refused listing of a key passed for an empty one")
	}
}

const lockedFor30Days = `<ObjectLockConfiguration><ObjectLockEnabled>Enabled</ObjectLockEnabled><Rule><DefaultRetention><Mode>COMPLIANCE</Mode><Days>30</Days></DefaultRetention></Rule></ObjectLockConfiguration>`

// bucket answers as a bucket with this versioning and this lock configuration.
func bucket(versioning, lock *string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case q.Has("versioning"):
			fmt.Fprintf(w, `<VersioningConfiguration><Status>%s</Status></VersioningConfiguration>`, *versioning)
		case q.Has("object-lock") && r.Method == http.MethodGet:
			_, _ = io.WriteString(w, *lock)
		case q.Has("object-lock") && r.Method == http.MethodPut:
			*lock = lockedFor30Days
		}
	}
}

func TestReady_OnlyForAVersionedBucketLockedForTheDeclaredPeriod(t *testing.T) {
	versioning, lock := "Enabled", lockedFor30Days
	f := newFakeS3(t, bucket(&versioning, &lock))
	s := f.store(t, nil)
	ctx := context.Background()
	wantError(t, "no declared retention", s.Ready(ctx), "does not match")
	for _, days := range []uint{0, 36501} {
		if err := s.RequireDefaultRetention(days); err == nil {
			t.Errorf("a retention of %d days was accepted", days)
		}
	}
	if err := s.RequireDefaultRetention(30); err != nil {
		t.Fatal(err)
	}
	if err := s.Ready(ctx); err != nil {
		t.Fatalf("a bucket as declared: %v", err)
	}
	versioning = "Suspended"
	wantError(t, "versioning suspended", s.Ready(ctx), "versioning")
	versioning = "Enabled"
	for name, l := range map[string]string{
		"GOVERNANCE":        strings.Replace(lockedFor30Days, "COMPLIANCE", "GOVERNANCE", 1),
		"no default":        `<ObjectLockConfiguration><ObjectLockEnabled>Enabled</ObjectLockEnabled></ObjectLockConfiguration>`,
		"another period":    strings.Replace(lockedFor30Days, "30", "31", 1),
		"a period in years": strings.ReplaceAll(lockedFor30Days, "Days>", "Years>"),
	} {
		lock = l
		if err := s.Ready(ctx); err == nil {
			t.Errorf("%s: ready", name)
		}
	}
}

func TestConfigureDefaultRetention_SetsOnce_NeverChanges(t *testing.T) {
	versioning, lock := "Enabled", `<ObjectLockConfiguration><ObjectLockEnabled>Enabled</ObjectLockEnabled></ObjectLockConfiguration>`
	f := newFakeS3(t, bucket(&versioning, &lock))
	s := f.store(t, nil)
	ctx := context.Background()
	puts := func() (n int) {
		for _, r := range f.requests {
			if strings.HasPrefix(r, "PUT ") {
				n++
			}
		}
		return n
	}
	for i := 0; i < 2; i++ { // the second run finds it set
		if err := s.ConfigureDefaultRetention(ctx, 30); err != nil || puts() != 1 {
			t.Fatalf("run %d: %v, %d writes, want one in all", i, err, puts())
		}
	}
	wantError(t, "another period", s.ConfigureDefaultRetention(ctx, 31), "refusing to modify")
	wantError(t, "zero day", s.ConfigureDefaultRetention(ctx, 0), "between 1 and")
	lock = `<ObjectLockConfiguration></ObjectLockConfiguration>`
	wantError(t, "a bucket without Object Lock", s.ConfigureDefaultRetention(ctx, 30), "not enabled")
	if puts() != 1 {
		t.Errorf("a refused configuration was written")
	}
}
