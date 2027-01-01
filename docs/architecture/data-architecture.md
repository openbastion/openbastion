# Modèle de données PostgreSQL

Schéma relationnel du périmètre MVP. Chaque microservice reste propriétaire de ses tables. Les sections gardent leur numéro : un renvoi « §3 » de ce document reste juste.

## 1. Principes de modélisation

| Principe | Traduction |
|---|---|
| Aucun secret en clair | `vault_secrets.encrypted_material` est un blob chiffré (enveloppe AES-256) ; la clé n'est jamais stockée en base, seule une référence à un KMS/HSM externe l'est (`encryption_key_id`). |
| Audit inviolable | `audit_events` est chaîné par hash (`prev_hash` → `hash`), à la manière d'un registre append-only : toute altération rétroactive d'un événement casse la chaîne et devient détectable. |
| Séparation stockage / index | PostgreSQL est la source de vérité des métadonnées. Les segments vidéo chiffrés vivent dans un stockage objet compatible S3 (SeaweedFS en Compose) ; l'index de recherche plein texte (OpenSearch, v0.0.1) est une projection dérivée, reconstructible depuis PostgreSQL — jamais l'inverse. |
| Un schéma par service | Pas de jointure inter-services au niveau base ; toute composition de données entre domaines passe par l'API/gRPC, jamais par une requête SQL cross-schéma. |

## 2. Diagramme entité-relation (périmètre MVP)

```mermaid
erDiagram
    USERS ||--o{ USER_ROLES : has
    ROLES ||--o{ USER_ROLES : grants
    ROLES ||--o{ POLICIES : defines
    USERS ||--o{ SESSIONS : requests
    PRIVILEGED_ACCOUNTS ||--o{ SESSIONS : "is target of"
    PRIVILEGED_ACCOUNTS ||--o{ VAULT_SECRETS : "has versions"
    SESSIONS ||--o{ SESSION_COMMAND_ENTRIES : contains
    SESSION_RECORDING_KEYS ||--o{ SESSION_COMMAND_ENTRIES : seals
    USERS ||--o{ AUDIT_EVENTS : performs

    USERS {
        uuid id PK
        text username
        text identity_source
        text identity_provider
        text external_subject
        timestamptz disabled_at
    }
    ROLES {
        uuid id PK
        text name
    }
    USER_ROLES {
        uuid user_id FK
        uuid role_id FK
    }
    POLICIES {
        uuid id PK
        uuid role_id FK
        text resource_pattern
        text action_pattern
        text effect
    }
    PRIVILEGED_ACCOUNTS {
        uuid id PK
        text name
        text username
        text target_host
        text protocol
        text rotation_policy
    }
    VAULT_SECRETS {
        uuid id PK
        uuid privileged_account_id FK
        bytea encrypted_material
        text encryption_key_id
        int version
        timestamptz superseded_at
    }
    SESSIONS {
        uuid id PK
        uuid requested_by FK
        uuid on_behalf_of FK
        uuid privileged_account_id FK
        text status
        timestamptz expires_at
    }
    SESSION_COMMAND_ENTRIES {
        bigint id PK
        text session_id "pas de FK : base propre au Command Recorder"
        timestamptz ts
        bytea command_sealed "AES-256-GCM, clé de données par session"
    }
    SESSION_RECORDING_KEYS {
        text session_id PK
        text kek_id
        bytea wrapped_dek "clé de données chiffrée par la KEK"
    }
    AUDIT_EVENTS {
        uuid id PK
        uuid actor_id FK
        text action
        text result
        bytea hash
        bytea prev_hash
    }
```

## 3. DDL — schéma MVP

