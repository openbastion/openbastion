# ADR-0181 — Le serveur verrouille un identifiant après trop d'échecs ; le client n'en affiche que la durée

**Statut** `Accepté` · 7 décembre 2026 · contrat serveur demandé par le propriétaire du projet le 7 décembre 2026 (« Tu dois reprendre ces éléments avec contrat serveur : […] verrouillage côté client »). Reprend les points 6 et 7 d'ADR-0168. Accepté sur son go du 7 décembre 2026 (« Ces ADR, acceptés »).

**Contexte**

- Le seul verrou des connexions est le budget **par adresse** de la Gateway (ADR-0014) : 5 essais en rafale, puis un par minute. L'interface affiche son `Retry-After` en compte à rebours (ADR-0168 §7). Le paquet ne compte aucun échec, et un rechargement ne lève rien.
- Une attaque distribuée sur **un** compte (beaucoup d'adresses, quelques essais chacune) n'est pas freinée par ce budget.
- Un verrou par compte a son revers : n'importe qui peut verrouiller le compte d'un autre en échouant exprès. Et un verrou qui ne vaut que pour les comptes existants dit lesquels existent.
- Un « verrouillage côté client » seul ne protège rien : le client se contourne. Le verrou doit être tenu par le serveur ; le client ne fait que le dire.

**Décision**

1. **Le verrou porte sur l'identifiant saisi**, qu'un compte existe ou non. L'identifiant est normalisé (minuscules, NFC, espaces retirés), puis gardé seulement en HMAC-SHA256 sous une clé du service. Il n'est jamais gardé en clair : un mot de passe tapé dans le champ de l'identifiant n'est pas écrit. Le choix de l'annuaire en fait partie (`ldap:<annuaire>:<nom>`).
2. **Le compte des échecs** : un mot de passe faux, et un second facteur faux (code, clé, code de récupération, approbation refusée) comptent un échec pour l'identifiant. Table `login_failures (identifier_mac, failures, window_started_at, locked_until)`, migration `015_login_failures.sql`, idempotente, partagée par les répliques.
3. **Les bornes**, à défaut strict :
   - `LOGIN_LOCKOUT_THRESHOLD` (défaut 10, de 3 à 100) échecs dans `LOGIN_LOCKOUT_WINDOW` (défaut 15 min) verrouillent l'identifiant pendant `LOGIN_LOCKOUT_DURATION` (défaut 15 min, au plus 24 h) ;
   - une connexion réussie remet le compte à zéro ;
   - `LOGIN_LOCKOUT_THRESHOLD=0` désactive le verrou.

   Hors bornes : refus de démarrer.
4. **Pendant le verrou, tout est refusé, même un bon mot de passe** : `429` avec `Retry-After` (les secondes restantes) et `{"error": "locked", "retryAfter": N}`. C'est la forme du budget par adresse (ADR-0014) : l'interface l'affiche déjà en compte à rebours (ADR-0168 §7, `retryAfterOf`). La même réponse vaut pour un identifiant sans compte : le verrou ne dit pas qui existe.
5. **Ce qui passe le verrou**, parce qu'un attaquant ne peut pas le deviner :
   - une passkey (ADR-0176) : elle ne prend pas d'identifiant ;
   - un mot de passe juste accompagné d'un appareil de confiance (ADR-0178) **de ce compte**. Le second facteur reste celui que les règles d'ADR-0178 exigent.

   Le titulaire légitime garde ainsi un chemin pendant qu'on le verrouille. Un rôle strict garde le sien : sa passkey.
6. **L'audit** : le début d'un verrou est écrit (`auth.identifier_locked`, avec le compte quand il existe), une fois par verrou. Les refus pendant le verrou ne sont pas écrits un par un : ce sont ceux que le budget de la Gateway compte déjà.
7. **Le déverrouillage par l'administrateur** : `openbastion-cli auth unlock -username NOM` (route `POST /auth/v1/lockout/clear`, réservée à `admin-cli`, écrite à l'audit).
8. **Le client ne compte rien** : il affiche le `Retry-After` du serveur, comme pour le budget par adresse. Un rechargement ne lève pas le verrou ; aucun état de verrou n'est gardé dans le navigateur.

