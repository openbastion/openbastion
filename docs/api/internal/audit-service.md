# Contrats HTTP internes — Audit Service

Toutes les routes de ce document sont internes, sous mTLS, et ne font pas partie de l'API publique Gateway. La façade publique définie par ADR-0113 est décrite plus bas.

## `GET /audit/v1/secret-injections` (ADR-0112)

- **Appelants mTLS autorisés :** `admin-cli` (CLI) et `api-gateway` (façade publique ADR-0113). Aucun autre service n’est autorisé.
- **Query :** `limit` facultatif, entier de 1 à 500 (défaut : 100) ; `before` facultatif, identifiant `injection_id` de la dernière entrée de la page précédente.
- **Réponse :** `200 application/json`, `Cache-Control: no-store`.
- **Erreur :** `400` pour une limite ou un curseur mal formé ; `409` si le curseur a disparu (par exemple après archivage), auquel cas il faut recommencer la pagination ; `405` pour une autre méthode ; `503` si la chaîne ou les checkpoints ne peuvent pas être lus.

Exemple de réponse :

```json
{
  "outcomes": [
    {
      "injection_id": "0123456789abcdef0123456789abcdef",
      "session_id": "session-123",
      "account_id": "account-prod",
      "protocol": "ssh",
      "emitter": "ssh-proxy",
      "status": "outcome_unknown",
      "reason": "missing_terminal_event",
      "started_at": "2026-11-15T10:00:00Z",
      "start_event_id": "audit-event-id"
    }
  ],
  "coverage": "verified_archives_and_retained_chain",
  "archived_history_excluded": false,
  "scanned_events": 142,
  "archived_events": 100,
  "has_more": false
}
```

Valeurs de `status` : `completed`, `failed`, `outcome_unknown`. `completed` signifie qu'un événement terminal positif cohérent existe dans l'audit ; cela ne prouve pas indépendamment que la cible a reçu le secret complet. `failed` signifie que le proxy a journalisé un échec de frappe ; une écriture partielle reste possible (`reason=proxy_reported_input_failure_may_be_partial`). Dans les deux cas, ne jamais déduire que la cible est inchangée et ne pas rejouer automatiquement le secret sans vérification. `outcome_unknown` nécessite également une vérification manuelle de la cible.

Quand `has_more` vaut `true`, `next_before` contient l'identifiant à transmettre comme paramètre `before` pour lire la page suivante. Le curseur est stable face aux nouvelles injections ; s'il n'est plus présent ni dans la chaîne retenue ni dans une archive vérifiée, l'API répond `409` plutôt que de sauter silencieusement des résultats.

`reason` peut préciser `missing_start_event`, `duplicate_start_event`, `invalid_start_evidence`, `missing_terminal_event`, `multiple_terminal_events`, `evidence_mismatch`, `invalid_terminal_evidence` ou `proxy_reported_input_failure_may_be_partial`.

**Ce qui est vérifié** (ADR-0249) : la fin de la chaîne, puis chaque bloc de la base et chaque archive qui portent une preuve des injections de la page. Le service sait où elles sont depuis sa dernière vérification complète ; il les relit et les vérifie à chaque demande. Une archive est vérifiée entière : SHA-256, nombre d’événements, bornes, mois, enchaînement, signatures et ancres couvertes. Une archive ou un bloc utile absent, illisible ou altéré rend la vue indisponible, jamais partielle. Une altération ailleurs est vue par la vérification complète, en 5 minutes environ ; tout est alors refusé.

`scanned_events` compte les événements relus et vérifiés pour cette réponse, et `archived_events` ceux qui viennent d’une archive. `coverage` vaut `verified_archives_and_retained_chain` quand une archive a été lue, `retained_audit_chain` sinon. `archived_history_excluded` reste `false` : une preuve archivée n’est jamais laissée de côté. La route ne modifie jamais la chaîne, les archives ni les checkpoints.

Depuis le poste d'administration, avec le certificat client `admin-cli` :

```sh
curl --fail --silent --show-error \
  --cacert .pki/ca.pem \
  --cert .pki/admin-cli/cert.pem \
  --key .pki/admin-cli/key.pem \
  --unix-socket /run/openbastion/audit-service/internal.sock \
  'https://audit-service/audit/v1/secret-injections?limit=100'
```


## `POST /audit/v1/reports/privileged-activity` (ADR-0160)

