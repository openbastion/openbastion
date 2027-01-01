// Command openbastion-agent opens connections from a remote site to its targets, for an OpenBastion
// installation it alone calls (ADR-0250).
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/openbastion/openbastion/agent/openbastion-agent/internal"
	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/agentlink/agenthost"
	"github.com/openbastion/openbastion/pkg/buildinfo"
	"github.com/openbastion/openbastion/pkg/command"
	"github.com/openbastion/openbastion/pkg/targetdial"
)

func newRootCommand() *cobra.Command {
	var dir string
	root := &cobra.Command{Use: "openbastion-agent", Short: "Ouvre, depuis un site isolé, les connexions qu'OpenBastion demande vers ses cibles",
		SilenceUsage: true, Args: cobra.NoArgs, CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true}}
	root.PersistentFlags().StringVar(&dir, "dir", internal.DefaultDir(), "Dossier de l'agent : sa clé, son installation, sa liste de cibles permises")

	harden := func(*cobra.Command, []string) error { // both hold the key
		if err := internal.Harden(); err != nil {
			return fmt.Errorf("process hardening: %w", err)
		}
		return nil
	}

	var file string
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
				fmt.Fprintln(cmd.ErrOrStderr(), "Collez le texte d'enrôlement, puis terminez la saisie ("+endOfInput+") :")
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
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Agent %s du site %s enrôlé. Écrivez les cibles permises dans %s, puis lancez openbastion-agent run.\n",
				config.Agent, config.Site, filepath.Join(dir, internal.AllowedFile))
			return err
		}}
	// Not the token itself: an argument is read by every process of the host.
	enroll.Flags().StringVar(&file, "file", "", "Fichier de l'enrôlement ; sans lui, l'entrée standard")

	var logFile string
	work := func(ctx context.Context) error {
		config, identity, err := internal.Load(dir)
		if err != nil {
			return err
		}
		// The same guard as the proxies (ADR-0222), without the services of a cluster.
		policy, err := targetdial.ParsePolicy(os.Getenv("TARGET_ALLOWED_CIDRS"), os.Getenv("TARGET_DENIED_CIDRS"))
		if err != nil {
			return err
		}
		list, err := internal.ReadAllowList(filepath.Join(dir, internal.AllowedFile))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%s: %w", internal.AllowedFile, err)
		}
		log.Printf("openbastion-agent %s: agent %s of site %s, to %s; it permits %s", buildinfo.String(), config.Agent, config.Site, config.Server, list)
		(&internal.Agent{Config: config, Identity: identity, Dir: dir, Policy: policy}).Run(ctx)
		return nil
	}
	run := &cobra.Command{Use: "run", Short: "Se connecte à OpenBastion et attend", Args: cobra.NoArgs, PreRunE: harden,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if logFile == "" {
				return agenthost.Run(cmd.Context(), internal.ServiceName, work)
			}
			journal, err := agenthost.OpenLog(logFile)
			if err != nil {
				return err
			}
			log.SetOutput(journal)
			if err = agenthost.Run(cmd.Context(), internal.ServiceName, work); err != nil {
				log.Printf("openbastion-agent: %v", err)
			}
			return err
		}}
	run.Flags().StringVar(&logFile, "log-file", "", "Fichier du journal ; sans lui, la sortie d'erreur")
	root.AddCommand(enroll, run, command.NewVersionCommand())
	return root
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := newRootCommand().ExecuteContext(ctx); err != nil {
		os.Exit(1)
	}
}
