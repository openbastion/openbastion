# Contrat interne — Recording checkpoint v1

**Statut :** contrat d'implémentation accepté par ADR-0218  
**Transport :** HTTPS interne avec mTLS obligatoire  
**Émetteurs :** certificats `command-recorder` et `video-recorder` uniquement

Les deux Recorders utilisent `GET /readyz` (mTLS) pour vérifier la disponibilité de la persistance Audit avant de se déclarer prêts. `/healthz` reste une sonde de vivacité et ne garantit pas la capacité à écrire.

## Écriture d'un checkpoint

`POST /audit/v1/recording-checkpoints`

```json
{
  "version": 1,
  "recording_kind": "command",
  "operation_id": "xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx",
  "session_id": "bounded-session-id",
  "last_sequence": 42,
  "head_mac": "64 lowercase hexadecimal characters"
}
```

`recording_kind` vaut `command` ou `video` et sépare les deux manifestes d'une même session. Le champ `head_mac` transporte le HMAC-SHA-256 de la chaîne de commandes ou, pour `video`, le digest SHA-256 du manifeste vidéo. Le corps est limité à 2 KiB. Les champs supplémentaires sont refusés. Aucun contenu de commande, ciphertext, secret ou identifiant d'utilisateur n'est accepté.

Réponse HTTP 200 :

```json
{ "event_id": "opaque-audit-event-id" }
```

## Sémantique idempotente

- Première requête valide : insérer l'événement `recording.checkpoint` dans la chaîne d'audit et enregistrer l'association d'idempotence dans la même transaction.
- Même `operation_id`, même digest canonique : retourner le même `event_id`, sans ajouter d'événement.
- Même `operation_id`, digest différent : HTTP 409, sans mutation.
- Validation invalide : HTTP 400, sans mutation.
- Audit Service ou stockage indisponible : HTTP 503, sans acquittement.
- La chaîne d'audit ne se vérifie plus, ou n'a pas pu être vérifiée depuis trop longtemps (ADR-0248) : HTTP 503, sans acquittement. L'enregistrement s'arrête et une alerte part.
- Identité mTLS absente ou incorrecte : refus par la couche transport ; aucun émetteur fourni dans le JSON n'est accepté.

Le digest SHA-256 couvre la version, le type d'enregistrement, l'identifiant d'opération, la session, la séquence terminale et la tête, chacun encadré par sa longueur. L'association `operation_id → payload_digest, audit_event_id` est persistée atomiquement avec l'événement signé. Lors d'un retry, l'association n'est pas considérée comme une racine de confiance : l'Audit Service retrouve et vérifie l'événement signé correspondant avant de retourner son identifiant.

## Événement d'audit

- `action`: `recording.checkpoint`
- `resource_type`: `session`
- `resource_id`: identifiant de session
- `details`: `checkpoint_version`, `recording_kind`, `operation_id`, `last_sequence`, `head_mac`, `payload_digest`
- `emitter`: identité issue du certificat mTLS

Les détails sont bornés et ne contiennent aucun secret ni contenu enregistré.

## Outbox Command Recorder

La ligne `recording_checkpoint_outbox` est créée dans la même transaction que les entrées de commandes et la tête locale. États autorisés : `pending`, `delivered`. Les transitions sont monotones. L'identifiant d'opération et les champs de preuve ne changent jamais après création. La confirmation enregistre l'identifiant de l'événement d'audit renvoyé.

Le dispatcher relit les lignes `pending`, les envoie avec le même identifiant et marque `delivered` après réponse idempotente. Il conserve les lignes confirmées pour l'observabilité et la réconciliation. Les échecs restent durables et utilisent un backoff borné.

`Record` ne renvoie le succès au proxy qu'après confirmation de toutes les preuves du lot. Une erreur ou une expiration laisse l'outbox en attente et ne produit aucun acquittement final.

Un lot qui porte un `request_id` s'écrit une seule fois par session (ADR-0245) : la ligne garde l'identifiant et une empreinte du lot (`request_id`, `request_digest`), sous un index unique `(session_id, request_id)`. Un renvoi retrouve cette ligne et redemande la confirmation de la même opération. L'empreinte est un HMAC sous une clé dérivée de celle de la session : lue seule, elle ne dit rien de la commande. Les deux colonnes restent vides pour les lignes antérieures et les lots sans identifiant.

## Vérification avant replay

`POST /audit/v1/recording-checkpoints/verify` est réservé aux certificats mTLS du Command Recorder et du Video Recorder. Il reçoit `recording_kind`, `session_id`, `last_sequence` et `head_mac`. L'Audit Service vérifie d'abord ce qui suit le dernier événement vérifié de sa chaîne (ADR-0248 ; la chaîne entière et les archives le sont au démarrage, puis toutes les 5 minutes), puis compare la tête locale à la tête externe de séquence maximale, gardée en mémoire, pour cette session et ce type d'enregistrement.

- HTTP 200 : tête exacte confirmée.
- HTTP 409 : checkpoint absent ou écart de séquence/tête ; replay refusé.
- HTTP 503 : chaîne d'audit ou archive impossible à vérifier, ou pas encore lue en entier depuis le démarrage ; replay refusé.

Le Command Recorder vérifie l'intégralité de la chaîne locale avant pagination, puis ce checkpoint externe avant de servir la page. Le Video Recorder vérifie le manifeste complet et son checkpoint avant de servir les segments. L'événement doit provenir du certificat du Recorder correspondant au `recording_kind` ; un événement générique `recording.checkpoint` émis par un autre service n'est jamais considéré comme une preuve.

## Manifeste vidéo

Le Video Recorder ajoute chaque segment à `video_recording_manifest` dans la même transaction que les métadonnées du segment, la tête du manifeste et `video_recording_checkpoint_outbox`. Le digest SHA-256 est chaîné, domain-separated et couvre la session, l'ordre du manifeste, la plage de séquences, la clé objet, le SHA-256 du ciphertext et le digest précédent. Le checkpoint externe `recording_kind=video` est confirmé avant l'acquittement du segment. Le dispatcher reprend les checkpoints après redémarrage.

## Historique non ancré

Les enregistrements de commandes et vidéo préexistants sans preuve cryptographique sont classés `legacy-unanchored` par migration. Aucun numéro de séquence ni MAC/digest n'est inventé. Ces enregistrements ne sont ni replayables ni appendables via les chemins vérifiés.
