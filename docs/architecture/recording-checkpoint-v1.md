# Contrat interne — Recording checkpoint v1

**Statut :** contrat d'implémentation accepté par ADR-0218  
**Transport :** HTTPS interne avec mTLS obligatoire  
**Émetteur attendu :** certificat du Command Recorder

## Requête

`POST /audit/v1/recording-checkpoints`

```json
{
  "version": 1,
  "operation_id": "UUIDv4",
  "session_id": "bounded-session-id",
  "last_sequence": 42,
  "head_mac": "64 lowercase hexadecimal characters"
}
```

Le corps est limité à 2 KiB. Les champs supplémentaires sont refusés. Aucun contenu de commande, ciphertext, secret ou identifiant d'utilisateur n'est accepté.

## Réponse acceptée

HTTP 200

```json
{
  "operation_id": "UUIDv4",
  "audit_event_id": "opaque-audit-event-id",
  "accepted": true
}
```

## Sémantique idempotente

- Première requête valide : insérer l'événement `recording.checkpoint` dans la chaîne d'audit et enregistrer l'association d'idempotence dans la même transaction.
- Même `operation_id`, même digest canonique : retourner le même `audit_event_id`, sans ajouter d'événement.
- Même `operation_id`, digest différent : HTTP 409, sans mutation.
- Validation invalide : HTTP 400, sans mutation.
- Audit Service ou stockage indisponible : HTTP 503, sans acquittement.
- Identité mTLS absente ou incorrecte : refus par la couche transport ; aucun émetteur fourni dans le JSON n'est accepté.

## Événement d'audit

- `action`: `recording.checkpoint`
- `resource_type`: `session`
- `resource_id`: identifiant de session
- `details`: `operation_id`, `last_sequence`, `head_mac`, `version`
- `emitter`: identité issue du certificat mTLS

Le digest d'idempotence couvre le payload canonique complet. Les détails d'audit sont bornés et ne contiennent aucun secret.

## Outbox Command Recorder

La ligne d'outbox est créée dans la même transaction que les entrées de commandes et la tête locale. États autorisés : `pending`, `confirmed`. Les transitions sont monotones. L'identifiant d'opération et le digest ne changent jamais après création. La confirmation enregistre l'identifiant de l'événement d'audit renvoyé.

Une répétition réseau est toujours une répétition du même payload. Un conflit d'identité ou de digest est une erreur d'intégrité et déclenche un refus fail-closed.

## Reprise

Le dispatcher relit les lignes `pending`, les envoie avec le même identifiant et marque `confirmed` après réponse idempotente. Il ne supprime pas les lignes confirmées immédiatement : elles restent disponibles pour l'observabilité et la réconciliation. Toute politique de rétention ultérieure doit préserver l'identifiant, le digest et l'identifiant d'événement d'audit.