```sql
CREATE EXTENSION IF NOT EXISTS pgcrypto;

-- Identité et RBAC (Authentication / Authorization Service) -----------------

CREATE TABLE users (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    username          TEXT NOT NULL UNIQUE,
    display_name      TEXT NOT NULL,
    identity_source   TEXT NOT NULL CHECK (identity_source IN ('local','oidc','ldap')),  -- 'ldap' : ADR-0061
    identity_provider TEXT NOT NULL DEFAULT '', -- ADR-0076 : l'identifiant du fournisseur ; '' pour les variables OIDC_*/LDAP_* et les comptes repris
    external_subject  TEXT,                    -- sub OIDC, ou objectGUID/entryUUID de l'annuaire ; NULL si identity_source = 'local'
    password_hash     TEXT,                    -- Argon2id ; NULL si identity_source = 'oidc'
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    disabled_at       TIMESTAMPTZ,
    -- Migration Authentication 010 adds disabled_at; NULL means active.
    token_epoch       BIGINT NOT NULL DEFAULT 0, -- migration 019 (ADR-0229) : compté à chaque désactivation et réactivation ; un jeton d'une autre valeur est refusé
    UNIQUE (identity_source, identity_provider, external_subject)  -- ADR-0076 : un sub n'est unique que chez son émetteur
);

CREATE TABLE roles (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name         TEXT NOT NULL UNIQUE,
    description  TEXT
);

CREATE TABLE user_roles (
    user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role_id     UUID NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
    granted_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, role_id)
);

CREATE TABLE policies (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name              TEXT NOT NULL,
    role_id           UUID NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
    resource_pattern  TEXT NOT NULL,             -- ex. 'vault:account:prod-*'
    action_pattern    TEXT NOT NULL, -- ADR-0114 ; obligatoire, ex. 'session:create'
    effect            TEXT NOT NULL CHECK (effect IN ('allow','deny')),
    created_by        UUID REFERENCES users(id),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (role_id, resource_pattern, action_pattern, effect)
);

-- Coffre-fort (Password Vault) -----------------------------------------------

CREATE TABLE privileged_accounts (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name             TEXT NOT NULL,
    username         TEXT NOT NULL,   -- nom du compte sur la cible ; distinct de `name`, qui identifie l'enregistrement
    target_host      TEXT NOT NULL,
    protocol         TEXT NOT NULL CHECK (protocol IN ('ssh','vnc','rdp')), -- ADR-0071 : clients protocolaires distincts
    approval_required BOOLEAN NOT NULL DEFAULT FALSE,             -- ADR-0067 : une autre personne approuve les sessions ordinaires
    screen_profile    JSONB,                                      -- ADR-0132 : RDP, canaux et profondeurs permis et leurs défauts ; NULL : tout permis
    kerberos          JSONB,                                      -- ADR-0100 : RDP, royaume et KDC (1 à 4) ; posé : Kerberos seul, sans repli NTLM ; NULL : NTLMv2
    ssh_tunnel_policy JSONB NOT NULL DEFAULT '{"destinations": []}' CHECK (
        CASE WHEN jsonb_typeof(ssh_tunnel_policy) = 'object'
              AND jsonb_typeof(ssh_tunnel_policy->'destinations') = 'array'
             THEN jsonb_array_length(ssh_tunnel_policy->'destinations') <= 32 ELSE FALSE END
    ), -- ADR-0204 : SSH local uniquement ; destinations TCP exactes, vide = deny all
    command_policy   JSONB NOT NULL DEFAULT '{"rules": [], "otherwise": "allow"}', -- ADR-0228 : SSH et Kubernetes ; 64 règles au plus (CHECK)
    database_name    TEXT NOT NULL DEFAULT '',                     -- ADR-0237 : la base ouverte ; postgresql, mysql, redis (son numéro), mongodb et sqlserver seulement, obligatoire pour eux
    database_mode    TEXT NOT NULL DEFAULT 'read_only',            -- ADR-0237 : read_only | read_write
    database_identity TEXT NOT NULL DEFAULT 'shared',              -- ADR-0240 : shared | per_session (postgresql seulement)
    database_profile TEXT NOT NULL DEFAULT '',                     -- ADR-0240 : rôle dont les comptes de session reçoivent les droits
    tls_certificate_sha256 TEXT NOT NULL DEFAULT '',               -- ADR-0071 : pin SHA-256 du certificat feuille, vide pour SSH
    target_domain    TEXT NOT NULL DEFAULT '',                     -- ADR-0071 : nom DNS/IP vérifié, vide pour SSH
    rotation_policy  TEXT NOT NULL DEFAULT 'post_use'
                       CHECK (rotation_policy IN ('manual','post_use','scheduled')),
    last_rotated_at  TIMESTAMPTZ,
    created_by       UUID REFERENCES users(id),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    disabled_at      TIMESTAMPTZ,
    site             TEXT NOT NULL DEFAULT '',                     -- ADR-0250 : site dont les agents atteignent target_host ; vide : connexion directe ; ne change plus
    UNIQUE (site, target_host, name),
    CHECK ((tls_certificate_sha256 = '' AND target_domain = '') OR
           (tls_certificate_sha256 <> '' AND target_domain <> ''))
);

CREATE TABLE vault_secrets (
    id                     UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    privileged_account_id  UUID NOT NULL REFERENCES privileged_accounts(id) ON DELETE CASCADE,
    encrypted_material     BYTEA NOT NULL,       -- enveloppe AES-256 ; jamais en clair
    encryption_key_id      TEXT NOT NULL,        -- référence à la clé KMS/HSM, pas la clé elle-même
    version                INT NOT NULL,
    created_at             TIMESTAMPTZ NOT NULL DEFAULT now(),
    superseded_at          TIMESTAMPTZ,          -- NULL = version courante
    UNIQUE (privileged_account_id, version)
);
CREATE INDEX idx_vault_secrets_current
    ON vault_secrets (privileged_account_id) WHERE superseded_at IS NULL;

-- Sessions (Session Broker + Command Recorder) -------------------------------

CREATE TABLE sessions (
    id                       UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    requested_by             UUID NOT NULL REFERENCES users(id),
    on_behalf_of             UUID REFERENCES users(id),        -- ADR-0207 : pour qui un administrateur l'a ouverte ; sous le MAC, en fin facultative (implémentation : TEXT '' sans FK, et jamais égal à requested_by)
    privileged_account_id    UUID NOT NULL REFERENCES privileged_accounts(id),
    protocol                 TEXT NOT NULL,
    status                   TEXT NOT NULL
                                CHECK (status IN ('pending_approval','active','expired','terminated','denied')),
    justification             TEXT NOT NULL,
    break_glass               BOOLEAN NOT NULL DEFAULT FALSE,  -- ADR-0009 : autorisée à s'exécuter sans recorder
    approval_required         BOOLEAN NOT NULL DEFAULT FALSE,  -- ADR-0067 : demande ordinaire soumise à approbation
    ticket                    TEXT NOT NULL DEFAULT '',       -- ADR-0067 : référence non secrète, vide si aucune
    clipboard_to_target       BOOLEAN NOT NULL DEFAULT FALSE,  -- ADR-0096 : coller vers la cible accordé à la création (RDP seulement)
    clipboard_from_target     BOOLEAN NOT NULL DEFAULT FALSE,  -- ADR-0096 : copier depuis la cible accordé à la création (RDP seulement)
    ssh_tunnel_allowed         BOOLEAN NOT NULL DEFAULT FALSE,  -- ADR-0204 : capacité séparée, sous le MAC ADR-0116 en fin facultative
    connection_ticket_hash    TEXT,              -- hash du ticket émis ; jamais le ticket en clair
    created_at                TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at                TIMESTAMPTZ NOT NULL,   -- fin de session ; tant que la demande est pending_approval : échéance de la décision (ADR-0011)
    terminated_at              TIMESTAMPTZ,
    duration_minutes          INT NOT NULL DEFAULT 0,          -- ADR-0011 : durée demandée ; l'horloge d'un break-glass part de l'approbation
    decided_by                UUID REFERENCES users(id),       -- ADR-0011 : qui a approuvé ou rejeté ; NULL sans décision (implémentation : TEXT '' sans FK, une base par service)
    decided_at                TIMESTAMPTZ,
    breakglass_review_owed    BOOLEAN NOT NULL DEFAULT FALSE,  -- ADR-0193 : break-glass accordé, revue due ; écrit par l'octroi, jamais effacé
    reviewed_by               TEXT NOT NULL DEFAULT '',        -- ADR-0193 : la troisième personne qui a fait la revue
    reviewed_at               TIMESTAMPTZ,                     -- ADR-0193 : NULL tant que la revue est due
    review_outcome            TEXT NOT NULL DEFAULT '',        -- ADR-0193 : justified | unjustified ; la note est dans l'audit seulement
    breakglass_review_overdue_at      TIMESTAMPTZ,                     -- ADR-0193 §7 : l'alerte de retard réclamée par une réplique, quand ; hors MAC (comptabilité)
    breakglass_review_overdue_audited BOOLEAN NOT NULL DEFAULT FALSE,  -- ADR-0193 §7 : l'alerte est écrite à l'audit (ou il n'y avait rien à écrire) ; hors MAC
    metadata_revision         BIGINT NOT NULL DEFAULT 0,       -- ADR-0116 : 1 à la création, +1 à chaque changement (compare-and-swap)
    metadata_key_id           TEXT NOT NULL DEFAULT '',        -- ADR-0116 : la clé HMAC qui a signé la ligne
    metadata_mac              BYTEA,                           -- ADR-0116 : HMAC-SHA-256 de la forme canonique ; la clé n'est jamais dans la base
    legacy_unverified         BOOLEAN NOT NULL DEFAULT FALSE,  -- ADR-0116 §8 : ligne d'avant l'attestation, lecture seule
    access_context_taken      BOOLEAN NOT NULL DEFAULT FALSE,  -- ADR-0236 : les deux faits suivants ont été gardés ; sous le MAC, en fin facultative
    source_address            TEXT NOT NULL DEFAULT '',        -- ADR-0236 : adresse du titulaire à sa dernière création ou connexion, '' si inconnue
    second_factor             BOOLEAN NOT NULL DEFAULT FALSE   -- ADR-0236 : un second facteur a été donné à cette connexion
);
-- ADR-0011 : `decided_by`, `decided_at` et `expires_at` d'une demande décidée ne s'écrivent que par un
-- `UPDATE ... WHERE status = 'pending_approval'` (comparaison-échange) : une seule décision par demande.
CREATE INDEX idx_sessions_requested_by ON sessions (requested_by);
-- ADR-0207 : le détenteur d'une session est `on_behalf_of` s'il est renseigné, sinon `requested_by`. « Mes sessions »
-- lit par détenteur (`sessions_holder_created_idx`) ; le plafond d'ADR-0013 reste compté sur `requested_by`.
CREATE INDEX sessions_holder_created_idx ON sessions ((COALESCE(NULLIF(on_behalf_of, ''), requested_by)), created_at DESC, id DESC);
CREATE INDEX idx_sessions_status ON sessions (status) WHERE status IN ('pending_approval','active');
-- ADR-0012 : la liste des demandes en attente (« ce que l'appelant peut décider ») lit les lignes
-- `pending_approval` par échéance croissante, id en départage, bornées à 100. Cet index partiel les sert
-- sans grossir avec l'historique des sessions. Implémentation : `sessions_pending_approval_idx`,
-- créé de façon idempotente (`IF NOT EXISTS`) : une base antérieure le reçoit au prochain démarrage.
CREATE INDEX sessions_pending_approval_idx ON sessions (expires_at, id) WHERE status = 'pending_approval';
-- ADR-0013 : aucun changement de schéma. Le plafond par demandeur compte les lignes `pending_approval` de ce
-- `requested_by` dont `expires_at >= now` (`idx_sessions_requested_by`, `sessions_pending_approval_idx`), et
-- `SaveIfUnderPendingLimit` compte puis enregistre dans UNE transaction, sous
-- `pg_advisory_xact_lock(0x0B7A, hashtext(requested_by))` : deux réplicas du Broker se sérialisent sur le demandeur,
-- jamais sur la table. Le verrou est levé au COMMIT/ROLLBACK ; une demande arrivée à son échéance cesse de compter.

-- Session Broker — outbox de dispatch vers Workflow (ADR-0138, implémentée)
-- Insérée dans la même transaction que la session pending_approval et le plafond
-- commun par demandeur. Aucune justification, identité de manager ou donnée secrète.
CREATE TABLE session_workflow_outbox (
    session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE RESTRICT,
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    due_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    lease_until TIMESTAMPTZ,
    lease_token TEXT,
    last_error_code TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK ((lease_until IS NULL) = (lease_token IS NULL))
);
CREATE INDEX session_workflow_outbox_due_idx
    ON session_workflow_outbox (due_at, session_id);

-- Session Broker — révisions pas encore attestées par l'Audit Service (ADR-0234, migration 021)
-- Une entrée par changement, écrite dans sa transaction, supprimée une fois attestée. Des digests, aucune donnée de session.
CREATE TABLE session_metadata_unattested (
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    revision BIGINT NOT NULL,
    previous_sha256 BYTEA NOT NULL,       -- digest de la révision d'où part le changement ; zéro pour la première
    metadata_sha256 BYTEA NOT NULL,
    key_id TEXT NOT NULL,
    mac BYTEA NOT NULL,                   -- HMAC-SHA-256 sous la clé des métadonnées, domaine séparé
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (session_id, revision)
);

-- Session Broker — réévaluation des sessions ouvertes (ADR-0223, migration 017)
-- À part de `sessions` : un passage ne crée pas une révision attestée (ADR-0116).
CREATE TABLE session_reevaluations (
    session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
    due_at TIMESTAMPTZ NOT NULL,          -- prochaine réévaluation
    lease_until TIMESTAMPTZ,              -- une réplique s'en occupe
    first_failed_at TIMESTAMPTZ,          -- départ du délai de grâce
    alert_due_at TIMESTAMPTZ,             -- alerte de panne pas encore à l'audit
    end_reason TEXT NOT NULL DEFAULT '' CHECK (end_reason IN ('', 'access_revoked', 'reevaluation_unavailable')),
    end_cause TEXT NOT NULL DEFAULT '',
    audit_due_at TIMESTAMPTZ,             -- fin pas encore à l'audit
    change_ref TEXT NOT NULL DEFAULT ''   -- changement signalé qui la rend due, « kind:identifiant » (migration 018)
);
CREATE INDEX session_reevaluations_due_idx ON session_reevaluations (due_at);
CREATE INDEX session_reevaluations_audit_idx ON session_reevaluations (audit_due_at) WHERE audit_due_at IS NOT NULL;
CREATE INDEX session_reevaluations_alert_idx ON session_reevaluations (alert_due_at) WHERE alert_due_at IS NOT NULL;

-- Session Broker — changements signalés par les autres services (ADR-0223 §4, migration 018), gardés 30 jours
CREATE TABLE session_reevaluation_requests (
    kind TEXT NOT NULL CHECK (kind IN ('policy', 'user', 'account')),
    cause_event_id TEXT NOT NULL,
    subject TEXT NOT NULL,
    received_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (kind, cause_event_id)
);

-- Outbox des mêmes changements, une table par émetteur : authorization_access_changes (migration 004),
-- authentication_access_changes (018), password_vault_access_changes (014). Écrite dans la transaction
-- du changement, effacée une fois le Broker prévenu ou après une heure.
CREATE TABLE authorization_access_changes (
    id TEXT PRIMARY KEY,
    subject TEXT NOT NULL,                -- la politique, l'utilisateur ou le compte
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Authentication — événements d'audit dus (ADR-0229 §10, migration 019) : écrits dans la transaction
-- qui retire un accès, effacés une fois l'Audit Service servi.
CREATE TABLE authentication_audit_owed (
    seq BIGSERIAL PRIMARY KEY,
    actor_id TEXT NOT NULL,
    action TEXT NOT NULL,
    resource_type TEXT NOT NULL,
    resource_id TEXT NOT NULL,
    details JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now()  -- bail : aucune autre réplique ne le prend avant
);

-- Authorization — la même table, pour les politiques (ADR-0225 §9, migration 005) : un `deny` et la
-- politique d'amorçage y écrivent leur `authz.policy_created` dans leur transaction. Un `allow` n'y
-- passe pas : son événement est accepté par l'Audit Service avant la validation.
-- Le retrait d'un `allow` y écrit aussi le sien, `authz.policy_withdrawn` (ADR-0231).
CREATE TABLE authorization_audit_owed (LIKE authentication_audit_owed);  -- mêmes colonnes

-- Authorization — politiques retirées (ADR-0231, migration 006) : la ligne quitte `policies` pour cette
-- table dans une seule instruction. Aucune décision ne la lit.
CREATE TABLE policies_withdrawn (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    role TEXT NOT NULL,
    resource_pattern TEXT NOT NULL,
    action_pattern TEXT NOT NULL,
    effect TEXT NOT NULL CHECK (effect IN ('allow','deny')),
    created_by TEXT,
    created_at TIMESTAMPTZ NOT NULL,
    withdrawn_by TEXT NOT NULL,
    withdrawn_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    reason TEXT NOT NULL,
    conditions TEXT NOT NULL DEFAULT ''   -- ADR-0236, migration 007 : vide, elle n'en avait pas
);

-- Authorization — politiques à conditions (ADR-0236, migration 007). Une table à part : un réplica d'avant
-- ne la lit pas, donc n'accorde rien par elles. `conditions` est leur forme canonique.
CREATE TABLE policies_conditional (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    role TEXT NOT NULL,
    resource_pattern TEXT NOT NULL,
    action_pattern TEXT NOT NULL,
    effect TEXT NOT NULL CHECK (effect = 'allow'),
    conditions TEXT NOT NULL CHECK (conditions <> ''),
    created_by TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (role, resource_pattern, action_pattern, conditions)
);

-- Authentication — relecture des annuaires (ADR-0229 §12, migration 020) : une ligne par annuaire.
CREATE TABLE directory_resyncs (
    identity_provider TEXT PRIMARY KEY,         -- '' : celui des variables LDAP_*
    next_at TIMESTAMPTZ NOT NULL,               -- la réplique qui l'avance fait la passe
    alert TEXT NOT NULL DEFAULT '',             -- l'échec déjà signalé, '' s'il n'y en a pas
    alerted_at TIMESTAMPTZ
);

-- Authentication — codes d'activation (ADR-0229 §8, migration 021) : un par compte, effacé quand il
-- sert, quand un rôle est ajouté et quand le compte est désactivé.
CREATE TABLE user_activation_codes (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE RESTRICT,
    code_hash BYTEA NOT NULL CHECK (octet_length(code_hash) = 32),  -- SHA-256 ; jamais le code
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Workflow Service — implémenté : services/access/workflow-service/migrations.
-- Aucune FK vers users/sessions/privileged_accounts : les identités et sessions
-- appartiennent à d'autres services. Authentication et Session Broker valident
-- les références par leurs interfaces mTLS respectives.

CREATE TABLE approval_hierarchy_state (
    singleton BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (singleton),
    revision BIGINT NOT NULL DEFAULT 0 CHECK (revision >= 0),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO approval_hierarchy_state (singleton, revision)
VALUES (TRUE, 0) ON CONFLICT (singleton) DO NOTHING;

CREATE TABLE approver_hierarchy (
    subordinate_user_id TEXT PRIMARY KEY,
    manager_user_id TEXT NOT NULL,
    revision BIGINT NOT NULL CHECK (revision > 0),
    created_by TEXT NOT NULL,
    updated_by TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (subordinate_user_id <> manager_user_id)
);
CREATE INDEX approver_hierarchy_manager_idx
    ON approver_hierarchy (manager_user_id, subordinate_user_id);

CREATE TABLE workflow_requests (
    id TEXT PRIMARY KEY, -- identifiant stable fourni par le Broker (session id, ou identifiant tiré par le proxy pour une revue de commande)
    resource_type TEXT NOT NULL, -- 'session' ou 'command' (ADR-0228 (c), migration 004)
    resource_id TEXT NOT NULL,
    requester_user_id TEXT NOT NULL,
    initiator_user_id TEXT NOT NULL DEFAULT '' CHECK (initiator_user_id <> requester_user_id), -- ADR-0207 : qui a ouvert la session pour le demandeur ; vide sinon
    account_id TEXT NOT NULL,
    ticket_reference TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL CHECK (status IN ('pending','approved','rejected','expired','cancelled')),
    hierarchy_revision BIGINT NOT NULL, -- 0 pour une revue de commande : personne n'est désigné
    idempotency_key TEXT NOT NULL UNIQUE,
    request_hash BYTEA NOT NULL CHECK (octet_length(request_hash) = 32),
    decision_expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    decided_at TIMESTAMPTZ,
    decided_by TEXT,
    decision_reason TEXT NOT NULL DEFAULT '',
    revision BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0),
    -- Revue d'une ligne de commande (ADR-0228 (c)) : où la ligne est enregistrée, jamais la ligne.
    session_id TEXT NOT NULL DEFAULT '',
    rule INTEGER NOT NULL DEFAULT 0,
    program TEXT NOT NULL DEFAULT '',
    first_sequence BIGINT NOT NULL DEFAULT 0,
    last_sequence BIGINT NOT NULL DEFAULT 0,
    consumed_at TIMESTAMPTZ, -- quand l'approbation a servi, une seule fois
    CONSTRAINT workflow_requests_kind_check CHECK (
        (resource_type = 'session' AND hierarchy_revision > 0 AND session_id = '' AND rule = 0 AND program = ''
            AND first_sequence = 0 AND last_sequence = 0 AND consumed_at IS NULL)
        OR (resource_type = 'command' AND hierarchy_revision = 0 AND session_id <> '' AND rule > 0 AND program <> ''
            AND first_sequence > 0 AND last_sequence >= first_sequence
            AND (consumed_at IS NULL OR status = 'approved'))),
    UNIQUE (resource_type, resource_id),
    CHECK ((status IN ('approved','rejected') AND decided_at IS NOT NULL AND decided_by IS NOT NULL) OR (status NOT IN ('approved','rejected') AND decided_at IS NULL AND decided_by IS NULL))
);
CREATE INDEX workflow_requests_pending_expiry_idx
    ON workflow_requests (decision_expires_at, id) WHERE status = 'pending';
CREATE UNIQUE INDEX workflow_requests_one_pending_command_idx -- une ligne à la fois par session
    ON workflow_requests (session_id) WHERE resource_type = 'command' AND status = 'pending';
CREATE INDEX workflow_requests_pending_command_idx
    ON workflow_requests (created_at, id) WHERE resource_type = 'command' AND status = 'pending';

CREATE TABLE workflow_approvals (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workflow_request_id TEXT NOT NULL UNIQUE REFERENCES workflow_requests(id) ON DELETE RESTRICT,
    step_number SMALLINT NOT NULL DEFAULT 1 CHECK (step_number = 1),
    approver_user_id TEXT NOT NULL, -- snapshot N+1, jamais recalculé ; vide pour une revue de commande
    hierarchy_revision BIGINT NOT NULL,
    CONSTRAINT workflow_approvals_kind_check CHECK (
        (hierarchy_revision > 0 AND approver_user_id <> '') OR (hierarchy_revision = 0 AND approver_user_id = '')),
    status TEXT NOT NULL CHECK (status IN ('pending','approved','rejected','expired','cancelled')),
    decided_by TEXT,
    decided_at TIMESTAMPTZ,
    decision_reason TEXT NOT NULL DEFAULT '',
    revision BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK ((status IN ('approved','rejected') AND decided_at IS NOT NULL AND decided_by IS NOT NULL) OR (status NOT IN ('approved','rejected') AND decided_at IS NULL AND decided_by IS NULL))
);
CREATE INDEX workflow_approvals_approver_pending_idx
    ON workflow_approvals (approver_user_id, created_at, id) WHERE status = 'pending';

CREATE TABLE workflow_audit_outbox (
    event_id TEXT PRIMARY KEY,
    action TEXT NOT NULL,
    resource_type TEXT NOT NULL,
    resource_id TEXT NOT NULL,
    success BOOLEAN NOT NULL,
    signed_payload BYTEA NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    due_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX workflow_audit_outbox_due_idx ON workflow_audit_outbox (due_at, event_id);

-- Cycle prevention: every hierarchy write takes one transaction-scoped advisory
-- lock, traverses the candidate manager chain, and updates this global revision
-- in the same transaction. This deliberately serializes writes across replicas.
-- The outbox stores only signed, secret-free audit events; the pre-mutation audit
-- call must succeed before the hierarchy or approval state is changed.

-- Command Recorder — implémenté : services/recording-audit/command-recorder/migrations.
-- Écarts assumés par rapport à la première version de ce DDL :
--   * pas de clé étrangère vers `sessions` (une base par service) — supprimer une session
--     ne détruit donc plus son enregistrement, qui est une preuve ;
--   * `session_id` est du TEXT, comme les identifiants du Session Broker ;
--   * aucune commande n'est stockée en clair : chaque ligne est scellée en AES-256-GCM
--     sous une clé de données (DEK) propre à la session ; la DEK n'existe en base que
--     chiffrée par la KEK (KMS_KEY_HEX aujourd'hui, un KMS/HSM à terme).
CREATE TABLE session_recording_keys (
    session_id   TEXT PRIMARY KEY,
    kek_id       TEXT NOT NULL,        -- quelle KEK a chiffré cette DEK (rotation future)
    wrapped_dek  BYTEA NOT NULL,       -- nonce || DEK chiffrée ; AAD = kek_id + session_id
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE session_command_entries (
    id              BIGSERIAL PRIMARY KEY,
    session_id      TEXT NOT NULL,
    ts              TIMESTAMPTZ NOT NULL,   -- précision microseconde, liée à la ligne (AAD)
    command_sealed  BYTEA NOT NULL          -- nonce || chiffré ; AAD = session_id + ts
);
CREATE INDEX idx_session_command_entries_session ON session_command_entries (session_id, ts, id);
-- Session Broker, 005_search_window.sql (ADR-0080) : sessions_created_idx ON sessions (created_at DESC, id DESC),
-- l'ordre et le curseur de la recherche des sessions (ILIKE … ESCAPE '\' sur ses métadonnées, sans index du texte).
-- 002_search_window.sql (ADR-0080) : la recherche lit sa fenêtre sur le début de chaque enregistrement.
-- Aucun index du texte : les commandes ne sont déchiffrées qu'à la volée, et jetées.
-- 006_request_id.sql (ADR-0245) : recording_checkpoint_outbox.request_id et request_digest (HMAC, 32 octets), uniques par
-- (session_id, request_id) : un lot renvoyé est reconnu. Voir recording-checkpoint-v1.md.
CREATE INDEX idx_session_recording_keys_created ON session_recording_keys (created_at DESC, session_id);

-- Video Recorder (ADR-0070) — implémenté : services/recording-audit/video-recorder/migrations.
-- Les images sont chiffrées avant le stockage S3-compatible ; PostgreSQL ne conserve que
-- l'état, la DEK enveloppée et les pointeurs/checksums des objets.
CREATE TABLE video_recordings (
    session_id    TEXT PRIMARY KEY,
    key_id        TEXT NOT NULL,
    wrapped_dek   BYTEA NOT NULL,
    status        TEXT NOT NULL CHECK (status IN ('incomplete', 'complete')),
    last_sequence BIGINT NOT NULL DEFAULT 0 CHECK (last_sequence >= 0),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at  TIMESTAMPTZ
);
CREATE TABLE video_recording_segments (
    session_id        TEXT NOT NULL REFERENCES video_recordings(session_id),
    first_sequence    BIGINT NOT NULL CHECK (first_sequence > 0),
    last_sequence     BIGINT NOT NULL CHECK (last_sequence >= first_sequence),
    object_key        TEXT NOT NULL UNIQUE,
    ciphertext_sha256 BYTEA NOT NULL CHECK (octet_length(ciphertext_sha256) = 32),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (session_id, first_sequence)
);
CREATE INDEX idx_video_recording_segments_session_last
    ON video_recording_segments (session_id, last_sequence);

-- Audit (Audit Service) ------------------------------------------------------

CREATE TABLE audit_events (
    id             UUID NOT NULL DEFAULT gen_random_uuid(),
    ts             TIMESTAMPTZ NOT NULL DEFAULT now(),
    actor_id       UUID REFERENCES users(id),     -- NULL pour une action système (ex. Scheduler)
    action         TEXT NOT NULL,                  -- ex. 'session.connect', 'vault.rotate'
    resource_type  TEXT NOT NULL,
    resource_id    TEXT NOT NULL,
    details        JSONB NOT NULL DEFAULT '{}'::jsonb, -- ADR-0068 : métadonnées bornées, couvertes par hash v4
    result         TEXT NOT NULL CHECK (result IN ('success','failure')),
    signature      BYTEA NOT NULL,                 -- signature de l'événement par le service émetteur
    prev_hash      BYTEA NOT NULL,                 -- hash de l'événement précédent de la chaîne
    hash           BYTEA NOT NULL,                 -- hash de cet événement (inclut prev_hash)
    hash_version   SMALLINT NOT NULL DEFAULT 1,    -- format du hash (ADR-0026, ADR-0027, ADR-0068) : 1/2 hérités, 3 HMAC, 4 HMAC avec détails
    emitter        TEXT NOT NULL DEFAULT '',       -- service qui a écrit l'événement, d'après son certificat mTLS (ADR-0027)
    chain_key_id   TEXT NOT NULL DEFAULT '',       -- identifiant de la clé de chaîne du HMAC (format 3), jamais la clé
    PRIMARY KEY (id, ts)
) PARTITION BY RANGE (ts);
-- ⚠ DDL cible, pas le schéma réel : depuis ADR-0031, `audit_events` n'est PAS partitionné
-- (mesuré : plus d'unicité globale de l'identifiant, insertion hors partition = audit arrêté,
-- 41 s de conversion par million d'événements, lecture de la chaîne 2,3 fois plus lente), et
-- le schéma réel est celui de services/recording-audit/audit-service/migrations/001_init.sql.

CREATE INDEX idx_audit_events_actor ON audit_events (actor_id, ts DESC);
CREATE INDEX idx_audit_events_action ON audit_events (action, ts DESC);
CREATE INDEX idx_audit_events_resource ON audit_events (resource_type, resource_id, ts DESC);

-- ADR-0116 §3 : la tête indépendante des métadonnées de chaque session (schéma réel :
-- services/recording-audit/audit-service/migrations/004_session_metadata_heads.sql). Écrite dans la
-- même transaction que l'événement `session.metadata_attested`, et vérifiée contre lui (recalcul du
-- hash) à chaque lecture, même une fois l'événement archivé.
CREATE TABLE session_metadata_heads (
    session_id      TEXT PRIMARY KEY,
    revision        BIGINT NOT NULL,      -- la dernière révision attestée par le Session Broker
    metadata_sha256 BYTEA NOT NULL,       -- SHA-256 de la forme canonique de la ligne
    key_id          TEXT NOT NULL,        -- la clé HMAC du Broker (identifiant seulement)
    event_id        TEXT NOT NULL,        -- l'événement de la chaîne qui la porte, et de quoi le recalculer :
    event_ts        TIMESTAMPTZ NOT NULL,
    prev_hash       BYTEA,
    event_hash      BYTEA NOT NULL,
    chain_key_id    TEXT NOT NULL,
    hash_version    INT NOT NULL,
    emitter         TEXT NOT NULL DEFAULT '',
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Exemple de partition mensuelle, créée à l'avance par le Scheduler
CREATE TABLE audit_events_2026_08 PARTITION OF audit_events
    FOR VALUES FROM ('2026-08-01') TO ('2026-09-01');

-- Support d'idempotence (API Gateway / Session Broker) -----------------------

CREATE TABLE idempotency_keys (
    key                TEXT PRIMARY KEY,
    endpoint           TEXT NOT NULL,
    response_snapshot  JSONB,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

### Nom de l'installation (ADR-0239)

`pkg/migrate` crée dans chaque base, à côté de `schema_migrations`, la table `openbastion_installation` : une ligne au plus, le nom de l'installation à qui appartiennent les données. Un service d'une autre installation est refusé avant toute lecture. Aucune autre table ne porte de notion de client.

### Rotation sur la cible (ADR-0037)

`services/vault/password-vault/migrations/002_rotation.sql` :

```sql
ALTER TABLE privileged_accounts ADD COLUMN IF NOT EXISTS reconciliation_account_id TEXT NOT NULL DEFAULT '';  -- même cible ; vide : pas de rotation
ALTER TABLE vault_secrets ADD COLUMN IF NOT EXISTS pending BOOLEAN NOT NULL DEFAULT FALSE;                    -- posé, pas encore vérifié : jamais injecté
CREATE UNIQUE INDEX IF NOT EXISTS vault_secrets_one_pending_idx ON vault_secrets (privileged_account_id) WHERE pending;
```

La version courante est celle dont `superseded_at` est vide **et qui n'est pas en attente** ; la promotion d'une version en attente remplace l'ancienne dans la même transaction.

### Clé d'hôte épinglée (ADR-0039)

`services/vault/password-vault/migrations/003_host_key.sql` :

```sql
ALTER TABLE privileged_accounts ADD COLUMN IF NOT EXISTS host_key TEXT NOT NULL DEFAULT '';  -- "ssh-ed25519 AAAA…", normalisée ; vide : ni session ni rotation
```

Une donnée publique, pas un secret : elle est rendue par `GET /vault/accounts/{id}` avec son empreinte. Les comptes existants reçoivent `''` à la migration, et restent sans session ni rotation jusqu'à leur épinglage (`PUT /vault/accounts/{id}/host-key`).

### Rotation planifiée (ADR-0040)

`services/vault/password-vault/migrations/004_rotation_schedule.sql` :

```sql
ALTER TABLE privileged_accounts ADD COLUMN IF NOT EXISTS rotation_interval_days INTEGER NOT NULL DEFAULT 0;  -- 1 à 365 pour scheduled, 0 sinon
ALTER TABLE privileged_accounts ADD COLUMN IF NOT EXISTS rotation_attempted_at TIMESTAMPTZ;                 -- dernière prise par le Vault, réussie ou non
UPDATE privileged_accounts SET rotation_interval_days = 30 WHERE rotation_policy = 'scheduled' AND rotation_interval_days = 0;
```

Échéance : `COALESCE(last_rotated_at, created_at) + rotation_interval_days jours`. Un compte est pris par un seul `UPDATE … SET rotation_attempted_at` conditionné (échu, pas pris depuis une heure) : de deux Vaults, un seul le prend.

### Échecs de la rotation planifiée (ADR-0041)

`services/vault/password-vault/migrations/005_rotation_failures.sql` :

```sql
ALTER TABLE privileged_accounts ADD COLUMN IF NOT EXISTS rotation_failures INTEGER NOT NULL DEFAULT 0;  -- d'affilée ; remis à 0 par toute rotation réussie
```

### Rotation après usage : une dette des deux côtés (ADR-0044)

`services/vault/password-vault/migrations/006_rotation_owed.sql` et `services/access/session-broker/migrations/003_after_use_owed.sql` :

```sql
-- Vault : depuis quand le compte doit une rotation ; effacée par toute rotation réussie.
ALTER TABLE privileged_accounts ADD COLUMN IF NOT EXISTS rotation_owed_since TIMESTAMPTZ;
-- Broker : la fin d'une session active doit encore être dite au Vault.
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS after_use_owed BOOLEAN NOT NULL DEFAULT FALSE;
CREATE INDEX IF NOT EXISTS sessions_after_use_owed_idx ON sessions (id) WHERE after_use_owed;
```

### Rotation au résultat inconnu, et responsable d'un compte (ADR-0127)

`services/vault/password-vault/migrations/024_rotation_reconciliation.sql` ajoute deux colonnes :

- `vault_secrets.rotation_held_until` : jusqu'à quand une rotation tient sa version en attente (deux minutes). Personne d'autre ne la règle d'ici là. `NULL` ou passé : le résultat est inconnu et le balayage interroge la cible. Le défaut de la colonne vaut aussi deux minutes, pour qu'une version écrite par un Vault pas encore mis à jour soit tenue.
- `privileged_accounts.owner` : le responsable affiché, 128 caractères au plus, vide par défaut.

### Tunnels locaux SSH (ADR-0204)

`services/vault/password-vault/migrations/012_ssh_tunnel_policy.sql` ajoute à `privileged_accounts` une politique JSONB `{ "destinations": [{"host": "db.internal", "port": 5432}] }`. La liste est vide par défaut, limitée à 32 destinations exactes et sans joker/plage. `services/access/session-broker/migrations/012_ssh_tunnel_capability.sql` ajoute `sessions.ssh_tunnel_allowed`, une capacité de session vérifiée par Authorization à la création et incluse comme queue facultative `0x02` dans le MAC ADR-0116 : `FALSE` conserve exactement l'encodage des anciennes lignes ; `TRUE` ajoute le marqueur signé. Le Broker transmet au ticket proxy l'acteur, le compte, le droit et l'instantané normalisé de la liste ; le proxy ne fait confiance ni au client SSH ni à une destination non présente dans cette liste.

### Comptes Kubernetes (ADR-0238)

`services/vault/password-vault/migrations/023_kubernetes_accounts.sql` ajoute à `privileged_accounts` une colonne `kubernetes` (JSONB) : l'autorité et le nom du cluster, le namespace, le pod (`pod`) ou les étiquettes de ceux au choix (`podSelector`, l'un ou l'autre, contrôlé par le Vault à l'écriture et à la lecture), le conteneur, le shell, et l'accès au nœud, refusé par défaut. Elle est exigée pour ce protocole et `NULL` pour les autres. Le jeton est chiffré comme tout secret. Les comptes existants ne changent pas.

Aucune table nouvelle côté enregistrement : une ligne tapée dans un pod est une entrée de `session_command_entries`, comme en SSH.

### Comptes de base de données (ADR-0237)

`services/vault/password-vault/migrations/018_database_accounts.sql` ajoute à `privileged_accounts` les colonnes `database_name` (63 octets au plus, obligatoire pour `postgresql`, vide sinon) et `database_mode` (`read_only` par défaut, ou `read_write`), et permet l'épinglage TLS à ce protocole. Les comptes existants ne changent pas. `019_mysql_accounts.sql` ajoute le protocole `mysql`, pour MySQL comme pour MariaDB : même épinglage, même mode, un nom de base de 64 caractères au plus. `020_redis_accounts.sql` ajoute le protocole `redis`, pour Redis comme pour Valkey : la base y est un numéro. `021_mongodb_accounts.sql` ajoute le protocole `mongodb` : un nom de 63 octets au plus, sans les caractères que MongoDB refuse. `022_sqlserver_accounts.sql` ajoute le protocole `sqlserver` : un nom de 128 caractères au plus.

`025_database_identity.sql` ajoute `database_identity` (`shared` par défaut, ou `per_session`) et `database_profile` (ADR-0240). Un compte `per_session` est `postgresql` et nomme un profil de 1 à 63 octets ; un compte `shared` n'en a pas. Les comptes existants ne changent pas.

`026_session_accounts.sql` crée `vault_session_accounts` : une ligne par compte créé sur une base pour une session (ADR-0240). Elle est écrite **avant** le compte, et supprimée quand la base a confirmé son absence et que l'audit l'a su.

| Colonne | Contenu |
|---|---|
| `role` | Nom du compte sur la base, clé primaire : `ob_` et 32 chiffres hexadécimaux |
| `account_id`, `session_id`, `operator_id`, `profile` | Créateur (clé étrangère), session, opérateur, et profil du jour de la création |
| `state` | `creating`, `active`, `removing`, ou `removed` tant que l'audit n'a pas l'événement |
| `ends_at`, `next_attempt_at` | Fin de la session ; prochain passage du balayage |
| `removing_since`, `attempts`, `last_error`, `alerted_at` | Suivi d'une suppression ; `last_error` est un code fermé |

Aucun mot de passe n'y entre. La même migration ajoute à `vault_scope_grants` `operator_id`, `session_ends_at` et `session_ended` : une session finie ne peut plus rien créer.

### Cibles déclarées dans Kubernetes (ADR-0242)

`services/vault/password-vault/migrations/027_target_declarations.sql` crée deux tables. Une déclaration n'est pas un compte : rien de ce qui suit n'est lu à l'ouverture d'une session.

| Colonne de `vault_target_declarations` | Contenu |
|---|---|
| `namespace`, `name` | Clé primaire : où et sous quel nom l'équipe l'a écrite |
| `digest`, `content`, `problem` | Empreinte SHA-256 de ce qu'elle dit, son contenu relu par le Vault, ou le code de ce qui la fait refuser (le contenu est alors vide) |
| `gone` | Elle a disparu de l'espace ; la ligne reste tant qu'une décision la concerne |
| `account_id`, `adopted_digest` | Compte adopté (clé étrangère), et ce qui avait été lu alors |
| `dismissed_digest` | Ce qui a été écarté ; un autre contenu la représente |
| `changed_at` | Dernier changement |

`vault_target_namespaces` garde, par espace, sa dernière lecture complète (`read_at`) et ce qui l'empêche depuis (`problem`). L'état affiché (proposée, écartée, adoptée, refusée, sans déclaration) se déduit de ces colonnes ; aucune ne le contient. L'adoption verrouille la ligne et écrit le compte dans la même transaction.

Le Command Recorder n'a **pas de nouvelle table** : une requête et son issue sont deux entrées de `session_command_entries`, scellées et chaînées comme les autres. Leur type (`statement` ou `outcome`) est dans le contenu chiffré, donc couvert par la chaîne d'intégrité.

### Sites et agents (ADR-0250)

`services/proxy/agent-control/migrations/001_*.sql`, dans la base d'Agent Control. **Ni secret, ni compte, ni clé privée.**

| Table | Contenu |
|---|---|
| `agent_sites` | Nom (clé primaire), description, qui l'a déclaré et quand |
| `agents` | Site, nom, `key_sha256` (empreinte de la clé publique, vide avant l'enrôlement), `token_sha256` et son échéance (vide une fois servi), enrôlement, révocation. Un nom est unique parmi les agents non révoqués d'un site ; une empreinte l'est pour toujours. |
| `agent_control_instances` | Les instances en marche et leur dernier signe |
| `agent_presence` | Par instance et par agent : liaisons en attente, tunnels, version, architecture |
| `agent_site_outages` | Migration 002 : les sites sans agent connecté, depuis quand, et si l'alerte est partie. Une instance à la fois la dit : la ligne est tenue pendant l'écriture à l'audit. |

`agent_control_instances` et `agent_presence` se réécrivent toutes les 5 secondes : elles disent l'état, pas l'histoire, qui est dans l'audit. Côté Vault, la migration 028 ajoute `privileged_accounts.site` et remplace l'unicité `(target_host, name)` par `(site, target_host, name)`.

### Hôtes surveillés (ADR-0251)

`services/recording-audit/host-telemetry/migrations/001_hosts_and_events.sql`, `002_login_origin.sql` et `003_accounts_keys_files.sql`, dans la base de Host Telemetry. Ni secret, ni preuve ; **des données personnelles**, effacées à leur terme.

| Table | Contenu |
|---|---|
| `monitored_hosts` | Nom, site, adresses, empreinte de la clé de l'agent, jeton haché et son échéance, révocation. Et où en est l'agent : dernier numéro, empreinte du dernier lot, dernier signe, ce qu'il peut encore envoyer |
| `host_events` | Une ligne par événement. Partitionnée par jour de **réception**, `host_events_AAAAMMJJ`, l'heure de l'hôte étant celle de l'agent. Une partition passée son terme est retirée entière. Depuis 002, `origin` et `origin_reason` d'une connexion, et `asked_at`, quand le Session Broker a été interrogé. Depuis 003, `uid`, `watch`, et `file` : ce que le système dit d'un fichier, jamais son contenu |
| `host_alerts` | Ce qui est à dire à l'audit, et quand cela l'a été ; `count` connexions hors du bastion en une alerte. L'audit ne répond pas : elles attendent ici |

### Politique de commande (ADR-0228)

`services/vault/password-vault/migrations/017_command_policy.sql` ajoute à `privileged_accounts` la colonne `command_policy`, par exemple `{"rules": [{"command": "systemctl stop", "outcome": "deny"}], "otherwise": "allow"}`. Le défaut ne change rien aux comptes existants. La base borne la forme et le nombre de règles ; le Vault valide le reste à l'écriture et à la lecture (`pkg/cmdpolicy`). La politique appliquée à une connexion n'est pas copiée en base : son empreinte est dans l'événement `session.connect`.

### Revue d'un break-glass accordé (ADR-0193)

`services/access/session-broker/migrations/010_breakglass_review.sql` : quatre colonnes additives, sous le MAC de la ligne (ADR-0116) en **fin facultative** de la forme canonique — une ligne sans dette s'encode exactement comme avant, aucune n'est ré-attestée. La dette est écrite par la comparaison-échange de l'approbation, ou par l'insertion d'un break-glass accordé sans approbation ; la revue, par sa propre comparaison-échange (`reviewed_at IS NULL`), une seule fois.

```sql
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS breakglass_review_owed BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS reviewed_by TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS reviewed_at TIMESTAMPTZ;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS review_outcome TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS sessions_breakglass_review_due_idx ON sessions (id)
  WHERE breakglass_review_owed AND reviewed_at IS NULL;
