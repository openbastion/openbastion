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

## Ce qui est écrit à l'audit

| Événement | Quand | Sans Audit Service |
|---|---|---|
| `auth.user_created` | avant la création | rien n'est créé (`503`) |
| `auth.user_enabled` | avant la réactivation | rien n'est fait (`503`) |
| `auth.user_roles_changed` | avant, si un rôle est donné ; après, si des rôles sont seulement retirés | donner : rien n'est fait ; retirer : fait, l'événement suit |
| `auth.user_disabled` | après | fait, l'événement suit |

L'acteur est le certificat (`admin-cli`), pas la personne qui l'a utilisé : dites-le dans le motif si cela compte. Le motif fait 10 caractères à 256 octets, sans saut de ligne, et reste **pour toujours** dans la chaîne : ni secret, ni donnée personnelle inutile. Un événement envoyé après coup porte l'heure du geste dans `changed_at`.

Des événements en attente se voient dans la base : `SELECT count(*) FROM authentication_audit_owed`. Le journal d'Authentication le signale une fois par panne.

## Limites

- **La base d'Authentication sert à chaque requête authentifiée.** Si elle ne répond pas, la Gateway répond `503` à tout le monde.
- **Un groupe retiré dans l'annuaire n'agit qu'à la connexion suivante**, comme un départ chez un fournisseur OIDC. Pour couper tout de suite : `user disable`.
- Aucun compte ne s'efface, et son nom ne se réutilise pas.
- Aucune commande ne change un mot de passe.
