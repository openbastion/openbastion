# Analyse backend

> Statut : **analyse à relire**. Compare les modèles de domaine, les API et les contrôles des neuf dépôts ([analyse](repository-analysis.md)) à ceux d'OpenBastion au commit `7675c9a`. Les propositions renvoient au [catalogue](feature-comparison-matrix.md) (identifiants F‑xx) ; leur intégration est détaillée dans l'[architecture d'intégration](../architecture/feature-integration.md).

## 1. Formes d'architecture

| Forme | Dépôts | Conséquence |
|---|---|---|
| Monolithe à un binaire | Orion Belt, Casvisor, Warpgate, OneTerm, RustGuac | simple à installer. Haute disponibilité absente (Orion Belt : « One gateway ») ou ajoutée après coup (grappe Warpgate) |
| Plan de contrôle et passerelles séparés | Werbot (pools sortants), BastionOS (control plane, passerelles SSH et BD), JumpServer (Core et composants) | la passerelle détient le chemin réseau. Le plan de contrôle détient la décision et, chez BastionOS et JumpServer, les identifiants qu'il remet à usage unique |
| Processus à privilèges séparés sur un hôte | Vauban | isolement le plus fort du lot ; mono-hôte, FreeBSD pour le confinement complet |
| **Microservices à base par service, mTLS** | **OpenBastion** | isolement par identité de service et par base (ADR-0010, une base par service). Le coût, plus de contrats, est déjà payé |

Transport interne : Werbot en ConnectRPC, BastionOS en HTTP/JSON sur mTLS (après avoir abandonné gRPC), Vauban par pipes et bincode, JumpServer en HTTP Signature. OpenBastion est en HTTP/JSON sur mTLS, avec une seule exception gRPC, le Video Recorder (ADR-0050). **Aucune proposition de ce document n'ajoute de transport.** Les bus NATS et Kafka restent l'architecture cible (ADR-0001) : aucune capacité retenue ne les exige à court terme, et une outbox PostgreSQL suffit à chaque fois (section 8).

## 2. Inventaire et actifs

| Modèle | Dépôts | Remarque |
|---|---|---|
| Le compte est l'actif | **OpenBastion** (`privileged_accounts`, clé `(target_host, name)`) | simple ; pas de vue « une machine, plusieurs comptes » |
| Actif typé, comptes rattachés, plateforme | JumpServer (`Asset`, `Platform` avec méthodes d'automatisation), Casvisor (`Asset`, `AssetAccount`, `Platform`) | la plateforme porte la méthode de rotation et d'élévation par OS |
| Arbre de nœuds | JumpServer (`Node`), Casvisor (`AssetNode`), OneTerm (`Node`) | sert à la fois l'affichage et la portée des politiques |
| Tags, sélecteurs | Werbot (labels + `access_binding` par sélecteur), Orion Belt (tags JSONB), BastionOS | une politique par sélecteur prend les nouveaux actifs sans édition |

**Recommandation.** Garder le compte comme unité d'autorisation et d'injection : c'est lui que le coffre connaît. Ajouter tags, groupes et état mesuré dans le Password Vault, comme le prévoit ADR-0211 (F21), avec des politiques capables de viser un tag ou un groupe dans Authorization. Une entité « actif » séparée n'est pas nécessaire tant que la rotation par plateforme (F25) ne l'exige pas ; on rouvrira la question à ce moment-là par un ADR.

## 3. Accès privilégié et proxys

### 3.1 Ce que le lot fait de mieux sur le chemin de connexion

| Patron | Dépôt (chemin) | OpenBastion | Proposition |
|---|---|---|---|
| Garde d'adresse à la composition de socket, après DNS | BastionOS `libs/go/platform/targetguard`, Vauban superviseur | tunnels seulement (`ssh_tunnel.go:355`) ; les sessions appellent `net.Dial` directement | F01 : un `Dialer` commun dans `pkg/proxycore`, avec contrôle d'adresse dans `Control`, utilisé par tous les proxys |
| Jeton de session signé, lié à (utilisateur, cible, protocole, hôte, port, session), courte durée, anti-rejeu | Vauban `shared/src/session_token` | ticket à usage unique et identité mTLS | à évaluer (section 3.3) |
| Remise d'identifiant à usage unique, enveloppée | BastionOS (OpenBao response-wrapping), JumpServer (jeton consommé sous verrou de ligne) | scopes à usage unique du Vault (`vault_scope_grants`) | déjà équivalent ; rien à reprendre |
| guacd ne compose jamais la destination | BastionOS `desktop.go:25-41` | sans objet : RDP/VNC en Go pur (ADR-0071) | — |
| Certificat SSH par session vers la cible | Werbot, Warpgate, JumpServer, BastionOS | mot de passe seulement | F03 |
| TLS amont vérifié par défaut | Vauban (SPKI épinglé) ; **contre-exemples** : BastionOS BD en `prefer`, Warpgate RDP non vérifié, OneTerm `ignore-cert` | épinglage obligatoire (ADR-0039, 0048) | à conserver tel quel pour le proxy BD (F29) : `verify-full` ou épinglage, jamais `prefer` |

### 3.2 Nouveaux protocoles

| Protocole | Meilleure référence | Modèle à retenir | Service OpenBastion |
|---|---|---|---|
| PostgreSQL | Warpgate (`pgwire`), BastionOS, Vauban | ticket comme mot de passe client ; SCRAM vers la cible ; journal de requêtes valeurs masquées (Vauban `mask.rs`) ; fail-closed si le journal ne s'écrit plus | `services/proxy/database-proxy` existe en bibliothèque ; lui donner un binaire (ADR-0139 accepté, ADR-0140 proposé) |
| MySQL / MariaDB | Warpgate, Werbot (classification par l'analyseur TiDB) | même modèle | même service, second écouteur, après PostgreSQL |
| Kubernetes | Warpgate (impersonation forcée, audit exec/attach/port-forward), Orion Belt (RoleBinding JIT avec expiration réconciliée) | proxy d'API qui retire `Authorization` et `Impersonate-*` du client et impose son impersonation ; flux exec enregistrés | nouveau proxy : décision de service, à poser par ADR (voir [écarts](architecture-gap-analysis.md)) |
| HTTP(S) | Warpgate (hôte lié, isolation de même origine, retrait de l'en-tête d'autorisation du bastion) | proxy inverse par hôte ; injection d'en-tête ; jamais de `target_host` venu du client (contre-exemple OneTerm) | nouveau proxy, v0.0.2 |
| Telnet | Werbot (identifiant retiré de la sortie, lignes de connexion non enregistrées) | jambe en clair assumée et affichée | v0.0.2, P3 |

### 3.3 Le jeton de session signé de Vauban : à prendre ou non ?

Le ticket OpenBastion est déjà à usage unique, et chaque proxy authentifie le Broker par mTLS. Le jeton Vauban ajoute une **liaison cryptographique** entre la décision et les paramètres réseau (hôte, port) : un tiers web compromis ne peut pas en fabriquer. Chez OpenBastion, la Gateway ne fabrique pas de ticket, le Broker le fait. Le gain est donc plus faible, sauf pour un scénario : un Broker compromis enverrait le proxy vers une autre destination que celle de la politique. L'épinglage de clé d'hôte (ADR-0039) bloque déjà l'injection du secret vers une autre cible. **Proposition : ne pas l'adopter maintenant**, et le réexaminer avec les agents (ADR-0105, capacité signée par tunnel), qui en ont besoin. Choix renversable.

## 4. Sessions, enregistrement, commandes

| Sujet | Références | OpenBastion | Proposition |
|---|---|---|---|
| Fail-closed de l'enregistrement | Vauban (journal BD qui coupe la connexion), BastionOS (« enregistré avant la cible »), JumpServer (reçu durable, sinon 503) ; **contre-exemple** : Orion Belt (`server.go:1017`) | ADR-0008, sur tous les chemins | rien à reprendre ; ajouter le test « disque plein » au proxy BD dès F29 |
| Intégrité des enregistrements | Werbot (chaîne SHA-256 des blocs, manifeste Ed25519, `Verify`) | SHA-256 par segment (`postgres_store.go:65`), sans chaîne ni manifeste | F05 : `prev_sha256` par segment, manifeste de clôture signé par Transit, route de vérification |
| Révocation vivante | Casvisor (30 s), BastionOS (battement de cœur de 30 s), Werbot (60 s et à chaque instantané), Warpgate (fin de rôle) | aucune | F02 : réévaluation à l'événement de politique, avec filet périodique |
| Commandes | Werbot (classes de risque par analyse shell `mvdan.cc/sh`), BastionOS (`cmdpolicy` shell et SQL, revue), OneTerm (refus quand la commande est illisible), Casvisor (une logique pour terminal, SQL, kubectl, HTTP) | enregistrement et recherche ; ni filtrage ni revue | F11 : moteur de politique de commande dans un nouveau paquet `pkg/cmdpolicy` (`pkg/command` porte déjà les commandes Cobra partagées), appliqué par le proxy ; issues `allow`, `alert`, `deny`, `review` ; **illisible ⇒ `deny`** |
| Liste des sessions actives | tous | `GET /sessions` ne sert que `pending_approval` | F10 : lecture autorisée des sessions actives, et terminaison groupée |
| Observation, prise en main, partage | Casvisor (contrôle annoncé à l'utilisateur, commandes attribuées à l'admin), BastionOS (invité par lien, salle d'attente), Werbot (16 observateurs audités, sans avis) | observation RDP/VNC (ADR-0205) ; CHECK en base : pas d'observation SSH | F12 dans ADR-0206 ; reprendre l'annonce à l'observé, refuser l'observation silencieuse |

## 5. IAM

| Sujet | Références | OpenBastion | Proposition |
|---|---|---|---|
| Fédération | JumpServer (LDAP HA, OIDC, SAML2, CAS, RADIUS), Warpgate (OIDC à déconnexion back-channel, LDAP import), Orion Belt (groupes IdP → droits, sondage) | LDAP/AD, multi-OIDC, Entra | F22 : mapping groupes → rôles et sondage révocatoire ; F23 : SAML puis SCIM |
| Gestion des utilisateurs | Warpgate, Werbot, JumpServer : CRUD par l'API | création par la CLI seulement ; `roles TEXT[]`, pas de table de groupes | F22 : groupes en table, CRUD public sous budget d'actions (ADR-0016) |
| Autorisation | JumpServer (ciblage par attributs), Werbot (Cedar compilé), Casvisor (Casbin par requête), OneTerm (sélecteurs et modèles horaires) | PDP : (rôle, motif ressource, motif action, allow/deny) | F15 : conditions additives (fenêtre, CIDR, validité) ; F14 : mode explication du PDP ; Cedar et Casbin écartés (dépendance, deuxième langage de politique) |
| Rôles d'administration | Warpgate (matrice de ~27 booléens), BastionOS (rôles prédéfinis) | politiques sur ressources et actions, et capacités UI | rien à reprendre : le modèle ressource/action est plus fin |
| Contre-exemples | Orion Belt : opérateurs et admins passent outre les machines ; Casvisor : l'admin d'organisation détient tout | aucun rôle ne court-circuite le PDP | test d'attaque à garder : un `platform-admin` sans politique de session reçoit 403 |

## 6. Secrets

| Sujet | Références | OpenBastion | Proposition |
|---|---|---|---|
| Chiffrement au repos | BastionOS (OpenBao KV seulement), OneTerm (enveloppe AAD liée au contexte), Vauban (HKDF par domaine) ; **contre-exemples** : Warpgate et Casvisor en clair sans clé, JumpServer `SECRET_KEY` sans KDF, Werbot sans AAD | enveloppe Transit, AAD par service (`transit_kms.go:23`) | évaluer une AAD **par ligne** (identifiant du compte et version), en plus de celle de service : le cas Werbot (permutation de chiffrés entre lignes) est un test d'attaque à écrire |
| Rotation | Casvisor (OS, réseau, BD ; vérifiée par reconnexion), JumpServer (76 manifestes Ansible), BastionOS (manuelle : POSIX, clés, Windows, BD) | SSH seulement, via `chpasswd` | F25 : Windows et PostgreSQL d'abord, toujours vérifiés par reconnexion ; pas d'Ansible (dépendance GPL-3.0 et exécution distante générique) |
| Découverte | Casvisor, JumpServer | aucune | F26, après F25 |
| Certificats éphémères | voir F03 | — | moteur SSH d'OpenBao, déjà dans la pile |

## 7. Gouvernance

| Sujet | Références | OpenBastion | Proposition |
|---|---|---|---|
| Workflow | JumpServer : versions immuables, conditions, quorum, transfert, CC, délais, demandeur exclu, 409 au doublon. OneTerm : demande figée sur les révisions, idempotence | une étape (`CHECK step_number = 1`) | F16, dans ADR-0126 : migration additive qui lève le CHECK dans une nouvelle migration (ADR-0030) |
| Revue de connexion et de commande | Casvisor, BastionOS | approbation de session | F11 (commandes) ; confirmation par session déjà couverte par l'approbation |
| Risque | Orion Belt (signaux capturés, auto-approbation bornée), Vauban (4 détecteurs explicables) | 3 règles d'alerte statiques ; ADR-0128 proposé | F20, règles explicables seulement |
| Gel | BastionOS (ciblé, total, levée au quorum) | terminaison unitaire | F19 |
| Rapports | Orion Belt (`permission_history`, attribution de chaque session) | rapport d'activité (ADR-0160) | F18, avec un historique des droits append-only côté Authorization |

## 8. Audit et intégrations

| Sujet | Références | OpenBastion | Proposition |
|---|---|---|---|
| Chaîne | Vauban (BLAKE3 et sceaux Ed25519, limite connue : troncature après le dernier sceau), BastionOS (SHA-256 par organisation, trigger append-only, points de contrôle Transit) | HMAC v3, archives, ancres dans un fichier local | F06 : point de contrôle signé par Transit, copié hors de l'hôte ; la clé HMAC ne change pas |
| Export | Werbot (OCSF, CEF, syslog TLS, OTLP, ordre par puits, chaîne par puits), JumpServer (syslog TLS/mTLS) | webhooks d'alerte avec outbox | F07 : outbox par puits, au moins une fois, ordre par puits, numéro de séquence et empreinte chaînée dans chaque message |
| Lecture | Warpgate, Werbot | route absente ; ADR-0212 proposé | F08 |
| Notifications | Orion Belt (préférences dans une politique d'admin, modèles) | webhooks Slack, Teams | F38 |
| API et SDK | Orion Belt (parité CLI/SDK/API par manifeste), Werbot (`buf breaking`, gel du SDK), Warpgate (diff OpenAPI en CI) | OpenAPI 4 968 lignes, contrats additifs | ajouter un contrôle de rupture OpenAPI en CI (P2, sans ADR fonctionnel) |
| Observabilité | BastionOS, Orion Belt (OTel, Prometheus) | `/metrics` manuel | ADR-0120/0121/0124 (proposés) ; hors de ce benchmark |

## 9. Défauts récurrents, et le test qui les attrape chez nous

| Défaut vu | Dépôts | Test d'attaque à écrire (ou à garder) avant d'adopter la capacité voisine |
|---|---|---|
| TOFU des clés d'hôte | Cv, Bo, Wb, Wg, Ot | une cible sans empreinte épinglée ⇒ refus et aucun secret envoyé (existant, ADR-0039) |
| TLS amont `prefer` ou non vérifié | Bo (BD), Wg (RDP), Ot (RDP) | proxy BD : certificat d'une autre autorité ⇒ refus avant SCRAM |
| Enregistrement fail-open | Or | journal ou recorder indisponible ⇒ session refusée (existant), et coupure en cours de session |
| Chiffrement optionnel | Wg, Cv, Or | démarrage sans clé ⇒ le service refuse de démarrer |
| Secrets en `argv` ou en environnement global | Ot | aucune CLI de cible n'est lancée ; le proxy parle le protocole |
| Jeton dans l'URL | Or, Ot, Cv | un jeton en paramètre de requête ⇒ 400 et pas d'authentification |
| Administrateur qui passe outre le PDP | Or, Cv | `platform-admin` sans politique de session ⇒ 403 |
| Chiffré sans AAD de ligne | Wb | chiffré d'un compte A recopié sur le compte B ⇒ déchiffrement refusé (à écrire) |
| Destination venue du client | Ot (`target_host`) | aucun paramètre client ne choisit l'hôte ; la cible vient du compte |
| Composition de socket sans garde | OpenBastion (sessions SSH) | cible résolue en `127.0.0.1`, `169.254.169.254` ou `::1` ⇒ refus avant `connect` (F01) |