```

`services/access/session-broker/migrations/011_breakglass_review_overdue.sql` (ADR-0193 §7) : la **comptabilité de l'alerte de retard**, comme `expiry_audited` (ADR-0034). Une réplique réclame l'alerte d'une session (`breakglass_review_overdue_at`) dans une transaction (`FOR UPDATE SKIP LOCKED`) : une seule la réclame. Elle l'écrit à l'audit, puis la note (`breakglass_review_overdue_audited`). Une alerte réclamée et pas encore écrite est reprise par n'importe quelle réplique après la grâce du balayage (30 s). Ces deux colonnes n'accordent rien et ne sont pas sous le MAC. Une ligne qui ne se vérifie pas est réclamée sans rien à écrire, et journalisée : une dette forgée ne déclenche pas d'alerte et ne reste pas en tête de la file. Quelqu'un qui écrit en base peut faire taire une alerte en posant ces colonnes, mais la dette, sous le MAC, reste dans la file.

```sql
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS breakglass_review_overdue_at TIMESTAMPTZ;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS breakglass_review_overdue_audited BOOLEAN NOT NULL DEFAULT FALSE;
CREATE INDEX IF NOT EXISTS sessions_breakglass_review_overdue_unaudited_idx
  ON sessions (breakglass_review_overdue_at, id)
  WHERE breakglass_review_overdue_at IS NOT NULL AND NOT breakglass_review_overdue_audited;
