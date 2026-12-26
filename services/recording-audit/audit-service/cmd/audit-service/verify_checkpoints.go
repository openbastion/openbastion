package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

// newVerifyCheckpointsCommand verifies the signed checkpoints of the chain (ADR-0230) with nothing
// secret: `audit-service verify-checkpoints --dir /…/copy --keys /…/keys.txt`, meant for another
// machine than the Audit Service's. With DATABASE_URL — never an argument, which other users of the
// host can read —, it also checks, read-only, that the event of each checkpoint is in the database
// with the hash that was signed. It says "signed", never that the chain verified: only the chain key
// recomputes the hashes.
func newVerifyCheckpointsCommand() *cobra.Command {
	var dir, keys string
	cmd := &cobra.Command{
		Use:          "verify-checkpoints",
		Short:        "Vérifie hors ligne les points de contrôle signés et les archives de la chaîne d'audit, sans secret (ADR-0230)",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := verifyCheckpoints(cmd, cmd.OutOrStdout(), os.Getenv, dir, keys); err != nil {
				return fmt.Errorf("verify-checkpoints: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "Chemin absolu d'une copie du bucket des points")
	cmd.Flags().StringVar(&keys, "keys", "", "Chemin absolu du fichier des clés publiques (AUDIT_POINT_KEYS_FILE), obtenu ailleurs que sur l'hôte vérifié")
	return cmd
}

func verifyCheckpoints(cmd *cobra.Command, out io.Writer, getenv func(string) string, dir, keysPath string) error {
	if dir == "" || keysPath == "" {
		return errors.New("--dir and --keys are required")
	}
	keys, err := infrastructure.ReadPointKeys(keysPath)
	if err != nil {
		return err
	}
	points, err := infrastructure.NewDirPointReader(dir)
	if err != nil {
		return err
	}
	var events application.EventLookup
	if dsn := getenv("DATABASE_URL"); dsn != "" {
		db, err := infrastructure.OpenEventReader(cmd.Context(), dsn)
		if err != nil {
			return fmt.Errorf("DATABASE_URL: %w", err)
		}
		defer db.Close()
		events = db
	}
	series, err := application.VerifyRemotePoints(cmd.Context(), points, points, keys, events)
	if err != nil {
		return err
	}
	first, last := series.First, series.Last
	fmt.Fprintf(out, "signed: checkpoints %d to %d, %s … %s, last event %s\n", first.Sequence, last.Sequence,
		first.At.UTC().Format(time.RFC3339), last.At.UTC().Format(time.RFC3339), last.EventID)
	if first.Sequence > 1 {
		fmt.Fprintf(out, "WARNING: checkpoints 1 to %d are not in this copy: expired, or taken out of it\n", first.Sequence-1)
	}
	for _, a := range series.Archives {
		fmt.Fprintf(out, "signed: archive %s, %d events, %s … %s, sha256 %x\n", a.Archive, a.Count, a.FirstID, a.LastID, a.SHA256)
	}
	if series.Archived > 0 {
		fmt.Fprintf(out, "archives: the events of %d checkpoints are there with the signed hash\n", series.Archived)
	}
	if events != nil {
		fmt.Fprintf(out, "database: the events of the %d other checkpoints are there with the signed hash\n", series.Count-len(series.Archives)-series.Archived)
	} else {
		fmt.Fprintln(out, "database: NOT compared (DATABASE_URL not set)")
	}
	if series.Ignored > 0 {
		fmt.Fprintf(out, "ignored: %d object(s) that are not signed checkpoints\n", series.Ignored)
	}
	return nil
}
