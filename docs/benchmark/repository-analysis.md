# Analyse des dépôts de référence

> Statut : **analyse à relire**, aucun code n'est modifié par ce document. Rédigée le 22 décembre 2026.
> Suite : [matrice des fonctionnalités](feature-comparison-matrix.md) · [UX et frontend](frontend-ux-analysis.md) · [backend](backend-analysis.md) · [écarts d'architecture](architecture-gap-analysis.md) · [licences](license-compliance.md) · [feuille de route d'intégration](../roadmap/feature-integration-roadmap.md) · [architecture d'intégration](../architecture/feature-integration.md).

## 1. Objet et méthode

Neuf PAM ou bastions open source ont été lus **dans leur code source** pour repérer ce qui manque à OpenBastion, ce qu'il fait déjà mieux, et ce qui vaut d'être conçu chez nous. Rien n'a été copié, construit ni exécuté : chaque dépôt a été cloné en lecture seule (historique d'un seul commit), hors de l'arbre d'OpenBastion. Les chiffres de taille viennent de `find` et `wc` au commit indiqué ; les licences, du fichier `LICENSE` et des métadonnées de paquet ; les constats, des chemins cités dans chaque fiche. Une affirmation sans chemin est une déduction et le dit.

| Dépôt | Origine | Commit lu | Date | Licence (fichier `LICENSE`) |
|---|---|---|---|---|
| Orion Belt | `github.com/orion-belt-dev/orion-belt` | `86202add923c` (v1.8.0) | 2026-12-20 | AGPL-3.0-only |
| Casvisor | `github.com/casvisor/casvisor` | `1667edd68e55` | 2026-12-20 | Apache-2.0 |
| Vauban | `github.com/rbenaley/Vauban` | `3fc299916d19` (0.9.66) | 2026-12-20 | BSD-2-Clause |
| BastionOS Community | `github.com/su2626/bastionos-community` | `d0b0db718e6d` (1.6.1) | 2026-12-20 | AGPL-3.0-only (BSL 1.1 de 1.3.0 à 1.5.1) |
| Werbot | `github.com/werbot/werbot` | `defa34146e84` | 2026-12-17 | AGPL-3.0-only (cœur) ; Apache-2.0 (`web/`, `sdk/`, `proto/`) |
| RustGuac | `github.com/sol1/rustguac` | `53cc1038a210` (v1.15.4) | 2026-12-15 | Apache-2.0 |
| Warpgate | `github.com/warp-tech/warpgate` | `4d0ccb5e4b0b` (0.32.0) | 2026-12-16 | Apache-2.0 |
| JumpServer | `github.com/jumpserver/jumpserver` | `31c5a0baf53c` | 2026-12-20 | GPL-3.0 |
| OneTerm | `github.com/veops/oneterm` | `600db5719ba5` | 2026-12-17 | AGPL-3.0 |

Grille de lecture commune (quatorze rubriques) : identité, licence et provenance, architecture, frontend, modèle de domaine, authentification et autorisation, protocoles, sessions et audit, secrets, gouvernance, intégrations, qualité de sécurité, maturité par fonctionnalité, dix idées. Les niveaux de maturité utilisés partout : **production** (code complet, testé ou en service), **partiel**, **expérimental**, **documenté seulement**, **édition fermée** (le code est dans un dépôt privé), **absent**.

Référence de comparaison : OpenBastion au commit `7675c9a` (63 migrations, 86 chemins dans `docs/api/rest/openapi.yaml`, ADR-0001 à ADR-0216), inventorié dans le code par la même méthode (section 11).

## 2. Vue d'ensemble

```mermaid
quadrantChart
    title Couverture fonctionnelle et rigueur de securite (lecture qualitative)
    x-axis Couverture faible --> Couverture large
    y-axis Securite faible --> Securite forte
    quadrant-1 Large et rigoureux
    quadrant-2 Etroit et rigoureux
    quadrant-3 Etroit et fragile
    quadrant-4 Large et fragile
    OpenBastion: [0.45, 0.88]
    Vauban: [0.42, 0.85]
    BastionOS: [0.70, 0.78]
    Werbot: [0.62, 0.74]
    Warpgate: [0.66, 0.55]
    JumpServer: [0.88, 0.50]
    Casvisor: [0.85, 0.42]
    Orion Belt: [0.50, 0.40]
    OneTerm: [0.55, 0.25]
    RustGuac: [0.40, 0.30]
```

