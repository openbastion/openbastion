# ADR-0200 — L'enrôlement WebAuthn se fait en quatre étapes, avec le contrat existant

**Statut** `Accepté` · 14 décembre 2026 · go du propriétaire donné pour la mise en œuvre par incréments. La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)).

**Contexte** — `EnrollWizard` de `@openbastion/auth-ui` enchaîne l'enrôlement en deux étapes (ADR-0165, proposé). Le serveur accepte un nom facultatif `deviceName` (ADR-0175) et son défi dure 5 minutes, du code d'enrôlement à la confirmation. Écran [08](../ui/proposition-ui-ux/ecrans/08-authentification-webauthn.md).

**Décision**

1. Quatre étapes : Préparer (prise en charge, code d'administrateur), Enregistrer (`navigator.credentials.create` avec les options du serveur), Nommer (facultatif), Confirmer (clé listée, clé de secours proposée).
2. Chaque étape a ses erreurs et un retour possible. Un défi expiré fait recommencer ; rien n'est annoncé comme enregistré avant la réponse de `enroll/confirm`.
3. La clé de secours garde la règle d'ADR-0066 : clé actuelle **et** code d'administrateur. La révocation reste à l'administrateur.
4. Aucun contrat serveur nouveau.
5. Refusé : choix de `attestation`, `userVerification` ou `residentKey` par l'utilisateur, défi affiché, simulateur de réponse.

**Conséquences**

- (+) Rien n'est mesuré : non mis en œuvre.
- (−) La saisie du nom consomme le délai de 5 minutes. Si la confirmation échoue après la cérémonie, l'authentificateur peut garder une clé que le serveur ne connaît pas. Tester une clé et limiter sa portée restent hors de ce travail.

**Alternatives envisagées**

- **Garder deux étapes** : les échecs de la cérémonie et du nommage restent mêlés.
- **Nommer après l'enregistrement** par `PATCH /auth/me/devices/{id}` : deux appels, et pas de session pendant l'enrôlement à la connexion.


## Précisions contractuelles — expiration du défi

Le défi serveur de cinq minutes reste l'unique autorité temporelle ; l'interface ne prolonge jamais sa validité et ne doit pas annoncer un enrôlement réussi avant la réponse positive de `enroll/confirm`. Le nom de l'appareil étant facultatif, l'utilisateur doit pouvoir le laisser vide pour terminer la cérémonie dans le délai. Si le contrat expose une échéance serveur, l'interface peut afficher un compte à rebours informatif sans en faire une preuve de validité ; sinon elle ne doit pas calculer une échéance à partir d'une horloge locale. À expiration, le parcours recommence avec un nouveau défi. Un échec après `navigator.credentials.create` doit être présenté comme un état potentiellement incomplet : la clé locale peut exister sans être enregistrée côté serveur et ne doit pas être présentée comme utilisable par OpenBastion.


## 14 décembre 2026 — incrément 1 : assistant WebAuthn partagé

- `EnrollWizard` de `@openbastion/auth-ui` présente quatre étapes pour la première clé WebAuthn : Préparer, Enregistrer, Nommer et Confirmer. Les applications Admin UI et User Portal fournissent les libellés français et anglais.
- La préparation vérifie le support WebAuthn, l'origine sécurisée et `navigator.credentials.create`. Le choix TOTP reste disponible lorsque le défi l'offre ; son parcours en deux étapes n'est pas modifié.
- `POST /auth/mfa/enroll` n'est appelé qu'au début de l'étape Enregistrer. Le navigateur reçoit exclusivement les options WebAuthn de cette réponse. Si l'utilisateur annule la boîte de dialogue du navigateur, les options restent en mémoire et l'action Réessayer réutilise le même défi, sans renvoyer le code d'enrôlement.
- Le nom reste facultatif et n'est transmis qu'à `POST /auth/mfa/webauthn/enroll/confirm`. Une réponse positive et un jeton valide sont nécessaires avant d'afficher l'état enregistré. Le jeton reste en mémoire et n'est remis à l'application qu'après l'action Continuer ; un refus serveur ne montre jamais la clé comme enregistrée.
- Après confirmation, l'écran présente la clé et recommande d'ajouter une clé de secours depuis le profil. Le flux d'ajout de secours conserve la règle ADR-0066 (clé existante et code administrateur). Aucun endpoint, contrat OpenAPI, schéma ou migration n'est ajouté.
- Si le défi expire ou si la confirmation ne peut aboutir, l'utilisateur peut recommencer avec un nouveau code. La clé éventuellement créée localement par l'authentificateur n'est jamais présentée comme utilisable par OpenBastion sans confirmation serveur.

Validation locale : typecheck Admin UI et User Portal réussis ; suite complète Admin UI — 60 fichiers, 503 tests — et User Portal — 14 fichiers, 280 tests — réussies ; builds de production des deux applications réussis. Les builds signalent seulement les avertissements de taille de chunk (> 500 kB), sans échec.
