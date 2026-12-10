# ADR-0178 — « Faire confiance à cet appareil » dispense du second facteur, sur cet appareil, pour une durée bornée, jamais pour un rôle strict

**Statut** `Accepté` · 7 décembre 2026 · contrat serveur demandé par le propriétaire du projet le 7 décembre 2026 (« Tu dois reprendre ces éléments avec contrat serveur : […] « faire confiance à cet appareil » […] »). Reprend le point 6 d'ADR-0168. Accepté sur son go du 7 décembre 2026 (« Ces ADR, acceptés »).

**Contexte**

- Un compte dont le rôle exige le second facteur (ADR-0062) le donne à chaque connexion, même depuis le même poste, plusieurs fois par jour.
- Dispenser un appareil du second facteur, c'est remplacer ce facteur par un jeton gardé sur l'appareil. Qui copie le jeton et vole le mot de passe passe le second facteur. Le jeton doit donc être inaccessible au JavaScript de la page, lié au compte, borné dans le temps et révocable.
- Le jeton de session d'OpenBastion est un JWT signé, sans état côté serveur ; l'Admin UI et le portail le gardent en mémoire. Ils sont servis par la Gateway sur la même origine que l'API.

**Décision**

1. **Désactivé par défaut** : `MFA_TRUST_DEVICE_DAYS` vaut `0` (désactivé). De `1` à `30` : la durée de la confiance, en jours. Au-delà : refus de démarrer.
2. **L'accorder**, à la fin d'un second facteur réussi par TOTP ou par une clé (ADR-0062, ADR-0065), jamais par un code de récupération (ADR-0177) :
   - la requête qui termine le défi porte `trustDevice: true` et, facultatif, `deviceName` (ADR-0175) ;
   - le service tire un jeton de 256 bits et garde son SHA-256, le compte, le nom, la date de création, celle d'expiration et celle de dernier usage (table `trusted_devices`, migration `014_trusted_devices.sql`, idempotente) ;
   - la confiance est écrite à l'audit avant que le jeton soit rendu (`auth.device_trusted`) : sans audit, pas de confiance ;
   - au plus 10 appareils par compte : un onzième remplace le plus ancien.
