# Vue d'ensemble du système

## Résumé exécutif

OpenBastion est une plateforme open source de **Privileged Access Management (PAM)** cloud-native. Elle centralise, proxifie, enregistre et audite tous les accès à privilèges vers des systèmes cibles hétérogènes (serveurs, bases de données, conteneurs, hyperviseurs, matériel IPMI, consoles web), sans jamais exposer de secret en clair à un opérateur humain.

L'architecture retenue est un ensemble d'environ 35 microservices Go, organisés en 9 domaines fonctionnels, communiquant en interne via gRPC/mTLS et un bus événementiel double (NATS + Kafka), exposant une API REST/gRPC publique, et livrée sous forme de conteneurs déployables aussi bien on-premise (Docker Compose, K3s) qu'en cloud managé (Kubernetes, OpenShift).

## Vue d'ensemble en couches

```mermaid
graph TB
    subgraph CLIENTS["Surfaces clientes"]
        AUI[Administration UI]
        UP[User Portal]
        DC["Desktop Client (Tauri)"]
        CLI[CLI]
        SDK["SDKs Go / Python / Java / JS"]
    end

    subgraph EDGE["Bordure — Zero Trust Entry"]
        TRAEFIK[Traefik — Reverse Proxy / TLS termination]
        GW[API Gateway]
    end

    subgraph CORE["Cœur — Accès & Décision"]
        AUTHN[Authentication Service]
        AUTHZ[Authorization Service — RBAC/ABAC]
        BROKER[Session Broker]
        WF[Workflow Service]
        APPR[Approval Engine]
        MFA[MFA Service]
        RISK[Anomaly Detection / Risk Engine]
    end

    subgraph PROXY["Couche Proxy — Zero Direct Access"]
        P1[SSH/SFTP/SCP Proxy]
        P2[RDP/VNC Proxy]
        P3[Telnet/Serial-IPMI Proxy]
        P4[WinRM Proxy]
        P5[Database Proxy]
        P6[Kubernetes Proxy]
        P7[Docker Proxy]
        P8[Hypervisor Console Proxy]
        P9[HTTP/HTTPS Web Proxy]
    end

    subgraph VAULT["Secrets"]
        PV[Password Vault]
        SM[Secrets Manager]
    end

    subgraph REC["Enregistrement & Audit"]
        SR[Session Recorder]
        VR[Video Recorder]
        CR[Command Recorder]
        AUD[Audit Service]
        SE[Recherche — déchiffrement borné, ADR-0080]
        REP[Reporting Service]
    end

    subgraph TARGETS["Systèmes cibles"]
        T1[Serveurs Linux/Windows]
        T2[Bases de données]
        T3[Conteneurs / K8s]
        T4[Hyperviseurs / Cloud privé]
        T5[Matériel IPMI]
        T6[Consoles web]
    end

    CLIENTS --> TRAEFIK --> GW
    GW --> AUTHN & AUTHZ & BROKER
    BROKER --> WF --> APPR
    AUTHN --> MFA
    BROKER --> RISK
    BROKER --> PROXY
    PROXY -.mTLS ephemeral creds.-> VAULT
    PROXY --> TARGETS
    PROXY --> REC
    REC --> AUD --> SE
    AUD --> REP
```

Neuf domaines fonctionnels structurent le système : **Périmètre & Accès**, **Couche Proxy**, **Coffre-fort & Secrets**, **Enregistrement & Audit**, **Gouvernance (workflow/approbation/notification)**, **Sécurité & Intelligence**, **Fédération d'identité**, **Plateforme & Intégration**, **Surfaces clientes**.

## Catalogue des microservices

### Périmètre et accès

| Service | Responsabilité |
|---|---|
| **API Gateway** | Point d'entrée unique HTTP/gRPC, routage, rate-limiting, validation de schéma, injection de contexte d'identité. |
| **Authentication Service** | Authentifie l'opérateur (mot de passe + MFA, ou fédération externe), émet des jetons JWT courte durée. |
| **Authorization Service** | Point de décision RBAC ; évalue chaque requête d'accès contre les politiques (rôle, ressource, action). Un `allow` d'ouverture de session peut porter des conditions : horaire, réseau, second facteur (ADR-0236). |
| **Session Broker** | Orchestrateur central : reçoit une demande d'accès autorisée, déclenche le workflow si requis, sélectionne le proxy protocolaire, demande un credential éphémère au Vault, câble le client au proxy. |

### Couche proxy — six familles de systèmes cibles

