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