```

### Connexion fédérée OIDC (ADR-0035)

`services/access/authentication/migrations/002_oidc.sql` donne à `users` les colonnes du §3 (`identity_source`, `external_subject` — ici `TEXT NOT NULL DEFAULT ''` plutôt que `NULL`, avec un index unique partiel sur `(identity_source, external_subject)` quand le sujet n'est pas vide) et ajoute les connexions en cours :

```sql
CREATE TABLE IF NOT EXISTS oidc_login_attempts (
    state       TEXT PRIMARY KEY,   -- aléatoire, 32 octets ; pris une fois (DELETE … RETURNING)
    verifier    TEXT NOT NULL,      -- le code_verifier PKCE
    nonce       TEXT NOT NULL,      -- comparé au nonce du jeton d'identité
    expires_at  TIMESTAMPTZ NOT NULL -- 10 minutes après le début
);
```

La migration `025` ajoute `browser_challenge` (ADR-0243) : l'empreinte SHA-256 du secret que garde l'onglet, jamais le secret ; vide pour une connexion commencée sans page.

La migration `026` ajoute `saml_logins` (ADR-0243) : ce qu'une assertion SAML vérifiée a dit, entre la réponse du fournisseur et la page qui finit la connexion. La demande SAML elle-même est une ligne de `oidc_login_attempts`, sans `verifier` ni `nonce`.

```sql
CREATE TABLE IF NOT EXISTS saml_logins (
    code_hash BYTEA PRIMARY KEY,      -- SHA-256 du code ; pris une fois (DELETE … RETURNING)
    provider TEXT NOT NULL, application TEXT NOT NULL,
    browser_challenge TEXT NOT NULL,  -- l'empreinte du secret de l'onglet
    subject TEXT NOT NULL, display_name TEXT NOT NULL, roles TEXT[] NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL   -- une minute
);
```

Ni la réponse du fournisseur ni ses groupes ne sont gardés. Une ligne jamais reprise est effacée une heure après sa fin, à la connexion SAML suivante.

La migration `027` ajoute SCIM (ADR-0244) : les personnes qu'un fournisseur annonce, qui ne sont pas des comptes, et l'empreinte de ses secrets.

```sql
CREATE TABLE IF NOT EXISTS scim_persons (
    id TEXT PRIMARY KEY, provider TEXT NOT NULL,
    external_id TEXT NOT NULL,        -- ce que le fournisseur signe de la personne ; unique par fournisseur
    user_name TEXT NOT NULL,          -- unique par fournisseur, sans casse, hors personnes supprimées
    display_name TEXT NOT NULL, active BOOLEAN NOT NULL,
    created_at TIMESTAMPTZ, updated_at TIMESTAMPTZ,
    deleted_at TIMESTAMPTZ            -- la marque d'une personne supprimée : elle reste refusée
);
CREATE TABLE IF NOT EXISTS scim_tokens (
    id TEXT PRIMARY KEY, provider TEXT NOT NULL,
    token_hash BYTEA NOT NULL UNIQUE, -- SHA-256 du secret, jamais le secret
    created_at TIMESTAMPTZ, expires_at TIMESTAMPTZ, revoked_at TIMESTAMPTZ,
    expiry_told BOOLEAN NOT NULL      -- l'alerte des 30 jours est partie
);
ALTER TABLE users ADD COLUMN IF NOT EXISTS announced_id TEXT NOT NULL DEFAULT ''; -- l'external_id signé à la dernière connexion
```

Un compte est relié à une personne par `announced_id`, posé à la connexion ; tant qu'il est vide, par `external_subject`. Un changement de personne et une connexion du même fournisseur s'excluent (verrou consultatif `scim:<fournisseur>`).

La migration `028` ajoute les groupes et la garde de masse (ADR-0244 b) :

```sql
CREATE TABLE IF NOT EXISTS scim_groups (
    id TEXT PRIMARY KEY, provider TEXT NOT NULL,
    external_id TEXT NOT NULL,        -- '' si le fournisseur n'en donne pas ; sinon unique par fournisseur
    display_name TEXT NOT NULL,       -- unique par fournisseur, sans casse, parmi les groupes sans external_id
    created_at TIMESTAMPTZ, updated_at TIMESTAMPTZ
);
CREATE TABLE IF NOT EXISTS scim_members (group_id TEXT, person_id TEXT, PRIMARY KEY (group_id, person_id));
CREATE TABLE IF NOT EXISTS scim_withheld_roles ( -- rôles perdus il y a moins de 15 minutes : une connexion ne les rend pas
    provider TEXT, external_id TEXT, role TEXT, until TIMESTAMPTZ, PRIMARY KEY (provider, external_id, role)
);
CREATE TABLE IF NOT EXISTS scim_guards (
    provider TEXT PRIMARY KEY,
    held_at TIMESTAMPTZ,              -- des coupures attendent un administrateur depuis
    told_at TIMESTAMPTZ, confirmed_until TIMESTAMPTZ
);
ALTER TABLE users ADD COLUMN IF NOT EXISTS scim_cut_at TIMESTAMPTZ; -- la dernière fois que SCIM a retiré tous ses rôles
```

La migration `029` ajoute `scim_tokens.last_used_at TIMESTAMPTZ` : la dernière requête faite avec ce secret, écrite une fois par minute au plus (ADR-0244 c).

La migration `030` ajoute `scim_tokens.refused_at TIMESTAMPTZ`, de même pour un secret révoqué ou fini qui sert encore, et le silence déjà dit d'un fournisseur (ADR-0252) :

```sql
CREATE TABLE IF NOT EXISTS scim_silences (
    provider TEXT PRIMARY KEY,
    reason TEXT NOT NULL,             -- no_request, secret_refused ou no_secret
    since TIMESTAMPTZ,                -- sa dernière requête au secret valable ; vide : il n'a jamais appelé
    told_at TIMESTAMPTZ NOT NULL
);
```

La ligne disparaît à la requête valable suivante.

Aucun rôle ne se lit dans ces tables : un groupe ne sert qu'à savoir ce que perd qui le quitte.

Un compte OIDC a `password_hash` vide (la connexion locale le refuse) et s'appelle `oidc:<sub>`.

### Second facteur (ADR-0062)

`services/access/authentication/migrations/003_mfa.sql` — ce qui existe à la place de `mfa_factors` (§ ci-dessous, cible) pour TOTP :

```sql
ALTER TABLE users ADD COLUMN IF NOT EXISTS totp_secret_enc BYTEA;                 -- AES-256-GCM sous MFA_SECRET_KEY_HEX, lié à users.id ; NULL : pas enrôlé
ALTER TABLE users ADD COLUMN IF NOT EXISTS totp_last_step BIGINT NOT NULL DEFAULT 0; -- un code ne sert qu'une fois (compare-échange)
CREATE TABLE IF NOT EXISTS mfa_challenges (       -- le second temps d'une connexion : 5 min, 5 essais
    challenge_hash BYTEA PRIMARY KEY,              -- SHA-256 du défi, jamais le défi
    user_id TEXT NOT NULL, roles TEXT[] NOT NULL DEFAULT '{}',
    kind TEXT NOT NULL CHECK (kind IN ('required', 'enrollment_required')),
    login_source TEXT NOT NULL, login_name TEXT NOT NULL,
    pending_secret_enc BYTEA, enrollment_code_hash BYTEA,
    attempts INTEGER NOT NULL DEFAULT 0, expires_at TIMESTAMPTZ NOT NULL);