Le relevé d'activité privilégiée : des agrégats sur une période fermée, comptés sur les événements de la chaîne et des archives, relus et vérifiés pour ce relevé (ADR-0249), jamais sur l'état courant du Broker.

- **Appelants mTLS autorisés :** `admin-cli` et `api-gateway`. Tout autre service est refusé.
- **Méthode :** `POST`, parce que servir le rapport écrit sa lecture dans la chaîne. `405` pour une autre méthode.
- **Corps** (4 Kio au plus, champs inconnus refusés) : `{"from": "<RFC 3339>", "to": "<RFC 3339>", "actor_id": "…"}`.
  - `actor_id` est **exigé** de `api-gateway` : c'est l'utilisateur tiré du jeton vérifié, comme pour l'acquittement d'une alerte (ADR-0117).
  - `actor_id` est **refusé** de `admin-cli` (`400`) : le lecteur est alors `admin-cli` lui-même.
- **Période :** `from < to`, `to` au plus à l'heure du service tronquée à la microseconde (la précision des horodatages d'événements : une période qui finit à l'intérieur de la microseconde en cours n'est pas encore close), 92 jours au plus. Sinon `400`, et rien n'est écrit.

| Réponse | Quand |
|---|---|
| `200` | La chaîne retenue, ses ancres et checkpoints, et chaque archive référencée ont été vérifiés dans la même lecture ; le rapport est compté ; sa lecture est écrite dans la chaîne (`audit.activity_report.served`, émetteur `audit-service`, acteur = le lecteur, détails `from`, `to`, `report_digest`, `events_in_period`, `last_event_id`). `Cache-Control: no-store`. |
| `400` | Corps ou période invalide, `actor_id` absent (Gateway) ou présent (`admin-cli`). |
| `422` `range_too_large` | Plus de 1 000 000 d'événements dans la période. |
| `429` `report_busy` | Le service calcule déjà 2 rapports (`MaxConcurrentActivityReports`, ADR-0160 incrément 3). Le rapport en trop est refusé, pas mis en file, et rien n'est écrit. `Retry-After: 10`. |
| `503` | Chaîne, ancre, checkpoint ou archive non vérifiable, base indisponible, ou lecture du rapport impossible à écrire. Aucun corps partiel. Ce n'est pas un verdict sur la chaîne (ADR-0119) : seul `verify-chain` en donne un. |

Réponse :

```json
{
  "report": {
    "version": 1,
    "from": "2026-11-01T00:00:00Z",
    "to": "2026-12-01T00:00:00Z",
    "events_in_period": 1842,
    "first_event_id": "evt_…",
    "last_event_id": "evt_…",
    "last_event_hash": "<64 hex>",
    "by_action": [{"action": "session.create", "succeeded": 120, "failed": 3}],
    "sessions": [{"protocol": "unknown", "created": 120, "connected": 117, "terminated": 98, "expired": 19}],
    "approvals": {"requested": 12, "approved": 10, "rejected": 2},
    "break_glass": {"requested": 1, "approved": 1, "rejected": 0},
    "secret_injections": {"completed": 40, "failed": 1, "outcome_unknown": 0},
    "alerts": {
      "detected": {"info": 0, "low": 2, "medium": 1, "high": 0, "critical": 0, "unknown": 0},
      "acknowledged": {"info": 0, "low": 2, "medium": 0, "high": 0, "critical": 0, "unknown": 0}
    }
  },
  "report_digest": "<64 hex>",
  "as_of": "2026-12-03T10:00:00Z",
  "coverage": "verified_archives_and_retained_chain",
  "scanned_events": 250000,
  "archived_events": 200000,
  "served_event_id": "evt_…"
}
```

- **Ce qui est compté.**
  - `by_action` : chaque action de la période, réussie ou en échec.
  - Les autres catégories ne comptent que les événements réussis.
  - `sessions` : `session.create`, `session.connect`, `session.terminate` et `session.expire`, ventilés par le détail `protocol`. Un événement sans ce détail compte sous `unknown`. Le Session Broker l'écrit sur ces quatre événements depuis l'incrément 2 bis d'ADR-0160 (4 décembre 2026). Les événements plus anciens restent sous `unknown`.
  - `approvals` et `break_glass` : les événements `session.approval_*` et `session.breakglass_*` du Broker. Les événements `workflow.*` restent visibles dans `by_action`, pour ne pas compter deux fois une même demande.
  - `secret_injections` : le classement d'ADR-0112, pour les injections dont la première preuve tombe dans la période. Les collages (ADR-0133) n'ont pas de classement : ils ne sont visibles que dans `by_action`.
  - `alerts` : par le détail `severity`. Une valeur hors des cinq connues compte sous `unknown`.
