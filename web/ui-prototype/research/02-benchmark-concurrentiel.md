# OpenBastion — Benchmark concurrentiel PAM / Bastion

> Recherche documentaire du 27 décembre 2026. Le benchmark porte sur les capacités publiquement décrites, le positionnement et l'organisation UX documentée. Il ne prétend pas avoir exécuté tous les produits. Une capture ou une page publique n'est pas une preuve d'exécution de toutes les fonctions.

## 1. Légende de preuve

| Statut | Sens |
|---|---|
| `VERIFIED` | Fonction testée directement dans une instance ou un parcours reproductible. |
| `DOCUMENTED` | Fonction décrite dans une documentation primaire ou un README du projet. |
| `CODE_ONLY` | Fonction identifiée dans le code, sans test de parcours dans cette étude. |
| `PARTIAL` | Capacité présente mais limitée, simulée ou incomplète dans le périmètre observé. |
| `ABSENT` | Absence confirmée après inspection suffisante du périmètre. Ce statut est rarement utilisé. |
| `UNKNOWN` | Information non déterminée ; ne signifie jamais absence. |
| `PROPOSED` | Opportunité recommandée pour OpenBastion, pas une capacité existante. |

Dans la matrice, `D*` signifie `DOCUMENTED` uniquement par des sources secondaires pour BastionOS. Les codes sont développés dans la légende ; aucun `UNKNOWN` ne doit être interprété comme `ABSENT`.

## 2. Matrice comparative des fonctionnalités

| Fonctionnalité | Orion Belt | Casvisor | Vauban | BastionOS | Werbot | RustGuac | Warpgate | JumpServer | OneTerm | OpenBastion |
|---|---|---|---|---|---|---|---|---|---|---|
| SSH gateway / proxy | DOCUMENTED | DOCUMENTED | DOCUMENTED | DOCUMENTED* | DOCUMENTED | DOCUMENTED | DOCUMENTED | DOCUMENTED | DOCUMENTED | CODE_ONLY |
| RDP / VNC | DOCUMENTED | DOCUMENTED | DOCUMENTED | DOCUMENTED* | UNKNOWN | DOCUMENTED | DOCUMENTED | DOCUMENTED | DOCUMENTED | CODE_ONLY |
| Bases SQL / NoSQL | UNKNOWN | DOCUMENTED | UNKNOWN | DOCUMENTED* | DOCUMENTED | UNKNOWN | DOCUMENTED | DOCUMENTED | DOCUMENTED | CODE_ONLY |
| Kubernetes | DOCUMENTED | DOCUMENTED | UNKNOWN | DOCUMENTED* | DOCUMENTED | UNKNOWN | DOCUMENTED | DOCUMENTED | UNKNOWN | CODE_ONLY |
| HTTP / HTTPS / sites | UNKNOWN | DOCUMENTED | UNKNOWN | UNKNOWN | UNKNOWN | DOCUMENTED | DOCUMENTED | DOCUMENTED | DOCUMENTED | PROPOSED |
| Clients natifs / CLI | DOCUMENTED | DOCUMENTED | UNKNOWN | DOCUMENTED* | DOCUMENTED | UNKNOWN | DOCUMENTED | DOCUMENTED | DOCUMENTED | PROPOSED |
| Workspace navigateur | DOCUMENTED | DOCUMENTED | DOCUMENTED | DOCUMENTED* | DOCUMENTED | DOCUMENTED | DOCUMENTED | DOCUMENTED | DOCUMENTED | PARTIAL |
| Vault / secrets / rotation | UNKNOWN | DOCUMENTED | DOCUMENTED | DOCUMENTED* | UNKNOWN | PARTIAL | UNKNOWN | DOCUMENTED | DOCUMENTED | CODE_ONLY |
| JIT / demande / approbation | DOCUMENTED | DOCUMENTED | DOCUMENTED | DOCUMENTED* | DOCUMENTED | UNKNOWN | UNKNOWN | DOCUMENTED | UNKNOWN | PARTIAL |
| MFA / SSO / fédération | DOCUMENTED | DOCUMENTED | DOCUMENTED | DOCUMENTED* | DOCUMENTED | DOCUMENTED | DOCUMENTED | DOCUMENTED | DOCUMENTED | CODE_ONLY |
| Recording / replay | DOCUMENTED | DOCUMENTED | DOCUMENTED | DOCUMENTED* | DOCUMENTED | UNKNOWN | DOCUMENTED | DOCUMENTED | DOCUMENTED | CODE_ONLY |
| Supervision live | DOCUMENTED | DOCUMENTED | DOCUMENTED | DOCUMENTED* | UNKNOWN | UNKNOWN | DOCUMENTED | DOCUMENTED | UNKNOWN | PARTIAL |
| Command policy / filtering | DOCUMENTED | DOCUMENTED | DOCUMENTED | DOCUMENTED* | DOCUMENTED | UNKNOWN | UNKNOWN | DOCUMENTED | DOCUMENTED | CODE_ONLY |
| Audit / SIEM / reporting | DOCUMENTED | DOCUMENTED | PARTIAL | DOCUMENTED* | DOCUMENTED | UNKNOWN | PARTIAL | DOCUMENTED | DOCUMENTED | CODE_ONLY |
| Organisations / multi-tenant | UNKNOWN | DOCUMENTED | UNKNOWN | DOCUMENTED* | UNKNOWN | UNKNOWN | UNKNOWN | DOCUMENTED | UNKNOWN | PARTIAL |
| Admin / user separation | PARTIAL | PARTIAL | UNKNOWN | UNKNOWN | UNKNOWN | PARTIAL | PARTIAL | PARTIAL | PARTIAL | CODE_ONLY |
| AI agents / MCP | UNKNOWN | DOCUMENTED | DOCUMENTED | UNKNOWN | DOCUMENTED | UNKNOWN | UNKNOWN | DOCUMENTED | UNKNOWN | PROPOSED |