CREATE TABLE IF NOT EXISTS mfa_enrollment_codes ( -- émis par admin-cli : 24 h, usage unique, par empreinte
    login_source TEXT NOT NULL, login_name TEXT NOT NULL, code_hash BYTEA NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (login_source, login_name));
```

### Clés de sécurité WebAuthn (ADR-0065)

`services/access/authentication/migrations/004_webauthn.sql` :

```sql
ALTER TABLE mfa_challenges ADD COLUMN IF NOT EXISTS webauthn_session BYTEA;  -- la cérémonie en cours d'un défi
CREATE TABLE IF NOT EXISTS mfa_webauthn_credentials (    -- des clés publiques, pas des secrets
    credential_id BYTEA PRIMARY KEY, user_id TEXT NOT NULL,
    credential BYTEA NOT NULL,                            -- clé publique, drapeaux, AAGUID, tels que go-webauthn les garde
    sign_count BIGINT NOT NULL DEFAULT 0, created_at TIMESTAMPTZ NOT NULL DEFAULT now());
CREATE INDEX IF NOT EXISTS mfa_webauthn_credentials_user_idx ON mfa_webauthn_credentials (user_id);
```

`005_webauthn_last_used.sql` (ADR-0066) ajoute `last_used_at TIMESTAMPTZ` : la dernière connexion signée par la clé, pour qu'un administrateur sache laquelle révoquer.

`013_login_failures.sql` (ADR-0181) : les échecs de connexion par identifiant saisi, qu'un compte existe ou non, partagés par les réplicas.

```sql
CREATE TABLE IF NOT EXISTS login_failures (
    identifier_mac    BYTEA PRIMARY KEY,     -- HMAC-SHA256(source, identifiant normalisé), jamais l'identifiant
    failures          INTEGER NOT NULL,      -- les échecs de la fenêtre en cours
    window_started_at TIMESTAMPTZ NOT NULL,
    locked_until      TIMESTAMPTZ);          -- la fin du verrou ; NULL ou passé : pas de verrou
