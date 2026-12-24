# Comptes des utilisateurs

Pour l'administrateur qui crée un compte, traite un départ ou change des rôles (ADR-0229). Tout se fait par `openbastion-cli`, sous le certificat `admin-cli`. Il n'y a pas encore d'écran ni de route publique.

## Un départ, ou un compte compromis

```sh
openbastion-cli user disable -authn https://authentication:8086 -username alice -reason "a quitté l'entreprise"
```

- **À la requête suivante** : ses jetons sont refusés (`401`) et aucune connexion n'aboutit, quel que soit le fournisseur ou l'étape. La réponse est celle d'un mauvais mot de passe ; l'audit reçoit `auth.login_refused` avec `reason=account_disabled`.
- **Ses sessions ouvertes sont coupées** (ADR-0223), en une seconde environ quand Authentication peut prévenir le Session Broker, sinon au balayage suivant. Une session d'urgence l'est aussi.
- **Ses appareils de confiance et ses connexions en cours sont effacés.** Ses clés, passkeys, TOTP et codes de récupération restent, pour une réactivation.
- **L'Audit Service peut être arrêté** : la coupure a lieu, et l'événement part quand il répond de nouveau.
- La commande peut être répétée. Elle coupe de nouveau tout, et garde la première date.

Un compte fédéré ou d'annuaire se nomme comme à l'audit : `ldap:<id>`, `oidc:<sub>`. Un compte jamais connecté ici n'existe pas encore : désactivez-le chez son fournisseur.

## Le réactiver

```sh
openbastion-cli user enable -authn https://authentication:8086 -username alice -reason "retour de congé, ticket 4812"
```

Les jetons d'avant restent refusés, il faut se reconnecter. Les rôles sont ceux d'avant : relisez-les.

## Changer les rôles d'un compte local

```sh
openbastion-cli user set-roles -authn https://authentication:8086 -username alice -roles dba,ops -reason "rejoint l'exploitation"
```

- `-roles` est la liste **complète** : ce qui n'y est pas est retiré. `-roles ""` retire tout.
- Un rôle retiré cesse à la requête suivante. **Un rôle donné attend la prochaine connexion**, parce qu'il peut exiger un second facteur.
- Les rôles d'un compte LDAP ou OIDC viennent de ses groupes : la commande répond `409`.

## Les comptes d'un annuaire LDAP ou Active Directory

**Ils sont relus toutes les 15 minutes** (`DIRECTORY_RESYNC_INTERVAL`), sans rien à faire :

| Dans l'annuaire | Ici, à la passe suivante |
|---|---|
| Un groupe déclaré est retiré | Le rôle cesse ; ses sessions sont revérifiées (ADR-0223) |
| Un groupe déclaré est ajouté | Le rôle est au compte ; il sert après une nouvelle connexion |
| L'entrée est effacée ou désactivée, ou il ne reste aucun groupe déclaré | Plus aucun rôle, jetons refusés, sessions coupées, appareils de confiance effacés |
| Le compte est verrouillé pour un temps, après de mauvais mots de passe | Rien |
| L'annuaire ne répond pas, ou répond mal | Rien, et une alerte |

Pour couper sans attendre 15 minutes : `user disable`.

**Une passe qui viderait presque tout n'est pas appliquée.** Si au moins 10 comptes, et plus de la moitié de ceux qui ont un rôle, devaient tout perdre, rien ne change et l'alerte `auth.directory_resync_failed` part avec `reason=mass_revocation`. C'est presque toujours une base de recherche, un droit du compte de service ou une table de rôles à corriger. Si les départs sont vrais, désactivez ces comptes avec `user disable` : ils sortent du décompte, et le reste s'applique dès qu'il passe sous le seuil.

Un compte OIDC n'est pas relu : son départ agit à sa connexion suivante, ou aussitôt par `user disable`.

## Ce qui est écrit à l'audit

| Événement | Quand | Sans Audit Service |
|---|---|---|
| `auth.user_created` | avant la création | rien n'est créé (`503`) |
| `auth.user_enabled` | avant la réactivation | rien n'est fait (`503`) |
| `auth.user_roles_changed` | avant, si un rôle est donné ; après, si des rôles sont seulement retirés | donner : rien n'est fait ; retirer : fait, l'événement suit |
| `auth.user_disabled` | après | fait, l'événement suit |
| `auth.user_directory_revoked` | après : l'annuaire ne donne plus aucun rôle (`reason` : `absent_or_disabled` ou `no_mapped_group`) | fait, l'événement suit |
| `auth.directory_resync_failed` | un annuaire n'est plus relu (`reason` : `directory_unavailable` ou `mass_revocation`) ; poussé comme [alerte](notifications.md) | réessayé à la passe suivante |

L'acteur est le certificat (`admin-cli`), pas la personne qui l'a utilisé : dites-le dans le motif si cela compte. Un changement venu de l'annuaire n'a pas d'acteur. Le motif fait 10 caractères à 256 octets, sans saut de ligne, et reste **pour toujours** dans la chaîne : ni secret, ni donnée personnelle inutile. Un événement envoyé après coup porte l'heure du geste dans `changed_at`.

Des événements en attente se voient dans la base : `SELECT count(*) FROM authentication_audit_owed`. Le journal d'Authentication le signale une fois par panne.

## Limites

- **La base d'Authentication sert à chaque requête authentifiée.** Si elle ne répond pas, la Gateway répond `503` à tout le monde.
- **Un départ dans l'annuaire agit en 15 minutes au plus**, si l'annuaire répond ; chez un fournisseur OIDC, à la connexion suivante. Pour couper tout de suite : `user disable`.
- **Moins de 10 départs s'appliquent toujours**, même s'ils sont tout l'annuaire.
- **Un compte illisible arrête la passe de tout son annuaire**, qui est réessayée chaque minute.
- Les comptes d'un annuaire retiré de la configuration ne sont plus relus : ils ne peuvent plus se connecter, mais un jeton en cours va à son terme. Désactivez-les.
- Le nom affiché n'est mis à jour qu'à la connexion.
- Aucun compte ne s'efface, et son nom ne se réutilise pas.
- Aucune commande ne change un mot de passe.