### Notes d'interprétation

- `OpenBastion CODE_ONLY` décrit le code de production repéré dans `web/admin-ui` / `web/user-portal` ; il ne signifie pas que tous les parcours ont été testés sur une installation authentifiée.
- `OpenBastion PARTIAL` signifie que l'UX ou le flux existe mais que la preuve backend, la couverture fonctionnelle ou les garanties de production restent à démontrer.
- BastionOS est très récent dans les résultats consultés ; son site et sa documentation primaire n'ont pas pu être ouverts pendant l'étude. Les caractéristiques listées proviennent de pages de présentation secondaires et doivent rester non vérifiées.
- RustGuac est surtout une couche d'accès distant / workspace browser via `guacd`, pas une suite complète de gouvernance PAM.
- Les matrices de protocoles ne démontrent pas à elles seules que chaque protocole est proxifié, enregistré et soumis aux mêmes politiques.

## 3. Fiches des projets

### Orion Belt

- **Positionnement** : gateway d'accès auto-hébergée, centrée sur SSH, avec agents qui initient des connexions sortantes (reverse SSH), ce qui évite d'ouvrir des ports entrants sur les cibles.
- **Capacités documentées** : SSH, relays RDP/VNC et Kubernetes, session recording/live watch, accès JIT avec approbation UI/API/ChatOps, MFA TOTP/WebAuthn, OIDC, ReBAC, règles de commandes, SSH CA optionnelle, événements Splunk/JSON, Jira, SDK Go/Python/TypeScript.
- **UX à retenir** : parcours ciblé et orienté tâche ; l'accès temporaire et sa justification sont au centre. L'approche agent sortant rend la topologie réseau explicable.
- **Limite de périmètre** : les sources consultées décrivent un gateway SSH et des relays ; pas de vault de credentials ni de workbench SQL généraliste établi.
- **Niveau de confiance** : DOCUMENTED ; pas d'instance installée pendant cette passe.

### Casvisor

- **Positionnement** : bastion Go monobinaire avec UI React, couvrant utilisateurs, assets, permissions, sessions, commandes, transferts et audits.
- **Capacités documentées** : SSH/RDP/VNC/Telnet, MySQL/PostgreSQL/SQL Server/Oracle/Redis/MongoDB/ClickHouse/Dameng, sites web par reverse proxy ou navigateur distant, SSH/SCP/SFTP/rsync/VS Code, comptes masqués, rotation, demandes d'accès temporaires, approbation, règles de commandes/SQL, replay, rapports exportables, syslog, agents IA via MCP.
- **UX à retenir** : documentation orientée tâches, distinction assets / permissions / sessions / recordings, parcours de demande d'accès court, console browser workbench. Les utilisateurs ne voient que les assets permis.
- **Limite de périmètre** : une application Web unique sert plusieurs rôles ; la séparation Admin / User Portal n'est pas une frontière produit aussi nette que celle recherchée pour OpenBastion.
- **Exploration locale** : image `casbin/casvisor` démarrée dans un conteneur isolé sur `127.0.0.1:19001`. La page de connexion a été capturée (`screenshots/production/casvisor-login.png`). L'espace authentifié n'a pas encore été exploré.
- **Niveau de confiance** : DOCUMENTED ; page de login uniquement observée.