CREATE INDEX IF NOT EXISTS login_failures_window_idx ON login_failures (window_started_at);
```

Un échec s'ajoute en une seule instruction (`INSERT … ON CONFLICT DO UPDATE`), qui recommence le compte à 1 quand la fenêtre est passée. Le verrou est posé par une seconde instruction, gardée par le compte et par l'absence d'un verrou en cours : deux réplicas qui atteignent le seuil ensemble ne posent qu'un verrou, et n'écrivent qu'un événement d'audit. Chaque réplica purge toutes les 5 minutes les lignes dont la fenêtre est passée et qui ne sont pas verrouillées. Une connexion réussie supprime la ligne de son identifiant.

`015_passkeys.sql` (ADR-0176) : chaque clé WebAuthn dit son genre et ses drapeaux de sauvegarde, et les connexions par passkey en cours ont leur table.

```sql
ALTER TABLE mfa_webauthn_credentials ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'security-key';
ALTER TABLE mfa_webauthn_credentials ADD CONSTRAINT mfa_webauthn_credentials_kind_check
    CHECK (kind IN ('security-key', 'passkey'));      -- une clé d'avant : second facteur seulement
ALTER TABLE mfa_webauthn_credentials ADD COLUMN IF NOT EXISTS backup_eligible BOOLEAN NOT NULL DEFAULT false; -- BE, fixé à l'enrôlement
ALTER TABLE mfa_webauthn_credentials ADD COLUMN IF NOT EXISTS backed_up BOOLEAN NOT NULL DEFAULT false;       -- BS, relu à chaque connexion
CREATE TABLE IF NOT EXISTS passkey_challenges (
    challenge_hash BYTEA PRIMARY KEY,   -- SHA-256 du défi, jamais le défi
    session        BYTEA NOT NULL,      -- la cérémonie attendue (go-webauthn), liée à aucun compte
    expires_at     TIMESTAMPTZ NOT NULL);
CREATE INDEX IF NOT EXISTS passkey_challenges_expires_idx ON passkey_challenges (expires_at);
```

Un défi s'ajoute en une instruction (`INSERT … SELECT … WHERE (SELECT count(*) … vivants) < 10000`), après la purge des expirés : les réplicas partagent le plafond. Il se prend par `DELETE … RETURNING` : de deux réponses au même instant, une seule le trouve ; un défi expiré est pris quand même, et refusé. Une passkey se cherche par son seul `credential_id` (déjà unique, ADR-0065).

`014_recovery_codes.sql` (ADR-0177) : les codes de récupération, par empreinte. Le défi d'une preuve de génération est une ligne de `mfa_challenges` de type `recovery_codes`.

```sql
CREATE TABLE IF NOT EXISTS mfa_recovery_codes (
    user_id    TEXT NOT NULL,
    code_hash  BYTEA NOT NULL,              -- HMAC-SHA256(user_id, code normalisé) sous une clé HKDF de MFA_SECRET_KEY_HEX
    created_at TIMESTAMPTZ NOT NULL,        -- la génération de la série
    used_at    TIMESTAMPTZ,                 -- NULL : encore valable
    PRIMARY KEY (user_id, code_hash));
ALTER TABLE mfa_challenges DROP CONSTRAINT IF EXISTS mfa_challenges_kind_check;
ALTER TABLE mfa_challenges ADD CONSTRAINT mfa_challenges_kind_check
    CHECK (kind IN ('required', 'enrollment_required', 'recovery_codes'));