Ce placement est un jugement d'ingénieur fondé sur les fiches ci-dessous, pas une mesure. Il résume la conclusion principale : **OpenBastion est parmi les plus rigoureux, mais le plus étroit en protocoles et en gouvernance**. Ses concurrents directs en rigueur (Vauban, BastionOS, Werbot) sont aussi ceux dont il a le plus à apprendre ; les plus larges (JumpServer, Casvisor) sont surtout une source de fonctionnalités à reconcevoir, pas de code.

| Dépôt | Langage, taille | Persistance | Tests (indicateur) | Forme |
|---|---|---|---|---|
| Orion Belt | Go ~82 k lignes (36,8 k de tests), React ~11 k | PostgreSQL, disque local | 171 fichiers de tests Go, aucun test frontend | binaire unique + agents |
| Casvisor | Go ~70 k, React/TS ~31 k | SQLite ou MySQL (XORM), S3 | 6 fonctions de test ; job de test CI commenté | monolithe Beego |
| Vauban | Rust ~477 k (tests compris), Askama/HTMX | PostgreSQL (Diesel), WORM local | ~9 700 tests, proptest | appliance multi-processus FreeBSD |
| BastionOS | Go ~244 k, React ~94 k | PostgreSQL avec RLS, OpenBao, S3 | 312 fichiers de tests Go, 93 web | services Go + guacd |
| Werbot | Go ~154 k (+195 k de tests), Svelte ~22 k | PostgreSQL (sqlc), FS ou S3 | 1 394 fichiers de tests, 22 fuzzers, redteam | serveur + passerelles en pools |
| RustGuac | Rust ~44 k, JS vanilla | SQLite + OpenBao KV | 561 tests Rust, 117 Playwright | axum + guacd |
| Warpgate | Rust ~117 k (hors vendor), Svelte ~25 k | SQLite (défaut), PostgreSQL, MySQL | 836 tests Rust, 328 tests E2E Python | binaire unique, grappe |
| JumpServer | Python ~224 k (Core seul) | MySQL ou PostgreSQL, Redis, ES | ~269 fichiers de tests | Core Django + composants externes |
| OneTerm | Go ~52 k, Vue 2 | MySQL (GORM AutoMigrate), Redis | 1 fichier de test | binaire unique + services ACL externes |

## 3. Orion Belt

**Ce que c'est.** Passerelle SSH, SCP, RDP, VNC et Kubernetes en Go. Des agents installés sur les cibles ouvrent une connexion SSH inverse vers la passerelle (`pkg/agent/agent.go`) : la cible n'expose aucun port, et l'agent, qui tourne en root, lance lui-même le shell sous l'utilisateur demandé. Il n'y a donc **aucun identifiant de cible** ni coffre.

**Points forts à retenir.**
- Explication d'accès (`pkg/auth/explain.go`, `AccessExplanationPanel.tsx`) : la décision et la chaîne qui l'a produite (droit, demande, rôle, motif, approbateur, date), dans l'API, la CLI, le message de refus SSH et l'interface.
- Signaux de risque sur chaque demande et politique bornée (`pkg/api/risk.go`, `docs/RISK.md`) : auto-approbation seulement pour une sensibilité faible et une durée de 24 h au plus, escalade vers un administrateur sinon.
- Historique des droits en table append-only sans clé étrangère (`permission_history`), qui sert la revue d'accès « à la date de » et les rapports SOC 2 / ISO 27001 / PCI rattachant chaque session à ce qui l'a autorisée (`pkg/api/reports_compliance.go`).
- Groupes d'IdP résolus en droits ordinaires, avec sondage des jetons de rafraîchissement qui révoque l'utilisateur sorti du groupe (`pkg/api/idp_poll.go`).
- Kubernetes à la demande : un droit approuvé devient un RoleBinding avec annotation d'expiration, réconcilié des deux côtés ; le proxy kubectl retire les en-têtes `Authorization` et `Impersonate-*` du client (`pkg/kube/proxy.go`).
- Parité CLI/SDK/API vérifiée par un manifeste de routes (`sdk/routes.json`, tests `parity_test.go`).

