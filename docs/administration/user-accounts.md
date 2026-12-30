# Comptes des utilisateurs

Pour l'administrateur qui crée un compte, traite un départ ou change des rôles (ADR-0229). Trois voies : l'Admin UI, `openbastion-cli` sous le certificat `admin-cli`, ou l'API publique avec son propre jeton.

## Depuis l'Admin UI

`Accès privilégiés`, onglet `Utilisateurs` : chercher, `Gérer`, puis choisir le geste. L'onglet n'apparaît qu'avec le droit de lire les comptes, et chaque bouton grisé dit le droit qui manque (politiques à écrire : section « Administrer par l'API publique » ci-dessous).

- **Créer un compte ou `Donner un code`** montre le code une seule fois. S'il est perdu, donnez-en un autre.
- **Les rôles se saisissent** : l'écran ne connaît pas la liste des rôles. Relisez ce qu'il annonce donner et retirer.
- **« Chez son fournisseur »** (compte OIDC ou SAML dont le fournisseur déclare SCIM, ADR-0244) : active, inactive, supprimée ou non annoncée. Inactive ou supprimée, la personne ne se connecte pas, même si son compte est actif ici.
- **« Le changement a peut-être été fait »** : la réponse s'est perdue. L'écran montre le compte relu ; vérifiez-le avant de recommencer.
- **Votre propre compte ne se change pas ici**, comme par l'API.

## Un départ, ou un compte compromis

```sh
openbastion-cli user disable -authn unix:///run/openbastion/authentication/internal.sock -username alice -reason "a quitté l'entreprise"
```

- **À la requête suivante** : ses jetons sont refusés (`401`) et aucune connexion n'aboutit, quel que soit le fournisseur ou l'étape. La réponse est celle d'un mauvais mot de passe ; l'audit reçoit `auth.login_refused` avec `reason=account_disabled`.
- **Ses sessions ouvertes sont coupées** (ADR-0223), en une seconde environ quand Authentication peut prévenir le Session Broker, sinon au balayage suivant. Une session d'urgence l'est aussi.
- **Ses appareils de confiance et ses connexions en cours sont effacés.** Ses clés, passkeys, TOTP et codes de récupération restent, pour une réactivation.
- **L'Audit Service peut être arrêté** : la coupure a lieu, et l'événement part quand il répond de nouveau.
- La commande peut être répétée. Elle coupe de nouveau tout, et garde la première date.

Un compte fédéré ou d'annuaire se nomme comme à l'audit : `ldap:<id>`, `oidc:<sub>`. Un compte jamais connecté ici n'existe pas encore : désactivez-le chez son fournisseur.

## Le réactiver

```sh
openbastion-cli user enable -authn unix:///run/openbastion/authentication/internal.sock -username alice -reason "retour de congé, ticket 4812"
```

Les jetons d'avant restent refusés, il faut se reconnecter. Les rôles sont ceux d'avant : relisez-les.

## Changer les rôles d'un compte local

```sh
openbastion-cli user set-roles -authn unix:///run/openbastion/authentication/internal.sock -username alice -roles dba,ops -reason "rejoint l'exploitation"
```

- `-roles` est la liste **complète** : ce qui n'y est pas est retiré. `-roles ""` retire tout.
- Un rôle retiré cesse à la requête suivante. **Un rôle donné attend la prochaine connexion**, parce qu'il peut exiger un second facteur.
- Les rôles d'un compte LDAP ou OIDC viennent de ses groupes : la commande répond `409`.

## Donner un mot de passe : le code d'activation

L'administrateur ne connaît jamais le mot de passe. Il donne un code, valable **24 heures et une seule fois** :

```sh
openbastion-cli user activation-code -authn unix:///run/openbastion/authentication/internal.sock -username alice -reason "mot de passe oublié, ticket 4911"
```

Sur la page de connexion de l'Admin UI ou du portail, le titulaire ouvre `J'ai un code d'activation`, choisit son mot de passe (12 caractères au moins), puis se connecte. Sans navigateur :

```sh
curl -X POST https://bastion.example/auth/activate -H 'Content-Type: application/json' \
  -d '{"username":"alice","code":"…","password":"…"}'
```

- **Qui a le code peut s'en servir** : remettez-le en main propre ou par un canal sûr.
- Le mot de passe d'avant vaut jusqu'à ce que le code serve. Ensuite, ses jetons et ses appareils de confiance ne valent plus.
- **Le second facteur reste.** Pour le remettre à zéro, voir [`second-factor.md`](second-factor.md).
- Un nouveau code remplace le précédent. Ajouter un rôle ou désactiver le compte annule le code en attente : redonnez-en un.
- Des codes faux verrouillent le nom, comme de mauvais mots de passe ([`login-lockout.md`](login-lockout.md)).

## Administrer par l'API publique

Les routes sont sous `/directory/users` ([`openapi.yaml`](../api/rest/openapi.yaml)) : chercher, lire, créer, changer les rôles, désactiver, réactiver, donner un code.

