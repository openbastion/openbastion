# Gestion des politiques RBAC

Une politique lie un rôle à un motif de ressource et à un motif d’action (`docs/architecture/data-architecture.md` §3, ADR-0114). Exemple : autoriser le rôle `dba` à ouvrir des sessions sur les comptes préfixés `prod-db-` :

```sh
curl -X POST https://bastion.example.com/api/v1/policies \
  -H "Authorization: Bearer $ADMIN_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "dba-prod-db-access",
    "role": "dba",
    "resourcePattern": "vault:account:prod-db-*",
    "actionPattern": "session:create",
    "effect": "allow"
  }'
```

`actionPattern` est obligatoire. Une action exacte est préférable ; un joker final ne doit couvrir que la famille d’actions voulue. `*` reste accepté uniquement lorsqu’il est explicitement fourni et justifié. Une propriété absente, vide ou `null` est rejetée (`400`) : aucune politique ne reçoit une portée implicite.

Le comportement est **deny-by-default** (`docs/security/authorization-rbac-abac.md`) : un rôle sans politique associée n'ouvre l'accès à rien. Il n'existe pas de politique implicite « administrateur = accès total » — elle doit être créée explicitement si souhaitée.

## Ce que la création refuse, et ce qu'elle écrit (ADR-0225)

| Réponse | Cause |
|---|---|
| `400` | `effect` autre que `allow` ou `deny` (en minuscules) ; nom, rôle ou motif vide, de plus de 256 octets ou avec un caractère de contrôle |
| `409` « this policy would take away your own right to create policies… » | Un `deny` sur l'un de vos rôles, qui couvre `authz:policy-admin` et `authz:policy:create` (`*`/`*`, par exemple). Un `deny` l'emporte sur tout `allow`, et vous ne pourriez plus le retirer vous-même |
| `503` | Le magasin ne répond pas ou, pour un `allow`, l'Audit Service ou Authentication : rien n'est créé |

**Ce contrôle protège l'auteur, pas ses collègues** : un `deny` sur un rôle que vous n'avez pas peut encore retirer ce droit à tous ceux qui le portent. Relisez le rôle avant de créer un `deny`.

Chaque création est dans le journal d'audit : `authz.policy_created`, avec son auteur, le nom, le rôle, l'effet et les deux motifs. Un refus faute de droit y est aussi, marqué en échec. Un `allow` y est écrit **avant** d'exister. Un `deny` est créé même si l'audit est arrêté, car il retire un accès ; son événement attend dans la base et part ensuite. Les événements en attente se comptent ainsi, dans la base d'Authorization : `SELECT count(*) FROM authorization_audit_owed`.

Un utilisateur refusé par un `deny` lit `an explicit policy denies this access`, **sans le nom de la politique** : ce nom peut dire à un tiers ce qui se prépare. Pour savoir laquelle refuse, demandez l'explication (ci-dessous).

## Créer un `allow` demande votre second facteur (ADR-0232)

Un `allow` donne un accès. Si l'installation a un second facteur (`MFA_SECRET_KEY_HEX`), chaque création d'un `allow` en demande un :

1. Envoyez la politique. La réponse est `428`, avec un défi valable 120 s : `{"challenge": "…", "factors": ["totp"], …}`. Rien n'est créé.
2. Renvoyez **la même politique**, avec la preuve : `"proof": {"challenge": "…", "factor": "totp", "code": "123456"}`.

La preuve vaut pour vous, pour cette politique exacte, une seule fois. Un code TOTP ne sert qu'une fois : pour créer plusieurs politiques à la suite, attendez le code suivant, ou utilisez une clé de sécurité dans l'Admin UI.

| Cas | Ce qui se passe |
|---|---|
| Vous créez un `deny` | Aucune preuve : couper un accès n'attend pas |
| L'installation n'a pas de second facteur | L'`allow` est créé. L'audit porte `second_factor` : `none` au lieu de `verified` |
| `403 second_factor_not_enrolled` | Votre compte n'a pas de second facteur : enrôlez-en un (`docs/administration/second-factor.md`). **Un compte OIDC n'en a jamais dans OpenBastion** : il ne peut pas créer d'`allow` ici |
| `403 second_factor_refused` | Preuve fausse, expirée, déjà servie, ou donnée pour une autre politique. Recommencez à l'étape 1 |
| `429 second_factor_locked` | Trop de preuves fausses : attendez `Retry-After` |