**Faiblesses relevées.**
- Le chemin SSH ouvre la session même si l'enregistrement échoue : un `TODO(security)` le reconnaît (`pkg/server/server.go:1017-1023`). Le terminal web, lui, refuse.
- Les enregistrements sont tenus en mémoire jusqu'à la fin de la session (`pkg/recording/recorder.go:110`). Leur chiffrement est optionnel, et la clé est dérivée par un simple SHA-256.
- Les administrateurs et opérateurs passent outre toute vérification de machine (`pkg/auth/auth.go:36-49`).
- Les jetons sont gardés en `localStorage` et acceptés dans l'URL (`?token=`).
- Les secrets TOTP et de plugins sont en clair en base.
- L'audit n'a pas de chaîne d'intégrité.
- Les approbations ChatOps passent sous une clé d'API unique partagée.

## 4. Casvisor

**Ce que c'est.** Monolithe Go/Beego de la famille Casbin/Casdoor, au périmètre le plus large du lot :
- SSH, RDP en Go pur (via le dépôt externe `casvisor/gordp`), VNC, Telnet ;
- console SQL pour huit moteurs, et proxys wire MySQL et PostgreSQL ;
- proxy kubectl, proxy HTTP par sous-domaine, navigateur Chromium isolé ;
- RD Gateway pour mstsc ;
- serveur MCP pour agents IA, agents réseau sortants, synchronisation cloud (six fournisseurs) ;
- tâches et interpréteur d'un sous-ensemble d'Ansible.

**Points forts à retenir.**
- Une seule logique de règles de commande (Block / Review / Alert, `object/command_rule.go`) appliquée au terminal, au SQL, à kubectl et au HTTP. La revue de commande quatre yeux refuse l'auto-revue (`object/command_review.go:191`).
- Règles de connexion par IP, heure et méthode, avec les actions autoriser, refuser, revue ou MFA ; elles valent aussi sur le clavier interactif SSH (`object/login_rule.go`, `sshgateway/login.go`). Règles par méthode d'accès, par exemple « prestataires : navigateur seulement ».
- Révocation immédiate : un vérificateur réévalue toutes les 30 s les sessions vivantes et coupe les flux kubectl quand un droit change (`object/live_session.go`).
- Analyse de risque des comptes (faibles, anciens, réutilisés, non gérés, privilégiés découverts) avec remédiation groupée (`object/account_risk.go`). Rotation vérifiée en se reconnectant avec le nouveau mot de passe (`object/asset_account_rotate.go`).
- Lecteur de relecture unifié pour terminal, VNC, RDP et navigateur, avec une liste de commandes qui positionne la lecture et un saut des silences (`web/src/pages/SessionReplayPage.tsx`).
- Partage de session par code à six chiffres, en lecture ou en contrôle (`object/session_share.go`).
- Garde-fous MCP (`object/agent_*.go`) :
  - tâche déclarée ;
  - classification SQL ;
  - budgets qui mettent le jeton en pause ;
  - expurgation des secrets et des lignes d'injection de prompt.

**Faiblesses relevées.**
- Sous MySQL sans clé configurée, les identifiants sont gardés en clair (`object/credential.go`). La clé unique est un SHA-256 de la configuration, sans rotation.
- Enregistrements ni chiffrés ni signés ; journal d'audit sans intégrité ; sessions mstsc non enregistrées (`rdgateway/gateway.go:22-23`).
- Clés d'hôte en TOFU.
- RBAC d'API grossier : administrateur ou liste blanche fixe.
- Six tests en tout, et le job de test CI est commenté.

## 5. Vauban

**Ce que c'est.** Appliance Rust à séparation de privilèges dans le style d'OpenSSH. Un superviseur lance jusqu'à onze processus, chacun sous son propre UID et confiné par Capsicum sur FreeBSD (Landlock et seccomp sur Linux, en best-effort). Les processus échangent par pipes et passent des descripteurs avec `SCM_RIGHTS`. Protocoles couverts :
- SSH et SFTP ;
- RDP (IronRDP, réencodé en H.264 et décodé dans le navigateur par WebCodecs) ;
- SQL (MySQL et PostgreSQL) ;
- tunnels industriels IACS ;
- appels d'outils MCP.

