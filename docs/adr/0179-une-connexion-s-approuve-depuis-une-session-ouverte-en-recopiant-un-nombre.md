# ADR-0179 — Une connexion s'approuve depuis une session déjà ouverte du même compte, en recopiant le nombre affiché ; la notification reste dans l'application

**Statut** `Accepté` · 7 décembre 2026 · contrat serveur demandé par le propriétaire du projet le 7 décembre 2026 (« Tu dois reprendre ces éléments avec contrat serveur : […] notification push […] »). Reprend le point 6 d'ADR-0168. Accepté sur son go du 7 décembre 2026 (« Ces ADR, acceptés »).

**Contexte**

- Une « notification push » de second facteur demande au titulaire, sur un appareil où il est déjà connecté, d'approuver la connexion en cours ailleurs.
- Ses deux faiblesses connues :
  - **la fatigue** : l'attaquant qui a le mot de passe envoie des demandes jusqu'à ce que le titulaire en accepte une par lassitude ou par erreur ;
  - **le relais** : un faux site qui relaie le mot de passe déclenche une vraie demande, que le titulaire approuve en croyant se connecter lui-même.

  La recopie d'un nombre (*number matching*) arrête la première et une partie de la seconde. Elle ne résiste pas à l'hameçonnage comme WebAuthn.
- OpenBastion n'a pas d'application mobile. Une notification du système (Web Push) passe par les serveurs de push des éditeurs de navigateurs : un service externe nouveau, et une bibliothèque ou une implémentation de RFC 8291. C'est au propriétaire de le décider (AGENTS.md, « Quand demander »).
- Le User Portal et l'Admin UI sont déjà ouverts, toute la journée, chez la plupart des titulaires.

**Décision**

1. **Désactivé par défaut** : `MFA_PUSH_APPROVAL=on` l'active ; il exige le second facteur (`MFA_REQUIRED_ROLES`).
2. **Le facteur `push`** est annoncé dans le défi d'une connexion (ADR-0062 §2) quand aucun rôle du compte n'est strict. Il ne sert jamais à l'enrôlement.
3. **Demander** : `POST /auth/mfa/push/start` `{challenge}` → `{number, expiresIn}`. `number` est un nombre de deux chiffres tiré au hasard, affiché sur l'écran de connexion. La demande vaut 2 minutes. Au plus 3 demandes par défi, et une seule demande en attente par compte : une nouvelle remplace l'ancienne. Écrite à l'audit (`auth.push_requested`), avec l'adresse vue par la Gateway.
4. **Attendre** : `POST /auth/mfa/push/poll` `{challenge}` → `202 {status: "pending"}` tant que rien n'est décidé ; `200`, le jeton, après une approbation ; `401` après un refus, une expiration ou un défi épuisé. Le budget de connexion de l'adresse s'applique à `start`, pas à chaque `poll`, qui a son propre plafond (une interrogation par seconde et par défi).
5. **Approuver**, depuis une session du même compte :
   - `GET /auth/me/login-approvals` (jeton du porteur) rend la demande en attente : son identifiant, sa date, son expiration, l'application (`admin` ou `user`) et l'adresse d'où elle vient. Jamais le nombre ;
   - `POST /auth/me/login-approvals/{id}` `{decision: "approve" | "deny", number}` → `204`.

   Le compte vient du jeton vérifié, jamais de la requête. Une approbation exige le bon nombre. Un nombre faux vaut un refus, et la demande est close. Chaque décision est écrite à l'audit avant d'agir (`auth.push_approved`, `auth.push_denied`) : sans audit, pas de décision.
6. **La notification reste dans l'application** : le portail et l'Admin UI interrogent `GET /auth/me/login-approvals` toutes les 10 secondes tant qu'ils sont ouverts, et affichent la demande. Pas de notification du système, pas de service externe. Une notification Web Push demandera un ADR à part et la décision du propriétaire.
7. **L'audit d'abord à la connexion** : `auth.login` avec `second_factor: push` et le compte qui a approuvé, avant l'émission du jeton (ADR-0064).
8. **Jamais pour un rôle strict**, qui ne connaît que WebAuthn (ADR-0065).
9. **Rien n'est écrit dans un journal** : ni défi, ni nombre.

**Conséquences**