**Il faut d'abord écrire les politiques, à la CLI ou avec un compte qui administre déjà les politiques.** Un exemple : le rôle `helpdesk` gère les comptes, mais ne peut donner que `dba` et `ops`.

| Ressource | Action | Ce que cela permet |
|---|---|---|
| `directory:user-admin` | `directory:user:read` | chercher et lire |
| `directory:user-admin` | `directory:user:create`, `:update`, `:disable`, `:enable`, `:reset` | un geste chacun ; `directory:user:*` pour tous |
| `directory:role:dba` | `directory:role:assign` | donner et retirer `dba` |
| `directory:role:ops` | `directory:role:assign` | donner et retirer `ops` |

- **Une politique `allow` sur `*` couvre déjà tout cela.** Relisez les vôtres.
- **Réactiver un compte ou lui donner un code demande le droit sur chacun de ses rôles.** Sans cela, `helpdesk` prendrait le compte d'un administrateur en lui donnant un code.
- **Désactiver ne demande que `directory:user:disable`**, quels que soient les rôles du compte.
- **Nul n'agit sur son propre compte** (`403 own_account`) : demandez à un collègue, ou passez par la CLI.
- **Créer, réactiver, ajouter un rôle et donner un code demandent un second facteur**, à chaque fois. La route répond `428` avec un défi ; on renvoie la même demande avec la preuve. Une installation sans second facteur (`403 second_factor_unavailable`) garde la CLI pour ces gestes.
- Chaque changement porte la `revision` lue. `409 account_changed` : quelqu'un l'a changé entre-temps, relisez-le.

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
| `auth.user_activation_code_issued` | avant de rendre le code ; ni le code ni son empreinte n'y sont | aucun code (`503`) |
| `auth.user_activated` | avant de changer le mot de passe | rien n'est changé (`503`) |
| `auth.mfa_action_challenge_issued`, `auth.mfa_action_verified` | un second facteur demandé, puis prouvé, pour un geste sur ce compte (`action`) | le geste est refusé (`503`) |
| `directory.user_change_refused` | un geste refusé par la Gateway : `right_missing`, `role_not_assignable` ou `own_account` | le refus reste, l'événement est perdu |
| `directory.user_accounts.read` | une page ou un compte lu par l'API | la lecture est servie, l'événement est perdu |
| `auth.user_roles_changed` | avant, si un rôle est donné ; après, si des rôles sont seulement retirés | donner : rien n'est fait ; retirer : fait, l'événement suit |
| `auth.user_disabled` | après | fait, l'événement suit |
| `auth.user_directory_revoked` | après : l'annuaire ne donne plus aucun rôle (`reason` : `absent_or_disabled` ou `no_mapped_group`) | fait, l'événement suit |
| `auth.scim_user_revoked` | après : le fournisseur annonce la personne inactive ou supprimée, ou plus aucun groupe qui vaille un rôle (`reason` : `inactive`, `deleted` ou `no_mapped_group` ; ADR-0244) | fait, l'événement suit |
| `auth.scim_roles_reduced` | après : le fournisseur a retiré la personne d'un groupe, et il lui reste des rôles (`roles_removed`, `roles_left` ; ADR-0244) | fait, l'événement suit |
| `auth.directory_resync_failed` | un annuaire n'est plus relu (`reason` : `directory_unavailable` ou `mass_revocation`) ; poussé comme [alerte](notifications.md) | réessayé à la passe suivante |

Par l'API, l'acteur est la personne du jeton. Par la CLI, c'est le certificat (`admin-cli`) : dites dans le motif qui l'a utilisé si cela compte. Un changement venu de l'annuaire n'a pas d'acteur ; venu de SCIM, c'est `scim:<fournisseur>`. Le motif fait 10 caractères à 256 octets, sans saut de ligne, et reste **pour toujours** dans la chaîne : ni secret, ni donnée personnelle inutile. Un événement envoyé après coup porte l'heure du geste dans `changed_at`.

Des événements en attente se voient dans la base : `SELECT count(*) FROM authentication_audit_owed`. Le journal d'Authentication le signale une fois par panne.

## Limites

- **La base d'Authentication sert à chaque requête authentifiée.** Si elle ne répond pas, la Gateway répond `503` à tout le monde.
- **Un départ dans l'annuaire agit en 15 minutes au plus**, si l'annuaire répond ; chez un fournisseur OIDC, à la connexion suivante. Pour couper tout de suite : `user disable`.
- **Moins de 10 départs s'appliquent toujours**, même s'ils sont tout l'annuaire.
- **Un compte illisible arrête la passe de tout son annuaire**, qui est réessayée chaque minute.
- Les comptes d'un annuaire retiré de la configuration ne sont plus relus : ils ne peuvent plus se connecter, mais un jeton en cours va à son terme. Désactivez-les.
- Le nom affiché n'est mis à jour qu'à la connexion.
- Aucun compte ne s'efface, et son nom ne se réutilise pas.
- Un titulaire ne change pas seul son mot de passe : il lui faut un code.
- `user create` par la CLI prend toujours un mot de passe, que l'administrateur connaît ; donnez ensuite un code.
