# Matrice de comparaison des fonctionnalités

> Statut : **analyse à relire**. Sources : [analyse des dépôts](repository-analysis.md), commits et chemins qui y sont cités. Ce document ne décide rien : il classe. Une capacité ne devient un travail qu'avec un ADR au statut `Accepté` (voir l'[analyse des écarts](architecture-gap-analysis.md)).

## 1. Légende

| Code | Sens |
|---|---|
| **P** | production : code complet, testé ou en service au commit lu |
| **Pa** | partiel : une partie du périmètre, ou une limite de sécurité notable |
| **X** | expérimental |
| **D** | documenté ou conçu seulement (pour OpenBastion : ADR au statut `Proposé`) |
| **EE** | présent seulement dans une édition fermée, hors du dépôt public |
| **—** | absent |
| **n.c.** | non constaté : la lecture n'a pas permis de conclure |

Colonnes des dépôts : **OB** OpenBastion (`7675c9a`) · **Or** Orion Belt · **Cv** Casvisor · **Va** Vauban · **Bo** BastionOS Community · **Wb** Werbot · **Rg** RustGuac · **Wg** Warpgate · **Js** JumpServer (Core) · **Ot** OneTerm.

Priorités, pour OpenBastion :
- **P0** : ferme un écart de sécurité ou retire un écran simulé, sans dépendance nouvelle ; à faire en premier.
- **P1** : forte valeur pour le périmètre v0.0.1/v0.0.2 de la [feuille de route](../roadmap.md), coût maîtrisé.
- **P2** : valeur réelle, coût ou dépendances plus lourds, ou aval d'un P1.
- **P3** : différenciant ou hors périmètre actuel ; à rediscuter avec le propriétaire avant toute conception.

Une capacité qu'OpenBastion a déjà, et mieux, n'est pas reprise : elle figure en section 4.

## 2. Matrice de présence

### 2.1 Contrôles de connexion

| Id | Capacité | OB | Or | Cv | Va | Bo | Wb | Rg | Wg | Js | Ot |
|---|---|---|---|---|---|---|---|---|---|---|---|
| F01 | Garde d'adresse cible au `connect`, après DNS (boucle locale, lien local, métadonnées, services de la pile) | Pa | — | Pa | P | P | n.c. | Pa | n.c. | n.c. | — |
| F02 | Réévaluation des sessions ouvertes quand un droit change, et coupure | — | Pa | P | P | P | P | n.c. | P | n.c. | Pa |
| F03 | Certificats SSH éphémères par session vers la cible | — | — | — | — | P | P | — | P | P | — |
| F36 | MFA hors bande pour clients natifs (lien d'approbation, écran d'attente) | Pa | — | Pa | — | Pa | P | — | P | — | — |
| F37 | Mandats pour clients natifs, à usage limité et liés à l'IP | D | — | P | P | P | P | — | P | P | — |

### 2.2 Enregistrement et audit

| Id | Capacité | OB | Or | Cv | Va | Bo | Wb | Rg | Wg | Js | Ot |
|---|---|---|---|---|---|---|---|---|---|---|---|
| R01 | *(référence)* Enregistrements chiffrés au repos | P | Pa | — | — | P | — | — | — | — | — |
| F05 | Intégrité des enregistrements : chaîne des segments, manifeste signé, vérification, bannière | Pa | — | — | Pa | Pa | P | — | — | — | — |
| F06 | Audit chaîné avec points de contrôle signés et ancrés hors de l'hôte | Pa | — | — | P | P | Pa | — | — | — | — |
| F07 | Export SIEM (syslog TLS, CEF ou OCSF, livraison ordonnée) | — | Pa | P | — | EE | P | — | Pa | P | — |
| F08 | Explorateur du journal d'audit (filtres, lien profond) | Pa | P | P | Pa | P | P | n.c. | P | P | P |
| F09 | Lecteur : commandes cliquables, carte d'activité, saut des silences | Pa | Pa | P | P | P | P | P | P | n.c. | P |

### 2.3 Sessions

| Id | Capacité | OB | Or | Cv | Va | Bo | Wb | Rg | Wg | Js | Ot |
|---|---|---|---|---|---|---|---|---|---|---|---|
| F10 | Liste globale des sessions actives, terminaison unitaire et groupée | Pa | Pa | P | P | P | P | P | P | P | P |
| F11 | Politiques de commande (alerter, refuser, mettre en revue), classification shell et SQL | — | Pa | P | — | P | P | — | — | Pa | Pa |
| F12 | Partage de session, prise en main, invité par lien | D | — | P | — | P | EE | Pa | — | P | Pa |
| F13 | Filigrane d'identité | — | — | P | — | P | — | n.c. | — | P | Pa |