- **Ce qui n'y est jamais** : acteur, compte, cible, adresse, contenu des détails, score, verdict de conformité ou d'intégrité.
- **L'empreinte** : `report_digest` est le SHA-256 hexadécimal de l'encodage JSON de `report`, dans l'ordre fixe des champs de la version 1. `report` ne dépend que des événements de `[from, to)` : la même période redonne la même empreinte, plus tard et après archivage. Un événement ajouté ou retiré dans la période la change. `as_of`, `coverage`, `scanned_events`, `archived_events` et `served_event_id` décrivent le calcul, pas la période : ils sont hors de l'empreinte.

Depuis le poste d'administration :

```sh
curl --fail --silent --show-error \
  --cacert .pki/ca.pem --cert .pki/admin-cli/cert.pem --key .pki/admin-cli/key.pem \
  -H 'Content-Type: application/json' \
  -d '{"from":"2026-11-01T00:00:00Z","to":"2026-12-01T00:00:00Z"}' \
  --unix-socket /run/openbastion/audit-service/internal.sock \
  'https://audit-service/audit/v1/reports/privileged-activity'
```

## `POST /audit/v1/me/activity` (ADR-0163)

L'activité d'un utilisateur, lue comme le relevé ci-dessus : ce qui est servi est relu et vérifié. Elle contient les événements dont il est l'acteur, et les connexions refusées sous son nom de connexion.

- **Appelant mTLS autorisé :** `api-gateway` seul. `admin-cli` est refusé : il lirait l'activité d'une personne sans être cette personne.
- **Méthode :** `POST`, parce que le corps nomme une personne, ce qu'une URL laisserait dans les journaux. La lecture n'écrit rien. `405` pour une autre méthode.
- **Corps** (4 Kio au plus, champs inconnus refusés) : `{"actor_id": "…", "login_name": "…", "from": "<RFC 3339>", "to": "<RFC 3339>"}`.
  - `actor_id`, exigé : le `sub` du jeton vérifié par la Gateway.
  - `login_name` : le `username` du même jeton, 256 octets au plus, UTF-8, sans caractère de contrôle. Vide, aucun refus de connexion n'est rapproché.
- **Période :** `from < to`, `to` au plus à l'heure du service (tronquée à la microseconde), 31 jours au plus. Sinon `400`.
- **Sélection :**
  - les événements de `[from, to)` dont `actor_id` est l'appelant ;
  - les `auth.login_refused` sans acteur, de type `login`, dont la ressource est exactement `login_name` (casse comprise).
  - Les plus récents d'abord, 200 au plus ; `truncated` au-delà.

| Réponse | Quand |
|---|---|
| `200` | Historique vérifié, comme pour le relevé ; rien n'est écrit. `Cache-Control: no-store`. |
| `400` | Corps, lecteur ou période invalide. |
| `429` `activity_busy` | Le service sert déjà 2 lectures (`MaxConcurrentMyActivities`), sur des emplacements distincts de ceux des relevés : les unes ne font pas attendre les autres. Refusée, pas mise en file. `Retry-After: 5`. |
| `503` | Chaîne, ancre, checkpoint ou archive non vérifiable, ou base indisponible. Aucun corps partiel, et ce n'est pas un verdict sur la chaîne (ADR-0119). |

Réponse, chaque événement réduit à six champs, sans aucun détail :

```json
{
  "from": "2026-11-28T00:00:00Z",
  "to": "2026-12-05T00:00:00Z",
  "as_of": "2026-12-05T09:14:02.123456Z",
  "events": [
    { "id": "…", "at": "2026-12-04T17:02:11.5Z", "action": "auth.login_refused", "result": "failure", "resource_type": "login", "resource_id": "alice" },
    { "id": "…", "at": "2026-12-04T16:40:03Z", "action": "session.create", "result": "success", "resource_type": "session", "resource_id": "session_…" }
  ],
  "truncated": false
}
```

**Coût mesuré** (5 décembre 2026, WSL, PostgreSQL 16 en conteneur) : sur 100 000 événements, une lecture prend 0,48 à 0,79 s (3 mesures), contre 1,94 s pour le relevé sur la même machine. Mesure : `ACTIVITY_REPORT_EVENTS=100000 go test ./internal/infrastructure -run PostgresMyActivity_Measure`.