**Points forts à retenir.**
- **Jetons de session signés** par le seul service de décision, en signature hybride Ed25519 et ML-DSA-65. Chaque jeton est lié à l'utilisateur, la cible, le protocole, l'hôte, le port et la session, vit 30 s et passe par un cache anti-rejeu (`shared/src/session_token/`, ADR 013 de Vauban). Le tiers web ne peut pas en forger.
- **Le superviseur seul ouvre les sockets sortantes.** Il refuse les cibles en boucle locale et les connexions vers ses propres écouteurs (`vauban-supervisor/src/main.rs:3181-3224`).
- Épinglage obligatoire de la clé d'hôte SSH et du SPKI RDP/MCP ; refus en cas d'absence ou de discordance (`vauban-proxy-ssh/src/session.rs:818-862`).
- Journal WORM : chaîne BLAKE3, sceaux Ed25519 périodiques, vérification hors ligne (`vauban-audit/src/worm.rs`).
- Enregistrements et journaux **fail-closed** : la connexion SQL est coupée si son journal ne peut plus s'écrire (`vauban-proxy-db/src/journal.rs`).
- « Mandats » pour clients natifs : un secret à usage unique émis après TOTP, lié à l'IP, révocable (ADR 011 de Vauban).
- Séparation des tâches inscrite en base (`approval_audit_log`), contestation d'une décision IAM automatique (`src/services/access_contestation.rs`).
- Tableau de bord passif « Bastion Watch », poussé par WebSocket.

**Faiblesses relevées.**
- CSP avec `'unsafe-eval'` à cause de Tailwind exécuté dans le navigateur (`src/middleware/security.rs:59`).
- Clé maîtresse dans un fichier, sans KMS ni rotation implémentée.
- Enregistrements non chiffrés au repos.
- Ni OIDC, ni SAML, ni WebAuthn (seulement documentés).
- Aucun export SIEM.

## 6. BastionOS Community

**Ce que c'est.** Services Go avec PostgreSQL en sécurité par ligne (RLS), OpenBao (KV, Transit, PKI, CA SSH), NATS, Valkey et SeaweedFS. Couverture :
- SSH, SFTP, Telnet ;
- RDP/VNC par guacd ;
- un serveur RDP natif écrit maison ;
- proxys wire PostgreSQL, MySQL, MongoDB, Redis et Kubernetes ;
- navigateur Chromium isolé.

C'est un **open core** : SSO, SCIM, supervision en direct, SIEM, workflows d'accès, rotation planifiée et découverte sont dans un dépôt privé. Le dépôt public garde les interfaces, les pages UI et les opérations OpenAPI marquées `x-bastion-edition`.

**Points forts à retenir.**
- Remise d'identifiant par jeton OpenBao *response-wrapped* à usage unique (TTL ≤ 60 s). La politique OpenBao de la passerelle se limite à `lookup` et `unwrap` (`libs/go/platform/openbao/wrapping.go`).
- guacd ne choisit jamais sa destination : la passerelle compose la cible et lui remet un port en boucle locale (`ssh-gateway/internal/proxy/desktop.go:25-41`).
- Garde d'adresse cible au moment du `connect`, après résolution DNS (`libs/go/platform/targetguard`) : boucle locale, lien local, métadonnées cloud et services de la pile sont refusés.
- Enregistrements chiffrés par AEAD en flux (Tink), clé de données enveloppée par Transit, en-tête authentifié (`libs/go/platform/recording/recording.go`).
- Audit chaîné par organisation, table append-only par trigger, points de contrôle Ed25519 signés par Transit (`controlplane/internal/audit/`).
- Recherche plein texte qui reconstruit le texte affiché et renvoie au moment de la relecture ; chaque recherche est auditée (`libs/go/platform/casttext`).
- Confirmation de connexion, revue de commande et revue de connexion, réunies dans une boîte d'approbations avec comptes à rebours.
- Mode panique : gels ciblés, gel total, levée au quorum (`controlplane/internal/panicmode`).
- Simulation d'accès et de commande ; vue d'accès effectif.