### 2.4 Autorisation et gouvernance

| Id | Capacité | OB | Or | Cv | Va | Bo | Wb | Rg | Wg | Js | Ot |
|---|---|---|---|---|---|---|---|---|---|---|---|
| F14 | Explication d'accès, simulation, accès effectif | — | P | — | — | P | P | — | — | n.c. | Pa |
| F15 | Conditions de politique : horaires (fuseau), CIDR source, dates de validité | Pa | Pa | P | Pa | P | P | n.c. | Pa | P | P |
| F16 | Approbation multi-étapes ou quorum, workflow versionné | D | — | — | — | EE | EE | — | — | P | Pa |
| F17 | Règles de connexion à la plateforme (CIDR, heure, client → refuser, revue, MFA) | — | — | P | Pa | P | Pa | — | Pa | P | — |
| F18 | Rapports de conformité, droits « à la date de », export CSV/PDF | Pa | P | P | — | EE | EE | Pa | — | P | Pa |
| F19 | Gel ciblé ou total, levée au quorum | — | — | — | — | P | Pa | — | — | Pa | — |
| F20 | Signaux de risque sur les demandes, auto-approbation bornée | D | P | — | Pa | EE | EE | — | — | — | — |

### 2.5 Inventaire et identités

| Id | Capacité | OB | Or | Cv | Va | Bo | Wb | Rg | Wg | Js | Ot |
|---|---|---|---|---|---|---|---|---|---|---|---|
| F21 | Tags, groupes d'actifs, arborescence, état mesuré | D | Pa | P | P | P | P | P | Pa | P | P |
| F22 | Cycle de vie des identités : utilisateurs et groupes par l'API, groupes IdP → rôles, resynchronisation | Pa | P | Pa | P | P | P | Pa | P | P | Pa |
| F23 | SAML, SCIM | — | — | Pa | — | EE | EE | — | — | Pa | — |

### 2.6 Secrets

| Id | Capacité | OB | Or | Cv | Va | Bo | Wb | Rg | Wg | Js | Ot |
|---|---|---|---|---|---|---|---|---|---|---|---|
| F25 | Rotation au-delà de SSH (Windows, bases), vérifiée par reconnexion | — | — | P | — | P | EE | — | — | P | D |
| F26 | Découverte de comptes et constats de risque | — | — | P | — | EE | — | — | — | P | — |
| F27 | Références vers un coffre externe (`secret://…`, préfixes autorisés) | — | — | — | — | P | P | P | P | P | — |
| F28 | Identifiants applicatifs (A2A), rotation A/B | — | — | — | Pa | — | — | — | — | P | P |

### 2.7 Protocoles et portée réseau

| Id | Capacité | OB | Or | Cv | Va | Bo | Wb | Rg | Wg | Js | Ot |
|---|---|---|---|---|---|---|---|---|---|---|---|
| F29 | Proxy PostgreSQL (wire) | Pa | — | P | P | P | P | — | P | EE | Pa |
| F30 | Proxy MySQL / MariaDB (wire) | — | — | P | P | P | P | — | P | EE | Pa |
| F31 | Proxy Kubernetes (impersonation, audit exec/attach) | — | P | P | — | P | — | — | P | P | — |
| F32 | Proxy HTTP(S) inverse | — | — | P | — | — | — | — | P | Pa | X |
| F33 | Navigateur isolé avec remplissage caché | — | — | Pa | — | Pa | — | Pa | — | Pa | — |
| F34 | Telnet | — | — | P | — | P | P | n.c. | — | P | Pa |
| F35 | Agents réseau sortants | D | P | P | — | EE | P | — | — | — | — |
| F41 | Tunnels industriels (OT/IACS) avec contrôle de famille de protocole | — | — | — | P | — | — | — | — | — | — |

### 2.8 Intégrations

| Id | Capacité | OB | Or | Cv | Va | Bo | Wb | Rg | Wg | Js | Ot |
|---|---|---|---|---|---|---|---|---|---|---|---|
| F38 | Notifications dans l'application, préférences, politique d'administration | Pa | P | P | Pa | Pa | Pa | — | — | P | Pa |
| F39 | Configuration déclarative (GitOps) : plan, garde de suppression | — | — | — | — | — | — | — | P | — | — |
| F40 | Gouvernance des agents IA par MCP (tâche déclarée, revue humaine par outil) | — | — | X | X | — | P | — | — | P | — |

