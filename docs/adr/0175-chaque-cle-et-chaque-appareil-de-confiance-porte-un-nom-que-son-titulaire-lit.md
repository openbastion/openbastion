# ADR-0175 — Chaque clé et chaque appareil de confiance porte un nom ; son titulaire liste ses moyens de connexion

**Statut** `Accepté` · 7 décembre 2026 · contrat serveur demandé par le propriétaire du projet le 7 décembre 2026 (« Accepté ADR-0168. Tu dois reprendre ces éléments avec contrat serveur : […] nom d'appareil […] »). Reprend le point 6 d'ADR-0168. Accepté sur son go du 7 décembre 2026 (« Ces ADR, acceptés »).

**Contexte**

- Une clé WebAuthn (ADR-0065, ADR-0066) est gardée par son identifiant, sa clé publique, son compteur, son AAGUID et ses dates. Elle n'a pas de nom. L'administrateur qui révoque une clé (`openbastion-cli mfa keys`) choisit entre des identifiants en base64 et des dates d'enrôlement.
- Le titulaire d'un compte ne voit rien de ses propres moyens de connexion : aucune route ne lui liste ses clés.
- ADR-0176 (passkey), ADR-0177 (codes de récupération) et ADR-0178 (appareil de confiance) ajoutent des moyens de connexion. Il faut un endroit où les voir, et un nom pour les distinguer.

**Décision**

1. **Un nom, facultatif, à l'enrôlement.** Les routes qui créent une clé reçoivent `deviceName` :
   - `/auth/mfa/webauthn/enroll/confirm` et `/auth/mfa/webauthn/keys/add` (ADR-0065, ADR-0066) ;
   - l'enrôlement d'une passkey (ADR-0176) ;
   - la confiance accordée à un appareil (ADR-0178).

   Absent, le nom reste vide ; l'interface affiche alors le type et la date d'ajout.
2. **Les bornes du nom**, vérifiées par le serveur (le client vérifie aussi, mais n'est pas cru) :
   - normalisé en NFC, espaces de tête et de fin retirés ;
   - de 1 à 64 caractères ;
   - aucun caractère de contrôle (catégories Unicode `Cc` et `Cf`), donc ni retour à la ligne, ni contrôle bidirectionnel ;
   - hors de ces bornes : `400`, rien n'est créé ni renommé.
3. **Le nom n'est pas une donnée d'authentification.** Il ne sert à aucune décision, n'entre dans aucune cérémonie WebAuthn (`user.name` reste l'identifiant du compte), et s'affiche comme du texte, jamais comme du HTML.
4. **Où il est gardé** : une colonne `name text not null default ''` sur `mfa_webauthn_credentials` (migration `012_device_names.sql`, idempotente), et sur la table des appareils de confiance d'ADR-0178.
5. **Le titulaire liste ses moyens** : `GET /auth/me/devices` (jeton du porteur, budget de requêtes de l'utilisateur) rend :
   - pour chaque clé, passkey ou appareil de confiance : `id` (opaque), `kind` (`security-key`, `passkey`, `trusted-device`), `name`, `createdAt`, `lastUsedAt`, et `expiresAt` pour un appareil de confiance ;
   - pour les codes de récupération (ADR-0177) : leur nombre restant et la date de leur création, jamais un code.

   L'identifiant du compte vient du jeton vérifié par la Gateway, jamais de la requête.
6. **Le titulaire renomme** : `PATCH /auth/me/devices/{id}` `{name}` → `204`. Un `id` qui n'est pas à lui donne `404`, comme un `id` inconnu. Le renommage est écrit à l'audit avant d'être appliqué (`auth.device_renamed`, l'ancien et le nouveau nom ; ADR-0064) : sans audit, pas de renommage.
7. **La révocation ne change pas** : une clé ou une passkey se révoque par l'administrateur seul (décision du propriétaire, ADR-0066). Un appareil de confiance se révoque aussi par son titulaire (ADR-0178), puisqu'il ne fait que retirer un raccourci.
8. **La liste de l'administrateur** (`GET /auth/v1/mfa/keys`, `openbastion-cli mfa keys`) montre aussi le nom.

**Conséquences**

- (+) Un nom lisible pour choisir la clé à révoquer, et une vue des moyens de connexion pour leur titulaire.
- (+) Rien ne change pour l'authentification : le nom n'est lu par aucune décision.
- (−) Le nom est du texte libre écrit par l'utilisateur : il entre dans l'audit, borné à 64 caractères. Un utilisateur peut y mettre ce qu'il veut, y compris un nom trompeur (« clé de l'administrateur »). L'interface affiche toujours le type et les dates à côté.
- (−) Les clés enrôlées avant cet ADR n'ont pas de nom : leur titulaire peut les renommer.

