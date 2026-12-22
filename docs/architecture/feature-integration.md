# Architecture d'intégration des fonctionnalités du benchmark

> Statut : **proposition à relire**. Pour chaque capacité retenue par le [benchmark](../benchmark/feature-comparison-matrix.md), ce document dit où elle vit, ce qu'elle réutilise et quels contrats, événements, changements de base et contrôles de sécurité elle exige. Les ADR cités à partir de 0217 sont proposés dans l'[analyse des écarts](../benchmark/architecture-gap-analysis.md) et **n'existent pas encore** comme fichiers. Rien ici n'autorise une implémentation avant leur acceptation.
>
> Les noms de routes, de tables et d'événements sont provisoires ; ils suivent les conventions existantes : `/api/v1` additif, une base par service, aucune clé étrangère entre services, des migrations nouvelles et idempotentes (ADR-0030) et des événements `domaine.verbe_objet` comme `session.terminate` ou `vault.rotate`.

## 1. Une seule architecture

Aucune capacité n'introduit de service transverse, de bus ou de nouveau transport. Chacune se place dans le service qui possède déjà la donnée ou la décision correspondante.

```mermaid
flowchart LR
    subgraph Edge["Bord public"]
        GW["api-gateway<br/>F08 lecture audit, F10 liste, F14 /me/access,<br/>budgets d'actions"]
    end
    subgraph Access["Acces"]
        AUTHN["authentication<br/>F22 utilisateurs, groupes, mapping IdP<br/>F23 SAML, SCIM"]
        AUTHZ["authorization<br/>F14 explain/simulate, F15 conditions,<br/>F18 historique des politiques"]
        BRK["session-broker<br/>F02 reevaluation, F10 liste et terminaison,<br/>F19 gel"]
        WF["workflow-service<br/>F16 etapes, quorum<br/>F11 revue de commande"]
    end
    subgraph Proxy["Proxys"]
        CORE["pkg/proxycore<br/>F01 TargetDialer"]
        SSH["ssh-proxy<br/>F03 certificat ephemere, F11 cmdpolicy"]
        RDP["rdp-vnc-proxy"]
        DB["database-proxy<br/>F29 binaire et ecouteur"]
    end
    subgraph Rec["Enregistrement et audit"]
        AUD["audit-service<br/>F06 points de controle, F07 puits SIEM, F08 lecture"]
        CR["command-recorder<br/>F05 chaine, F09 index"]
        VR["video-recorder<br/>F05 chaine et manifeste"]
    end
    subgraph Vault["Coffre"]
        PV["password-vault<br/>F03 signature SSH, F21 tags et groupes,<br/>F25 rotation"]
        BAO["OpenBao<br/>Transit (sign, encrypt), moteur SSH"]
    end
    GW --> AUTHN & AUTHZ & BRK & AUD
    AUTHZ -- "invalidation (F02)" --> BRK
    AUTHN -- "invalidation (F02)" --> BRK
    PV -- "invalidation (F02)" --> BRK
    BRK -- "terminaison" --> SSH & RDP & DB
    SSH & RDP & DB --> CORE
    SSH -- "revue (F11)" --> WF
    SSH --> CR
    RDP --> VR
    PV --> BAO
    CR & VR & AUD --> BAO
```

Toutes les flèches sont des appels HTTP/JSON sur mTLS avec liste d'appelants par route (ADR-0010, ADR-0050), sauf le flux écran vers le Video Recorder, qui reste en gRPC. Toute route qui écrit a un budget d'actions (ADR-0016) et audite avant de servir.

## 2. Capacités P0

### F01 — Garde d'adresse cible (ADR-0217)

