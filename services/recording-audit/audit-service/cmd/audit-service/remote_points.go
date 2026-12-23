package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/objectlock"
	"github.com/openbastion/openbastion/pkg/transit"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

const (
	remotePointTimeout = 2 * time.Minute // one publication, the first reading of the series included
	remotePointRetry   = time.Minute     // after a failure, whatever the period
)

// remotePointConfig is all of what signed checkpoints need, or an error naming what is missing.
type remotePointConfig struct {
	keysFile string
	interval time.Duration
	days     uint
	store    *objectlock.Store
	archives *objectlock.Store // the same bucket
	signer   *transit.Client
}

// remotePointConfigFrom reads the configuration (ADR-0230 §10): all of it, or none (nil, nil).
// retentionMonths is how long the events stay in the database, 0 when nothing leaves it.
func remotePointConfigFrom(getenv func(string) string, creds *mtls.Credentials, retentionMonths int) (*remotePointConfig, error) {
	required := []string{"AUDIT_POINT_KEYS_FILE", "S3_ENDPOINT", "S3_BUCKET", "S3_ACCESS_KEY", "S3_SECRET_KEY", "S3_RETENTION_DAYS", "TRANSIT_ADDR", "TRANSIT_KEY"}
	optional := []string{"AUDIT_POINT_INTERVAL_SECONDS", "S3_CA_FILE", "S3_TLS_SERVICE", "S3_ALLOW_HTTP", "TRANSIT_TOKEN_FILE",
		"TRANSIT_ROLE_ID_FILE", "TRANSIT_SECRET_ID_FILE", "TRANSIT_APPROLE_MOUNT", "TRANSIT_MOUNT", "TRANSIT_CA_FILE"}
	var missing, set []string
	for _, name := range required {
		if getenv(name) == "" {
			missing = append(missing, name)
		} else {
			set = append(set, name)
		}
	}
	for _, name := range optional {
		if getenv(name) != "" {
			set = append(set, name)
		}
	}
	if len(set) == 0 {
		return nil, nil
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return nil, fmt.Errorf("%s is set, so all of the signed checkpoints' configuration is required; missing: %s", set[0], strings.Join(missing, ", "))
	}
	c := &remotePointConfig{keysFile: getenv("AUDIT_POINT_KEYS_FILE"), interval: 300 * time.Second}
	if v := getenv("AUDIT_POINT_INTERVAL_SECONDS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 60 || n > 3600 {
			return nil, fmt.Errorf("AUDIT_POINT_INTERVAL_SECONDS must be a number between 60 and 3600, got %q", v)
		}
		c.interval = time.Duration(n) * time.Second
	}
	days, err := strconv.ParseUint(getenv("S3_RETENTION_DAYS"), 10, 16)
	if err != nil || days < 1 || days > 36500 {
		return nil, errors.New("S3_RETENTION_DAYS must be a number of days between 1 and 36500")
	}
	c.days = uint(days)
	// A point must outlive the event it names in the database (ADR-0230 §10).
	if need := uint(31 * (retentionMonths + 1)); retentionMonths > 0 && c.days < need {
		return nil, fmt.Errorf("S3_RETENTION_DAYS must be at least %d with AUDIT_RETENTION_MONTHS=%d (a month more), got %d", need, retentionMonths, c.days)
	}
	allowHTTP := false
	if v := getenv("S3_ALLOW_HTTP"); v != "" {
		if allowHTTP, err = strconv.ParseBool(v); err != nil {
			return nil, fmt.Errorf("S3_ALLOW_HTTP must be true or false, got %q", v)
		}
	}
	if _, err := infrastructure.ReadPointKeys(c.keysFile); err != nil {
		return nil, fmt.Errorf("AUDIT_POINT_KEYS_FILE: %w", err)
	}
	if c.signer, _, err = transit.FromEnv(getenv); err != nil {
		return nil, err
	}
	s3 := objectlock.Config{Endpoint: getenv("S3_ENDPOINT"), Bucket: getenv("S3_BUCKET"), AccessKey: getenv("S3_ACCESS_KEY"), SecretKey: getenv("S3_SECRET_KEY"),
		CAFile: getenv("S3_CA_FILE"), TLSService: getenv("S3_TLS_SERVICE"), AllowHTTP: allowHTTP,
		ValidKey: infrastructure.ValidPointKey, MaxObjectBytes: infrastructure.MaxPointBytes}
	if creds != nil {
		s3.ClientCredentials, s3.TrustDomain = creds, creds.TrustDomain()
	}
	if c.store, err = objectlock.New(s3); err != nil {
		return nil, err
	}
	s3.ValidKey, s3.MaxObjectBytes = infrastructure.ValidArchiveKey, infrastructure.MaxArchiveBytes
	if c.archives, err = objectlock.New(s3); err != nil {
		return nil, err
	}
	return c, c.store.RequireDefaultRetention(c.days)
}