- (+) Un second facteur sans code à recopier, sans appareil de plus, ni service externe.
- (+) La fatigue est bornée : 3 demandes par défi, une en attente par compte, et un nombre à recopier. Un refus est écrit à l'audit, donc visible.
- (−) **Elle ne résiste pas à l'hameçonnage** : un faux site qui relaie le mot de passe peut afficher le vrai nombre à sa victime, qui le recopie. C'est pourquoi elle est désactivée par défaut et refusée aux rôles stricts.
- (−) Il faut une session déjà ouverte : la première connexion de la journée ne peut pas s'approuver ainsi.
- (−) Une session ouverte avec un jeton volé peut approuver une connexion de l'attaquant ; mais ce jeton donne déjà l'accès que la connexion donnerait.
- (−) L'interrogation toutes les 10 secondes coûte une requête par onglet ouvert : elle passe dans le budget de requêtes de l'utilisateur.

**Alternatives envisagées**

- **Web Push (VAPID, RFC 8291)** vers le navigateur : écarté pour cet ADR ; c'est un service externe nouveau et une bibliothèque, à décider par le propriétaire.
- **Un fournisseur de push tiers** (Duo, Okta Verify, une application mobile) : écarté ; un service externe et ses identifiants à protéger.
- **Approuver d'un clic, sans nombre** : écarté ; c'est la forme que la fatigue fait céder.
- **Afficher trois nombres et en faire choisir un** : écarté ; une chance sur trois de deviner, contre une sur cent.

**Mise en œuvre** (9 décembre 2026, PR openbastion/openbastion#442 ; tests complétés le même jour)

- **Serveur** : `internal/application/login_approval.go` ; dépôt en mémoire et PostgreSQL (`017_login_approvals.sql`), dont la prise atomique de la demande approuvée ; routes `/auth/v1/mfa/push/start` et `/poll`, et les deux routes internes réservées à la Gateway.
- **Gateway** : `/auth/mfa/push/start` (dans le budget de connexion) et `/poll` (hors budget, `Retry-After` du serveur relayé) ; `/auth/me/login-approvals` et `/auth/me/login-approvals/{id}` pour le compte du jeton vérifié.
- **Interface** : `LoginApprovalInbox` dans `@openbastion/auth-ui`, utilisé par l'Admin UI et le portail.
- **Écarts avec le texte ci-dessus** :
  - §3 et §5 : l'application est tirée par la Gateway du `Referer` de son propre hôte (`/portal/…` → `user`, sinon `admin`) ; sans `Referer` de ce même hôte, elle vaut `unknown`. Le client ne la nomme pas, ni son adresse : un champ de plus est un `400`.
  - §6 : désactivée, la liste répond `503` par la Gateway (l'Authentication Service répond `404`, que la Gateway ne relaie pas) ; l'interface l'ignore, mais l'interroge quand même toutes les 10 secondes.
  - Correctif du 9 décembre 2026 : la Gateway relayait la réponse interne telle quelle après n'en avoir vérifié que la première valeur JSON ; une seconde valeur (par exemple `{"number":"42"}`) aurait atteint la session qui approuve. Elle répond maintenant `503` à toute donnée qui suit.
- **Preuves** :
  - service : `login_approval_test.go` (nombre, refus, plafonds) et `login_approval_race_test.go` : deux interrogations qui se chevauchent sur une approbation ne donnent qu'un jeton ;
  - routes HTTP de l'Authentication Service (`login_approvals_http_test.go`) et de la Gateway (`login_approvals_test.go`) ;
  - processus réels (`test/integration/login_approval_flow_test.go`) : refus de démarrer hors bornes, nombre faux → `401`, autre compte → ni vue ni décision, une approbation → un jeton une fois, rythme d'une interrogation par seconde, audit `auth.push_requested`, `auth.push_denied`, `auth.push_approved`, aucun défi dans un journal ; désactivée, le défi n'annonce pas `push` ;
  - contre-épreuves : huit mutations, huit tuées (seconde valeur relayée, `Referer` d'un autre hôte, champs du client admis au départ et dans la liste, `/` dans l'identifiant de décision, départ hors budget, nombre faux accepté, approbation prise sans contrôle). Cette dernière n'est tuée que par le test de chevauchement : la suppression du défi la masque dans tout test séquentiel.