```

Une génération remplace la série dans une transaction (suppression, puis insertion des dix). Un code se consomme par `UPDATE … SET used_at = $3 WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL` : deux connexions au même instant n'en usent qu'une. La réinitialisation du second facteur (`mfa reset`) supprime les lignes du compte, que la fonction soit active ou non.

`016_trusted_devices.sql` (ADR-0178) : les profils de navigateur auxquels le titulaire a accordé une dispense MFA temporaire. Le jeton brut ne traverse jamais la base ; seul son SHA-256 est stocké. L'identifiant de révocation est un aléa distinct de 128 bits, préfixé `t_` et encodé base64url. L'expiration est absolue et n'est jamais repoussée à l'usage.

```sql
CREATE TABLE IF NOT EXISTS trusted_devices (
    id            BYTEA PRIMARY KEY CHECK (octet_length(id) = 16),
    user_id       TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash    BYTEA NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    name          TEXT NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL,
    expires_at    TIMESTAMPTZ NOT NULL CHECK (expires_at > created_at),
    last_used_at  TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS trusted_devices_user_created_idx ON trusted_devices (user_id, created_at, id);
CREATE INDEX IF NOT EXISTS trusted_devices_expiry_idx ON trusted_devices (expires_at);
```

La création tient un verrou consultatif par compte, insère le nouvel appareil puis évince les plus anciens au-delà de dix. La validation est un `UPDATE … RETURNING` atomique lié au compte et à une expiration encore future. Le listing ne retourne jamais le hash. Le retrait et le reset sont bornés par `user_id`.

`012_device_names.sql` (ADR-0175) ajoute `name TEXT NOT NULL DEFAULT ''` : le nom que le titulaire donne à sa clé, à l'enrôlement ou par `PATCH /auth/me/devices/{id}`. Une connexion ne le touche pas (elle n'écrit que `credential`, `sign_count` et `last_used_at`). Le nom ne décide rien : aucune requête ne le lit pour autoriser. Le titulaire désigne une clé par un identifiant opaque (`k_` et 22 caractères base64url, une empreinte SHA-256 de `credential_id`), jamais par `credential_id` lui-même.

`services/access/authentication/migrations/007_identity_provider_bindings.sql` (ADR-0078) : l'émetteur de chaque fournisseur OIDC, retenu à son premier démarrage. Lue et écrite au démarrage seulement, dans une transaction qui tient les lignes (`SELECT … FOR UPDATE`) : deux réplicas qui démarrent ensemble en retiennent un seul. Une ligne ne change que sur un changement déclaré, écrit à l'audit avant.

```sql
CREATE TABLE IF NOT EXISTS identity_provider_bindings (
    provider  TEXT PRIMARY KEY,                 -- l'id du fichier ; '' pour les variables OIDC_*
    issuer    TEXT NOT NULL,                    -- exactement, comme OIDC_ISSUER (ADR-0035)
    bound_at  TIMESTAMPTZ NOT NULL DEFAULT now());
```

### Step-up MFA des actions de session (ADR-0097)

`008_mfa_action_grants.sql` et `009_mfa_action_challenges.sql` : les défis et preuves MFA des actions privilégiées sont séparés des défis de connexion. Les valeurs aléatoires ne sont jamais stockées, seules leurs empreintes SHA-256 ; le contexte immuable lie utilisateur, session, compte, protocole et action. Un défi expire après 2 minutes et 5 échecs le détruisent ; un grant expire après 30 secondes et sa consommation est atomique entre réplicas.

```sql
CREATE TABLE mfa_action_grants (
    grant_hash BYTEA PRIMARY KEY CHECK (octet_length(grant_hash) = 32),
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    session_id TEXT NOT NULL, account_id TEXT NOT NULL,
    protocol TEXT NOT NULL CHECK (protocol IN ('ssh', 'vnc', 'rdp')),
    action TEXT NOT NULL CHECK (action IN ('secret:inject', 'secret:paste', 'session:observe', 'session:takeover')),  -- migration 022
    expires_at TIMESTAMPTZ NOT NULL, consumed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now());
CREATE TABLE mfa_action_challenges (
    challenge_hash BYTEA PRIMARY KEY CHECK (octet_length(challenge_hash) = 32),
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    session_id TEXT NOT NULL, account_id TEXT NOT NULL,
    protocol TEXT NOT NULL, action TEXT NOT NULL,
    target TEXT NOT NULL DEFAULT '', request_digest TEXT NOT NULL DEFAULT '',  -- migration 021
    -- soit une action de session (session, compte, protocole), soit un geste sur un compte (target, request_digest)
    factors TEXT[] NOT NULL, webauthn_session BYTEA,
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    expires_at TIMESTAMPTZ NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT now());
```

La migration `021_user_administration.sql` admet `session:observe`, qui manquait, et les gestes d'administration des comptes (ADR-0229 §9) : ceux-ci n'ont jamais de grant. La migration `022_takeover_step_up.sql` admet `session:takeover` (ADR-0206), que le service refusait aussi. La migration `023_policy_withdrawal_step_up.sql` admet `authz:policy:withdraw` (ADR-0231), sous la forme des gestes de comptes : une cible et une empreinte, jamais de grant. La migration `024_policy_creation_step_up.sql` admet de même `authz:policy:create` (ADR-0232).

La vérification TOTP avance `totp_last_step` par compare-échange ; WebAuthn réutilise le vérificateur RP/origin existant. Aucun jeton de connexion n'est émis par ce parcours.

### File des alertes à pousser (ADR-0057)

`services/recording-audit/audit-service/migrations/002_alert_outbox.sql` : les alertes qui attendent d'être poussées (ADR-0045), pour qu'un redémarrage de l'Audit Service ne les perde pas. Une ligne par événement ; 256 au plus (borne tenue par le service) ; la ligne disparaît une fois l'alerte livrée ou abandonnée. Le corps est ce que la chaîne contient déjà, sans secret ; la signature est faite à chaque tentative, sa clé n'est pas en base.

```sql
CREATE TABLE IF NOT EXISTS alert_outbox (
    event_id   TEXT PRIMARY KEY,                      -- l'événement de la chaîne : une alerte n'est gardée qu'une fois
    action     TEXT NOT NULL,
    body       BYTEA NOT NULL,
    attempt    INTEGER NOT NULL,                      -- la tentative à venir, de 1 à 5
    due_at     TIMESTAMPTZ NOT NULL,                  -- son heure
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_alert_outbox_due ON alert_outbox (due_at);
```

### Événements renvoyés (ADR-0247)

`services/recording-audit/audit-service/migrations/009_audit_event_requests.sql` : quel événement a écrit chaque envoi identifié, une ligne par envoi, écrite dans la transaction de l'événement. Sans l'identifiant, un émetteur n'y laisse rien. La table n'est pas signée et n'acquitte rien seule : un renvoi n'est accepté que si l'événement signé porte le même identifiant, le même émetteur et le même contenu. Les lignes ne sont pas effacées.

```sql
CREATE TABLE IF NOT EXISTS audit_event_requests (
    emitter        TEXT NOT NULL,        -- le service du certificat (ADR-0027)
    request_id     TEXT NOT NULL,        -- 32 chiffres hexadécimaux, tirés par l'émetteur
    audit_event_id TEXT NOT NULL,        -- absent d'audit_events une fois l'événement archivé (ADR-0032)
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (emitter, request_id)
);
```

### Curseur de l'export vers un SIEM (ADR-0227)

`services/recording-audit/audit-service/migrations/008_audit_export_cursor.sql` : jusqu'où chaque série est allée, une ligne par série. Les événements ne sont pas recopiés : `audit_events` est la file. La ligne n'avance que si elle porte encore le numéro que le service y a laissé.

```sql
CREATE TABLE IF NOT EXISTS audit_export_cursor (
    name               TEXT PRIMARY KEY,
    sequence           BIGINT NOT NULL CHECK (sequence >= 0),
    event_id           TEXT NOT NULL,             -- '' avant le premier événement de la chaîne
    event_hash         BYTEA,
    event_hash_version INTEGER NOT NULL,
    announced_host     TEXT NOT NULL DEFAULT '',  -- l'hôte pour lequel audit.export_started a été écrit
    active             BOOLEAN NOT NULL DEFAULT TRUE,
    failing_since      TIMESTAMPTZ,
    reported_reason    TEXT NOT NULL DEFAULT '',  -- celui d'audit.export_failing, '' s'il n'est pas écrit
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

### File de détection et occurrences d’alertes de session (ADR-0117/0122)

`services/recording-audit/audit-service/migrations/005_session_alert_detection_outbox.sql` (migration 005, livrée par la PR #297) sépare le travail de détection de `alert_outbox` (webhooks ADR-0057). La migration 006 `services/recording-audit/audit-service/migrations/006_session_alerts_projection.sql` ajoute la projection et les clés étrangères qui retiennent la preuve source tant que le traitement ou l’acquittement la référence :

- `session_alert_detection_outbox` conserve uniquement `source_event_id`, la version du catalogue, le nombre de tentatives, la prochaine échéance et un code d’erreur interne borné. La FK ajoutée en migration 006 vers `audit_events` empêche l’archivage d’un événement source tant que sa détection n’est pas terminée.
- `session_alerts` est créée en migration 006 comme projection métier distincte de la preuve source : règle/version, identifiant source, session, sévérité, statut, résumé borné, dates, révision et champs d’acquittement. L’unicité `(source_event_id, rule_id)` rend la projection idempotente. Les trois champs d’acquittement sont tous nuls ou tous renseignés. Leur passage à l’état renseigné, la révision et l’événement signé `session.alert.acknowledged` sont commis dans la même transaction PostgreSQL ; aucun DDL supplémentaire n’est requis pour l’acquittement.
- La limite de 4 096 éléments est vérifiée dans la transaction d’insertion ; si elle est atteinte, l’événement source candidat n’est pas ajouté. Le verrou consultatif PostgreSQL sérialise le contrôle de capacité entre réplicas.
- Le worker vérifie la fin de la chaîne et la signature de l’événement avant de l’interpréter (ADR-0249). L’insertion de `session.alert.detected`, de la projection et la suppression de l’outbox forment une transaction ; une reprise ne peut donc pas laisser une demi-alerte. Une erreur conserve l’élément et applique un délai de reprise borné.

Catalogue v1 activé uniquement pour les couples authentifiés déjà émis : `session-broker/session.breakglass_requested`, `ssh-proxy/session.secret_injection_failed` et `rdp-vnc-proxy/session.secret_injection_failed`. Les sévérités sont fixées côté serveur (`high`). Aucun contenu de credential, presse-papiers, commande brute ou détail d’injection n’est copié dans la projection. Les lectures internes mTLS de liste, résumé et détail sont servies par l’Audit Service à la seule identité `api-gateway`. La Gateway expose les trois lectures après vérification Authorization de `session-alerts:read` sur `session-alerts:all` ou `session-alerts:{id}` et l’acquittement après vérification `session-alerts:acknowledge` sur l’occurrence exacte. L’événement `session.alert.acknowledged` et la projection sont mis à jour atomiquement. L’Admin UI consomme les routes Gateway, affiche les compteurs et la file filtrable/paginée, et acquitte avec la révision attendue après confirmation ; elle n'accède jamais directement à l'Audit Service ni aux sessions associées sans permission propre.

```mermaid
flowchart LR
    E[Événement source signé] --> T[(audit_events + detection_outbox<br/>transaction atomique)]
    T --> W[Worker : vérification de chaîne + catalogue versionné]
    W -->|règle reconnue| C[(session_alerts + session.alert.detected<br/>transaction atomique)]
    W -->|aucune règle| D[Suppression de l'élément non applicable]
    W -->|erreur| R[Outbox conservée + reprise différée]
```

### Expiration des sessions (ADR-0034)

`services/access/session-broker/migrations/002_session_expiry.sql` — la première migration numérotée après `001_init.sql` — ajoute à `sessions` :

```sql
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS expired_at TIMESTAMPTZ;                       -- quand le balayage l'a marquée expired
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS expiry_audited BOOLEAN NOT NULL DEFAULT TRUE;  -- FALSE tant que session.expire reste à écrire
CREATE INDEX IF NOT EXISTS sessions_expiry_to_audit_idx ON sessions (expired_at) WHERE status = 'expired' AND NOT expiry_audited;
CREATE INDEX IF NOT EXISTS sessions_expiring_idx ON sessions (expires_at) WHERE status IN ('active', 'pending_approval');
```

Le statut `expired`, prévu au `CHECK` du §3, est maintenant **écrit** en base par le balayage du Broker, et plus seulement calculé à la lecture.

### Version du schéma (ADR-0030)

Chaque service porte son schéma en migrations numérotées (`services/<domaine>/<service>/migrations/NNN_nom.sql`), appliquées au démarrage par `pkg/migrate`, et en garde la trace dans une table créée par `pkg/migrate` lui-même :

```sql
CREATE TABLE IF NOT EXISTS schema_migrations (
    component  TEXT        NOT NULL,   -- api-gateway, authentication, authorization, session-broker, workflow-service, password-vault, audit-service, command-recorder, video-recorder
    version    INTEGER     NOT NULL,   -- NNN du fichier
    name       TEXT        NOT NULL,   -- nom du fichier, ex. 001_init.sql
    checksum   BYTEA       NOT NULL,   -- SHA-256 du texte appliqué : un fichier modifié ensuite est refusé
    applied_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (component, version)
);
```

La clé inclut le service parce qu'une même base peut en porter plusieurs (c'est le cas en développement et en test). `001_init.sql` est figé tel qu'il était à ADR-0030 : il est idempotent et met à niveau les bases d'avant ; tout changement ultérieur est un nouveau fichier.

### Snippets SSH personnels (ADR-0203)

La migration `services/access/api-gateway/migrations/001_snippets.sql` crée la table `snippets` dans la base dédiée `api_gateway`. Chaque ligne appartient à l'identifiant utilisateur vérifié par la Gateway ; aucune clé étrangère vers la base Authentication n'est créée. L'index (`owner_id, created_at DESC, id`) sert les bibliothèques personnelles. Le quota de 50 créations par propriétaire est protégé entre réplicas par un verrou consultatif PostgreSQL transactionnel ; les contraintes SQL réappliquent les limites d'octets et le refus des caractères de contrôle même en cas d'import direct. Le texte est du contenu terminal brut, jamais du HTML.

## 4. Rationale des choix clés

| Choix | Pourquoi |
|---|---|
| `vault_secrets` versionné plutôt qu'un champ mutable sur `privileged_accounts` | Conserve l'historique de rotation (obligatoire pour l'audit) tout en gardant une requête O(1) de la version courante via l'index partiel `idx_vault_secrets_current`. |
| ~~`audit_events` partitionné par mois~~ | ~~Le volume d'audit croît en continu et sans purge (Full Auditability) ; le partitionnement garde les index performants et simplifie une politique de rétention/archivage par partition entière plutôt que par ligne.~~ **Écarté par ADR-0031** : retirer une partition casse la chaîne comme retirer des lignes, et le partitionnement coûte (mesures dans l'ADR). La rétention passe par un point de contrôle ancré (ADR-0032), sans partitionnement : les mois archivés sont **supprimés** d'`audit_events`, qui ne garde que la rétention configurée ; le point de contrôle, hors de la base, dit d'où la chaîne repart. |
| Chaînage `prev_hash` → `hash` | Rend une falsification rétroactive détectable sans dépendre uniquement des permissions applicatives — défense en profondeur sur l'invariant d'audit. **Depuis ADR-0026**, le hash (format 2) encadre chaque champ par sa longueur, après une étiquette de domaine : déplacer des octets d'un champ au voisin est une modification détectée ; les lignes antérieures (format 1, champs concaténés) se vérifient toujours mais restent sensibles à ce déplacement ; une version ne recule jamais dans la chaîne. ~~**Limite** : la chaîne n'a pas de clé~~ — **depuis ADR-0027**, le format 3 est un HMAC-SHA256 sous une clé tenue hors de la base : sans elle, une fin de chaîne recalculée ne se vérifie pas. Il reste qu'une chaîne **entièrement** réécrite dans un format sans clé (1 ou 2) ne se contredit pas elle-même : c'est l'ancrage hors de la base (ADR-0028) qui la trahit : une ancre (identifiant et hash du dernier événement écrit, sous HMAC) est ajoutée périodiquement à un fichier **hors de la base** — volontairement pas une table : la base ne doit avoir aucun pouvoir sur ce qui la contredit. |
| `connection_ticket_hash` et non le ticket lui-même | Le Session Broker ne doit pouvoir vérifier qu'un ticket a été émis, jamais le rejouer — cohérent avec ADR-0003. |
| Clé étrangère `actor_id` nullable sur `audit_events` | Les actions systèmes (rotation planifiée par le Scheduler, expiration automatique) doivent être auditées même sans acteur humain. |

**Accès aux données** : chaque magasin est écrit en `database/sql` et SQL explicite, derrière un port de domaine. L'opportunité d'un ORM est analysée dans `docs/architecture/data-access-orm-analysis.md` (recommandation : pas d'ORM complet ; sqlc ou sqlx en option ; des migrations versionnées d'abord).

## 5. Extensions et tables hors périmètre immédiat

Les tables déjà livrées sont conservées ici comme référence du schéma réel ; les autres restent des extensions à détailler au moment de leur implémentation :

| Table (v0.0.1) | Service propriétaire | Objet |
|---|---|---|
| `snippets` | API Gateway | Snippets SSH personnels, propriété serveur, quota atomique et texte monoligne (ADR-0203) |
| `session_workflow_outbox` | Session Broker | Dispatch durable, loué et idempotent des demandes ordinaires vers Workflow (ADR-0138) |
| `session_shadow_audit_outbox` | Session Broker | Événements d'audit dus pour la réponse du titulaire et la fin, d'une observation (ADR-0205) ou d'une prise en main (ADR-0206), inscrits dans la transaction qui les enregistre |
| `session_reevaluations` | Session Broker | Échéance, bail et délai de grâce de la réévaluation des sessions ouvertes, et dette d'audit de leur coupure (ADR-0223) |
| `session_metadata_unattested` | Session Broker | Révisions signées d'une session pas encore attestées par l'Audit Service, pour les attester dans l'ordre après une panne (ADR-0234) |
| `session_reevaluation_requests` | Session Broker | Changements d'accès signalés, pour ne traiter chacun qu'une fois (ADR-0223 §4) |
| `audit_export_cursor` | Audit Service | Avancée de chaque série de l'export vers un SIEM (ADR-0227) |
| `authorization_access_changes`, `authentication_access_changes`, `password_vault_access_changes` | Authorization, Authentication, Password Vault | Outbox des changements à signaler au Session Broker (ADR-0223 §4) |
| `authentication_audit_owed` | Authentication | Événements d'audit dus pour une désactivation ou un retrait de rôles (ADR-0229 §10) |
| `authorization_audit_owed` | Authorization | Événements d'audit dus pour un `deny` créé (ADR-0225 §9) ou un `allow` retiré (ADR-0231) |
| `policies_conditional` | Authorization | Politiques `allow` avec des conditions d'horaire, de réseau ou de second facteur (ADR-0236 §17) |
| `policies_withdrawn` | Authorization | Politiques retirées, avec l'auteur, la date et le motif ; aucune décision ne la lit (ADR-0231 §8) |
| `directory_resyncs` | Authentication | Échéance de la relecture de chaque annuaire, et échec déjà signalé (ADR-0229 §12) |
| `scim_persons`, `scim_tokens`, `scim_groups`, `scim_members`, `scim_withheld_roles`, `scim_guards`, `scim_silences` | Authentication | Personnes et groupes annoncés par un fournisseur, empreinte de ses secrets SCIM, rôles retirés à l'instant, garde de masse (ADR-0244) ; silence déjà dit (ADR-0252) |
| `user_activation_codes` | Authentication | Empreinte du code d'activation d'un compte local, 24 h, une fois (ADR-0229 §8) |
| `approval_hierarchy_state`, `approver_hierarchy`, `workflow_requests`, `workflow_approvals`, `workflow_audit_outbox` | Workflow Service | Hiérarchie N+1, snapshot immuable, décisions optimistes, expiration et outbox d'audit (ADR-0138) |
| `notification_log` | Notification Service | Traçabilité des envois Slack/Teams/email |
| `mfa_factors` | MFA Service | Facteurs enrôlés par utilisateur (TOTP, WebAuthn, PKI) |
| `identity_provider_configs` | Connecteurs de fédération | Configuration LDAP/AD/Entra ID/SAML |
| `secrets_manager_dynamic` | Secrets Manager | Secrets applicatifs à durée de vie courte, distincts de `vault_secrets` (ADR-0005) |


## Session Shadow — ADR-0205 (modèle de persistance proposé)

Ces tables sont hébergées par le Session Broker ; la politique est hébergée par le Password Vault. Les tables Shadow du Broker restent à implémenter ; la politique Vault est persistée depuis la migration `services/vault/password-vault/migrations/013_shadow_observation_policy.sql`.

### Password Vault — politique du compte

```sql
ALTER TABLE privileged_accounts
    ADD COLUMN shadow_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN shadow_consent_required BOOLEAN NOT NULL DEFAULT TRUE,
    ADD COLUMN shadow_default_duration_minutes INTEGER NOT NULL DEFAULT 30,
    ADD CONSTRAINT privileged_accounts_shadow_duration_range
        CHECK (shadow_default_duration_minutes BETWEEN 1 AND 60);
```

`shadow_enabled=false` désactive toute demande Shadow, même si une politique RBAC existe. `shadow_consent_required=true` est le défaut ; `false` n'est accepté que par une configuration explicite administrée et auditée. `shadow_default_duration_minutes` est la durée par défaut, pas un plafond configurable au-delà de 60 minutes. Le plafond dur est 3 600 secondes par session cible.

La migration `015_takeover_max_minutes.sql` ajoute `takeover_max_minutes INTEGER NOT NULL DEFAULT 15`, entre 1 et 15 : la durée maximale d'une prise en main sur ce compte (ADR-0206).

La migration `016_ssh_authentication.sql` ajoute `ssh_authentication TEXT NOT NULL DEFAULT 'password'` : `password`, ou `certificate` pour un compte SSH sans secret stocké (ADR-0226). Une contrainte refuse `certificate` avec un autre protocole, une rotation ou un compte de réconciliation. Un tel compte n'a aucune ligne dans `vault_secrets` : le code refuse d'y en écrire une, sous le verrou de la ligne du compte. Convertir un compte existant supprime toutes les siennes, anciennes versions comprises, dans la même transaction que le changement ; c'est la seule suppression définitive de secrets dans cette base, avec celle d'une version en attente que la cible a refusée.

### Session Broker — demandes et budget cumulatif

```sql
ALTER TABLE sessions
    ADD COLUMN shadow_request_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN shadow_state_digest BYTEA,
    ADD CONSTRAINT sessions_shadow_state_digest_shape
        CHECK ((shadow_request_id = '' AND shadow_state_digest IS NULL)
            OR (shadow_request_id ~ '^shd_[0-9a-f]{32}$'
                AND shadow_state_digest IS NOT NULL
                AND octet_length(shadow_state_digest) = 32));

CREATE TABLE session_shadow_requests (
    id                  TEXT PRIMARY KEY CHECK (id ~ '^shd_[0-9a-f]{32}$'),
    session_id          TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    observer_user_id    TEXT NOT NULL,
    requester_user_id   TEXT NOT NULL,
    account_id          TEXT NOT NULL,
    protocol            TEXT NOT NULL CHECK (protocol IN ('rdp', 'vnc')),
    status              TEXT NOT NULL CHECK (status IN (
        'pending_consent', 'approved', 'rejected', 'notification_required',
        'active', 'ended', 'expired', 'revoked'
    )),
    consent_mode        TEXT NOT NULL CHECK (consent_mode IN ('explicit', 'notification_only')),
    justification       TEXT NOT NULL CHECK (octet_length(justification) BETWEEN 10 AND 1024),
    ticket_reference    TEXT NOT NULL CHECK (
        octet_length(ticket_reference) BETWEEN 1 AND 128
        AND ticket_reference ~ '^[A-Za-z0-9][A-Za-z0-9._:/-]*$'
    ),
    duration_minutes    SMALLINT NOT NULL CHECK (duration_minutes BETWEEN 1 AND 60),
    requested_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at          TIMESTAMPTZ NOT NULL, -- échéance de la session cible
    observation_expires_at TIMESTAMPTZ,       -- défini au démarrage effectif, durée calculée côté serveur
    decided_at          TIMESTAMPTZ,
    ended_at            TIMESTAMPTZ,
    consumed_seconds    INTEGER NOT NULL DEFAULT 0 CHECK (consumed_seconds BETWEEN 0 AND 3600),
    overrun_seconds     INTEGER NOT NULL DEFAULT 0 CHECK (overrun_seconds BETWEEN 0 AND 3600),
    end_reason_code     TEXT CHECK (end_reason_code IS NULL OR end_reason_code ~ '^[a-z][a-z0-9_]{0,63}$'),
    revision            BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0),
    UNIQUE (session_id, id),
    CHECK (observer_user_id <> requester_user_id),
    CHECK (expires_at > requested_at),
    CHECK (observation_expires_at IS NULL OR (observation_expires_at > requested_at AND observation_expires_at <= expires_at)),
    CHECK ((status IN ('approved','rejected','active') AND decided_at IS NOT NULL) OR status NOT IN ('approved','rejected','active')),
    CHECK ((status = 'active' AND observation_expires_at IS NOT NULL) OR status <> 'active'),
    CHECK ((status IN ('pending_consent','notification_required','approved','rejected') AND observation_expires_at IS NULL) OR status NOT IN ('pending_consent','notification_required','approved','rejected')),
    CHECK ((status IN ('ended','expired','revoked') AND ended_at IS NOT NULL AND end_reason_code IS NOT NULL) OR status NOT IN ('ended','expired','revoked')),
    CHECK ((status NOT IN ('ended','expired','revoked') AND ended_at IS NULL) OR status IN ('ended','expired','revoked')),
    CHECK ((status = 'pending_consent' AND consent_mode = 'explicit') OR status <> 'pending_consent'),
    CHECK ((status = 'notification_required' AND consent_mode = 'notification_only') OR status <> 'notification_required'),
    CHECK ((status = 'rejected' AND consent_mode = 'explicit') OR status <> 'rejected')
);

CREATE UNIQUE INDEX session_shadow_one_pending_or_active_idx
    ON session_shadow_requests (session_id)
    WHERE status IN ('pending_consent', 'approved', 'notification_required', 'active');
CREATE INDEX session_shadow_observer_recent_idx
    ON session_shadow_requests (observer_user_id, requested_at DESC, id DESC);

CREATE TABLE session_shadow_budgets (
    session_id          TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
    consumed_seconds    INTEGER NOT NULL DEFAULT 0 CHECK (consumed_seconds BETWEEN 0 AND 3600),
    reserved_seconds    INTEGER NOT NULL DEFAULT 0 CHECK (reserved_seconds BETWEEN 0 AND 3600),
    reserved_request_id TEXT,
    active_request_id   TEXT,
    active_since        TIMESTAMPTZ,
    revision            BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0),
    CHECK ((reserved_request_id IS NULL) = (reserved_seconds = 0)),
    CHECK ((active_request_id IS NULL) = (active_since IS NULL)),
    CHECK (active_request_id IS NULL OR active_request_id = reserved_request_id),
    CHECK (consumed_seconds + reserved_seconds <= 3600),
    FOREIGN KEY (session_id, reserved_request_id) REFERENCES session_shadow_requests(session_id, id),
    FOREIGN KEY (session_id, active_request_id) REFERENCES session_shadow_requests(session_id, id)
);
```

Les identifiants utilisateurs et comptes restent des `TEXT` sans FK inter-services : ils appartiennent aux bases Authentication et Password Vault. La relation `session_id → sessions(id)` est locale au Broker. `shadow_request_id` et `shadow_state_digest` sont inclus dans le tail optionnel de l'HMAC de `sessions` (ADR-0116) ; le digest couvre canoniquement la demande courante et le budget. Le Broker recalcule le digest avant toute décision ou émission de capacité, et toute transition met à jour les deux projections dans une transaction avant d'attester la nouvelle révision auprès de l'Audit Service. `session_shadow_budgets` est la ligne de sérialisation par session cible : toutes les réservations, démarrages, fins, expirations et révocations la verrouillent (`SELECT … FOR UPDATE`) dans une transaction. Une seule réservation/observation existe à la fois. Une capacité émise réserve la durée autorisée ; si elle expire sans être consommée, la réservation est libérée. Pendant l'observation active, `reserved_seconds` reste réservé et `active_request_id`/`active_since` sont renseignés ; à la fermeture, le Broker calcule le temps écoulé depuis `active_since` avec son horloge serveur, arrondi à la seconde supérieure (aucune durée déclarée par le proxy n'est acceptée), puis augmente `consumed_seconds` et libère la réservation inutilisée, sans jamais dépasser 3 600. Une reconnexion, une nouvelle demande ou un changement d'observateur ne réinitialise jamais ce compteur.

Les transitions `pending_consent → approved|rejected`, `approved|notification_required → active`, puis `active → ended|expired|revoked` sont des CAS avec incrément de `revision`. Les événements d'audit qui rendent une transition effective sont acquittés avant le CAS correspondant ou avant toute émission de capacité/image, selon le point d'application décrit dans `docs/api/rest/session-shadow-internal.md`. Les callbacks proxy sont idempotents par `(session_id, request_id)` ; après crash, une tâche de réconciliation compare les demandes actives, les capacités proxy et les dettes d'audit. Aucun grant MFA ni ticket proxy en clair n'est persisté : seul le hash du ticket proxy peut être stocké côté Gateway, avec TTL et consommation atomique.

Le champ `consumed_seconds` exposé dans le message `ShadowRequest` est une projection du budget agrégé `session_shadow_budgets.consumed_seconds`, pas une seconde valeur persistée. La demande conserve justification et référence de ticket non secrètes pour la bannière et l'audit ; les preuves MFA, les frames et tout secret cible sont exclus. Les tables Shadow ne remplacent ni `sessions`, ni le Video Recorder, ni la chaîne d'audit.

ADR-0205 ajoute `015_shadow_observation_expiry_index.sql` pour le réconciliateur des échéances et `016_shadow_proxy_leases.sql` pour persister l'identifiant opaque du lease Proxy, lié au digest Shadow signé et indexé de façon unique.