// configureRemotePoints publishes signed checkpoints of the chain if they are configured, and says
// so either way. Neither the storage nor Transit is called here: a failure of theirs stops no event.
func configureRemotePoints(svc *application.AuditService, creds *mtls.Credentials, retentionMonths int) bool {
	c, err := remotePointConfigFrom(os.Getenv, creds, retentionMonths)
	if err != nil {
		log.Fatalf("audit-service: signed checkpoints: %v — refusing to start", err)
	}
	if c == nil {
		log.Printf("audit-service: no signed checkpoint off this host (AUDIT_POINT_KEYS_FILE unset): whoever writes both the database and the anchor file can cut the end of the chain unseen")
		return false
	}
	svc.WithRemotePoints(infrastructure.S3PointStore{Store: c.store, Archives: c.archives}, c.signer, func() (domain.PointKeys, error) {
		return infrastructure.ReadPointKeys(c.keysFile)
	})
	logf := func(f string, a ...any) { log.Printf("audit-service: "+f, a...) }
	go c.signer.KeepAlive(context.Background(), logf)
	go c.signer.WatchTokenFile(context.Background(), transit.DefaultTokenReload, logf)
	go publishEvery(svc, c.interval)
	log.Printf("audit-service: the head of the chain is signed by %s at %s and kept in bucket %q for %d days, every %s (checked by verify-chain and verify-checkpoints)",
		c.signer.KeyID(), c.signer.Where(), c.store.Bucket(), c.days, c.interval)
	if retentionMonths > 0 {
		log.Printf("audit-service: a month leaves the database only once its archive is copied to that bucket and signed")
	}
	return true
}

// publishEvery publishes at start, then every period; a failure is tried again within a minute and
// written once per episode. What is not a checkpoint in the bucket is written when more is met.
func publishEvery(svc *application.AuditService, every time.Duration) {
	failing, reported := false, 0
	for {
		ctx, cancel := context.WithTimeout(context.Background(), remotePointTimeout)
		_, err := svc.PublishRemotePoint(ctx)
		cancel()
		wait := every
		switch {
		case err != nil:
			wait = min(every, remotePointRetry)
			if !failing {
				log.Printf("audit-service: no signed checkpoint published (written once until it works again; events are still written): %v", err)
			}
		case failing:
			log.Printf("audit-service: signed checkpoints work again")
		}
		failing = err != nil
		if _, ignored := svc.RemotePointStatus(); ignored > reported {
			log.Printf("audit-service: %d object(s) met in the bucket are not signed checkpoints: ignored, but whoever put them there holds its credentials", ignored)
			reported = ignored
		}
		time.Sleep(wait)
	}
}

// withRemotePointMetrics adds the age of the last signed checkpoint to the metrics. It grows while
// nothing is written too: a point names a new event, or is not made.
func withRemotePointMetrics(next http.Handler, svc *application.AuditService) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		if r.Method != http.MethodGet {
			return
		}
		last, ignored := svc.RemotePointStatus()
		gauge := func(name, help string, value any) {
			_, _ = fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s gauge\n%s{service=\"audit-service\"} %v\n", name, help, name, name, value)
		}
		if last != nil {
			gauge("openbastion_audit_signed_checkpoint_age_seconds", "Age of the last signed checkpoint of the audit chain.", int64(time.Since(last.At).Seconds()))
		}
		gauge("openbastion_audit_signed_checkpoint_ignored_objects", "Objects met in the bucket that are not signed checkpoints.", ignored)
	})
}