## `POST /audit/v1/journal/search` et `POST /audit/v1/journal/event` (ADR-0212)

Le journal d'audit : une page d'événements, ou un événement, lus comme le relevé ci-dessus : ce qui est servi est relu et vérifié.

- **Appelant mTLS autorisé :** `api-gateway` seul, qui a vérifié la permission `audit:journal:read` et nomme le lecteur. `admin-cli` est refusé.
- **Méthode :** `POST`, parce que servir une lecture l'écrit dans la chaîne. `405` pour une autre méthode.
- **Corps** (4 Kio au plus, champs inconnus refusés) :
  - `search` : `{"reader_id": "…", "page": 1, "page_size": 20, "actor": "…", "action": "…", "from": "<RFC 3339>", "to": "<RFC 3339>"}`. `actor`, `action`, `from` et `to` sont facultatifs. Les filtres sont exacts. `to` absent vaut l'heure du service, `from` absent vaut 31 jours avant `to`.
  - `event` : `{"reader_id": "…", "event_id": "…"}`.
- **Bornes :** `from < to`, `to` au plus à l'heure du service (tronquée à la microseconde), 31 jours au plus ; `page_size` de 1 à 100 ; `page` de 1 à 1 000 000. `event` n'a pas de borne d'âge.

| Réponse | Quand |
|---|---|
| `200` | Historique vérifié, et lecture écrite dans la chaîne au nom du lecteur : `audit.journal.served` (détails `from`, `to`, `page`, `page_size`, `events_served`, `events_total`, et `filter_actor`, `filter_action` s'ils sont donnés) ou `audit.journal.event_served` (ressource : l'événement lu). `Cache-Control: no-store`. |
| `400` | Corps illisible, `invalid_period` ou `invalid_query`. Rien n'est écrit. |
| `404` | `event` : aucun événement de cet identifiant, une fois toute la chaîne et toutes les archives vérifiées. Rien n'est écrit. |
| `429` `journal_busy` | Le service sert déjà 2 lectures du journal (`MaxConcurrentJournalReads`), pages et événements confondus. `Retry-After: 5`. |
| `503` | Chaîne, ancre, checkpoint ou archive non vérifiable, base indisponible, ou lecture impossible à écrire. Aucun corps partiel, et ce n'est pas un verdict sur la chaîne (ADR-0119). |

```json
{
  "version": 3,
  "from": "2026-11-22T10:00:00Z",
  "to": "2026-12-23T10:00:00Z",
  "as_of": "2026-12-23T10:00:00Z",
  "page": 1,
  "page_size": 20,
  "total": 2,
  "events": [
    { "id": "evt_…", "at": "2026-12-23T09:12:00Z", "actor_id": "", "action": "auth.login_refused", "result": "failure", "resource_type": "login", "resource_id": "", "resource_withheld": true, "emitter": "authentication" },
    { "id": "evt_…", "at": "2026-12-23T09:10:00Z", "actor_id": "user_…", "action": "session.create", "result": "success", "resource_type": "session", "resource_id": "session_…", "resource_withheld": false, "emitter": "session-broker" }
  ]
}
```

`event` rend `{"version": 3, "event": {…}, "signature": "<base64>"}`.

- **Liste blanche, version 3 :** les neuf champs ci-dessus, et pour `event` seulement `termination_reason` et `termination_batch_id`, quand l'événement est un `session.terminate` de terminaison groupée (ADR-0224), et `requested_by` et `on_behalf_of`, les deux ou aucun, quand un événement `session.*` ou `workflow.*` concerne une session ouverte pour un tiers (ADR-0207). Aucun autre détail n'est servi. `version` change avec la liste, et la Gateway refuse une version qu'elle ne connaît pas.
- **`resource_withheld` :** la ressource d'un événement de type `login` est ce qui a été saisi dans le champ de connexion, parfois un mot de passe. Elle est retenue, et la réponse le dit.
- **Pagination stable :** chaque lecture ajoute un événement. La fenêtre rendue est fermée : la redonner pour la page suivante lit les mêmes événements.

**Coût mesuré** (23 décembre 2026, conteneur cloud à 4 cœurs, PostgreSQL 16 local) : sur 100 000 événements, une lecture prend 0,39 à 0,51 s (9 lectures : première page, dernière page, événement le plus ancien). Mesure : `ACTIVITY_REPORT_EVENTS=100000 go test ./internal/infrastructure -run PostgresJournal_Measure`.