3. **Le jeton ne passe jamais par le JavaScript** : le service le rend à la Gateway, qui le pose en cookie `ob_trusted_device` (`HttpOnly`, `SameSite=Strict`, `Path=/auth`, `Max-Age` de la durée, et `Secure` dès que la Gateway sert en HTTPS, comme le cookie d'écran). Le corps de la réponse ne le contient pas.
4. **S'en servir** : à une connexion par mot de passe (`/auth/login`, `/auth/ldap/login`), la Gateway transmet la valeur du cookie au service. Il dispense du second facteur si, et seulement si :
   - le mot de passe est bon ;
   - le jeton est connu, de ce compte, et non expiré (expiration fixe, jamais prolongée par l'usage) ;
   - aucun rôle du compte n'est strict (`MFA_PHISHING_RESISTANT_ROLES`).

   Sinon, la connexion demande le second facteur, comme sans cookie, sans dire pourquoi. Une connexion ainsi dispensée est écrite à l'audit avant l'émission du jeton (`auth.login`, avec `second_factor: trusted_device` et l'appareil). La date de dernier usage est mise à jour.
5. **La retirer** :
   - le titulaire : `DELETE /auth/me/devices/{id}` (jeton du porteur) ; un `id` qui n'est pas à lui donne `404` ;
   - l'administrateur : `openbastion-cli mfa reset` (ADR-0062 §5) efface aussi les appareils de confiance du compte ;
   - un compte qui reçoit un rôle strict : sa confiance n'est plus lue (point 4), et elle est effacée à sa prochaine connexion.
6. **Jamais pour un rôle strict, ni pour un compte OIDC** : le fournisseur OIDC décide de son propre second facteur (ADR-0035).
7. **Rien n'est écrit dans un journal** : ni jeton, ni empreinte.

**Conséquences**

- (+) Une connexion par mot de passe seulement, sur un poste déjà prouvé, pendant au plus 30 jours, que l'audit nomme.
- (+) Le jeton échappe au script de la page (`HttpOnly`) et ne part que vers `/auth` de la même origine (`SameSite=Strict`, `Path=/auth`).
- (−) **Le second facteur n'est plus exigé à chaque connexion** sur cet appareil : qui vole le mot de passe et le cookie (un logiciel malveillant sur le poste, une copie du profil du navigateur) passe. C'est pourquoi la fonction est désactivée par défaut, bornée à 30 jours et refusée aux rôles stricts.
- (−) En développement, servi en HTTP, le cookie n'est pas `Secure`.
- (−) L'appareil est le profil de navigateur qui a reçu le cookie, pas la machine : effacer les cookies retire la confiance ; un autre navigateur du même poste ne l'a pas.

**Alternatives envisagées**

- **Rendre le jeton dans le corps** et le garder en `localStorage` : écarté ; tout script de la page le lirait.
- **Une empreinte du navigateur** (`User-Agent`, résolution, polices) : écarté ; falsifiable, instable, et c'est du pistage.
- **Une confiance qui se prolonge à chaque usage** : écarté ; un appareil utilisé chaque jour resterait dispensé indéfiniment.
- **Lier la confiance à l'adresse IP** : écarté ; les adresses changent (réseau mobile, VPN), et l'adresse vue dépend des relais de confiance (ADR-0014).


## Trace d'implémentation

- La migration livrée est `016_trusted_devices.sql`, et non `014_trusted_devices.sql` : les migrations `014_recovery_codes.sql` et `015_passkeys.sql` occupent déjà ces numéros sur `main`. Aucun historique de migration existant n'est renommé ni réécrit.
- Le jeton est généré dans Authentication, le hash seul est stocké, et la Gateway est l'unique composant qui transforme l'en-tête interne mTLS en cookie navigateur. Le cookie n'est jamais renvoyé dans un corps JSON.
- Les connexions locales et LDAP vérifient le mot de passe avant de consulter la confiance. Le compte strict efface ses appareils à sa prochaine connexion ; OIDC ne passe pas par cette voie.
- L'API du portail expose le listing et la révocation par identifiant opaque. L'interface de connexion ne propose la confiance que sur un défi de vérification MFA, jamais pendant l'enrôlement ou pour un rôle strict.
- Vérifications locales ciblées : tests Go Authentication et Gateway, y compris stockage mémoire/PostgreSQL, expiration, limite de dix, liaison au compte, révocation audit-first et attributs du cookie. Les tests UI et les gates CI restent à valider avant de déclarer l'ADR terminé.
- **Complément du 9 décembre 2026** (tests seulement, aucun changement de comportement) :
  - routes HTTP de l'Authentication Service (`trusted_devices_http_test.go`) : le cookie n'est que dans les en-têtes internes, jamais dans le JSON ; il ne dispense que le second facteur de son compte, jamais le mot de passe ; un cookie altéré ne vaut rien ; seul le titulaire révoque, et un identifiant étranger répond comme un inconnu (`404`) ; désactivée, une demande de confiance est un `404` sans jeton ;
  - processus réels à travers la Gateway (`test/integration/trusted_device_flow_test.go`) : refus de démarrer hors bornes (31, −1, texte, sans second facteur), attributs du cookie (`HttpOnly`, `SameSite=Strict`, `Path=/auth`, `Max-Age` de la durée réglée), connexion par le seul mot de passe sur ce navigateur, refus pour un autre compte, révocation par la Gateway et audit `auth.device_trusted`/`auth.device_revoked` ; le cookie n'est dans aucun journal ;
  - contre-épreuves : la confiance d'un compte servant à tous, le cookie dans le JSON, le cookie sans `HttpOnly` — trois mutations, trois tuées.
- **Écart avec ADR-0181 §5**, mesuré le 9 décembre 2026 : un identifiant verrouillé est refusé avant tout, même avec le bon mot de passe et un appareil de confiance de ce compte (`LoginWithTrustedDevice` contrôle le verrou en premier). Le comportement est plus strict que l'ADR, pas plus faible ; le chemin que l'ADR-0181 réserve au titulaire légitime n'existe pas encore.
