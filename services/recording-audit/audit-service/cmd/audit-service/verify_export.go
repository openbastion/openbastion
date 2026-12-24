package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

// newVerifyExportCommand verifies the lines a SIEM gives back (ADR-0227 §13) without the chain key:
// `audit-service verify-export --file /…/lines.ndjson`, meant for another machine than the Audit
// Service's. With DATABASE_URL — never an argument, which other users of the host can read —, each
// line is also compared, read-only, with the event in the database: that is what betrays a past
// rewritten with the real key. It says "linked", never that the chain verified.
func newVerifyExportCommand() *cobra.Command {
	var file, name string
	cmd := &cobra.Command{
		Use:          "verify-export",
		Short:        "Vérifie hors ligne les lignes du journal d'audit rendues par le SIEM, sans la clé de chaîne (ADR-0227)",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := verifyExport(cmd, os.Getenv, file, name); err != nil {
				return fmt.Errorf("verify-export: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&file, "file", "", "Chemin absolu des lignes exportées, une par ligne, dans n'importe quel ordre ; - pour l'entrée standard")
	cmd.Flags().StringVar(&name, "export", "", "Ne vérifier que cette série (AUDIT_EXPORT_NAME) ; toutes par défaut")
	return cmd
}

func verifyExport(cmd *cobra.Command, getenv func(string) string, file, name string) error {
	var in io.Reader
	switch {
	case file == "":
		return errors.New("--file is required")
	case file == "-":
		in = cmd.InOrStdin()
	case !filepath.IsAbs(file):
		return errors.New("--file must be an absolute path, or -")
	default:
		f, err := os.Open(file)
		if err != nil {
			return err
		}
		defer f.Close()
		in = f
	}
	var events application.ExportedEvents
	if dsn := getenv("DATABASE_URL"); dsn != "" {
		db, err := infrastructure.OpenEventReader(cmd.Context(), dsn)
		if err != nil {
			return fmt.Errorf("DATABASE_URL: %w", err)
		}
		defer db.Close()
		events = db
	}
	series, err := application.VerifyExport(cmd.Context(), in, name, events)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	for _, s := range series {
		fmt.Fprintf(out, "linked: export %q, lines %d to %d, %q … %q, %d received again\n", s.Name, s.First, s.Last, s.FirstAt, s.LastAt, s.Repeated)
		if s.First > 1 {
			fmt.Fprintf(out, "WARNING: lines 1 to %d are not there: older than what the SIEM keeps, outside what was asked of it, or taken out\n", s.First-1)
		}
		if s.Heartbeats == 0 {
			fmt.Fprintln(out, "WARNING: no heartbeat among these lines: nothing says that their end is not missing")
		} else {
			fmt.Fprintf(out, "heartbeats: %d, the last sent %s after line %d\n", s.Heartbeats, s.LastHeartbeat, s.LastHeartbeatSequence)
		}
		if events == nil {
			fmt.Fprintln(out, "database: NOT compared (DATABASE_URL not set)")
			continue
		}
		fmt.Fprintf(out, "database: %d lines are what it holds; %d later event(s) are not among these lines\n", s.Compared, s.Later)
		if s.Archived > 0 {
			fmt.Fprintf(out, "WARNING: lines %d to %d were NOT compared: their events have left the database, as archived months do; verify those with verify-archive or verify-checkpoints\n", s.First, s.First+uint64(s.Archived)-1)
		}
	}
	return nil
}
