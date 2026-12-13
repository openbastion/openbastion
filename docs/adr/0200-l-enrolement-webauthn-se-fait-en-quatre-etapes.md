# ADR-0200 — L'enrôlement WebAuthn se fait en quatre étapes, avec le contrat existant

**Statut** `Proposé` · 11 décembre 2026 · en attente du go du propriétaire. La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)) ; cet ADR n'autorise pas à lui seul la mise en œuvre.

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
