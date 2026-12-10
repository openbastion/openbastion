package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

// newVerifyArchiveCommand is the offline verifier of an audit archive (ADR-0192, ADR-0032 §10):
// `audit-service verify-archive --anchors /…/anchors.jsonl --dir /…/archives [--archive
// audit-2025-01.jsonl]`. It reads the chain keys from AUDIT_CHAIN_KEY_HEX and
// AUDIT_CHAIN_PREVIOUS_KEYS_HEX — never from its arguments, which other users of the host can
// read — and nothing else: no database, no network, no write. Exit 0 when every archive asked
// for verified; otherwise the refusal, and exit 1.
func newVerifyArchiveCommand() *cobra.Command {
	var anchors, dir, only string
	cmd := &cobra.Command{
		Use:          "verify-archive",
		Short:        "Vérifie hors ligne les archives de la chaîne d'audit contre leurs points de contrôle (ADR-0192)",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return verifyArchives(cmd, cmd.OutOrStdout(), os.Getenv, anchors, dir, only)
		},
	}
	cmd.Flags().StringVar(&anchors, "anchors", "", "Chemin absolu du fichier d'ancres (AUDIT_ANCHOR_FILE), ou d'une copie")
	cmd.Flags().StringVar(&dir, "dir", "", "Chemin absolu du répertoire des archives (AUDIT_ARCHIVE_DIR), ou d'une copie")
	cmd.Flags().StringVar(&only, "archive", "", "Une seule archive (audit-AAAA-MM.jsonl) ; toutes par défaut")
	return cmd
}

func verifyArchives(cmd *cobra.Command, out io.Writer, getenv func(string) string, anchorsPath, dir, only string) error {
	if anchorsPath == "" || dir == "" {
		return errors.New("verify-archive: --anchors and --dir are required")
	}
	keyHex := getenv("AUDIT_CHAIN_KEY_HEX")
	if keyHex == "" {
		return errors.New("verify-archive: AUDIT_CHAIN_KEY_HEX is required (with AUDIT_CHAIN_PREVIOUS_KEYS_HEX for archives signed before a rotation)")
	}
	keys, err := application.ParseChainKeys(keyHex, getenv("AUDIT_CHAIN_PREVIOUS_KEYS_HEX"))
	if err != nil {
		return fmt.Errorf("verify-archive: AUDIT_CHAIN_KEY_HEX / AUDIT_CHAIN_PREVIOUS_KEYS_HEX: %v", err) // never the value
	}
	anchors, checkpoints, err := infrastructure.ReadAnchorFile(anchorsPath)
	if err != nil {
		return fmt.Errorf("verify-archive: %v", err)
	}
	archives, err := infrastructure.NewFileArchiver(dir)
	if err != nil {
		return fmt.Errorf("verify-archive: %v", err)
	}
	verified, err := application.NewAuditService(nil).WithChainKeys(keys).
		VerifyArchivesOffline(cmd.Context(), archives, anchors, checkpoints, only)
	if err != nil {
		return fmt.Errorf("verify-archive: %v", err)
	}
	for _, v := range verified {
		fmt.Fprintf(out, "verified %s: %d events, %s … %s, sha256 %s\n", v.Archive, v.Count, v.FirstID, v.LastID, hex.EncodeToString(v.SHA256))
	}
	return nil
}