**Avant d'activer le second facteur**, vérifiez qu'un administrateur des politiques pourra s'enrôler. **Dans l'Admin UI**, une fenêtre montre la politique et demande la preuve.

## Limiter un accès : horaire, réseau, second facteur (ADR-0236)

Un `allow` peut ne valoir que dans certaines conditions. Exemple : la production, en semaine, depuis le réseau d'administration, avec un second facteur.

```sh
curl -X POST https://bastion.example.com/api/v1/policies \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" \
  -d '{
    "name": "dba-prod-en-journee",
    "role": "dba",
    "resourcePattern": "vault:account:prod-*",
    "actionPattern": "session:create",
    "effect": "allow",
    "conditions": {
      "time": {"days": ["mon","tue","wed","thu","fri"], "from": "08:00", "to": "18:00", "timeZone": "Europe/Paris"},
      "networks": ["10.20.0.0/16"],
      "secondFactor": "required"
    }
  }'
```

| Condition | Remplie quand | À savoir |
|---|---|---|
| `time` | L'heure du serveur est dans la plage | `to` avant `from` passe minuit : `22:00`–`06:00` le vendredi finit samedi à 6 h. La session se ferme au plus tard à la fin de la plage, et l'échéance est annoncée à l'ouverture |
| `networks` | L'adresse du client est dans l'un des réseaux, 16 au plus | Exige `TRUSTED_PROXY_CIDRS` ([`configuration.md`](../deployment/configuration.md)). Sans elle, rien ne s'ouvre |
| `secondFactor` | Un second facteur a été donné à cette connexion | Ni un appareil de confiance, ni un code de récupération, ni une connexion OIDC |

- **Toutes les conditions d'une politique** doivent être remplies. Si **une seule** politique de la personne ouvre, l'accès s'ouvre.
- **Une politique sans condition l'emporte donc.** Pour restreindre un accès existant, créez la politique limitée, puis retirez l'ancienne. L'essai le signale : `redundant`.
- **Seulement sur un `allow`** de `session:create` ou de `session:breakglass`, écrits exactement. Ailleurs : `400`. L'administration d'OpenBastion ne peut pas se fermer par un horaire.
- **Les conditions sont revérifiées** à la création, à chaque connexion, à l'approbation, puis par la réévaluation des sessions ouvertes. Une demande approuvée hors horaire est refusée et reste en attente.
- **Restreindre une politique coupe des sessions ouvertes** : celles qui ne remplissent pas les nouvelles conditions, et celles ouvertes sous l'ancienne politique dont l'adresse et le second facteur n'ont pas été gardés.

**L'urgence (break-glass) passe outre les conditions de `session:create`.** Un `deny` et l'absence de politique refusent toujours. L'audit porte `conditions_waived`, et la revue après l'incident reste due. Pour limiter l'urgence elle-même, mettez des conditions sur sa propre politique (`session:breakglass`).

**Ouvrir pour un tiers** (ADR-0207) est accepté même si une condition manque : c'est la connexion du bénéficiaire qui la vérifie, sur lui.

**La personne refusée** lit la sorte de condition qui manque (horaire, réseau, second facteur), jamais sa valeur. L'audit porte `conditions_unmet`. L'adresse et le second facteur y sont écrits seulement quand une politique à conditions a compté.

**Dans l'Admin UI** : le formulaire de création, la liste, et « Pourquoi cet accès ? », où vous supposez une heure, une adresse et un second facteur. Par l'API, c'est le champ `context` d'`explain` et de `simulate`.

## Lire, expliquer, essayer (ADR-0225)

Ces trois lectures demandent un droit que la politique d'amorçage ne contient pas. L'administrateur se le donne :

```sh
curl -X POST https://bastion.example.com/api/v1/policies \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" \
  -d '{"name": "policy-readers", "role": "platform-admin", "resourcePattern": "authz:policy-admin", "actionPattern": "authz:policy:read", "effect": "allow"}'
```

**Ce droit montre toute la carte des accès** : donnez-le comme un droit d'administration.

| Question | Route | À savoir |
|---|---|---|
| Quelles politiques existent ? | `GET /policies?role=dba&effect=deny&page=1` | 50 par page, 100 au plus ; filtres exacts |
| Pourquoi cette personne entre-t-elle, ou non ? | `POST /policies/explain` avec `userId` **ou** `roles`, `resource`, `action` | Pour un `userId`, il faut aussi `directory:user:read` sur `directory:user-admin` |
| Que changerait cette politique ? | `POST /policies/simulate` avec `policy` et, au besoin, `questions` | Rien n'est créé |
| Que changerait son retrait ? | `POST /policies/simulate` avec `withdraw`, son identifiant, et, au besoin, `questions` | Rien n'est retiré |