**Conséquences**

- (+) Une attaque distribuée sur un compte est arrêtée au seuil, quel que soit le nombre d'adresses.
- (+) Pas d'énumération : un identifiant sans compte se verrouille comme un autre.
- (+) Le titulaire garde un chemin pendant un verrou : sa passkey ou son appareil de confiance.
- (−) **Un attaquant peut verrouiller un titulaire** qui n'a ni passkey ni appareil de confiance : pendant 15 minutes par défaut, renouvelables tant qu'il échoue. C'est un déni de service ciblé, borné par le seuil, la durée, l'audit et le déverrouillage par l'administrateur.
- (−) Qui a volé le cookie d'un appareil de confiance passe le verrou de ce compte : il reste freiné par le budget de son adresse (ADR-0014), et l'appareil se révoque (ADR-0178 §5).
- (−) Une base de plus à chaque échec de connexion (une ligne par identifiant tenté). Les lignes d'une fenêtre passée sont supprimées.
- (−) Les identifiants, même passés par HMAC, révèlent leur nombre de tentatives à qui lit la base et détient la clé.

**Alternatives envisagées**

- **Un verrou tenu par le client** (compteur en `localStorage`) : écarté ; il se contourne en effaçant le stockage ou en appelant l'API directement.
- **Verrouiller le compte seulement s'il existe** : écarté ; la réponse dirait quels comptes existent.
- **Un délai croissant au lieu d'un verrou** : écarté pour ce premier pas ; plus doux pour le titulaire, mais il laisse un attaquant patient continuer. Il reste possible par un ADR de plus.
- **Verrouiller par couple (identifiant, adresse)** : écarté ; l'attaque distribuée, que ce verrou doit arrêter, passerait.

**Mise en œuvre** (7 décembre 2026)

- **Serveur** :
  - `internal/application/lockout.go` : le contrôle, le compte, la remise à zéro, la levée et la configuration ;
  - le dépôt `login_failures`, en mémoire et en PostgreSQL ;
  - le contrôle du verrou dans `Login`, `LoginLDAP` et `liveChallenge` (tout défi de second facteur) ;
  - l'échec compté dans `Login`, `LoginLDAP` et `fail` (tout second facteur faux) ;
  - la remise à zéro à l'émission du jeton (`tokenOrChallenge` et `finish`).
- **HTTP** :
  - `429` avec `Retry-After` et `{"error":"locked","retryAfter":N}` sur `/auth/v1/login`, `/auth/v1/ldap/login` et les routes du second facteur ;
  - `503` si le compte des échecs ne peut être lu ni écrit.

  La Gateway relayait déjà un `429` avec son `Retry-After` et son corps (`rejectUpstreamError`) : elle ne change pas. L'interface non plus : elle affichait déjà le `Retry-After` en compte à rebours (ADR-0168 §7) et ne garde rien.
- **Administration** : `openbastion-cli auth unlock -authn URL (-username NOM | -directory NOM [-directory-id ID])`. La route est `POST /auth/v1/lockout/clear`, réservée à `admin-cli`. La levée est écrite à l'audit avant d'être faite.
- **Écarts avec le texte ci-dessus** :
  - §2 : la migration est `013_login_failures.sql`, pas `015` : ADR-0181 est mis en œuvre avant ADR-0177 et ADR-0178.
  - §1 : la clé du HMAC est dérivée de `TOKEN_SIGNING_KEY_HEX` (HMAC sous l'étiquette « openbastion login lockout key v1 »). Il n'y a donc pas de secret de plus à déployer, et le verrou peut être actif par défaut partout. Changer la clé de signature remet tous les comptes à zéro. Choix renversable.
  - §1 : « espaces retirés » s'entend des espaces des deux bouts. Une source d'annuaire s'écrit `ldap` ou `ldap:<id>` (la forme des codes d'enrôlement, ADR-0076), et non `ldap:<annuaire>:<nom>`.
  - §2 : un code d'enrôlement faux compte aussi, parce qu'il passe par le même refus (`fail`). Un annuaire qui ne répond pas ne compte pas.
  - §3 : au seuil, le verrou remet le compte à zéro. À sa fin, l'identifiant a de nouveau `LOGIN_LOCKOUT_THRESHOLD` essais : la tentative qui atteint le seuil répond `401`, et la suivante `429`. Les fenêtres admises vont de 1 min à 24 h.
  - §5 : la passkey (ADR-0176) passe le verrou depuis sa mise en œuvre (7 décembre 2026) : `POST /auth/passkey/verify` ne prend aucun identifiant, et un test (`TestPasskey_PassesTheLockOfItsIdentifier`) connecte par passkey un compte dont l'identifiant est verrouillé. L'appareil de confiance (ADR-0178) passe le verrou depuis le 10 décembre 2026 (`lockout_trusted.go`), voir ci-dessous.
  - §6 : un identifiant sans compte est nommé dans l'événement comme dans `auth.login_refused` (ADR-0064), c'est-à-dire en clair et borné. Le verrou tient même si l'audit ne répond pas.
  - §7 : le drapeau est `-username` pour un identifiant local, `-directory` pour un identifiant d'annuaire.
