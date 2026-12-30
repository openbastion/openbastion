package main

import (
	"errors"
	"io"
	"strings"

	sharedcommand "github.com/openbastion/openbastion/pkg/command"
	"github.com/spf13/cobra"
)

const usage = `usage:
  openbastion-cli user create -authn URL -username NAME -roles ROLE[,ROLE…] [-display NAME] < password
  openbastion-cli user disable -authn URL -username NAME -reason TEXT
  openbastion-cli user enable -authn URL -username NAME -reason TEXT
  openbastion-cli user set-roles -authn URL -username NAME -roles ROLE[,ROLE…] -reason TEXT
  openbastion-cli user activation-code -authn URL -username NAME -reason TEXT
  openbastion-cli audit verify-chain -audit URL
  openbastion-cli audit secret-injections -audit URL [-limit 100] [-before ID] [-output table|json]
  openbastion-cli mfa enrollment-code -authn URL (-local NAME | -directory NAME [-directory-id ID])
  openbastion-cli mfa reset -authn URL -username NAME
  openbastion-cli mfa keys -authn URL -username NAME
  openbastion-cli mfa revoke-key -authn URL -username NAME -key ID
  openbastion-cli auth unlock -authn URL (-username NAME | -directory NAME [-directory-id ID])
  openbastion-cli scim create-token -authn URL -provider ID [-days 365]
  openbastion-cli scim tokens -authn URL
  openbastion-cli scim revoke-token -authn URL -id ID
  openbastion-cli scim confirm-departures -authn URL -provider ID [-hours 2]
  openbastion-cli version [--short]`