**Alternatives envisagées**

- **Nommer d'après l'AAGUID** (le modèle de l'authentificateur) : écarté. L'attestation est `none` (ADR-0065) : l'AAGUID est souvent nul et jamais garanti.
- **Nommer d'après le navigateur** (`User-Agent`) : écarté ; c'est une donnée du client, falsifiable, et elle ne dit rien de la clé.
- **Laisser le titulaire révoquer ses clés** : écarté ; cela change une décision du propriétaire (ADR-0066), et un jeton volé suffirait à retirer la clé légitime.

**Mise en œuvre** (7 décembre 2026)

- **Serveur** : migration `012_device_names.sql` ; `NormalizeDeviceName`, `MyDevices` et `RenameDevice` (`internal/application/devices.go`) ; routes internes `GET /auth/v1/internal/users/{user_id}/devices` et `PATCH …/devices/{device_id}`, réservées à l'identité mTLS de la Gateway (`callers.go`). Le nom est donné à `POST /auth/mfa/webauthn/enroll/confirm` (`deviceName`), pour la première clé comme pour une clé de secours : c'est là que la clé existe. Un nom hors bornes y est refusé **avant** toute écriture : le défi et le code d'enrôlement restent utilisables.
- **Gateway** : `GET /auth/me/devices` et `PATCH /auth/me/devices/{id}` (`http_me_devices.go`). Le compte est le `sub` du jeton ; la réponse interne est lue strictement (champs exacts, la liste d'un autre compte, un type inconnu, un nom trop long, un identifiant hors forme, deux fois le même : `503`) ; un compte désactivé ou supprimé : `401`. Le corps du renommage est reconstruit (`{name}` seul).
- **Interfaces** : `@openbastion/auth-ui` propose un champ « Nom de la clé (facultatif) » à l'étape de la clé (Admin UI et portail) ; le portail liste les clés dans `Profil` et les renomme. L'Admin UI n'a pas de page personnelle : elle n'a que le nom à l'enrôlement. `openbastion-cli mfa keys` montre le nom, cité (`%q`).
- **Écarts avec le texte ci-dessus** :
  - §2 : sont refusés aussi les séparateurs de ligne et de paragraphe (`Zl`, `Zp`), qui coupent une ligne comme un retour à la ligne. Un retour à la ligne **en fin** de nom est un espace de fin : il est retiré, pas refusé.
  - §5 : le budget de requêtes de la Gateway est celui de l'**adresse** (`requireAuth`), pas de l'utilisateur ; un budget par utilisateur n'existe pour aucune route `/auth/me/*`.
  - §5 : seules les clés de sécurité (`security-key`) existaient ; `recoveryCodes` est venu avec ADR-0177, `passkey` avec ADR-0176 (et les drapeaux `backupEligible`, `backedUp` de chaque clé WebAuthn) ; `trusted-device` viendra avec ADR-0178.
- **Preuves** : tests unitaires (application, interfaces, dépôt mémoire et PostgreSQL), Gateway (lecture stricte, autre compte, compte inactif, correspondance des statuts, relais de `deviceName`), Vitest (assistant, portail, lecture stricte, nom affiché comme texte), et `test/integration` sur processus réels (nom à l'enrôlement, liste et renommage par la Gateway, liste de l'administrateur). Contre-épreuves : sans contrôle du `user_id` à la Gateway, sans refus d'un audit indisponible, avec une connexion qui efface le nom, avec une lecture non stricte au portail, avec `deviceName` envoyé vide — chacune fait échouer un test.