**Faiblesses relevées.**
- **TLS amont des bases en `prefer` par défaut** : pas de vérification du certificat, et repli en clair (`services/db-gateway/internal/dbcore/life.go:125-170`).
- TOFU des clés d'hôte.
- Aucune authentification par clé publique d'utilisateur vers la passerelle.
- Filtrage de commandes par inspection textuelle ; des contournements ont été trouvés puis corrigés.
- Historique BSL (section 4 de [license-compliance.md](license-compliance.md)).
- Vitesse de développement très élevée (≈ 244 k lignes en un mois).

## 7. Werbot

**Ce que c'est.** Passerelle SSH, Telnet, bases de données (PostgreSQL, MySQL, Redis, MongoDB, Elasticsearch) et MCP. L'API est en ConnectRPC/protobuf (186 RPC). Des passerelles en pools ouvrent un tunnel mTLS **sortant** vers le serveur. Le serveur compile toute la politique en un jeu Cedar déterministe et l'envoie aux passerelles, qui décident localement et réévaluent les sessions toutes les 60 s. Une édition entreprise fermée (`werbot-ee`) porte SAML, LDAP, SCIM, les approbations multi-étapes, la modération, la rotation et les puits SIEM commerciaux.

**Points forts à retenir.**
- Classification de risque des commandes shell (lecture, écriture, destructive, privilège, secrets, sortie réseau, opaque) via `mvdan.cc/sh` (`internal/platform/shellclass`). Règles de refus ou d'approbation, et mode « console » qui contrôle chaque ligne (`internal/gateway/console`).
- Intégrité des enregistrements : chaîne SHA-256 des blocs, manifeste signé Ed25519, vérification côté serveur qui relit tout, bannière « vérifié / échec » dans l'interface (`internal/session/{signer,verify}.go`).
- Export d'audit OCSF 1.9 et CEF, par webhook signé, syslog TLS (RFC 5425) ou OTLP. Livraison au moins une fois, dans l'ordre, avec une chaîne d'attestation par puits (`internal/audit/export`).
- Proxy SFTP qui classe chaque opération et résout les chemins par `REALPATH` avant d'appliquer les règles de dossier (`internal/gateway/sftpproxy`).
- Certificats SSH de 5 minutes par session vers la cible ; enrôlement d'hôte (`internal/hostagent`).
- MFA récente (moins de 5 minutes) exigée pour les mutations d'administration, avec une boîte de dialogue qui rejoue l'appel échoué (`web/src/lib/StepUpDialog.svelte`). Confirmation SSH dans le navigateur par code de correspondance.
- Verrous sur un large éventail de cibles ; expiration d'une demande = refus ; break-glass suivi d'une revue obligatoire.

**Faiblesses relevées.**
- `secretbox` scelle sans AAD (`internal/platform/secretbox/secretbox.go`).
- Enregistrements non chiffrés au repos.
- Lignes `audit_event` non chaînées en base.
- TOFU par défaut.
- Observation silencieuse, sans avis à l'observé.
- Contrôles majeurs réservés à l'édition fermée.

## 8. RustGuac

**Ce que c'est.** Passerelle Rust/axum devant guacd (onze correctifs maison), avec SQLite et OpenBao KV comme référentiel. Elle ajoute des chaînes de rebonds SSH, un courtier de tickets SPICE pour Proxmox, des sessions web (Chromium sur Xvnc avec remplissage automatique) et des postes Docker.

**Points forts à retenir.**
- Arborescence de dossiers avec ACL, et ressources multi-protocoles.
- Recherche globale avec facettes.
- Panneaux client : presse-papiers, fichiers, multi-écran, reconnexion.
- Lecteur avec histogramme d'activité et export MP4.
- Vignettes des sessions vivantes.
- Barrières CIDR par protocole contre le SSRF.

**Faiblesses relevées.**
- Aucune vérification de clé d'hôte pour les cibles directes, et TOFU sur les rebonds.
- Enregistrements ni chiffrés ni signés.
- Liens de partage porteurs anonymes.
- Xvnc et CDP locaux non authentifiés.
- Pas d'intégrité d'audit ni de SIEM.
- CSP `unsafe-inline`.
- Notice Apache absente alors que `guacamole-common-js` est embarqué. Le guacd construit lie `libvncclient` (GPL-2.0+).