| Rubrique | Contenu |
|---|---|
| Équivalent existant | contrôle d'adresse des tunnels, `services/proxy/ssh-proxy/internal/interfaces/ssh_tunnel.go:355` |
| Stratégie | **améliorer** : extraire et généraliser |
| Propriétaire | `pkg/proxycore` ; consommateurs : `ssh-proxy`, `rdp-vnc-proxy`, `database-proxy`, et tout proxy futur |
| API | aucune route ; configuration d'installation : plages refusées en plus du défaut, et exceptions déclarées |
| Événements | `session.target_refused` (motif `internal_address`, adresse résolue, compte) ; au démarrage, `proxy.target_policy_loaded` avec les exceptions |
| Base | aucune |
| Contrôles obligatoires | contrôle dans `net.Dialer.Control`, donc après résolution et pour chaque adresse tentée ; refus par défaut de la boucle locale, de l'adresse non spécifiée, du lien local, du multicast et des métadonnées cloud ; test de structure qui refuse un `net.Dial` direct dans `services/proxy` |
| Tests | table d'adresses IPv4 et IPv6 refusées ou acceptées ; DNS qui répond d'abord une adresse publique puis `127.0.0.1` (rebinding) ; contre-épreuve : sans le contrôle, le test échoue |

### F02 — Réévaluation des sessions ouvertes (ADR-0218)