## 3. Catalogue priorisé

Colonnes demandées : dépôt de référence, description, implémentation frontend observée, implémentation backend observée, maturité de la référence, qualité de sécurité de la référence, qualité UX, pertinence pour OpenBastion, complexité, dépendances, stratégie d'intégration. Échelle : faible / moyenne / forte. La stratégie est toujours une **réimplémentation indépendante** (voir [licences](license-compliance.md)). Le détail de l'intégration (service propriétaire, API, événements, base) est dans l'[architecture d'intégration](../architecture/feature-integration.md).

### 3.1 P0

| Id | Réf. | Description | Frontend observé | Backend observé | Maturité | Sécurité réf. | UX | Pertinence | Complexité | Dépendances | Stratégie |
|---|---|---|---|---|---|---|---|---|---|---|---|
| F01 | Bo `targetguard`, Va superviseur | Refuser à la composition de socket, après DNS, toute adresse de boucle locale, lien local, multicast, non spécifiée ou de la pile ; liste d'exceptions déclarée | aucun | `net.Dialer.Control` (Bo) ; socket ouverte par un tiers (Va) | P | forte | — | forte : nos `net.Dial` de session n'ont pas de garde | faible | aucune | **Améliorer** : généraliser le contrôle de `ssh_tunnel.go:355` dans `pkg/proxycore`, utilisé par chaque proxy |
| F02 | Cv `live_session.go`, Wb, Bo, Wg | Une session ouverte est réévaluée quand sa politique, son compte, sa fenêtre ou l'utilisateur changent, et coupée avec un motif audité | bandeau de fin de session | vérificateur périodique et à l'événement | P | forte | moyenne | forte : le Broker ne réévalue rien | moyenne | Authorization, Broker, proxys | **Concevoir** : nouveau ADR, réutilise la terminaison existante |
| F05 | Wb `signer.go`, `verify.go` | Chaîne d'empreintes des segments, manifeste signé à la clôture, vérification côté serveur, bannière dans le lecteur | bannière « vérifié / échec » | SHA-256 chaîné, Ed25519 | P | forte (sans chiffrement chez Wb) | forte | forte : nos segments ne sont pas chaînés | moyenne | Video Recorder, Command Recorder, Transit | **Améliorer** : s'ajoute au chiffrement existant |
| F08 | Wb audit, Wg `LogViewer` | Journal d'audit lisible par l'Admin UI, filtres dans l'URL, `?id=` ouvre le détail | table virtualisée, tiroir | lecture paginée | P | moyenne | forte | forte : l'onglet Journal est simulé | moyenne | ADR-0212 (proposé), Gateway, Audit | **Réutiliser** la conception d'ADR-0212, à accepter |
| F10 | tous | Lister toutes les sessions actives autorisées, terminer une ou plusieurs avec un motif obligatoire | liste vivante, tiroir de terminaison | liste et terminaison groupée | P | moyenne | forte | forte : l'onglet « live » est simulé (ADR-0195) | moyenne | Broker, proxys | **Améliorer** : étendre `GET /sessions` et la terminaison existante |

### 3.2 P1