## Lectures internes de la file d’alertes de session (ADR-0117/0122)

Ces routes internes sont réservées à l’identité mTLS `api-gateway`. Elles ne sont pas des routes opérateur et ne sont jamais exposées directement. La Gateway doit vérifier le bearer token et la permission Authorization sur la ressource et l’action exactes avant chaque appel. Le certificat mTLS ne transporte que l’identité du workload ; aucun utilisateur ou rôle n’est accepté dans le corps ou la query.

### `GET /audit/v1/session-alerts`

- **Query autorisée :** `status` (`unacknowledged` ou `acknowledged`), `severity` (`info`, `low`, `medium`, `high`, `critical`), `session_id`, `since`, `until` (RFC 3339), `cursor` (opaque), `limit` (défaut 50, maximum 100). Les paramètres inconnus ou dupliqués sont refusés.
- **Tri :** `detected_at DESC, id DESC`. Le curseur encode la dernière paire `(detected_at, id)` de la page ; il est opaque pour le client et ne constitue pas un jeton d’autorisation.
- **Réponse :** `200 application/json`, `Cache-Control: no-store`, `{alerts, has_more, next_cursor?}`. Chaque occurrence expose uniquement son identifiant, sa règle/version, la référence de preuve source, la session, la sévérité, le statut, le résumé borné, les dates, la révision et les champs d’acquittement. Le contenu de l’événement source n’est jamais retourné.
- **Erreurs :** `400` filtre/cursor invalide, `405` méthode incorrecte, `503` projection indisponible. La liste vide est `200` avec `alerts: []`.

### `GET /audit/v1/session-alerts/summary`

Réponse `200` : `{unacknowledged_count, by_severity, as_of, durable}`. Les cinq sévérités sont toujours présentes dans `by_severity`, y compris avec une valeur zéro. Les compteurs sont calculés par une seule instruction SQL afin qu’ils représentent un même instantané. `durable=false` en mémoire (tests/développement) et `true` avec PostgreSQL. `Cache-Control: no-store`. Query string non vide refusée (`400`), autre méthode `405`, dépendance indisponible `503`.

### `GET /audit/v1/session-alerts/{id}`

Retourne la même projection bornée que la liste (`200`), `404` si l’identifiant valide n’existe pas, `400` si l’identifiant n’est pas au format `alert_` suivi de 32 caractères hexadécimaux minuscules, `405` pour une autre méthode et `503` si le magasin est indisponible. Aucun événement source brut ni détail de credential n’est inclus.

**Frontière de confiance :** `CallerRules()` n’autorise que `api-gateway` sur ces routes. Le service Audit ne connaît pas les rôles opérateur ; la Gateway vérifie `session-alerts:read` sur `session-alerts:all` pour la liste et le résumé, ou sur `session-alerts:{id}` pour le détail, avant d’appeler le service sous son identité mTLS. Une permission de lecture d’alerte ne confère pas `session.read`. L’acquittement audité n’est pas encore exposé.

Les DTO HTTP de ces lectures sont documentés ici plutôt que dans `proto/audit/v1/audit.proto` : le contrat interservices reste HTTP/JSON sous mTLS (ADR-0050), et aucune RPC Protobuf n’est introduite. Les tests de contrats signalent explicitement cette exception.

## Façade publique opérateur (ADR-0113)

L’Admin UI n’appelle jamais ce service directement et ne reçoit jamais le certificat `admin-cli`. Elle utilise `GET /audit/secret-injections` sur la Gateway. La Gateway vérifie le bearer token, puis appelle Authorization avec les rôles vérifiés, `action=audit:secret-injections:read` et `resource=audit:secret-injections:all`. Depuis ADR-0114, Authorization doit faire correspondre simultanément `action_pattern` et `resource_pattern` ; une politique qui ne couvre que la ressource est refusée. Le refus par défaut est `403` ; une panne d’Authorization est `503`. Après autorisation, la Gateway appelle cette route interne sous son identité mTLS `api-gateway`. Seuls `limit` et `before` sont relayés. La réponse publique est bornée à 2 Mio et porte `Cache-Control: no-store`.

Cette permission est transverse : elle donne accès à toutes les injections et tous les comptes. Elle n’est accordée implicitement à aucun rôle. La consultation n’écrit pas dans la chaîne d’audit consultée ; ce choix a été accepté dans ADR-0113.

