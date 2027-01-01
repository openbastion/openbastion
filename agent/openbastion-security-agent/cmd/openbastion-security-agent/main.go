// Command openbastion-security-agent tells an OpenBastion installation who enters this host, and who takes
// another account's rights (ADR-0251). It only observes.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/openbastion/openbastion/agent/openbastion-security-agent/internal"
	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/buildinfo"
	"github.com/openbastion/openbastion/pkg/command"
)

func newRootCommand() *cobra.Command {
	var dir, state, file string
	root := &cobra.Command{Use: "openbastion-security-agent", Short: "Dit à OpenBastion qui se connecte à cet hôte et qui y utilise sudo, en lecture seule",
		SilenceUsage: true, Args: cobra.NoArgs, CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true}}
	root.PersistentFlags().StringVar(&dir, "dir", internal.DefaultDir, "Dossier de l'agent : sa clé et son installation")
	harden := func(*cobra.Command, []string) error { // both hold the key
		if err := internal.Harden(); err != nil {
			return fmt.Errorf("process hardening: %w", err)
		}
		return nil
	}

	enroll := &cobra.Command{Use: "enroll", Short: "Enrôle cet agent avec ce que l'API a donné, lu dans un fichier ou sur l'entrée standard", Args: cobra.NoArgs, PreRunE: harden,
		RunE: func(cmd *cobra.Command, _ []string) error {
			in := cmd.InOrStdin()
			if file != "" {
				f, err := os.Open(file)
				if err != nil {
					return err
				}
				defer f.Close()
				in = f
			} else {
				fmt.Fprintln(cmd.ErrOrStderr(), "Collez le texte d'enrôlement, puis terminez la saisie (Ctrl-D) :")
			}
			text, err := io.ReadAll(io.LimitReader(in, 1<<20))
			if err != nil {
				return err
			}
			e, err := agentlink.ReadEnrollment(text)
			if err != nil {
				return err
			}
			config, err := internal.Enroll(cmd.Context(), dir, e)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Hôte %s enrôlé. Lancez openbastion-security-agent run.\n", config.Host)
			return err
		}}
	// Not the token itself: an argument is read by every process of the host.
	enroll.Flags().StringVar(&file, "file", "", "Fichier de l'enrôlement ; sans lui, l'entrée standard")

	run := &cobra.Command{Use: "run", Short: "Lit le journal du système et envoie ce qu'il en comprend", Args: cobra.NoArgs, PreRunE: harden,
		RunE: func(cmd *cobra.Command, _ []string) error {
			config, identity, err := internal.Load(dir)
			if err != nil {
				return err
			}
			agent, err := internal.New(config, identity, state)
			if err != nil {
				return err
			}
			log.Printf("openbastion-security-agent %s: host %s, to %s", buildinfo.String(), config.Host, config.Server)
			if err := agent.Run(cmd.Context()); !errors.Is(err, context.Canceled) {
				return err
			}
			return nil
		}}
	run.Flags().StringVar(&state, "state", internal.DefaultState, "Dossier où l'agent note où il en est du journal")

	var out string
	// Its unit gives it the right to read any file of this host: it takes nothing in, and has no network.
	keys := &cobra.Command{Use: "authorized-keys", Short: "Écrit l'empreinte des clés SSH autorisées de chaque compte ; lancé par systemd, si l'installation l'a demandé", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error { return internal.WriteAuthorizedKeys(out) }}
	keys.Flags().StringVar(&out, "out", internal.DefaultKeys, "Fichier à écrire, lu par l'agent")
	root.AddCommand(enroll, run, keys, command.NewVersionCommand())
	return root
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := newRootCommand().ExecuteContext(ctx); err != nil {
		os.Exit(1)
	}
}