### Vauban

- **Positionnement** : bastion souverain auto-hébergé, écrit en Rust, destiné aussi aux environnements industriels et défense.
- **Capacités documentées** : SSH/RDP, IACS et MCP, MFA TOTP/HOTP, OIDC/SAML, LDAP/AD, RBAC/JIT, enregistrement MP4 avec intégrité BLAKE3, monitoring, vault chiffré, architecture modulaire avec séparation de privilèges.
- **UX à retenir** : les signaux de confiance (intégrité, provenance, sécurité) sont des éléments du produit, pas des métadonnées cachées dans les logs.
- **Limite de périmètre** : la page produit documente bien les capacités, mais l'UI authentifiée n'a pas été explorée ; le périmètre DB et les workspaces utilisateurs restent UNKNOWN.
- **Niveau de confiance** : DOCUMENTED.

### BastionOS

- **Positionnement annoncé** : bastion PAM auto-hébergé, Go/React, PostgreSQL et OpenBao.
- **Capacités mentionnées par sources secondaires** : SSH/SFTP/SCP, RDP/VNC, DB, Kubernetes, MFA, LDAP/AD, enregistrement, audit chaîné, command filtering, secrets OpenBao ; des fonctions Enterprise seraient réservées au SSO, SCIM, multi-org, SIEM, HA et rotation.
- **UX** : non évaluée ; pas de captures ni de documentation primaire accessibles dans cette passe.
- **Niveau de confiance** : UNKNOWN pour la validation produit ; les éléments secondaires `D*` ne sont pas des preuves d'implémentation.

### Werbot

- **Positionnement** : gateway Go orientée autorisation de chaque commande et des agents IA, sans transmettre les mots de passe.
- **Capacités documentées** : SSH, bases de données, Kubernetes/MCP, enregistrement de session, SSO/MFA, JIT, CLI et pools de gateways ; projet annoncé en pré-release v0.x.
- **UX à retenir** : expliquer l'autorisation au niveau de la commande et traiter les agents IA comme des identités soumises aux mêmes politiques que les humains.
- **Limite de périmètre** : pas de preuve RDP/VNC dans le README consulté ; la profondeur de la gouvernance et la maturité de production doivent être évaluées avec prudence.
- **Niveau de confiance** : DOCUMENTED.

### RustGuac

- **Positionnement** : alternative Rust légère au frontend Apache Guacamole, utilisant `guacd` pour les protocoles distants.
- **Capacités documentées** : SSH/RDP/VNC, SPICE/Proxmox, web browsing, SSH jump hosts, Kerberos NLA, OIDC SSO, carnet d'adresses Vault.
- **UX à retenir** : workspace distant multi-protocole, expérience navigateur et intégration des consoles de virtualisation.
- **Limite de périmètre** : ne démontre pas à lui seul un PAM complet (approbations, cycle de vie JIT, gouvernance des comptes, audit métier, RBAC/ABAC global).
- **Niveau de confiance** : DOCUMENTED.

### Warpgate

- **Positionnement** : bastion transparent, monobinaire Rust, sans client/wrapper propriétaire obligatoire.
- **Capacités documentées** : SSH, HTTPS, Kubernetes, MySQL/PostgreSQL, RDP/VNC, accès browser et clients natifs, enregistrement/replay et live watch, TOTP/OIDC, protection brute force.
- **UX à retenir** : faible friction de connexion, support natif et browser, accès à plusieurs cibles via une seule gateway.
- **Limite de périmètre** : les sources consultées ne démontrent pas une gouvernance JIT/approbation, un vault avec rotation ou une séparation Admin/Portal sophistiquée.
- **Niveau de confiance** : DOCUMENTED.

### JumpServer

- **Positionnement** : PAM généraliste et mature, organisé en espaces de travail Console, PAM, Audits, Workbench, Platform et Desktop.
- **Capacités documentées** : LDAP/AD, OIDC/SAML/OAuth2, Passkeys/WebAuthn/TOTP, RBAC/JIT, découverte et rotation des comptes, backup chiffré, sessions vidéo/commandes, supervision live, file transfers, SIEM, rapports, Kubernetes, DB, web, RemoteApp/VirtualApp.
- **UX à retenir** : navigation par domaines de travail, dashboards distincts selon les équipes, drill-down depuis les indicateurs vers les listes détaillées, distinction session par asset et session par compte.
- **Limite de périmètre** : richesse fonctionnelle susceptible de créer une forte densité ; certaines fonctions multi-tenant et ticket workflows sont indiquées Enterprise dans les pages produit consultées. Les workspaces sont distincts dans une application, pas nécessairement deux applications séparées.
- **Niveau de confiance** : DOCUMENTED.