func newRootCommand(stdin io.Reader) *cobra.Command {
	root := &cobra.Command{
		Use:           "openbastion-cli",
		Short:         "Administration initiale et opérations privilégiées OpenBastion",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE:          func(*cobra.Command, []string) error { return errors.New(usage) },
	}
	root.SetIn(stdin)

	user := &cobra.Command{Use: "user", Short: "Gestion des utilisateurs", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return errors.New(usage) }}
	create := &cobra.Command{
		Use: "create", Short: "Créer le premier utilisateur ou un utilisateur local", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			authn, _ := cmd.Flags().GetString("authn")
			username, _ := cmd.Flags().GetString("username")
			display, _ := cmd.Flags().GetString("display")
			roles, _ := cmd.Flags().GetString("roles")
			return userCreate(authn, username, display, roles, cmd.InOrStdin(), cmd.OutOrStdout())
		},
	}
	create.Flags().String("authn", "", "URL of the Authentication Service, e.g. unix:///run/openbastion/authentication/internal.sock")
	create.Flags().String("username", "", "the new user's name")
	create.Flags().String("display", "", "display name (defaults to the username)")
	create.Flags().String("roles", "", "comma-separated roles")
	user.AddCommand(create)

	// ADR-0229: an account's state and roles, by its name (as "mfa reset").
	disable := &cobra.Command{
		Use: "disable", Short: "Désactiver un compte : connexions et jetons refusés, sessions coupées", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			authn, username, reason := userChangeFlags(cmd)
			return userDisable(authn, username, reason, cmd.OutOrStdout())
		},
	}
	enable := &cobra.Command{
		Use: "enable", Short: "Réactiver un compte désactivé", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			authn, username, reason := userChangeFlags(cmd)
			return userEnable(authn, username, reason, cmd.OutOrStdout())
		},
	}
	setRoles := &cobra.Command{
		Use: "set-roles", Short: "Remplacer les rôles d'un compte local", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !cmd.Flags().Changed("roles") {
				return errors.New("user set-roles needs -roles (empty: takes every role away)")
			}
			authn, username, reason := userChangeFlags(cmd)
			roles, _ := cmd.Flags().GetString("roles")
			return userSetRoles(authn, username, roles, reason, cmd.OutOrStdout())
		},
	}
	activation := &cobra.Command{
		Use: "activation-code", Short: "Donner à un compte local un code pour choisir son mot de passe", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			authn, username, reason := userChangeFlags(cmd)
			return userActivationCode(authn, username, reason, cmd.OutOrStdout())
		},
	}
	for _, cmd := range []*cobra.Command{disable, enable, setRoles, activation} {
		addMFAAccountFlags(cmd)
		cmd.Flags().String("reason", "", "why, written to the audit for good (10 characters to 256 bytes; no secret)")
	}
	setRoles.Flags().String("roles", "", "comma-separated roles, all those the account keeps")
	user.AddCommand(disable, enable, setRoles, activation)

	audit := &cobra.Command{Use: "audit", Short: "Vérification de l'audit", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return errors.New(usage) }}
	verify := &cobra.Command{
		Use: "verify-chain", Short: "Vérifier la chaîne d'audit", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			url, _ := cmd.Flags().GetString("audit")
			return verifyChain(url, cmd.OutOrStdout())
		},
	}
	verify.Flags().String("audit", "", "URL of the Audit Service, e.g. unix:///run/openbastion/audit-service/internal.sock")
	injections := &cobra.Command{
		Use: "secret-injections", Short: "Rapprocher les preuves immuables des injections Vault", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auditURL, _ := cmd.Flags().GetString("audit")
			limit, _ := cmd.Flags().GetInt("limit")
			before, _ := cmd.Flags().GetString("before")
			output, _ := cmd.Flags().GetString("output")
			return secretInjections(cmd.Context(), auditURL, limit, before, output, cmd.OutOrStdout())
		},
	}
	injections.Flags().String("audit", "", "URL of the Audit Service, e.g. unix:///run/openbastion/audit-service/internal.sock")
	injections.Flags().Int("limit", 100, "number of outcomes to return (1-500)")
	injections.Flags().String("before", "", "pagination cursor: injection ID from the previous page")
	injections.Flags().String("output", "table", "output format: table or json")
	audit.AddCommand(verify, injections)

	mfa := &cobra.Command{Use: "mfa", Short: "Gestion des facteurs d'authentification", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return errors.New(usage) }}
	enrollment := &cobra.Command{
		Use: "enrollment-code", Short: "Émettre un code d'enrôlement MFA à usage unique", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			authn, _ := cmd.Flags().GetString("authn")
			local, _ := cmd.Flags().GetString("local")
			directory, _ := cmd.Flags().GetString("directory")
			directoryID, _ := cmd.Flags().GetString("directory-id")
			return mfaEnrollmentCode(authn, local, directory, directoryID, cmd.OutOrStdout())
		},
	}
	enrollment.Flags().String("authn", "", "URL of the Authentication Service, e.g. unix:///run/openbastion/authentication/internal.sock")
	enrollment.Flags().String("local", "", "the local account's name")
	enrollment.Flags().String("directory", "", "the directory login name (sAMAccountName or uid)")
	enrollment.Flags().String("directory-id", "", "the directory's id in IDENTITY_PROVIDERS_FILE (ADR-0076); empty: the directory of the LDAP_* variables")

	reset := &cobra.Command{
		Use: "reset", Short: "Réinitialiser le second facteur d'un compte", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			authn, _ := cmd.Flags().GetString("authn")
			username, _ := cmd.Flags().GetString("username")
			return mfaReset(authn, username, cmd.OutOrStdout())
		},
	}
	addMFAAccountFlags(reset)

	keys := &cobra.Command{
		Use: "keys", Short: "Lister les clés de sécurité d'un compte", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			authn, _ := cmd.Flags().GetString("authn")
			username, _ := cmd.Flags().GetString("username")
			return mfaKeys(authn, username, cmd.OutOrStdout())
		},
	}
	addMFAAccountFlags(keys)

	revoke := &cobra.Command{
		Use: "revoke-key", Short: "Révoquer une clé de sécurité", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			authn, _ := cmd.Flags().GetString("authn")
			username, _ := cmd.Flags().GetString("username")
			key, _ := cmd.Flags().GetString("key")
			return mfaRevokeKey(authn, username, key, cmd.OutOrStdout())
		},
	}
	addMFAAccountFlags(revoke)
	revoke.Flags().String("key", "", "the key's identifier, as mfa keys gives it")

	mfa.AddCommand(enrollment, reset, keys, revoke)

	// ADR-0181: lift the lock of a login identifier, whether an account holds it or not.
	auth := &cobra.Command{Use: "auth", Short: "Connexions : verrou d'un identifiant", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return errors.New(usage) }}
	unlock := &cobra.Command{
		Use: "unlock", Short: "Lever le verrou d'un identifiant après trop d'échecs de connexion", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			authn, _ := cmd.Flags().GetString("authn")
			username, _ := cmd.Flags().GetString("username")
			directory, _ := cmd.Flags().GetString("directory")
			directoryID, _ := cmd.Flags().GetString("directory-id")
			return authUnlock(authn, username, directory, directoryID, cmd.OutOrStdout())
		},
	}
	unlock.Flags().String("authn", "", "URL of the Authentication Service, e.g. unix:///run/openbastion/authentication/internal.sock")
	unlock.Flags().String("username", "", "the local identifier, as it was typed (case and spaces at both ends do not matter)")
	unlock.Flags().String("directory", "", "the directory login name (sAMAccountName or uid)")
	unlock.Flags().String("directory-id", "", "the directory's id in IDENTITY_PROVIDERS_FILE (ADR-0076); empty: the directory of the LDAP_* variables")
	auth.AddCommand(unlock)

	// ADR-0244: the secrets with which the identity providers announce who left.
	scim := &cobra.Command{Use: "scim", Short: "Secrets SCIM des fournisseurs d'identité, et départs en masse", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return errors.New(usage) }}
	createToken := &cobra.Command{
		Use: "create-token", Short: "Créer le secret SCIM d'un fournisseur, montré une fois", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			authn, _ := cmd.Flags().GetString("authn")
			provider, _ := cmd.Flags().GetString("provider")
			days, _ := cmd.Flags().GetInt("days")
			return scimCreateToken(authn, provider, days, cmd.OutOrStdout())
		},
	}
	createToken.Flags().String("provider", "", "the provider's id in IDENTITY_PROVIDERS_FILE")
	createToken.Flags().Int("days", 365, "how long it lasts (1-365)")
	tokens := &cobra.Command{
		Use: "tokens", Short: "Lister les secrets SCIM, sans leur valeur", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			authn, _ := cmd.Flags().GetString("authn")
			return scimTokens(authn, cmd.OutOrStdout())
		},
	}
	revokeToken := &cobra.Command{
		Use: "revoke-token", Short: "Révoquer un secret SCIM", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			authn, _ := cmd.Flags().GetString("authn")
			id, _ := cmd.Flags().GetString("id")
			return scimRevokeToken(authn, id, cmd.OutOrStdout())
		},
	}
	revokeToken.Flags().String("id", "", "the secret's identifier, as scim tokens gives it")
	confirm := &cobra.Command{
		Use: "confirm-departures", Short: "Laisser passer les départs en masse retenus d'un fournisseur", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			authn, _ := cmd.Flags().GetString("authn")
			provider, _ := cmd.Flags().GetString("provider")
			hours, _ := cmd.Flags().GetInt("hours")
			return scimConfirmDepartures(authn, provider, hours, cmd.OutOrStdout())
		},
	}
	confirm.Flags().String("provider", "", "the provider's id in IDENTITY_PROVIDERS_FILE")
	confirm.Flags().Int("hours", 2, "how long every departure goes through (1-24); 0: the guard stays, and counts again from none")
	for _, cmd := range []*cobra.Command{createToken, tokens, revokeToken, confirm} {
		cmd.Flags().String("authn", "", "URL of the Authentication Service, e.g. unix:///run/openbastion/authentication/internal.sock")
	}
	scim.AddCommand(createToken, tokens, revokeToken, confirm)
	root.AddCommand(user, audit, mfa, auth, scim, sharedcommand.NewVersionCommand())
	return root
}

