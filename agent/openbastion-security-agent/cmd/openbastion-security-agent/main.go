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
	"os/exec"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/openbastion/openbastion/agent/openbastion-security-agent/internal"
	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/agentlink/agenthost"
	"github.com/openbastion/openbastion/pkg/buildinfo"
	"github.com/openbastion/openbastion/pkg/command"
)

func newRootCommand() *cobra.Command {
	var dir, state, file, logFile string
	root := &cobra.Command{Use: "openbastion-security-agent", Short: "Dit à OpenBastion qui se connecte à cet hôte et qui y prend les droits d'un autre compte, en lecture seule",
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

	// What runs as a service, and writes where no journal of the system takes what it says.
	serve := func(cmd *cobra.Command, work func(context.Context) error) error {
		quiet := func(ctx context.Context) error {
			if err := work(ctx); !errors.Is(err, context.Canceled) {
				return err
			}
			return nil
		}
		if logFile == "" {
			return agenthost.Run(cmd.Context(), internal.ServiceName, quiet)
		}
		journal, err := agenthost.OpenLog(logFile)
		if err != nil {
			return err
		}
		log.SetOutput(journal)
		if err = agenthost.Run(cmd.Context(), internal.ServiceName, quiet); err != nil {
			log.Printf("openbastion-security-agent: %v", err)
		}
		return err
	}
	logFlag := func(cmd *cobra.Command) {
		cmd.Flags().StringVar(&logFile, "log-file", "", "Fichier de ce que l'agent dit de lui-même ; sans lui, la sortie d'erreur")
	}

	run := &cobra.Command{Use: "run", Short: "Lit le journal du système et envoie ce qu'il en comprend", Args: cobra.NoArgs, PreRunE: harden,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return serve(cmd, func(ctx context.Context) error {
				config, identity, err := internal.Load(dir)
				if err != nil {
					return err
				}
				agent, err := internal.New(config, identity, state)
				if err != nil {
					return err
				}
				log.Printf("openbastion-security-agent %s: host %s, to %s", buildinfo.String(), config.Host, config.Server)
				return agent.Run(ctx)
			})
		}}
	logFlag(run)
	run.Flags().StringVar(&state, "state", internal.DefaultState, "Dossier où l'agent note où il en est du journal")

	var out string
	// Its unit gives it the right to read any file of this host: it takes nothing in, and has no network.
	keys := &cobra.Command{Use: "authorized-keys", Short: "Écrit l'empreinte des clés SSH autorisées de chaque compte ; lancé par le système, si l'installation l'a demandé", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error { return internal.WriteAuthorizedKeys(out) }}
	keys.Flags().StringVar(&out, "out", internal.DefaultKeys, "Fichier à écrire, lu par l'agent")
	root.AddCommand(enroll, run, command.NewVersionCommand())
	if internal.DefaultKeys != "" {
		root.AddCommand(keys)
	}
	if internal.DefaultLog != "" {
		// Only administrators read the log of macOS. What root runs reads none of it: the second one does.
		var spool string
		system := &cobra.Command{Use: "system-log", Short: "Passe à l'agent le journal de macOS ; lancé par launchd, sous root", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return serve(cmd, func(ctx context.Context) error {
					self, err := os.Executable()
					if err != nil {
						return err
					}
					return internal.PassSystemLog(ctx, internal.LogProgram, spool, func(ctx context.Context) *exec.Cmd {
						return exec.CommandContext(ctx, self, "system-log-write", "--out", spool)
					}, log.Writer())
				})
			}}
		logFlag(system)
		write := &cobra.Command{Use: "system-log-write", Short: "Écrit pour l'agent les lignes de sshd et de sudo ; lancé par system-log", Args: cobra.NoArgs, Hidden: true,
			RunE: func(cmd *cobra.Command, _ []string) error { return internal.WriteSpool(cmd.Context(), spool) }}
		for _, cmd := range []*cobra.Command{system, write} {
			cmd.Flags().StringVar(&spool, "out", internal.DefaultLog, "Dossier où écrire, lu par l'agent")
			root.AddCommand(cmd)
		}
	}
	return root
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := newRootCommand().ExecuteContext(ctx); err != nil {
		os.Exit(1)
	}
}