| Famille de cible | Protocoles couverts | Microservice proxy |
|---|---|---|
| Serveurs (Linux/Windows) | SSH, SFTP, SCP | **SSH/SFTP/SCP Proxy** |
| Serveurs (Windows/Linux, bureau distant) | RDP, VNC | **RDP/VNC Proxy** |
| Serveurs (legacy) + accès matériel série | Telnet, console série IPMI (SOL) | **Telnet/Serial-IPMI Proxy** |
| Serveurs Windows (administration) | WinRM | **WinRM Proxy** |
| Bases de données | PostgreSQL, MySQL, MariaDB, Redis, Valkey, MongoDB et SQL Server, par l'atelier de la console (livrés, ADR-0237) | **Database Proxy** |
| Conteneurs / orchestration | Kubernetes : un shell dans un pod désigné par son nom ou choisi par étiquettes (livré, ADR-0238) ; ni `port-forward`, ni relais de l'API | **Kubernetes Proxy** |
| Conteneurs / orchestration | Docker exec/attach | **Docker Proxy** |
| Hyperviseurs / cloud privé | Consoles VMware, Hyper-V, Proxmox, OpenStack | **Hypervisor Console Proxy** |
| Consoles web | HTTP/HTTPS avec injection de credential côté proxy | **HTTP/HTTPS Web Proxy** |

**Sites isolés** : **Agent Control** et l'agent installé dans le site ouvrent les connexions du proxy vers un réseau qu'OpenBastion ne joint pas (ADR-0250, tous les protocoles, agent sous Linux, Windows et macOS ; [`agent-framework.md`](agent-framework.md)).