func addMFAAccountFlags(cmd *cobra.Command) {
	cmd.Flags().String("authn", "", "URL of the Authentication Service, e.g. unix:///run/openbastion/authentication/internal.sock")
	cmd.Flags().String("username", "", "the account's name (ldap:<id> for a directory account)")
}

func run(args []string, stdin io.Reader, stdout io.Writer) error {
	root := newRootCommand(stdin)
	root.SetArgs(normalizeLegacyLongFlags(args))
	root.SetOut(stdout)
	err := root.Execute()
	if err != nil && strings.Contains(err.Error(), `unknown command`) {
		return errors.New(usage)
	}
	return err
}

// normalizeLegacyLongFlags keeps the CLI's historical single-dash long options
// while Cobra owns parsing and validation of the resulting command tree.
func normalizeLegacyLongFlags(args []string) []string {
	normalized := make([]string, len(args))
	for i, arg := range args {
		if len(arg) > 2 && arg[0] == '-' && arg[1] != '-' {
			normalized[i] = "-" + arg
			continue
		}
		normalized[i] = arg
	}
	return normalized
}

func userChangeFlags(cmd *cobra.Command) (authn, username, reason string) {
	authn, _ = cmd.Flags().GetString("authn")
	username, _ = cmd.Flags().GetString("username")
	reason, _ = cmd.Flags().GetString("reason")
	return authn, username, reason
}