## 9. Warpgate

**Ce que c'est.** Bastion Rust « transparent » : les clients natifs fonctionnent sans agent ni wrapper. Protocoles :
- SSH (russh) ;
- HTTPS (proxy inverse lié à l'hôte) ;
- MySQL et PostgreSQL (wire) ;
- Kubernetes (impersonation) ;
- RDP et VNC (IronRDP et vnc-rs corrigés et embarqués).

Il fonctionne en grappe actif-actif avec des pairs authentifiés en mTLS épinglé.

**Points forts à retenir.**
- **Approbation web hors bande comme type d'identifiant** (`gateway/OutOfBandAuth.svelte`). Le client natif affiche un lien ; l'utilisateur approuve dans le navigateur, une fois, pour cette cible ou pour toutes pendant une période de grâce.
- Écran d'attente dessiné dans le framebuffer RDP/VNC, qui recueille le TOTP ou l'approbation (`warpgate-desktop-auth`).
- GitOps déclaratif : schéma JSON publié, plan avec différences, garde contre les suppressions massives, objets gérés que l'on peut « libérer », historique (`warpgate-gitops`).
- Rôles d'administration en matrice de ~27 booléens, et composant `PermissionGate` côté UI.
- Attributions de rôles datées ; la révocation termine les sessions vivantes (test `tests/test_role_access_ends_sessions.py`).
- Rendu canvas partagé entre la session web et la relecture ; enregistrement des entrées du spectateur ; carte d'activité dans le lecteur.
- Références `secret://backend/mount/path#field` vers OpenBao, avec une liste de préfixes autorisés par backend. Politique post-quantique pour TLS et SSH.

**Faiblesses relevées.**
- Identifiants en clair si `WARPGATE_ENCRYPTION_KEY` est absente, sans avertissement sous SQLite (`warpgate-common/src/encryption.rs:270-288`).
- TOFU décidé par l'utilisateur final, et mode `Ignore`.
- Vérification TLS RDP désactivée par défaut (`config/target.rs:543`).
- Enregistrements non chiffrés ; audit non chaîné.
- Accessibilité faible : règles a11y désactivées dans `svelte-check`.
- Pas d'i18n, pas de notifications.

## 10. JumpServer

**Ce que c'est.** Le Core Django (API, autorisation, audit, automatisation par Ansible) d'une suite plus large. Lina (interface d'administration), Luna (terminal web) et les composants protocolaires (KoKo, Lion, Chen, Magnus, Razor, Nec…) sont dans d'autres dépôts. Une édition X-Pack fermée porte le proxy RDP natif (Razor), le proxy BD wire (Magnus), le proxy VNC (Nec), la revue de commande, la MFA faciale et la synchronisation cloud.

**Points forts à retenir.**
- Jetons de connexion à usage unique (`authentication/services/connection_token.py:71-125`) :
  - verrou de ligne pendant la libération ;
  - expiration à l'usage ;
  - double contrôle RBAC ;
  - comparaison en temps constant ;
  - audit de chaque divulgation.
- Certificats SSH par session signés par OpenBao, de durée bornée par l'expiration du droit (`authentication/services/ssh_certificate.py`).
- Moteur de workflow versionné : versions publiées immuables, DSL de conditions sur un contexte construit côté serveur, n'importe lequel / tous / quorum, transfert, ajout d'approbateur, délais. Le demandeur est exclu de l'approbation (`tickets/workflow/`, `docs/ticket-workflow-refactor.md`).
- Ciblage par attributs dans les ACL : regex, `ip_in`, `m2m_all`… (`common/db/fields.py:466-660`).
- Contrôles au moment de la connexion : justification, MFA, revue avec fenêtre d'exemption, poussée de compte juste-à-temps, rotation après la session (`acls/models/login_asset_acl.py`).
- Constats de risque sur les comptes (faibles, divulgués, répétés, sudoers ou `authorized_keys` modifiés). Rotation par Ansible : 76 manifestes de plateformes.
- Reçus durables des commandes : sans stockage qui confirme, l'envoi est refusé en 503 (`terminal/backends/command/receipt.py`).
- Identifiants applicatifs avec rotation A/B et retour des clients sur la révision appliquée (`accounts/credential_rotation/`).

**Faiblesses relevées.**
- Clé de chiffrement des champs = `SECRET_KEY` tronquée ou complétée à 32 octets, sans KDF. Des chiffrements ECB restent dans la chaîne de déchiffrement (`common/utils/crypto/`).
- `AutoAddPolicy` et `StrictHostKeyChecking=no` dans l'automatisation.
- `ALLOWED_HOSTS = ['*']`.
- Ni audit chaîné, ni chiffrement des enregistrements.
- Les proxys natifs essentiels sont fermés.

## 11. OneTerm

**Ce que c'est.** Bastion Go/Vue 2 de la suite veops. L'authentification, les rôles, la MFA et l'ITSM sont délégués à des services externes : `acl-api` est fourni en image ; la source de l'ITSM n'est pas dans le dépôt. RDP et VNC passent par guacd. Les bases de données sont servies en lançant la CLI native dans un PTY.

**Points forts à retenir.**
- Demandes d'accès liées aux révisions (`service/pam_request.go`) :
  - la demande fige les révisions de la politique et du rattachement, et devient invalide si l'une change ;
  - clé d'idempotence et empreinte d'intention ;
  - droits datés et révocables ;
  - décisions ITSM signées par HMAC.
- Coffre à enveloppe AES-GCM avec une AAD liée au contexte et des versions d'identifiant (en attente, active, retenue). Les types de secret s'expurgent d'eux-mêmes à l'affichage (`pkg/secret/codec.go`).
- MFA d'élévation par portée (récupérer, politique, faire tourner), liée à la session, valable 300 s (`internal/acl/mfa.go`).
- Reconstruction d'écran des commandes. Le filtrage refuse (« impossible à vérifier ») une commande qu'il ne peut pas reconstruire (`internal/session/parser.go`).
- Règles par sélecteurs (identifiants, regex, tags), modèles horaires hebdomadaires avec fuseau, listes d'IP autorisées.

**Faiblesses relevées.**
- Secrets par défaut livrés, et IV AES-CBC statique (`pkg/utils/aes.go`).
- Proxy web à identifiant de session prévisible, avec un `target_host` libre (risque SSRF, `service/web_proxy/core.go`).
- Mots de passe BD en `argv` ou en `PGPASSWORD` global.
- `ignore-cert` RDP codé en dur (`internal/guacd/conn.go:24`).
- Un seul fichier de test.
- Dépendances frontend vulnérables (axios 0.18, xlsx 0.15).

## 12. Ce qu'est OpenBastion aujourd'hui, à l'aune de ce lot

Inventaire tiré du code au commit `7675c9a`. Les capacités seulement conçues sont rangées comme telles, quel que soit l'état de leur ADR.

| Domaine | Implémenté | Partiel | Conçu seulement (ADR proposé) | Absent |
|---|---|---|---|---|
| Protocoles | SSH (shell, SFTP, SCP, rsync, `-L`/`-W`), RDP Go pur, VNC, terminal et SFTP web (sous drapeau) | PostgreSQL (bibliothèque sans binaire) | profils natifs (0213), multi-écran (0210), redirections (0209) | HTTP, Kubernetes, Docker, Telnet, WinRM, MySQL |
| Sessions | enregistrement texte et vidéo chiffré, relecture à marqueurs, recherche bornée (0080), observation RDP/VNC (0205), terminaison | liste des sessions actives (seulement `pending_approval`, onglet « live » simulé) | prise en main (0206), session pour un tiers (0207) | filtrage de commandes, filigrane, partage |
| Audit | chaîne HMAC v3, archives vérifiables hors ligne (0192), alertes durables (0117), rapport d'activité (0160) | ancrage (fichier local), journal lisible (route absente, onglet simulé) | lecture par la Gateway (0212) | SIEM/syslog, export CSV/PDF |
| Secrets | coffre + Transit OpenBao, AAD par service, injection par le proxy (0097), épinglage clé d'hôte / CA / TLS (0039, 0048), rotation SSH | — | secrets dynamiques (0127) | rotation Windows/BD, clés SSH ou certificats vers les cibles, découverte |
| IAM | local, LDAP/AD, multi-OIDC, Entra, TOTP, WebAuthn, passkeys, codes de récupération, approbation par nombre, verrouillage | ABAC (motifs ressource/action, sans conditions) | — | SAML, SCIM, CRUD utilisateurs/groupes publics, synchronisation de groupes |
| Gouvernance | break-glass quatre yeux plafonné et revu par un tiers (0193), justification, hiérarchie N+1 (0138) | approbation à une étape | workflows multi-étapes (0126), risque (0128), centre de sécurité (0118) | règles de connexion, gel, rapports de conformité |
| Inventaire | comptes à plat (le compte est l'actif) | — | tags et état mesuré (0211) | groupes, arbre, découverte |
| Exploitation | Compose, Trivy, SBOM, attestations | `/metrics` manuel | agents (0102–0110), santé (0120, 0124) | Helm, OTel |

Écarts d'implémentation confirmés en relisant le code pour ce document, et repris dans l'[analyse des écarts](architecture-gap-analysis.md) :
- les sessions SSH composent la cible par un `net.Dial` sans garde d'adresse : `services/proxy/ssh-proxy/internal/interfaces/ssh_server.go:148`, `ssh_terminal.go:180` et `ssh_sftp.go:150`. Seul le tunnel `-L`/`-W` filtre la boucle locale et le lien local (`ssh_tunnel.go:355`) ;
- aucun mécanisme ne réévalue une session ouverte quand une politique change ;
- les segments vidéo portent chacun leur SHA-256 (`video-recorder/internal/infrastructure/postgres_store.go:65`), sans chaîne entre segments ni manifeste signé ;
- aucun filigrane.

Là où OpenBastion **fait déjà mieux que tout le lot**, et doit le rester :
- secrets hors du control plane (ADR-0003) ;
- enregistrer ou refuser sur tous les chemins (ADR-0008) ;
- identité tirée du certificat mTLS (ADR-0010) ;
- audit avant de servir ;
- épinglage obligatoire ;
- enregistrements chiffrés ;
- break-glass revu par un tiers ;
- CSP stricte avec le jeton gardé en mémoire ;
- i18n français et anglais, et outillage d'accessibilité (axe, contrastes) ;
- aucune édition fermée.

## 13. Leçons transverses

1. **Les meilleures idées de sécurité sont des invariants d'architecture, pas des fonctionnalités** : jeton lié et signé (Vauban), socket composée par un tiers de confiance (Vauban, BastionOS), remise d'identifiant à usage unique (BastionOS, JumpServer). OpenBastion en a déjà l'esprit ; il lui manque la généralisation (garde d'adresse, révocation vivante).
2. **L'intégrité de bout en bout est rare.** Seuls Vauban et BastionOS chaînent et signent l'audit. Seul Werbot signe les enregistrements, et sans les chiffrer ; seul BastionOS les chiffre, et sans manifeste signé. OpenBastion peut être le seul à faire les deux.
3. **Le filtrage de commandes n'est jamais une frontière de sécurité.** Tous ceux qui l'implémentent l'écrivent ou ont été contournés (BastionOS PT3-SSH-01/02, Warpgate « audit aid »). À concevoir comme une aide à l'audit et un frein, avec des refus explicites quand la commande est illisible (OneTerm).
4. **L'open core vide le dépôt public de ses contrôles de gouvernance** (Werbot, BastionOS, JumpServer). Les pages UI de BastionOS sans backend illustrent le piège qu'OpenBastion veut éviter avec ADR-0195.
5. **Les défauts dangereux sont partout** :
   - TOFU (Casvisor, BastionOS, Werbot, Warpgate, OneTerm) ;
   - TLS amont non vérifié (BastionOS BD, Warpgate RDP, OneTerm RDP) ;
   - chiffrement optionnel (Warpgate, Casvisor, Orion Belt) ;
   - enregistrement fail-open (Orion Belt).

   Chacun de ces défauts est un test d'attaque à écrire chez nous avant d'adopter la fonctionnalité correspondante.