**Hôtes surveillés** : **Host Telemetry** reçoit ce que le Security Agent d'un hôte Linux, Windows ou macOS y lit, connexions SSH et à distance, `sudo`, comptes, clés et fichiers des accès, rattache une connexion à une session quand il le peut, et alerte de celle qui n'est pas passée par OpenBastion (ADR-0251, éteint par défaut, [même page](agent-framework.md#le-security-agent-et-host-telemetry-adr-0251)).

Tous ces proxies partagent un **pipeline commun** (ADR-0006 ; l'invariant qu'il tient : `docs/architecture/principles.md`) : ils sont les seuls composants du système autorisés à détenir un secret en mémoire, de façon transitoire.

### Coffre-fort et gestion des secrets

| Service | Responsabilité |
|---|---|
| **Password Vault** | Stocke/gère les comptes privilégiés (mots de passe, clés SSH, certificats de compte) ; rotation automatique, planifiée ou post-usage ; découverte automatique de comptes. |
| **Secrets Manager** | Secrets des applications (API keys, tokens), émis à la volée. **Non implémenté.** Les secrets dynamiques d'une session privilégiée sont au Password Vault (ADR-0127). |

### Enregistrement, recherche et audit

| Service | Responsabilité |
|---|---|
| **Session Recorder** | Orchestration du cycle de vie d'un enregistrement (démarrage, métadonnées, chiffrement, indexation) ; agrège les flux clipboard/transfert de fichiers/impression capturés par les proxies. |
| **Video Recorder** | Segments PNG ordonnés, chiffrés avant stockage S3-compatible, métadonnées PostgreSQL et replay audité. Le proxy RDP/VNC lui envoie les images, et l'Admin UI les rejoue (ADR-0070, ADR-0071). |
| **Command Recorder** | Capture texte (SSH/Telnet/DB/K8s exec) → log structuré recherchable commande par commande. |
| **Audit Service** | Journal immuable et signé de toute action système (connexion, déconnexion, commande, upload/download, escalade, rotation, config, workflow, appel API). |
| **Search Engine** | Recherche plein texte des commandes (par le Command Recorder, qui déchiffre à la volée les sessions d'une fenêtre de 31 jours au plus) et des sessions (par le Session Broker, sur leurs métadonnées) : ADR-0080. Aucun index ni OpenSearch : les commandes ne sortent jamais de leur enveloppe. |
| **Reporting Service** | Rapports de conformité, exports périodiques, tableaux de bord agrégés. |

### Gouvernance : workflow, approbation, notification

| Service | Responsabilité |
|---|---|
| **Workflow Service** | Machine à états de la demande d'accès : requête → validation → fenêtre temporelle → octroi → expiration automatique. |
| **Approval Engine** | Évalue les politiques d'approbation (validation N+1, double validation, justification obligatoire, ticket ServiceNow/Jira requis). |
| **Notification Service** | Relaye les demandes/décisions vers Slack, Teams, email, webhooks. Pas de service dédié aujourd'hui : le Broker et l'Audit Service émettent eux-mêmes (ADR-0074). |

### Sécurité et intelligence

| Service | Responsabilité |
|---|---|
| **MFA Service** | TOTP, WebAuthn/FIDO2, clés de sécurité (YubiKey), Passkeys, carte à puce/PKI. |
| **Anomaly Detection / Risk Engine** | Score de risque par session (commande inhabituelle, géolocalisation, horaire, volume de transfert, usage sudo anormal) ; moteur à règles, brique ML optionnelle et détachable. |

### Fédération d'identité

| Service | Responsabilité |
|---|---|
| **LDAP Connector** | Authentification et synchronisation annuaire LDAP/OpenLDAP générique. |
| **Active Directory Connector** | Idem, spécificités AD (groupes, Kerberos). |
| **Entra ID Connector** | Fédération Microsoft Entra ID : un profil OIDC lié à un tenant déclaré (ADR-0079), dans l'Authentication Service. Ni SAML, ni Graph API, ni provisioning à ce jour. |
| **OpenID Connect Connector** | Fédération OIDC/OAuth2 générique (tout IdP conforme). |
| **SAML Connector** | Fédération SAML 2.0 générique. |
| **SCIM** | Départs et groupes quittés, annoncés par un fournisseur OIDC ou SAML, dans l'Authentication Service : retire des accès, n'en donne jamais (ADR-0244). |

Kerberos et RADIUS sont supportés comme protocoles secondaires d'authentification au sein de l'Authentication Service et de l'AD Connector, plutôt que comme microservices dédiés.

### Plateforme et intégration

| Composant | Responsabilité |
|---|---|
| **REST API** | Contrat public exposé par l'API Gateway, documenté OpenAPI (livrable §16.5). |
| **gRPC Internal API** | Contrats Protobuf inter-services, transport mTLS. L'authentification de l'appelant par route est faite **par le service lui-même** à partir du certificat (ADR-0010) ; un mesh Envoy peut s'y ajouter pour le routage et l'observabilité, mais ne la remplace pas. |
| **Message Bus (NATS + Kafka)** | Infrastructure de coordination temps réel et de streaming durable (« Le double bus », ci-dessous). |
| **Scheduler** | Tâches planifiées : rotations, expirations de session, génération de rapports. |

### Surfaces clientes

| Client | Rôle |
|---|---|
| **Administration UI** | Console d'administration (comptes, politiques, workflows, secrets, audit, reporting). |
| **User Portal** | Portail self-service pour les opérateurs (demande d'accès, sessions actives, historique). |
| **Desktop Client (Tauri)** | Client natif léger pour sessions RDP/SSH avec intégration OS (presse-papiers contrôlé, lecteurs). |
| **CLI** | Automatisation, intégration CI/CD, scripts d'exploitation. |
| **SDK Go / Python / Java / JavaScript** | Intégration programmatique dans des outils tiers et pipelines. |

## Flux illustratif : accès SSH avec workflow d'approbation

```mermaid
sequenceDiagram
    participant U as Opérateur
    participant GW as API Gateway
    participant AUTHZ as Authorization Service
    participant BRK as Session Broker
    participant WF as Workflow Service
    participant APR as Approval Engine
    participant N8 as Notification (Slack/Teams)
    participant VLT as Password Vault
    participant PXY as SSH Proxy
    participant TGT as Serveur cible
    participant REC as Session Recorder
    participant AUD as Audit Service

    U->>GW: Demande d'accès (serveur X, justification)
    GW->>AUTHZ: Vérifier politique RBAC/ABAC
    AUTHZ-->>GW: Accès conditionné à approbation
    GW->>BRK: Créer la demande
    BRK->>WF: Initier workflow (N+1, ticket requis)
    WF->>APR: Évaluer règles d'approbation
    APR->>N8: Notifier l'approbateur
    N8-->>APR: Décision (approuvé)
    APR-->>WF: Approuvé, fenêtre 2h
    WF-->>BRK: Session autorisée
    BRK->>VLT: Demander credential éphémère (mTLS)
    VLT-->>PXY: Credential injecté directement au proxy
    BRK->>PXY: Établir la session
    PXY->>TGT: Connexion (le credential ne transite jamais par BRK/GW)
    PXY->>REC: Flux commande/vidéo en temps réel
    REC->>AUD: Événements signés (connexion, commandes, déconnexion)
    Note over VLT,PXY: Le secret est détenu en mémoire<br/>uniquement par le proxy, purgé après usage
```

## Flux illustratif : tunnel local SSH borné (ADR-0204)

```mermaid
sequenceDiagram
    participant U as Opérateur
    participant GW as API Gateway
    participant AUTHZ as Authorization Service
    participant BRK as Session Broker
    participant VLT as Password Vault
    participant PXY as SSH Proxy
    participant DNS as DNS côté proxy
    participant TGT as Destination TCP
    participant AUD as Audit Service

    U->>GW: Demande une session SSH
    BRK->>AUTHZ: session:tunnel:open sur ssh-tunnel:account:{id}
    AUTHZ-->>BRK: Capacité accordée ou refusée
    BRK->>VLT: Lire l'allowlist exacte du compte
    VLT-->>BRK: Liste hôte/port (vide par défaut)
    BRK->>PXY: Ticket + acteur + compte + capacité signée + allowlist
    U->>PXY: Ouvrir un canal direct-tcpip (hôte, port)
    PXY->>PXY: Vérifier ticket, capacité et couple hôte/port exact
    PXY->>DNS: Résoudre le nom côté serveur
    DNS-->>PXY: Toutes les adresses candidates
    PXY->>PXY: Refuser toute réponse spéciale/interdite, figer une IP
    PXY->>TGT: Connexion TCP vers l'IP validée
    PXY->>AUD: session.tunnel_opened (acquittement obligatoire)
    PXY->>TGT: Relais TCP opaque, borné en débit et en durée
    PXY->>AUD: session.tunnel_closed (octets, durée, statut)
    Note over PXY,TGT: Le contenu n'est ni enregistré ni inspecté ; seuls les métadonnées de cycle de vie sont auditées.
```

La politique est figée dans le ticket : une modification s'applique aux tickets suivants ; révoquer la session pour fermer les canaux existants. `-D` reste borné par la même allowlist exacte. Le proxy ne peut pas distinguer un flux applicatif d'un handshake SSH sur une destination autorisée (`ProxyJump`) sans inspection du contenu ; ne pas inscrire de serveur SSH dans l'allowlist si cette possibilité est indésirable.

## Le double bus : NATS + Kafka

| Bus | Usage | Justification |
|---|---|---|
| **NATS** | Coordination temps réel inter-services (établissement de session, notifications d'approbation, signalement de risque) | Faible latence, sémantique pub/sub légère, adaptée aux interactions synchrones courtes. |
| **Kafka** | Streaming durable des événements d'audit et des flux d'enregistrement de session | Rétention longue durée, rejouabilité, garanties d'ordre et de durabilité requises pour la conformité. |

🔖 **Sujet ADR à venir** : ce choix a un coût opérationnel réel (deux systèmes de messagerie à exploiter) mais répond à une séparation fonctionnelle claire — coordination éphémère vs. vérité d'audit durable — jugée preferable à un compromis unique. Documenté depuis en ADR-0001.

## Stack technologique — vue de synthèse

| Couche | Technologies |
|---|---|
| Backend microservices | Go |
| UI Web (Admin UI, User Portal) | React, TypeScript, Vite |
| Client desktop | Tauri |
| Base de données relationnelle | PostgreSQL |
| Cache et coordination éphémère | Redis (instances dédiées par usage : cache d'une part, registre partagé SSH Web éphémère d'autre part, ADR-0215) |
| Recherche | Déchiffrement à la volée, borné (ADR-0080) ; pas d'OpenSearch |
| Bus temps réel | NATS |
| Streaming durable | Kafka |
| Stockage objet | API S3-compatible (SeaweedFS en Compose ; endpoint externe configurable) |
| Service mesh (data plane) | Envoy |
| Reverse proxy / edge | Traefik |
| Observabilité | Prometheus, Grafana, Loki, Tempo, OpenTelemetry |
| Identité | Keycloak + connecteurs fédérés |
| Déploiement | Docker, Docker Compose, Helm, Kubernetes, K3s, OpenShift |
| CI/CD | GitHub Actions, GitLab CI |

## Exigences non fonctionnelles (aperçu)

Ces points seront détaillés dans les guides `docs/deployment/high-availability.md` et `docs/deployment/disaster-recovery.md` ; à ce stade, ils orientent déjà des choix structurants :
- **Haute disponibilité** : tous les microservices sont conçus stateless-first, état externalisé (PostgreSQL, Redis, stockage objet S3-compatible), permettant réplication horizontale. Redis porte aussi le registre éphémère des rattachements SSH Web ; une perte de ce registre ferme les relais navigateur et bloque les nouveaux rattachements (ADR-0215).
- **Scalabilité** : la couche proxy est le composant le plus consommateur en ressources (sessions actives) — dimensionnement indépendant du reste du système.
- **Reprise d'activité** : la séparation Vault / Audit / Session store permet des stratégies de sauvegarde et de restauration différenciées selon la criticité.

## Risques architecturaux identifiés

| Risque | Impact | Traitement prévu |
|---|---|---|
| Complexité opérationnelle du double bus (NATS + Kafka) | Charge d'exploitation accrue | ADR dédié, runbooks d'exploitation |
| Surface d'attaque de la couche proxy (point de détention des secrets) | Critique | Durcissement, scoping Vault strict par proxy, purge mémoire, tests de sécurité dédiés |
| Dépendance à des connecteurs d'identité tiers hétérogènes (AD, Entra ID, SAML, OIDC) | Risque d'incohérence de mapping des identités | Modèle d'identité canonique interne + SCIM comme source de vérité de provisioning |
| Volume de données d'enregistrement de session (vidéo + commande) | Coût de stockage, rétention | Politique de rétention configurable et cycle de vie du stockage objet |