### OneTerm

- **Positionnement** : bastion Go/Vue basé sur le modèle 4A (Authentication, Authorization, Account, Audit), intégré à l'écosystème VEOPS/CMDB.
- **Capacités documentées** : SSH/RDP/VNC/Telnet, bases Redis/MySQL/MongoDB/PostgreSQL, HTTP/HTTPS, recording, terminal multi-onglets, thèmes de terminal, commandes rapides, gestion fichiers, presse-papiers, partage d'assets, contrôle d'accès, permissions par action, plages horaires, templates de commandes et interception de commandes.
- **UX à retenir** : WorkStation pensée pour la productivité opérateur, outils rapides à portée de main, paramètres visuels du terminal et du bureau distant.
- **Limite de périmètre** : pas de preuve suffisante d'un moteur complet de demandes JIT/approbations, de multi-tenant ou d'un portail utilisateur séparé.
- **Niveau de confiance** : DOCUMENTED par README et présentation produit ; UI non exécutée pendant cette passe.

### OpenBastion

- **Positionnement** : PAM cloud-native avec Admin UI et User Portal déjà séparés dans la production.
- **Capacités identifiées dans le code** : sessions, comptes, politiques, infrastructure, audit, security posture, OIDC/MFA, approvals, capabilities, terminal SSH, RDP/VNC ScreenView, SFTP, workbench DB, replay, recording, demandes, notifications, multi-session, prise en charge de consentement et d'attachement.
- **UX à retenir** : conserver les fondations existantes et faire converger les deux applications sur le même Design System ; le portail doit rester orienté tâche et l'Admin UI orientée gouvernance/investigation.
- **Limite** : le prototype historique confond les deux publics dans une SPA unique ; ses fixtures sont simulées. Les parcours réels et leur preuve sont à distinguer du prototype.
- **Niveau de confiance** : CODE_ONLY pour la plupart des capacités de production ; PARTIAL pour les simulations tenant et readiness.

## 4. Qualité UX, complexité et opportunités

Évaluation qualitative documentaire (pas une note de test utilisateur). La complexité est une estimation d'intégration dans OpenBastion, pas la complexité du produit concurrent.

| Opportunité UX / fonction | Qualité UX observée ou hypothèse | Complexité | Valeur utilisateur | Pertinence | Priorité |
|---|---|---:|---:|---:|---|
| Séparer Admin UI et User Portal | Très forte : navigation, vocabulaire et densité adaptés à chaque persona | M | Très forte | Très forte | P0 |
| Catalogue utilisateur avec accès explicable | Forte : ressource, protocole, disponibilité, permission, raison du refus | M | Très forte | Très forte | P0 |
| Session workspace multi-onglets | Forte : garder les sessions visibles, reconnecter, fermer/terminer explicitement | L | Très forte | Très forte | P0 |
| JIT request → approval → grant → expiry | Forte si la timeline et le statut sont continus | L | Très forte | Très forte | P0 |
| Supervision et replay unifiés | Forte : passer de la session active à la preuve historique sans perdre le contexte | L | Très forte | Très forte | P0 |
| Inventaire d'assets avec filtres et vues sauvegardées | Forte : navigation par tâche et filtres persistants | M | Forte | Très forte | P1 |
| Explainable access / Policy Simulator | Différenciante : « pourquoi autorisé/refusé ? » et politiques contributrices | L | Très forte | Très forte | P1 |
| Command review / commandes sensibles | Différenciante pour sécurité et agents | L | Forte | Forte | P1 |
| Vault / rotation avec statut opérationnel | Forte si secret masqué, dernière rotation et prochaine action sont visibles | L | Très forte | Très forte | P1 |
| Recherche globale et command palette | Très forte pour les opérateurs fréquents | M | Forte | Forte | P1 |
| Audit Explorer corrélé | Forte : filtres, timeline, détail, export vérifiable | L | Très forte | Très forte | P1 |
| AI/MCP access governance | Émergente, forte différenciation si identités et intentions sont auditables | XL | Forte | Forte | P2 |
| IACS/OT et protocoles industriels | Verticale spécialisée, valeur forte sur certains marchés | XL | Moyenne à forte | Variable | P3 |
| Thèmes de terminal nombreux / effets visuels | Agréable mais secondaire face à l'accessibilité et aux politiques | S | Faible | Moyenne | P3 |

