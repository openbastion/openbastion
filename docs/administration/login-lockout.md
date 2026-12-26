# Verrou d'un identifiant après trop d'échecs (ADR-0181)

Le budget du Gateway freine **une adresse** (ADR-0014) : 5 essais en rafale, puis un par minute. Une attaque répartie sur beaucoup d'adresses contre **un** compte n'est pas freinée par ce budget. L'Authentication Service tient donc un second verrou, **par identifiant saisi**.

## Ce qu'il fait

- **Il compte les échecs d'un identifiant** :
  - un mot de passe faux, local ou d'annuaire ;
  - un second facteur faux (code, clé de sécurité, code d'enrôlement, code de récupération — ADR-0177) ;
  - une preuve fausse avant la génération des codes de récupération, comptée **par compte** dans un espace à part (`recovery-proof`) : elle ne verrouille pas l'identifiant de connexion, et ce verrou-là ne se lève pas par `auth unlock` : il expire ;
  - qu'un compte porte cet identifiant ou non.

  L'identifiant est normalisé : espaces des deux bouts retirés, NFC, minuscules. `Alice` et ` alice ` sont donc un seul identifiant.

  L'identifiant local et celui d'un annuaire sont deux identifiants distincts, même s'ils ont le même nom.

  Un annuaire qui ne répond pas n'est pas un échec de l'identifiant.
- **Au seuil, l'identifiant est verrouillé** pour la durée du verrou. Pendant ce temps :
  - tout est refusé, **même un bon mot de passe** ;
  - l'annuaire n'est pas interrogé ;
  - un défi de second facteur obtenu avant le verrou est refusé aussi.

  La réponse est un `429`, avec `Retry-After` et le corps `{"error":"locked","retryAfter":N}`. Elle est la même qu'un compte existe ou non : le verrou ne dit pas qui existe.
- **Une connexion réussie remet le compte à zéro**, ainsi qu'une fenêtre écoulée. Un verrou qui commence remet aussi le compte à zéro : à sa fin, l'identifiant a de nouveau autant d'essais que le seuil.
- **L'identifiant n'est jamais gardé en clair** : la table `login_failures` n'en garde qu'un HMAC-SHA256, sous une clé dérivée de `TOKEN_SIGNING_KEY_HEX`. Un mot de passe tapé par erreur dans le champ de l'identifiant n'y est donc pas écrit.
- **Le début d'un verrou est écrit à l'audit** (`auth.identifier_locked`), une fois par verrou. Si un compte porte l'identifiant, l'événement le nomme ; sinon, il nomme l'identifiant comme le fait une connexion refusée (`auth.login_refused`). Le verrou tient même si l'audit ne répond pas.
- **Si la base ne répond pas**, la connexion est refusée (`503`), jamais laissée passer sans contrôle.

## Réglages

| Variable (Authentication Service) | Défaut | Bornes |
|---|---|---|
| `LOGIN_LOCKOUT_THRESHOLD` | `10` échecs | de 3 à 100 ; `0` désactive le verrou |
| `LOGIN_LOCKOUT_WINDOW` | `15m` | de `1m` à `24h` |
| `LOGIN_LOCKOUT_DURATION` | `15m` | de `1m` à `24h` |

Le verrou est **actif par défaut**. Une valeur hors de ses bornes ou illisible empêche le service de démarrer, et le message nomme la variable. Au démarrage, le service écrit dans son journal le verrou qu'il applique.

## Lever un verrou

```sh
openbastion-cli auth unlock -authn unix:///run/openbastion/authentication/internal.sock -username alice
openbastion-cli auth unlock -authn unix:///run/openbastion/authentication/internal.sock -directory alice -directory-id corp-ad
#   the local identifier "alice" is unlocked; its failures are forgotten
```

- L'identifiant n'a pas besoin d'être celui d'un compte.
- La levée est écrite à l'audit (`auth.identifier_unlocked`) **avant** d'être faite : si l'Audit Service ne répond pas, rien n'est levé.
- La route est `POST /auth/v1/lockout/clear`, réservée au certificat `admin-cli`.

## Ce qui reste (voir aussi `../security/known-limitations.md`)

- **Un attaquant peut verrouiller un titulaire** : il échoue exprès sur son identifiant, pendant 15 minutes par défaut, et peut recommencer tant qu'il échoue. Les garde-fous :
  - le seuil et la durée ;
  - l'alerte sur `auth.identifier_locked` ;
  - la levée par un administrateur.
- **Le titulaire garde deux sorties** : une passkey (ADR-0176, `WEBAUTHN_PASSKEY_LOGIN=on`), ou le bon mot de passe sur un navigateur auquel il a fait confiance (ADR-0178, `MFA_TRUST_DEVICE_DAYS`). Rien d'autre ne passe le verrou, et la réponse est la même dans tous les autres cas. Une connexion par l'appareil de confiance ne lève pas le verrou ; elle est écrite à l'audit avec `identifier_locked: true`. Un mauvais mot de passe derrière un appareil de confiance du compte compte un échec et s'écrit `auth.login_refused` : à surveiller, c'est le signe possible d'un cookie volé (révoquer l'appareil, ADR-0178 §5).
- **Le compte des échecs est partagé**, entre l'annuaire et ses répliques comme entre les réplicas du service, par la base. **Sans base**, en mémoire, chaque processus a le sien.