```sh
curl -X POST https://bastion.example.com/api/v1/policies/explain \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" \
  -d '{"roles": ["dba"], "resource": "vault:account:prod-db-01", "action": "session:create"}'
```

La réponse donne `outcome` (`allowed`, `denied_by_policy`, `no_policy`, `conditions_not_met`) et chaque politique qui couvre la question, avec sa part : `decides` (elle donne la réponse), `overridden` (un `allow` annulé par un `deny`), `inert` (un `allow` large qui n'ouvre pas le break-glass, faute de le nommer), `unmet` (un `allow` dont une condition n'est pas remplie). Sans `context`, la question est posée maintenant, d'une adresse inconnue et sans second facteur.

L'essai rend le motif pour lequel la création serait refusée (`refusal`), la politique qui fait déjà la même chose (`redundant`), celles d'effet contraire qui se croisent avec elle (`overlaps`) et, pour chaque question, la réponse avant et après. Celles d'un autre rôle (`otherRoles`) ne comptent que pour qui porte les deux rôles.

**Dans l'Admin UI** : `Accès privilégiés`, onglet `Politiques`. La liste et « Pourquoi cet accès ? » y sont dès que vous avez ce droit ; `Essayer sans créer` est à côté de `Créer`.

**Trois limites à garder en tête :**

- « Autorisé » ne veut pas dire que la session s'ouvrira : l'approbation, l'épinglage de la cible et les quotas se décident ailleurs.
- La réponse vaut pour maintenant. Un refus d'hier s'explique avec les politiques et les rôles d'aujourd'hui, et un rôle gagné n'entre dans le jeton qu'à la connexion suivante.
- Une ressource ou un compte cible qui n'existe pas reçoit une réponse aussi : Authorization ne connaît que les noms.

Chaque lecture est dans le journal d'audit **avant** d'être rendue (`authz.policies_read`, `authz.decision_explained`, `authz.policy_simulated`). Si l'Audit Service ne répond pas : `503`, et rien n'est montré.

## Retirer une politique (ADR-0231)

Une politique ne se modifie pas : créez la nouvelle, puis retirez l'ancienne. Il faut deux droits sur `authz:policy-admin` : `authz:policy:create`, que l'amorçage donne, et `authz:policy:withdraw`, que l'administrateur se donne :

```sh
curl -X POST https://bastion.example.com/api/v1/policies \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" \
  -d '{"name": "policy-withdrawers", "role": "platform-admin", "resourcePattern": "authz:policy-admin", "actionPattern": "authz:policy:withdraw", "effect": "allow"}'
```

Puis, avec l'identifiant rendu par `GET /policies` :

```sh
curl -X POST https://bastion.example.com/api/v1/policies/$POLICY_ID/withdraw \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" \
  -d '{"reason": "le projet est terminé"}'
```

| | Retirer un `allow` | Retirer un `deny` |
|---|---|---|
| Effet | **Prend** un accès. Les sessions qu'il permettait sont coupées | **Rend** un accès à ceux qu'un `allow` autorise |
| Second facteur | Non | Oui, à chaque fois : `428` et un défi, puis le même corps avec `proof` |
| Audit en panne | Retiré quand même ; l'événement part ensuite | `503`, et le refus tient toujours |

**Dans l'Admin UI** : le bouton `Retirer` de chaque politique. Il montre d'abord ce que le retrait changerait, puis demande le motif et, pour un `deny`, le second facteur.

| Refus | Cause |
|---|---|
| `403 forbidden` | Un des deux droits manque. La réponse est la même si la politique n'existe pas |
| `403 second_factor_unavailable`, `second_factor_not_enrolled` | L'installation, ou votre compte, n'a pas de second facteur : le `deny` reste. **Il n'y a pas de commande de secours** ; enrôlez un second facteur (`docs/administration/second-factor.md`) |
| `404 no_such_policy` | Elle n'est plus en vigueur |
| `409 locks_author_out` | Le retrait vous ôterait votre propre droit de créer ou de retirer. Un collègue qui a ces droits par une autre politique peut le faire |

Chaque retrait est dans le journal d'audit : `authz.policy_withdrawn`, avec son auteur, la politique entière et le motif. La politique reste lisible dans la base d'Authorization, table `policies_withdrawn` ; aucune décision ne la lit.