| Id | Réf. | Description | Frontend observé | Backend observé | Maturité | Sécurité réf. | UX | Pertinence | Complexité | Dépendances | Stratégie |
|---|---|---|---|---|---|---|---|---|---|---|---|
| F03 | Wb, Wg, Js, Bo | Le proxy génère une clé éphémère, OpenBao (moteur SSH) la signe pour 5 min et le principal du compte ; la cible fait confiance à la CA | assistant de configuration de la CA | moteur SSH OpenBao | P | forte | moyenne | forte : supprime le mot de passe cible stocké | moyenne | OpenBao SSH, Vault, proxy SSH | **Concevoir** (ADR) ; compatible ADR-0003 : la clé privée ne quitte pas le proxy |
| F06 | Bo `checkpoint.go`, Va `worm.rs` | Point de contrôle signé périodique sur la tête de la chaîne, signé par une clé Transit non exportable, et copié hors de l'hôte | bouton « vérifier la chaîne » | Ed25519 via Transit | P | forte | moyenne | forte : l'ancre est un fichier local | moyenne | Audit, Transit, stockage objet | **Améliorer** ADR-0192 |
| F07 | Wb `audit/export`, Js syslog TLS | Puits d'export : syslog TLS RFC 5424/5425, CEF, OCSF ; outbox, ordre garanti par puits, attestation chaînée | page des puits avec santé | outbox, reprise | P | forte | moyenne | forte : exigence des clients | moyenne | Audit (outbox déjà présente pour les webhooks) | **Concevoir** (ADR) en réutilisant l'outbox |
| F09 | Cv, Wg, Rg | Liste des commandes qui positionne la lecture, carte d'activité, saut des silences | lecteur unifié | index de commandes | P | — | forte | forte | moyenne | Command Recorder, marqueurs (ADR-0111) | **Améliorer** le lecteur existant |
| F11 | Wb `shellclass`, Bo `cmdpolicy`, Cv | Politiques de commande par compte : alerter, refuser, mettre en revue ; classification par analyse shell ou SQL ; refus quand la commande est illisible | éditeur avec essai à blanc, boîte de revue | analyse au proxy | P | moyenne (contournable par nature) | forte | forte | forte | proxy SSH, Authorization, Workflow | **Concevoir** (ADR) ; présenté comme aide à l'audit, jamais comme frontière |
| F14 | Or `explain.go`, Bo simulation, Wb `CheckAccess` | Pourquoi un accès est permis ou refusé ; simulation d'une politique avant publication ; accès effectif d'un utilisateur | panneau d'explication | PDP en mode explication | P | forte (lecture seule) | forte | forte | faible | Authorization | **Améliorer** le PDP |
| F15 | Js, Cv, Bo, Ot | Conditions de fenêtre horaire avec fuseau IANA, CIDR source et dates de validité | éditeur hebdomadaire | évaluation au PDP et à l'ouverture | P | forte | moyenne | forte : ABAC partiel aujourd'hui | moyenne | Authorization, Broker | **Améliorer** ADR-0114, additivement |
| F16 | Js workflow, Ot demandes | Étapes multiples, quorum, demandeur exclu, demande figée sur les révisions de la politique, idempotence | concepteur de workflow, minuterie | moteur versionné | P | forte | forte | forte | forte | Workflow (CHECK `step_number=1` à lever par une nouvelle migration) | **Réutiliser** ADR-0126 (proposé) en l'enrichissant |
| F21 | Cv arbre, Js nœuds, Rg dossiers | Tags, groupes d'actifs, arborescence filtrable, état mesuré par le serveur | arbre avec compteurs | tables d'association | P | — | forte | forte | moyenne | Vault, Authorization | **Réutiliser** ADR-0211 (proposé) |
| F22 | Or `idp.go`, Wg LDAP, Js | Utilisateurs et groupes administrés par l'API publique, mapping des groupes IdP vers les rôles, resynchronisation et révocation | écrans utilisateurs, groupes et rôles | annuaire | P | forte | forte | forte : utilisateurs créés par la CLI seulement | moyenne | Authentication, Authorization | **Concevoir** (ADR) |
| F29 | Wg, Bo, Va, Cv | Câbler le proxy PostgreSQL existant : écouteur, ticket, injection, journal des requêtes, TLS amont `verify-full` par défaut | console SQL | proxy wire | P | moyenne (Bo : TLS `prefer`) | moyenne | forte : v0.0.1 | forte | ADR-0139 (accepté), ADR-0140 (proposé) | **Améliorer** la bibliothèque existante |

### 3.3 P2