- **§5, l'appareil de confiance** (10 décembre 2026) :
  - pendant un verrou, une connexion qui porte un cookie d'appareil de confiance cherche d'abord à qui il appartient, par l'empreinte du jeton (`TrustedDeviceOwner`, colonne déjà unique, sans migration) ; le mot de passe n'est vérifié, et l'annuaire interrogé, que si c'est un appareil vivant du compte que l'identifiant nomme (un compte local de ce nom, ou un compte de cet annuaire) et que ce compte n'a pas de rôle strict ;
  - tout autre cas — pas de cookie, un cookie inventé, révoqué, expiré ou d'un autre compte, un rôle strict, un mauvais mot de passe, un annuaire qui refuse ou qui donne maintenant un rôle strict — reçoit la réponse du verrou, la même (`429`, même `Retry-After`) : le verrou ne dit toujours rien du mot de passe, et un cookie inventé ne fait pas interroger l'annuaire ;
  - le jeton est émis avec `second_factor: trusted_device` et `identifier_locked: true` à l'audit.
  - **Choix renversables** : une connexion passée par le verrou **ne remet pas** le compte des échecs à zéro (contrairement au §3 pour une connexion ordinaire) : qui échoue exprès reste bloqué pendant que le titulaire entre ; un mauvais mot de passe derrière un appareil vivant du compte compte un échec et est écrit à l'audit (`auth.login_refused`), signe possible d'un cookie volé ; pour un compte d'annuaire, l'annuaire est interrogé dès que le cookie est celui d'un compte de cet annuaire, et la liaison au compte nommé par l'annuaire se vérifie à l'usage de l'appareil.
  - **Preuves** : `lockout_trusted_test.go` (cinq tests, dont trois rouges sur le code d'avant), `trusted_device_owner_test.go` (mémoire et PostgreSQL réel), et dans `test/integration` le sous-test « a locked identifier is passed by the right password with the account's own device only » à travers la Gateway. Huit contre-épreuves, huit tuées ; une neuvième a montré qu'un contrôle (« l'annuaire nomme le titulaire du cookie ») doublait exactement la liaison au compte : il a été retiré.
- **Preuves** :
  - tests de l'application ;
  - dépôts en mémoire et en PostgreSQL réel, dont deux réplicas au seuil qui ne posent qu'un verrou ;
  - interfaces HTTP et CLI ;
  - `test/integration` `TestLoginLockout` sur processus réels, à travers la Gateway, avec le refus de démarrer hors bornes.

  Onze contre-épreuves sont attrapées :
  - le verrou non contrôlé au login, ni au second facteur, ni avant l'annuaire ;
  - l'identifiant non normalisé ;
  - un identifiant sans compte non compté ;
  - un second facteur faux non compté ;
  - une réussite qui ne remet pas à zéro ;
  - une base muette qui laisse passer ;
  - une levée sans audit ;
  - un verrou en cours relancé en PostgreSQL ;
  - une fenêtre jamais close en mémoire.