## Les têtes des métadonnées de session (ADR-0116 §3, §4)

Réservées au certificat mTLS `session-broker` (`CallerRules`). Rien de secret ne passe : un identifiant de session, une révision, un digest et l'identifiant de la clé HMAC du Broker, jamais la clé.

### `POST /audit/v1/session-metadata/attestations`

Corps (champs inconnus refusés) : `{"session_id": "…", "revision": 3, "metadata_sha256": "<64 hex>", "key_id": "k1"}`. Le Broker l'envoie après chaque changement validé d'une ligne `sessions`.

| Réponse | Quand |
|---|---|
| `200` et la tête | La révision suit la tête (ou la session n'en a pas encore) : l'événement `session.metadata_attested` (détails `revision`, `metadata_sha256`, `key_id`) est écrit dans la chaîne **et** la tête avance, dans une seule transaction. Ou c'est la tête elle-même (même révision, même digest, même clé) : rien n'est écrit, la réponse est idempotente. |
| `409` et `{"error", "head", "attested"}` | Une révision plus ancienne que la tête (retour en arrière), la révision de la tête avec un autre digest ou une autre clé (altération), ou plus d'une révision d'avance. Rien n'est écrit. `attested` vaut `true` dans un seul cas : la révision est plus ancienne que la tête, et la chaîne tient son attestation signée, avec le même digest et la même clé. L'événement est recalculé avant d'être cru ; archivé, il n'est plus en base et `attested` vaut `false`. C'est toujours un refus : `attested` ne dit pas que la ligne actuelle est saine. |
| `400` | Corps mal formé, révision 0, digest qui n'a pas 32 octets, identifiant de clé hors de `[A-Za-z0-9._-]{1,64}`, ou émetteur autre que le Broker. |
| `503` | La base de l'Audit Service ne répond pas. |

### `GET /audit/v1/session-metadata/head?session_id=…`

`200` et la tête (`session_id`, `revision`, `metadata_sha256`, `key_id`, `event_id`) **après vérification contre l'événement signé** : l'événement est recalculé à partir des champs de la tête et doit redonner le hash que la chaîne a signé, sous la clé de chaîne qui l'a signé. Cette vérification ne lit pas l'événement en base : une tête reste vérifiable quand son mois est archivé (ADR-0032). `404` sans tête ; `500` si la tête ne se recalcule pas (projection altérée).


## `POST /audit/v1/session-alerts/{id}/acknowledge` (ADR-0117/0122)

- **Appelant mTLS autorisé :** `api-gateway` uniquement. La route est privée ; l’Admin UI et les clients ne reçoivent aucun certificat interne.
- **Corps strict :** `{"actor_id":"<identifiant vérifié par la Gateway>","expected_revision":1}`. Les champs inconnus, les corps supérieurs à 4 Kio, les révisions nulles/négatives et les données JSON supplémentaires sont refusés. `actor_id` est reconstruit par la Gateway depuis le jeton vérifié ; il n’est jamais repris du corps public.
- **Effet :** dans une seule transaction PostgreSQL, verrouille la chaîne et l’occurrence, vérifie la révision, ajoute l’événement signé `session.alert.acknowledged`, puis passe `unacknowledged` à `acknowledged`, renseigne les trois champs d’acquittement et incrémente `revision`.
- **Idempotence :** une occurrence déjà acquittée renvoie son état existant sans ajouter un événement, même si le client rejoue l’ancienne révision. Une révision périmée sur une occurrence encore ouverte renvoie `409`.
- **Réponses :** `200` avec uniquement `id`, `status`, `revision`, `acknowledged_at`, `acknowledged_by` et `acknowledgement_event_id` ; `400` requête invalide ; `404` occurrence inconnue ; `409` révision périmée ; `503` si la chaîne, PostgreSQL ou le magasin requis est indisponible. `Cache-Control: no-store`.
- **Attribution :** `actor_id` est l’utilisateur issu du bearer token vérifié par la Gateway ; `emitter` est extrait par l’Audit Service du certificat mTLS de l’appelant immédiat (`api-gateway`). L’Audit Service signe et persiste l’événement, mais n’est pas la valeur de `emitter`. Aucun de ces champs n’est choisi par le client. Détails bornés : `alert_id`, `session_id`, `rule_id`, `severity`, `revision`. Aucun commentaire libre, secret, credential, contenu de session ou valeur saisie n’est accepté.