| Id | Réf. | Description | Maturité réf. | Pertinence | Complexité | Dépendances | Stratégie |
|---|---|---|---|---|---|---|---|
| F12 | Bo SharePanel, Cv, Js | Partage avec passage de contrôle et invité par lien en salle d'attente | P | moyenne | forte | ADR-0206 | Réutiliser ADR-0206, étendre aux invités |
| F17 | Cv, Bo, Js | Règles de connexion à la plateforme | P | moyenne | moyenne | Authentication | Concevoir (ADR) |
| F18 | Or rapports, Cv, Js | Attribution de chaque session à son autorisation, droits à une date, CSV/PDF | P | forte (v0.0.2 Reporting) | moyenne | Audit, historique des droits | Concevoir (ADR) |
| F19 | Bo panicmode | Gel ciblé ou total, levée au quorum, raison et MFA | P | moyenne | moyenne | Broker, Authorization | Concevoir (ADR) |
| F20 | Or risk, Va anomalies | Signaux explicables, auto-approbation bornée | P | moyenne | moyenne | ADR-0128 | Réutiliser ADR-0128 |
| F23 | Js | SAML, puis SCIM | P | moyenne | forte | F22 | Concevoir (ADR) |
| F25 | Cv, Js, Bo | Rotation Windows et PostgreSQL, vérifiée par reconnexion | P | forte | forte | Vault, proxys | Améliorer la rotation SSH |
| F26 | Cv, Js | Constats de comptes faibles, anciens, non gérés, `authorized_keys` modifiés | P | moyenne | forte | F25, ADR-0118 | Concevoir |
| F30 | Wg, Wb | Proxy MySQL / MariaDB | P | moyenne | forte | F29 | Concevoir après F29 |
| F31 | Wg, Or, Cv | Proxy Kubernetes à impersonation, audit structuré | P | moyenne (v0.0.1) | forte | nouveau proxy | Concevoir (ADR, décision de service) |
| F32 | Wg proxy | Proxy HTTP(S) lié à l'hôte, isolation de même origine | P | moyenne (v0.0.2) | forte | nouveau proxy | Concevoir (ADR) |
| F35 | Or, Cv, Wb | Agents sortants | P | forte (v0.0.3) | forte | ADR-0102 à 0110 | Réutiliser ces ADR |
| F37 | Va mandats, Cv jetons BD | Secrets clients natifs liés à l'IP, à usage limité | P | moyenne | moyenne | ADR-0213 | Réutiliser ADR-0213 |
| F38 | Or, Js | Notifications dans l'application et préférences | P | moyenne | moyenne | webhooks existants | Concevoir |

### 3.4 P3

| Id | Réf. | Description | Pourquoi P3 |
|---|---|---|---|
| F13 | Cv, Bo, Js | Filigrane | dissuasion seulement, dessiné par le client |
| F27 | Wg, Wb | Références `secret://` vers un KV externe | OpenBastion garde ses secrets dans son coffre (ADR-0003) ; à rediscuter selon les clients |
| F28 | Js, Ot | Identifiants applicatifs A2A | élargit la mission du coffre ; décision produit |
| F33 | Cv, Bo | Navigateur isolé (Chromium) | dépendance lourde, surface d'attaque forte |
| F34 | Cv, Bo, Wb | Telnet | jambe en clair par nature ; v0.0.2 |
| F36 | Wg | MFA hors bande, écran d'attente RDP | utile ; ADR-0134 couvre déjà le step-up SSH |
| F39 | Wg | GitOps | dépend d'une API d'administration complète (F22) |
| F40 | Va, Wb, Cv, Js | Gouvernance des agents IA (MCP) | nouveau protocole, nouveau modèle de menace ; décision produit |
| F41 | Va | OT/IACS | hors du périmètre annoncé |

## 4. Ce qui n'est pas repris

| Capacité vue ailleurs | Pourquoi pas | Ce qu'OpenBastion a |
|---|---|---|
| Chiffrement des enregistrements | déjà fait | segments vidéo et entrées de commande chiffrés par enveloppe |
| Injection du secret par le proxy | déjà fait | ADR-0097 |
| Épinglage clé d'hôte / CA / TLS | déjà fait, et sans TOFU | ADR-0039, ADR-0048 |
| Observation en lecture seule | déjà fait pour RDP/VNC | ADR-0205 |
| Break-glass | déjà fait, plus strict que tout le lot | ADR-0193 |
| MFA (TOTP, WebAuthn, passkeys, codes) | déjà fait ; le lot fait moins | ADR-0175 à 0181 |
| Révélation du mot de passe (« password view » d'Ot, tickets `view_secret` de Js) | **refusé** : contredit ADR-0003 | injection seulement |
| Agent qui lance le shell en root sur la cible (Or) | **refusé** : retire l'enregistrement par le proxy et le coffre | proxy et coffre |
| Diffusion de saisie vers plusieurs terminaux (Bo, Ot) | **différé** : à reconsidérer seulement avec contrôle de politique par cible | — |
| Politique compilée et décidée à la passerelle (Wb Cedar) | **différé** : une deuxième source de décision ; à revoir avec la haute disponibilité | PDP central (ADR-0114) |
| Console SQL qui lance la CLI native (Ot) | **refusé** : mot de passe en argv ou en environnement | proxy wire (F29) |