## 5. Convergences, différenciation et pièges

### Fonctionnalités communes

- Proxy/gateway, catalogue de cibles, permissions, sessions, enregistrement, replay, MFA et audit.
- Le masquage des secrets et l'accès temporaire deviennent des attentes de base.
- Les expériences browser et client natif coexistent souvent ; OpenBastion doit clairement expliquer le chemin autorisé.

### Différenciateurs

- Agents sortants et réseau sans ports entrants (Orion Belt).
- Autorisation de chaque commande et identités IA/MCP (Werbot, Casvisor, Vauban).
- Couverture de sites web et DB très large (Casvisor, JumpServer, Warpgate, OneTerm).
- Gouvernance industrielle et intégrité des enregistrements (Vauban).
- Workstation orientée productivité terminal/desktop (OneTerm, RustGuac).
- Workspaces et dashboards adaptés aux domaines métier (JumpServer).

### Meilleures idées UX à reprendre sans copier l'identité

1. JumpServer : espaces de travail par métier, dashboards par domaine, drill-down vers les listes.
2. Casvisor : documentation et navigation par tâches, séparation claire Assets / Permissions / Sessions / Recordings.
3. Orion Belt : demande d'accès courte, justification visible, durée et approbation dans un parcours continu.
4. OneTerm : terminal productif, onglets, outils contextuels et paramètres d'affichage utiles.
5. RustGuac : expérience de workspace distante et consoles de virtualisation intégrées.
6. Warpgate : simplicité du chemin de connexion, choix entre navigateur et client natif.
7. Vauban : rendre visibles les propriétés d'intégrité et de souveraineté sans les transformer en bruit visuel.

### Lacunes UX fréquemment rencontrées à éviter

- Admin et utilisateur dans la même navigation avec trop de modules exposés.
- Des dashboards qui ne mènent pas à l'action ou à l'événement source.
- Des statuts de session sans explication de la cause, du prochain état ou de la personne responsable.
- Des permissions présentées uniquement comme une liste de rôles, sans expliquer qui accède à quoi, pourquoi, jusqu'à quand et sous quelle politique.
- Des états de connexion qui masquent l'incertitude d'une réponse réseau.
- Des fonctionnalités sensibles (takeover, clipboard, transfert, impression) représentées comme actives alors que les preuves ou politiques ne sont pas disponibles.
- Un excès de graphiques, de couleurs cyber ou de badges au détriment de la hiérarchie et de la densité utile.

### Fonctionnalités à éviter ou à différer

- Copier une interface concurrente ou ses libellés, logos, illustrations et disposition propriétaire.
- Exposer un protocole ou une action « disponible » sans proxy et politique backend correspondants.
- Ajouter des agents IA/MCP avant de pouvoir attribuer chaque action à une identité, un mandat et une politique vérifiables.
- Ajouter du drag-and-drop ou des animations décoratives sans bénéfice mesurable.
- Ajouter un tableau ou graphique tiers quand les composants partagés couvrent déjà le besoin.

## 6. Sources publiques

- Orion Belt — documentation et architecture : https://orion-belt.dev/docs/introduction ; https://orion-belt.dev/docs/guides/user-management ; https://github.com/orion-belt-dev/orion-belt
- Casvisor — introduction, permissions, assets, sessions et audit : https://casvisor.org/en/docs/getting-started/introduction ; https://casvisor.org/en/docs/access-control/permissions ; https://casvisor.org/en/docs/assets/assets ; https://casvisor.org/en/docs/audit/recordings
- Vauban — produit et dépôt : https://vauban.sh/ ; https://github.com/rbenaley/Vauban
- BastionOS — sources secondaires consultées : https://sourceforge.net/projects/bastionos/support ; https://www.saashub.com/bastionos ; le site/docs primaires n'ont pas pu être validés.
- Werbot — README du dépôt : https://github.com/werbot/werbot
- RustGuac — README du dépôt : https://github.com/sol1/rustguac
- Warpgate — README du dépôt : https://github.com/warp-tech/warpgate
- JumpServer — fonctionnalités, workspaces et dashboards : https://www.jumpserver.com/features ; https://www.jumpserver.com/docs/features/ ; https://www.jumpserver.com/docs/features/general/dashboards
- OneTerm — dépôt et présentation : https://github.com/veops/oneterm ; https://dev.to/leo_song/oneterm-the-open-source-bastion-host-i-refactored-in-three-months-22n2