| Rubrique | Contenu |
|---|---|
| Équivalent existant | terminaison et expiration du Broker ; révocation côté proxy à la terminaison |
| Stratégie | **concevoir**, en réutilisant la terminaison |
| Propriétaire | `session-broker` (décision de couper) ; émetteurs : `authorization`, `authentication`, `password-vault` |
| API interne | `POST /internal/sessions/invalidations` sur le Broker ; appelants autorisés : les trois émetteurs. Corps : `{kind: policy|user|account, subject, cause_event_id}` |
| Événements | `session.reevaluated`, `session.terminate` (motif `access_revoked` et référence de l'événement cause), `session.reevaluation_failed` |
| Base | broker : table `session_invalidations` (outbox d'entrée, idempotence par `cause_event_id`). Émetteurs : une outbox d'invalidation chacun, ou réutilisation de leur outbox d'audit si elle existe |
| Contrôles obligatoires | idempotence ; un PDP injoignable au-delà du seuil coupe la session, et ne la laisse jamais vivre faute de réponse ; l'événement d'audit est écrit avant l'ordre de terminaison ; l'émetteur est attribué par son certificat (ADR-0136), jamais par le corps |
| Tests | politique retirée → session coupée ; utilisateur verrouillé → coupée ; événement rejoué → une seule terminaison ; PDP coupé → coupée après le seuil ; contre-épreuve sur chaque cas |

```mermaid
sequenceDiagram
    participant A as authorization
    participant B as session-broker
    participant Z as authorization (PDP)
    participant P as ssh-proxy
    participant U as audit-service
    A->>A: politique modifiee (auditee)
    A->>B: POST /internal/sessions/invalidations (mTLS)
    B->>B: enregistre (idempotent), selectionne les sessions actives concernees
    loop chaque session
        B->>Z: decision(session, contexte courant)
        alt refusee
            B->>U: session.terminate (access_revoked)
            B->>P: terminaison
            P-->>B: acquittee
        else permise
            B->>U: session.reevaluated
        end
    end
```

### F05 — Intégrité des enregistrements (ADR-0219)

| Rubrique | Contenu |
|---|---|
| Équivalent existant | SHA-256 par segment vidéo (`video-recorder/internal/infrastructure/postgres_store.go:65`) ; chiffrement par enveloppe (clé enveloppée par segment) |
| Stratégie | **améliorer** |
| Propriétaire | `video-recorder`, `command-recorder` |
| API | Gateway : `GET /recordings/{id}/verification` (lecture, même politique que la relecture, ADR-0070) ; interne : routes de vérification sur chaque recorder |
| Événements | `recording.manifest_sealed` (empreinte du manifeste, reportée dans la chaîne d'audit), `recording.verified`, `recording.verification_failed` |
| Base | video : colonnes `prev_sha256` (nullable), table `recording_manifests` (session, compte, empreinte finale, signature, identifiant de clé). Command recorder : même principe par bloc |
| Contrôles obligatoires | clé Transit de type `sign`, non exportable, propre à chaque recorder ; la signature porte sur l'empreinte finale **et** sur l'identifiant de session ; une session sans manifeste est « incomplète », jamais « vérifiée » ; aucun résultat de vérification n'est mis en cache côté client |
| Tests | segment supprimé, permuté ou ajouté → « échec » ; manifeste d'une autre session → « échec » ; ancien enregistrement → « non vérifiable » ; contre-épreuve |

### F08 — Journal d'audit lisible (ADR-0212, à accepter)

| Rubrique | Contenu |
|---|---|
| Équivalent existant | routes `/audit/events` dans la spécification mais pas dans la Gateway ; onglet Journal simulé (`AuditCompliance.tsx:221`) |
| Stratégie | **réutiliser** la conception d'ADR-0212 |
| Propriétaire | `audit-service` (lecture), `api-gateway` (exposition), Admin UI |
| API | `GET /audit/events` (filtres bornés, curseur), `GET /audit/events/{id}` ; déjà décrits dans `openapi.yaml` |
| Événements | `audit.read` (chaque lecture est auditée, filtres compris) |
| Base | index de lecture si nécessaire, mesuré d'abord ; aucune colonne |
| Contrôles obligatoires | lecture vérifiée contre la chaîne sur la fenêtre servie ; politique dédiée ; pagination bornée ; aucun texte d'erreur interne (ADR-0042) |
| UI | `DataTable` à état d'URL et `EntityDrawer` (voir [analyse UX](../benchmark/frontend-ux-analysis.md), section 4.2) ; l'onglet simulé est retiré |

### F10 — Sessions actives et terminaison groupée (ADR-0227)

| Rubrique | Contenu |
|---|---|
| Équivalent existant | `GET /sessions` ne sert que `pending_approval` ; recherche des sessions actives (ADR-0198) ; terminaison unitaire |
| Stratégie | **améliorer** |
| Propriétaire | `session-broker` ; `api-gateway` ; Admin UI |
| API | `GET /sessions?state=active` (additif, paginé), `POST /sessions/terminate` (liste ≤ 50, motif obligatoire de 10 à 500 caractères) |
| Événements | `session.read`, `session.terminate` par session avec le motif, `session.bulk_terminate_requested` |
| Base | aucune, ou un index sur l'état si la mesure le justifie |
| Contrôles obligatoires | chaque session terminée est autorisée individuellement, et la liste n'accorde rien ; budget d'actions ; audit avant l'envoi au proxy ; un échec partiel est rendu session par session |
| UI | l'onglet « live » simulé est remplacé par la liste réelle ; `ReasonDialog` |

## 3. Capacités P1

| Id | Propriétaire | Équivalent, stratégie | API (additive) | Événements | Base | Contrôles obligatoires |
|---|---|---|---|---|---|---|
| F03 certificats SSH (ADR-0222) | `password-vault` (signature), `ssh-proxy` (clé éphémère) | aucun ; concevoir | interne : `POST /internal/accounts/{id}/ssh-certificates` (appelant : `ssh-proxy`, scope de session à usage unique) ; public : type de compte `ssh-certificate` dans `/vault/accounts` | `session.certificate_issued` (numéro de série, principal, durée), `vault.ssh_ca_configured` | vault : type de compte, référence du rôle OpenBao | clé privée en mémoire protégée du proxy, jamais transmise (ADR-0003, ADR-0115) ; durée ≤ min(session restante, 5 min) ; principal fixé par le compte, jamais par l'opérateur ; épinglage de clé d'hôte inchangé |
| F06 points de contrôle (ADR-0220) | `audit-service` | ancre fichier (ADR-0192) ; améliorer | aucune publique ; `verify-archive` accepte la clé publique | `audit.checkpoint_signed` | audit : table `audit_checkpoints` | clé Transit `sign` distincte de la clé HMAC ; écriture hors hôte, avec verrouillage d'objet si disponible ; échec d'écriture = alerte durable, jamais silence |
| F07 SIEM (ADR-0221) | `audit-service` | outbox des webhooks ; améliorer | `/audit/sinks` (CRUD, administrateur) ; santé et retard par puits | `audit.sink_created`, `audit.sink_failing`, `audit.sink_recovered` | audit : `audit_sinks`, `audit_sink_outbox` (séquence par puits) | TLS vérifié vers le puits ; aucun contenu de commande par défaut ; secret du puits au coffre, jamais en base d'audit ; file bornée, et compteur de perte exposé |
| F09 lecteur | `command-recorder` (index), UI | marqueurs (ADR-0111) ; améliorer | `GET /recordings/{id}/commands` (lecture, même politique que la relecture) | `recording.read` | index d'horodatage des commandes (chiffré comme les entrées) | aucune commande en clair hors de la fenêtre déchiffrée (ADR-0080) |
| F11 politiques de commande (ADR-0223) | `pkg/cmdpolicy` (nouveau), `ssh-proxy` (application), `password-vault` (politique par compte, comme les politiques de tunnel), `workflow-service` (revue) | aucun ; concevoir | `/vault/accounts/{id}/command-policy` ; `/command-reviews` (liste, décision) | `session.command_alerted`, `session.command_refused`, `session.command_review_requested`, `session.command_review_approved` / `_rejected` / `_expired` | vault : politique par compte ; workflow : demandes de revue | illisible ou trop long ⇒ refus ; refus à l'expiration de la revue ; demandeur exclu de la revue ; documenté comme aide à l'audit ; tests de contournement (collage entre crochets, saisie anticipée, séquences d'échappement) |
| F14 explication et simulation (ADR-0224) | `authorization` | PDP ; améliorer | `POST /policies/explain`, `POST /policies/simulate`, `GET /me/access` | `policy.explained`, `policy.simulated` | aucune | lecture seule ; politique dédiée ; `/me/access` ne révèle que les décisions de l'appelant |
| F15 conditions (ADR-0225) | `authorization` ; `session-broker` (contexte : adresse source, horloge) | motifs ressource/action (ADR-0114) ; améliorer | champs additifs des politiques | `policy.created` / `policy.updated` (avec conditions) | authz : colonnes de conditions, nullables | condition illisible ⇒ politique inapplicable ; fuseau IANA validé ; adresse source selon ADR-0015 |
| F16 workflow (ADR-0126) | `workflow-service` | une étape ; réutiliser et enrichir | `/approval-workflows` (versions publiées immuables) ; décision par étape | `workflow.published`, `session.approval_step_approved` / `_rejected` | workflow : versions, étapes, votes ; nouvelle migration qui lève `CHECK step_number = 1` | demandeur exclu ; 409 au vote en double ; demande figée sur la version et sur la révision de la politique, invalide si elles changent ; expiration ⇒ refus |
| F21 tags et groupes (ADR-0211) | `password-vault` ; `authorization` (motifs sur tags et groupes) | aucun ; réutiliser ADR-0211 | champs `tags`, `/vault/groups` | `vault.account_tagged`, `vault.group_updated` | vault : `account_tags`, `account_groups`, `account_group_members` | un tag ne donne aucun droit sans politique ; l'état mesuré est écrit par le serveur, jamais par le client |
| F22 identités (ADR-0226) | `authentication` | CLI `user create` ; concevoir | `/directory/users` (CRUD), `/directory/groups`, `/directory/idp-group-mappings` | `auth.user_created` / `_disabled`, `auth.group_membership_changed` (déclenche F02) | auth : `groups`, `group_members`, `idp_group_mappings` | suppression logique ; budget d'actions ; MFA récente pour les mutations d'administration (ADR-0134) ; une resynchronisation retire, et n'ajoute jamais un rôle d'administration sans mapping explicite |
| F29 proxy PostgreSQL (ADR-0140) | `database-proxy` | bibliothèque (décodeur, SCRAM, tickets) ; améliorer | `POST /sessions/{id}/connect` rend hôte, port et ticket, comme SSH | `session.connect`, `session.query_logged` (agrégé), `session.target_refused` | broker : protocole `postgresql` ; recorder : journal des requêtes chiffré | TLS amont `verify-full` ou épinglage, **jamais `prefer`** ; garde F01 ; fail-closed si le journal ne s'écrit plus ; valeurs masquées dans le journal par défaut |

### Flux de F03 (certificat éphémère)

```mermaid
sequenceDiagram
    participant O as Operateur (ssh)
    participant P as ssh-proxy
    participant V as password-vault
    participant K as OpenBao (moteur SSH)
    participant T as Cible
    O->>P: ticket a usage unique
    P->>P: genere Ed25519 en memoire protegee
    P->>V: demande de signature (cle publique, scope de session)
    V->>V: verifie scope, compte de type ssh-certificate, principal du compte
    V->>K: sign(cle publique, principal, ttl <= 5 min)
    K-->>V: certificat
    V-->>P: certificat (aucune cle privee ne circule)
    P->>T: connexion via TargetDialer (F01), cle d'hote epinglee
    P->>T: authentification par certificat
    P-->>O: session enregistree
```

## 4. Capacités P2 et suivantes

| Id | Propriétaire pressenti | Nouveau service ? | Décision préalable |
|---|---|---|---|
| F12 prise en main, partage | `session-broker`, proxys | non | ADR-0206 ; refuser l'observation silencieuse |
| F17 règles de connexion | `authentication` | non | ADR à créer |
| F18 rapports | `authorization` (historique), `audit-service` (calcul) | non | ADR-0228 |
| F19 gel | `session-broker` | non | ADR-0229 |
| F20 risque | `session-broker` (signaux), `workflow-service` (décision) | non | ADR-0128 |
| F23 SAML, SCIM | `authentication` | non | après F22 |
| F25 rotation Windows, PostgreSQL | `password-vault` | non | ADR-0230 |
| F26 découverte, constats | `password-vault` | non | après F25 ; ADR-0118 |
| F30 MySQL | `database-proxy` | non | après F29 |
| F31 Kubernetes | `services/proxy/kubernetes-proxy` | **oui** | **demande au propriétaire** (ADR-0231) |
| F32 HTTP(S) | `services/proxy/http-proxy` | **oui** | **demande au propriétaire** (ADR-0232) |
| F35 agents | selon ADR-0102 à 0110 | oui (agents) | ADR déjà proposés |
| F37 profils natifs | `session-broker` | non | ADR-0213 |
| F38 notifications | `audit-service` (webhooks existants), Gateway | non | ADR à créer |

## 5. Contrôles transverses exigés de toute intégration

1. **Secrets** : aucune nouvelle route du control plane ne transporte un secret de cible (ADR-0003). F03 transporte un certificat public ; F11 ne voit pas de secret.
2. **Enregistrer ou refuser** : tout nouveau chemin de session (F29, F31, F32) refuse s'il ne peut pas enregistrer (ADR-0008).
3. **Identité** : chaque nouvelle route interne a sa liste d'appelants par certificat (ADR-0010), et chaque émetteur d'événement est attribué par son certificat (ADR-0136).
4. **Audit avant de servir** : chaque écriture et chaque lecture sensible (`audit.read`, `policy.explained`, `recording.read`) est auditée d'abord.
5. **Budget d'actions** : chaque route qui écrit a le sien (ADR-0016).
6. **Composition de socket** : par `TargetDialer` (F01) seulement.
7. **Interface** : aucune vue ne s'affiche avant son contrat livré (ADR-0130, ADR-0195), et une capacité UI n'est jamais une autorisation (ADR-0131).
8. **Preuve** : chaque garantie a son test d'attaque et sa contre-épreuve, et chaque document est mis à jour dans le même commit que le code (AGENTS.md).
