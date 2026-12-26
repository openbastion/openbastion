package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"regexp"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

const (
	exportEvery    = time.Second
	exportMaxRetry = time.Minute
)

var exportName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

type exportConfig struct {
	name       string
	fromOldest bool
	sink       *infrastructure.HTTPExport
}

// exportConfigFrom reads the configuration (ADR-0227 §10 and §11): all of it, or none (nil, nil).
func exportConfigFrom(getenv func(string) string) (*exportConfig, error) {
	target := infrastructure.ExportConfig{URL: getenv("AUDIT_EXPORT_URL"), CAFile: getenv("AUDIT_EXPORT_CA_FILE"),
		CertFile: getenv("AUDIT_EXPORT_CERT_FILE"), KeyFile: getenv("AUDIT_EXPORT_KEY_FILE"), TokenFile: getenv("AUDIT_EXPORT_TOKEN_FILE")}
	name, start := getenv("AUDIT_EXPORT_NAME"), getenv("AUDIT_EXPORT_START")
	if target == (infrastructure.ExportConfig{}) && name == "" && start == "" {
		return nil, nil
	}
	if target.URL == "" || name == "" {
		return nil, errors.New("AUDIT_EXPORT_URL and AUDIT_EXPORT_NAME are both required once any AUDIT_EXPORT_* variable is set")
	}
	if !exportName.MatchString(name) {
		return nil, errors.New("AUDIT_EXPORT_NAME must be 1 to 32 characters of a-z, 0-9 and -, starting with a letter or a digit")
	}
	if start != "" && start != "now" && start != "oldest" {
		return nil, fmt.Errorf("AUDIT_EXPORT_START must be now or oldest, got %q", start)
	}
	if getenv("DATABASE_URL") == "" {
		return nil, errors.New("an export needs DATABASE_URL: without a database, a restart loses both the events and how far they were sent")
	}
	sink, err := infrastructure.NewHTTPExport(target)
	if err != nil {
		return nil, err
	}
	return &exportConfig{name: name, fromOldest: start == "oldest", sink: sink}, nil
}

// configureExport opens the export of the chain to a SIEM, or writes that it has stopped, and says
// so either way. The receiver is not called here: a failure of its own stops no event.
func configureExport(svc *application.AuditService) bool {
	c, err := exportConfigFrom(os.Getenv)
	if err != nil {
		log.Fatalf("audit-service: export: %v — refusing to start", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if c == nil {
		if err := svc.EndExports(ctx); err != nil {
			log.Fatalf("audit-service: export: the end of the export cannot be written to the chain: %v — refusing to start", err)
		}
		log.Printf("audit-service: the chain is not exported to a SIEM (AUDIT_EXPORT_URL unset)")
		return false
	}
	if err := svc.StartExport(ctx, c.sink, c.name, c.fromOldest); err != nil {
		log.Fatalf("audit-service: export %s cannot be opened: %v — refusing to start", c.name, err)
	}
	log.Printf("audit-service: the chain is exported to %s as series %s, a heartbeat every %s; a month leaves the database only once delivered; the rest of the URL is not logged",
		c.sink.Where(), c.name, application.ExportHeartbeat)
	return true
}

// exportLoop sends what waits every second; after a failure it waits twice as long each time, up
// to a minute. A failure is written once per episode.
func exportLoop(svc *application.AuditService) {
	failing := false
	wait := exportEvery
	for {
		err := svc.ExportDue(context.Background())
		switch {
		case err != nil && !failing:
			log.Printf("audit-service: the export stopped (written once until it works again; events are still written): %v", err)
		case err == nil && failing:
			log.Printf("audit-service: the export works again")
		}
		time.Sleep(wait)
		if failing = err != nil; failing {
			wait = min(2*wait, exportMaxRetry)
		} else {
			wait = exportEvery
		}
	}
}

// withExportMetrics adds how late the export is to the metrics.
func withExportMetrics(next http.Handler, svc *application.AuditService) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		if r.Method != http.MethodGet {
			return
		}
		status := svc.ExportStatus()
		late, failing := int64(0), 0
		if !status.OldestPending.IsZero() {
			late = max(0, int64(time.Since(status.OldestPending).Seconds()))
		}
		if status.Failing {
			failing = 1
		}
		for _, g := range []struct {
			name, help string
			value      any
		}{
			{"openbastion_audit_export_pending_events", "Events of the audit chain not yet delivered to the SIEM, at the last pass.", status.Pending},
			{"openbastion_audit_export_lag_seconds", "Age of the oldest event not yet delivered to the SIEM.", late},
			{"openbastion_audit_export_failing", "1 when the last pass of the export failed.", failing},
		} {
			_, _ = fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s gauge\n%s{service=\"audit-service\"} %v\n", g.name, g.help, g.name, g.name, g.value)
		}
	})
}
