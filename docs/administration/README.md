# Administration

Pour l'administrateur de la plateforme, une fois l'installation faite ([`../deployment/`](../deployment/README.md)). Le périmètre est celui du MVP.

| Page | Contenu |
|---|---|
| [`initial-setup.md`](initial-setup.md) | Les premiers gestes après l'installation |
| [`privileged-accounts.md`](privileged-accounts.md) | Comptes privilégiés au Vault : onboarding, clé d'hôte, rotation, SFTP et SCP |
| [`remote-sites.md`](remote-sites.md) | Sites isolés : installer un agent, dire ce qu'il peut joindre, le révoquer (ADR-0250) |
| [`host-monitoring.md`](host-monitoring.md) | Surveiller un hôte : installer le Security Agent, lire qui s'y connecte et qui y prend des droits ; Linux, Windows, macOS (ADR-0251) |
| [`ssh-certificates.md`](ssh-certificates.md) | Sessions SSH par certificat : mise en place sur la cible, changement d'autorité, dépannage (ADR-0226) |
| [`access-policies.md`](access-policies.md) | Politiques RBAC |
| [`approval-workflows.md`](approval-workflows.md) | Accès d'urgence (break-glass) : bornes, double validation, notification |
| [`session-recording.md`](session-recording.md) | Politique d'enregistrement : enregistrer ou refuser (ADR-0008) |
| [`session-takeover.md`](session-takeover.md) | Prise en main d'une session RDP ou VNC par un administrateur : activer, autoriser, surveiller, désactiver (ADR-0206) |
| [`identity-providers.md`](identity-providers.md) | Fédération d'identité (OIDC, ADR-0035) et annuaire LDAP/AD (ADR-0061) |
| [`scim-entra-okta.md`](scim-entra-okta.md) | Régler SCIM dans Entra ID et Okta, vérifier qu'un départ coupe l'accès (ADR-0244) |
| [`identity-provider-trial.md`](identity-provider-trial.md) | Essayer SAML et SCIM avec un vrai Entra ID ou un vrai Okta, pas à pas, et quoi rapporter |
| [`user-accounts.md`](user-accounts.md) | Créer, désactiver, réactiver un compte, changer ses rôles, donner un code d'activation : par l'Admin UI, la CLI ou l'API (ADR-0229) |
| [`login-lockout.md`](login-lockout.md) | Verrou d'un identifiant après trop d'échecs de connexion, et sa levée (ADR-0181) |
| [`second-factor.md`](second-factor.md) | Second facteur TOTP exigé par rôle, enrôlement par code d'administrateur, remise à zéro (ADR-0062) |
| [`audit-and-compliance.md`](audit-and-compliance.md) | Supervision et audit : chaîne, clé, ancrage, rétention |
| [`siem-export.md`](siem-export.md) | Envoyer le journal d'audit à un SIEM : collecteur Vector, règles à poser, vérification (ADR-0227) |
| [`notifications.md`](notifications.md) | Les webhooks signés : alertes de l'audit (ADR-0045), break-glass (ADR-0012, ADR-0013) ; vérifier une signature |

## Pages prévues

| Page | État |
|---|---|
| `user-and-group-management.md` | Voir [`user-accounts.md`](user-accounts.md). Pas de groupes locaux (ADR-0229, point 14). |
| `secret-rotation.md` | La rotation est décrite dans [`privileged-accounts.md`](privileged-accounts.md) (ADR-0037, ADR-0040, ADR-0041, ADR-0044). |
| `monitoring.md` | Voir [`../operations/`](../operations/README.md). |
